package engine

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"backupbro/engine/internal/model"
	"backupbro/engine/internal/notify"
)

func defaultNotifications() model.Notifications {
	return model.Notifications{
		Telegram:     model.TelegramConfig{Mode: "all"},
		Email:        model.EmailConfig{SMTPPort: 587, TLS: "starttls", Mode: "failures"},
		Discord:      model.DiscordConfig{Mode: "failures"},
		Webhook:      model.WebhookConfig{Mode: "all"},
		Healthchecks: model.HealthchecksConfig{GraceHours: 26},
		Events:       model.NotifyEvents{StorageLow: true, RestoreTest: true},
	}
}

func keysOf(s model.Secrets, keys ...string) []string {
	out := []string{}
	for _, k := range keys {
		if s[k] != "" {
			out = append(out, k)
		}
	}
	return out
}

func notifView(n model.Notifications, sec model.NotifySecrets) model.Notifications {
	n.Telegram.SecretsSet = keysOf(sec.Telegram, "botToken")
	n.Email.SecretsSet = keysOf(sec.Email, "smtpPassword")
	n.Discord.SecretsSet = keysOf(sec.Discord, "webhookUrl")
	n.Webhook.SecretsSet = keysOf(sec.Webhook, "secret")
	return n
}

// Notifications is GET /v1/notifications.
func (e *Engine) Notifications() (model.Notifications, error) {
	n, sec, err := e.store.GetNotifications(defaultNotifications())
	return notifView(n, sec), err
}

// NotificationsInput is the body of PUT /v1/notifications.
type NotificationsInput struct {
	model.Notifications
	Secrets model.NotifySecrets `json:"secrets"`
}

func validMode(m string) string {
	if m == "failures" {
		return m
	}
	return "all"
}

// UpdateNotifications is PUT /v1/notifications.
func (e *Engine) UpdateNotifications(in NotificationsInput) (model.Notifications, error) {
	old, sec, err := e.store.GetNotifications(defaultNotifications())
	if err != nil {
		return model.Notifications{}, err
	}
	n := in.Notifications
	n.Telegram.Mode = validMode(n.Telegram.Mode)
	n.Email.Mode = validMode(n.Email.Mode)
	n.Discord.Mode = validMode(n.Discord.Mode)
	n.Webhook.Mode = validMode(n.Webhook.Mode)
	switch n.Email.TLS {
	case "starttls", "tls", "none":
	default:
		n.Email.TLS = "starttls"
	}
	if n.Email.SMTPPort == 0 {
		n.Email.SMTPPort = 587
	}
	if n.Healthchecks.GraceHours <= 0 {
		n.Healthchecks.GraceHours = 26
	}
	n.Healthchecks.URL = strings.TrimSpace(n.Healthchecks.URL)
	if n.Healthchecks.URL != "" && !strings.HasPrefix(n.Healthchecks.URL, "http") {
		return model.Notifications{}, badRequest("URL ping harus diawali http:// atau https://")
	}
	if n.Webhook.URL != "" && !strings.HasPrefix(n.Webhook.URL, "http") {
		return model.Notifications{}, badRequest("URL webhook harus diawali http:// atau https://")
	}
	// Ping state is owned by the engine.
	n.Healthchecks.LastPingAt, n.Healthchecks.LastPingOK = old.Healthchecks.LastPingAt, old.Healthchecks.LastPingOK
	sec.Telegram = mergeSecrets(sec.Telegram, in.Secrets.Telegram)
	sec.Email = mergeSecrets(sec.Email, in.Secrets.Email)
	sec.Discord = mergeSecrets(sec.Discord, in.Secrets.Discord)
	sec.Webhook = mergeSecrets(sec.Webhook, in.Secrets.Webhook)
	if err := e.store.SaveNotifications(n, sec); err != nil {
		return model.Notifications{}, err
	}
	e.configChanged()
	return notifView(n, sec), nil
}

// TestNotifications is POST /v1/notifications/test.
func (e *Engine) TestNotifications(ctx context.Context, channel string) ([]notify.Result, error) {
	n, sec, err := e.store.GetNotifications(defaultNotifications())
	if err != nil {
		return nil, err
	}
	var channels []string
	if channel != "" && channel != "healthchecks" {
		channels = []string{channel}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	results := []notify.Result{}
	if channel != "healthchecks" {
		results = append(results, notify.Send(ctx, n, sec, notify.TestMessage(e.Hostname()), channels, false)...)
	}
	if (channel == "" && n.Healthchecks.Enabled && n.Healthchecks.URL != "") || channel == "healthchecks" {
		r := notify.Result{Channel: "healthchecks", OK: true}
		if n.Healthchecks.URL == "" {
			r.OK, r.Error = false, "URL ping belum diisi"
		} else if err := e.ping(ctx, false); err != nil {
			r.OK, r.Error = false, err.Error()
		}
		results = append(results, r)
	}
	return results, nil
}

func (e *Engine) ping(ctx context.Context, fail bool) error {
	n, sec, err := e.store.GetNotifications(defaultNotifications())
	if err != nil || n.Healthchecks.URL == "" {
		return err
	}
	perr := notify.Ping(ctx, n.Healthchecks.URL, fail)
	now := time.Now().UTC()
	ok := perr == nil
	// Re-read so a concurrent PUT is not overwritten with stale config.
	if n2, sec2, err := e.store.GetNotifications(defaultNotifications()); err == nil {
		n, sec = n2, sec2
	}
	n.Healthchecks.LastPingAt, n.Healthchecks.LastPingOK = &now, &ok
	_ = e.store.SaveNotifications(n, sec)
	return perr
}

func (e *Engine) notifyRun(job model.Job, run model.Run) {
	n, sec, err := e.store.GetNotifications(defaultNotifications())
	if err != nil {
		return
	}
	var started time.Time
	if run.StartedAt != nil {
		started = *run.StartedAt
	}
	msg := notify.RunMessage(e.Hostname(), job.Name, run.Status, started, time.Duration(run.DurationMs)*time.Millisecond, run.BytesAdded, run.Error, run.Warnings, e.Location())
	e.background(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if n.Healthchecks.Enabled && n.Healthchecks.URL != "" {
			if err := e.ping(ctx, run.Status != model.RunSuccess); err != nil {
				slog.Warn("ping healthchecks gagal", "err", err)
			}
		}
		for _, r := range notify.Send(ctx, n, sec, msg, nil, true) {
			if !r.OK {
				slog.Warn("notifikasi gagal", "channel", r.Channel, "err", r.Error)
			}
		}
	})
}
