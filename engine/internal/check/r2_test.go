package check

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"backupbro/engine/internal/model"
)

// fakeR2 is a minimal S3 server that behaves like an R2 bucket: no Object
// Lock API, and with locked=true every delete is refused the way R2 bucket
// lock rules refuse it.
func fakeR2(t *testing.T, locked bool) (*httptest.Server, *int) {
	t.Helper()
	var mu sync.Mutex
	objects := map[string][]byte{}
	lockCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		s3err := func(status int, code string) {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(status)
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>%s</Message></Error>`, code, code)
		}
		if _, ok := r.URL.Query()["object-lock"]; ok {
			lockCalls++
			s3err(http.StatusNotImplemented, "NotImplemented")
			return
		}
		key := r.URL.Path
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			if strings.HasPrefix(r.Header.Get("X-Amz-Content-Sha256"), "STREAMING-") {
				b = decodeAWSChunked(b)
			}
			objects[key] = b
			w.Header().Set("ETag", `"d41d8cd98f00b204e9800998ecf8427e"`)
		case http.MethodGet, http.MethodHead:
			b, ok := objects[key]
			if !ok {
				if r.Method == http.MethodHead {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				s3err(http.StatusNotFound, "NoSuchKey")
				return
			}
			w.Header().Set("ETag", `"d41d8cd98f00b204e9800998ecf8427e"`)
			w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
			w.Header().Set("Content-Length", fmt.Sprint(len(b)))
			if r.Method == http.MethodGet {
				w.Write(b)
			}
		case http.MethodDelete:
			if locked {
				s3err(http.StatusForbidden, "ObjectLockedByBucketPolicy")
				return
			}
			delete(objects, key)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &lockCalls
}

// decodeAWSChunked strips aws-chunked framing ("<hex>;chunk-signature=…\r\n<data>\r\n").
func decodeAWSChunked(b []byte) []byte {
	var out []byte
	for len(b) > 0 {
		line, rest, ok := strings.Cut(string(b), "\r\n")
		if !ok {
			break
		}
		size, _ := strconv.ParseInt(strings.SplitN(line, ";", 2)[0], 16, 64)
		if size == 0 || int(size) > len(rest) {
			break
		}
		out = append(out, rest[:size]...)
		b = []byte(strings.TrimPrefix(rest[size:], "\r\n"))
	}
	return out
}

func r2Probe(t *testing.T, locked bool) (model.CheckResult, int) {
	srv, lockCalls := fakeR2(t, locked)
	cfg := model.DestConfig{Endpoint: srv.URL, Bucket: "backup", Prefix: "vps1", Provider: "r2"}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res := Run(ctx, model.DestS3, cfg, model.Secrets{"accessKeyId": "k", "secretAccessKey": "s"}, Options{})
	return res, *lockCalls
}

func TestR2BucketLock(t *testing.T) {
	res, lockCalls := r2Probe(t, true)
	if !res.OK || !res.CanWrite || !res.CanRead || res.CanDelete || !res.Immutable {
		t.Fatalf("hasil: %+v", res)
	}
	if lockCalls != 0 {
		t.Errorf("API Object Lock dipanggil %d kali untuk R2", lockCalls)
	}
	if !strings.Contains(strings.Join(res.Messages, " "), "Bucket lock R2 aktif") {
		t.Errorf("pesan: %v", res.Messages)
	}
}

func TestR2WithoutLock(t *testing.T) {
	res, _ := r2Probe(t, false)
	if !res.OK || !res.CanDelete || res.Immutable {
		t.Fatalf("hasil: %+v", res)
	}
	msgs := strings.Join(res.Messages, " ")
	if !strings.Contains(msgs, "Bucket lock rules") || strings.Contains(msgs, "application key") {
		t.Errorf("pesan: %v", res.Messages)
	}
}

func TestIsR2(t *testing.T) {
	for ep, want := range map[string]bool{
		"0123abcd.r2.cloudflarestorage.com":    true,
		"0123abcd.eu.r2.cloudflarestorage.com": true,
		"s3.us-west-004.backblazeb2.com":       false,
	} {
		if got := (model.DestConfig{Endpoint: ep, Provider: "other"}).IsR2(); got != want {
			t.Errorf("%s: %v", ep, got)
		}
	}
	if got := clientRegion(model.DestConfig{Endpoint: "x.r2.cloudflarestorage.com"}); got != "auto" {
		t.Errorf("region: %q", got)
	}
}
