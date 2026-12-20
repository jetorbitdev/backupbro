package cloudflare

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestS3Credentials(t *testing.T) {
	id, secret := S3Credentials(Token{ID: "abc123", Value: "token-value"})
	// printf token-value | sha256sum
	if id != "abc123" || secret != "e6c02a5742ea9d4de588eb9b9de7bed43dc17011552186bed3e98b2c5958ff4a" {
		t.Fatalf("%s %s", id, secret)
	}
}

func TestEndpointsAndResources(t *testing.T) {
	if got := R2Endpoint("acc", ""); got != "acc.r2.cloudflarestorage.com" {
		t.Error(got)
	}
	if got := R2Endpoint("acc", "eu"); got != "acc.eu.r2.cloudflarestorage.com" {
		t.Error(got)
	}
	if got := BucketResource("acc", "", "b"); got != "com.cloudflare.edge.r2.bucket.acc_default_b" {
		t.Error(got)
	}
	for name, ok := range map[string]bool{"backupbro-vps1": true, "ab": false, "-ab": false, "Abc": false, "a_b": false} {
		if ValidBucketName(name) != ok {
			t.Errorf("%s: %v", name, !ok)
		}
	}
}

func TestMergeLockRules(t *testing.T) {
	other := LockRule{ID: "milik-user", Enabled: true, Condition: LockCondition{Type: "Indefinite"}}
	rules := MergeLockRules([]LockRule{other}, "/vps1/", 30)
	if len(rules) != 1+len(lockedParts) || rules[0].ID != "milik-user" {
		t.Fatalf("%+v", rules)
	}
	seen := map[string]bool{}
	for _, r := range rules[1:] {
		if !strings.HasPrefix(r.Prefix, "vps1/") || r.Condition.MaxAgeSeconds != 30*86400 || !r.Enabled || r.Condition.Type != "Age" {
			t.Errorf("aturan: %+v", r)
		}
		if strings.Contains(r.Prefix, "locks") {
			t.Errorf("locks/ tidak boleh dikunci: %+v", r)
		}
		seen[r.Prefix] = true
	}
	if !seen["vps1/data/"] || !seen["vps1/.backupbro-check/"] || !seen["vps1/config"] {
		t.Errorf("prefix: %v", seen)
	}
	// Re-running with another retention replaces our rules, keeps the user's.
	again := MergeLockRules(rules, "vps1", 60)
	if len(again) != len(rules) || again[1].Condition.MaxAgeSeconds != 60*86400 {
		t.Fatalf("%+v", again)
	}
	// Another prefix gets its own rules.
	if n := len(MergeLockRules(again, "", 30)); n != len(again)+len(lockedParts) {
		t.Fatalf("prefix lain: %d", n)
	}
	if root := MergeLockRules(nil, "", 7); root[0].Prefix != "config" {
		t.Fatalf("root: %+v", root[0])
	}
	if off := MergeLockRules(again, "vps1", 0); len(off) != 1 {
		t.Fatalf("days 0 harus menghapus aturan BackupBro: %+v", off)
	}
}

func TestClientErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
		} else {
			w.WriteHeader(http.StatusForbidden)
		}
		json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []map[string]any{{"code": 10000, "message": "Authentication error"}}})
	}))
	defer srv.Close()
	c := New(" tok ")
	c.BaseURL = srv.URL
	_, err := c.Accounts(context.Background())
	ae, ok := err.(*APIError)
	if !ok || !ae.Unauthorized() || ae.Code != 10000 {
		t.Fatalf("%#v", err)
	}
}
