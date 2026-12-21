// In-memory stand-in for the Go engine, for panel development.
//   bun dev/mock-engine.ts            sample data like the designs (vps-toko-01, B2 Object Lock, 3 jobs)
//   MOCK_EMPTY=1 bun dev/mock-engine.ts   fresh install, to walk through the setup wizard
// Env: MOCK_PORT (default 18081), BB_DATA (default ./dev-data) for engine.token.
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import type {
  DatabaseSource,
  DestCheck,
  Destination,
  Job,
  JobSummary,
  LsEntry,
  Notifications,
  Overview,
  Point,
  PointItem,
  RecoveryKit,
  Run,
  Settings,
  Task,
  Template,
} from "../src/types";
import { fmtDateTime, fmtDate } from "../src/format";

const PORT = Number(process.env.MOCK_PORT || 18081);
const DATA = resolve(process.env.BB_DATA || "./dev-data");
const TZ = "Asia/Jakarta";
const TZ_OFFSET_MIN = 7 * 60; // Asia/Jakarta has no DST
const GB = 1024 ** 3;
const MB = 1024 ** 2;

mkdirSync(DATA, { recursive: true });
const tokenFile = join(DATA, "engine.token");
if (!existsSync(tokenFile)) writeFileSync(tokenFile, Buffer.from(crypto.getRandomValues(new Uint8Array(32))).toString("hex") + "\n", { mode: 0o600 });
const TOKEN = () => readFileSync(tokenFile, "utf8").trim();

const rid = () => {
  const a = "abcdefghijklmnopqrstuvwxyz0123456789";
  let s = "";
  for (const b of crypto.getRandomValues(new Uint8Array(12))) s += a[b % a.length];
  return s;
};
const hex = (n = 8) => Buffer.from(crypto.getRandomValues(new Uint8Array(n))).toString("hex").slice(0, n);
const iso = (t: number) => new Date(t).toISOString();
const now = () => Date.now();
const rand = (a: number, b: number) => Math.round(a + Math.random() * (b - a));

// ------------------------------------------------------------------ cron

function fieldMatch(expr: string, v: number): boolean {
  return expr.split(",").some((part) => {
    if (part === "*") return true;
    const step = /^\*\/(\d+)$/.exec(part);
    if (step) return v % Number(step[1]) === 0;
    const range = /^(\d+)-(\d+)$/.exec(part);
    if (range) return v >= Number(range[1]) && v <= Number(range[2]);
    return Number(part) === v;
  });
}

/** Next fire time after `from` for a 5-field cron in Asia/Jakarta. */
function cronNext(cron: string, from: number): number | null {
  const f = cron.trim().split(/\s+/);
  if (f.length !== 5) return null;
  let t = Math.floor(from / 60000) * 60000 + 60000;
  for (let i = 0; i < 60 * 24 * 40; i++, t += 60000) {
    const d = new Date(t + TZ_OFFSET_MIN * 60000);
    if (
      fieldMatch(f[0]!, d.getUTCMinutes()) &&
      fieldMatch(f[1]!, d.getUTCHours()) &&
      fieldMatch(f[2]!, d.getUTCDate()) &&
      fieldMatch(f[3]!, d.getUTCMonth() + 1) &&
      fieldMatch(f[4]!, d.getUTCDay())
    )
      return t;
  }
  return null;
}

function cronPrev(cron: string, before: number, count: number): number[] {
  const f = cron.trim().split(/\s+/);
  const out: number[] = [];
  let t = Math.floor(before / 60000) * 60000;
  for (let i = 0; i < 60 * 24 * 80 && out.length < count; i++, t -= 60000) {
    const d = new Date(t + TZ_OFFSET_MIN * 60000);
    if (fieldMatch(f[0]!, d.getUTCMinutes()) && fieldMatch(f[1]!, d.getUTCHours()) && fieldMatch(f[2]!, d.getUTCDate()) && fieldMatch(f[3]!, d.getUTCMonth() + 1) && fieldMatch(f[4]!, d.getUTCDay())) out.push(t);
  }
  return out;
}

/** Midnight (Jakarta) of the day containing t, as UTC ms. */
function dayStart(t: number): number {
  const local = t + TZ_OFFSET_MIN * 60000;
  return local - (local % 86400000) - TZ_OFFSET_MIN * 60000;
}
const localDate = (t: number) => new Date(t + TZ_OFFSET_MIN * 60000).toISOString().slice(0, 10);

// ------------------------------------------------------------------ state

interface StoredDest extends Destination {
  secrets: Record<string, string>;
  repoPassword: string;
}
interface StoredJob extends Job {
  secrets: unknown;
}

const state = {
  hostname: "vps-toko-01",
  settings: {
    hostname: "vps-toko-01",
    timezone: TZ,
    limitUploadKiB: 0,
    limitDownloadKiB: 0,
    verify: { checkCron: "0 4 * * 0", checkSubsetPercent: 5, restoreTestCron: "0 5 1 * *" },
  } as Settings,
  destinations: [] as StoredDest[],
  jobs: [] as StoredJob[],
  runs: [] as Run[],
  points: new Map<string, Point[]>(), // jobId → newest first
  tasks: [] as Task[],
  recoveryKitConfirmedAt: null as string | null,
  restoreTestAt: null as string | null,
  notifications: {
    telegram: { enabled: false, chatId: "", mode: "all", secretsSet: [] },
    email: { enabled: false, smtpHost: "", smtpPort: 587, smtpUser: "", from: "", to: "", tls: "starttls", mode: "failures", secretsSet: [] },
    discord: { enabled: false, mode: "failures", secretsSet: [] },
    webhook: { enabled: false, url: "", mode: "all", secretsSet: [] },
    healthchecks: { enabled: false, url: "", graceHours: 26, lastPingAt: null, lastPingOk: null },
    events: { storageLow: true, restoreTest: true },
  } as Notifications,
  logs: [] as string[],
};

function log(msg: string): void {
  state.logs.push(`${new Date().toISOString()} ${msg}`);
  if (state.logs.length > 2000) state.logs.splice(0, state.logs.length - 2000);
}

const B2_CHECK = (at: number): DestCheck => ({
  at: iso(at),
  ok: true,
  canWrite: true,
  canRead: true,
  canDelete: false,
  objectLock: { enabled: true, mode: "COMPLIANCE", days: 30 },
  appendOnly: false,
  immutable: true,
  repoInitialized: true,
  messages: ["Key ini tidak bisa menghapus objek. Bagus."],
  error: "",
});

function pointItemsFor(job: StoredJob, snapIds: string[], scale = 1): PointItem[] {
  const items: PointItem[] = [];
  let i = 0;
  for (const db of job.sources.databases) {
    items.push({ snapshotId: snapIds[i++] ?? hex(), kind: "db", label: `${db.name} (${db.type === "mysql" ? "MySQL" : db.type})`, dbType: db.type, dbName: db.database === "*" ? db.name : (db.database ?? db.name), path: `/db/${db.type}/${db.name}.sql`, bytes: Math.round(312 * MB * scale) });
  }
  if (job.sources.paths.length) {
    const size = job.template === "config" ? 46 * MB : job.template === "docker" ? 3.1 * GB : 1.8 * GB;
    items.push({ snapshotId: snapIds[i++] ?? hex(), kind: job.template === "config" ? "files" : "files", label: "File", paths: [...job.sources.paths], bytes: Math.round(size * scale) });
  }
  for (const r of job.sources.remote) items.push({ snapshotId: snapIds[i++] ?? hex(), kind: "remote", label: `${r.name} (SSH)`, path: `/remote/${r.host}/${r.name}.tar`, bytes: 220 * MB });
  return items;
}

function addRunAndPoint(job: StoredJob, t: number, opts: { trigger?: "schedule" | "manual"; status?: Run["status"]; error?: string; note?: string; durationMs?: number } = {}): Run {
  const status = opts.status ?? "success";
  const items = pointItemsFor(job, []);
  const bytesAdded = job.template === "config" ? rand(1, 4) * MB : job.template === "docker" ? rand(20, 60) * MB : rand(70, 110) * MB;
  const run: Run = {
    id: rid(),
    jobId: job.id,
    jobName: job.name,
    trigger: opts.trigger ?? "schedule",
    status,
    startedAt: iso(t),
    finishedAt: iso(t + (opts.durationMs ?? 48000)),
    durationMs: opts.durationMs ?? (job.template === "docker" ? 48000 : rand(30, 140) * 1000),
    bytesAdded: status === "success" ? bytesAdded : 0,
    filesNew: status === "success" ? rand(2, 140) : 0,
    filesChanged: status === "success" ? rand(0, 12) : 0,
    snapshots: status === "success" ? items.map((i) => ({ id: i.snapshotId, kind: i.kind, label: i.label })) : [],
    copies: status === "success" ? job.copyDestinationIds.map((d) => ({ destinationId: d, status: "success", error: "" })) : [],
    error: opts.error ?? "",
  };
  state.runs.push(run);
  if (status === "success") {
    const list = state.points.get(job.id) ?? [];
    list.push({ runId: run.id, time: run.startedAt, trigger: run.trigger, bytesAdded, totalBytes: items.reduce((a, i) => a + i.bytes, 0), note: opts.note ?? (run.trigger === "manual" ? "Backup manual" : ""), items });
    state.points.set(job.id, list);
  }
  return run;
}

function seed(): void {
  const t0 = now();
  state.recoveryKitConfirmedAt = iso(t0 - 92 * 86400000);
  state.restoreTestAt = null;
  state.destinations.push({
    id: "d1b2toko0001",
    name: "Backblaze B2",
    type: "s3",
    config: { endpoint: "s3.us-west-004.backblazeb2.com", bucket: "backupbro-toko", prefix: "", region: "us-west-004", provider: "b2" },
    secretsSet: ["accessKeyId", "secretAccessKey"],
    repoPasswordSet: true,
    repository: "s3:https://s3.us-west-004.backblazeb2.com/backupbro-toko",
    createdAt: iso(t0 - 120 * 86400000),
    check: B2_CHECK(dayStart(t0) + 6 * 3600000 - TZ_OFFSET_MIN * 0),
    stats: { bytes: 19756849561, snapshots: 68, at: iso(t0 - 3 * 3600000) },
    usedBy: [],
    secrets: { accessKeyId: "004a1f9c2e7b0000000000012", secretAccessKey: "K004xxxxxxxxxxxxxxxx" },
    repoPassword: "tebing-mangga-7Q-sepatu-arus-41",
  });
  const mk = (j: Partial<StoredJob> & Pick<Job, "id" | "name" | "template" | "description" | "schedule" | "retention" | "sources">): StoredJob => ({
    enabled: true,
    hooks: { before: "", after: "" },
    destinationId: "d1b2toko0001",
    copyDestinationIds: [],
    createdAt: iso(t0 - 100 * 86400000),
    last: null,
    next: null,
    secrets: {},
    ...j,
  });
  const j1 = mk({
    id: "j1webtoko001",
    name: "Website & database",
    template: "wordpress",
    description: "Template WordPress + MySQL",
    schedule: { cron: "0 2 * * *", label: "Setiap hari, 02:00" },
    retention: { keepLast: 0, keepHourly: 0, keepDaily: 30, keepWeekly: 0, keepMonthly: 0, label: "30 hari terakhir" },
    sources: {
      paths: ["/var/www/toko"],
      excludes: ["*.log", "/var/www/toko/wp-content/cache"],
      remote: [],
      databases: [{ name: "toko_db", type: "mysql", host: "127.0.0.1", port: 3306, user: "toko", database: "toko_db", ssh: null, secretsSet: ["password"] }],
    },
    hooks: { before: "wp maintenance-mode activate --path=/var/www/toko --allow-root || true", after: "wp maintenance-mode deactivate --path=/var/www/toko --allow-root || true" },
  });
  const j2 = mk({
    id: "j2config0001",
    name: "Konfigurasi server",
    template: "config",
    description: "/etc, crontab, Nginx",
    schedule: { cron: "0 3 * * 0", label: "Minggu, 03:00" },
    retention: { keepLast: 0, keepHourly: 0, keepDaily: 0, keepWeekly: 8, keepMonthly: 0, label: "8 minggu terakhir" },
    sources: { paths: ["/etc", "/var/spool/cron", "/etc/nginx"], excludes: [], remote: [], databases: [] },
  });
  const j3 = mk({
    id: "j3docker0001",
    name: "Volume Docker",
    template: "docker",
    description: "Template Docker · 4 volume",
    schedule: { cron: "0 */6 * * *", label: "Setiap 6 jam" },
    retention: { keepLast: 0, keepHourly: 0, keepDaily: 7, keepWeekly: 0, keepMonthly: 0, label: "7 hari terakhir" },
    sources: {
      paths: ["/var/lib/docker/volumes/app_data/_data", "/var/lib/docker/volumes/app_uploads/_data", "/var/lib/docker/volumes/redis_data/_data", "/var/lib/docker/volumes/caddy_data/_data"],
      excludes: [],
      remote: [],
      databases: [],
    },
  });
  state.jobs.push(j1, j2, j3);

  // History, oldest first. The Volume Docker run on the most recent Monday 18:00 failed.
  const lastMonday = (() => {
    for (let d = 0; d < 8; d++) {
      const t = dayStart(t0) - d * 86400000;
      if (new Date(t + TZ_OFFSET_MIN * 60000).getUTCDay() === 1 && t + 18 * 3600000 < t0) return t + 18 * 3600000;
    }
    return dayStart(t0) - 86400000 + 18 * 3600000;
  })();
  const sundayTest = cronPrev("0 2 * * 0", t0, 1)[0];
  const events: { job: StoredJob; t: number; manual?: boolean }[] = [];
  for (const t of cronPrev(j1.schedule.cron, t0, 31)) events.push({ job: j1, t });
  for (const t of cronPrev(j2.schedule.cron, t0, 9)) events.push({ job: j2, t });
  for (const t of cronPrev(j3.schedule.cron, t0, 28)) events.push({ job: j3, t });
  events.push({ job: j1, t: dayStart(t0) - 86400000 + (16 * 60 + 42) * 60000, manual: true });
  events.sort((a, b) => a.t - b.t);
  for (const e of events) {
    if (e.job === j3 && e.t === lastMonday) addRunAndPoint(e.job, e.t, { status: "failed", error: "koneksi ke Backblaze B2 terputus (dial tcp: i/o timeout)", durationMs: 31000 });
    else addRunAndPoint(e.job, e.t, { trigger: e.manual ? "manual" : "schedule", note: e.job === j1 && e.t === sundayTest ? "Uji restore lolos" : undefined });
  }
  for (const list of state.points.values()) list.reverse();
  state.tasks.push({ id: rid(), kind: "verify", status: "success", startedAt: iso(t0 - 5 * 86400000), finishedAt: iso(t0 - 5 * 86400000 + 300000), progress: 1, message: "restic check lolos (5% data dibaca ulang)", log: "", error: "" });

  state.notifications = {
    telegram: { enabled: true, chatId: "123456789", mode: "all", secretsSet: ["botToken"] },
    email: { enabled: true, smtpHost: "smtp.gmail.com", smtpPort: 587, smtpUser: "pemilik.toko@gmail.com", from: "pemilik.toko@gmail.com", to: "pemilik.toko@gmail.com", tls: "starttls", mode: "failures", secretsSet: ["smtpPassword"] },
    discord: { enabled: false, mode: "failures", secretsSet: [] },
    webhook: { enabled: false, url: "", mode: "all", secretsSet: [] },
    healthchecks: { enabled: true, url: "https://hc-ping.com/3f1c2a9e-7d1b-4c55-9a0e-6b2f1d8c4e21", graceHours: 26, lastPingAt: iso(t0 - 3 * 3600000 + 60000), lastPingOk: true },
    events: { storageLow: true, restoreTest: true },
  };
  log("engine mock dimulai dengan data contoh");
}

if (process.env.MOCK_EMPTY !== "1") seed();
else {
  state.hostname = "vps-baru-01";
  state.settings.hostname = "vps-baru-01";
  log("engine mock dimulai tanpa konfigurasi");
}

// ------------------------------------------------------------------ derived

function refreshJob(j: StoredJob): Job {
  const runs = state.runs.filter((r) => r.jobId === j.id && r.status !== "queued" && r.status !== "running");
  const last = runs[runs.length - 1];
  j.last = last ? { runId: last.id, status: last.status, at: last.startedAt, durationMs: last.durationMs } : null;
  const n = j.enabled ? cronNext(j.schedule.cron, now()) : null;
  j.next = n ? iso(n) : null;
  const { secrets: _s, ...pub } = j;
  return structuredClone(pub);
}

function publicDest(d: StoredDest): Destination {
  d.usedBy = state.jobs.filter((j) => j.destinationId === d.id || j.copyDestinationIds.includes(d.id)).map((j) => j.id);
  const { secrets: _s, repoPassword: _p, ...pub } = d;
  return structuredClone(pub);
}

function sourcesLabel(j: Job): string {
  if (j.template === "docker") return `Template Docker · ${j.sources.paths.length} volume`;
  if (j.template === "config") return j.description || j.sources.paths.join(", ");
  if (j.template === "wordpress") return "Template WordPress + MySQL";
  const parts = [...j.sources.paths, ...j.sources.databases.map((d) => d.name), ...j.sources.remote.map((r) => r.name)];
  return parts.slice(0, 3).join(", ") + (parts.length > 3 ? ` +${parts.length - 3}` : "");
}

function storageLabel(d: StoredDest): string {
  const lock = d.check?.objectLock;
  const base = d.type === "s3" ? ({ b2: "Backblaze B2", wasabi: "Wasabi", aws: "AWS S3", r2: "Cloudflare R2", minio: "MinIO" } as Record<string, string>)[String(d.config.provider)] ?? "S3" : ({ sftp: "SFTP", ftp: "FTP", rest: "rest-server", local: "Folder lokal", gdrive: "Google Drive" } as Record<string, string>)[d.type] ?? d.type;
  return lock?.enabled ? `${base} · Object Lock ${lock.days} hari` : d.check?.appendOnly ? `${base} · append-only` : base;
}

function overview(): Overview {
  const t = now();
  const jobs = state.jobs.map(refreshJob);
  const done = state.runs.filter((r) => r.status !== "queued" && r.status !== "running");
  const lastRun = done[done.length - 1] ?? null;
  const upcoming = jobs.filter((j) => j.next).sort((a, b) => (a.next! < b.next! ? -1 : 1));
  const days = Array.from({ length: 7 }, (_, i) => {
    const start = dayStart(t) - (6 - i) * 86400000;
    const inDay = done.filter((r) => {
      const s = Date.parse(r.startedAt);
      return s >= start && s < start + 86400000;
    });
    return { date: localDate(start), success: inDay.filter((r) => r.status === "success").length, failed: inDay.filter((r) => r.status === "failed" || r.status === "partial").length };
  });
  const failures = done.filter((r) => r.status === "failed" && Date.parse(r.startedAt) > dayStart(t) - 6 * 86400000);
  const lf = failures[failures.length - 1];
  const lastPerJob = jobs.map((j) => j.last?.status);
  const anyFailedNow = lastPerJob.includes("failed");
  const primary = state.destinations.find((d) => d.id === jobs[0]?.destinationId) ?? state.destinations[0];
  const immutable = state.destinations.some((d) => d.check?.immutable);
  const pointCount = [...state.points.values()].reduce((a, l) => a + l.length, 0);
  const hasCopy = jobs.some((j) => j.copyDestinationIds.length > 0);
  const types = new Set(state.destinations.map((d) => d.type));
  const kitDays = state.recoveryKitConfirmedAt ? Math.floor((t - Date.parse(state.recoveryKitConfirmedAt)) / 86400000) : null;
  const configured = state.destinations.length > 0 && jobs.length > 0;
  const fmt = (v: string | null | undefined) => (v ? fmtDateTime(v, TZ, new Date(t)).replace(", ", " pukul ").replace(/^Hari ini/, "hari ini").replace(/^Kemarin/, "kemarin").replace(/^Besok/, "besok") : "");
  const protection = !configured
    ? { state: "unconfigured" as const, title: "Backup belum diatur", message: "Selesaikan setup supaya data di VM ini mulai dibackup.", immutable: false }
    : anyFailedNow
      ? { state: "danger" as const, title: "Backup terakhir gagal", message: `${lastRun?.jobName ?? "Sebuah jadwal"} gagal ${fmt(lastRun?.startedAt)}. Cek log lalu jalankan ulang.`, immutable }
      : !lastRun
        ? { state: "warning" as const, title: "Belum ada backup", message: `Backup pertama dijadwalkan ${fmt(upcoming[0]?.next)}.`, immutable }
        : { state: "ok" as const, title: "Data Anda terlindungi", message: `Backup terakhir berhasil ${fmt(lastRun.finishedAt)}. Backup berikutnya ${fmt(upcoming[0]?.next)}.`, immutable };
  return {
    host: { hostname: state.settings.hostname, os: "Ubuntu 24.04" },
    protection,
    lastRun: lastRun ? { id: lastRun.id, jobId: lastRun.jobId, jobName: lastRun.jobName, status: lastRun.status, startedAt: lastRun.startedAt, finishedAt: lastRun.finishedAt, durationMs: lastRun.durationMs } : null,
    nextRun: upcoming[0] ? { jobId: upcoming[0].id, jobName: upcoming[0].name, at: upcoming[0].next!, activeJobs: jobs.filter((j) => j.enabled).length } : null,
    restorePoints: { count: pointCount, jobs: jobs.length, bytes: state.destinations.reduce((a, d) => a + (d.stats?.bytes ?? 0), 0) },
    primaryDestination: primary ? { id: primary.id, name: primary.name, detail: primary.check?.objectLock?.enabled ? `Object Lock aktif · ${primary.check.objectLock.days} hari` : primary.check?.appendOnly ? "Append-only aktif" : primary.check?.ok ? "Terhubung" : "Belum dicek" } : null,
    history: {
      days,
      success: days.reduce((a, d) => a + d.success, 0),
      failed: days.reduce((a, d) => a + d.failed, 0),
      lastFailure: lf ? { runId: lf.id, jobName: lf.jobName, at: lf.startedAt, error: lf.error, recovered: done.some((r) => r.jobId === lf.jobId && r.status === "success" && r.startedAt > lf.startedAt) } : null,
    },
    rule32110: (() => {
      const items = [
        { key: "copies", ok: hasCopy, label: "3 salinan", detail: hasCopy ? "Data asli + 2 tujuan backup" : "Baru 1 tujuan backup. Tambah tujuan salinan" },
        { key: "media", ok: types.size >= 2 || state.destinations.length >= 2, label: "2 media", detail: types.size >= 2 ? [...types].join(" dan ").toUpperCase() : "Semua tujuan di satu jenis storage" },
        { key: "offsite", ok: state.destinations.some((d) => d.type !== "local"), label: "1 offsite", detail: primary ? `${primary.name} di luar VM ini` : "Belum ada tujuan" },
        { key: "immutable", ok: immutable, label: "1 immutable", detail: immutable ? "Object Lock 30 hari" : "Belum ada tujuan tahan ransomware" },
        { key: "errors", ok: !!state.restoreTestAt && !anyFailedNow, label: "0 error", detail: state.restoreTestAt ? "Check dan uji restore terakhir lolos" : "Uji restore belum pernah dijalankan" },
      ];
      return { score: items.filter((i) => i.ok).length, max: 5, items };
    })(),
    recoveryKit: { confirmedAt: state.recoveryKitConfirmedAt, daysAgo: kitDays, due: kitDays == null || kitDays > 90 },
    notifications: [
      ...(state.notifications.telegram.enabled || state.notifications.telegram.secretsSet.length ? [{ key: "telegram", label: "Telegram", enabled: state.notifications.telegram.enabled, detail: state.notifications.telegram.enabled ? (state.notifications.telegram.mode === "all" ? "Aktif" : "Aktif · hanya gagal") : "Nonaktif" }] : []),
      ...(state.notifications.email.enabled || state.notifications.email.smtpHost ? [{ key: "email", label: "Email", enabled: state.notifications.email.enabled, detail: state.notifications.email.enabled ? (state.notifications.email.mode === "all" ? "Aktif" : "Aktif · hanya gagal") : "Nonaktif" }] : []),
      ...(state.notifications.discord.enabled ? [{ key: "discord", label: "Discord", enabled: true, detail: "Aktif" }] : []),
      ...(state.notifications.webhook.enabled ? [{ key: "webhook", label: "Webhook", enabled: true, detail: "Aktif" }] : []),
      { key: "healthchecks", label: "Dead man's switch", enabled: state.notifications.healthchecks.enabled, detail: state.notifications.healthchecks.enabled ? "Aktif" : "Nonaktif", lastPingAt: state.notifications.healthchecks.lastPingAt },
    ],
    jobs: jobs.map((j): JobSummary => {
      const { sources: _s, hooks: _h, ...rest } = j;
      return { ...rest, sourcesLabel: sourcesLabel(j) };
    }),
  };
}

// ------------------------------------------------------------------ fake snapshot filesystem

type Tree = { [name: string]: Tree | number };
const FS: Record<string, Tree> = {
  "/var/www/toko": {
    "wp-content": {
      uploads: { "2026": { "11": { "banner-promo.jpg": 482113, "produk-01.jpg": 220331 }, "12": { "logo.png": 48211, "produk-baru.webp": 120554, "katalog-desember.pdf": 3_211_002 } } },
      plugins: { woocommerce: { "woocommerce.php": 18233, "readme.txt": 40211 }, akismet: { "akismet.php": 2911 } },
      themes: { storefront: { "style.css": 33212, "functions.php": 8122, "logo.png": 22110 } },
      "debug.log": 120333,
    },
    "wp-admin": { "index.php": 4021, "admin.php": 12002 },
    "wp-includes": { "version.php": 1211, "functions.php": 280111 },
    "wp-config.php": 4096,
    "index.php": 405,
    ".htaccess": 812,
  },
  "/etc": { nginx: { "nginx.conf": 2422, "sites-enabled": { "toko.conf": 1833 } }, hostname: 12, hosts: 221, crontab: 1042, "ssh": { "sshd_config": 3211 } },
  "/var/spool/cron": { crontabs: { root: 311 } },
  "/etc/nginx": { "nginx.conf": 2422, "sites-enabled": { "toko.conf": 1833 } },
};
function treeFor(path: string): Tree | null {
  for (const [root, tree] of Object.entries(FS)) {
    if (path === root) return tree;
    if (path.startsWith(root + "/")) {
      let node: Tree | number = tree;
      for (const seg of path.slice(root.length + 1).split("/")) {
        if (typeof node !== "object" || !(seg in node)) return null;
        node = node[seg]!;
      }
      return typeof node === "object" ? node : null;
    }
  }
  if (path.includes("/var/lib/docker/volumes/")) return { "app.db": 8_201_331, "uploads": { "a.png": 2211, "b.png": 1932 }, "config.json": 812 };
  return { "README.txt": 1200, "data": { "file.bin": 4096 } };
}
function lsEntries(path: string, t: string): LsEntry[] {
  const tree = treeFor(path) ?? {};
  return Object.entries(tree).map(([name, v]) => ({ name, path: `${path.replace(/\/$/, "")}/${name}`, type: typeof v === "object" ? "dir" : "file", size: typeof v === "number" ? v : 0, mtime: t }));
}
function findEntries(roots: string[], q: string, t: string): LsEntry[] {
  const out: LsEntry[] = [];
  const walk = (path: string, depth: number) => {
    if (depth > 8 || out.length >= 200) return;
    for (const e of lsEntries(path, t)) {
      if (e.name.toLowerCase().includes(q.toLowerCase())) out.push(e);
      if (e.type === "dir") walk(e.path, depth + 1);
    }
  };
  for (const r of roots) walk(r, 0);
  return out;
}

// ------------------------------------------------------------------ runner + tasks

const queue: Run[] = [];
let running = false;

function enqueue(job: StoredJob, trigger: "manual" | "schedule"): Run {
  const run: Run = { id: rid(), jobId: job.id, jobName: job.name, trigger, status: "queued", startedAt: iso(now()), finishedAt: null, durationMs: 0, bytesAdded: 0, filesNew: 0, filesChanged: 0, snapshots: [], copies: [], error: "", log: "" };
  state.runs.push(run);
  queue.push(run);
  log(`run ${run.id} (${job.name}) masuk antrean`);
  void pump();
  return run;
}

async function pump(): Promise<void> {
  if (running) return;
  const run = queue.shift();
  if (!run) return;
  running = true;
  await Bun.sleep(1500);
  run.status = "running";
  run.startedAt = iso(now());
  log(`run ${run.id} mulai`);
  await Bun.sleep(7000);
  const job = state.jobs.find((j) => j.id === run.jobId);
  const fail = !job || /gagal/i.test(job.name);
  run.finishedAt = iso(now());
  run.durationMs = Date.parse(run.finishedAt) - Date.parse(run.startedAt);
  if (fail) {
    run.status = "failed";
    run.error = "restic: repository terkunci oleh proses lain";
  } else if (job) {
    const items = pointItemsFor(job, []);
    run.status = "success";
    run.bytesAdded = rand(5, 90) * MB;
    run.filesNew = rand(1, 50);
    run.filesChanged = rand(0, 9);
    run.snapshots = items.map((i) => ({ id: i.snapshotId, kind: i.kind, label: i.label }));
    run.copies = job.copyDestinationIds.map((d) => ({ destinationId: d, status: "success", error: "" }));
    const list = state.points.get(job.id) ?? [];
    list.unshift({ runId: run.id, time: run.startedAt, trigger: run.trigger, bytesAdded: run.bytesAdded, totalBytes: items.reduce((a, i) => a + i.bytes, 0), note: run.trigger === "manual" ? "Backup manual" : "", items });
    state.points.set(job.id, list);
    const d = state.destinations.find((x) => x.id === job.destinationId);
    if (d) d.stats = { bytes: (d.stats?.bytes ?? 0) + run.bytesAdded, snapshots: (d.stats?.snapshots ?? 0) + items.length, at: iso(now()) };
    if (state.notifications.healthchecks.enabled) state.notifications.healthchecks.lastPingAt = iso(now());
  }
  run.log = [
    `[${run.startedAt}] mulai backup "${run.jobName}" (${run.trigger === "manual" ? "manual" : "terjadwal"})`,
    ...(job?.sources.databases.map((db) => `[dump] ${db.type} ${db.name} → restic --stdin-from-command`) ?? []),
    `[restic] open repository`,
    `[restic] Files: ${run.filesNew} new, ${run.filesChanged} changed`,
    run.status === "success" ? `[restic] Added to the repository: ${(run.bytesAdded / MB).toFixed(1)} MiB` : `[error] ${run.error}`,
    `[${run.finishedAt}] selesai: ${run.status}`,
  ].join("\n");
  log(`run ${run.id} selesai: ${run.status}`);
  running = false;
  void pump();
}

function startTask(kind: Task["kind"], steps: string[], onDone?: () => void): Task {
  const t: Task = { id: rid(), kind, status: "running", startedAt: iso(now()), finishedAt: null, progress: 0, message: steps[0] ?? "Mulai…", log: "", error: "" };
  state.tasks.push(t);
  let i = 0;
  const timer = setInterval(() => {
    i++;
    t.progress = Math.min(1, i / (steps.length + 1));
    t.message = steps[Math.min(i, steps.length - 1)] ?? t.message;
    t.log += `${new Date().toISOString()} ${t.message}\n`;
    if (i > steps.length) {
      clearInterval(timer);
      t.status = "success";
      t.progress = 1;
      t.finishedAt = iso(now());
      t.message = kind === "restore" ? "Pemulihan selesai." : kind === "verify" ? "restic check lolos." : kind === "restore-test" ? "Uji restore lolos: sampel cocok dengan snapshot." : "Selesai.";
      onDone?.();
    }
  }, 1500);
  return t;
}

// ------------------------------------------------------------------ recovery kit

function kitFor(d: StoredDest, includeCredentials: boolean): RecoveryKit {
  const createdAt = iso(now());
  const payload = { v: 1, type: d.type, config: d.config, repoPassword: d.repoPassword, hostname: state.settings.hostname, createdAt, ...(includeCredentials ? { secrets: d.secrets } : {}) };
  const label = storageLabel(d).replace(" · ", " (") + (storageLabel(d).includes(" · ") ? ")" : "");
  const b64 = Buffer.from(JSON.stringify(payload)).toString("base64").replace(/(.{64})/g, "$1\n");
  const text = `BACKUPBRO RECOVERY KIT
Alamat backup: ${d.repository}
Jenis storage: ${label}
Password backup: ${d.repoPassword}
Dibuat: ${fmtDate(createdAt, TZ)} dari ${state.settings.hostname}

Langkah restore: buat VM baru, pasang BackupBro, pilih "Pulihkan dari
backup yang sudah ada", lalu tempel seluruh isi file ini.

-----BEGIN BACKUPBRO KIT-----
${b64}
-----END BACKUPBRO KIT-----
`;
  return { destinationId: d.id, repository: d.repository, storageLabel: storageLabel(d), repoPassword: d.repoPassword, createdAt, hostname: state.settings.hostname, includesCredentials: includeCredentials, text, filename: `backupbro-recovery-kit-${state.settings.hostname}.txt` };
}

function parseKit(text: string): { type: string; config: Record<string, unknown>; repository: string; repoPassword: string; hostname: string; createdAt: string; secrets?: Record<string, string> } | null {
  const m = /-----BEGIN BACKUPBRO KIT-----([\s\S]*?)-----END BACKUPBRO KIT-----/.exec(text);
  if (m) {
    try {
      const p = JSON.parse(Buffer.from(m[1]!.replace(/\s+/g, ""), "base64").toString("utf8"));
      const c = p.config ?? {};
      const repo = p.type === "s3" ? `s3:https://${c.endpoint}/${c.bucket}${c.prefix ? `/${c.prefix}` : ""}` : `${p.type}:${c.path ?? c.url ?? ""}`;
      return { type: p.type, config: c, repository: repo, repoPassword: p.repoPassword, hostname: p.hostname, createdAt: p.createdAt, secrets: p.secrets };
    } catch {
      return null;
    }
  }
  const addr = /Alamat backup:\s*(\S+)/.exec(text)?.[1];
  const pw = /Password backup:\s*(\S+)/.exec(text)?.[1];
  if (!addr || !pw) return null;
  const s3 = /^s3:(?:https?:\/\/)?([^/]+)\/([^/\s]+)/.exec(addr);
  return {
    type: s3 ? "s3" : addr.split(":")[0] ?? "local",
    config: s3 ? { endpoint: s3[1], bucket: s3[2], provider: s3[1]!.includes("backblaze") ? "b2" : "other" } : {},
    repository: addr,
    repoPassword: pw,
    hostname: /dari\s+(\S+)/.exec(text)?.[1] ?? "",
    createdAt: "",
  };
}

const NEEDS: Record<string, string[]> = { s3: ["accessKeyId", "secretAccessKey"], sftp: ["privateKey"], ftp: ["password"], rest: ["password"], local: [] };

// ------------------------------------------------------------------ helpers

const json = (data: unknown, status = 200) => new Response(status === 204 ? null : JSON.stringify(data), { status, headers: { "Content-Type": "application/json; charset=utf-8" } });
const err = (status: number, code: string, error: string) => json({ error, code }, status);

function testDestination(type: string, config: Record<string, unknown>, secrets: Record<string, string>): DestCheck {
  const base: DestCheck = { at: iso(now()), ok: true, canWrite: true, canRead: true, canDelete: true, objectLock: null, appendOnly: false, immutable: false, repoInitialized: false, messages: [], error: "" };
  if (Object.values(secrets).includes("salah")) return { ...base, ok: false, canWrite: false, canRead: false, canDelete: false, error: "Kredensial ditolak oleh storage (403 Forbidden)." };
  if (type === "s3") {
    const lock = String(config.bucket ?? "").includes("lock") || config.provider === "b2";
    const del = String(config.bucket ?? "").includes("hapus");
    return {
      ...base,
      canDelete: del,
      objectLock: lock ? { enabled: true, mode: "COMPLIANCE", days: 30 } : { enabled: false, mode: "", days: 0 },
      immutable: lock && !del,
      repoInitialized: String(config.bucket ?? "").includes("existing"),
      messages: del ? ["Key ini bisa menghapus objek. Buat key baru tanpa izin deleteFiles."] : ["Key ini tidak bisa menghapus objek. Bagus."],
    };
  }
  if (type === "rest") {
    const ao = String(config.url ?? "").includes("append") || String(config.url ?? "").includes("backup");
    return { ...base, canDelete: !ao, appendOnly: ao, immutable: ao, messages: ao ? ["rest-server berjalan dengan --append-only."] : [] };
  }
  if (type === "gdrive") {
    let tok: { refresh_token?: string } = {};
    try {
      tok = JSON.parse(secrets.token ?? "{}");
    } catch {}
    if (secrets.token && !tok.refresh_token) return { ...base, ok: false, canWrite: false, canRead: false, canDelete: false, error: "Token Google Drive ditolak atau sudah dicabut. Hubungkan ulang akun Google." };
    return {
      ...base,
      repoInitialized: String(config.path ?? "").includes("existing"),
      messages: ["Sisa ruang Google Drive: 11,2 GB dari 15 GB.", "Token Google Drive selalu bisa menghapus file. Google Drive tidak tahan ransomware; pakai sebagai salinan tambahan, bukan satu-satunya tujuan."],
    };
  }
  return { ...base, messages: ["Storage ini bisa dihapus dari VM ini."] };
}

function repoString(type: string, c: Record<string, unknown>): string {
  switch (type) {
    case "s3":
      return `s3:https://${c.endpoint}/${c.bucket}${c.prefix ? `/${c.prefix}` : ""}`;
    case "sftp":
      return `sftp:${c.user}@${c.host}:${c.path}`;
    case "ftp":
      return `rclone:ftp:${c.host}${c.path}`;
    case "rest":
      return `rest:${c.url}`;
    case "gdrive":
      return `gdrive:${c.path}`;
    default:
      return String(c.path ?? "");
  }
}

const WORDS = ["tebing", "mangga", "sepatu", "arus", "kelapa", "gunung", "pelangi", "jendela", "sungai", "kopi"];
const readablePassword = () => `${WORDS[rand(0, 9)]}-${WORDS[rand(0, 9)]}-${rand(1, 9)}${"QWERTYPAS"[rand(0, 8)]}-${WORDS[rand(0, 9)]}-${WORDS[rand(0, 9)]}-${rand(10, 99)}`;

function stripJob(body: Record<string, unknown>, existing?: StoredJob): StoredJob | string {
  const name = String(body.name ?? "").trim();
  if (!name) return "Nama jadwal wajib diisi.";
  const destinationId = String(body.destinationId ?? "");
  if (!state.destinations.some((d) => d.id === destinationId)) return "Tujuan utama tidak ditemukan.";
  const sources = (body.sources ?? {}) as Job["sources"];
  const secrets = (body.secrets ?? {}) as { databases?: Record<string, { password?: string }> };
  const dbs: DatabaseSource[] = (sources.databases ?? []).map((d) => ({
    ...d,
    secretsSet: secrets.databases?.[d.name]?.password ? ["password"] : (existing?.sources.databases.find((x) => x.name === d.name)?.secretsSet ?? []),
  }));
  return {
    id: existing?.id ?? rid(),
    name,
    template: String(body.template ?? "files"),
    description: String(body.description ?? ""),
    enabled: body.enabled !== false,
    schedule: body.schedule as Job["schedule"],
    retention: body.retention as Job["retention"],
    sources: { paths: sources.paths ?? [], excludes: sources.excludes ?? [], remote: (sources.remote ?? []).map((r) => ({ ...r, secretsSet: ["privateKey"] })), databases: dbs },
    hooks: (body.hooks as Job["hooks"]) ?? { before: "", after: "" },
    destinationId,
    copyDestinationIds: (body.copyDestinationIds as string[]) ?? [],
    createdAt: existing?.createdAt ?? iso(now()),
    last: null,
    next: null,
    secrets: body.secrets ?? {},
  };
}

const TEMPLATES: Template[] = [
  { key: "wordpress", label: "WordPress", description: "Database, wp-content, dan wp-config.php", available: true },
  { key: "mysql", label: "MySQL / MariaDB", description: "Semua database atau sebagian", available: true },
  { key: "files", label: "Folder biasa", description: "", available: true },
  { key: "postgres", label: "PostgreSQL", description: "pg_dump per database", available: true },
  { key: "mongo", label: "MongoDB", description: "mongodump per database", available: true },
  { key: "sqlite", label: "SQLite", description: "Salinan konsisten file .db", available: true },
  { key: "docker", label: "Volume Docker", description: "/var/lib/docker/volumes", available: true },
  { key: "config", label: "Konfigurasi server", description: "/etc, crontab, Nginx atau Apache", available: true },
  { key: "remote", label: "Server lain lewat SSH", description: "Folder dan database", available: true },
];

// ------------------------------------------------------------------ router

type Handler = (req: Request, params: Record<string, string>, url: URL) => Response | Promise<Response>;
const routes: { method: string; re: RegExp; keys: string[]; h: Handler }[] = [];
function route(method: string, path: string, h: Handler) {
  const keys: string[] = [];
  const re = new RegExp("^" + path.replace(/:([a-zA-Z]+)/g, (_, k) => (keys.push(k), "([^/]+)")) + "$");
  routes.push({ method, re, keys, h });
}
const body = async <T = Record<string, unknown>>(req: Request): Promise<T> => {
  try {
    return (await req.json()) as T;
  } catch {
    return {} as T;
  }
};

route("GET", "/v1/health", () => json({ ok: true, version: "0.1.0-mock", resticVersion: "0.18.1", hostname: state.settings.hostname, os: "Ubuntu 24.04", time: iso(now()), timezone: state.settings.timezone }));
route("GET", "/v1/state", () => json({ configured: state.destinations.length > 0 && state.jobs.length > 0, destinations: state.destinations.length, jobs: state.jobs.length, recoveryKitConfirmedAt: state.recoveryKitConfirmedAt }));
route("GET", "/v1/settings", () => json(state.settings));
route("PUT", "/v1/settings", async (req) => {
  const b = await body<Settings>(req);
  state.settings = { ...state.settings, ...b, verify: { ...state.settings.verify, ...(b.verify ?? {}) } };
  return json(state.settings);
});
route("GET", "/v1/overview", () => json(overview()));

route("GET", "/v1/destinations", () => json({ destinations: state.destinations.map(publicDest) }));
route("GET", "/v1/destinations/:id", (_r, p) => {
  const d = state.destinations.find((x) => x.id === p.id);
  return d ? json(publicDest(d)) : err(404, "not_found", "Tujuan tidak ditemukan.");
});
route("POST", "/v1/destinations/test", async (req) => {
  const b = await body<{ type: string; config: Record<string, unknown>; secrets: Record<string, string> }>(req);
  await Bun.sleep(1200);
  return json(testDestination(b.type, b.config ?? {}, b.secrets ?? {}));
});
// Cloudflare R2 setup: token "salah" is refused, anything else works.
route("POST", "/v1/cloudflare/r2/inspect", async (req) => {
  const b = await body<{ token: string; accountId?: string }>(req);
  await Bun.sleep(600);
  if (b.token === "salah") return err(400, "cloudflare_denied", "Token Cloudflare ditolak saat membaca daftar akun. (Authentication error)");
  return json({ accounts: [{ id: "0123456789abcdef0123456789abcdef", name: "Toko" }], accountId: "0123456789abcdef0123456789abcdef", buckets: [{ name: "arsip-lama" }] });
});
route("POST", "/v1/cloudflare/r2/setup", async (req) => {
  const b = await body<{ accountId: string; bucket: string; prefix: string; lockDays: number; create: boolean; jurisdiction: string }>(req);
  await Bun.sleep(1500);
  const endpoint = b.jurisdiction === "eu" ? `${b.accountId}.eu.r2.cloudflarestorage.com` : `${b.accountId}.r2.cloudflarestorage.com`;
  return json({
    config: { endpoint, bucket: b.bucket, prefix: b.prefix, region: "auto", provider: "r2" },
    secrets: { accessKeyId: "mock-r2-key", secretAccessKey: "0".repeat(64) },
    tokenName: `BackupBro mock · ${b.bucket}`,
    createdBucket: b.create,
    lockDays: b.lockDays,
    ready: true,
    messages: [b.create ? `Bucket ${b.bucket} dibuat.` : `Bucket ${b.bucket} dipakai.`, b.lockDays > 0 ? `Bucket lock ${b.lockDays} hari dipasang untuk data backup.` : "Bucket lock tidak dipasang."],
  });
});
// Google Drive login: any pasted address with code= works, except code=salah.
const gdriveSessions = new Map<string, string>();
route("POST", "/v1/gdrive/auth/start", async () => {
  await Bun.sleep(500);
  const id = hex(8);
  const state = hex(8);
  gdriveSessions.set(id, state);
  return json({
    sessionId: id,
    authUrl: `https://accounts.google.com/o/oauth2/auth?access_type=offline&client_id=mock.apps.googleusercontent.com&redirect_uri=http%3A%2F%2F127.0.0.1%3A53682%2F&response_type=code&scope=https%3A%2F%2Fwww.googleapis.com%2Fauth%2Fdrive.file&state=${state}`,
    expiresAt: iso(now() + 10 * 60_000),
  });
});
route("POST", "/v1/gdrive/auth/finish", async (req) => {
  const b = await body<{ sessionId: string; redirectUrl: string }>(req);
  await Bun.sleep(700);
  if (!gdriveSessions.has(b.sessionId)) return err(410, "gdrive_session_expired", "Sesi login Google sudah habis. Mulai lagi.");
  const m = /(?:^|[?&])code=([^&]+)/.exec(b.redirectUrl ?? "") ?? (/^[\w\/.-]+$/.test(b.redirectUrl ?? "") ? [b.redirectUrl, b.redirectUrl] : null);
  if (!m || m[1] === "salah") return err(400, "gdrive_auth_failed", "Google menolak kode login (invalid_grant). Ulangi Login dengan Google.");
  gdriveSessions.delete(b.sessionId);
  return json({ token: JSON.stringify({ access_token: "ya29.mock", token_type: "Bearer", refresh_token: "1//mock-refresh", expiry: iso(now() + 3600_000) }) });
});
route("POST", "/v1/destinations", async (req) => {
  const b = await body<{ name: string; type: Destination["type"]; config: Record<string, unknown>; secrets: Record<string, string> }>(req);
  if (!b.name || !b.type) return err(400, "invalid", "Nama dan jenis tujuan wajib diisi.");
  const check = testDestination(b.type, b.config ?? {}, b.secrets ?? {});
  if (!check.ok) return err(400, "check_failed", check.error);
  const { repoPassword, ...secrets } = b.secrets ?? {};
  if (check.repoInitialized && repoPassword !== "lama-benar") return err(409, "wrong_repo_password", "Repository sudah ada dan password repository salah.");
  await Bun.sleep(800);
  const d: StoredDest = { id: rid(), name: b.name, type: b.type, config: b.config ?? {}, secretsSet: Object.keys(secrets), repoPasswordSet: true, repository: repoString(b.type, b.config ?? {}), createdAt: iso(now()), check, stats: { bytes: 0, snapshots: 0, at: iso(now()) }, usedBy: [], secrets, repoPassword: repoPassword || readablePassword() };
  state.destinations.push(d);
  log(`tujuan ${d.name} dibuat`);
  return json(publicDest(d), 201);
});
route("PUT", "/v1/destinations/:id", async (req, p) => {
  const d = state.destinations.find((x) => x.id === p.id);
  if (!d) return err(404, "not_found", "Tujuan tidak ditemukan.");
  const b = await body<{ name: string; config: Record<string, unknown>; secrets: Record<string, string> }>(req);
  d.name = b.name || d.name;
  d.config = b.config ?? d.config;
  for (const [k, v] of Object.entries(b.secrets ?? {})) if (v && k !== "repoPassword") d.secrets[k] = v;
  d.secretsSet = Object.keys(d.secrets);
  d.repository = repoString(d.type, d.config);
  d.check = d.id === "d1b2toko0001" ? B2_CHECK(now()) : testDestination(d.type, d.config, d.secrets);
  return json(publicDest(d));
});
route("DELETE", "/v1/destinations/:id", (_r, p) => {
  const d = state.destinations.find((x) => x.id === p.id);
  if (!d) return err(404, "not_found", "Tujuan tidak ditemukan.");
  if (publicDest(d).usedBy.length) return err(409, "in_use", "Tujuan masih dipakai jadwal.");
  state.destinations = state.destinations.filter((x) => x !== d);
  return json(null, 204);
});
route("POST", "/v1/destinations/:id/check", async (_r, p) => {
  const d = state.destinations.find((x) => x.id === p.id);
  if (!d) return err(404, "not_found", "Tujuan tidak ditemukan.");
  await Bun.sleep(1000);
  d.check = d.id === "d1b2toko0001" ? B2_CHECK(now()) : testDestination(d.type, d.config, d.secrets);
  return json(publicDest(d));
});
route("POST", "/v1/destinations/:id/verify", (_r, p) => {
  if (!state.destinations.some((x) => x.id === p.id)) return err(404, "not_found", "Tujuan tidak ditemukan.");
  const t = startTask("verify", ["Membuka repository…", "Memeriksa struktur repository…", "Membaca ulang 5% data…", "Mencocokkan checksum…"]);
  return json({ taskId: t.id }, 202);
});
route("POST", "/v1/destinations/:id/restore-test", (_r, p) => {
  if (!state.destinations.some((x) => x.id === p.id)) return err(404, "not_found", "Tujuan tidak ditemukan.");
  const t = startTask("restore-test", ["Memilih snapshot terbaru…", "Memulihkan sampel ke folder sementara…", "Memverifikasi isi file…", "Membersihkan folder sementara…"], () => (state.restoreTestAt = iso(now())));
  return json({ taskId: t.id }, 202);
});

route("GET", "/v1/jobs", () => json({ jobs: state.jobs.map(refreshJob) }));
route("GET", "/v1/jobs/:id", (_r, p) => {
  const j = state.jobs.find((x) => x.id === p.id);
  return j ? json(refreshJob(j)) : err(404, "not_found", "Jadwal tidak ditemukan.");
});
route("POST", "/v1/jobs", async (req) => {
  const j = stripJob(await body(req));
  if (typeof j === "string") return err(400, "invalid", j);
  state.jobs.push(j);
  log(`jadwal ${j.name} dibuat`);
  return json(refreshJob(j), 201);
});
route("PUT", "/v1/jobs/:id", async (req, p) => {
  const i = state.jobs.findIndex((x) => x.id === p.id);
  if (i < 0) return err(404, "not_found", "Jadwal tidak ditemukan.");
  const j = stripJob(await body(req), state.jobs[i]);
  if (typeof j === "string") return err(400, "invalid", j);
  state.jobs[i] = j;
  return json(refreshJob(j));
});
route("DELETE", "/v1/jobs/:id", (_r, p) => {
  const before = state.jobs.length;
  state.jobs = state.jobs.filter((x) => x.id !== p.id);
  return before === state.jobs.length ? err(404, "not_found", "Jadwal tidak ditemukan.") : json(null, 204);
});
route("POST", "/v1/jobs/:id/run", (_r, p) => {
  const j = state.jobs.find((x) => x.id === p.id);
  if (!j) return err(404, "not_found", "Jadwal tidak ditemukan.");
  if (state.runs.some((r) => r.jobId === j.id && (r.status === "queued" || r.status === "running"))) return err(409, "already_queued", "Jadwal ini sudah dalam antrean.");
  return json({ runId: enqueue(j, "manual").id }, 202);
});
route("GET", "/v1/jobs/:id/points", (_r, p, url) => {
  const j = state.jobs.find((x) => x.id === p.id);
  if (!j) return err(404, "not_found", "Jadwal tidak ditemukan.");
  const all = state.points.get(j.id) ?? [];
  const limit = Math.min(200, Number(url.searchParams.get("limit") || 50));
  const before = url.searchParams.get("before");
  const list = before ? all.filter((x) => x.time < before) : all;
  return json({ destinationId: j.destinationId, total: all.length, points: list.slice(0, limit) });
});
route("GET", "/v1/templates", () => json({ templates: TEMPLATES }));
route("GET", "/v1/discover", () =>
  json({
    wordpress: [{ path: "/var/www/toko", dbName: "toko_db", dbUser: "toko", dbHost: "localhost" }],
    dockerVolumes: [
      { name: "app_data", path: "/var/lib/docker/volumes/app_data/_data", bytes: 0 },
      { name: "app_uploads", path: "/var/lib/docker/volumes/app_uploads/_data", bytes: 0 },
      { name: "redis_data", path: "/var/lib/docker/volumes/redis_data/_data", bytes: 0 },
      { name: "caddy_data", path: "/var/lib/docker/volumes/caddy_data/_data", bytes: 0 },
    ],
    configPaths: ["/etc", "/var/spool/cron", "/etc/nginx"],
    sqlite: ["/var/lib/app/app.db"],
  }),
);
route("POST", "/v1/databases/test", async (req) => {
  const b = await body<{ type: string; secrets?: { password?: string } }>(req);
  await Bun.sleep(600);
  if (b.secrets?.password === "salah") return json({ ok: false, databases: [], error: "Access denied for user (using password: YES)" });
  return json({ ok: true, databases: b.type === "postgres" ? ["postgres", "toko"] : b.type === "mongo" ? ["admin", "toko"] : ["toko_db", "wp_staging"], error: "" });
});

route("GET", "/v1/runs", (_r, _p, url) => {
  const jobId = url.searchParams.get("jobId");
  const limit = Math.min(500, Number(url.searchParams.get("limit") || 50));
  const list = state.runs.filter((r) => !jobId || r.jobId === jobId).slice().reverse().slice(0, limit).map(({ log: _l, ...r }) => r);
  return json({ runs: list });
});
route("GET", "/v1/runs/:id", (_r, p) => {
  const r = state.runs.find((x) => x.id === p.id);
  if (!r) return err(404, "not_found", "Run tidak ditemukan.");
  return json({ ...r, log: r.log || `[${r.startedAt}] mulai backup "${r.jobName}"\n[restic] open repository\n${r.status === "failed" ? `[error] ${r.error}\n` : `[restic] Added to the repository: ${(r.bytesAdded / MB).toFixed(1)} MiB\n`}[${r.finishedAt}] selesai: ${r.status}` });
});

route("GET", "/v1/snapshots/:dest/:snap/ls", (_r, p, url) => {
  const path = url.searchParams.get("path");
  const t = iso(now());
  if (!path) {
    for (const list of state.points.values()) for (const pt of list) for (const it of pt.items) if (it.snapshotId === p.snap) return json({ path: "/", entries: (it.paths ?? [it.path ?? "/"]).map((x) => ({ name: x, path: x, type: "dir", size: 0, mtime: t })) });
    return json({ path: "/", entries: [] });
  }
  return json({ path, entries: lsEntries(path, t) });
});
route("GET", "/v1/snapshots/:dest/:snap/find", (_r, p, url) => {
  const q = url.searchParams.get("q") ?? "";
  let roots: string[] = [];
  for (const list of state.points.values()) for (const pt of list) for (const it of pt.items) if (it.snapshotId === p.snap) roots = it.paths ?? [];
  return json({ entries: q ? findEntries(roots, q, iso(now())) : [] });
});
route("POST", "/v1/restore", async (req) => {
  const b = await body<{ items: { kind: string; dbName?: string; paths?: string[] }[]; target: string }>(req);
  if (!b.items?.length) return err(400, "invalid", "Tidak ada yang dipilih untuk dipulihkan.");
  const steps = ["Membuka repository…", ...b.items.map((i) => (i.kind === "db" ? `Memulihkan ${i.dbName}…` : `Memulihkan ${i.paths?.length ?? 0} path…`)), "Memverifikasi file…"];
  const t = startTask("restore", steps, () => {
    for (const j of state.jobs) if (!j.enabled && b.target === "original") j.enabled = true;
  });
  return json({ taskId: t.id }, 202);
});
route("GET", "/v1/tasks", (_r, _p, url) => json({ tasks: state.tasks.slice().reverse().slice(0, Number(url.searchParams.get("limit") || 20)) }));
route("GET", "/v1/tasks/:id", (_r, p) => {
  const t = state.tasks.find((x) => x.id === p.id);
  return t ? json(t) : err(404, "not_found", "Tugas tidak ditemukan.");
});

route("GET", "/v1/recovery-kit", (_r, _p, url) => {
  const id = url.searchParams.get("destinationId") || state.jobs[0]?.destinationId || state.destinations[0]?.id;
  const d = state.destinations.find((x) => x.id === id);
  if (!d) return err(404, "not_found", "Belum ada tujuan backup.");
  return json(kitFor(d, url.searchParams.get("includeCredentials") === "true"));
});
route("POST", "/v1/recovery-kit/confirm", () => {
  state.recoveryKitConfirmedAt = iso(now());
  return json({ confirmedAt: state.recoveryKitConfirmedAt });
});
route("POST", "/v1/recovery-kit/email", () => (state.notifications.email.smtpHost ? json({ ok: true }) : err(400, "smtp_not_configured", "Email belum diatur di halaman Notifikasi.")));

route("POST", "/v1/recover/parse", async (req) => {
  const b = await body<{ text: string }>(req);
  const k = parseKit(b.text ?? "");
  if (!k) return err(400, "invalid_kit", "Recovery Kit tidak terbaca. Pastikan seluruh isi file ikut tersalin.");
  const needs = k.secrets ? [] : (NEEDS[k.type] ?? []);
  const label = k.type === "s3" ? (String(k.config.endpoint ?? "").includes("backblaze") ? "Backblaze B2" : "S3") : k.type.toUpperCase();
  return json({ ok: true, type: k.type, config: k.config, repository: k.repository, storageLabel: label, hostname: k.hostname, createdAt: k.createdAt, hasCredentials: !!k.secrets, needsSecrets: needs });
});
route("POST", "/v1/recover/open", async (req) => {
  const b = await body<{ text: string; secrets?: Record<string, string> }>(req);
  const k = parseKit(b.text ?? "");
  if (!k) return err(400, "invalid_kit", "Recovery Kit tidak terbaca.");
  if (Object.values(b.secrets ?? {}).includes("salah")) return err(400, "open_failed", "Storage menolak kredensial ini.");
  await Bun.sleep(1500);
  if (!state.jobs.length) seedImportable();
  const jobs = importable.length ? importable : state.jobs;
  return json({ ok: true, jobs: jobs.map((j) => ({ id: j.id, name: j.name, schedule: { label: j.schedule.label }, points: state.points.get(j.id)?.length ?? 0 })), points: jobs.reduce((a, j) => a + (state.points.get(j.id)?.length ?? 0), 0), latest: state.points.get(jobs[0]?.id ?? "")?.[0]?.time ?? null, configFound: true });
});
let importable: StoredJob[] = [];
function seedImportable(): void {
  // Pretend the repository holds the sample setup.
  const saveDest = [...state.destinations];
  seed();
  importable = state.jobs.map((j) => ({ ...j, enabled: false }));
  state.jobs = [];
  state.destinations = saveDest;
  state.recoveryKitConfirmedAt = null;
}
route("POST", "/v1/recover/import", async (req) => {
  const b = await body<{ text: string; secrets?: Record<string, string> }>(req);
  const k = parseKit(b.text ?? "");
  if (!k) return err(400, "invalid_kit", "Recovery Kit tidak terbaca.");
  if (!importable.length && !state.jobs.length) seedImportable();
  let dest = state.destinations.find((d) => d.repository === k.repository);
  if (!dest) {
    dest = { id: "d1b2toko0001", name: k.type === "s3" ? "Backblaze B2" : k.type, type: k.type as Destination["type"], config: k.config, secretsSet: Object.keys(b.secrets ?? {}), repoPasswordSet: true, repository: k.repository, createdAt: iso(now()), check: B2_CHECK(now()), stats: { bytes: 19756849561, snapshots: 68, at: iso(now()) }, usedBy: [], secrets: b.secrets ?? {}, repoPassword: k.repoPassword };
    state.destinations.push(dest);
  }
  if (importable.length) {
    state.jobs.push(...importable.map((j) => ({ ...j, destinationId: dest!.id })));
    importable = [];
  }
  return json({ destinationId: dest.id, jobIds: state.jobs.map((j) => j.id) });
});

route("GET", "/v1/notifications", () => json(state.notifications));
route("PUT", "/v1/notifications", async (req) => {
  const b = await body<Notifications & { secrets?: Record<string, Record<string, string>> }>(req);
  const { secrets, ...rest } = b;
  const n = { ...state.notifications, ...rest } as Notifications;
  const mark = (ch: "telegram" | "email" | "discord" | "webhook", key: string) => {
    const set = new Set(state.notifications[ch].secretsSet);
    if (secrets?.[ch]?.[key]) set.add(key);
    n[ch].secretsSet = [...set];
  };
  mark("telegram", "botToken");
  mark("email", "smtpPassword");
  mark("discord", "webhookUrl");
  mark("webhook", "secret");
  n.healthchecks.lastPingAt = state.notifications.healthchecks.lastPingAt;
  n.healthchecks.lastPingOk = state.notifications.healthchecks.lastPingOk;
  state.notifications = n;
  return json(n);
});
route("POST", "/v1/notifications/test", async (req) => {
  const b = await body<{ channel?: string }>(req);
  const n = state.notifications;
  const chans = (["telegram", "email", "discord", "webhook", "healthchecks"] as const).filter((c) => (b.channel ? c === b.channel : n[c].enabled));
  await Bun.sleep(500);
  return json({ results: chans.map((c) => ({ channel: c, ok: !(c === "webhook" && !n.webhook.url), error: c === "webhook" && !n.webhook.url ? "URL kosong" : "" })) });
});
route("GET", "/v1/logs", (_r, _p, url) => json({ text: state.logs.slice(-Number(url.searchParams.get("lines") || 500)).join("\n") }));

Bun.serve({
  hostname: "127.0.0.1",
  port: PORT,
  async fetch(req) {
    const url = new URL(req.url);
    if (req.headers.get("x-engine-token") !== TOKEN()) return err(401, "unauthorized", "Token engine salah.");
    for (const r of routes) {
      if (r.method !== req.method) continue;
      const m = r.re.exec(url.pathname);
      if (!m) continue;
      const params: Record<string, string> = {};
      r.keys.forEach((k, i) => (params[k] = decodeURIComponent(m[i + 1]!)));
      try {
        return await r.h(req, params, url);
      } catch (e) {
        console.error(e);
        return err(500, "internal", "Kesalahan di engine mock.");
      }
    }
    return err(404, "not_found", `Endpoint ${req.method} ${url.pathname} tidak ada.`);
  },
});
console.log(`[mock-engine] http://127.0.0.1:${PORT}  token: ${tokenFile}${process.env.MOCK_EMPTY === "1" ? "  (kosong)" : ""}`);
