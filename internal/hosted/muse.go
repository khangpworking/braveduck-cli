package hosted

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const musePath = "/mcp/muse"
const museBodyLimit = 2 << 20 // up to ten 20 kB posts, including JSON escaping

//go:embed muse.schema.json
var museSchema json.RawMessage

// Read only the hash on every request so rotation and revocation require no restart.
func validMuseKey(path string, headers []string) bool {
	if len(headers) != 1 {
		return false
	}
	scheme, token, ok := strings.Cut(headers[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(token) != len("muse_")+64 || !strings.HasPrefix(token, "muse_") {
		return false
	}
	if _, err := hex.DecodeString(token[len("muse_"):]); err != nil {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	want, err := hex.DecodeString(strings.TrimSpace(string(data)))
	got := sha256.Sum256([]byte(token))
	return err == nil && subtle.ConstantTimeCompare(want, got[:]) == 1
}

func (s *Server) serveMuse(w http.ResponseWriter, r *http.Request) {
	if s.muse == nil {
		http.NotFound(w, r)
		return
	}
	owner := strings.ToLower(strings.TrimSpace(s.opts.Owner))
	s.mu.Lock()
	exists := s.users[owner] != nil
	s.mu.Unlock()
	if !exists || !validMuseKey(s.opts.MuseKeyHashFile, r.Header.Values("Authorization")) || (s.logins != nil && !s.logins.allowed(owner)) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="braveduck-muse"`)
		writeErr(w, http.StatusUnauthorized, "a dedicated Muse key is required")
		return
	}
	if r.URL.RawQuery != "" || len(r.Header.Values("Origin")) > 0 {
		writeErr(w, http.StatusForbidden, "server-to-server requests only")
		return
	}
	if r.ContentLength > museBodyLimit {
		writeErr(w, http.StatusRequestEntityTooLarge, "request too large")
		return
	}
	req := r.Clone(r.Context())
	req.Host = "localhost"
	req.Header.Del("Authorization")
	req.Header.Del(SecretHeader)
	req.Header.Del(s.opts.UserHeader)
	req.Header.Del(AccessHeader)
	req.Body = http.MaxBytesReader(w, r.Body, museBodyLimit)
	s.muse.ServeHTTP(w, req)
}

type museBatch struct {
	Source    string `json:"source"`
	GroupID   string `json:"group_id"`
	GroupName string `json:"group_name"`
	BatchID   string `json:"batch_id"`
	DryRun    bool   `json:"dry_run"`
	Complete  bool   `json:"complete"`
	Reason    string `json:"reason,omitempty"`
	Window    struct {
		From time.Time `json:"from"`
		To   time.Time `json:"to"`
	} `json:"window"`
	Posts []struct {
		PublishedAt time.Time `json:"published_at"`
		Permalink   string    `json:"permalink"`
		Text        string    `json:"text"`
	} `json:"posts"`
}

type museValidation struct {
	BatchID   string `json:"batch_id"`
	DryRun    bool   `json:"dry_run"`
	Complete  bool   `json:"complete"`
	Validated int    `json:"validated"`
	Imported  int    `json:"imported"`
	MarkSeen  bool   `json:"mark_seen"`
}

// The SDK checks the embedded contract first, including the exact group and URL pattern.
// This function deliberately has no board, store or scanner handle.
func validateMuse(_ context.Context, _ *mcp.CallToolRequest, b museBatch) (*mcp.CallToolResult, museValidation, error) {
	var out museValidation
	if !b.DryRun {
		return nil, out, errors.New("live delivery disabled, use dry_run=true and do not mark anything seen")
	}
	if b.Window.To.Sub(b.Window.From) != 24*time.Hour {
		return nil, out, errors.New("expected a 24-hour window")
	}
	if !b.Complete && strings.TrimSpace(b.Reason) == "" {
		return nil, out, errors.New("incomplete scan requires a reason")
	}
	seen := make(map[string]bool)
	for i, p := range b.Posts {
		if p.PublishedAt.Before(b.Window.From) || !p.PublishedAt.Before(b.Window.To) {
			return nil, out, fmt.Errorf("post %d is outside [from,to)", i+1)
		}
		if i > 0 && p.PublishedAt.After(b.Posts[i-1].PublishedAt) {
			return nil, out, errors.New("expected newest posts first")
		}
		if strings.TrimSpace(p.Text) == "" || len(p.Text) > 20000 {
			return nil, out, fmt.Errorf("post %d requires nonblank text of at most 20000 UTF-8 bytes", i+1)
		}
		link := strings.TrimSuffix(p.Permalink, "/")
		id := strings.TrimLeft(link[strings.LastIndexByte(link, '/')+1:], "0")
		if id == "" || seen[id] {
			return nil, out, fmt.Errorf("post %d has an invalid or duplicate post ID", i+1)
		}
		seen[id] = true
	}
	return nil, museValidation{BatchID: b.BatchID, DryRun: true, Complete: b.Complete, Validated: len(seen)}, nil
}

func museHandler() http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "braveduck-muse", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "submit_facebook_results",
		Description: "Validate a KHU PHỐ FREELANCER batch or heartbeat. Requires dry_run=true. No import or delivery receipt. Never mark posts seen.",
		InputSchema: museSchema,
	}, validateMuse)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return http.NewCrossOriginProtection().Handler(h)
}
