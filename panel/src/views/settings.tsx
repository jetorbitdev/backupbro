import type { Access } from "../config";
import { describeAccess } from "../access";
import type { FC } from "hono/jsx";
import type { Session } from "../auth";
import type { Destination, Health, Notifications, Run, Settings, Task } from "../types";
import { fmtAgo, fmtBytes, fmtDateTime, fmtDateTimeInline, fmtDuration } from "../format";
import { AppLayout, Csrf, DotStatus, Icon, PageHead, Pill, StatusPill, type PageCtx } from "./ui";

// ---------------- Notifikasi ----------------

const ModeSelect: FC<{ id: string; label: string; value: string }> = ({ id, label, value }) => (
  <>
    <label for={id} class="sr-only">
      {label}
    </label>
    <select class="select channel-mode" id={id}>
      <option value="all" selected={value === "all"}>
        Setiap backup
      </option>
      <option value="failures" selected={value !== "all"}>
        Hanya saat gagal
      </option>
    </select>
  </>
);

const Channel: FC<{ ch: string; title: string; desc: string; enabled: boolean; configured: boolean; mode: string; children?: unknown }> = (p) => (
  <div class="card-row channel" data-channel={p.ch}>
    <div class="channel-info">
      <div class="row-tight">
        <span class="strong">{p.title}</span>
        {p.enabled ? <DotStatus tone="ok">Aktif</DotStatus> : p.configured ? <DotStatus tone="muted">Nonaktif</DotStatus> : <span class="xs muted">Belum terhubung</span>}
      </div>
      <div class="xs muted">{p.desc}</div>
    </div>
    {p.configured ? <ModeSelect id={`n-${p.ch}-mode`} label={`Kapan mengirim lewat ${p.title}`} value={p.mode} /> : null}
    <button type="button" class={`btn btn-sm${p.configured ? "" : " channel-connect"}`} aria-expanded="false" aria-controls={`n-${p.ch}-form`} data-toggle>
      {p.configured ? "Ubah" : "Hubungkan"}
    </button>
    <div class="subform channel-form" id={`n-${p.ch}-form`} hidden>
      <label class="check center">
        <input type="checkbox" id={`n-${p.ch}-enabled`} checked={p.enabled || !p.configured} />
        <span>Aktifkan {p.title}</span>
      </label>
      {p.configured ? null : <ModeSelect id={`n-${p.ch}-mode`} label={`Kapan mengirim lewat ${p.title}`} value={p.mode} />}
      {p.children as never}
    </div>
  </div>
);

const SecretInput: FC<{ id: string; label: string; set: boolean; mono?: boolean }> = ({ id, label, set, mono }) => (
  <div class="field">
    <label for={id}>{label}</label>
    <input class={`input${mono ? " mono" : ""}`} id={id} type="password" autocomplete="new-password" spellcheck={false} placeholder={set ? "Tersimpan. Kosongkan jika tidak diganti." : ""} />
  </div>
);

const TextInput: FC<{ id: string; label: string; value: string | number; type?: string; mono?: boolean; placeholder?: string }> = ({ id, label, value, type, mono, placeholder }) => (
  <div class="field">
    <label for={id}>{label}</label>
    <input class={`input${mono ? " mono" : ""}`} id={id} type={type ?? "text"} value={String(value ?? "")} spellcheck={false} placeholder={placeholder} />
  </div>
);

export const NotifikasiPage: FC<{ ctx: PageCtx; n: Notifications }> = ({ ctx, n }) => {
  const graceOptions = [...new Set([8, 26, 50, n.healthchecks.graceHours || 26])].sort((a, b) => a - b);
  return (
    <AppLayout
      title="Notifikasi"
      ctx={ctx}
      active="notifikasi"
      script="notifikasi"
      data={n}
      head={
        <PageHead title="Notifikasi" sub="Kabar tiap backup, dan alert kalau backup berhenti masuk">
          <span class="status-line" id="test-status" role="status" aria-live="polite"></span>
          <span class="status-line" id="save-status" role="status" aria-live="polite"></span>
          <button type="button" class="btn" id="test-notify">
            Kirim notifikasi uji
          </button>
          <button type="button" class="btn btn-primary" id="save-notify">
            Simpan perubahan
          </button>
        </PageHead>
      }
    >
      <div class="split">
        <section aria-labelledby="kanal" class="card flush notif-channels">
          <div class="card-head">
            <h2 id="kanal">Kanal</h2>
          </div>
          <Channel ch="telegram" title="Telegram" desc={n.telegram.chatId ? `Chat ${n.telegram.chatId}` : "Pesan dari bot Telegram milik Anda"} enabled={n.telegram.enabled} configured={n.telegram.secretsSet.includes("botToken")} mode={n.telegram.mode}>
            <p class="xs muted">Buat bot lewat @BotFather, kirim satu pesan ke bot itu, lalu isi token dan chat ID Anda.</p>
            <div class="grid-2">
              <SecretInput id="n-telegram-token" label="Token bot" set={n.telegram.secretsSet.includes("botToken")} mono />
              <TextInput id="n-telegram-chat" label="Chat ID" value={n.telegram.chatId} mono />
            </div>
          </Channel>
          <Channel ch="email" title="Email" desc={n.email.smtpHost ? `SMTP ${n.email.smtpHost} · ke ${n.email.to}` : "Lewat server SMTP Anda, misalnya Gmail"} enabled={n.email.enabled} configured={!!n.email.smtpHost} mode={n.email.mode}>
            <div class="grid-2">
              <TextInput id="n-email-host" label="Server SMTP" value={n.email.smtpHost} mono placeholder="smtp.gmail.com" />
              <TextInput id="n-email-port" label="Port" value={n.email.smtpPort || 587} type="number" />
              <div class="field">
                <label for="n-email-tls">Enkripsi</label>
                <select class="select" id="n-email-tls">
                  <option value="starttls" selected={n.email.tls === "starttls" || !n.email.tls}>
                    STARTTLS (587)
                  </option>
                  <option value="tls" selected={n.email.tls === "tls"}>
                    TLS (465)
                  </option>
                  <option value="none" selected={n.email.tls === "none"}>
                    Tanpa enkripsi
                  </option>
                </select>
              </div>
              <TextInput id="n-email-user" label="User SMTP" value={n.email.smtpUser} />
              <SecretInput id="n-email-pass" label="Password SMTP" set={n.email.secretsSet.includes("smtpPassword")} />
              <TextInput id="n-email-from" label="Dari" value={n.email.from} type="email" />
              <TextInput id="n-email-to" label="Kirim ke" value={n.email.to} type="email" />
            </div>
          </Channel>
          <Channel ch="discord" title="Discord" desc="Kirim ke channel lewat webhook Discord" enabled={n.discord.enabled} configured={n.discord.secretsSet.includes("webhookUrl")} mode={n.discord.mode}>
            <SecretInput id="n-discord-url" label="URL webhook Discord" set={n.discord.secretsSet.includes("webhookUrl")} mono />
          </Channel>
          <Channel ch="webhook" title="Webhook" desc="POST JSON ke URL Anda" enabled={n.webhook.enabled} configured={!!n.webhook.url} mode={n.webhook.mode}>
            <div class="grid-2">
              <TextInput id="n-webhook-url" label="URL" value={n.webhook.url} type="url" mono placeholder="https://example.com/hook" />
              <SecretInput id="n-webhook-secret" label="Secret untuk tanda tangan HMAC (opsional)" set={n.webhook.secretsSet.includes("secret")} mono />
            </div>
            <p class="hint">Setiap request membawa header X-BackupBro-Signature (HMAC-SHA256 dari body).</p>
          </Channel>
          <fieldset class="card-foot fieldset">
            <legend class="inline-legend">Juga kabari saat</legend>
            <label class="check center">
              <input type="checkbox" id="n-ev-storage" checked={n.events.storageLow} />
              Storage hampir penuh
            </label>
            <label class="check center">
              <input type="checkbox" id="n-ev-restore" checked={n.events.restoreTest} />
              Hasil uji restore bulanan
            </label>
          </fieldset>
        </section>

        <section aria-labelledby="dms" class="card flush notif-dms">
          <div class="card-head">
            <h2 id="dms">Dead man's switch</h2>
            {n.healthchecks.enabled ? <DotStatus tone="ok">Aktif</DotStatus> : <DotStatus tone="muted">Nonaktif</DotStatus>}
          </div>
          <div class="card-body">
            <p class="xs muted">Setiap backup yang berhasil mengirim ping ke layanan pemantau di luar VM. Kalau ping berhenti, layanan itu yang mengirim alert, termasuk saat VM mati atau diambil alih.</p>
            <label class="check center">
              <input type="checkbox" id="hc-enabled" checked={n.healthchecks.enabled} />
              <span>Kirim ping setelah backup berhasil</span>
            </label>
            <div class="field">
              <label for="hc-url">URL ping healthchecks.io</label>
              <input class="input mono" id="hc-url" type="url" value={n.healthchecks.url} aria-describedby="hc-url-h" spellcheck={false} placeholder="https://hc-ping.com/…" />
              <div class="hint" id="hc-url-h">
                Bisa juga instance healthchecks yang Anda pasang sendiri.
              </div>
            </div>
            <div class="field">
              <label for="hc-grace">Alert kalau tidak ada ping selama</label>
              <select class="select" id="hc-grace" aria-describedby="hc-grace-h">
                {graceOptions.map((g) => (
                  <option value={String(g)} selected={g === (n.healthchecks.graceHours || 26)}>
                    {g} jam
                  </option>
                ))}
              </select>
              <div class="hint" id="hc-grace-h">
                Samakan dengan dashboard healthchecks. Jadwal harian (24 jam) + 2 jam toleransi = 26 jam.
              </div>
            </div>
          </div>
          <div class="card-foot">
            {n.healthchecks.lastPingAt
              ? `Ping terakhir ${n.healthchecks.lastPingOk === false ? "gagal dikirim" : "diterima"} ${fmtDateTimeInline(n.healthchecks.lastPingAt, ctx.tz, ctx.now)}.`
              : "Belum ada ping yang terkirim."}
          </div>
        </section>
      </div>
    </AppLayout>
  );
};

// ---------------- Keamanan ----------------

const PW_ERRORS: Record<string, string> = {
  wrong: "Password sekarang salah.",
  locked: "Terlalu banyak percobaan gagal. Coba lagi dalam 15 menit.",
  short: "Password baru minimal 12 karakter.",
  mismatch: "Konfirmasi password baru tidak sama.",
  same: "Password baru sama dengan yang lama.",
};

export const KeamananPage: FC<{
  ctx: PageCtx;
  confirmedAt: string | null;
  destinations: Destination[];
  sessions: Session[];
  currentId: number;
  access: Access;
  via: string;
  flash: { ok?: string; err?: string };
}> = ({ ctx, confirmedAt, destinations, sessions, currentId, access, via, flash }) => {
  const days = confirmedAt ? Math.floor((ctx.now.getTime() - new Date(confirmedAt).getTime()) / 86400000) : null;
  const due = days == null || days > 90;
  const acc = describeAccess(access);
  const listen = access.listen;
  return (
    <AppLayout title="Keamanan" ctx={ctx} active="keamanan" script="keamanan" head={
<PageHead title="Keamanan" sub="Recovery Kit, password admin, dan siapa yang sedang login." />
}>
      {flash.ok ? (
        <div class="form-ok" role="status">
          {flash.ok}
        </div>
      ) : null}

      <section aria-labelledby="rk" id="rk" class="card stack">
        <div class="row-between">
          <h2 id="rk">Recovery Kit</h2>
          {days == null ? <Pill tone="danger">Belum pernah dikonfirmasi</Pill> : <Pill tone={due ? "warn" : "ok"}>{days === 0 ? "Dikonfirmasi hari ini" : `Dikonfirmasi ${days} hari lalu`}</Pill>}
        </div>
        <p class="small muted">Kami mengingatkan setiap 90 hari supaya Anda memastikan Recovery Kit masih tersimpan. Isinya tidak berubah selama password backup tidak diganti.</p>
        {destinations.length === 0 ? (
          <p class="note">Belum ada tujuan backup, jadi belum ada Recovery Kit.</p>
        ) : (
          <form method="post" action="/api/recovery-kit/download.txt" class="stack" id="kit-form">
            <Csrf ctx={ctx} />
            {destinations.length > 1 ? (
              <div class="field">
                <label for="rk-dest">Tujuan</label>
                <select class="select" id="rk-dest" name="destinationId">
                  {destinations.map((d) => (
                    <option value={d.id}>{d.name}</option>
                  ))}
                </select>
              </div>
            ) : (
              <input type="hidden" name="destinationId" value={destinations[0]?.id ?? ""} />
            )}
            <label class="check">
              <input type="checkbox" name="includeCredentials" value="true" />
              <span>
                Sertakan kredensial storage
                <br />
                <span class="small muted">Siapa pun yang memegang file ini bisa masuk ke storage Anda.</span>
              </span>
            </label>
            <div class="row">
              <div class="field col-1">
                <label for="rk-pass">Password admin</label>
                <input class="input" id="rk-pass" name="password" type="password" aria-describedby="rk-pass-h" autocomplete="current-password" required />
                <div class="hint" id="rk-pass-h">
                  Wajib diisi untuk mengunduh ulang, karena file ini berisi password backup.
                </div>
              </div>
            </div>
            <div class="actions">
              <button type="submit" class="btn">
                Unduh ulang Recovery Kit
              </button>
              <button type="submit" class="btn" formaction="/recovery-kit/print" formtarget="_blank">
                Cetak / simpan PDF
              </button>
              <button type="button" class="btn btn-primary" id="kit-confirm">
                Masih tersimpan, tandai sudah dicek
              </button>
            </div>
            <div class="status-line" id="kit-status" role="status" aria-live="polite"></div>
          </form>
        )}
      </section>

      <div class="row">
        <section aria-labelledby="pw" class="card col-half stack-md">
          <h2 id="pw">Ganti password admin</h2>
          <form method="post" action="/keamanan/password" class="stack-md">
            <Csrf ctx={ctx} />
            {flash.err ? (
              <div class="form-error" role="alert">
                {PW_ERRORS[flash.err] ?? flash.err}
              </div>
            ) : null}
            <div class="field">
              <label for="pw-old">Password sekarang</label>
              <input class="input" id="pw-old" name="current" type="password" autocomplete="current-password" required />
            </div>
            <div class="field">
              <label for="pw-new">Password baru</label>
              <input class="input" id="pw-new" name="password" type="password" aria-describedby="pw-new-h" autocomplete="new-password" minlength={12} required />
              <div class="hint" id="pw-new-h">
                Minimal 12 karakter. Sesi lain otomatis dikeluarkan.
              </div>
            </div>
            <div class="field">
              <label for="pw-confirm">Ulangi password baru</label>
              <input class="input" id="pw-confirm" name="confirm" type="password" autocomplete="new-password" minlength={12} required />
            </div>
            <div>
              <button type="submit" class="btn">
                Ganti password
              </button>
            </div>
          </form>
        </section>

        <section aria-labelledby="akses" class="card col-half stack-md">
          <h2 id="akses">Akses panel</h2>
          <ul class="checklist">
            <li>
              <Icon name={acc.safe ? "check" : "warn"} size={18} stroke={2.4} color={acc.safe ? "#067647" : "#B54708"} />
              <span>{acc.line}</span>
            </li>
            <li>
              <Icon name="check" size={18} stroke={2.4} color="#067647" />
              <span>Login wajib untuk semua halaman</span>
            </li>
            <li>
              <Icon name="check" size={18} stroke={2.4} color="#067647" />
              <span>Dikunci 15 menit setelah 5 kali salah password</span>
            </li>
            <li>
              <Icon name="info" size={18} stroke={2.2} color="#475467" />
              <span>Sesi ini terhubung lewat {via}</span>
            </li>
          </ul>
          {access.mode !== "local" ? <p class="note">{acc.body}</p> : null}
          <details class="more note" id="panduan">
            <summary>{access.mode === "local" ? "Membuka panel tanpa SSH tunnel" : "Mengubah cara akses panel"}</summary>
            <div class="stack-sm">
              <p>Cara termudah: jalankan ulang installer (<code>curl -fsSL https://raw.githubusercontent.com/jetorbitdev/backupbro/main/install.sh | sh</code>) dan pilih cara akses lain. Data dan pengaturan tidak berubah.</p>
              <p>Atau pasang reverse proxy dengan TLS (misalnya Caddy atau Nginx) di VPS yang sama, arahkan ke {listen}, lalu teruskan header X-Forwarded-Proto dan X-Forwarded-For. Cookie sesi otomatis memakai atribut Secure saat diakses lewat HTTPS.</p>
              <pre class="code">{`panel.example.com {\n  reverse_proxy ${listen}\n}`}</pre>
              <p>Lindungi juga dengan firewall atau IP allowlist bila bisa. Tanpa reverse proxy, buka panel dengan: ssh -L 8080:{listen} root@vps-anda</p>
            </div>
          </details>
        </section>
      </div>

      <section aria-labelledby="sesi" class="card">
        <div class="row-between">
          <h2 id="sesi">Sesi login</h2>
          {sessions.length > 1 ? (
            <form method="post" action="/keamanan/sesi/keluarkan-semua" data-confirm="Keluarkan semua sesi lain?" data-confirm-text="Perangkat lain harus login lagi." data-confirm-label="Keluarkan">
              <Csrf ctx={ctx} />
              <button type="submit" class="btn btn-sm">
                Keluarkan semua sesi lain
              </button>
            </form>
          ) : null}
        </div>
        <div class="table-wrap">
          <table class="table table-min-560">
            <thead>
              <tr>
                <th scope="col">Perangkat</th>
                <th scope="col">Lewat</th>
                <th scope="col">Terakhir aktif</th>
                <th scope="col">
                  <span class="sr-only">Aksi</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {sessions.map((s) => (
                <tr>
                  <th scope="row">
                    {s.user_agent || "Perangkat tidak dikenal"}
                    <div class="cell-sub">Login {fmtDateTime(new Date(s.created_at), ctx.tz, ctx.now)}</div>
                  </th>
                  <td>{s.via === "Reverse proxy" || s.via === "SSH tunnel" ? s.via : `IP ${s.via}`}</td>
                  <td>{s.id === currentId ? "Sekarang" : fmtAgo(new Date(s.last_seen), ctx.tz, ctx.now)}</td>
                  <td class="act">
                    {s.id === currentId ? (
                      <span class="muted">Sesi ini</span>
                    ) : (
                      <form method="post" action={`/keamanan/sesi/${s.id}/keluarkan`}>
                        <Csrf ctx={ctx} />
                        <button type="submit" class="btn">
                          Keluarkan
                        </button>
                      </form>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>
    </AppLayout>
  );
};

// ---------------- Lanjutan ----------------

const TZ_OPTIONS = ["Asia/Jakarta", "Asia/Makassar", "Asia/Jayapura", "Asia/Singapore", "Asia/Kuala_Lumpur", "Asia/Tokyo", "Australia/Sydney", "Europe/Amsterdam", "Europe/London", "America/New_York", "UTC"];

const TASK_KIND: Record<string, string> = { restore: "Pemulihan", verify: "Verifikasi data", "restore-test": "Uji restore", recover: "Pulihkan ke VM baru" };

export const LanjutanPage: FC<{ ctx: PageCtx; settings: Settings; health: Health | null; runs: Run[]; tasks: Task[] }> = ({ ctx, settings, health, runs, tasks }) => (
  <AppLayout title="Lanjutan" ctx={ctx} active="lanjutan" script="lanjutan" head={
<PageHead title="Lanjutan" sub="Pengaturan server, verifikasi berkala, riwayat, dan log." />
}>

    <section aria-labelledby="set-h" class="card stack">
      <h2 id="set-h">Pengaturan</h2>
      <div class="grid-2">
        <div class="field">
          <label for="s-hostname">Nama server</label>
          <input class="input" id="s-hostname" value={settings.hostname} spellcheck={false} aria-describedby="s-hostname-h" />
          <div class="hint" id="s-hostname-h">
            Dipakai di notifikasi dan Recovery Kit.
          </div>
        </div>
        <div class="field">
          <label for="s-tz">Zona waktu</label>
          <input class="input" id="s-tz" value={settings.timezone} list="tz-list" spellcheck={false} aria-describedby="s-tz-h" />
          <datalist id="tz-list">
            {TZ_OPTIONS.map((z) => (
              <option value={z}></option>
            ))}
          </datalist>
          <div class="hint" id="s-tz-h">
            Jadwal cron dan tampilan waktu mengikuti zona ini. Contoh: Asia/Jakarta.
          </div>
        </div>
        <div class="field">
          <label for="s-up">Batas upload (KiB/detik)</label>
          <input class="input" id="s-up" type="number" min={0} value={String(settings.limitUploadKiB)} aria-describedby="s-limit-h" />
        </div>
        <div class="field">
          <label for="s-down">Batas download (KiB/detik)</label>
          <input class="input" id="s-down" type="number" min={0} value={String(settings.limitDownloadKiB)} aria-describedby="s-limit-h" />
          <div class="hint" id="s-limit-h">
            0 berarti tanpa batas. 1250 KiB/detik kira-kira 10 Mbit/detik.
          </div>
        </div>
      </div>
      <h3>Verifikasi berkala</h3>
      <div class="grid-2">
        <div class="field">
          <label for="s-check">Jadwal restic check (cron)</label>
          <input class="input mono" id="s-check" value={settings.verify.checkCron} spellcheck={false} />
        </div>
        <div class="field">
          <label for="s-subset">Data yang dibaca ulang tiap check (%)</label>
          <input class="input" id="s-subset" type="number" min={0} max={100} value={String(settings.verify.checkSubsetPercent)} />
        </div>
        <div class="field">
          <label for="s-rtest">Jadwal uji restore (cron)</label>
          <input class="input mono" id="s-rtest" value={settings.verify.restoreTestCron} spellcheck={false} />
        </div>
      </div>
      <div class="row-tight">
        <button type="button" class="btn btn-primary" id="save-settings">
          Simpan pengaturan
        </button>
        <span class="status-line" id="settings-status" role="status" aria-live="polite"></span>
      </div>
    </section>

    <section aria-labelledby="runs-h" class="card">
      <h2 id="runs-h">Riwayat backup</h2>
      {runs.length === 0 ? (
        <p class="note mt-12">Belum ada backup yang dijalankan.</p>
      ) : (
        <div class="table-wrap">
          <table class="table table-min-760">
            <thead>
              <tr>
                <th scope="col">Waktu</th>
                <th scope="col">Jadwal</th>
                <th scope="col">Pemicu</th>
                <th scope="col">Status</th>
                <th scope="col">Durasi</th>
                <th scope="col" class="num">
                  Data baru
                </th>
                <th scope="col">
                  <span class="sr-only">Log</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {runs.map((r) => (
                <tr>
                  <th scope="row">{fmtDateTime(r.startedAt, ctx.tz, ctx.now)}</th>
                  <td>{r.jobName}</td>
                  <td>{r.trigger === "manual" ? "Manual" : "Terjadwal"}</td>
                  <td>
                    <StatusPill status={r.status} />
                  </td>
                  <td>{r.finishedAt ? fmtDuration(r.durationMs) : "–"}</td>
                  <td class="num">{fmtBytes(r.bytesAdded)}</td>
                  <td class="act">
                    <a href={`/riwayat/${encodeURIComponent(r.id)}`} class="strong">
                      Log
                    </a>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>

    <section aria-labelledby="tasks-h" class="card">
      <h2 id="tasks-h">Tugas terbaru</h2>
      {tasks.length === 0 ? (
        <p class="note mt-12">Belum ada verifikasi, uji restore, atau pemulihan.</p>
      ) : (
        <div class="table-wrap">
          <table class="table table-min-560">
            <thead>
              <tr>
                <th scope="col">Waktu</th>
                <th scope="col">Jenis</th>
                <th scope="col">Status</th>
                <th scope="col">Keterangan</th>
              </tr>
            </thead>
            <tbody>
              {tasks.map((t) => (
                <tr>
                  <th scope="row">{fmtDateTime(t.startedAt, ctx.tz, ctx.now)}</th>
                  <td>{TASK_KIND[t.kind] ?? t.kind}</td>
                  <td>
                    <StatusPill status={t.status} />
                  </td>
                  <td class="wrap-any">{t.error || t.message}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>

    <section aria-labelledby="log-h" class="card stack-md">
      <div class="row-between">
        <h2 id="log-h">Log engine</h2>
        <button type="button" class="btn btn-sm" id="load-log">
          Muat log
        </button>
      </div>
      <pre class="code log" id="engine-log" tabindex={0} hidden></pre>
      <div class="status-line" id="log-status" role="status" aria-live="polite"></div>
    </section>

    <section aria-labelledby="sys-h" class="card">
      <h2 id="sys-h">Sistem</h2>
      <dl class="kv mt-8">
        <div>
          <dt>Panel</dt>
          <dd>{ctx.version}</dd>
        </div>
        <div>
          <dt>Engine</dt>
          <dd>{health?.version ?? "–"}</dd>
        </div>
        <div>
          <dt>restic</dt>
          <dd>{health?.resticVersion ?? "–"}</dd>
        </div>
        <div>
          <dt>Sistem operasi host</dt>
          <dd>{health?.os ?? "–"}</dd>
        </div>
        <div>
          <dt>Waktu engine</dt>
          <dd>{health ? `${fmtDateTime(health.time, ctx.tz, ctx.now)} (${health.timezone})` : "–"}</dd>
        </div>
      </dl>
    </section>
  </AppLayout>
);

// ---------------- Riwayat / run log ----------------

export const RunPage: FC<{ ctx: PageCtx; run: Run; destNames: Map<string, string> }> = ({ ctx, run, destNames }) => (
  <AppLayout title={`Log ${run.jobName}`} ctx={ctx} active="lanjutan" script={run.status === "queued" || run.status === "running" ? "lanjutan" : "base"} data={{ runId: run.id, status: run.status }} head={
<PageHead title={run.jobName} sub={`${run.trigger === "manual" ? "Backup manual" : "Backup terjadwal"} · ${fmtDateTime(run.startedAt, ctx.tz, ctx.now)}`}>
      <StatusPill status={run.status} />
    </PageHead>
}>
    {run.error ? (
      <div class="banner banner-danger" role="alert">
        <div class="banner-text">{run.error}</div>
      </div>
    ) : null}
    {run.warnings?.length ? (
      <div class="banner banner-warn" role="status">
        <div class="banner-text">
          {run.warnings.map((w) => (
            <div>{w}</div>
          ))}
        </div>
      </div>
    ) : null}
    <section class="card" aria-labelledby="run-sum">
      <h2 id="run-sum">Ringkasan</h2>
      <dl class="kv mt-8">
        <div>
          <dt>Mulai</dt>
          <dd>{fmtDateTime(run.startedAt, ctx.tz, ctx.now)}</dd>
        </div>
        <div>
          <dt>Selesai</dt>
          <dd>{run.finishedAt ? `${fmtDateTime(run.finishedAt, ctx.tz, ctx.now)} · ${fmtDuration(run.durationMs)}` : "Masih berjalan"}</dd>
        </div>
        <div>
          <dt>Data baru</dt>
          <dd>
            {fmtBytes(run.bytesAdded)} · {run.filesNew} file baru, {run.filesChanged} berubah
          </dd>
        </div>
        <div>
          <dt>Snapshot</dt>
          <dd>{run.snapshots.length ? run.snapshots.map((s) => `${s.label} (${s.id.slice(0, 8)})`).join(", ") : "–"}</dd>
        </div>
        <div>
          <dt>Salinan</dt>
          <dd>
            {run.copies.length
              ? run.copies.map((cp) => `${destNames.get(cp.destinationId) ?? cp.destinationId}: ${cp.status === "success" ? "berhasil" : cp.status === "failed" ? `gagal${cp.error ? ` (${cp.error})` : ""}` : cp.status}`).join(", ")
              : "Tidak ada tujuan salinan"}
          </dd>
        </div>
      </dl>
    </section>
    <section class="card stack-md" aria-labelledby="run-log">
      <h2 id="run-log">Log lengkap</h2>
      <pre class="code log" tabindex={0}>
        {run.log || "Log kosong."}
      </pre>
    </section>
    <div>
      <a href="/lanjutan" class="strong">
        Kembali ke riwayat
      </a>
    </div>
  </AppLayout>
);
