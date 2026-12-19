package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSocketAndHealthcheck(t *testing.T) {
	data := t.TempDir()
	t.Setenv("BB_DATA", data)
	os.MkdirAll(filepath.Join(data, "run"), 0o700)
	token, err := loadOrCreateToken(filepath.Join(data, "engine.token"))
	if err != nil || len(token) != 64 {
		t.Fatalf("token: %q %v", token, err)
	}
	if again, _ := loadOrCreateToken(filepath.Join(data, "engine.token")); again != token {
		t.Fatal("token berubah")
	}
	if fi, _ := os.Stat(filepath.Join(data, "engine.token")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode token %v", fi.Mode().Perm())
	}
	// A stale socket file is replaced.
	os.WriteFile(socketPath(), nil, 0o600)
	ln, err := listenUnix(socketPath())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if fi, _ := os.Stat(socketPath()); fi.Mode().Perm() != 0o660 {
		t.Fatalf("mode socket %v", fi.Mode().Perm())
	}
	if _, err := listenUnix(socketPath()); err == nil || !strings.Contains(err.Error(), "sudah berjalan") {
		t.Fatalf("engine kedua harus ditolak: %v", err)
	}
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/health" || r.Header.Get("X-Engine-Token") != token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	if code := healthcheck(); code != 0 {
		t.Fatalf("healthcheck = %d", code)
	}
	os.WriteFile(filepath.Join(data, "engine.token"), []byte("salah\n"), 0o600)
	if code := healthcheck(); code != 1 {
		t.Fatalf("healthcheck dengan token salah = %d", code)
	}
}
