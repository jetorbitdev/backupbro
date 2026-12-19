package check

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"backupbro/engine/internal/model"
)

// fakeRestServer mimics the parts of restic's rest-server the probe uses.
type fakeRestServer struct {
	appendOnly  bool
	initialized bool
	user, pass  string

	mu    sync.Mutex
	locks map[string]bool
}

func (f *fakeRestServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if u, p, ok := r.BasicAuth(); !ok || u != f.user || p != f.pass {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	name, ok := strings.CutPrefix(r.URL.Path, "/toko/")
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	switch {
	case name == "config" && r.Method == http.MethodHead:
		if !f.initialized {
			w.WriteHeader(http.StatusNotFound)
		}
	case strings.HasPrefix(name, "locks/") && r.Method == http.MethodPost:
		if !f.initialized {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		sum := sha256.Sum256(body)
		if hex.EncodeToString(sum[:]) != strings.TrimPrefix(name, "locks/") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.locks[name] = true
	case r.Method == http.MethodDelete:
		if f.appendOnly && !strings.HasPrefix(name, "locks/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !f.locks[name] {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.locks, name)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func runRest(t *testing.T, f *fakeRestServer, pass string) model.CheckResult {
	t.Helper()
	f.locks = map[string]bool{}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	cfg := model.DestConfig{URL: srv.URL + "/toko/", User: "backup"}
	return Run(context.Background(), model.DestRest, cfg, model.Secrets{"password": pass}, Options{Timeout: 5 * time.Second})
}

func TestRestNormal(t *testing.T) {
	f := &fakeRestServer{initialized: true, user: "backup", pass: "rahasia"}
	res := runRest(t, f, "rahasia")
	if !res.OK || !res.CanWrite || !res.CanRead || !res.CanDelete || !res.RepoInitialized {
		t.Fatalf("got %+v", res)
	}
	if res.AppendOnly || res.Immutable {
		t.Fatalf("should not be append-only: %+v", res)
	}
	if len(f.locks) != 0 {
		t.Fatalf("test lock left behind: %v", f.locks)
	}
}

func TestRestAppendOnly(t *testing.T) {
	f := &fakeRestServer{initialized: true, appendOnly: true, user: "backup", pass: "rahasia"}
	res := runRest(t, f, "rahasia")
	if !res.OK || !res.AppendOnly || !res.Immutable || res.CanDelete {
		t.Fatalf("got %+v", res)
	}
	if len(f.locks) != 0 {
		t.Fatalf("test lock left behind: %v", f.locks)
	}
	if !strings.Contains(strings.Join(res.Messages, " "), "append-only") {
		t.Fatalf("messages: %v", res.Messages)
	}
}

func TestRestUnauthorized(t *testing.T) {
	f := &fakeRestServer{initialized: true, user: "backup", pass: "rahasia"}
	res := runRest(t, f, "salah")
	if res.OK || !strings.Contains(res.Error, "Kredensial ditolak") || !strings.Contains(res.Error, "401") {
		t.Fatalf("got %+v", res)
	}
}

func TestRestNotInitialized(t *testing.T) {
	f := &fakeRestServer{user: "backup", pass: "rahasia"}
	res := runRest(t, f, "rahasia")
	if res.Error != "" || res.RepoInitialized || !res.CanRead || res.CanWrite || res.OK {
		t.Fatalf("got %+v", res)
	}
	if !strings.Contains(strings.Join(res.Messages, " "), "Repository belum dibuat") {
		t.Fatalf("messages: %v", res.Messages)
	}
}

func TestRestTimeout(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(block); srv.Close() })

	start := time.Now()
	res := Run(context.Background(), model.DestRest, model.DestConfig{URL: srv.URL + "/toko"}, nil, Options{Timeout: 200 * time.Millisecond})
	if res.OK || !strings.Contains(res.Error, "Waktu pemeriksaan habis") {
		t.Fatalf("got %+v", res)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("Run took %v", time.Since(start))
	}
}

func TestParseRestURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://host:8000/toko/":   "https://host:8000/toko",
		"rest:http://host:8000/a/b": "http://host:8000/a/b",
		" https://host/ ":           "https://host",
	} {
		got, err := parseRestURL(in)
		if err != nil || got != want {
			t.Errorf("parseRestURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "ftp://host/x", "host:8000/toko", "https://"} {
		if _, err := parseRestURL(in); err == nil {
			t.Errorf("parseRestURL(%q) should fail", in)
		}
	}
}
