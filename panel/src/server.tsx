import type { Access } from "./config";
import { Hono, type Context } from "hono";
import { getCookie, setCookie, deleteCookie } from "hono/cookie";
import type { Auth, Session, User } from "./auth";
import { USERNAME_RE } from "./cli";
import { describeClient, MIN_PASSWORD, randomToken, safeEqual, userAgentLabel } from "./auth";
import type { Config } from "./config";
import { EngineClient, EngineError } from "./engine";
import { DOCKER_RUNTIME, logCommand, unreachableMessage, type Runtime } from "./runtime";
import { getAsset } from "./assets";
import type { EngineState, Health, RecoveryKit } from "./types";
import { registerPages } from "./pages";
import type { PageCtx } from "./views/ui";
import { ErrorPage, LoginPage, SetupPage } from "./views/auth";
import { KitPasswordPage, KitPrintPage } from "./views/kit";

export interface RemoteInfo {
  requestIP(req: Request): { address: string } | null;
}

export type AppEnv = {
  Bindings: { server?: RemoteInfo; remoteAddr?: string };
  Variables: {
    session: Session | null;
    user: User | null;
    csrf: string;
    client: { ip: string; via: string };
  };
};

export type Ctx = Context<AppEnv>;

export interface AppDeps {
  auth: Auth;
  engine: EngineClient;
  config: Pick<Config, "version">;
  access?: Access;
  runtime?: Runtime;
  log?: (msg: string) => void;
}

const DEFAULT_ACCESS: Access = { mode: "local", listen: "127.0.0.1:8080", url: null, tls: null };

export const SESSION_COOKIE = "bb_session";
export const CSRF_COOKIE = "bb_csrf";
const SESSION_MAX_AGE = 30 * 24 * 60 * 60;
const PUBLIC_PATHS = new Set(["/login", "/setup", "/healthz"]);
const UNSAFE = new Set(["POST", "PUT", "DELETE", "PATCH"]);

const CSP = [
  "default-src 'none'",
  "script-src 'self'",
  "style-src 'self'",
  "img-src 'self' data:",
  "connect-src 'self'",
  "form-action 'self'",
  "frame-ancestors 'none'",
  "base-uri 'none'",
].join("; ");

/** Health (timezone, hostname) cached briefly so each page render costs one engine call less. */
export class MetaCache {
  private value: Health | null = null;
  private at = 0;
  constructor(private engine: EngineClient) {}
  async get(): Promise<Health | null> {
    if (this.value && Date.now() - this.at < 60_000) return this.value;
    try {
      this.value = await this.engine.request<Health>("GET", "/v1/health", undefined, 5000);
      this.at = Date.now();
    } catch {
      // keep a stale value if we have one; pages still render with it
    }
    return this.value;
  }
  invalidate(): void {
    this.at = 0;
  }
}

const LOCAL_TZ = (() => {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
})();

export function isHttps(c: Ctx): boolean {
  const xf = c.req.header("x-forwarded-proto");
  if (xf) return xf.split(",")[0]?.trim().toLowerCase() === "https";
  return new URL(c.req.url).protocol === "https:";
}

function remoteAddr(c: Ctx): string {
  if (c.env?.remoteAddr) return c.env.remoteAddr;
  try {
    return c.env?.server?.requestIP(c.req.raw)?.address ?? "";
  } catch {
    return "";
  }
}

function expectedOrigin(c: Ctx): string {
  const host = c.req.header("x-forwarded-host")?.split(",")[0]?.trim() || c.req.header("host") || new URL(c.req.url).host;
  return `${isHttps(c) ? "https" : "http"}://${host}`;
}

function isApi(c: Ctx): boolean {
  return c.req.path.startsWith("/api/");
}

function jsonError(c: Ctx, status: number, code: string, error: string) {
  return c.json({ error, code }, status as 400);
}

export function safeNext(next: string | undefined | null): string | null {
  if (!next || !next.startsWith("/") || next.startsWith("//") || next.startsWith("/\\")) return null;
  if (next.startsWith("/login") || next.startsWith("/setup") || next.startsWith("/api/")) return null;
  return next;
}

function lockMessage(until: number): string {
  const min = Math.max(1, Math.ceil((until - Date.now()) / 60000));
  return `Terlalu banyak percobaan gagal. Akun dikunci sementara, coba lagi dalam ${min} menit.`;
}

export function createApp(deps: AppDeps) {
  const { auth, engine } = deps;
  const log = deps.log ?? ((m: string) => console.log(m));
  const meta = new MetaCache(engine);
  const runtime = deps.runtime ?? DOCKER_RUNTIME;
  const app = new Hono<AppEnv>();

  const pageCtx = async (c: Ctx): Promise<PageCtx> => {
    const h = await meta.get();
    return {
      csrf: c.get("csrf"),
      tz: h?.timezone || LOCAL_TZ,
      version: deps.config.version,
      hostname: h?.hostname ?? "",
      os: h?.os ?? "",
      username: c.get("user")?.username ?? null,
      now: new Date(),
      path: c.req.path,
      runtime,
    };
  };

  const setSessionCookie = (c: Ctx, token: string) =>
    setCookie(c, SESSION_COOKIE, token, { httpOnly: true, sameSite: "Strict", path: "/", secure: isHttps(c), maxAge: SESSION_MAX_AGE });

  const landing = async (): Promise<string> => {
    try {
      const s = await engine.request<EngineState>("GET", "/v1/state", undefined, 5000);
      return s.destinations === 0 && s.jobs === 0 ? "/mulai" : "/";
    } catch {
      return "/";
    }
  };

  // ---- security headers on every response ----
  app.use("*", async (c, next) => {
    await next();
    c.header("Content-Security-Policy", CSP);
    c.header("X-Frame-Options", "DENY");
    c.header("Referrer-Policy", "no-referrer");
    c.header("X-Content-Type-Options", "nosniff");
    c.header("Cross-Origin-Opener-Policy", "same-origin");
    c.header("Permissions-Policy", "camera=(), microphone=(), geolocation=()");
    if (!c.res.headers.has("Cache-Control")) c.header("Cache-Control", "no-store");
  });

  // ---- static assets (embedded) ----
  app.get("/assets/:file", (c) => {
    const a = getAsset(c.req.param("file"));
    if (!a) return c.notFound();
    const cache = c.req.query("v") === a.hash ? "public, max-age=31536000, immutable" : "no-cache";
    return c.body(a.body, 200, { "Content-Type": a.type, "Cache-Control": cache, ETag: `"${a.hash}"` });
  });

  app.get("/healthz", (c) => c.text("ok"));

  // ---- client info + CSRF cookie ----
  app.use("*", async (c, next) => {
    c.set("client", describeClient(remoteAddr(c), c.req.header("x-forwarded-for") ?? null));
    let token = getCookie(c, CSRF_COOKIE);
    if (!token || !/^[A-Za-z0-9_-]{32,64}$/.test(token)) {
      token = randomToken(32);
      setCookie(c, CSRF_COOKIE, token, { httpOnly: true, sameSite: "Strict", path: "/", secure: isHttps(c) });
    }
    c.set("csrf", token);

    if (UNSAFE.has(c.req.method)) {
      const origin = c.req.header("origin");
      if (origin && origin !== "null" && origin !== expectedOrigin(c)) {
        return isApi(c)
          ? jsonError(c, 403, "bad_origin", "Permintaan dari situs lain ditolak.")
          : c.html(<ErrorPage ctx={await pageCtx(c)} title="Permintaan ditolak" message="Permintaan ini datang dari situs lain, jadi ditolak demi keamanan." />, 403);
      }
      let sent = c.req.header("x-bb-csrf") ?? "";
      if (!sent) {
        const ct = c.req.header("content-type") ?? "";
        if (ct.includes("application/x-www-form-urlencoded") || ct.includes("multipart/form-data")) {
          const body = await c.req.parseBody();
          sent = typeof body._csrf === "string" ? body._csrf : "";
        }
      }
      const cookie = getCookie(c, CSRF_COOKIE) ?? "";
      if (!cookie || !safeEqual(sent, cookie)) {
        return isApi(c)
          ? jsonError(c, 403, "bad_csrf", "Token keamanan tidak cocok. Muat ulang halaman lalu coba lagi.")
          : c.html(<ErrorPage ctx={await pageCtx(c)} title="Sesi formulir kedaluwarsa" message="Token keamanan formulir tidak cocok. Muat ulang halaman lalu kirim lagi." />, 403);
      }
    }
    await next();
  });

  // ---- session + first-run + auth guard ----
  app.use("*", async (c, next) => {
    const session = auth.getSession(getCookie(c, SESSION_COOKIE));
    const user = session ? auth.getUser(session.user_id) : null;
    c.set("session", user ? session : null);
    c.set("user", user);
    const path = c.req.path;

    if (auth.userCount() === 0) {
      if (path === "/setup") return next();
      if (isApi(c)) return jsonError(c, 401, "setup_required", "Panel belum disiapkan.");
      return c.redirect("/setup");
    }
    if (PUBLIC_PATHS.has(path)) return next();
    if (!user) {
      if (session === null && getCookie(c, SESSION_COOKIE)) deleteCookie(c, SESSION_COOKIE, { path: "/" });
      if (isApi(c)) return jsonError(c, 401, "unauthenticated", "Sesi berakhir. Silakan login lagi.");
      const next = c.req.method === "GET" ? safeNext(path + (new URL(c.req.url).search || "")) : null;
      return c.redirect(next && next !== "/" ? `/login?next=${encodeURIComponent(next)}` : "/login");
    }
    return next();
  });

  // ---- setup (first run) ----
  app.get("/setup", async (c) => {
    if (auth.userCount() > 0) return c.redirect(c.get("user") ? "/" : "/login");
    auth.ensureSetupToken(log);
    return c.html(<SetupPage ctx={await pageCtx(c)} />);
  });

  app.post("/setup", async (c) => {
    if (auth.userCount() > 0) return c.redirect("/login");
    const ctx = await pageCtx(c);
    const b = await c.req.parseBody();
    const str = (k: string) => (typeof b[k] === "string" ? (b[k] as string) : "");
    const code = str("code");
    const username = str("username").trim();
    const password = str("password");
    const confirm = str("confirm");
    const ip = c.get("client").ip;
    const fail = (error: string, status = 400) => c.html(<SetupPage ctx={ctx} error={error} username={username} />, status as 400);

    const locked = auth.lockedUntil("__setup__", ip);
    if (locked > Date.now()) return fail(lockMessage(locked), 429);
    auth.ensureSetupToken(log);
    if (!auth.checkSetupCode(code)) {
      auth.recordFailure("__setup__", ip);
      return fail(`Kode setup salah. Lihat log BackupBro (${logCommand(runtime)}) atau file setup.token di folder data.`);
    }
    if (!USERNAME_RE.test(username)) return fail("Nama pengguna 3–32 karakter: huruf, angka, titik, garis bawah, atau tanda hubung.");
    if (password.length < MIN_PASSWORD) return fail(`Password minimal ${MIN_PASSWORD} karakter.`);
    if (password !== confirm) return fail("Konfirmasi password tidak sama.");

    const user = await auth.createUser(username, password);
    auth.removeSetupToken();
    auth.clearFailures("__setup__", ip);
    const token = auth.createSession(user.id, { userAgent: userAgentLabel(c.req.header("user-agent")), ...c.get("client") });
    setSessionCookie(c, token);
    log(`[backupbro] Akun admin "${username}" dibuat.`);
    return c.redirect(await landing());
  });

  // ---- login / logout ----
  app.get("/login", async (c) => {
    if (c.get("user")) return c.redirect(safeNext(c.req.query("next")) ?? "/");
    return c.html(<LoginPage ctx={await pageCtx(c)} next={safeNext(c.req.query("next")) ?? ""} />);
  });

  app.post("/login", async (c) => {
    const ctx = await pageCtx(c);
    const b = await c.req.parseBody();
    const username = typeof b.username === "string" ? b.username.trim() : "";
    const password = typeof b.password === "string" ? b.password : "";
    const next = safeNext(typeof b.next === "string" ? b.next : "");
    const client = c.get("client");
    const res = await auth.attempt(username, password, client.ip);
    if (!res.ok) {
      const msg = res.lockedUntil ? lockMessage(res.lockedUntil) : "Nama pengguna atau password salah.";
      return c.html(<LoginPage ctx={ctx} next={next ?? ""} error={msg} username={username} />, res.lockedUntil ? 429 : 401);
    }
    const token = auth.createSession(res.user.id, { userAgent: userAgentLabel(c.req.header("user-agent")), ...client });
    setSessionCookie(c, token);
    return c.redirect(next ?? (await landing()));
  });

  app.post("/logout", (c) => {
    const s = c.get("session");
    if (s) auth.deleteSession(s.id, s.user_id);
    deleteCookie(c, SESSION_COOKIE, { path: "/" });
    return c.redirect("/login");
  });

  // ---- recovery kit: always behind a password, except right after the wizard ----
  type Gate = { ok: true } | { ok: false; status: number; code: string; error: string };

  const kitGate = async (c: Ctx, password: string): Promise<Gate> => {
    const s = c.get("session")!;
    const user = c.get("user")!;
    if (auth.hasKitAccess(s)) return { ok: true };
    if (!password) return { ok: false, status: 403, code: "password_required", error: "Masukkan password admin untuk membuka Recovery Kit." };
    const r = await auth.attempt(user.username, password, c.get("client").ip);
    if (r.ok) return { ok: true };
    if (r.lockedUntil) return { ok: false, status: 429, code: "locked", error: lockMessage(r.lockedUntil) };
    return { ok: false, status: 403, code: "wrong_password", error: "Password admin salah." };
  };

  const readKitBody = async (c: Ctx): Promise<{ password: string; includeCredentials: boolean; destinationId: string }> => {
    const ct = c.req.header("content-type") ?? "";
    let b: Record<string, unknown> = {};
    if (ct.includes("application/json")) b = ((await c.req.json().catch(() => ({}))) ?? {}) as Record<string, unknown>;
    else if (ct.includes("form")) b = (await c.req.parseBody()) as Record<string, unknown>;
    const inc = b.includeCredentials;
    return {
      password: typeof b.password === "string" ? b.password : "",
      includeCredentials: inc === true || inc === "true" || inc === "1" || inc === "on",
      destinationId: typeof b.destinationId === "string" ? b.destinationId : "",
    };
  };

  const fetchKit = (destinationId: string, includeCredentials: boolean) => {
    const q = new URLSearchParams();
    if (destinationId) q.set("destinationId", destinationId);
    q.set("includeCredentials", String(includeCredentials));
    return engine.request<RecoveryKit>("GET", `/v1/recovery-kit?${q}`);
  };

  const engineJsonError = (c: Ctx, err: unknown) => {
    if (err instanceof EngineError) return jsonError(c, err.status >= 400 ? err.status : 502, err.code, err.message);
    throw err;
  };

  app.post("/api/recovery-kit", async (c) => {
    const body = await readKitBody(c);
    const g = await kitGate(c, body.password);
    if (!g.ok) return jsonError(c, g.status, g.code, g.error);
    try {
      return c.json(await fetchKit(body.destinationId, body.includeCredentials));
    } catch (err) {
      return engineJsonError(c, err);
    }
  });

  app.post("/api/recovery-kit/download.txt", async (c) => {
    const body = await readKitBody(c);
    const g = await kitGate(c, body.password);
    if (!g.ok) {
      if ((c.req.header("accept") ?? "").includes("application/json")) return jsonError(c, g.status, g.code, g.error);
      return c.html(<KitPasswordPage ctx={await pageCtx(c)} action="/api/recovery-kit/download.txt" error={g.code === "password_required" ? undefined : g.error} includeCredentials={body.includeCredentials} destinationId={body.destinationId} />, g.status as 403);
    }
    try {
      const kit = await fetchKit(body.destinationId, body.includeCredentials);
      const name = (kit.filename || "backupbro-recovery-kit.txt").replace(/[^A-Za-z0-9._-]/g, "_");
      return c.body(kit.text, 200, {
        "Content-Type": "text/plain; charset=utf-8",
        "Content-Disposition": `attachment; filename="${name}"`,
      });
    } catch (err) {
      return engineJsonError(c, err);
    }
  });

  app.post("/api/recovery-kit/email", async (c) => {
    const body = await readKitBody(c);
    const g = await kitGate(c, body.password);
    if (!g.ok) return jsonError(c, g.status, g.code, g.error);
    try {
      return c.json(await engine.post("/v1/recovery-kit/email", { includeCredentials: body.includeCredentials }));
    } catch (err) {
      return engineJsonError(c, err);
    }
  });

  const printKit = async (c: Ctx, body: { password: string; includeCredentials: boolean; destinationId: string }) => {
    const ctx = await pageCtx(c);
    const g = await kitGate(c, body.password);
    if (!g.ok) {
      return c.html(<KitPasswordPage ctx={ctx} action="/recovery-kit/print" error={g.code === "password_required" ? undefined : g.error} includeCredentials={body.includeCredentials} destinationId={body.destinationId} />, g.code === "password_required" ? 200 : (g.status as 403));
    }
    const kit = await fetchKit(body.destinationId, body.includeCredentials);
    return c.html(<KitPrintPage ctx={ctx} kit={kit} />);
  };

  app.get("/recovery-kit/print", (c) =>
    printKit(c, { password: "", includeCredentials: c.req.query("includeCredentials") === "true", destinationId: c.req.query("destinationId") ?? "" }),
  );
  app.post("/recovery-kit/print", async (c) => printKit(c, await readKitBody(c)));

  // ---- JSON proxy /api/* → engine /v1/* ----
  app.all("/api/*", async (c) => {
    const method = c.req.method;
    if (!["GET", "POST", "PUT", "DELETE"].includes(method)) return jsonError(c, 405, "method_not_allowed", "Metode tidak didukung.");
    const sub = c.req.path.slice("/api/".length);
    if (!/^[A-Za-z0-9._~\-/]+$/.test(sub) || sub.split("/").some((seg) => seg === ".." || seg === ".")) {
      return jsonError(c, 400, "bad_path", "Alamat API tidak valid.");
    }
    // Kit contents only via the password-gated routes above; confirming is harmless.
    if (sub.startsWith("recovery-kit") && sub !== "recovery-kit/confirm") {
      return jsonError(c, 403, "password_required", "Recovery Kit hanya bisa dibuka dengan password admin.");
    }
    const search = new URL(c.req.url).search;
    const headers: Record<string, string> = { Accept: "application/json" };
    let body: ArrayBuffer | undefined;
    if (method !== "GET") {
      body = await c.req.arrayBuffer();
      if (body.byteLength > 0) headers["Content-Type"] = c.req.header("content-type") ?? "application/json";
      else body = undefined;
    }
    try {
      const res = await engine.raw(method, `/v1/${sub}${search}`, body ?? null, headers, 180_000);
      if (method === "POST" && sub === "jobs" && res.status < 300 && c.req.header("x-bb-wizard") === "1") {
        await grantWizardKitAccess(c);
      }
      // once the kit is confirmed, the wizard's password-free window closes
      if (method === "POST" && sub === "recovery-kit/confirm" && res.status < 300) auth.revokeKitAccess(c.get("session")!.id);
      if (sub === "settings" && method === "PUT") meta.invalidate();
      const out = new Headers({ "Cache-Control": "no-store" });
      const ct = res.headers.get("content-type");
      if (ct) out.set("Content-Type", ct);
      return new Response(res.status === 204 ? null : res.body, { status: res.status, headers: out });
    } catch (err) {
      return engineJsonError(c, err);
    }
  });

  /** The wizard's last step shows the kit without a password, but only for first-time setup. */
  const grantWizardKitAccess = async (c: Ctx) => {
    try {
      const s = await engine.request<EngineState>("GET", "/v1/state", undefined, 5000);
      if (!s.recoveryKitConfirmedAt) auth.grantKitAccess(c.get("session")!.id);
    } catch {
      // without the flag the wizard simply asks for the password
    }
  };

  registerPages(app, { auth, engine, pageCtx, meta, access: deps.access ?? DEFAULT_ACCESS });

  app.notFound(async (c) => {
    if (isApi(c)) return jsonError(c, 404, "not_found", "Tidak ditemukan.");
    return c.html(<ErrorPage ctx={await pageCtx(c)} title="Halaman tidak ditemukan" message="Alamat ini tidak ada di panel BackupBro." withNav={!!c.get("user")} />, 404);
  });

  app.onError(async (err, c) => {
    const ctx = await pageCtx(c).catch(() => null);
    if (err instanceof EngineError) {
      if (isApi(c)) return jsonError(c, err.status, err.code, err.message);
      const title = err.unreachable ? "Engine tidak bisa dihubungi" : "Engine mengembalikan kesalahan";
      const message = err.unreachable ? unreachableMessage(runtime) : err.message;
      if (ctx) return c.html(<ErrorPage ctx={ctx} title={title} message={message} withNav={!!c.get("user")} retry />, err.unreachable ? 503 : 502);
      return c.text(message, 503);
    }
    log(`[panel] error ${c.req.method} ${c.req.path}: ${err instanceof Error ? (err.stack ?? err.message) : String(err)}`);
    if (isApi(c)) return jsonError(c, 500, "internal", "Terjadi kesalahan di panel.");
    if (ctx) return c.html(<ErrorPage ctx={ctx} title="Terjadi kesalahan" message="Ada kesalahan di panel saat membuka halaman ini. Coba muat ulang." withNav={!!c.get("user")} retry />, 500);
    return c.text("Terjadi kesalahan", 500);
  });

  return app;
}
