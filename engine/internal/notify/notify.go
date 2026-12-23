// Package notify delivers backup notifications to Telegram, email, Discord,
// generic webhooks and healthchecks.io-style ping URLs.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"backupbro/engine/internal/model"
)

// HTTPClient is used for every outgoing HTTP request of this package.
var HTTPClient = &http.Client{Timeout: 15 * time.Second}

// TelegramAPI is the Telegram Bot API base URL.
var TelegramAPI = "https://api.telegram.org"

// Channel names.
const (
	ChannelTelegram = "telegram"
	ChannelEmail    = "email"
	ChannelDiscord  = "discord"
	ChannelWebhook  = "webhook"
)

var allChannels = []string{ChannelTelegram, ChannelEmail, ChannelDiscord, ChannelWebhook}

const (
	telegramMaxLen = 4096
	discordMaxLen  = 2000
	maxRespBody    = 64 << 10
)

// Message is a channel-agnostic notification. Text is plain text (may contain newlines).
type Message struct {
	Event   string // "run" | "verify" | "restore-test" | "test" | "recovery-kit"
	Success bool
	Warning bool // successful, but needs attention: also sent to "failures" channels
	Title   string
	Text    string
	Data    any // JSON-serialisable payload for webhook
}

// Result is the delivery outcome for one channel.
type Result struct {
	Channel string `json:"channel"`
	OK      bool   `json:"ok"`
	Error   string `json:"error"`
}

// Send delivers msg to channels. channels empty = all enabled channels among
// telegram, email, discord, webhook. When respectMode is true a channel with
// mode "failures" is skipped for successful messages without a warning (no Result for skipped).
// A channel named explicitly but disabled or unconfigured yields a failed Result.
func Send(ctx context.Context, cfg model.Notifications, sec model.NotifySecrets, msg Message, channels []string, respectMode bool) []Result {
	explicit := len(channels) > 0
	if !explicit {
		channels = allChannels
	}

	type job struct {
		idx  int
		send func() error
	}
	results := make([]Result, 0, len(channels))
	var jobs []job
	seen := map[string]bool{}

	for _, ch := range channels {
		ch = strings.ToLower(strings.TrimSpace(ch))
		if seen[ch] {
			continue
		}
		seen[ch] = true

		enabled, mode, ok := channelState(cfg, ch)
		if !ok {
			results = append(results, Result{Channel: ch, Error: "Saluran notifikasi tidak dikenal"})
			continue
		}
		if !enabled {
			if explicit {
				results = append(results, Result{Channel: ch, Error: channelLabel(ch) + " belum diaktifkan"})
			}
			continue
		}
		if respectMode && msg.Success && !msg.Warning && mode == "failures" {
			continue
		}
		if err := checkConfigured(cfg, sec, ch); err != nil {
			results = append(results, Result{Channel: ch, Error: err.Error()})
			continue
		}

		results = append(results, Result{Channel: ch})
		var send func() error
		switch ch {
		case ChannelTelegram:
			send = func() error { return sendTelegram(ctx, cfg.Telegram, sec.Telegram["botToken"], msg) }
		case ChannelEmail:
			send = func() error {
				return SendEmail(ctx, cfg.Email, sec.Email["smtpPassword"], msg.Title, msg.Text, nil)
			}
		case ChannelDiscord:
			send = func() error { return sendDiscord(ctx, sec.Discord["webhookUrl"], msg) }
		case ChannelWebhook:
			send = func() error { return sendWebhook(ctx, cfg.Webhook.URL, sec.Webhook["secret"], msg) }
		}
		jobs = append(jobs, job{idx: len(results) - 1, send: send})
	}

	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := j.send(); err != nil {
				results[j.idx].Error = err.Error()
			} else {
				results[j.idx].OK = true
			}
		}()
	}
	wg.Wait()
	return results
}

func channelState(cfg model.Notifications, ch string) (enabled bool, mode string, ok bool) {
	switch ch {
	case ChannelTelegram:
		return cfg.Telegram.Enabled, cfg.Telegram.Mode, true
	case ChannelEmail:
		return cfg.Email.Enabled, cfg.Email.Mode, true
	case ChannelDiscord:
		return cfg.Discord.Enabled, cfg.Discord.Mode, true
	case ChannelWebhook:
		return cfg.Webhook.Enabled, cfg.Webhook.Mode, true
	}
	return false, "", false
}

func channelLabel(ch string) string {
	switch ch {
	case ChannelTelegram:
		return "Telegram"
	case ChannelEmail:
		return "Email"
	case ChannelDiscord:
		return "Discord"
	case ChannelWebhook:
		return "Webhook"
	}
	return ch
}

func checkConfigured(cfg model.Notifications, sec model.NotifySecrets, ch string) error {
	switch ch {
	case ChannelTelegram:
		if sec.Telegram["botToken"] == "" {
			return errors.New("Token bot Telegram belum diisi")
		}
		if strings.TrimSpace(cfg.Telegram.ChatID) == "" {
			return errors.New("Chat ID Telegram belum diisi")
		}
	case ChannelEmail:
		if strings.TrimSpace(cfg.Email.SMTPHost) == "" {
			return errors.New("Server SMTP belum diisi")
		}
		if strings.TrimSpace(cfg.Email.To) == "" {
			return errors.New("Alamat email tujuan belum diisi")
		}
	case ChannelDiscord:
		if sec.Discord["webhookUrl"] == "" {
			return errors.New("URL webhook Discord belum diisi")
		}
	case ChannelWebhook:
		if strings.TrimSpace(cfg.Webhook.URL) == "" {
			return errors.New("URL webhook belum diisi")
		}
	}
	return nil
}

// chatText renders the message for chat channels (Telegram, Discord).
func chatText(msg Message) string {
	var prefix string
	switch msg.Event {
	case "run", "verify", "restore-test":
		if msg.Success {
			prefix = "✅ "
		} else {
			prefix = "❌ "
		}
	case "test":
		prefix = "🔔 "
	}
	s := prefix + msg.Title
	if msg.Text != "" {
		s += "\n\n" + msg.Text
	}
	return s
}

// truncate cuts s to at most n runes, marking the cut with an ellipsis.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

func sendTelegram(ctx context.Context, cfg model.TelegramConfig, token string, msg Message) error {
	payload, _ := json.Marshal(map[string]any{
		"chat_id":                  strings.TrimSpace(cfg.ChatID),
		"text":                     truncate(chatText(msg), telegramMaxLen),
		"disable_web_page_preview": true,
	})
	endpoint := strings.TrimRight(TelegramAPI, "/") + "/bot" + token + "/sendMessage"
	status, body, err := postJSON(ctx, endpoint, payload, nil)
	if err != nil {
		return scrub(transportError("Telegram", err), token)
	}
	var resp struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(body, &resp)
	if status/100 == 2 && resp.OK {
		return nil
	}
	if resp.Description != "" {
		return scrub(fmt.Errorf("Telegram menolak pesan: %s", resp.Description), token)
	}
	return fmt.Errorf("Telegram menolak pesan (HTTP %d)", status)
}

func sendDiscord(ctx context.Context, webhookURL string, msg Message) error {
	payload, _ := json.Marshal(map[string]any{
		"content": truncate(chatText(msg), discordMaxLen),
		// Job names or error text must never ping @everyone.
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
	status, body, err := postJSON(ctx, webhookURL, payload, nil)
	if err != nil {
		return scrub(transportError("Discord", err), webhookURL)
	}
	if status/100 == 2 {
		return nil
	}
	var resp struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &resp)
	if resp.Message != "" {
		return scrub(fmt.Errorf("Discord menolak pesan (HTTP %d): %s", status, resp.Message), webhookURL)
	}
	return fmt.Errorf("Discord menolak pesan (HTTP %d)", status)
}

func sendWebhook(ctx context.Context, target, secret string, msg Message) error {
	payload, err := json.Marshal(map[string]any{
		"event":   msg.Event,
		"success": msg.Success,
		"title":   msg.Title,
		"text":    msg.Text,
		"data":    msg.Data,
		"time":    time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return errors.New("Gagal menyusun isi webhook")
	}
	headers := map[string]string{}
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(payload)
		headers["X-BackupBro-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	status, _, err := postJSON(ctx, target, payload, headers)
	if err != nil {
		return scrub(transportError("webhook", err), target, secret)
	}
	if status/100 != 2 {
		return fmt.Errorf("Webhook membalas dengan status HTTP %d", status)
	}
	return nil
}

func postJSON(ctx context.Context, target string, payload []byte, headers map[string]string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, errInvalidURL
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "BackupBro")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := HTTPClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxRespBody))
	return resp.StatusCode, body, nil
}

var errInvalidURL = errors.New("URL tidak valid")

// transportError turns a network failure into a short Indonesian message.
// *url.Error is unwrapped so the request URL (which may carry a bot token or
// a Discord webhook path) never reaches the user.
func transportError(service string, err error) error {
	if errors.Is(err, errInvalidURL) {
		return fmt.Errorf("URL %s tidak valid", service)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("Pengiriman ke %s dibatalkan", service)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return fmt.Errorf("Waktu habis saat menghubungi %s", service)
		}
		err = ue.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("Waktu habis saat menghubungi %s", service)
	}
	return fmt.Errorf("Tidak dapat menghubungi %s: %v", service, err)
}

// scrub removes any secret from err's message as a last line of defence.
func scrub(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	s := err.Error()
	changed := false
	for _, sec := range secrets {
		if len(sec) >= 4 && strings.Contains(s, sec) {
			s = strings.ReplaceAll(s, sec, "***")
			changed = true
		}
	}
	if !changed {
		return err
	}
	return errors.New(s)
}
