package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"backupbro/engine/internal/engine"
)

const defaultRestic = "/private/tmp/claude-501/-Volumes-Vibe-NVMe-D3V-backupBro/badba59b-a334-467a-89cd-72056e8b6517/scratchpad/bin/restic"

func newServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	bin := os.Getenv("RESTIC_BIN")
	if bin == "" {
		bin = defaultRestic
	}
	if _, err := exec.LookPath(bin); err != nil {
		t.Skip("restic tidak tersedia")
	}
	host := t.TempDir()
	os.MkdirAll(filepath.Join(host, "srv/app"), 0o755)
	os.WriteFile(filepath.Join(host, "srv/app/data.txt"), []byte("halo"), 0o644)
	e, err := engine.New(engine.Config{DataDir: t.TempDir(), HostRoot: host, TZ: "Asia/Jakarta", ResticBin: bin, Version: "test", ConfigDebounce: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	e.Start()
	t.Cleanup(func() { e.Close() })
	srv := httptest.NewServer(New(e, "token-uji"))
	t.Cleanup(srv.Close)
	return srv, host
}

func call(t *testing.T, srv *httptest.Server, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	if token != "" {
		req.Header.Set("X-Engine-Token", token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAPIFlow(t *testing.T) {
	srv, _ := newServer(t)
	if code, out := call(t, srv, "GET", "/v1/state", "", nil); code != 401 || out["code"] != "unauthorized" {
		t.Fatalf("tanpa token: %d %v", code, out)
	}
	if code, _ := call(t, srv, "GET", "/v1/state", "salah", nil); code != 401 {
		t.Fatalf("token salah: %d", code)
	}
	code, st := call(t, srv, "GET", "/v1/state", "token-uji", nil)
	if code != 200 || st["configured"] != false || st["recoveryKitConfirmedAt"] != nil {
		t.Fatalf("state: %d %v", code, st)
	}
	code, d := call(t, srv, "POST", "/v1/destinations", "token-uji", map[string]any{
		"name": "Lokal", "type": "local", "config": map[string]any{"path": filepath.Join(t.TempDir(), "repo")},
		"secrets": map[string]any{"repoPassword": ""}, "init": true,
	})
	if code != 201 || d["repoPasswordSet"] != true || d["check"].(map[string]any)["repoInitialized"] != true {
		t.Fatalf("buat tujuan: %d %v", code, d)
	}
	code, j := call(t, srv, "POST", "/v1/jobs", "token-uji", map[string]any{
		"name": "Aplikasi", "template": "files", "schedule": map[string]any{"cron": "0 */6 * * *"},
		"retention": map[string]any{"keepDaily": 7}, "sources": map[string]any{"paths": []string{"/srv/app"}},
		"destinationId": d["id"],
	})
	if code != 201 || j["schedule"].(map[string]any)["label"] != "Setiap 6 jam" || j["retention"].(map[string]any)["label"] != "7 hari terakhir" || j["enabled"] != true {
		t.Fatalf("buat jadwal: %d %v", code, j)
	}
	if j["sources"].(map[string]any)["databases"] == nil {
		t.Fatal("sources.databases harus array, bukan null")
	}
	code, r := call(t, srv, "POST", "/v1/jobs/"+j["id"].(string)+"/run", "token-uji", nil)
	if code != 202 || r["runId"] == "" {
		t.Fatalf("run: %d %v", code, r)
	}
	runID := r["runId"].(string)
	deadline := time.Now().Add(time.Minute)
	var run map[string]any
	for time.Now().Before(deadline) {
		_, run = call(t, srv, "GET", "/v1/runs/"+runID, "token-uji", nil)
		if s := run["status"]; s != "queued" && s != "running" {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if run["status"] != "success" || !strings.Contains(run["log"].(string), "Selesai") {
		t.Fatalf("run: %v", run)
	}
	_, runs := call(t, srv, "GET", "/v1/runs?jobId="+j["id"].(string), "token-uji", nil)
	if list := runs["runs"].([]any); len(list) != 1 || list[0].(map[string]any)["log"] != nil {
		t.Fatalf("daftar run: %v", runs)
	}
	_, pts := call(t, srv, "GET", "/v1/jobs/"+j["id"].(string)+"/points", "token-uji", nil)
	if pts["total"] != float64(1) {
		t.Fatalf("points: %v", pts)
	}
	_, ov := call(t, srv, "GET", "/v1/overview", "token-uji", nil)
	if ov["protection"].(map[string]any)["state"] != "ok" || len(ov["history"].(map[string]any)["days"].([]any)) != 7 {
		t.Fatalf("overview: %v", ov)
	}
	_, kit := call(t, srv, "GET", "/v1/recovery-kit", "token-uji", nil)
	if !strings.HasPrefix(kit["text"].(string), "BACKUPBRO RECOVERY KIT\n") || kit["destinationId"] != d["id"] {
		t.Fatalf("kit: %v", kit)
	}
	if code, out := call(t, srv, "DELETE", "/v1/destinations/"+d["id"].(string), "token-uji", nil); code != 409 || out["code"] != "in_use" {
		t.Fatalf("hapus tujuan terpakai: %d %v", code, out)
	}
	if code, out := call(t, srv, "POST", "/v1/recover/parse", "token-uji", map[string]any{"text": "halo"}); code != 400 || out["code"] != "invalid_kit" {
		t.Fatalf("kit rusak: %d %v", code, out)
	}
	if code, out := call(t, srv, "POST", "/v1/recovery-kit/email", "token-uji", nil); code != 400 || out["code"] != "smtp_not_configured" {
		t.Fatalf("email kit: %d %v", code, out)
	}
	if code, _ := call(t, srv, "DELETE", "/v1/jobs/"+j["id"].(string), "token-uji", nil); code != 204 {
		t.Fatalf("hapus jadwal: %d", code)
	}
	if code, out := call(t, srv, "GET", "/v1/jobs/tidakada", "token-uji", nil); code != 404 || out["code"] != "not_found" {
		t.Fatalf("404: %d %v", code, out)
	}
}

func TestGDriveAuthRoutes(t *testing.T) {
	e, err := engine.New(engine.Config{DataDir: t.TempDir(), HostRoot: t.TempDir(), TZ: "UTC", ResticBin: "restic", Version: "test", ConfigDebounce: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	srv := httptest.NewServer(New(e, "token-uji"))
	t.Cleanup(srv.Close)

	code, out := call(t, srv, "POST", "/v1/gdrive/auth/finish", "token-uji", map[string]any{"sessionId": "tidak-ada", "redirectUrl": "code=x"})
	if code != 404 || out["code"] != "gdrive_session_expired" || out["error"] != "Sesi login Google sudah habis. Mulai lagi." {
		t.Fatalf("sesi tak dikenal: %d %v", code, out)
	}
	if _, err := exec.LookPath("rclone"); err != nil {
		t.Skip("rclone tidak terpasang")
	}
	code, out = call(t, srv, "POST", "/v1/gdrive/auth/start", "token-uji", map[string]any{"clientId": "", "clientSecret": ""})
	if code == 503 && strings.Contains(out["error"].(string), "53682") {
		t.Skip("port 53682 sedang dipakai")
	}
	if code != 200 || !strings.HasPrefix(out["authUrl"].(string), "https://accounts.google.com/") || out["sessionId"] == "" {
		t.Fatalf("start: %d %v", code, out)
	}
	if _, err := time.Parse(time.RFC3339, out["expiresAt"].(string)); err != nil {
		t.Fatalf("expiresAt: %v", out["expiresAt"])
	}
	code, out2 := call(t, srv, "POST", "/v1/gdrive/auth/finish", "token-uji", map[string]any{"sessionId": out["sessionId"], "redirectUrl": "http://127.0.0.1:53682/?error=access_denied"})
	if code != 400 || out2["code"] != "gdrive_auth_failed" {
		t.Fatalf("ditolak: %d %v", code, out2)
	}
}
