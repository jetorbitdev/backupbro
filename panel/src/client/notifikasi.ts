import { $, $$, api, boot, busy, errorMessage, readJson, setStatus } from "./lib";
import { describeTest, type TestResult } from "./notifytest";
import type { Notifications } from "../types";

const v = (id: string) => (document.getElementById(id) as HTMLInputElement | HTMLSelectElement | null)?.value.trim() ?? "";
const checked = (id: string) => (document.getElementById(id) as HTMLInputElement | null)?.checked ?? false;

export function collectNotifications(base: Notifications): Notifications & { secrets: Record<string, Record<string, string>> } {
  const mode = (k: string) => (v(`n-${k}-mode`) === "all" ? "all" : "failures") as "all" | "failures";
  const secrets: Record<string, Record<string, string>> = {};
  const secret = (ch: string, key: string, id: string) => {
    const val = v(id);
    if (val) (secrets[ch] ??= {})[key] = val;
  };
  secret("telegram", "botToken", "n-telegram-token");
  secret("email", "smtpPassword", "n-email-pass");
  secret("discord", "webhookUrl", "n-discord-url");
  secret("webhook", "secret", "n-webhook-secret");
  return {
    ...base,
    telegram: { ...base.telegram, enabled: checked("n-telegram-enabled"), chatId: v("n-telegram-chat"), mode: mode("telegram") },
    email: {
      ...base.email,
      enabled: checked("n-email-enabled"),
      smtpHost: v("n-email-host"),
      smtpPort: Number(v("n-email-port")) || 587,
      tls: v("n-email-tls") || "starttls",
      smtpUser: v("n-email-user"),
      from: v("n-email-from") || v("n-email-user"),
      to: v("n-email-to"),
      mode: mode("email"),
    },
    discord: { ...base.discord, enabled: checked("n-discord-enabled"), mode: mode("discord") },
    webhook: { ...base.webhook, enabled: checked("n-webhook-enabled"), url: v("n-webhook-url"), mode: mode("webhook") },
    healthchecks: { ...base.healthchecks, enabled: checked("hc-enabled"), url: v("hc-url"), graceHours: Number(v("hc-grace")) || 26 },
    events: { storageLow: checked("n-ev-storage"), restoreTest: checked("n-ev-restore") },
    secrets,
  };
}

boot(() => {
  const base = readJson<Notifications | null>("page-data", null);
  if (!base) return;

  // Channels that were never set up keep their "enabled" box unticked in the saved
  // data until the user opens the form, so saving does not switch them on by accident.
  const opened = new Set<string>();
  for (const btn of $$<HTMLButtonElement>("[data-toggle]")) {
    btn.addEventListener("click", () => {
      const form = document.getElementById(btn.getAttribute("aria-controls") ?? "");
      if (!form) return;
      form.hidden = !form.hidden;
      btn.setAttribute("aria-expanded", String(!form.hidden));
      const ch = btn.closest<HTMLElement>("[data-channel]")?.dataset.channel;
      if (ch && !form.hidden) opened.add(ch);
      if (!form.hidden) form.querySelector<HTMLInputElement>("input:not([type=checkbox])")?.focus();
    });
  }

  $<HTMLButtonElement>("#save-notify")?.addEventListener("click", (e) => {
    const out = $("#save-status");
    void busy(e.currentTarget as HTMLButtonElement, "Menyimpan…", async () => {
      const body = collectNotifications(base);
      for (const ch of ["telegram", "email", "discord", "webhook"] as const) {
        if (!opened.has(ch)) body[ch].enabled = base[ch].enabled;
      }
      if (body.telegram.enabled && !body.telegram.chatId) return setStatus(out, "Isi chat ID Telegram.", "err");
      if (body.email.enabled && (!body.email.smtpHost || !body.email.to)) return setStatus(out, "Isi server SMTP dan alamat tujuan email.", "err");
      if (body.webhook.enabled && !/^https?:\/\//.test(body.webhook.url)) return setStatus(out, "URL webhook harus diawali http:// atau https://.", "err");
      if (body.healthchecks.enabled && !/^https?:\/\//.test(body.healthchecks.url)) return setStatus(out, "Isi URL ping healthchecks yang valid.", "err");
      try {
        await api("PUT", "/api/notifications", body);
        setStatus(out, "Tersimpan.", "ok");
        setTimeout(() => location.reload(), 800);
      } catch (err) {
        setStatus(out, errorMessage(err), "err");
      }
    });
  });

  $<HTMLButtonElement>("#test-notify")?.addEventListener("click", (e) => {
    const out = $("#test-status");
    void busy(e.currentTarget as HTMLButtonElement, "Mengirim…", async () => {
      try {
        const d = describeTest(await api<TestResult>("POST", "/api/notifications/test", {}));
        setStatus(out, d.text, d.ok ? "ok" : "err");
      } catch (err) {
        setStatus(out, errorMessage(err), "err");
      }
    });
  });
});
