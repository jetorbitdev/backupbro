package gdrive

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// The OAuth helper runs `rclone authorize drive` on the server. rclone
// listens on 127.0.0.1:53682 and sends the browser to Google; after consent
// Google redirects to http://127.0.0.1:53682/?state=…&code=…, which fails on
// the user's own machine because the panel may be opened remotely. The user
// pastes that address back, and the engine replays it locally so rclone
// exchanges the code and prints the token.

// DefaultLifetime is how long a login session (and its rclone process) lives.
const DefaultLifetime = 10 * time.Minute

const (
	pasteBegin = "Paste the following into your remote machine --->"
	pasteEnd   = "<---End paste"
)

var (
	// ErrSessionUnknown means the session ID is not the current session.
	ErrSessionUnknown = errors.New("Sesi login Google sudah habis. Mulai lagi.")
	// ErrSessionExpired means the session timed out or its rclone process ended.
	ErrSessionExpired = errors.New("Sesi login Google sudah habis. Mulai lagi.")
)

// AuthError is a login failure caused by Google or by what the user pasted.
type AuthError struct{ Reason string }

func (e *AuthError) Error() string { return e.Reason }

// Session is the API shape of a started login.
type Session struct {
	ID        string    `json:"sessionId"`
	AuthURL   string    `json:"authUrl"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Authorizer runs at most one login at a time.
type Authorizer struct {
	Bin      string        // rclone binary, default "rclone"
	Lifetime time.Duration // default DefaultLifetime

	extra map[string]string // extra authorize options (tests point token_url at a fake server)

	mu  sync.Mutex
	cur *authProc
}

type authProc struct {
	id      string
	state   string
	base    string // http://127.0.0.1:53682
	expires time.Time
	cancel  context.CancelFunc
	stdout  *syncBuf
	stderr  *syncBuf
	done    chan struct{}
}

func (p *authProc) stop() {
	p.cancel()
	<-p.done
}

func (p *authProc) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// noRedirect returns redirects as responses so the Google URL can be read
// from the Location header.
var noRedirect = &http.Client{
	Timeout:       15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Blob is the base64 option map passed to `rclone authorize drive`, the
// same form rclone config prints for headless setups.
func Blob(clientID string, extra map[string]string) string {
	m := map[string]string{"scope": Scope}
	if clientID = strings.TrimSpace(clientID); clientID != "" {
		m["client_id"] = clientID
	}
	for k, v := range extra {
		m[k] = v
	}
	raw, _ := json.Marshal(m)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func randomID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// authEnv drops inherited rclone settings and passes the client secret in
// the environment rather than on the command line, where any process on the
// server could read it.
func authEnv(clientSecret string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "RCLONE_") {
			env = append(env, kv)
		}
	}
	if s := strings.TrimSpace(clientSecret); s != "" {
		env = append(env, "RCLONE_DRIVE_CLIENT_SECRET="+s)
	}
	return env
}

// Start begins a login, ending any earlier one, and returns the Google
// consent URL.
func (a *Authorizer) Start(ctx context.Context, clientID, clientSecret string) (Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cur != nil {
		a.cur.stop()
		a.cur = nil
	}
	bin := a.Bin
	if bin == "" {
		bin = "rclone"
	}
	life := a.Lifetime
	if life <= 0 {
		life = DefaultLifetime
	}

	pctx, cancel := context.WithTimeout(context.Background(), life)
	p := &authProc{id: randomID(16), expires: time.Now().Add(life).UTC(), cancel: cancel,
		stdout: &syncBuf{}, stderr: &syncBuf{}, done: make(chan struct{})}
	cmd := exec.CommandContext(pctx, bin, "authorize", "drive", Blob(clientID, a.extra), "--auth-no-open-browser")
	cmd.Env = authEnv(clientSecret)
	cmd.Stdout, cmd.Stderr = p.stdout, p.stderr
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		cancel()
		if errors.Is(err, exec.ErrNotFound) {
			return Session{}, errors.New("program rclone tidak ditemukan di server ini")
		}
		return Session{}, fmt.Errorf("rclone tidak bisa dijalankan: %v", err)
	}
	go func() {
		_ = cmd.Wait()
		cancel()
		close(p.done)
	}()

	link, err := waitForLink(ctx, p)
	if err != nil {
		p.stop()
		return Session{}, err
	}
	p.base, p.state = link.base, link.state

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link.url, nil)
	if err != nil {
		p.stop()
		return Session{}, err
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		p.stop()
		return Session{}, fmt.Errorf("rclone tidak menjawab di %s: %v", link.base, err)
	}
	resp.Body.Close()
	authURL := resp.Header.Get("Location")
	if !strings.HasPrefix(authURL, "https://") && !strings.HasPrefix(authURL, "http://") {
		p.stop()
		return Session{}, fmt.Errorf("rclone tidak memberikan alamat login Google (HTTP %d)", resp.StatusCode)
	}
	a.cur = p
	return Session{ID: p.id, AuthURL: authURL, ExpiresAt: p.expires}, nil
}

type authLink struct{ url, base, state string }

var linkRe = regexp.MustCompile(`(https?://[^\s/"]+)/auth\?state=([A-Za-z0-9_-]+)`)

// parseAuthLink finds the local link rclone logs, e.g.
// "NOTICE: Please go to the following link: http://127.0.0.1:53682/auth?state=XXXX".
func parseAuthLink(stderr string) (authLink, bool) {
	m := linkRe.FindStringSubmatch(stderr)
	if m == nil {
		return authLink{}, false
	}
	return authLink{url: m[0], base: m[1], state: m[2]}, true
}

func waitForLink(ctx context.Context, p *authProc) (authLink, error) {
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if l, ok := parseAuthLink(p.stderr.String()); ok {
			return l, nil
		}
		select {
		case <-p.done:
			if l, ok := parseAuthLink(p.stderr.String()); ok {
				return l, nil
			}
			return authLink{}, startFailure(p.stderr.String())
		case <-ctx.Done():
			return authLink{}, ctx.Err()
		case <-deadline.C:
			return authLink{}, errors.New("rclone tidak menampilkan link login dalam 20 detik")
		case <-tick.C:
		}
	}
}

func startFailure(stderr string) error {
	msg := fatalLine(stderr)
	if strings.Contains(msg, "address already in use") {
		return errors.New("port 53682 di server sedang dipakai program lain (mungkin login rclone lain). Tutup program itu lalu coba lagi")
	}
	if msg == "" {
		msg = "rclone berhenti tanpa pesan"
	}
	return errors.New("rclone gagal memulai login: " + msg)
}

// fatalLine returns the first line of rclone's last "Fatal error:" message,
// or its last non-empty line.
func fatalLine(stderr string) string {
	if i := strings.LastIndex(stderr, "Fatal error:"); i >= 0 {
		line, _, _ := strings.Cut(stderr[i+len("Fatal error:"):], "\n")
		return strings.TrimSpace(line)
	}
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// ParseRedirect reads what the user pasted after consenting: the full
// http://127.0.0.1:53682/?state=…&code=… address, just its query string, or
// the bare code. state is empty when only the code was pasted.
func ParseRedirect(input string) (code, state string, err error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return "", "", &AuthError{"Tempel alamat dari address bar browser setelah login Google."}
	}
	qs := ""
	switch {
	case strings.Contains(s, "?"):
		_, qs, _ = strings.Cut(s, "?")
	case strings.Contains(s, "="):
		qs = s
	default:
		if u, err := url.QueryUnescape(s); err == nil {
			s = u
		}
		return s, "", nil
	}
	qs, _, _ = strings.Cut(qs, "#")
	q, perr := url.ParseQuery(qs)
	if perr != nil {
		return "", "", &AuthError{"Alamat yang ditempel tidak terbaca. Salin seluruh alamat dari address bar browser."}
	}
	if e := q.Get("error"); e != "" {
		if e == "access_denied" {
			return "", "", &AuthError{"Akses ke Google Drive ditolak di halaman Google. Ulangi dan pilih Izinkan (Allow)."}
		}
		return "", "", &AuthError{"Google menolak login: " + e}
	}
	code = strings.TrimSpace(q.Get("code"))
	if code == "" {
		return "", "", &AuthError{"Alamat yang ditempel tidak berisi kode dari Google. Salin seluruh alamat dari address bar browser setelah menekan Izinkan."}
	}
	return code, strings.TrimSpace(q.Get("state")), nil
}

// ParseToken extracts the token JSON from rclone's stdout. With an option
// blob rclone prints a base64 map {"client_id","client_secret","token"};
// older versions print the token JSON itself.
func ParseToken(stdout string) (string, error) {
	i := strings.Index(stdout, pasteBegin)
	if i < 0 {
		return "", errors.New("rclone tidak mencetak token")
	}
	rest := stdout[i+len(pasteBegin):]
	j := strings.Index(rest, pasteEnd)
	if j < 0 {
		return "", errors.New("keluaran token rclone terpotong")
	}
	body := strings.TrimSpace(rest[:j])
	raw := []byte(body)
	if !strings.HasPrefix(body, "{") {
		compact := strings.Join(strings.Fields(body), "")
		var err error
		for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
			if raw, err = enc.DecodeString(compact); err == nil {
				break
			}
		}
		if err != nil {
			return "", errors.New("keluaran token rclone tidak terbaca")
		}
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", errors.New("keluaran token rclone tidak terbaca")
	}
	if tok, ok := m["token"].(string); ok && tok != "" {
		return tok, nil
	}
	if _, ok := m["access_token"]; ok {
		return string(raw), nil
	}
	return "", errors.New("keluaran rclone tidak berisi token")
}

// Finish exchanges the pasted redirect for a token. The session ends when
// rclone has tried the exchange, whether it worked or not; a paste that is
// rejected before reaching rclone keeps it open.
func (a *Authorizer) Finish(ctx context.Context, id, redirect string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.cur
	if p == nil || id == "" || p.id != id {
		return "", ErrSessionUnknown
	}
	if p.exited() || time.Now().After(p.expires) {
		p.stop()
		a.cur = nil
		return "", ErrSessionExpired
	}
	code, state, err := ParseRedirect(redirect)
	if err != nil {
		return "", err
	}
	if state != "" && state != p.state {
		return "", &AuthError{"Alamat yang ditempel berasal dari login lain. Tempel alamat dari login yang terakhir dimulai."}
	}

	defer func() {
		p.stop()
		a.cur = nil
	}()
	cb := p.base + "/?state=" + url.QueryEscape(p.state) + "&code=" + url.QueryEscape(code)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cb, nil)
	if err != nil {
		return "", err
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		if p.exited() {
			return "", ErrSessionExpired
		}
		return "", fmt.Errorf("rclone tidak menjawab: %v", err)
	}
	resp.Body.Close()

	wait := time.NewTimer(60 * time.Second)
	defer wait.Stop()
	select {
	case <-p.done:
	case <-wait.C:
		return "", &AuthError{"Google tidak menjawab saat menukar kode login. Coba lagi."}
	case <-ctx.Done():
		return "", ctx.Err()
	}

	tok, perr := ParseToken(p.stdout.String())
	if perr != nil {
		return "", exchangeFailure(p.stderr.String())
	}
	if err := ValidToken(tok); err != nil {
		return "", &AuthError{"Google tidak memberikan refresh token. Cabut akses rclone di myaccount.google.com/permissions, lalu hubungkan ulang."}
	}
	return tok, nil
}

func exchangeFailure(stderr string) error {
	msg := fatalLine(stderr)
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "invalid_grant"):
		return &AuthError{"Kode dari Google tidak valid, kedaluwarsa, atau sudah dipakai. Mulai login lagi."}
	case strings.Contains(low, "invalid_client"), strings.Contains(low, "unauthorized_client"):
		return &AuthError{"Client ID atau client secret Google ditolak. Periksa lagi, atau kosongkan untuk memakai bawaan rclone."}
	case strings.Contains(low, "state doesn't match"):
		return &AuthError{"Alamat yang ditempel berasal dari login lain. Mulai login lagi."}
	case msg == "":
		return &AuthError{"Login Google gagal tanpa pesan dari rclone. Mulai login lagi."}
	}
	return &AuthError{"Login Google gagal: " + msg}
}

// Close ends the running login, if any.
func (a *Authorizer) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cur != nil {
		a.cur.stop()
		a.cur = nil
	}
}
