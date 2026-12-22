import type { Child, FC } from "hono/jsx";
import { raw } from "hono/html";
import { assetUrl, type ScriptName } from "../assets";
import { STATUS_LABEL, STATUS_TONE } from "../format";
import type { Runtime } from "../runtime";

export interface PageCtx {
  csrf: string;
  tz: string;
  version: string;
  hostname: string;
  os: string;
  username: string | null;
  now: Date;
  path: string;
  runtime: Runtime;
}

export type NavKey = "beranda" | "jadwal" | "pulihkan" | "tujuan" | "notifikasi" | "keamanan" | "lanjutan";

const NAV: { key: NavKey; href: string; label: string; icon: string }[] = [
  { key: "beranda", href: "/", label: "Beranda", icon: "home" },
  { key: "jadwal", href: "/jadwal", label: "Jadwal backup", icon: "clock" },
  { key: "pulihkan", href: "/pulihkan", label: "Titik pemulihan", icon: "restore" },
  { key: "tujuan", href: "/tujuan", label: "Tujuan backup", icon: "db" },
  { key: "notifikasi", href: "/notifikasi", label: "Notifikasi", icon: "bell" },
  { key: "keamanan", href: "/keamanan", label: "Keamanan", icon: "lock" },
  { key: "lanjutan", href: "/lanjutan", label: "Lanjutan", icon: "sliders" },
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
  home: '<path d="M3 11l9-8 9 8v9a1 1 0 01-1 1h-5v-6h-6v6H4a1 1 0 01-1-1z"></path>',
  clock: '<circle cx="12" cy="12" r="9"></circle><path d="M12 7v5l3 2"></path>',
  restore: '<path d="M3 12a9 9 0 109-9 9 9 0 00-6.4 2.6L3 8"></path><path d="M3 3v5h5"></path>',
  db: '<ellipse cx="12" cy="5" rx="8" ry="3"></ellipse><path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5"></path><path d="M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"></path>',
  bell: '<path d="M6 8a6 6 0 1112 0c0 7 3 9 3 9H3s3-2 3-9"></path><path d="M10 21h4"></path>',
  sliders: '<path d="M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12"></path><circle cx="16" cy="6" r="2"></circle><circle cx="10" cy="12" r="2"></circle><circle cx="18" cy="18" r="2"></circle>',
  logout: '<path d="M15 4h3a2 2 0 012 2v12a2 2 0 01-2 2h-3"></path><path d="M10 17l-5-5 5-5M5 12h11"></path>',
};

export const Icon: FC<{ name: string; size?: number; color?: string; stroke?: number; class?: string }> = ({ name, size = 16, color = "currentColor", stroke = 2, class: cls }) =>
  raw(
    `<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="${color}" stroke-width="${stroke}" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"${cls ? ` class="${cls}"` : ""}>${ICON_PATHS[name] ?? ""}</svg>`,
  );

export const Brand: FC<{ sub?: string }> = ({ sub }) => (
  <a class="brand" href="/">
    <span class="brand-mark">
      <Icon name="shield" size={14} color="#FFFFFF" stroke={2.2} />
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

export const AppLayout: FC<DocProps & { active?: NavKey; head?: Child }> = (p) => (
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
        <div class="sidebar-body" id="nav-links">
          {p.ctx.hostname ? (
            <div class="host-box">
              <div class="host-name">{p.ctx.hostname}</div>
              {p.ctx.os ? <div class="host-os">{p.ctx.os}</div> : null}
            </div>
          ) : null}
          <div class="nav">
            {NAV.map((n) => (
              <a href={n.href} aria-current={p.active === n.key ? "page" : undefined}>
                <Icon name={n.icon} />
                {n.label}
              </a>
            ))}
            <form method="post" action="/logout" class="nav-logout">
              <input type="hidden" name="_csrf" value={p.ctx.csrf} />
              <button type="submit">
                <Icon name="logout" />
                Keluar{p.ctx.username ? ` (${p.ctx.username})` : ""}
              </button>
            </form>
          </div>
          <div class="sidebar-foot">{versionLabel(p.ctx.version)} · open source. Password backup hanya tersimpan di VM ini dan di Recovery Kit Anda.</div>
        </div>
      </nav>
      <main class="main" id="isi" tabindex={-1}>
        {p.head}
        <div class="container">{p.children}</div>
      </main>
    </div>
  </Doc>
);

export const TopLayout: FC<DocProps & { sub?: string; exit?: { href: string; label: string }; narrow?: boolean }> = (p) => (
  <Doc title={p.title} ctx={p.ctx} script={p.script} data={p.data}>
    <header class="topbar">
      <Brand sub={p.sub} />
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

/** Page header bar. Pass it to AppLayout's `head` so it sits above the content. */
export const PageHead: FC<{ title: string; sub?: Child; children?: Child }> = ({ title, sub, children }) => (
  <header class="appbar">
    <h1>{title}</h1>
    {sub ? <span class="appbar-sub">{sub}</span> : null}
    {children ? <div class="appbar-actions">{children}</div> : null}
  </header>
);

/** Status as a coloured dot plus text ("● Aktif"). */
export const DotStatus: FC<{ tone: "ok" | "warn" | "danger" | "muted"; children?: Child }> = ({ tone, children }) => (
  <span class={`dot-status dot-${tone}`}>{children}</span>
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
