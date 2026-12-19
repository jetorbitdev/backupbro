import type { Access } from "./config";
import type { Hono } from "hono";
import type { Auth } from "./auth";
import { MIN_PASSWORD } from "./auth";
import type { EngineClient } from "./engine";
import { EngineError } from "./engine";
import type { AppEnv, Ctx, MetaCache } from "./server";
import type { Destination, Discover, EngineState, Health, Job, Notifications, Overview, Run, Settings, Task, Template } from "./types";
import type { PageCtx } from "./views/ui";
import { BerandaPage, MulaiPage } from "./views/beranda";
import { JadwalPage, JobEditPage } from "./views/jadwal";
import { PulihkanPage, PulihkanVMPage } from "./views/pulihkan";
import { KeamananPage, LanjutanPage, NotifikasiPage, RunPage } from "./views/settings";
import { TujuanPage } from "./views/tujuan";
import { DestEditPage, DestNewPage, WizardPage } from "./views/wizard";

export interface PageDeps {
  auth: Auth;
  engine: EngineClient;
  meta: MetaCache;
  pageCtx: (c: Ctx) => Promise<PageCtx>;
  access: Access;
}

const EMPTY_DISCOVER: Discover = { wordpress: [], dockerVolumes: [], configPaths: [], sqlite: [] };

/** Optional data: a slow or failing endpoint should not take the whole page down. */
async function optional<T>(p: Promise<T>, fallback: T): Promise<T> {
  try {
    return await p;
  } catch (err) {
    if (err instanceof EngineError && err.unreachable) throw err;
    return fallback;
  }
}

export function registerPages(app: Hono<AppEnv>, d: PageDeps): void {
  const { engine, auth } = d;
  const get = <T,>(path: string) => engine.request<T>("GET", path, undefined, 20_000);

  app.get("/", async (c) => {
    const [state, ov, runs] = await Promise.all([get<EngineState>("/v1/state"), get<Overview>("/v1/overview"), optional(get<{ runs: Run[] }>("/v1/runs?limit=20"), { runs: [] })]);
    if (state.destinations === 0 && state.jobs === 0) return c.redirect("/mulai");
    return c.html(<BerandaPage ctx={await d.pageCtx(c)} ov={ov} runs={runs.runs} />);
  });

  app.get("/mulai", async (c) => {
    const state = await get<EngineState>("/v1/state");
    if (state.configured) return c.redirect("/");
    return c.html(<MulaiPage ctx={await d.pageCtx(c)} partial={state.destinations > 0 || state.jobs > 0} access={d.access} />);
  });

  app.get("/wizard", async (c) => {
    const ctx = await d.pageCtx(c);
    const [templates, discover, destinations, notifications] = await Promise.all([
      get<{ templates: Template[] }>("/v1/templates"),
      optional(get<Discover>("/v1/discover"), EMPTY_DISCOVER),
      get<{ destinations: Destination[] }>("/v1/destinations"),
      optional(get<Notifications>("/v1/notifications"), null),
    ]);
    return c.html(<WizardPage ctx={ctx} data={{ templates: templates.templates, discover, destinations: destinations.destinations, notifications, hostname: ctx.hostname }} />);
  });

  // ---- Jadwal ----
  app.get("/jadwal", async (c) => {
    const [jobs, dests, templates, runs] = await Promise.all([
      get<{ jobs: Job[] }>("/v1/jobs"),
      get<{ destinations: Destination[] }>("/v1/destinations"),
      get<{ templates: Template[] }>("/v1/templates"),
      optional(get<{ runs: Run[] }>("/v1/runs?limit=20"), { runs: [] }),
    ]);
    return c.html(<JadwalPage ctx={await d.pageCtx(c)} jobs={jobs.jobs} destinations={dests.destinations} templates={templates.templates} runs={runs.runs} />);
  });

  const jobEditor = async (c: Ctx, job: Job | null, template: string) => {
    const [templates, discover, dests] = await Promise.all([
      get<{ templates: Template[] }>("/v1/templates"),
      optional(get<Discover>("/v1/discover"), EMPTY_DISCOVER),
      get<{ destinations: Destination[] }>("/v1/destinations"),
    ]);
    if (!job && dests.destinations.length === 0) return c.redirect("/tujuan/baru");
    return c.html(<JobEditPage ctx={await d.pageCtx(c)} data={{ job, template, templates: templates.templates, discover, destinations: dests.destinations }} />);
  };

  app.get("/jadwal/baru", (c) => jobEditor(c, null, (c.req.query("template") ?? "files").replace(/[^a-z]/g, "")));

  app.get("/jadwal/:id/ubah", async (c) => {
    try {
      const job = await get<Job>(`/v1/jobs/${encodeURIComponent(c.req.param("id"))}`);
      return jobEditor(c, job, job.template);
    } catch (err) {
      if (err instanceof EngineError && err.status === 404) return c.notFound();
      throw err;
    }
  });

  // ---- Pulihkan ----
  app.get("/pulihkan", async (c) => {
    const jobs = await get<{ jobs: Job[] }>("/v1/jobs");
    const q = c.req.query("job");
    const selected = jobs.jobs.find((j) => j.id === q)?.id ?? jobs.jobs[0]?.id ?? "";
    return c.html(<PulihkanPage ctx={await d.pageCtx(c)} jobs={jobs.jobs} selected={selected} />);
  });

  app.get("/pulihkan-vm", async (c) => {
    const state = await optional(get<EngineState>("/v1/state"), null);
    return c.html(<PulihkanVMPage ctx={await d.pageCtx(c)} fromSetup={!state?.configured} />);
  });

  // ---- Tujuan ----
  app.get("/tujuan", async (c) => {
    const [dests, jobs, ov] = await Promise.all([get<{ destinations: Destination[] }>("/v1/destinations"), get<{ jobs: Job[] }>("/v1/jobs"), optional(get<Overview>("/v1/overview"), null)]);
    const names = new Map(jobs.jobs.map((j) => [j.id, j.name]));
    return c.html(<TujuanPage ctx={await d.pageCtx(c)} destinations={dests.destinations} overview={ov} jobNames={names} />);
  });

  app.get("/tujuan/baru", async (c) => {
    const ctx = await d.pageCtx(c);
    return c.html(<DestNewPage ctx={ctx} data={{ mode: "new", hostname: ctx.hostname }} />);
  });

  app.get("/tujuan/:id/ubah", async (c) => {
    try {
      const dest = await get<Destination>(`/v1/destinations/${encodeURIComponent(c.req.param("id"))}`);
      return c.html(<DestEditPage ctx={await d.pageCtx(c)} data={{ mode: "edit", destination: dest }} />);
    } catch (err) {
      if (err instanceof EngineError && err.status === 404) return c.notFound();
      throw err;
    }
  });

  // ---- Notifikasi ----
  app.get("/notifikasi", async (c) => {
    const n = await get<Notifications>("/v1/notifications");
    return c.html(<NotifikasiPage ctx={await d.pageCtx(c)} n={n} />);
  });

  // ---- Keamanan ----
  app.get("/keamanan", async (c) => {
    const [state, dests] = await Promise.all([get<EngineState>("/v1/state"), get<{ destinations: Destination[] }>("/v1/destinations")]);
    const s = c.get("session")!;
    const okMsg: Record<string, string> = { password: "Password admin sudah diganti. Sesi lain sudah dikeluarkan.", sesi: "Sesi sudah dikeluarkan." };
    const err = c.req.query("err");
    return c.html(
      <KeamananPage
        ctx={await d.pageCtx(c)}
        confirmedAt={state.recoveryKitConfirmedAt}
        destinations={dests.destinations}
        sessions={auth.listSessions(s.user_id)}
        currentId={s.id}
        access={d.access}
        via={c.get("client").via}
        flash={{ ok: okMsg[c.req.query("ok") ?? ""], err: err && /^[a-z]+$/.test(err) ? err : undefined }}
      />,
    );
  });

  app.post("/keamanan/password", async (c) => {
    const user = c.get("user")!;
    const s = c.get("session")!;
    const b = await c.req.parseBody();
    const current = typeof b.current === "string" ? b.current : "";
    const password = typeof b.password === "string" ? b.password : "";
    const confirm = typeof b.confirm === "string" ? b.confirm : "";
    if (password.length < MIN_PASSWORD) return c.redirect("/keamanan?err=short#pw");
    if (password !== confirm) return c.redirect("/keamanan?err=mismatch#pw");
    const r = await auth.attempt(user.username, current, c.get("client").ip);
    if (!r.ok) return c.redirect(`/keamanan?err=${r.lockedUntil ? "locked" : "wrong"}#pw`);
    if (current === password) return c.redirect("/keamanan?err=same#pw");
    await auth.setPassword(user.id, password);
    auth.deleteOtherSessions(user.id, s.id);
    return c.redirect("/keamanan?ok=password");
  });

  app.post("/keamanan/sesi/keluarkan-semua", (c) => {
    const s = c.get("session")!;
    auth.deleteOtherSessions(s.user_id, s.id);
    return c.redirect("/keamanan?ok=sesi#sesi");
  });

  app.post("/keamanan/sesi/:id/keluarkan", (c) => {
    const s = c.get("session")!;
    const id = Number(c.req.param("id"));
    if (Number.isInteger(id) && id !== s.id) auth.deleteSession(id, s.user_id);
    return c.redirect("/keamanan?ok=sesi#sesi");
  });

  // ---- Lanjutan ----
  app.get("/lanjutan", async (c) => {
    const [settings, runs, tasks, health] = await Promise.all([
      get<Settings>("/v1/settings"),
      optional(get<{ runs: Run[] }>("/v1/runs?limit=30"), { runs: [] }),
      optional(get<{ tasks: Task[] }>("/v1/tasks?limit=20"), { tasks: [] }),
      optional(get<Health>("/v1/health"), null),
    ]);
    return c.html(<LanjutanPage ctx={await d.pageCtx(c)} settings={settings} health={health} runs={runs.runs} tasks={tasks.tasks} />);
  });

  app.get("/riwayat/:id", async (c) => {
    try {
      const [run, dests] = await Promise.all([get<Run>(`/v1/runs/${encodeURIComponent(c.req.param("id"))}`), optional(get<{ destinations: Destination[] }>("/v1/destinations"), { destinations: [] })]);
      return c.html(<RunPage ctx={await d.pageCtx(c)} run={run} destNames={new Map(dests.destinations.map((x) => [x.id, x.name]))} />);
    } catch (err) {
      if (err instanceof EngineError && err.status === 404) return c.notFound();
      throw err;
    }
  });
}
