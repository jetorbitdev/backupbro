import type { Child, FC } from "hono/jsx";
import { raw } from "hono/html";
import { assetUrl, type ScriptName } from "../assets";
import { STATUS_LABEL, STATUS_TONE } from "../format";

export interface PageCtx {
  csrf: string;
  tz: string;
  version: string;
  hostname: string;
  os: string;
  username: string | null;
  now: Date;
  path: string;
}

export type NavKey = "beranda" | "jadwal" | "pulihkan" | "tujuan" | "notifikasi" | "keamanan" | "lanjutan";

const NAV: { key: NavKey; href: string; label: string }[] = [
  { key: "beranda", href: "/", label: "Beranda" },
  { key: "jadwal", href: "/jadwal", label: "Jadwal backup" },
  { key: "pulihkan", href: "/pulihkan", label: "Titik pemulihan" },
  { key: "tujuan", href: "/tujuan", label: "Tujuan backup" },
  { key: "notifikasi", href: "/notifikasi", label: "Notifikasi" },
  { key: "keamanan", href: "/keamanan", label: "Keamanan" },
  { key: "lanjutan", href: "/lanjutan", label: "Lanjutan" },
];

const ICON_PATHS: Record<string, string> = {
  shield: '<path d="M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6z"></path><path d="M9 12l2 2 4-4"></path>',
  shieldAlert: '<path d="M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6z"></path><path d="M12 8v4M12 16h.01"></path>',
  shieldOff: '<path d="M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6z"></path><path d="M9 12h6"></path>',
  warn: '<path d="M12 9v4M12 17h.01"></path><path d="M10.3 3.9L2 18a2 2 0 001.7 3h16.6a2 2 0 001.7-3L13.7 3.9a2 2 0 00-3.4 0z"></path>',
  lock: '<rect x="5" y="11" width="14" height="10" rx="2"></rect><path d="M8 11V7a4 4 0 018 0v4"></path>',
  check: '<path d="M5 12l5 5L20 7"></path>',
  x: '<path d="M18 6L6 18M6 6l12 12"></path>',
  monitor: '<rect x="3" y="4" width="18" height="12" rx="2"></rect><path d="M8 20h8M12 16v4"></path>',
  menu: '<path d="M4 6h16M4 12h16M4 18h16"></path>',
  info: '<circle cx="12" cy="12" r="9"></circle><path d="M12 8h.01M11 12h1v5h1"></path>',
};

export const Icon: FC<{ name: string; size?: number; color?: string; stroke?: number; class?: string }> = ({ name, size = 16, color = "currentColor", stroke = 2, class: cls }) =>
  raw(
    `<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="${color}" stroke-width="${stroke}" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"${cls ? ` class="${cls}"` : ""}>${ICON_PATHS[name] ?? ""}</svg>`,
  );

export const Brand: FC<{ small?: boolean; sub?: string }> = ({ small, sub }) => (
  <a class="brand" href="/">
    <span class="brand-mark">
      <Icon name="shield" size={small ? 16 : 18} color="#FFFFFF" />
    </span>
    <span class="brand-name">BackupBro</span>
    {sub ? <span class="brand-sub">· {sub}</span> : null}
  </a>
);

export type Tone = "ok" | "warn" | "danger" | "info" | "muted" | "white";

export const Pill: FC<{ tone: Tone; large?: boolean; children?: Child }> = ({ tone, large, children }) => (
  <span class={`pill pill-${tone}${large ? " pill-lg" : ""}`}>{children}</span>
);

export const StatusPill: FC<{ status: string | null | undefined }> = ({ status }) => {
  if (!status) return <Pill tone="muted">Belum pernah</Pill>;
  const tone = STATUS_TONE[status] ?? "muted";
  return (
    <span class={`pill pill-${tone === "warn" ? "warn" : tone}`} data-status={status}>
      {STATUS_LABEL[status] ?? status}
    </span>
  );
};

export const Soon: FC<{ label?: string }> = ({ label = "Segera" }) => <span class="soon">{label}</span>;

/** JSON for client scripts. `<` is escaped so the payload cannot close the script tag. */
export const JsonData: FC<{ id: string; data: unknown }> = ({ id, data }) => (
  <script type="application/json" id={id}>
    {raw(JSON.stringify(data ?? null).replace(/</g, "\\u003c").replace(/\u2028/g, "\\u2028").replace(/\u2029/g, "\\u2029"))}
  </script>
);

function versionLabel(v: string): string {
  return v === "dev" ? "BackupBro dev" : `BackupBro v${v.replace(/^v/, "")}`;
}

interface DocProps {
  title: string;
  ctx: PageCtx;
  script?: ScriptName;
  data?: unknown;
  bodyClass?: string;
  children?: Child;
}

const Doc: FC<DocProps> = ({ title, ctx, script = "base", data, bodyClass, children }) => (
  <>
    {raw("<!doctype html>")}
    <html lang="id">
      <head>
        <meta charset="utf-8" />
        <meta name="viewport" content="width=device-width, initial-scale=1" />
        <meta name="bb-csrf" content={ctx.csrf} />
        <meta name="referrer" content="no-referrer" />
        <title>{`${title} · BackupBro`}</title>
        <link rel="stylesheet" href={assetUrl("app.css")} />
        <script src={assetUrl(`${script}.js`)} defer></script>
      </head>
      <body data-tz={ctx.tz} class={bodyClass}>
        <a class="skip-link" href="#isi">
          Langsung ke isi
        </a>
        {children}
        {data !== undefined ? <JsonData id="page-data" data={data} /> : null}
      </body>
    </html>
  </>
);

export const AppLayout: FC<DocProps & { active?: NavKey }> = (p) => (
  <Doc title={p.title} ctx={p.ctx} script={p.script} data={p.data}>
    <div class="app">
      <nav class="sidebar" aria-label="Menu utama">
        <div class="sidebar-head">
          <Brand />
          <button type="button" class="btn btn-sm menu-toggle" aria-expanded="false" aria-controls="nav-links">
            <Icon name="menu" />
            Menu
          </button>
        </div>
        <div class="nav" id="nav-links">
          {NAV.map((n) => (
            <a href={n.href} aria-current={p.active === n.key ? "page" : undefined}>
              {n.label}
            </a>
          ))}
          <form method="post" action="/logout" class="nav-logout">
            <input type="hidden" name="_csrf" value={p.ctx.csrf} />
            <button type="submit" class="btn">
              Keluar{p.ctx.username ? ` (${p.ctx.username})` : ""}
            </button>
          </form>
        </div>
        <div class="sidebar-foot">
          {versionLabel(p.ctx.version)} · open source
          <br />
          Password backup hanya tersimpan di VM ini dan di Recovery Kit Anda.
        </div>
      </nav>
      <main class="main" id="isi" tabindex={-1}>
        <div class="container">{p.children}</div>
      </main>
    </div>
  </Doc>
);

export const TopLayout: FC<DocProps & { sub?: string; exit?: { href: string; label: string }; narrow?: boolean }> = (p) => (
  <Doc title={p.title} ctx={p.ctx} script={p.script} data={p.data}>
    <header class="topbar">
      <Brand small sub={p.sub} />
      {p.exit ? (
        <a href={p.exit.href} class="strong">
          {p.exit.label}
        </a>
      ) : null}
    </header>
    <main class={p.narrow ? "narrow-main" : "wizard-main"} id="isi" tabindex={-1}>
      {p.children}
    </main>
  </Doc>
);

export const PageHead: FC<{ title: string; sub?: Child; children?: Child; end?: boolean }> = ({ title, sub, children, end }) => (
  <div class={`page-head${end ? " end" : ""}`}>
    <div>
      <h1>{title}</h1>
      {sub ? <div class="page-sub">{sub}</div> : null}
    </div>
    {children}
  </div>
);

export const Steps: FC<{ labels: string[]; current: number; id?: string }> = ({ labels, current, id }) => (
  <ol class="steps" aria-label="Langkah" id={id}>
    {labels.map((l, i) => (
      <li aria-current={i === current ? "step" : undefined} class={i < current ? "done" : undefined} data-step={i}>
        <div class="step-n">
          Langkah {i + 1}
          {i < current ? " · selesai" : ""}
        </div>
        <div class="step-t">{l}</div>
      </li>
    ))}
  </ol>
);

export const Banner: FC<{ tone: "warn" | "danger" | "info" | "ok"; children?: Child; action?: Child; role?: string }> = ({ tone, children, action, role }) => (
  <div class={`banner banner-${tone}`} role={role ?? (tone === "danger" ? "alert" : "status")}>
    <Icon name={tone === "ok" ? "check" : tone === "info" ? "info" : "warn"} size={20} />
    <div class="banner-text">{children}</div>
    {action}
  </div>
);

export const CheckItem: FC<{ state: "ok" | "bad" | "pending" | "warn"; children?: Child }> = ({ state, children }) => (
  <li>
    {state === "pending" ? (
      <span class="dot" aria-hidden="true"></span>
    ) : (
      <Icon name={state === "ok" ? "check" : state === "warn" ? "warn" : "x"} size={18} stroke={2.4} color={state === "ok" ? "#067647" : state === "warn" ? "#B54708" : "#B42318"} />
    )}
    <span>{children}</span>
  </li>
);

export const Field: FC<{ id: string; label: string; hint?: string; children?: Child }> = ({ id, label, hint, children }) => (
  <div class="field">
    <label for={id}>{label}</label>
    {children}
    {hint ? (
      <div class="hint" id={`${id}-h`}>
        {hint}
      </div>
    ) : null}
  </div>
);

export const Csrf: FC<{ ctx: PageCtx }> = ({ ctx }) => <input type="hidden" name="_csrf" value={ctx.csrf} />;
