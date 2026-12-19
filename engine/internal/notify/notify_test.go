package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"backupbro/engine/internal/model"
)

func useTelegram(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	old := TelegramAPI
	TelegramAPI = srv.URL
	t.Cleanup(func() { TelegramAPI = old })
}

func TestTelegramSend(t *testing.T) {
	var gotPath string
	var got map[string]any
	useTelegram(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&got)
		io.WriteString(w, `{"ok":true,"result":{}}`)
	})

	cfg := model.Notifications{Telegram: model.TelegramConfig{Enabled: true, ChatID: "42", Mode: "all"}}
	sec := model.NotifySecrets{Telegram: model.Secrets{"botToken": "123:ABC"}}
	msg := Message{Event: "run", Success: false, Title: "Backup gagal: Web", Text: "Penyebab: disk penuh"}

	res := Send(context.Background(), cfg, sec, msg, nil, true)
	if len(res) != 1 || !res[0].OK || res[0].Channel != "telegram" {
		t.Fatalf("results = %+v", res)
	}
	if gotPath != "/bot123:ABC/sendMessage" {
		t.Errorf("path = %q", gotPath)
	}
	if got["chat_id"] != "42" || got["disable_web_page_preview"] != true {
		t.Errorf("payload = %v", got)
	}
	if want := "❌ Backup gagal: Web\n\nPenyebab: disk penuh"; got["text"] != want {
		t.Errorf("text = %q, want %q", got["text"], want)
	}
}

func TestTelegramErrorHidesToken(t *testing.T) {
	useTelegram(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`)
	})
	cfg := model.TelegramConfig{Enabled: true, ChatID: "1"}
	err := sendTelegram(context.Background(), cfg, "999:SECRET", TestMessage("vps"))
	if err == nil || !strings.Contains(err.Error(), "chat not found") {
		t.Fatalf("err = %v", err)
	}

	TelegramAPI = "http://127.0.0.1:1" // nothing listens here
	err = sendTelegram(context.Background(), cfg, "999:SECRET", TestMessage("vps"))
	if err == nil {
		t.Fatal("expected connection error")
	}
	if strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "/bot") {
		t.Errorf("error leaks token: %v", err)
	}
}

func TestDiscordSend(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	msg := Message{Event: "test", Success: true, Title: "Uji", Text: strings.Repeat("x", 3000)}
	if err := sendDiscord(context.Background(), srv.URL+"/api/webhooks/1/tok", msg); err != nil {
		t.Fatal(err)
	}
	content, _ := got["content"].(string)
	if !strings.HasPrefix(content, "🔔 Uji") {
		t.Errorf("content prefix = %q", content[:20])
	}
	if n := len([]rune(content)); n != 2000 {
		t.Errorf("content length = %d, want 2000", n)
	}
}

func TestDiscordErrorHidesURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"message":"Unknown Webhook","code":10015}`)
	}))
	defer srv.Close()
	hook := srv.URL + "/api/webhooks/1/supersecret"
	err := sendDiscord(context.Background(), hook, TestMessage("vps"))
	if err == nil || !strings.Contains(err.Error(), "404") || strings.Contains(err.Error(), "supersecret") {
		t.Fatalf("err = %v", err)
	}
}

func TestWebhookSignature(t *testing.T) {
	var body []byte
	var hdr http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		hdr = r.Header
	}))
	defer srv.Close()

	cfg := model.Notifications{Webhook: model.WebhookConfig{Enabled: true, URL: srv.URL, Mode: "all"}}
	sec := model.NotifySecrets{Webhook: model.Secrets{"secret": "s3cr3t"}}
	msg := Message{Event: "verify", Success: true, Title: "Cek OK", Text: "baik", Data: map[string]int{"n": 1}}

	res := Send(context.Background(), cfg, sec, msg, []string{"webhook"}, false)
	if len(res) != 1 || !res[0].OK {
		t.Fatalf("results = %+v", res)
	}
	mac := hmac.New(sha256.New, []byte("s3cr3t"))
	mac.Write(body)
	if want := "sha256=" + hex.EncodeToString(mac.Sum(nil)); hdr.Get("X-BackupBro-Signature") != want {
		t.Errorf("signature = %q, want %q", hdr.Get("X-BackupBro-Signature"), want)
	}
	if hdr.Get("Content-Type") != "application/json" || hdr.Get("User-Agent") != "BackupBro" {
		t.Errorf("headers = %v", hdr)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"event", "success", "title", "text", "data", "time"} {
		if _, ok := payload[k]; !ok {
			t.Errorf("payload missing %q: %s", k, body)
		}
	}
	if payload["event"] != "verify" || payload["success"] != true {
		t.Errorf("payload = %s", body)
	}
}

func TestWebhookNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-BackupBro-Signature") != "" {
			t.Error("signature sent without secret")
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	err := sendWebhook(context.Background(), srv.URL, "", TestMessage("vps"))
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("err = %v", err)
	}
}

func TestPing(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/broken") {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	if err := Ping(ctx, srv.URL+"/abc", false); err != nil {
		t.Fatal(err)
	}
	if err := Ping(ctx, srv.URL+"/abc/", true); err != nil {
		t.Fatal(err)
	}
	if err := Ping(ctx, srv.URL+"/abc", true); err != nil {
		t.Fatal(err)
	}
	if err := Ping(ctx, srv.URL+"/broken", false); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("err = %v", err)
	}
	want := []string{"GET /abc", "GET /abc/fail", "GET /abc/fail", "GET /broken"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Errorf("paths = %v, want %v", paths, want)
	}
}

func TestSendRespectsFailuresMode(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/bot") {
			io.WriteString(w, `{"ok":true}`)
		}
	}))
	defer srv.Close()
	old := TelegramAPI
	TelegramAPI = srv.URL
	defer func() { TelegramAPI = old }()

	cfg := model.Notifications{
		Telegram: model.TelegramConfig{Enabled: true, ChatID: "1", Mode: "all"},
		Discord:  model.DiscordConfig{Enabled: true, Mode: "failures"},
		Webhook:  model.WebhookConfig{Enabled: false, URL: srv.URL + "/hook", Mode: "all"},
	}
	sec := model.NotifySecrets{
		Telegram: model.Secrets{"botToken": "t"},
		Discord:  model.Secrets{"webhookUrl": srv.URL + "/discord"},
	}

	ok := Message{Event: "run", Success: true, Title: "Backup berhasil: Web"}
	res := Send(context.Background(), cfg, sec, ok, nil, true)
	if len(res) != 1 || res[0].Channel != "telegram" || !res[0].OK {
		t.Fatalf("success results = %+v", res)
	}

	fail := Message{Event: "run", Success: false, Title: "Backup gagal: Web"}
	res = Send(context.Background(), cfg, sec, fail, nil, true)
	if len(res) != 2 || res[0].Channel != "telegram" || res[1].Channel != "discord" || !res[0].OK || !res[1].OK {
		t.Fatalf("failure results = %+v", res)
	}

	// Without respectMode (e.g. the test button) failures-only channels fire too.
	res = Send(context.Background(), cfg, sec, ok, nil, false)
	if len(res) != 2 {
		t.Fatalf("no-respect results = %+v", res)
	}
	if hits["/discord"] != 2 || hits["/hook"] != 0 {
		t.Errorf("hits = %v", hits)
	}
}

func TestSendExplicitDisabledOrUnconfigured(t *testing.T) {
	cfg := model.Notifications{
		Telegram: model.TelegramConfig{Enabled: false},
		Discord:  model.DiscordConfig{Enabled: true},
	}
	res := Send(context.Background(), cfg, model.NotifySecrets{}, TestMessage("vps"), []string{"telegram", "discord", "sms"}, false)
	if len(res) != 3 {
		t.Fatalf("results = %+v", res)
	}
	for _, r := range res {
		if r.OK || r.Error == "" {
			t.Errorf("expected failure: %+v", r)
		}
	}
	if res[0].Error != "Telegram belum diaktifkan" {
		t.Errorf("telegram error = %q", res[0].Error)
	}
	if res[1].Error != "URL webhook Discord belum diisi" {
		t.Errorf("discord error = %q", res[1].Error)
	}

	// Implicit selection silently skips disabled channels.
	if res := Send(context.Background(), cfg, model.NotifySecrets{}, TestMessage("vps"), nil, false); len(res) != 1 || res[0].Channel != "discord" {
		t.Errorf("implicit results = %+v", res)
	}
}
