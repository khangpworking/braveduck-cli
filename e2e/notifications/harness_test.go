//go:build e2e

package notifications_e2e

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

const (
	defaultProxySecret  = "e2e-proxy-secret-0123456789abcdef0123456789"
	singleWaitTimeout   = 80 * time.Second
	hostedWaitTimeout   = 140 * time.Second
	httpRequestTimeout  = 15 * time.Second
	shutdownGracePeriod = 5 * time.Second
)

var (
	braveduckBin string
	tokenMetaRE  = regexp.MustCompile(`name="braveduck-token" content="([0-9a-f]+)"`)
	localURLRE   = regexp.MustCompile(`braveduck board on (http://127\.0\.0\.1:\d+)`)
	hostedAddrRE = regexp.MustCompile(`braveduck shared server on (127\.0\.0\.1:\d+)`)
)

func findRepoRoot() (string, error) {
	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for {
			if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
				if _, err := os.Stat(filepath.Join(dir, "cmd", "braveduck")); err == nil {
					return dir, nil
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if _, file, _, ok := runtime.Caller(0); ok {
		cand := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
		if _, err := os.Stat(filepath.Join(cand, "go.mod")); err == nil {
			return cand, nil
		}
	}
	return "", errors.New("could not locate braveduck-cli repository root (go.mod + cmd/braveduck)")
}

func TestMain(m *testing.M) {
	tmpDir, err := os.MkdirTemp("", "braveduck-e2e-bin-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "e2e TestMain mktemp: %v\n", err)
		os.Exit(1)
	}
	binPath := filepath.Join(tmpDir, "braveduck")
	repoRoot, err := findRepoRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "e2e TestMain repoRoot: %v\n", err)
		_ = os.RemoveAll(tmpDir)
		os.Exit(1)
	}
	cmd := exec.Command("go", "build", "-o", binPath, "./cmd/braveduck")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "e2e TestMain go build failed: %v\n%s\n", err, string(out))
		_ = os.RemoveAll(tmpDir)
		os.Exit(1)
	}
	braveduckBin = binPath
	code := m.Run()
	_ = os.RemoveAll(tmpDir)
	os.Exit(code)
}

// --- Opaque-box Wire DTOs ---

type NtfyRead struct {
	Enabled    bool   `json:"enabled"`
	URL        string `json:"url"`
	Topic      string `json:"topic"`
	Priority   string `json:"priority"`
	TokenSaved bool   `json:"token_saved"`
}

type EmailRead struct {
	Enabled       bool   `json:"enabled"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	TLSMode       string `json:"tls_mode"`
	Username      string `json:"username"`
	From          string `json:"from"`
	To            string `json:"to"`
	PasswordSaved bool   `json:"password_saved"`
}

type WebhookRead struct {
	Enabled     bool   `json:"enabled"`
	URL         string `json:"url"`
	SecretSaved bool   `json:"secret_saved"`
}

type ZaloRead struct {
	Enabled     bool   `json:"enabled"`
	EndpointURL string `json:"endpoint_url"`
	TokenSaved  bool   `json:"token_saved"`
}

type TelegramRead struct {
	Enabled       bool   `json:"enabled"`
	ChatID        string `json:"chat_id"`
	APIBase       string `json:"api_base"`
	BotTokenSaved bool   `json:"bot_token_saved"`
}

type NotificationSettings struct {
	Enabled       bool         `json:"enabled"`
	ScheduleTime  string       `json:"schedule_time"`
	ClosingOnlyAB bool         `json:"closing_only_ab"`
	Ntfy          NtfyRead     `json:"ntfy"`
	Email         EmailRead    `json:"email"`
	Webhook       WebhookRead  `json:"webhook"`
	Zalo          ZaloRead     `json:"zalo"`
	Telegram      TelegramRead `json:"telegram"`
}

type NtfyUpdate struct {
	Enabled  *bool   `json:"enabled,omitempty"`
	URL      *string `json:"url,omitempty"`
	Topic    *string `json:"topic,omitempty"`
	Priority *string `json:"priority,omitempty"`
	Token    *string `json:"token,omitempty"`
}

type EmailUpdate struct {
	Enabled  *bool   `json:"enabled,omitempty"`
	Host     *string `json:"host,omitempty"`
	Port     *int    `json:"port,omitempty"`
	TLSMode  *string `json:"tls_mode,omitempty"`
	Username *string `json:"username,omitempty"`
	Password *string `json:"password,omitempty"`
	From     *string `json:"from,omitempty"`
	To       *string `json:"to,omitempty"`
}

type WebhookUpdate struct {
	Enabled *bool   `json:"enabled,omitempty"`
	URL     *string `json:"url,omitempty"`
	Secret  *string `json:"secret,omitempty"`
}

type ZaloUpdate struct {
	Enabled     *bool   `json:"enabled,omitempty"`
	EndpointURL *string `json:"endpoint_url,omitempty"`
	Token       *string `json:"token,omitempty"`
}

type TelegramUpdate struct {
	Enabled  *bool   `json:"enabled,omitempty"`
	ChatID   *string `json:"chat_id,omitempty"`
	APIBase  *string `json:"api_base,omitempty"`
	BotToken *string `json:"bot_token,omitempty"`
}

type NotificationUpdate struct {
	Enabled       *bool           `json:"enabled,omitempty"`
	ScheduleTime  *string         `json:"schedule_time,omitempty"`
	ClosingOnlyAB *bool           `json:"closing_only_ab,omitempty"`
	Ntfy          *NtfyUpdate     `json:"ntfy,omitempty"`
	Email         *EmailUpdate    `json:"email,omitempty"`
	Webhook       *WebhookUpdate  `json:"webhook,omitempty"`
	Zalo          *ZaloUpdate     `json:"zalo,omitempty"`
	Telegram      *TelegramUpdate `json:"telegram,omitempty"`
}

type NotificationTestRequest struct {
	Channel string `json:"channel"`
}

type NotificationTestReply struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type ActivityEvent struct {
	Type      string `json:"type"`
	Message   string `json:"message"`
	Timestamp string `json:"timestamp"`
}

type JobRecord struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Company     string `json:"company"`
	Status      string `json:"status"`
	ExpiresAt   string `json:"expires_at"`
	SavedAt     string `json:"saved_at"`
	ScoreLetter string `json:"score_letter"`
	ScoreStatus string `json:"score_status"`
}

func boolPtr(v bool) *bool    { return &v }
func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

// --- Isolated Subprocess Management ---

type singleServerOpts struct {
	DBPath       string
	DataDir      string
	HomeDir      string
	NoSessionKey bool
	Passphrase   string
	Lang         string
	ExtraEnv     []string
}

type serverClient struct {
	BaseURL     string
	Token       string
	ProxySecret string
	UserHeader  string
	UserName    string
	HTTP        *http.Client
}

type singleServer struct {
	t      *testing.T
	opts   singleServerOpts
	cmd    *exec.Cmd
	client *serverClient
	logs   *syncBuffer
	done   chan error
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func writeSessionKey(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir session dir: %v", err)
	}
	keyPath := filepath.Join(dir, "session.key")
	if _, err := os.Stat(keyPath); err == nil {
		return
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand session key: %v", err)
	}
	if err := os.WriteFile(keyPath, key, 0o600); err != nil {
		t.Fatalf("write session.key: %v", err)
	}
}

func startSingleServer(t *testing.T, opts singleServerOpts) *singleServer {
	t.Helper()
	if opts.HomeDir == "" {
		opts.HomeDir = t.TempDir()
	}
	if opts.DataDir == "" {
		opts.DataDir = filepath.Join(opts.HomeDir, ".braveduck")
	}
	if opts.DBPath == "" {
		opts.DBPath = filepath.Join(opts.DataDir, "braveduck.db")
	}
	if err := os.MkdirAll(filepath.Dir(opts.DBPath), 0o700); err != nil {
		t.Fatalf("mkdir db parent: %v", err)
	}
	if !opts.NoSessionKey && opts.Passphrase == "" {
		writeSessionKey(t, filepath.Dir(opts.DBPath))
	}

	cmd := exec.Command(braveduckBin, "--db", opts.DBPath, "serve", "--no-open", "--addr", "127.0.0.1:0")
	env := filteredEnv(opts.HomeDir, opts.Lang, opts.Passphrase)
	env = append(env, opts.ExtraEnv...)
	cmd.Env = env

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	logs := &syncBuffer{}
	cmd.Stderr = logs

	if err := cmd.Start(); err != nil {
		t.Fatalf("start braveduck serve: %v", err)
	}

	urlCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := sc.Text()
			_, _ = logs.Write([]byte(line + "\n"))
			if m := localURLRE.FindStringSubmatch(line); m != nil {
				select {
				case urlCh <- m[1]:
				default:
				}
			}
		}
	}()

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	var baseURL string
	select {
	case baseURL = <-urlCh:
	case err := <-done:
		t.Fatalf("braveduck serve exited early: %v\nlogs:\n%s", err, logs.String())
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("timed out waiting for braveduck serve banner\nlogs:\n%s", logs.String())
	}

	hc := &http.Client{Timeout: httpRequestTimeout}
	waitForHealthz(t, hc, baseURL, logs)
	tok := fetchToken(t, hc, baseURL, "", "")

	srv := &singleServer{
		t:    t,
		opts: opts,
		cmd:  cmd,
		client: &serverClient{
			BaseURL: baseURL,
			Token:   tok,
			HTTP:    hc,
		},
		logs: logs,
		done: done,
	}
	t.Cleanup(func() { _ = srv.Stop() })
	return srv
}

func (s *singleServer) Stop() error {
	if s.cmd == nil || s.cmd.Process == nil {
		return nil
	}
	select {
	case err := <-s.done:
		s.cmd.Process = nil
		return err
	default:
	}
	_ = s.cmd.Process.Signal(os.Interrupt)
	select {
	case err := <-s.done:
		s.cmd.Process = nil
		return err
	case <-time.After(shutdownGracePeriod):
		_ = s.cmd.Process.Kill()
		err := <-s.done
		s.cmd.Process = nil
		return err
	}
}

func (s *singleServer) Kill() error {
	if s.cmd == nil || s.cmd.Process == nil {
		return nil
	}
	select {
	case err := <-s.done:
		s.cmd.Process = nil
		return err
	default:
	}
	_ = s.cmd.Process.Signal(syscall.SIGKILL)
	err := <-s.done
	s.cmd.Process = nil
	return err
}

func (s *singleServer) Logs() string {
	return s.logs.String()
}

type hostedServerOpts struct {
	UsersDir    string
	HomeDir     string
	ProxySecret string
	UserHeader  string
	UsersFile   string
	Owner       string
	MaxUsers    int
	Lang        string
	ExtraEnv    []string
}

type hostedServer struct {
	t           *testing.T
	opts        hostedServerOpts
	BaseURL     string
	ProxySecret string
	UserHeader  string
	cmd         *exec.Cmd
	logs        *syncBuffer
	done        chan error
	httpClient  *http.Client
}

func startHostedServer(t *testing.T, opts hostedServerOpts) *hostedServer {
	t.Helper()
	if opts.HomeDir == "" {
		opts.HomeDir = t.TempDir()
	}
	if opts.UsersDir == "" {
		opts.UsersDir = filepath.Join(opts.HomeDir, "users")
	}
	if err := os.MkdirAll(opts.UsersDir, 0o700); err != nil {
		t.Fatalf("mkdir users dir: %v", err)
	}
	if opts.ProxySecret == "" {
		opts.ProxySecret = defaultProxySecret
	}
	if opts.UserHeader == "" {
		opts.UserHeader = "Remote-User"
	}
	if opts.MaxUsers <= 0 {
		opts.MaxUsers = 10
	}

	secretFile := filepath.Join(t.TempDir(), "proxy.secret")
	if err := os.WriteFile(secretFile, []byte(opts.ProxySecret+"\n"), 0o600); err != nil {
		t.Fatalf("write proxy secret file: %v", err)
	}

	args := []string{
		"serve",
		"--users", opts.UsersDir,
		"--addr", "127.0.0.1:0",
		"--user-header", opts.UserHeader,
		"--proxy-secret-file", secretFile,
		"--max-users", strconv.Itoa(opts.MaxUsers),
	}
	if opts.UsersFile != "" {
		args = append(args, "--login-users-file", opts.UsersFile)
	}
	if opts.Owner != "" {
		args = append(args, "--owner", opts.Owner)
	}

	cmd := exec.Command(braveduckBin, args...)
	env := filteredEnv(opts.HomeDir, opts.Lang, "")
	env = append(env, opts.ExtraEnv...)
	cmd.Env = env

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	logs := &syncBuffer{}
	cmd.Stderr = logs

	if err := cmd.Start(); err != nil {
		t.Fatalf("start braveduck serve --users: %v", err)
	}

	addrCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := sc.Text()
			_, _ = logs.Write([]byte(line + "\n"))
			if m := hostedAddrRE.FindStringSubmatch(line); m != nil {
				select {
				case addrCh <- "http://" + m[1]:
				default:
				}
			}
		}
	}()

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	var baseURL string
	select {
	case baseURL = <-addrCh:
	case err := <-done:
		t.Fatalf("braveduck serve --users exited early: %v\nlogs:\n%s", err, logs.String())
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("timed out waiting for hosted server banner\nlogs:\n%s", logs.String())
	}

	hc := &http.Client{Timeout: httpRequestTimeout}
	waitForHealthz(t, hc, baseURL, logs)

	srv := &hostedServer{
		t:           t,
		opts:        opts,
		BaseURL:     baseURL,
		ProxySecret: opts.ProxySecret,
		UserHeader:  opts.UserHeader,
		cmd:         cmd,
		logs:        logs,
		done:        done,
		httpClient:  hc,
	}
	t.Cleanup(func() { _ = srv.Stop() })
	return srv
}

func (s *hostedServer) UserClient(user string) *serverClient {
	s.t.Helper()
	tok := fetchToken(s.t, s.httpClient, s.BaseURL, s.ProxySecret, user)
	return &serverClient{
		BaseURL:     s.BaseURL,
		Token:       tok,
		ProxySecret: s.ProxySecret,
		UserHeader:  s.UserHeader,
		UserName:    user,
		HTTP:        s.httpClient,
	}
}

func (s *hostedServer) Stop() error {
	if s.cmd == nil || s.cmd.Process == nil {
		return nil
	}
	select {
	case err := <-s.done:
		s.cmd.Process = nil
		return err
	default:
	}
	_ = s.cmd.Process.Signal(os.Interrupt)
	select {
	case err := <-s.done:
		s.cmd.Process = nil
		return err
	case <-time.After(shutdownGracePeriod):
		_ = s.cmd.Process.Kill()
		err := <-s.done
		s.cmd.Process = nil
		return err
	}
}

func (s *hostedServer) Logs() string {
	return s.logs.String()
}

func filteredEnv(homeDir, lang, passphrase string) []string {
	skip := map[string]bool{
		"HOME":                 true,
		"BRAVEDUCK_SENTRY":     true,
		"BRAVEDUCK_LANG":       true,
		"BRAVEDUCK_PASSPHRASE": true,
		"BRAVEDUCK_DB":         true,
		"TYPESAFE_API_KEY":     true,
	}
	var out []string
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if ok && skip[k] {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "HOME="+homeDir, "BRAVEDUCK_SENTRY=off")
	if lang != "" {
		out = append(out, "BRAVEDUCK_LANG="+lang)
	}
	if passphrase != "" {
		out = append(out, "BRAVEDUCK_PASSPHRASE="+passphrase)
	}
	return out
}

func waitForHealthz(t *testing.T, hc *http.Client, baseURL string, logs *syncBuffer) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := hc.Get(baseURL + "/healthz")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("healthz never became ready at %s\nlogs:\n%s", baseURL, logs.String())
}

func fetchToken(t *testing.T, hc *http.Client, baseURL, proxySecret, user string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, baseURL+"/", nil)
	if err != nil {
		t.Fatalf("new GET / req: %v", err)
	}
	if proxySecret != "" {
		req.Header.Set("X-Braveduck-Proxy-Secret", proxySecret)
	}
	if user != "" {
		req.Header.Set("Remote-User", user)
	}
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status=%d body=%s", resp.StatusCode, string(body))
	}
	m := tokenMetaRE.FindSubmatch(body)
	if m == nil {
		t.Fatalf("braveduck-token meta tag not found in GET /")
	}
	return string(m[1])
}

// --- HTTP Client Helpers ---

func (c *serverClient) DoRaw(method, path string, body io.Reader, headers map[string]string) (int, http.Header, []byte, error) {
	req, err := http.NewRequest(method, c.BaseURL+path, body)
	if err != nil {
		return 0, nil, nil, err
	}
	if c.ProxySecret != "" {
		req.Header.Set("X-Braveduck-Proxy-Secret", c.ProxySecret)
	}
	if c.UserHeader != "" && c.UserName != "" {
		req.Header.Set(c.UserHeader, c.UserName)
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		if strings.EqualFold(k, "Host") {
			req.Host = v
			continue
		}
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, raw, err
}

func (c *serverClient) DoJSON(t *testing.T, method, path string, payload any) (int, []byte) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		switch v := payload.(type) {
		case string:
			body = strings.NewReader(v)
		case []byte:
			body = bytes.NewReader(v)
		default:
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			body = bytes.NewReader(raw)
		}
	}
	code, _, raw, err := c.DoRaw(method, path, body, nil)
	if err != nil {
		t.Fatalf("%s %s error: %v", method, path, err)
	}
	return code, raw
}

func (c *serverClient) GetNotifications(t *testing.T) NotificationSettings {
	t.Helper()
	code, raw := c.DoJSON(t, http.MethodGet, "/api/notifications", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/notifications = %d: %s", code, string(raw))
	}
	var out NotificationSettings
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode NotificationSettings: %v (%s)", err, string(raw))
	}
	return out
}

func (c *serverClient) PutNotifications(t *testing.T, upd NotificationUpdate) (int, NotificationSettings, []byte) {
	t.Helper()
	code, raw := c.DoJSON(t, http.MethodPut, "/api/notifications", upd)
	var out NotificationSettings
	if code == http.StatusOK {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode updated NotificationSettings: %v (%s)", err, string(raw))
		}
	}
	return code, out, raw
}

func (c *serverClient) MustPutNotifications(t *testing.T, upd NotificationUpdate) NotificationSettings {
	t.Helper()
	code, out, raw := c.PutNotifications(t, upd)
	if code != http.StatusOK {
		t.Fatalf("PUT /api/notifications = %d: %s", code, string(raw))
	}
	return out
}

func (c *serverClient) TestNotification(t *testing.T, channel string) (int, []byte) {
	t.Helper()
	return c.DoJSON(t, http.MethodPost, "/api/notifications/test", NotificationTestRequest{Channel: channel})
}

func (c *serverClient) CreateJob(t *testing.T, content string) JobRecord {
	t.Helper()
	code, raw := c.DoJSON(t, http.MethodPost, "/api/jobs", map[string]string{"content": content})
	if code != http.StatusCreated {
		t.Fatalf("POST /api/jobs = %d: %s", code, string(raw))
	}
	var job JobRecord
	if err := json.Unmarshal(raw, &job); err != nil {
		t.Fatalf("decode JobRecord: %v (%s)", err, string(raw))
	}
	return job
}

func (c *serverClient) PatchJobStatus(t *testing.T, id int64, status string) JobRecord {
	t.Helper()
	code, raw := c.DoJSON(t, http.MethodPatch, fmt.Sprintf("/api/jobs/%d", id), map[string]string{"status": status})
	if code != http.StatusOK {
		t.Fatalf("PATCH /api/jobs/%d = %d: %s", id, code, string(raw))
	}
	var job JobRecord
	if err := json.Unmarshal(raw, &job); err != nil {
		t.Fatalf("decode JobRecord: %v", err)
	}
	return job
}

func (c *serverClient) DeleteJob(t *testing.T, id int64) {
	t.Helper()
	code, raw := c.DoJSON(t, http.MethodDelete, fmt.Sprintf("/api/jobs/%d", id), nil)
	if code != http.StatusOK {
		t.Fatalf("DELETE /api/jobs/%d = %d: %s", id, code, string(raw))
	}
}

func (c *serverClient) Activity(t *testing.T) []ActivityEvent {
	t.Helper()
	code, raw := c.DoJSON(t, http.MethodGet, "/api/activity", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/activity = %d: %s", code, string(raw))
	}
	var evs []ActivityEvent
	if err := json.Unmarshal(raw, &evs); err != nil {
		t.Fatalf("decode activity: %v (%s)", err, string(raw))
	}
	return evs
}

// --- SQLite Seeding & Inspection Helpers ---

func openE2EDB(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	dsn := dbPath + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open sqlite %s: %v", dbPath, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type jobSeed struct {
	Title       string
	Company     string
	Status      string
	SavedAt     time.Time
	ExpiresAt   string
	Score       *float64
	ScoreLetter string
	ScoreStatus string
}

func seedJob(t *testing.T, dbPath string, s jobSeed) int64 {
	t.Helper()
	db := openE2EDB(t, dbPath)
	if s.Title == "" {
		s.Title = "Senior Go Engineer"
	}
	if s.Company == "" {
		s.Company = "Duck Corp"
	}
	if s.Status == "" {
		s.Status = "saved"
	}
	if s.SavedAt.IsZero() {
		s.SavedAt = time.Now()
	}
	savedStr := s.SavedAt.UTC().Format(time.RFC3339)
	var scoreVal any
	if s.Score != nil {
		scoreVal = *s.Score
	}
	res, err := db.Exec(
		`INSERT INTO jobs (title, company, status, discovery_source, saved_at, expires_at, score, score_letter, score_status, created_at, updated_at)
		 VALUES (?, ?, ?, 'paste', ?, ?, ?, ?, ?, ?, ?)`,
		s.Title, s.Company, s.Status, savedStr, s.ExpiresAt, scoreVal, s.ScoreLetter, s.ScoreStatus, savedStr, savedStr,
	)
	if err != nil {
		t.Fatalf("insert seeded job: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}
	return id
}

func setJobRating(t *testing.T, dbPath string, jobID int64, score float64, letter string) {
	t.Helper()
	db := openE2EDB(t, dbPath)
	if _, err := db.Exec(
		`UPDATE jobs SET score = ?, score_letter = ?, score_status = 'scored' WHERE id = ?`,
		score, letter, jobID,
	); err != nil {
		t.Fatalf("update job rating: %v", err)
	}
}

func setJobFields(t *testing.T, dbPath string, jobID int64, savedAt time.Time, expiresAt string, score *float64, letter, scoreStatus string) {
	t.Helper()
	db := openE2EDB(t, dbPath)
	var scoreVal any
	if score != nil {
		scoreVal = *score
	}
	if _, err := db.Exec(
		`UPDATE jobs SET saved_at = ?, expires_at = ?, score = ?, score_letter = ?, score_status = ? WHERE id = ?`,
		savedAt.UTC().Format(time.RFC3339), expiresAt, scoreVal, letter, scoreStatus, jobID,
	); err != nil {
		t.Fatalf("update seeded job fields: %v", err)
	}
}

func getSetting(t *testing.T, dbPath, key string) (string, bool) {
	t.Helper()
	db := openE2EDB(t, dbPath)
	var val string
	err := db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false
	}
	if err != nil {
		t.Fatalf("query setting %q: %v", key, err)
	}
	return val, true
}

func setSetting(t *testing.T, dbPath, key, val string) {
	t.Helper()
	db := openE2EDB(t, dbPath)
	if _, err := db.Exec(
		`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, val,
	); err != nil {
		t.Fatalf("set setting %q: %v", key, err)
	}
}

func listAllSettings(t *testing.T, dbPath string) map[string]string {
	t.Helper()
	db := openE2EDB(t, dbPath)
	rows, err := db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		t.Fatalf("list settings: %v", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatalf("scan setting: %v", err)
		}
		out[k] = v
	}
	return out
}

func getLastDailyDate(t *testing.T, dbPath string) (string, string, bool) {
	t.Helper()
	for _, key := range []string{"notify_last_daily_date", "last_daily_alert_date"} {
		if v, ok := getSetting(t, dbPath, key); ok && v != "" {
			return key, v, true
		}
	}
	return "", "", false
}

func setLastDailyDate(t *testing.T, dbPath, dateStr string) {
	t.Helper()
	key, _, ok := getLastDailyDate(t, dbPath)
	if ok {
		setSetting(t, dbPath, key, dateStr)
		return
	}
	setSetting(t, dbPath, "notify_last_daily_date", dateStr)
}

type closingReminderRow struct {
	JobID     int64
	ExpiresAt string
	SentAt    string
}

func sentClosingReminders(t *testing.T, dbPath string) []closingReminderRow {
	t.Helper()
	db := openE2EDB(t, dbPath)
	rows, err := db.Query(`SELECT job_id, expires_at, sent_at FROM sent_closing_reminders ORDER BY job_id ASC`)
	if err != nil {
		t.Fatalf("query sent_closing_reminders: %v", err)
	}
	defer rows.Close()
	var out []closingReminderRow
	for rows.Next() {
		var r closingReminderRow
		if err := rows.Scan(&r.JobID, &r.ExpiresAt, &r.SentAt); err != nil {
			t.Fatalf("scan sent_closing_reminders: %v", err)
		}
		out = append(out, r)
	}
	return out
}

func assertSealedHexSecret(t *testing.T, dbPath, settingKey, plaintext string) string {
	t.Helper()
	val, ok := getSetting(t, dbPath, settingKey)
	if !ok || val == "" {
		t.Fatalf("expected non-empty sealed setting %q in DB", settingKey)
	}
	if strings.Contains(val, plaintext) {
		t.Fatalf("setting %q contains plaintext secret!", settingKey)
	}
	raw, err := hex.DecodeString(val)
	if err != nil {
		t.Fatalf("setting %q is not valid hex: %v", settingKey, err)
	}
	// AES-256-GCM uses a 12-byte nonce + ciphertext + 16-byte tag (>= 29 bytes for non-empty secret).
	if len(raw) <= 28 {
		t.Fatalf("setting %q decoded length=%d too short for AES-GCM blob", settingKey, len(raw))
	}
	return val
}

// --- Time Helpers ---

// dueScheduleTime returns an HH:MM string in now's location on the same calendar day
// guaranteed to be <= now (at 00:00, returns "00:00" so subtracting 1 minute does not wrap to "23:59").
func dueScheduleTime(now time.Time) string {
	if now.Hour() == 0 && now.Minute() == 0 {
		return "00:00"
	}
	return now.Add(-1 * time.Minute).Format("15:04")
}

// futureScheduleTime returns an HH:MM string in now's location later on the same calendar day
// (now + 15m if same calendar day, otherwise clamped to "23:59").
func futureScheduleTime(now time.Time) string {
	cand := now.Add(15 * time.Minute)
	if cand.Year() != now.Year() || cand.Month() != now.Month() || cand.Day() != now.Day() {
		return "23:59"
	}
	return cand.Format("15:04")
}

// safeNowForFutureSchedule avoids the 23:59 local minute so futureScheduleTime(now)
// is strictly greater than the child server's current HH:MM.
func safeNowForFutureSchedule(t *testing.T) time.Time {
	t.Helper()
	now := time.Now()
	for now.Hour() == 23 && now.Minute() >= 59 {
		time.Sleep(500 * time.Millisecond)
		now = time.Now()
	}
	return now
}

func expireOffsetDate(now time.Time, days int) string {
	target := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location()).AddDate(0, 0, days)
	return "expire:" + target.Format("2006-01-02")
}

func localTodayDate(now time.Time) string {
	return now.Format("2006-01-02")
}

func localYesterdayDate(now time.Time) string {
	y := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location()).AddDate(0, 0, -1)
	return y.Format("2006-01-02")
}

// --- SQLite & State Polling Helpers ---

func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", timeout, desc)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func waitForLastDailyDate(t *testing.T, dbPath, expected string, timeout time.Duration) (string, string) {
	t.Helper()
	dsn := dbPath + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open sqlite %s: %v", dbPath, err)
	}
	defer db.Close()

	var foundKey, foundVal string
	waitForCondition(t, timeout, fmt.Sprintf("last daily date == %q in %s", expected, dbPath), func() bool {
		for _, key := range []string{"notify_last_daily_date", "last_daily_alert_date"} {
			var val string
			err := db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
			if err == nil && val == expected {
				foundKey = key
				foundVal = val
				return true
			}
		}
		return false
	})
	return foundKey, foundVal
}

func waitForClosingReminders(t *testing.T, dbPath string, minCount int, timeout time.Duration) []closingReminderRow {
	t.Helper()
	dsn := dbPath + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open sqlite %s: %v", dbPath, err)
	}
	defer db.Close()

	var result []closingReminderRow
	waitForCondition(t, timeout, fmt.Sprintf(">= %d sent_closing_reminders rows in %s", minCount, dbPath), func() bool {
		rows, err := db.Query(`SELECT job_id, expires_at, sent_at FROM sent_closing_reminders ORDER BY job_id ASC`)
		if err != nil {
			return false
		}
		defer rows.Close()
		var cur []closingReminderRow
		for rows.Next() {
			var r closingReminderRow
			if err := rows.Scan(&r.JobID, &r.ExpiresAt, &r.SentAt); err != nil {
				return false
			}
			cur = append(cur, r)
		}
		if len(cur) >= minCount {
			result = cur
			return true
		}
		return false
	})
	return result
}

// --- Test TLS CA Helper ---

type testTLSBundle struct {
	CAFile    string
	TLSConfig *tls.Config
}

func newTestTLSBundle(t *testing.T) *testTLSBundle {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("gen ca key: %v", err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Braveduck E2E Test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create ca cert: %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse ca cert: %v", err)
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("gen leaf key: %v", err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create leaf cert: %v", err)
	}
	leafKeyDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		t.Fatalf("marshal leaf key: %v", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: leafKeyDER})
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})

	caFile := filepath.Join(t.TempDir(), "test-ca.pem")
	if err := os.WriteFile(caFile, caPEM, 0o644); err != nil {
		t.Fatalf("write ca pem: %v", err)
	}

	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("load x509 key pair: %v", err)
	}
	return &testTLSBundle{
		CAFile: caFile,
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{tlsCert},
			MinVersion:   tls.VersionTLS12,
		},
	}
}

// --- Mock HTTP Channel Servers ---

type capturedHTTPReq struct {
	Method   string
	Path     string
	RawQuery string
	Headers  http.Header
	Body     string
}

type mockHTTPChannel struct {
	Server *httptest.Server

	mu         sync.Mutex
	reqs       []capturedHTTPReq
	statusCode int
	respBody   string
	delay      time.Duration
	hijackEOF  bool
	redirectTo string
	notify     chan struct{}
}

func newMockHTTPChannel(t *testing.T) *mockHTTPChannel {
	t.Helper()
	m := &mockHTTPChannel{
		statusCode: http.StatusOK,
		respBody:   `{"ok":true}`,
		notify:     make(chan struct{}, 64),
	}
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)

		m.mu.Lock()
		delay := m.delay
		hijack := m.hijackEOF
		redir := m.redirectTo
		code := m.statusCode
		respBody := m.respBody
		m.mu.Unlock()

		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}

		reqCopy := capturedHTTPReq{
			Method:   r.Method,
			Path:     r.URL.Path,
			RawQuery: r.URL.RawQuery,
			Headers:  r.Header.Clone(),
			Body:     string(bodyBytes),
		}

		if hijack {
			m.mu.Lock()
			m.reqs = append(m.reqs, reqCopy)
			m.mu.Unlock()
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, err := hj.Hijack()
				if err == nil {
					_ = conn.Close()
					select {
					case m.notify <- struct{}{}:
					default:
					}
					return
				}
			}
		}
		if redir != "" {
			m.mu.Lock()
			m.reqs = append(m.reqs, reqCopy)
			m.mu.Unlock()
			http.Redirect(w, r, redir, http.StatusFound)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case m.notify <- struct{}{}:
			default:
			}
			return
		}
		m.mu.Lock()
		m.reqs = append(m.reqs, reqCopy)
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		if code != http.StatusNoContent {
			_, _ = w.Write([]byte(respBody))
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case m.notify <- struct{}{}:
		default:
		}
	}))
	t.Cleanup(m.Server.Close)
	return m
}

func (m *mockHTTPChannel) SetResponse(code int, body string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statusCode = code
	m.respBody = body
}

func (m *mockHTTPChannel) SetDelay(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.delay = d
}

func (m *mockHTTPChannel) SetHijackEOF(v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hijackEOF = v
}

func (m *mockHTTPChannel) SetRedirect(target string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.redirectTo = target
}

func (m *mockHTTPChannel) Requests() []capturedHTTPReq {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]capturedHTTPReq, len(m.reqs))
	copy(out, m.reqs)
	return out
}

func (m *mockHTTPChannel) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reqs = nil
}

func (m *mockHTTPChannel) WaitFor(t *testing.T, n int, timeout time.Duration) []capturedHTTPReq {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		reqs := m.Requests()
		if len(reqs) >= n {
			return reqs
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			t.Fatalf("mock HTTP server %s received %d request(s), wanted >= %d within %s", m.Server.URL, len(reqs), n, timeout)
		}
		select {
		case <-m.notify:
		case <-time.After(minDuration(rem, 100*time.Millisecond)):
		}
	}
}

// --- Mock zalo-bot Server (faithful /home/pkhang/zalo-bot/alerts.mjs state machine) ---

const zaloMaxBodyBytes = 64 * 1024

type mockZaloBot struct {
	Server *httptest.Server

	mu            sync.Mutex
	routes        map[string]string
	loggedIn      bool
	overrideCode  int
	overrideError string
	reqs          []capturedHTTPReq
	msgs          []string
	notify        chan struct{}
}

func newMockZaloBot(t *testing.T, routeTokens map[string]string) *mockZaloBot {
	t.Helper()
	z := &mockZaloBot{
		routes:   map[string]string{},
		loggedIn: true,
		notify:   make(chan struct{}, 64),
	}
	for k, v := range routeTokens {
		z.routes[k] = v
	}

	routeRE := regexp.MustCompile(`^/alerts/([\w-]+)$`)
	z.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/health" {
			z.mu.Lock()
			ok := z.loggedIn
			z.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"ok":false,"accounts":{"main":"stopped"}}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true,"accounts":{"main":"running"}}`))
			return
		}

		m := routeRE.FindStringSubmatch(r.URL.Path)
		if r.Method != http.MethodPost || m == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"POST /alerts/<route>"}`))
			return
		}
		route := m[1]

		bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, zaloMaxBodyBytes+1))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"read failed"}`))
			return
		}

		z.mu.Lock()
		z.reqs = append(z.reqs, capturedHTTPReq{
			Method:  r.Method,
			Path:    r.URL.Path,
			Headers: r.Header.Clone(),
			Body:    string(bodyBytes),
		})
		expectedTok, routeExists := z.routes[route]
		loggedIn := z.loggedIn
		ovCode := z.overrideCode
		ovErr := z.overrideError
		z.mu.Unlock()

		defer func() {
			select {
			case z.notify <- struct{}{}:
			default:
			}
		}()

		if !routeExists {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprintf(w, `{"error":"no route %q in alerts.json"}`, route)
			return
		}

		authHeader := r.Header.Get("Authorization")
		gotTok := ""
		if strings.HasPrefix(authHeader, "Bearer ") {
			gotTok = strings.TrimPrefix(authHeader, "Bearer ")
		}
		if subtle.ConstantTimeCompare([]byte(gotTok), []byte(expectedTok)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"bad token"}`))
			return
		}

		if len(bodyBytes) > zaloMaxBodyBytes {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_, _ = w.Write([]byte(`{"error":"body too large"}`))
			return
		}

		var parsed map[string]any
		if err := json.Unmarshal(bodyBytes, &parsed); err != nil || parsed == nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"body is not JSON"}`))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			return
		}

		if ovCode != 0 {
			w.WriteHeader(ovCode)
			if ovErr != "" {
				_, _ = fmt.Fprintf(w, `{"error":%q}`, ovErr)
			} else {
				_, _ = fmt.Fprintf(w, `{"error":"forced error %d"}`, ovCode)
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			return
		}
		if !loggedIn {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"Zalo account \"main\" is not logged in"}`))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			return
		}
		if msg, ok := parsed["msg"].(string); ok {
			z.mu.Lock()
			z.msgs = append(z.msgs, msg)
			z.mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}))
	t.Cleanup(z.Server.Close)
	return z
}

func (z *mockZaloBot) SetOverride(code int, errMsg string) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.overrideCode = code
	z.overrideError = errMsg
}

func (z *mockZaloBot) SetLoggedIn(v bool) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.loggedIn = v
}

func (z *mockZaloBot) SetRouteToken(route, token string) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.routes[route] = token
}

func (z *mockZaloBot) Requests() []capturedHTTPReq {
	z.mu.Lock()
	defer z.mu.Unlock()
	out := make([]capturedHTTPReq, len(z.reqs))
	copy(out, z.reqs)
	return out
}

func (z *mockZaloBot) Messages() []string {
	z.mu.Lock()
	defer z.mu.Unlock()
	out := make([]string, len(z.msgs))
	copy(out, z.msgs)
	return out
}

func (z *mockZaloBot) Reset() {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.reqs = nil
	z.msgs = nil
}

func (z *mockZaloBot) WaitForMessages(t *testing.T, n int, timeout time.Duration) []string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		msgs := z.Messages()
		if len(msgs) >= n {
			return msgs
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			t.Fatalf("zalo-bot %s received %d message(s), wanted >= %d within %s", z.Server.URL, len(msgs), n, timeout)
		}
		select {
		case <-z.notify:
		case <-time.After(minDuration(rem, 100*time.Millisecond)):
		}
	}
}

// --- Mock Telegram Bot API Server ---

type capturedTelegramMsg struct {
	Token  string
	Path   string
	ChatID string
	Text   string
}

type mockTelegram struct {
	Server *httptest.Server

	mu           sync.Mutex
	calls        []capturedTelegramMsg
	statusCode   int
	responseBody string
	echoURLOnErr bool
	notify       chan struct{}
}

func newMockTelegram(t *testing.T) *mockTelegram {
	t.Helper()
	tg := &mockTelegram{
		statusCode:   http.StatusOK,
		responseBody: `{"ok":true,"result":{"message_id":1}}`,
		notify:       make(chan struct{}, 64),
	}
	tgRE := regexp.MustCompile(`^/bot([^/]+)/sendMessage$`)
	tg.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		m := tgRE.FindStringSubmatch(r.URL.Path)
		if r.Method != http.MethodPost || m == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false,"description":"Not Found"}`))
			return
		}
		var payload struct {
			ChatID json.RawMessage `json:"chat_id"`
			Text   string          `json:"text"`
		}
		_ = json.Unmarshal(bodyBytes, &payload)
		chatID := strings.Trim(string(payload.ChatID), `"`)

		tg.mu.Lock()
		tg.calls = append(tg.calls, capturedTelegramMsg{
			Token:  m[1],
			Path:   r.URL.Path,
			ChatID: chatID,
			Text:   payload.Text,
		})
		code := tg.statusCode
		resp := tg.responseBody
		echoURL := tg.echoURLOnErr
		tg.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		if echoURL && code >= 400 {
			_, _ = fmt.Fprintf(w, `{"ok":false,"description":"upstream error at %s"}`, r.URL.Path)
		} else {
			_, _ = w.Write([]byte(resp))
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case tg.notify <- struct{}{}:
		default:
		}
	}))
	t.Cleanup(tg.Server.Close)
	return tg
}

func (tg *mockTelegram) SetResponse(code int, body string, echoURL bool) {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	tg.statusCode = code
	tg.responseBody = body
	tg.echoURLOnErr = echoURL
}

func (tg *mockTelegram) Calls() []capturedTelegramMsg {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	out := make([]capturedTelegramMsg, len(tg.calls))
	copy(out, tg.calls)
	return out
}

func (tg *mockTelegram) Reset() {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	tg.calls = nil
}

func (tg *mockTelegram) WaitFor(t *testing.T, n int, timeout time.Duration) []capturedTelegramMsg {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		calls := tg.Calls()
		if len(calls) >= n {
			return calls
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			t.Fatalf("telegram mock %s received %d call(s), wanted >= %d within %s", tg.Server.URL, len(calls), n, timeout)
		}
		select {
		case <-tg.notify:
		case <-time.After(minDuration(rem, 100*time.Millisecond)):
		}
	}
}

// --- Pure-Go Mock SMTP Server (Plain, STARTTLS, Implicit TLS, AUTH PLAIN/LOGIN) ---

type capturedEmail struct {
	MailFrom     string
	RcptTo       []string
	RawData      string
	Subject      string
	Body         string
	Headers      mail.Header
	AuthUser     string
	AuthPass     string
	UsedStartTLS bool
	UsedTLS      bool
}

type mockSMTPOpts struct {
	ImplicitTLS   bool
	AllowStartTLS bool
	TLSConfig     *tls.Config
	RequireAuth   bool
	WantUser      string
	WantPass      string
	FailAuthCode  int
	FailRcptCode  int
}

type mockSMTPServer struct {
	Host string
	Port int

	ln     net.Listener
	opts   mockSMTPOpts
	mu     sync.Mutex
	emails []capturedEmail
	notify chan struct{}
	closed chan struct{}
}

func startMockSMTP(t *testing.T, opts mockSMTPOpts) *mockSMTPServer {
	t.Helper()
	var (
		ln  net.Listener
		err error
	)
	if opts.ImplicitTLS {
		if opts.TLSConfig == nil {
			t.Fatal("mockSMTP ImplicitTLS requires TLSConfig")
		}
		ln, err = tls.Listen("tcp", "127.0.0.1:0", opts.TLSConfig)
	} else {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatalf("listen mock SMTP: %v", err)
	}
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)

	s := &mockSMTPServer{
		Host:   host,
		Port:   port,
		ln:     ln,
		opts:   opts,
		notify: make(chan struct{}, 64),
		closed: make(chan struct{}),
	}
	go s.serve()
	t.Cleanup(func() {
		close(s.closed)
		_ = ln.Close()
	})
	return s
}

func (s *mockSMTPServer) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *mockSMTPServer) handleConn(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))

	rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
	writeLine := func(line string) error {
		if _, err := rw.WriteString(line + "\r\n"); err != nil {
			return err
		}
		return rw.Flush()
	}

	_ = writeLine("220 localhost ESMTP BraveduckMock")

	var (
		authed       = !s.opts.RequireAuth
		authUser     string
		authPass     string
		usedStartTLS bool
		mailFrom     string
		rcptTo       []string
	)

	for {
		line, err := rw.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(line)

		switch {
		case strings.HasPrefix(upper, "EHLO"):
			_ = writeLine("250-localhost")
			if s.opts.AllowStartTLS && !usedStartTLS && !s.opts.ImplicitTLS {
				_ = writeLine("250-STARTTLS")
			}
			_ = writeLine("250 AUTH PLAIN LOGIN")
		case strings.HasPrefix(upper, "HELO"):
			_ = writeLine("250 localhost")
		case upper == "STARTTLS":
			if !s.opts.AllowStartTLS || s.opts.TLSConfig == nil {
				_ = writeLine("454 TLS not available")
				continue
			}
			_ = writeLine("220 Ready to start TLS")
			tlsConn := tls.Server(conn, s.opts.TLSConfig)
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			conn = tlsConn
			rw = bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
			usedStartTLS = true
		case strings.HasPrefix(upper, "AUTH PLAIN"):
			payload := strings.TrimSpace(line[len("AUTH PLAIN"):])
			if payload == "" {
				_ = writeLine("334 ")
				next, err := rw.ReadString('\n')
				if err != nil {
					return
				}
				payload = strings.TrimSpace(next)
			}
			decoded, err := base64.StdEncoding.DecodeString(payload)
			if err != nil {
				_ = writeLine("535 Invalid base64")
				continue
			}
			parts := bytes.Split(decoded, []byte{0})
			if len(parts) == 3 {
				authUser = string(parts[1])
				authPass = string(parts[2])
			}
			if s.opts.FailAuthCode != 0 {
				_ = writeLine(fmt.Sprintf("%d Authentication failed", s.opts.FailAuthCode))
				continue
			}
			if s.opts.RequireAuth && (authUser != s.opts.WantUser || authPass != s.opts.WantPass) {
				_ = writeLine("535 5.7.8 Authentication credentials invalid")
				continue
			}
			authed = true
			_ = writeLine("235 2.7.0 Authentication successful")
		case strings.HasPrefix(upper, "AUTH LOGIN"):
			_ = writeLine("334 VXNlcm5hbWU6")
			uLine, err := rw.ReadString('\n')
			if err != nil {
				return
			}
			uDec, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(uLine))
			_ = writeLine("334 UGFzc3dvcmQ6")
			pLine, err := rw.ReadString('\n')
			if err != nil {
				return
			}
			pDec, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(pLine))
			authUser, authPass = string(uDec), string(pDec)
			if s.opts.FailAuthCode != 0 {
				_ = writeLine(fmt.Sprintf("%d Authentication failed", s.opts.FailAuthCode))
				continue
			}
			if s.opts.RequireAuth && (authUser != s.opts.WantUser || authPass != s.opts.WantPass) {
				_ = writeLine("535 5.7.8 Authentication credentials invalid")
				continue
			}
			authed = true
			_ = writeLine("235 2.7.0 Authentication successful")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			if !authed {
				_ = writeLine("530 Authentication required")
				continue
			}
			mailFrom = strings.Trim(strings.TrimSpace(line[len("MAIL FROM:"):]), "<>")
			rcptTo = nil
			_ = writeLine("250 Ok")
		case strings.HasPrefix(upper, "RCPT TO:"):
			if s.opts.FailRcptCode != 0 {
				_ = writeLine(fmt.Sprintf("%d Mailbox unavailable", s.opts.FailRcptCode))
				continue
			}
			addr := strings.Trim(strings.TrimSpace(line[len("RCPT TO:"):]), "<>")
			rcptTo = append(rcptTo, addr)
			_ = writeLine("250 Ok")
		case upper == "DATA":
			_ = writeLine("354 End data with <CR><LF>.<CR><LF>")
			var dataBuf strings.Builder
			for {
				dl, err := rw.ReadString('\n')
				if err != nil {
					return
				}
				trimmed := strings.TrimRight(dl, "\r\n")
				if trimmed == "." {
					break
				}
				if strings.HasPrefix(trimmed, "..") {
					trimmed = trimmed[1:]
				}
				dataBuf.WriteString(trimmed)
				dataBuf.WriteString("\r\n")
			}
			raw := dataBuf.String()
			var hdrs mail.Header
			var subj, body string
			if msg, err := mail.ReadMessage(strings.NewReader(raw)); err == nil {
				hdrs = msg.Header
				subj = msg.Header.Get("Subject")
				b, _ := io.ReadAll(msg.Body)
				body = string(b)
			}
			s.mu.Lock()
			s.emails = append(s.emails, capturedEmail{
				MailFrom:     mailFrom,
				RcptTo:       append([]string(nil), rcptTo...),
				RawData:      raw,
				Subject:      subj,
				Body:         body,
				Headers:      hdrs,
				AuthUser:     authUser,
				AuthPass:     authPass,
				UsedStartTLS: usedStartTLS,
				UsedTLS:      s.opts.ImplicitTLS,
			})
			s.mu.Unlock()
			_ = writeLine("250 Ok: queued")
			select {
			case s.notify <- struct{}{}:
			default:
			}
		case upper == "RSET":
			mailFrom = ""
			rcptTo = nil
			_ = writeLine("250 Ok")
		case upper == "NOOP":
			_ = writeLine("250 Ok")
		case upper == "QUIT":
			_ = writeLine("221 Bye")
			return
		default:
			_ = writeLine("502 Command not implemented")
		}
	}
}

func (s *mockSMTPServer) Emails() []capturedEmail {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]capturedEmail, len(s.emails))
	copy(out, s.emails)
	return out
}

func (s *mockSMTPServer) WaitFor(t *testing.T, n int, timeout time.Duration) []capturedEmail {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		emails := s.Emails()
		if len(emails) >= n {
			return emails
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			t.Fatalf("mock SMTP 127.0.0.1:%d received %d email(s), wanted >= %d within %s", s.Port, len(emails), n, timeout)
		}
		select {
		case <-s.notify:
		case <-time.After(minDuration(rem, 100*time.Millisecond)):
		}
	}
}

// --- Miscellaneous Helpers ---

func writeAutheliaUsersFile(t *testing.T, path string, users map[string]bool) {
	t.Helper()
	var b strings.Builder
	b.WriteString("users:\n")
	for name, disabled := range users {
		fmt.Fprintf(&b, "  %s:\n    disabled: %t\n", name, disabled)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatalf("write users_database.yml: %v", err)
	}
}

func freeClosedPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral: %v", err)
	}
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()
	p, _ := strconv.Atoi(portStr)
	return p
}

func assertNoSecretLeak(t *testing.T, contextLabel, haystack string, secrets ...string) {
	t.Helper()
	for _, sec := range secrets {
		if sec != "" && strings.Contains(haystack, sec) {
			t.Fatalf("%s leaked secret %q in: %s", contextLabel, sec, haystack)
		}
	}
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
