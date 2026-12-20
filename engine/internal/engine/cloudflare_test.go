package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"backupbro/engine/internal/cloudflare"
	"backupbro/engine/internal/model"
)

// fakeCF imitates the Cloudflare endpoints used by the R2 setup.
type fakeCF struct {
	mu        sync.Mutex
	accounts  []cloudflare.Account
	buckets   []string
	rules     []cloudflare.LockRule
	tokenBody map[string]any
	jurHeader string
	calls     []string
}

func (f *fakeCF) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		ok := func(result any) {
			json.NewEncoder(w).Encode(map[string]any{"success": true, "errors": []any{}, "result": result})
		}
		fail := func(status, code int, msg string) {
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []map[string]any{{"code": code, "message": msg}}})
		}
		if r.Header.Get("Authorization") != "Bearer setup-token" {
			fail(403, 10000, "Authentication error")
			return
		}
		if h := r.Header.Get("cf-r2-jurisdiction"); h != "" {
			f.jurHeader = h
		}
		p := r.URL.Path
		switch {
		case r.Method == "GET" && p == "/accounts":
			ok(f.accounts)
		case r.Method == "GET" && p == "/accounts/acc1/r2/buckets":
			var bs []map[string]string
			for _, b := range f.buckets {
				bs = append(bs, map[string]string{"name": b})
			}
			ok(map[string]any{"buckets": bs})
		case r.Method == "POST" && p == "/accounts/acc1/r2/buckets":
			var in map[string]string
			json.NewDecoder(r.Body).Decode(&in)
			for _, b := range f.buckets {
				if b == in["name"] {
					fail(409, 10004, "The bucket you tried to create already exists")
					return
				}
			}
			f.buckets = append(f.buckets, in["name"])
			ok(map[string]string{"name": in["name"]})
		case strings.HasSuffix(p, "/lock") && r.Method == "GET":
			ok(map[string]any{"rules": f.rules})
		case strings.HasSuffix(p, "/lock") && r.Method == "PUT":
			var in struct {
				Rules []cloudflare.LockRule `json:"rules"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			f.rules = in.Rules
			ok(map[string]any{})
		case r.Method == "GET" && p == "/accounts/acc1/tokens/permission_groups":
			ok([]map[string]any{
				{"id": "wrong", "name": "Workers R2 Storage Bucket Item Write", "scopes": []string{"com.cloudflare.api.account"}},
				{"id": "pg-write", "name": "Workers R2 Storage Bucket Item Write", "scopes": []string{"com.cloudflare.edge.r2.bucket"}},
			})
		case r.Method == "POST" && p == "/accounts/acc1/tokens":
			b, _ := io.ReadAll(r.Body)
			json.Unmarshal(b, &f.tokenBody)
			ok(map[string]string{"id": "tokid", "value": "token-value"})
		default:
			fail(404, 7003, "no route "+p)
		}
	}))
	t.Cleanup(srv.Close)
	old := cfBaseURL
	cfBaseURL = srv.URL
	t.Cleanup(func() { cfBaseURL = old })
	return srv
}

func stubReady(t *testing.T, err error) *model.DestConfig {
	var got model.DestConfig
	old := cfWaitReady
	cfWaitReady = func(_ context.Context, cfg model.DestConfig, sec model.Secrets) error {
		got = cfg
		if sec["accessKeyId"] != "tokid" || len(sec["secretAccessKey"]) != 64 {
			t.Errorf("kredensial: %v", sec)
		}
		return err
	}
	t.Cleanup(func() { cfWaitReady = old })
	return &got
}

func TestCloudflareInspect(t *testing.T) {
	e := newTestEngine(t, t.TempDir())
	f := &fakeCF{accounts: []cloudflare.Account{{ID: "acc1", Name: "Toko"}}, buckets: []string{"lama"}}
	f.serve(t)
	res, err := e.CloudflareInspect(context.Background(), CFInspectInput{Token: " setup-token "})
	if err != nil || res.AccountID != "acc1" || len(res.Buckets) != 1 || res.Buckets[0].Name != "lama" {
		t.Fatalf("%+v %v", res, err)
	}
	// An account without buckets must give [], not null (the panel maps it).
	f.buckets = nil
	res, err = e.CloudflareInspect(context.Background(), CFInspectInput{Token: "setup-token"})
	if raw, _ := json.Marshal(res); err != nil || !strings.Contains(string(raw), `"buckets":[]`) {
		t.Fatalf("%s %v", raw, err)
	}
	// Several accounts: the panel must pick one first.
	f.accounts = append(f.accounts, cloudflare.Account{ID: "acc2", Name: "Lain"})
	res, err = e.CloudflareInspect(context.Background(), CFInspectInput{Token: "setup-token"})
	if err != nil || res.AccountID != "" || len(res.Accounts) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	// Wrong token: a clear 400, not a 500.
	_, err = e.CloudflareInspect(context.Background(), CFInspectInput{Token: "salah", AccountID: "acc1"})
	var ee *Error
	if !errors.As(err, &ee) || ee.Code != "cloudflare_denied" || !strings.Contains(ee.Msg, "Workers R2 Storage") {
		t.Fatalf("%#v", err)
	}
}

func TestCloudflareSetup(t *testing.T) {
	e := newTestEngine(t, t.TempDir())
	f := &fakeCF{rules: []cloudflare.LockRule{{ID: "milik-user", Enabled: true, Condition: cloudflare.LockCondition{Type: "Indefinite"}}}}
	f.serve(t)
	got := stubReady(t, nil)

	res, err := e.CloudflareSetup(context.Background(), CFSetupInput{
		Token: "setup-token", AccountID: "acc1", Jurisdiction: "eu", Bucket: "backupbro-vps", Create: true, LocationHint: "apac", Prefix: "/vps-uji/", LockDays: 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || !res.Ready || res.Secrets["accessKeyId"] != "tokid" || res.Config["endpoint"] != "acc1.eu.r2.cloudflarestorage.com" ||
		res.Config["region"] != "auto" || res.Config["provider"] != "r2" || res.Config["prefix"] != "vps-uji" {
		t.Fatalf("%+v", res)
	}
	if got.Bucket != "backupbro-vps" || got.Prefix != "vps-uji" {
		t.Errorf("cek siap: %+v", got)
	}
	if f.jurHeader != "eu" {
		t.Errorf("header jurisdiksi: %q", f.jurHeader)
	}
	if len(f.rules) != 7 || f.rules[0].ID != "milik-user" || f.rules[1].Prefix != "vps-uji/config" {
		t.Errorf("aturan lock: %+v", f.rules)
	}
	pol := f.tokenBody["policies"].([]any)[0].(map[string]any)
	res0 := pol["resources"].(map[string]any)
	if _, ok := res0["com.cloudflare.edge.r2.bucket.acc1_eu_backupbro-vps"]; !ok || pol["permission_groups"].([]any)[0].(map[string]any)["id"] != "pg-write" {
		t.Errorf("policy token: %+v", pol)
	}
	if name := f.tokenBody["name"].(string); !strings.Contains(name, "vps-uji") || !strings.Contains(name, "backupbro-vps") {
		t.Errorf("nama token: %s", name)
	}

	// Second run on the existing bucket: no error, lock rules replaced, not duplicated.
	stubReady(t, errors.New("belum aktif"))
	res, err = e.CloudflareSetup(context.Background(), CFSetupInput{Token: "setup-token", AccountID: "acc1", Jurisdiction: "eu", Bucket: "backupbro-vps", Create: true, Prefix: "vps-uji", LockDays: 60})
	if err != nil || res.Created || res.Ready || len(f.rules) != 7 || f.rules[1].Condition.MaxAgeSeconds != 60*86400 {
		t.Fatalf("%+v %v %+v", res, err, f.rules)
	}
	if !strings.Contains(strings.Join(res.Messages, " "), "Uji koneksi") {
		t.Errorf("pesan: %v", res.Messages)
	}
}

func TestCloudflareSetupValidation(t *testing.T) {
	e := newTestEngine(t, t.TempDir())
	for _, in := range []CFSetupInput{
		{Token: "", AccountID: "a", Bucket: "abc"},
		{Token: "x", AccountID: "", Bucket: "abc"},
		{Token: "x", AccountID: "a", Bucket: "Bad_Name"},
		{Token: "x", AccountID: "a", Bucket: "abc", Jurisdiction: "us"},
		{Token: "x", AccountID: "a", Bucket: "abc", LockDays: -1},
		{Token: "x", AccountID: "a", Bucket: "abc", LocationHint: "mars"},
	} {
		var ee *Error
		if _, err := e.CloudflareSetup(context.Background(), in); !errors.As(err, &ee) || ee.Status != 400 {
			t.Errorf("%+v → %v", in, err)
		}
	}
}
