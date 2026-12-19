// Indonesian formatting helpers. Pure functions, bundled into client scripts too.

const DAYS = ["Min", "Sen", "Sel", "Rab", "Kam", "Jum", "Sab"];
const DAYS_LONG = ["Minggu", "Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu"];
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "Mei", "Jun", "Jul", "Agu", "Sep", "Okt", "Nov", "Des"];

export interface ZonedParts {
  year: number;
  month: number; // 1-12
  day: number;
  hour: number;
  minute: number;
  weekday: number; // 0 = Minggu
}

const dtfCache = new Map<string, Intl.DateTimeFormat>();

function dtf(tz: string): Intl.DateTimeFormat {
  let f = dtfCache.get(tz);
  if (!f) {
    try {
      f = new Intl.DateTimeFormat("en-US", {
        timeZone: tz,
        year: "numeric",
        month: "numeric",
        day: "numeric",
        hour: "numeric",
        minute: "numeric",
        hourCycle: "h23",
        weekday: "short",
      });
    } catch {
      f = new Intl.DateTimeFormat("en-US", {
        timeZone: "UTC",
        year: "numeric",
        month: "numeric",
        day: "numeric",
        hour: "numeric",
        minute: "numeric",
        hourCycle: "h23",
        weekday: "short",
      });
    }
    dtfCache.set(tz, f);
  }
  return f;
}

const WD: Record<string, number> = { Sun: 0, Mon: 1, Tue: 2, Wed: 3, Thu: 4, Fri: 5, Sat: 6 };

export function zonedParts(d: Date, tz: string): ZonedParts {
  const p: Record<string, string> = {};
  for (const part of dtf(tz).formatToParts(d)) p[part.type] = part.value;
  return {
    year: Number(p.year),
    month: Number(p.month),
    day: Number(p.day),
    hour: Number(p.hour) % 24,
    minute: Number(p.minute),
    weekday: WD[p.weekday ?? "Sun"] ?? 0,
  };
}

function toDate(v: string | Date | null | undefined): Date | null {
  if (!v) return null;
  const d = v instanceof Date ? v : new Date(v);
  return Number.isNaN(d.getTime()) ? null : d;
}

const pad = (n: number) => String(n).padStart(2, "0");

/** Day difference between two calendar dates in tz (a - b). */
function dayDiff(a: ZonedParts, b: ZonedParts): number {
  return Math.round((Date.UTC(a.year, a.month - 1, a.day) - Date.UTC(b.year, b.month - 1, b.day)) / 86400000);
}

export function fmtTime(v: string | Date | null | undefined, tz: string): string {
  const d = toDate(v);
  if (!d) return "–";
  const p = zonedParts(d, tz);
  return `${pad(p.hour)}:${pad(p.minute)}`;
}

/** "Hari ini" | "Kemarin" | "Besok" | "Min 13 Des" | "13 Des 2025" */
export function fmtDay(v: string | Date | null | undefined, tz: string, now: Date = new Date()): string {
  const d = toDate(v);
  if (!d) return "–";
  const p = zonedParts(d, tz);
  const n = zonedParts(now, tz);
  const diff = dayDiff(p, n);
  if (diff === 0) return "Hari ini";
  if (diff === -1) return "Kemarin";
  if (diff === 1) return "Besok";
  if (p.year !== n.year) return `${p.day} ${MONTHS[p.month - 1]} ${p.year}`;
  return `${DAYS[p.weekday]} ${p.day} ${MONTHS[p.month - 1]}`;
}

/** "Hari ini, 06:00" · "Kemarin, 16:42" · "Min 13 Des, 02:00" */
export function fmtDateTime(v: string | Date | null | undefined, tz: string, now: Date = new Date()): string {
  const d = toDate(v);
  if (!d) return "–";
  return `${fmtDay(d, tz, now)}, ${fmtTime(d, tz)}`;
}

/** For use mid-sentence: "hari ini pukul 06:00", "kemarin pukul 16:42", "Min 13 Des pukul 02:00". */
export function fmtDateTimeInline(v: string | Date | null | undefined, tz: string, now: Date = new Date()): string {
  const d = toDate(v);
  if (!d) return "–";
  const day = fmtDay(d, tz, now);
  const lower = day === "Hari ini" || day === "Kemarin" || day === "Besok" ? day.toLowerCase() : day;
  return `${lower} pukul ${fmtTime(d, tz)}`;
}

/** "15 Des 2026" */
export function fmtDate(v: string | Date | null | undefined, tz: string): string {
  const d = toDate(v);
  if (!d) return "–";
  const p = zonedParts(d, tz);
  return `${p.day} ${MONTHS[p.month - 1]} ${p.year}`;
}

/** "Baru saja" · "5 menit lalu" · "3 jam lalu" · "Kemarin" · "2 hari lalu" */
export function fmtAgo(v: string | Date | null | undefined, tz: string, now: Date = new Date()): string {
  const d = toDate(v);
  if (!d) return "–";
  const sec = Math.round((now.getTime() - d.getTime()) / 1000);
  if (sec < 0) return fmtDateTime(d, tz, now);
  if (sec < 60) return "Baru saja";
  if (sec < 3600) return `${Math.floor(sec / 60)} menit lalu`;
  const days = -dayDiff(zonedParts(d, tz), zonedParts(now, tz));
  if (days === 0) return `${Math.floor(sec / 3600)} jam lalu`;
  if (days === 1) return "Kemarin";
  if (days < 30) return `${days} hari lalu`;
  if (days < 365) return `${Math.floor(days / 30)} bulan lalu`;
  return `${Math.floor(days / 365)} tahun lalu`;
}

export function weekdayShort(v: string | Date, tz: string): string {
  const d = toDate(v);
  return d ? (DAYS[zonedParts(d, tz).weekday] ?? "") : "";
}

export function weekdayLong(v: string | Date, tz: string): string {
  const d = toDate(v);
  return d ? (DAYS_LONG[zonedParts(d, tz).weekday] ?? "") : "";
}

/** Weekday name for a plain calendar date ("2026-12-14"), independent of tz. */
export function weekdayOfDate(date: string, long = false): string {
  const [y, m, d] = date.split("-").map(Number);
  const wd = new Date(Date.UTC(y ?? 1970, (m ?? 1) - 1, d ?? 1)).getUTCDay();
  return (long ? DAYS_LONG : DAYS)[wd] ?? "";
}

function decimal(n: number, digits: number): string {
  return n.toFixed(digits).replace(".", ",");
}

/** Binary units with Indonesian decimal comma: "18,4 GB", "84 MB", "4 KB". */
export function fmtBytes(bytes: number | null | undefined): string {
  if (bytes == null || !Number.isFinite(bytes)) return "–";
  if (bytes < 1024) return `${Math.max(0, Math.round(bytes))} B`;
  const units = ["KB", "MB", "GB", "TB", "PB"];
  let v = bytes;
  let i = -1;
  do {
    v /= 1024;
    i++;
  } while (v >= 1024 && i < units.length - 1);
  const unit = units[i] ?? "PB";
  let s: string;
  if (i >= 2) s = v >= 100 ? String(Math.round(v)) : decimal(v, 1);
  else s = v < 10 && Math.round(v * 10) % 10 !== 0 ? decimal(v, 1) : String(Math.round(v));
  return `${s} ${unit}`;
}

/** "48 detik" · "2 menit 5 detik" · "1 jam 3 menit" */
export function fmtDuration(ms: number | null | undefined): string {
  if (ms == null || !Number.isFinite(ms) || ms < 0) return "–";
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s} detik`;
  const m = Math.floor(s / 60);
  const rs = s % 60;
  if (m < 60) return rs ? `${m} menit ${rs} detik` : `${m} menit`;
  const h = Math.floor(m / 60);
  const rm = m % 60;
  return rm ? `${h} jam ${rm} menit` : `${h} jam`;
}

export function fmtNumber(n: number): string {
  return String(Math.round(n)).replace(/\B(?=(\d{3})+(?!\d))/g, ".");
}

/** "pulihkan-15des" style suffix for default restore folders. */
export function restoreFolderName(now: Date, tz: string): string {
  const p = zonedParts(now, tz);
  return `pulihkan-${p.day}${(MONTHS[p.month - 1] ?? "").toLowerCase()}`;
}

export const STATUS_LABEL: Record<string, string> = {
  success: "Berhasil",
  failed: "Gagal",
  partial: "Sebagian",
  running: "Berjalan",
  queued: "Antre",
};

export const STATUS_TONE: Record<string, "ok" | "danger" | "warn" | "info" | "muted"> = {
  success: "ok",
  failed: "danger",
  partial: "warn",
  running: "info",
  queued: "muted",
};
