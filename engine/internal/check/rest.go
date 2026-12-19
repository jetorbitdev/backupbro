package check

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"backupbro/engine/internal/model"
)

// probeRest checks a restic rest-server. rest-server has no endpoint that
// reports permissions, so they are inferred:
//
//   - HEAD <url>/config: 200 means the repository exists and is readable,
//     404 means the server is reachable but the repository has not been
//     created yet (reads still work), 401/403 means the credentials are
//     rejected.
//   - POST <url>/locks/<sha256 of body>: rest-server verifies that object
//     names are the SHA-256 of their content, so the name is derived from
//     the body. A 2xx means writes work. Lock files may be deleted even in
//     append-only mode, so the test lock is removed right away.
//   - DELETE <url>/data/<random id>: with --append-only, rest-server answers
//     403 to every non-lock delete before looking the object up. Otherwise a
//     missing object yields 404 (or 200), which means deletes are allowed.
func probeRest(ctx context.Context, cfg model.DestConfig, sec model.Secrets, opt Options, res *model.CheckResult) error {
	base, err := parseRestURL(cfg.URL)
	if err != nil {
		return err
	}
	c := &restClient{
		http: &http.Client{Timeout: opt.Timeout},
		base: base,
		user: cfg.User,
		pass: sec["password"],
	}

	code, err := c.do(ctx, http.MethodHead, "config", nil)
	if err != nil {
		return c.connectErr(ctx, err)
	}
	switch code {
	case http.StatusOK:
		res.RepoInitialized = true
		res.CanRead = true
	case http.StatusNotFound:
		res.CanRead = true
	case http.StatusUnauthorized, http.StatusForbidden:
		return credentialsRejected(code)
	default:
		return fmt.Errorf("rest-server menjawab HTTP %d untuk %s/config.", code, base)
	}

	body := testContent()
	sum := sha256.Sum256(body)
	lock := "locks/" + hex.EncodeToString(sum[:])
	code, err = c.do(ctx, http.MethodPost, lock, body)
	if err != nil {
		return c.connectErr(ctx, err)
	}
	switch {
	case code >= 200 && code < 300:
		res.CanWrite = true
		code, err := c.do(ctx, http.MethodDelete, lock, nil)
		if err != nil {
			return c.connectErr(ctx, err)
		}
		if code >= 300 && code != http.StatusNotFound {
			say(res, "File lock uji %s tidak bisa dihapus (HTTP %d). Hapus manual agar restic tidak terganggu.", lock, code)
		}
	case code == http.StatusUnauthorized:
		return credentialsRejected(code)
	case !res.RepoInitialized && (code == http.StatusNotFound || code == http.StatusInternalServerError):
		say(res, "Repository belum dibuat; izin tulis dicek lagi setelah repository dibuat.")
	case code == http.StatusForbidden:
		fail(res, "Akun ini tidak punya izin menulis ke repository (HTTP 403).")
	default:
		fail(res, fmt.Sprintf("Menulis ke repository gagal (HTTP %d).", code))
	}

	code, err = c.do(ctx, http.MethodDelete, "data/"+randomHex(32), nil)
	if err != nil {
		return c.connectErr(ctx, err)
	}
	switch code {
	case http.StatusForbidden:
		res.AppendOnly = true
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound:
		res.CanDelete = true
	case http.StatusUnauthorized:
		return credentialsRejected(code)
	default:
		say(res, "Mode append-only tidak bisa dipastikan (HTTP %d).", code)
	}

	res.Immutable = res.AppendOnly
	switch {
	case res.AppendOnly:
		say(res, "rest-server berjalan dalam mode append-only. Backup tidak bisa dihapus dari VM ini.")
	case res.CanDelete:
		say(res, "rest-server tidak dalam mode append-only: penyerang yang menguasai VM bisa menghapus backup. Jalankan rest-server dengan --append-only.")
	}
	return nil
}

type restClient struct {
	http       *http.Client
	base       string
	user, pass string
}

func (c *restClient) do(ctx context.Context, method, name string, body []byte) (int, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/"+name, r)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	if c.user != "" {
		req.SetBasicAuth(c.user, c.pass)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, nil
}

func (c *restClient) connectErr(ctx context.Context, err error) error {
	host := c.base
	if u, perr := url.Parse(c.base); perr == nil {
		host = u.Host
	}
	return connectErr(ctx, host, err)
}

func credentialsRejected(code int) error {
	return fmt.Errorf("Kredensial ditolak oleh rest-server (HTTP %d). Periksa user dan password.", code)
}

// parseRestURL validates the repository URL and returns it without a
// trailing slash. A restic-style "rest:" prefix is accepted.
func parseRestURL(raw string) (string, error) {
	raw = strings.TrimPrefix(strings.TrimSpace(raw), "rest:")
	if raw == "" {
		return "", errors.New("URL rest-server wajib diisi, misalnya https://backup.example.com:8000/toko.")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("URL rest-server tidak valid: %q. Gunakan format https://host:8000/nama-repo.", raw)
	}
	u.RawQuery, u.Fragment = "", ""
	return strings.TrimRight(u.String(), "/"), nil
}
