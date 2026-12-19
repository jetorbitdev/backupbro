import type { Database } from "bun:sqlite";
import { chmodSync, existsSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { timingSafeEqual } from "node:crypto";

export const SESSION_IDLE_MS = 30 * 24 * 60 * 60 * 1000;
export const LOCK_FAILURES = 5;
export const LOCK_MS = 15 * 60 * 1000;
export const MIN_PASSWORD = 12;
export const KIT_ACCESS_MS = 30 * 60 * 1000;
const TOUCH_EVERY_MS = 60 * 1000;
// No 0/O/1/I/L so the code can be read off a terminal and typed without guessing.
const SETUP_ALPHABET = "ABCDEFGHJKMNPQRSTUVWXYZ23456789";

export interface User {
  id: number;
  username: string;
  password_hash: string;
  created_at: number;
  password_changed_at: number;
}

export interface Session {
  id: number;
  token_hash: string;
  user_id: number;
  user_agent: string;
  via: string;
  ip: string;
  created_at: number;
  last_seen: number;
  kit_access_until: number;
}

export type Clock = () => number;

export function randomToken(bytes = 32): string {
  return Buffer.from(crypto.getRandomValues(new Uint8Array(bytes))).toString("base64url");
}

export function sha256(s: string): string {
  return new Bun.CryptoHasher("sha256").update(s).digest("hex");
}

export function safeEqual(a: string, b: string): boolean {
  const ab = Buffer.from(a);
  const bb = Buffer.from(b);
  if (ab.length !== bb.length || ab.length === 0) return false;
  return timingSafeEqual(ab, bb);
}

export function generateSetupCode(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  let out = "";
  for (let i = 0; i < 16; i++) {
    if (i > 0 && i % 4 === 0) out += "-";
    out += SETUP_ALPHABET[(bytes[i] ?? 0) % SETUP_ALPHABET.length];
  }
  return out;
}

export function normalizeSetupCode(s: string): string {
  return s.toUpperCase().replace(/[^A-Z0-9]/g, "");
}

/** "Chrome di macOS", "Firefox di Windows", "curl". */
export function userAgentLabel(ua: string | null | undefined): string {
  if (!ua) return "Perangkat tidak dikenal";
  const s = ua;
  let browser = "";
  if (/curl\//i.test(s)) return "curl";
  if (/Edg\//.test(s)) browser = "Edge";
  else if (/OPR\/|Opera/.test(s)) browser = "Opera";
  else if (/Firefox\/|FxiOS/.test(s)) browser = "Firefox";
  else if (/Chrome\/|CriOS/.test(s)) browser = "Chrome";
  else if (/Safari\//.test(s)) browser = "Safari";
  let os = "";
  if (/iPhone|iPad|iPod/.test(s)) os = "iOS";
  else if (/Android/.test(s)) os = "Android";
  else if (/Windows/.test(s)) os = "Windows";
  else if (/Mac OS X|Macintosh/.test(s)) os = "macOS";
  else if (/CrOS/.test(s)) os = "ChromeOS";
  else if (/Linux/.test(s)) os = "Linux";
  if (browser && os) return `${browser} di ${os}`;
  return browser || os || "Perangkat tidak dikenal";
}

export function isLoopback(addr: string): boolean {
  return addr === "127.0.0.1" || addr === "::1" || addr === "::ffff:127.0.0.1" || addr.startsWith("127.");
}

/** Where the request came from, for the sessions table and lockout key. */
export function describeClient(remoteAddr: string, forwardedFor: string | null): { ip: string; via: string } {
  if (isLoopback(remoteAddr)) {
    const fwd = forwardedFor?.split(",")[0]?.trim();
    if (fwd) return { ip: fwd, via: "Reverse proxy" };
    return { ip: remoteAddr, via: "SSH tunnel" };
  }
  return { ip: remoteAddr, via: remoteAddr || "Tidak diketahui" };
}

export class Auth {
  constructor(
    readonly db: Database,
    readonly dataDir: string,
    readonly now: Clock = Date.now,
  ) {}

  // ---- users ----

  userCount(): number {
    return (this.db.query("SELECT COUNT(*) AS n FROM users").get() as { n: number }).n;
  }

  findUser(username: string): User | null {
    return (this.db.query("SELECT * FROM users WHERE username = ?").get(username) as User | null) ?? null;
  }

  getUser(id: number): User | null {
    return (this.db.query("SELECT * FROM users WHERE id = ?").get(id) as User | null) ?? null;
  }

  async createUser(username: string, password: string): Promise<User> {
    const hash = await Bun.password.hash(password, HASH_OPTS);
    const t = this.now();
    this.db
      .query("INSERT INTO users (username, password_hash, created_at, password_changed_at) VALUES (?, ?, ?, ?)")
      .run(username, hash, t, t);
    return this.findUser(username)!;
  }

  async setPassword(userId: number, password: string): Promise<void> {
    const hash = await Bun.password.hash(password, HASH_OPTS);
    this.db.query("UPDATE users SET password_hash = ?, password_changed_at = ? WHERE id = ?").run(hash, this.now(), userId);
  }

  async verifyPassword(user: User, password: string): Promise<boolean> {
    if (!password) return false;
    try {
      return await Bun.password.verify(password, user.password_hash);
    } catch {
      return false;
    }
  }

  // ---- lockout (per username + IP) ----

  lockedUntil(username: string, ip: string): number {
    const since = this.now() - LOCK_MS;
    const rows = this.db
      .query("SELECT at FROM login_attempts WHERE username = ? AND ip = ? AND at > ? ORDER BY at DESC LIMIT ?")
      .all(username, ip, since, LOCK_FAILURES) as { at: number }[];
    if (rows.length < LOCK_FAILURES) return 0;
    return (rows[0]?.at ?? 0) + LOCK_MS;
  }

  recordFailure(username: string, ip: string): void {
    this.db.query("INSERT INTO login_attempts (username, ip, at) VALUES (?, ?, ?)").run(username, ip, this.now());
  }

  clearFailures(username: string, ip: string): void {
    this.db.query("DELETE FROM login_attempts WHERE username = ? AND ip = ?").run(username, ip);
  }

  /**
   * Password check with lockout. Used by login and by every re-auth prompt
   * (recovery kit, password change) so all of them share the same budget.
   */
  async attempt(
    username: string,
    password: string,
    ip: string,
  ): Promise<{ ok: true; user: User } | { ok: false; lockedUntil: number }> {
    const locked = this.lockedUntil(username, ip);
    if (locked > this.now()) return { ok: false, lockedUntil: locked };
    const user = this.findUser(username);
    // Hash anyway on unknown users so timing does not reveal which usernames exist.
    const ok = user ? await this.verifyPassword(user, password) : (await Bun.password.verify(password || "x", dummyHash()), false);
    if (ok && user) {
      this.clearFailures(username, ip);
      return { ok: true, user };
    }
    this.recordFailure(username, ip);
    const after = this.lockedUntil(username, ip);
    return { ok: false, lockedUntil: after > this.now() ? after : 0 };
  }

  // ---- sessions ----

  createSession(userId: number, meta: { userAgent: string; via: string; ip: string }): string {
    const token = randomToken(32);
    const t = this.now();
    this.db
      .query(
        "INSERT INTO sessions (token_hash, user_id, user_agent, via, ip, created_at, last_seen) VALUES (?, ?, ?, ?, ?, ?, ?)",
      )
      .run(sha256(token), userId, meta.userAgent, meta.via, meta.ip, t, t);
    return token;
  }

  getSession(token: string | undefined | null): Session | null {
    if (!token || token.length > 200) return null;
    const s = this.db.query("SELECT * FROM sessions WHERE token_hash = ?").get(sha256(token)) as Session | null;
    if (!s) return null;
    const t = this.now();
    if (t - s.last_seen > SESSION_IDLE_MS) {
      this.db.query("DELETE FROM sessions WHERE id = ?").run(s.id);
      return null;
    }
    if (t - s.last_seen > TOUCH_EVERY_MS) {
      this.db.query("UPDATE sessions SET last_seen = ? WHERE id = ?").run(t, s.id);
      s.last_seen = t;
    }
    return s;
  }

  listSessions(userId: number): Session[] {
    return this.db.query("SELECT * FROM sessions WHERE user_id = ? ORDER BY last_seen DESC").all(userId) as Session[];
  }

  deleteSession(id: number, userId: number): void {
    this.db.query("DELETE FROM sessions WHERE id = ? AND user_id = ?").run(id, userId);
  }

  deleteOtherSessions(userId: number, keepId: number): void {
    this.db.query("DELETE FROM sessions WHERE user_id = ? AND id != ?").run(userId, keepId);
  }

  grantKitAccess(sessionId: number): void {
    this.db.query("UPDATE sessions SET kit_access_until = ? WHERE id = ?").run(this.now() + KIT_ACCESS_MS, sessionId);
  }

  revokeKitAccess(sessionId: number): void {
    this.db.query("UPDATE sessions SET kit_access_until = 0 WHERE id = ?").run(sessionId);
  }

  hasKitAccess(s: Session): boolean {
    return s.kit_access_until > this.now();
  }

  /** Drop expired sessions and stale login attempts. Cheap; called on an interval. */
  cleanup(): void {
    const t = this.now();
    this.db.query("DELETE FROM sessions WHERE last_seen < ?").run(t - SESSION_IDLE_MS);
    this.db.query("DELETE FROM login_attempts WHERE at < ?").run(t - LOCK_MS);
  }

  // ---- first-run setup code ----

  get setupTokenPath(): string {
    return join(this.dataDir, "setup.token");
  }

  /** Returns the current setup code, creating it if needed. Null once a user exists. */
  ensureSetupToken(log: (msg: string) => void = console.log): string | null {
    if (this.userCount() > 0) return null;
    const path = this.setupTokenPath;
    if (existsSync(path)) {
      const existing = readFileSync(path, "utf8").trim();
      if (existing) return existing;
    }
    const code = generateSetupCode();
    writeFileSync(path, code + "\n", { mode: 0o600 });
    chmodSync(path, 0o600);
    log(`[backupbro] Kode setup panel: ${code}  (juga tersimpan di ${path})`);
    return code;
  }

  checkSetupCode(input: string): boolean {
    const path = this.setupTokenPath;
    if (!existsSync(path)) return false;
    const expected = normalizeSetupCode(readFileSync(path, "utf8"));
    return safeEqual(normalizeSetupCode(input), expected);
  }

  removeSetupToken(): void {
    rmSync(this.setupTokenPath, { force: true });
  }
}

// OWASP's argon2id baseline (19 MiB, t=2): Bun's default of 64 MiB is a lot on a 512 MB VPS.
const HASH_OPTS = { algorithm: "argon2id", memoryCost: 19456, timeCost: 2 } as const;

let dummy: string | null = null;
/** Hash of a throwaway string, only used to equalise timing for unknown usernames. */
function dummyHash(): string {
  dummy ??= Bun.password.hashSync(randomToken(12), HASH_OPTS);
  return dummy;
}
