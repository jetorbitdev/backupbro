import { afterAll, beforeEach, describe, expect, test } from "bun:test";
import { existsSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Auth, SESSION_IDLE_MS } from "../src/auth";
import { openDb } from "../src/db";
import { EngineClient } from "../src/engine";
import { createApp } from "../src/server";

// ---------- fake engine that records what the panel sends ----------
interface Seen {
  method: string;
  path: string;
  token: string | null;
  cookie: string | null;
  contentType: string | null;
  body: string;
}
const seen: Seen[] = [];
let kitConfirmedAt: string | null = null;
let engineToken = "token-awal";

const engine = Bun.serve({
  port: 0,
  hostname: "127.0.0.1",
  async fetch(req) {
    const url = new URL(req.url);
    const s: Seen = { method: req.method, path: url.pathname + url.search, token: req.headers.get("x-engine-token"), cookie: req.headers.get("cookie"), contentType: req.headers.get("content-type"), body: await req.text() };
    seen.push(s);
    if (s.token !== engineToken) return Response.json({ error: "token salah", code: "unauthorized" }, { status: 401 });
    const p = url.pathname;
    if (p === "/v1/health") return Response.json({ ok: true, version: "t", resticVersion: "0", hostname: "vps-uji", os: "Linux", time: new Date().toISOString(), timezone: "Asia/Jakarta" });
    if (p === "/v1/state") return Response.json({ configured: true, destinations: 1, jobs: 1, recoveryKitConfirmedAt: kitConfirmedAt });
    if (p === "/v1/recovery-kit") return Response.json({ destinationId: "d1", repository: "s3:x", storageLabel: "B2", repoPassword: "rahasia-repo", createdAt: new Date().toISOString(), hostname: "vps-uji", includesCredentials: url.searchParams.get("includeCredentials") === "true", text: "BACKUPBRO RECOVERY KIT\nPassword backup: rahasia-repo\n", filename: "backupbro-recovery-kit-vps-uji.txt" });
    if (p === "/v1/jobs" && req.method === "POST") return Response.json({ id: "j9" }, { status: 201 });
    if (p === "/v1/jobs/j1" && req.method === "DELETE") return new Response(null, { status: 204 });
    if (p === "/v1/echo") return Response.json({ ok: true }, { status: 200 });
    return Response.json({ error: "tidak ada", code: "not_found" }, { status: 404 });
  },
});
afterAll(() => engine.stop(true));

// ---------- panel under test ----------
let clock = Date.now();
let dir: string;
let auth: Auth;
let app: ReturnType<typeof createApp>;
const ORIGIN = "http://panel.test";
const PASSWORD = "password-admin-panjang";

function setup() {
  dir = mkdtempSync(join(tmpdir(), "bb-srv-"));
  writeFileSync(join(dir, "engine.token"), engineToken + "\n");
  auth = new Auth(openDb(":memory:"), dir, () => clock);
  const client = new EngineClient({ url: `http://127.0.0.1:${engine.port}`, socket: "", tokenFile: join(dir, "engine.token") });
  app = createApp({ auth, engine: client, config: { version: "test" }, log: () => {} });
}

/** Minimal browser: keeps cookies, sends Origin on unsafe methods. */
class Browser {
  jar = new Map<string, string>();
  constructor(readonly remote = "127.0.0.1") {}
  get csrf() {
    return this.jar.get("bb_csrf") ?? "";
  }
  async req(path: string, init: RequestInit & { form?: Record<string, string>; json?: unknown; noOrigin?: boolean } = {}) {
    const headers = new Headers(init.headers);
    headers.set("host", "panel.test");
    if (this.jar.size) headers.set("cookie", [...this.jar].map(([k, v]) => `${k}=${v}`).join("; "));
    let body = init.body;
    if (init.form) {
      headers.set("content-type", "application/x-www-form-urlencoded");
      body = new URLSearchParams(init.form).toString();
    } else if (init.json !== undefined) {
      headers.set("content-type", "application/json");
      body = JSON.stringify(init.json);
    }
    const method = init.method ?? (body ? "POST" : "GET");
    if (method !== "GET" && !init.noOrigin && !headers.has("origin")) headers.set("origin", ORIGIN);
    const res = await app.request(`${ORIGIN}${path}`, { method, headers, body }, { remoteAddr: this.remote });
    for (const c of res.headers.getSetCookie()) {
      const [pair] = c.split(";");
      const [k, ...v] = pair!.split("=");
      const val = v.join("=");
      if (/Max-Age=0/i.test(c) || val === "") this.jar.delete(k!);
      else this.jar.set(k!, val);
    }
    return res;
  }
  async login(password = PASSWORD) {
    await this.req("/login");
    return this.req("/login", { form: { _csrf: this.csrf, username: "admin", password } });
  }
}

async function withAdmin() {
  await auth.createUser("admin", PASSWORD);
  const b = new Browser();
  const r = await b.login();
  expect(r.status).toBe(302);
  return b;
}

beforeEach(() => {
  seen.length = 0;
  kitConfirmedAt = "2026-12-01T00:00:00Z";
  engineToken = "token-awal";
  clock = Date.now();
  setup();
});

describe("first run", () => {
  test("everything redirects to /setup and the code is required", async () => {
    const b = new Browser();
    const r = await b.req("/");
    expect(r.status).toBe(302);
    expect(r.headers.get("location")).toBe("/setup");
    expect((await b.req("/setup")).status).toBe(200);
    const code = (await Bun.file(join(dir, "setup.token")).text()).trim();

    const bad = await b.req("/setup", { form: { _csrf: b.csrf, code: "AAAA-BBBB-CCCC-DDDD", username: "admin", password: PASSWORD, confirm: PASSWORD } });
    expect(bad.status).toBe(400);
    expect(await bad.text()).toContain("Kode setup salah");

    const short = await b.req("/setup", { form: { _csrf: b.csrf, code, username: "admin", password: "pendek", confirm: "pendek" } });
    expect(await short.text()).toContain("minimal 12 karakter");

    const ok = await b.req("/setup", { form: { _csrf: b.csrf, code, username: "admin", password: PASSWORD, confirm: PASSWORD } });
    expect(ok.status).toBe(302);
    expect(ok.headers.get("location")).toBe("/");
    expect(existsSync(join(dir, "setup.token"))).toBe(false);
    expect(b.jar.get("bb_session")).toBeTruthy();
    // Setup is closed now.
    expect((await b.req("/setup")).headers.get("location")).toBe("/");
  });
});

describe("auth", () => {
  test("login sets a HttpOnly SameSite=Strict cookie; Secure behind https proxy", async () => {
    await auth.createUser("admin", PASSWORD);
    const b = new Browser();
    await b.req("/login");
    const r = await b.req("/login", { form: { _csrf: b.csrf, username: "admin", password: PASSWORD }, headers: { "x-forwarded-proto": "https", origin: "https://panel.test" } });
    const cookie = r.headers.getSetCookie().find((c) => c.startsWith("bb_session="))!;
    expect(cookie).toContain("HttpOnly");
    expect(cookie).toContain("SameSite=Strict");
    expect(cookie).toContain("Secure");
    expect(cookie).toContain("Path=/");
  });

  test("5 wrong passwords lock the account for this IP", async () => {
    await auth.createUser("admin", PASSWORD);
    const b = new Browser("203.0.113.5");
    for (let i = 0; i < 4; i++) expect((await b.login("salah-salah")).status).toBe(401);
    const fifth = await b.login("salah-salah");
    expect(fifth.status).toBe(429);
    expect(await fifth.text()).toContain("dikunci sementara");
    expect((await b.login()).status).toBe(429);
    clock += 15 * 60 * 1000 + 1;
    expect((await b.login()).status).toBe(302);
  });

  test("pages and API require a session", async () => {
    await auth.createUser("admin", PASSWORD);
    const b = new Browser();
    const page = await b.req("/jadwal");
    expect(page.status).toBe(302);
    expect(page.headers.get("location")).toBe("/login?next=%2Fjadwal");
    const api = await b.req("/api/jobs");
    expect(api.status).toBe(401);
    expect(seen.filter((s) => s.path.startsWith("/v1/jobs"))).toHaveLength(0);
  });

  test("sessions expire after 30 days idle", async () => {
    const b = await withAdmin();
    expect((await b.req("/api/echo")).status).toBe(200);
    clock += SESSION_IDLE_MS + 1000;
    expect((await b.req("/api/echo")).status).toBe(401);
  });

  test("open redirect via next is ignored", async () => {
    await auth.createUser("admin", PASSWORD);
    const b = new Browser();
    await b.req("/login");
    const r = await b.req("/login", { form: { _csrf: b.csrf, username: "admin", password: PASSWORD, next: "//evil.example" } });
    expect(r.headers.get("location")).toBe("/");
  });
});

describe("CSRF", () => {
  test("missing or wrong token is rejected before reaching the engine", async () => {
    const b = await withAdmin();
    const none = await b.req("/api/jobs", { method: "POST", json: {} });
    expect(none.status).toBe(403);
    expect((await none.json()).code).toBe("bad_csrf");
    const wrong = await b.req("/api/jobs", { method: "POST", json: {}, headers: { "x-bb-csrf": "x".repeat(43) } });
    expect(wrong.status).toBe(403);
    expect(seen.some((s) => s.path === "/v1/jobs")).toBe(false);
    const ok = await b.req("/api/jobs", { method: "POST", json: { name: "a" }, headers: { "x-bb-csrf": b.csrf } });
    expect(ok.status).toBe(201);
  });

  test("cross-origin requests are rejected even with a token", async () => {
    const b = await withAdmin();
    const r = await b.req("/api/jobs/j1", { method: "DELETE", headers: { "x-bb-csrf": b.csrf, origin: "https://evil.example" } });
    expect(r.status).toBe(403);
    expect((await r.json()).code).toBe("bad_origin");
  });

  test("form posts need the hidden _csrf field", async () => {
    await auth.createUser("admin", PASSWORD);
    const b = new Browser();
    await b.req("/login");
    const r = await b.req("/login", { form: { username: "admin", password: PASSWORD } });
    expect(r.status).toBe(403);
  });
});

describe("security headers", () => {
  test("CSP without inline scripts, no framing, no referrer", async () => {
    const r = await new Browser().req("/setup");
    const csp = r.headers.get("content-security-policy")!;
    expect(csp).toContain("script-src 'self'");
    expect(csp).not.toContain("unsafe-inline");
    expect(r.headers.get("x-frame-options")).toBe("DENY");
    expect(r.headers.get("referrer-policy")).toBe("no-referrer");
    const html = await r.text();
    expect(html).not.toMatch(/<script>(?!\s*<\/script>)/);
    expect(html).not.toMatch(/ style="/);
  });

  test("assets are cached forever only with the right hash", async () => {
    const b = new Browser();
    const html = await (await b.req("/setup")).text();
    const href = /href="(\/assets\/app\.css\?v=[^"]+)"/.exec(html)![1]!;
    const css = await b.req(href);
    expect(css.headers.get("cache-control")).toContain("immutable");
    expect((await b.req("/assets/app.css?v=lama")).headers.get("cache-control")).toBe("no-cache");
  });
});

describe("engine proxy", () => {
  test("forwards method, path, query, body and engine token; strips browser cookies", async () => {
    const b = await withAdmin();
    seen.length = 0;
    const r = await b.req("/api/echo?limit=5&x=1", { method: "PUT", json: { a: 1 }, headers: { "x-bb-csrf": b.csrf } });
    expect(r.status).toBe(200);
    const s = seen.find((x) => x.path.startsWith("/v1/echo"))!;
    expect(s.method).toBe("PUT");
    expect(s.path).toBe("/v1/echo?limit=5&x=1");
    expect(s.token).toBe("token-awal");
    expect(s.cookie).toBeNull();
    expect(s.contentType).toBe("application/json");
    expect(JSON.parse(s.body)).toEqual({ a: 1 });
    expect(r.headers.get("cache-control")).toBe("no-store");
  });

  test("passes engine errors through and re-reads a rotated token", async () => {
    const b = await withAdmin();
    expect((await b.req("/api/tidak-ada")).status).toBe(404);
    engineToken = "token-baru";
    writeFileSync(join(dir, "engine.token"), "token-baru\n");
    expect((await b.req("/api/echo")).status).toBe(200);
  });

  test("rejects path tricks", async () => {
    const b = await withAdmin();
    expect((await b.req("/api/jobs%2F..%2Fsettings")).status).toBe(400);
  });

  test("unreachable engine gives a friendly error", async () => {
    const b = await withAdmin();
    const client = new EngineClient({ url: "http://127.0.0.1:1", socket: "", tokenFile: join(dir, "engine.token") });
    app = createApp({ auth, engine: client, config: { version: "test" }, log: () => {} });
    const api = await b.req("/api/jobs");
    expect(api.status).toBe(502);
    expect((await api.json()).code).toBe("engine_unreachable");
    const page = await b.req("/jadwal");
    expect(page.status).toBe(503);
    expect(await page.text()).toContain("Engine tidak bisa dihubungi");
  });
});

describe("recovery kit gate", () => {
  test("generic proxy never serves the kit", async () => {
    const b = await withAdmin();
    const r = await b.req("/api/recovery-kit");
    expect(r.status).toBe(403);
    expect(seen.some((s) => s.path.startsWith("/v1/recovery-kit"))).toBe(false);
  });

  test("requires the admin password", async () => {
    const b = await withAdmin();
    const h = { "x-bb-csrf": b.csrf };
    const none = await b.req("/api/recovery-kit", { method: "POST", json: {}, headers: h });
    expect(none.status).toBe(403);
    expect((await none.json()).code).toBe("password_required");
    const wrong = await b.req("/api/recovery-kit", { method: "POST", json: { password: "salah" }, headers: h });
    expect((await wrong.json()).code).toBe("wrong_password");
    const ok = await b.req("/api/recovery-kit", { method: "POST", json: { password: PASSWORD, includeCredentials: true, destinationId: "d1" }, headers: h });
    expect(ok.status).toBe(200);
    expect((await ok.json()).repoPassword).toBe("rahasia-repo");
    expect(seen.some((s) => s.path === "/v1/recovery-kit?destinationId=d1&includeCredentials=true")).toBe(true);
  });

  test("download.txt is a text attachment behind the same password", async () => {
    const b = await withAdmin();
    const denied = await b.req("/api/recovery-kit/download.txt", { form: { _csrf: b.csrf, password: "" } });
    expect(denied.headers.get("content-type")).toContain("text/html");
    const r = await b.req("/api/recovery-kit/download.txt", { form: { _csrf: b.csrf, password: PASSWORD } });
    expect(r.status).toBe(200);
    expect(r.headers.get("content-type")).toContain("text/plain");
    expect(r.headers.get("content-disposition")).toBe('attachment; filename="backupbro-recovery-kit-vps-uji.txt"');
    expect(await r.text()).toContain("BACKUPBRO RECOVERY KIT");
  });

  test("wrong kit passwords count toward the login lockout", async () => {
    const b = await withAdmin();
    for (let i = 0; i < 5; i++) await b.req("/api/recovery-kit", { method: "POST", json: { password: "salah" }, headers: { "x-bb-csrf": b.csrf } });
    const r = await b.req("/api/recovery-kit", { method: "POST", json: { password: PASSWORD }, headers: { "x-bb-csrf": b.csrf } });
    expect(r.status).toBe(429);
  });

  test("first-time wizard gets 30 minutes without password", async () => {
    kitConfirmedAt = null;
    const b = await withAdmin();
    const h = { "x-bb-csrf": b.csrf };
    expect((await b.req("/api/recovery-kit", { method: "POST", json: {}, headers: h })).status).toBe(403);
    const job = await b.req("/api/jobs", { method: "POST", json: { name: "x" }, headers: { ...h, "x-bb-wizard": "1" } });
    expect(job.status).toBe(201);
    expect((await b.req("/api/recovery-kit", { method: "POST", json: {}, headers: h })).status).toBe(200);
    expect((await b.req("/recovery-kit/print")).status).toBe(200);
    clock += 31 * 60 * 1000;
    expect((await b.req("/api/recovery-kit", { method: "POST", json: {}, headers: h })).status).toBe(403);
  });

  test("no wizard bypass once the kit was confirmed before", async () => {
    const b = await withAdmin();
    const h = { "x-bb-csrf": b.csrf };
    await b.req("/api/jobs", { method: "POST", json: { name: "x" }, headers: { ...h, "x-bb-wizard": "1" } });
    expect((await b.req("/api/recovery-kit", { method: "POST", json: {}, headers: h })).status).toBe(403);
  });
});

describe("keamanan", () => {
  test("changing the password signs out other sessions", async () => {
    const a = await withAdmin();
    const other = new Browser();
    await other.login();
    expect((await other.req("/api/echo")).status).toBe(200);
    const r = await a.req("/keamanan/password", { form: { _csrf: a.csrf, current: PASSWORD, password: "password-baru-panjang", confirm: "password-baru-panjang" } });
    expect(r.headers.get("location")).toBe("/keamanan?ok=password");
    expect((await other.req("/api/echo")).status).toBe(401);
    expect((await a.req("/api/echo")).status).toBe(200);
  });
});
