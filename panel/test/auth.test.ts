import { describe, expect, test, beforeEach } from "bun:test";
import { existsSync, mkdtempSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Auth, LOCK_MS, SESSION_IDLE_MS, describeClient, generateSetupCode, normalizeSetupCode, userAgentLabel } from "../src/auth";
import { openDb } from "../src/db";

let clock = 0;
let auth: Auth;
let dir: string;

beforeEach(() => {
  clock = Date.UTC(2026, 11, 15, 2);
  dir = mkdtempSync(join(tmpdir(), "bb-auth-"));
  auth = new Auth(openDb(":memory:"), dir, () => clock);
});

describe("lockout", () => {
  test("5 failures per username+IP lock for 15 minutes", async () => {
    await auth.createUser("admin", "password-yang-panjang");
    for (let i = 0; i < 4; i++) {
      const r = await auth.attempt("admin", "salah", "10.0.0.1");
      expect(r.ok).toBe(false);
      if (!r.ok) expect(r.lockedUntil).toBe(0);
    }
    const fifth = await auth.attempt("admin", "salah", "10.0.0.1");
    expect(fifth.ok).toBe(false);
    if (!fifth.ok) expect(fifth.lockedUntil).toBe(clock + LOCK_MS);

    // Even the right password is refused while locked.
    const locked = await auth.attempt("admin", "password-yang-panjang", "10.0.0.1");
    expect(locked.ok).toBe(false);

    // Another IP is not affected.
    expect((await auth.attempt("admin", "password-yang-panjang", "10.0.0.2")).ok).toBe(true);

    clock += LOCK_MS + 1000;
    expect((await auth.attempt("admin", "password-yang-panjang", "10.0.0.1")).ok).toBe(true);
  });

  test("success clears earlier failures", async () => {
    await auth.createUser("admin", "password-yang-panjang");
    for (let i = 0; i < 4; i++) await auth.attempt("admin", "salah", "ip");
    expect((await auth.attempt("admin", "password-yang-panjang", "ip")).ok).toBe(true);
    for (let i = 0; i < 4; i++) await auth.attempt("admin", "salah", "ip");
    expect(auth.lockedUntil("admin", "ip")).toBe(0);
  });

  test("unknown users count toward the lock too", async () => {
    for (let i = 0; i < 5; i++) await auth.attempt("tidakada", "x", "ip");
    expect(auth.lockedUntil("tidakada", "ip")).toBeGreaterThan(clock);
  });
});

describe("sessions", () => {
  test("stored as SHA-256, expire after 30 days idle", async () => {
    const u = await auth.createUser("admin", "password-yang-panjang");
    const token = auth.createSession(u.id, { userAgent: "Chrome di macOS", via: "SSH tunnel", ip: "127.0.0.1" });
    const row = auth.db.query("SELECT token_hash FROM sessions").get() as { token_hash: string };
    expect(row.token_hash).not.toBe(token);
    expect(row.token_hash).toHaveLength(64);
    expect(auth.getSession(token)?.user_id).toBe(u.id);

    clock += SESSION_IDLE_MS - 60_000; // activity just before expiry keeps it alive
    expect(auth.getSession(token)).not.toBeNull();
    clock += SESSION_IDLE_MS - 60_000;
    expect(auth.getSession(token)).not.toBeNull();
    clock += SESSION_IDLE_MS + 1;
    expect(auth.getSession(token)).toBeNull();
    expect(auth.listSessions(u.id)).toHaveLength(0);
  });

  test("garbage tokens are rejected", () => {
    expect(auth.getSession("")).toBeNull();
    expect(auth.getSession("x".repeat(500))).toBeNull();
    expect(auth.getSession("tidak-ada")).toBeNull();
  });

  test("kit access flag lasts 30 minutes", async () => {
    const u = await auth.createUser("admin", "password-yang-panjang");
    const token = auth.createSession(u.id, { userAgent: "", via: "", ip: "" });
    auth.grantKitAccess(auth.getSession(token)!.id);
    expect(auth.hasKitAccess(auth.getSession(token)!)).toBe(true);
    clock += 31 * 60 * 1000;
    expect(auth.hasKitAccess(auth.getSession(token)!)).toBe(false);
  });
});

describe("setup code", () => {
  test("human-typable format, 0600 file, removed after use", async () => {
    const code = generateSetupCode();
    expect(code).toMatch(/^[A-HJ-NP-Z2-9]{4}(-[A-HJ-NP-Z2-9]{4}){3}$/);
    const logs: string[] = [];
    const c = auth.ensureSetupToken((m) => logs.push(m))!;
    expect(logs.join()).toContain(c);
    expect(statSync(auth.setupTokenPath).mode & 0o777).toBe(0o600);
    expect(auth.ensureSetupToken(() => {})).toBe(c); // stable across restarts
    expect(auth.checkSetupCode(c.toLowerCase().replace(/-/g, " "))).toBe(true);
    expect(auth.checkSetupCode("AAAA-BBBB-CCCC-DDDD")).toBe(false);
    expect(normalizeSetupCode(" ab-cd ")).toBe("ABCD");
    auth.removeSetupToken();
    expect(existsSync(auth.setupTokenPath)).toBe(false);
    await auth.createUser("admin", "password-yang-panjang");
    expect(auth.ensureSetupToken(() => {})).toBeNull();
  });
});

describe("client labels", () => {
  test("user agent", () => {
    expect(userAgentLabel("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36")).toBe("Chrome di macOS");
    expect(userAgentLabel("Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0")).toBe("Firefox di Windows");
    expect(userAgentLabel("Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Version/18.0 Mobile/15E148 Safari/604.1")).toBe("Safari di iOS");
    expect(userAgentLabel("curl/8.7.1")).toBe("curl");
    expect(userAgentLabel(undefined)).toBe("Perangkat tidak dikenal");
  });
  test("via", () => {
    expect(describeClient("127.0.0.1", null)).toEqual({ ip: "127.0.0.1", via: "SSH tunnel" });
    expect(describeClient("::1", "203.0.113.9, 127.0.0.1")).toEqual({ ip: "203.0.113.9", via: "Reverse proxy" });
    expect(describeClient("198.51.100.4", "1.2.3.4")).toEqual({ ip: "198.51.100.4", via: "198.51.100.4" });
  });
});
