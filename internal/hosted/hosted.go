// Package hosted runs braveduck as a shared server: many users, each with
// their own board, behind a login proxy.
//
// braveduck does no logins itself. Either a reverse proxy (Caddy) asks a
// login service (Authelia) about every request and passes the logged-in
// user's name on in a header (deploy/hosted has a ready configuration):
// Server trusts that header only on requests that also carry the secret
// shared with the proxy, so nothing that reaches braveduck's port some
// other way can pose as a user. Or Cloudflare Access logs users in and
// signs a token on each request (access.go, deploy/cloudflare).
//
// Each user gets a data dir of their own (DIR/<user>/: the database, the
// profile, CVs, backups and the session key) and a complete single-user
// braveduck over it: a service with its scheduler, and the same board and
// API as on a laptop, with its own per-run token. Users never share data.
//
// /mcp is that user's MCP server over Streamable HTTP, for their AI agent.
// The proxy doesn't log agents in (that would put the user's password in
// the agent's config); the agent sends the key the user made on their board
// ("<user>:<random>"), which says whose MCP server it is. It also refuses
// cross-site browser requests.
package hosted

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/khangpworking/braveduck-cli/internal/api"
	"github.com/khangpworking/braveduck-cli/internal/core/browser"
	"github.com/khangpworking/braveduck-cli/internal/core/company"
	"github.com/khangpworking/braveduck-cli/internal/core/errreport"
	"github.com/khangpworking/braveduck-cli/internal/core/fbwatcher"
	mcpserver "github.com/khangpworking/braveduck-cli/internal/mcp"
	"github.com/khangpworking/braveduck-cli/internal/service"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

// SecretHeader carries the secret shared with the proxy.
const SecretHeader = "X-Braveduck-Proxy-Secret"

// MCPPath is where each user's MCP server answers.
const MCPPath = "/mcp"

// Options configures a Server.
type Options struct {
	Dir        string // holds one data dir per user
	UserHeader string // the proxy's logged-in-user header, e.g. Remote-User
	Secret     string // shared with the proxy; at least 32 characters
	MaxUsers   int    // data dirs the server will hold; new users past it are refused
	LogoutURL  string // shown on the board; "" hides the link
	MaxJobs    int    // jobs per user's board; 0 = no cap

	// UsersFile is the login service's users file (Authelia's
	// users_database.yml). When set, an agent key works only while its
	// user is in it and not disabled.
	UsersFile string
	JevDaily  int // Jev calls per user per day (the admin's key pays); 0 = no cap

	// AccessTeam and AccessAUD switch the login to Cloudflare Access
	// (access.go): the team's https:// address and the application's
	// audience tag. Then UserHeader and Secret aren't used.
	AccessTeam string
	AccessAUD  string

	// FBWatcher reads Facebook posts and groups for every user (fb-watcher's
	// API, shared and rate-limited by it); nil leaves it off.
	FBWatcher *fbwatcher.Client

	// Companies looks every user's companies up in the business register
	// (one client, so its 2-second gap holds for the whole server); nil
	// leaves it off.
	Companies *company.Register

	// Owner is the user whose computer this is (when the server runs on
	// someone's own machine): job-site logins, assisted apply and CV files
	// by path stay on for them. "" for a server nobody sits at.
	Owner string

	// MuseKeyHashFile enables the separate MCP endpoint. Delivery is opt-in.
	MuseKeyHashFile string
	MuseLive        bool
	MuseConfig      bool
	MuseOnly        bool // stop scheduled watcher discovery for the owner only
	// MuseIncremental is the server-side rollout switch for incremental
	// scans (requires MuseConfig). Off: every scan is full.
	MuseIncremental bool

	// Tick is how often each user's scheduler looks for due work (crawls,
	// rating, sweeps, backups); 0 turns schedulers off (tests).
	Tick time.Duration
}

// Server routes each request to its user's board.
type Server struct {
	opts   Options
	ctx    context.Context // ends every user's scheduler
	cancel context.CancelFunc
	muse   http.Handler
	logins *loginUsers     // nil: no users file to check
	access *accessVerifier // nil: the proxy names the user (UserHeader + Secret)

	mu      sync.Mutex
	users   map[string]*tenant
	leftOut []string // user folders not opened at start: past MaxUsers
}

type tenant struct {
	st      *store.Store
	svc     *service.Service
	handler http.Handler
	mcp     http.Handler
	stopped chan struct{} // closed when the scheduler has returned
}

// validUser is what a user name may look like once lower-cased: it is used
// as a directory name, so no slashes and no leading dot.
var validUser = regexp.MustCompile(`^[a-z0-9][a-z0-9._@-]{0,63}$`)

// New checks opts and opens the board of every user who already has a data
// dir, so their crawls keep running after a restart even before they visit.
// Cancelling ctx stops every scheduler; Close stops them and closes the databases.
func New(ctx context.Context, opts Options) (*Server, error) {
	viaAccess := opts.AccessTeam != "" || opts.AccessAUD != ""
	switch {
	case opts.MuseOnly && !opts.MuseConfig:
		return nil, errors.New("hosted: --muse-only requires --muse-config")
	case opts.MuseIncremental && !opts.MuseConfig:
		return nil, errors.New("hosted: --muse-incremental requires --muse-config")
	case opts.MuseConfig && !opts.MuseLive:
		return nil, errors.New("hosted: --muse-config requires --muse-live")
	case opts.MuseLive && opts.MuseKeyHashFile == "":
		return nil, errors.New("hosted: --muse-live requires --muse-key-hash-file")
	case opts.MuseKeyHashFile != "" && !validUser.MatchString(strings.ToLower(strings.TrimSpace(opts.Owner))):
		return nil, errors.New("hosted: the Muse connector requires a valid owner")
	case opts.Dir == "":
		return nil, errors.New("hosted: no users directory")
	case !viaAccess && opts.UserHeader == "":
		return nil, errors.New("hosted: no user header")
	case !viaAccess && len(opts.Secret) < 32:
		return nil, errors.New("hosted: the proxy secret must be at least 32 characters")
	case opts.MaxUsers <= 0:
		return nil, errors.New("hosted: max users must be at least 1")
	}
	var access *accessVerifier
	if viaAccess {
		var err error
		if access, err = newAccess(ctx, opts.AccessTeam, opts.AccessAUD); err != nil {
			return nil, err
		}
		if opts.LogoutURL == "" {
			opts.LogoutURL = accessLogout
		}
	}
	if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(opts.Dir, 0o700) // best effort: it may predate braveduck
	entries, err := os.ReadDir(opts.Dir)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Server{opts: opts, ctx: ctx, cancel: cancel, access: access, users: map[string]*tenant{}}
	if opts.UsersFile != "" {
		s.logins = &loginUsers{path: opts.UsersFile}
	}
	var names []string
	for _, e := range entries {
		// A user's dir may be a link to a data dir kept elsewhere (the
		// owner's own ~/.braveduck), so follow links.
		if fi, err := os.Stat(filepath.Join(opts.Dir, e.Name())); err == nil && fi.IsDir() && validUser.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	names = startOrder(opts.Dir, names, strings.ToLower(strings.TrimSpace(opts.Owner)))
	if len(names) > opts.MaxUsers {
		names, s.leftOut = names[:opts.MaxUsers], slices.Sorted(slices.Values(names[opts.MaxUsers:]))
		log.Printf("hosted: %d user folder(s) not opened, past --max-users %d: %s (raise --max-users to open them)",
			len(s.leftOut), opts.MaxUsers, strings.Join(s.leftOut, ", "))
	}
	for _, name := range names {
		if _, err := s.user(name); err != nil {
			s.Close()
			return nil, fmt.Errorf("hosted: open %s: %w", name, err)
		}
	}
	if opts.MuseKeyHashFile != "" {
		var svc *service.Service
		if opts.MuseLive {
			t := s.users[strings.ToLower(strings.TrimSpace(opts.Owner))]
			if t == nil {
				s.Close()
				return nil, errors.New("hosted: live Muse delivery needs an existing owner board")
			}
			svc = t.svc
		}
		s.muse = museHandler(svc, opts.MuseConfig)
	}
	return s, nil
}

// startOrder is the order user folders are opened in at start, so the ones
// kept when there are more than MaxUsers are the owner's, then the most
// recently used boards (their database written last), then by name.
func startOrder(dir string, names []string, owner string) []string {
	used := map[string]time.Time{}
	for _, n := range names {
		if fi, err := os.Stat(filepath.Join(dir, n, "braveduck.db")); err == nil {
			used[n] = fi.ModTime()
		}
	}
	out := slices.Clone(names)
	slices.SortStableFunc(out, func(a, b string) int {
		switch {
		case (a == owner) != (b == owner):
			if a == owner {
				return -1
			}
			return 1
		case !used[a].Equal(used[b]):
			return used[b].Compare(used[a])
		}
		return strings.Compare(a, b)
	})
	return out
}

// LeftOut lists the user folders not opened at start because there were
// more than MaxUsers, sorted. Those users get "no room" until the limit is
// raised.
func (s *Server) LeftOut() []string { return slices.Clone(s.leftOut) }

// Users lists the users with an open board, sorted.
func (s *Server) Users() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.users))
	for u := range s.users {
		out = append(out, u)
	}
	sort.Strings(out)
	return out
}

// ServeHTTP checks the proxy's secret, then hands the request to the board
// of the user the proxy says is logged in.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	if s.access == nil {
		got := r.Header.Get(SecretHeader)
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.opts.Secret)) != 1 {
			writeErr(w, http.StatusForbidden, "braveduck only answers through its login proxy")
			return
		}
	}
	if r.URL.Path == musePath {
		s.serveMuse(w, r)
		return
	}
	if r.URL.Path == MCPPath {
		s.serveAgent(w, r)
		return
	}
	var name string
	if s.access != nil {
		u, err := s.access.user(r)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "not logged in: open braveduck through its address, which asks you to log in")
			return
		}
		name = u
	} else {
		name = strings.ToLower(strings.TrimSpace(r.Header.Get(s.opts.UserHeader)))
	}
	if name == "" {
		writeErr(w, http.StatusUnauthorized, "not logged in")
		return
	}
	if !validUser.MatchString(name) {
		writeErr(w, http.StatusForbidden, "this user name can't be used on braveduck")
		return
	}
	t, err := s.user(name)
	switch {
	case errors.Is(err, errFull):
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	case err != nil:
		log.Printf("hosted: open %s's board: %v", name, err) // paths stay in the server's log
		writeErr(w, http.StatusInternalServerError, "can't open your board right now — tell the admin")
		return
	}

	// The user's board is the single-user one: it only answers requests for
	// localhost, which is true here (the proxy is the only way in), and it
	// must never see the proxy's headers.
	r2 := r.Clone(browser.WithOwner(r.Context(), name))
	r2.Host = "localhost"
	r2.Header.Del(SecretHeader)
	r2.Header.Del(s.opts.UserHeader)
	r2.Header.Del(AccessHeader)
	t.handler.ServeHTTP(w, r2)
}

// serveAgent answers an AI agent at /mcp, for the user whose agent key it
// sends. Keys only exist for users with a board, so no board is created here.
func (s *Server) serveAgent(w http.ResponseWriter, r *http.Request) {
	key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	name, _, _ := strings.Cut(key, ":")
	var t *tenant
	if validUser.MatchString(name) {
		s.mu.Lock()
		t = s.users[name]
		s.mu.Unlock()
	}
	if t == nil || !t.svc.CheckAgentKey(r.Context(), key) || (s.logins != nil && !s.logins.allowed(name)) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="braveduck"`)
		writeErr(w, http.StatusUnauthorized, "this needs your agent key: make one on your board (⚙ Settings → Connect your AI agent)")
		return
	}
	r2 := r.Clone(browser.WithOwner(r.Context(), name))
	r2.Host = "localhost"
	r2.Header.Del(SecretHeader)
	r2.Header.Del(s.opts.UserHeader)
	r2.Header.Del(AccessHeader)
	r2.Header.Del("Authorization")
	t.mcp.ServeHTTP(w, r2)
}

var errFull = errors.New("this braveduck server has no room for another user — ask its admin")

// user returns name's board, opening it (and creating its data dir) on
// first use.
func (s *Server) user(name string) (*tenant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.users[name]; ok {
		return t, nil
	}
	if len(s.users) >= s.opts.MaxUsers {
		return nil, errFull
	}
	t, err := s.open(name)
	if err != nil {
		return nil, err
	}
	s.users[name] = t
	return t, nil
}

func (s *Server) open(name string) (*tenant, error) {
	dir := filepath.Join(s.opts.Dir, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	db := filepath.Join(dir, "braveduck.db")
	st, err := store.Open(db)
	if err != nil {
		return nil, err
	}
	for _, f := range []string{db, db + "-wal", db + "-shm"} {
		_ = os.Chmod(f, 0o600) // best effort; missing -wal/-shm is fine
	}
	svc := service.New(st)
	svc.SetDataDir(dir)
	owner := name == strings.ToLower(strings.TrimSpace(s.opts.Owner))
	svc.SetHosted(service.HostedInfo{User: name, LogoutURL: s.opts.LogoutURL, Owner: owner, MuseConfig: owner && s.opts.MuseConfig, MuseOnly: owner && s.opts.MuseOnly, MuseIncremental: owner && s.opts.MuseIncremental})
	svc.SetJevDailyLimit(s.opts.JevDaily)
	if owner {
		// AI Tailor CV pilot is owner-only; non-owner services never
		// receive the provider configuration.
		svc.ConfigureCVAssistFromEnv()
	}
	svc.SetMaxJobs(s.opts.MaxJobs)
	svc.SetFBWatcher(s.opts.FBWatcher)
	if s.opts.Companies != nil {
		svc.SetCompanyRegister(s.opts.Companies)
	}
	if s.logins != nil {
		// A user the operator disabled or removed has their crawls,
		// rating, sweeps and backups paused until enabled again.
		svc.SetSchedulerPaused(func() bool { return s.logins.disabled(name) })
	}

	tok := make([]byte, 32)
	if _, err := rand.Read(tok); err != nil {
		st.Close()
		return nil, err
	}
	srv := mcpserver.NewServer(svc)
	// Stateless: braveduck's tools never call back to the client, and no
	// sessions pile up in memory.
	agent := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	t := &tenant{
		st: st, svc: svc,
		handler: api.Handler(st, svc, hex.EncodeToString(tok)),
		mcp:     http.NewCrossOriginProtection().Handler(agent),
		stopped: make(chan struct{}),
	}
	if s.opts.Tick <= 0 {
		close(t.stopped)
		return t, nil
	}
	go func() {
		defer close(t.stopped)
		defer errreport.Repanic()
		// Start at a random point in the first tick, so a restart doesn't
		// run every user's due crawls in the same second.
		if n, err := rand.Int(rand.Reader, big.NewInt(int64(s.opts.Tick))); err == nil {
			select {
			case <-time.After(time.Duration(n.Int64())):
			case <-s.ctx.Done():
				return
			}
		}
		svc.RunScheduler(browser.WithOwner(s.ctx, name), s.opts.Tick)
	}()
	return t, nil
}

// Close stops and waits for the schedulers and closes every
// user's database.
func (s *Server) Close() {
	s.cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, t := range s.users {
		<-t.stopped
		t.st.Close()
		delete(s.users, name)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
