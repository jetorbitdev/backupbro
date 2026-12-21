package gdrive

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"

	"backupbro/engine/internal/model"
)

const sampleToken = `{"access_token":"ya29.x","token_type":"Bearer","refresh_token":"1//rt","expiry":"2026-12-21T14:42:45.680577+07:00","expires_in":3599}`

func TestRcloneValues(t *testing.T) {
	got := RcloneValues(model.DestConfig{Path: "backupbro/vps"}, model.Secrets{"token": " " + sampleToken + "\n"})
	want := map[string]string{"TYPE": "drive", "SCOPE": "drive.file", "TOKEN": sampleToken, "USE_TRASH": "false"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s = %q, harap %q", k, got[k], v)
		}
	}

	got = RcloneValues(model.DestConfig{RootFolderID: "root123", TeamDrive: "0AB", ClientID: "cid.apps.googleusercontent.com"},
		model.Secrets{"token": sampleToken, "clientSecret": "csecret"})
	for k, v := range map[string]string{"CLIENT_ID": "cid.apps.googleusercontent.com", "CLIENT_SECRET": "csecret", "ROOT_FOLDER_ID": "root123", "TEAM_DRIVE": "0AB"} {
		if got[k] != v {
			t.Fatalf("%s = %q, harap %q", k, got[k], v)
		}
	}
}

func TestValidToken(t *testing.T) {
	if err := ValidToken(sampleToken); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "abc", `{"access_token":"x"}`, `{"refresh_token":""}`, `["refresh_token"]`, `"x"`} {
		if err := ValidToken(bad); !errors.Is(err, ErrBadToken) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestFriendly(t *testing.T) {
	cases := map[string]string{
		`couldn't fetch token: invalid_grant: maybe token expired? - try refreshing with "rclone config reconnect gd:"`: "Hubungkan ulang",
		`googleapi: Error 403: The user's Drive storage quota has been exceeded., storageQuotaExceeded`:                 "penuh",
		`googleapi: Error 403: User Rate Limit Exceeded., userRateLimitExceeded`:                                        "rate limit",
		`dial tcp: lookup www.googleapis.com: no such host`:                                                             "koneksi internet",
	}
	for in, want := range cases {
		got, ok := Friendly(in)
		if !ok || !strings.Contains(got, want) {
			t.Errorf("%q → %q %v", in, got, ok)
		}
	}
	if _, ok := Friendly("something else"); ok {
		t.Error("pesan asing tidak boleh dikenali")
	}
}

func TestBlob(t *testing.T) {
	if b := Blob("", nil); b != "eyJzY29wZSI6ImRyaXZlLmZpbGUifQ" {
		t.Fatalf("blob: %s", b)
	}
	raw, err := base64.RawURLEncoding.DecodeString(Blob(" cid ", map[string]string{"token_url": "http://x"}))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil || m["scope"] != "drive.file" || m["client_id"] != "cid" || m["token_url"] != "http://x" || m["client_secret"] != "" {
		t.Fatalf("blob: %s %v", raw, err)
	}
}

func TestParseRedirect(t *testing.T) {
	cases := []struct{ in, code, state string }{
		{"http://127.0.0.1:53682/?state=abcDEF_-1&code=4/0AanRRrt-xyz&scope=https://www.googleapis.com/auth/drive.file", "4/0AanRRrt-xyz", "abcDEF_-1"},
		{"  http://127.0.0.1:53682/?state=s1&code=4%2F0Aan&scope=x#frag \n", "4/0Aan", "s1"},
		{"127.0.0.1:53682/?code=c1&state=s2", "c1", "s2"},
		{"?state=s3&code=c3", "c3", "s3"},
		{"state=s4&code=c4", "c4", "s4"},
		{"code=c5", "c5", ""},
		{"4/0AanRRrt-bare", "4/0AanRRrt-bare", ""},
		{"4%2F0Aan", "4/0Aan", ""},
	}
	for _, c := range cases {
		code, state, err := ParseRedirect(c.in)
		if err != nil || code != c.code || state != c.state {
			t.Errorf("%q → %q %q %v", c.in, code, state, err)
		}
	}
	for _, bad := range []string{"", "   ", "http://127.0.0.1:53682/?state=s1", "http://127.0.0.1:53682/?error=access_denied&state=s1", "error=server_error"} {
		_, _, err := ParseRedirect(bad)
		var ae *AuthError
		if !errors.As(err, &ae) || ae.Reason == "" {
			t.Errorf("%q: harap AuthError, dapat %v", bad, err)
		}
	}
	if _, _, err := ParseRedirect("http://127.0.0.1:53682/?error=access_denied"); !strings.Contains(err.Error(), "ditolak") {
		t.Errorf("access_denied: %v", err)
	}
}

// Captured from rclone v1.76 `rclone authorize drive <blob> --auth-no-open-browser`.
const sampleStderr = `2026/12/21 13:42:16 NOTICE: Make sure your Redirect URL is set to "http://127.0.0.1:53682/" in your custom config.
2026/12/21 13:42:16 NOTICE: Please go to the following link: http://127.0.0.1:53682/auth?state=iE9BL2eogORKHSAaSFVRSQ
2026/12/21 13:42:16 NOTICE: Log in and authorize rclone for access
2026/12/21 13:42:16 NOTICE: Waiting for code...
`

const sampleStdout = `Paste the following into your remote machine --->
eyJjbGllbnRfaWQiOiIiLCJjbGllbnRfc2VjcmV0IjoiIiwidG9rZW4iOiJ7XCJhY2Nlc3NfdG9rZW5cIjpcInlhMjkueFwiLFwidG9rZW5fdHlwZVwiOlwiQmVhcmVyXCIsXCJyZWZyZXNoX3Rva2VuXCI6XCIxLy9ydFwiLFwiZXhwaXJ5XCI6XCIyMDI2LTEyLTIxVDE0OjQyOjQ1LjY4MDU3NyswNzowMFwiLFwiZXhwaXJlc19pblwiOjM1OTl9In0
<---End paste
`

func TestParseAuthLink(t *testing.T) {
	l, ok := parseAuthLink(sampleStderr)
	if !ok || l.url != "http://127.0.0.1:53682/auth?state=iE9BL2eogORKHSAaSFVRSQ" || l.base != "http://127.0.0.1:53682" || l.state != "iE9BL2eogORKHSAaSFVRSQ" {
		t.Fatalf("%+v %v", l, ok)
	}
	if _, ok := parseAuthLink("NOTICE: Waiting for code...\n"); ok {
		t.Fatal("tanpa link harus gagal")
	}
}

func TestParseToken(t *testing.T) {
	tok, err := ParseToken(sampleStdout)
	if err != nil || tok != sampleToken {
		t.Fatalf("%q %v", tok, err)
	}
	// Older rclone prints the token JSON itself.
	tok, err = ParseToken("Paste the following into your remote machine --->\n" + sampleToken + "\n<---End paste\n")
	if err != nil || tok != sampleToken {
		t.Fatalf("plain: %q %v", tok, err)
	}
	for _, bad := range []string{"", "Paste the following into your remote machine --->\nabc", "Paste the following into your remote machine --->\n!!!\n<---End paste", "Paste the following into your remote machine --->\neyJhIjoiYiJ9\n<---End paste"} {
		if _, err := ParseToken(bad); err == nil {
			t.Errorf("%q harus gagal", bad)
		}
	}
}

func TestExchangeFailure(t *testing.T) {
	stderr := sampleStderr + "2026/12/21 13:42:50 NOTICE: Fatal error: failed to get token: oauth2: \"invalid_grant\" \"Bad Request\"\n"
	if err := exchangeFailure(stderr); !strings.Contains(err.Error(), "sudah dipakai") {
		t.Fatal(err)
	}
	if err := startFailure("NOTICE: Fatal error: failed to start auth webserver: listen tcp 127.0.0.1:53682: bind: address already in use\n"); !strings.Contains(err.Error(), "53682") {
		t.Fatal(err)
	}
}

func TestFinishUnknownSession(t *testing.T) {
	a := &Authorizer{}
	if _, err := a.Finish(context.Background(), "nope", "code=x"); !errors.Is(err, ErrSessionUnknown) {
		t.Fatal(err)
	}
}

// TestAuthorizeWithRclone runs the real rclone authorize. Only the token
// endpoint is replaced by a local fake, so Google is never contacted.
func TestAuthorizeWithRclone(t *testing.T) {
	bin, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone tidak terpasang")
	}
	if l, err := net.Listen("tcp", "127.0.0.1:53682"); err != nil {
		t.Skip("port 53682 sedang dipakai")
	} else {
		l.Close()
	}
	var gotBody url.Values
	var gotSecret string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody, _ = url.ParseQuery(string(b))
		gotSecret = gotBody.Get("client_secret")
		if _, p, ok := r.BasicAuth(); ok {
			gotSecret = p
		}
		w.Header().Set("Content-Type", "application/json")
		if gotBody.Get("code") == "bad" {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"invalid_grant","error_description":"Bad Request"}`)
			return
		}
		io.WriteString(w, `{"access_token":"ya29.fake","token_type":"Bearer","refresh_token":"1//fake","expires_in":3599}`)
	}))
	defer fake.Close()

	a := &Authorizer{Bin: bin, extra: map[string]string{"token_url": fake.URL + "/token"}}
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	s, err := a.Start(ctx, "my-client.apps.googleusercontent.com", "my-secret")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s.AuthURL, "https://accounts.google.com/") || !strings.Contains(s.AuthURL, "drive.file") ||
		!strings.Contains(s.AuthURL, "client_id=my-client.apps.googleusercontent.com") || s.ID == "" || time.Until(s.ExpiresAt) < 9*time.Minute {
		t.Fatalf("session: %+v", s)
	}
	u, _ := url.Parse(s.AuthURL)
	state := u.Query().Get("state")

	// A paste from another login is refused without ending the session.
	if _, err := a.Finish(ctx, s.ID, "http://127.0.0.1:53682/?state=other&code=x"); err == nil || !strings.Contains(err.Error(), "login lain") {
		t.Fatalf("state lain: %v", err)
	}
	tok, err := a.Finish(ctx, s.ID, "http://127.0.0.1:53682/?state="+state+"&code=4/good&scope=x")
	if err != nil {
		t.Fatal(err)
	}
	if ValidToken(tok) != nil || !strings.Contains(tok, "1//fake") {
		t.Fatalf("token: %s", tok)
	}
	// The client secret travels via the environment, not argv.
	if gotBody.Get("code") != "4/good" || gotSecret != "my-secret" {
		t.Fatalf("token endpoint: %v secret %q", gotBody, gotSecret)
	}
	if _, err := a.Finish(ctx, s.ID, "code=again"); !errors.Is(err, ErrSessionUnknown) {
		t.Fatalf("sesi selesai harus hilang: %v", err)
	}

	// A code Google rejects ends the session with a readable reason.
	s, err = a.Start(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Finish(ctx, s.ID, "bad")
	var ae *AuthError
	if !errors.As(err, &ae) || !strings.Contains(ae.Reason, "tidak valid") {
		t.Fatalf("kode ditolak: %v", err)
	}

	// Starting again replaces the previous session.
	s1, err := a.Start(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := a.Start(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Finish(ctx, s1.ID, "code=x"); !errors.Is(err, ErrSessionUnknown) {
		t.Fatalf("sesi lama harus tidak dikenal: %v", err)
	}
	a.Close()
	if _, err := a.Finish(ctx, s2.ID, "code=x"); !errors.Is(err, ErrSessionUnknown) {
		t.Fatalf("setelah Close: %v", err)
	}
}

func TestSessionExpires(t *testing.T) {
	bin, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone tidak terpasang")
	}
	if l, err := net.Listen("tcp", "127.0.0.1:53682"); err != nil {
		t.Skip("port 53682 sedang dipakai")
	} else {
		l.Close()
	}
	a := &Authorizer{Bin: bin, Lifetime: 1500 * time.Millisecond}
	defer a.Close()
	s, err := a.Start(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	if _, err := a.Finish(context.Background(), s.ID, "code=x"); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("harap kedaluwarsa: %v", err)
	}
}
