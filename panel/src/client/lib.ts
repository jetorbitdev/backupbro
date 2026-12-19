// Tiny helpers shared by every page script. No framework on purpose.

export const $ = <T extends Element = HTMLElement>(sel: string, root: ParentNode = document) =>
  root.querySelector(sel) as T | null;
export const $$ = <T extends Element = HTMLElement>(sel: string, root: ParentNode = document) =>
  Array.from(root.querySelectorAll(sel)) as T[];

type Child = Node | string | number | null | undefined | false | Child[];
type Attrs = Record<string, string | number | boolean | null | undefined | EventListener>;

/** createElement with attributes; `on*` keys become listeners, booleans toggle attributes. */
export function h<K extends keyof HTMLElementTagNameMap>(tag: K, attrs: Attrs = {}, ...children: Child[]): HTMLElementTagNameMap[K] {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v == null || v === false) continue;
    if (k.startsWith("on") && typeof v === "function") el.addEventListener(k.slice(2).toLowerCase(), v);
    else if (k === "class") el.className = String(v);
    else if (v === true) el.setAttribute(k, "");
    else el.setAttribute(k, String(v));
  }
  append(el, children);
  return el;
}

function append(el: Element, children: Child[]): void {
  for (const c of children) {
    if (c == null || c === false) continue;
    if (Array.isArray(c)) append(el, c);
    else el.append(c instanceof Node ? c : String(c));
  }
}

const SVG_NS = "http://www.w3.org/2000/svg";
const ICONS: Record<string, string> = {
  check: '<path d="M5 12l5 5L20 7"/>',
  x: '<path d="M18 6L6 18M6 6l12 12"/>',
  warn: '<path d="M12 9v4M12 17h.01"/><path d="M10.3 3.9L2 18a2 2 0 001.7 3h16.6a2 2 0 001.7-3L13.7 3.9a2 2 0 00-3.4 0z"/>',
  folder: '<path d="M3 7a2 2 0 012-2h4l2 2h8a2 2 0 012 2v8a2 2 0 01-2 2H5a2 2 0 01-2-2z"/>',
  file: '<path d="M14 3H6a2 2 0 00-2 2v14a2 2 0 002 2h12a2 2 0 002-2V9z"/><path d="M14 3v6h6"/>',
  db: '<ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5"/><path d="M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"/>',
  down: '<path d="M6 9l6 6 6-6"/>',
  right: '<path d="M9 6l6 6-6 6"/>',
  lock: '<rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V7a4 4 0 018 0v4"/>',
};

export function icon(name: keyof typeof ICONS | string, size = 16, color = "currentColor", stroke = 2): SVGSVGElement {
  const svg = document.createElementNS(SVG_NS, "svg");
  svg.setAttribute("width", String(size));
  svg.setAttribute("height", String(size));
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", color);
  svg.setAttribute("stroke-width", String(stroke));
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  svg.setAttribute("aria-hidden", "true");
  svg.innerHTML = ICONS[name] ?? "";
  return svg;
}

export const tz = (): string => document.body.dataset.tz || "UTC";

export function csrfToken(): string {
  return (document.querySelector('meta[name="bb-csrf"]') as HTMLMetaElement | null)?.content ?? "";
}

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly code: string,
    readonly data: unknown,
  ) {
    super(message);
  }
}

/** JSON call to the panel's /api proxy. Throws ApiError with an Indonesian message. */
export async function api<T = unknown>(method: string, path: string, body?: unknown, headers: Record<string, string> = {}): Promise<T> {
  const init: RequestInit = {
    method,
    credentials: "same-origin",
    headers: { Accept: "application/json", "X-BB-CSRF": csrfToken(), ...headers },
  };
  if (body !== undefined) {
    (init.headers as Record<string, string>)["Content-Type"] = "application/json";
    init.body = JSON.stringify(body);
  }
  let res: Response;
  try {
    res = await fetch(path, init);
  } catch {
    throw new ApiError("Tidak bisa menghubungi panel. Periksa koneksi atau SSH tunnel Anda.", 0, "network", null);
  }
  if (res.status === 401 && !path.startsWith("/api/recovery-kit")) {
    location.href = `/login?next=${encodeURIComponent(location.pathname + location.search)}`;
    throw new ApiError("Sesi berakhir. Silakan login lagi.", 401, "unauthenticated", null);
  }
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = text;
    }
  }
  if (!res.ok) {
    const e = (data && typeof data === "object" ? data : {}) as { error?: string; code?: string };
    throw new ApiError(e.error || `Permintaan gagal (status ${res.status}).`, res.status, e.code || "error", data);
  }
  return data as T;
}

export function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

export function readJson<T>(id: string, fallback: T): T {
  const el = document.getElementById(id);
  if (!el?.textContent) return fallback;
  try {
    return JSON.parse(el.textContent) as T;
  } catch {
    return fallback;
  }
}

export function setStatus(el: Element | null, text: string, tone: "" | "ok" | "err" = ""): void {
  if (!el) return;
  el.textContent = text;
  el.classList.toggle("ok", tone === "ok");
  el.classList.toggle("err", tone === "err");
}

/** Disable a button and show a spinner while `fn` runs. */
export async function busy<T>(btn: HTMLButtonElement | null, label: string, fn: () => Promise<T>): Promise<T> {
  if (!btn) return fn();
  const old = btn.innerHTML;
  btn.disabled = true;
  btn.setAttribute("aria-busy", "true");
  btn.replaceChildren(h("span", { class: "spinner", "aria-hidden": "true" }), " ", label);
  try {
    return await fn();
  } finally {
    btn.disabled = false;
    btn.removeAttribute("aria-busy");
    btn.innerHTML = old;
  }
}

export const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

export interface TaskLike {
  id: string;
  status: "running" | "success" | "failed";
  progress: number;
  message: string;
  error: string;
  log: string;
}

/** Poll /api/tasks/:id until it finishes. */
export async function pollTask(taskId: string, onUpdate: (t: TaskLike) => void, everyMs = 2000): Promise<TaskLike> {
  let failures = 0;
  for (;;) {
    try {
      const t = await api<TaskLike>("GET", `/api/tasks/${encodeURIComponent(taskId)}`);
      failures = 0;
      onUpdate(t);
      if (t.status !== "running") return t;
    } catch (err) {
      if (++failures >= 5) throw err;
    }
    await sleep(everyMs);
  }
}

/** Renders a progress bar + message into `box` for a task. */
export function renderTask(box: HTMLElement, t: TaskLike, doneText = "Selesai."): void {
  box.hidden = false;
  const pct = Math.round(Math.max(0, Math.min(1, t.progress || 0)) * 100);
  const bar = h("span");
  bar.style.width = `${t.status === "running" ? pct : 100}%`;
  const prog = h("div", { class: `progress ${t.status === "success" ? "ok" : t.status === "failed" ? "failed" : ""}`, role: "progressbar", "aria-valuemin": 0, "aria-valuemax": 100, "aria-valuenow": pct }, bar);
  const msg =
    t.status === "running"
      ? h("div", { class: "status-line" }, `${t.message || "Berjalan…"} (${pct}%)`)
      : t.status === "success"
        ? h("div", { class: "status-line ok" }, doneText || t.message)
        : h("div", { class: "status-line err" }, t.error || t.message || "Gagal.");
  box.replaceChildren(prog, msg);
}

/** Accessible confirm dialog built on <dialog>. Resolves true when confirmed. */
export function confirmDialog(opts: { title: string; message: string | Node; confirm: string; danger?: boolean }): Promise<boolean> {
  return new Promise((resolve) => {
    const ok = h("button", { type: "button", class: `btn ${opts.danger ? "btn-danger-solid" : "btn-primary"}` }, opts.confirm);
    const cancel = h("button", { type: "button", class: "btn" }, "Batal");
    const titleId = `dlg-${Math.random().toString(36).slice(2)}`;
    const dlg = h(
      "dialog",
      { "aria-labelledby": titleId },
      h("div", { class: "stack" }, h("h2", { id: titleId }, opts.title), h("div", { class: "small muted" }, opts.message), h("div", { class: "actions end" }, cancel, ok)),
    );
    const done = (v: boolean) => {
      dlg.close();
      dlg.remove();
      resolve(v);
    };
    ok.addEventListener("click", () => done(true));
    cancel.addEventListener("click", () => done(false));
    dlg.addEventListener("cancel", (e) => {
      e.preventDefault();
      done(false);
    });
    document.body.append(dlg);
    dlg.showModal();
    cancel.focus();
  });
}

/** Submit a regular (non-fetch) POST, e.g. for file downloads. */
export function postForm(action: string, fields: Record<string, string>, target?: string): void {
  const form = h("form", { method: "post", action, target: target ?? null, hidden: true });
  for (const [k, v] of Object.entries({ _csrf: csrfToken(), ...fields })) form.append(h("input", { type: "hidden", name: k, value: v }));
  document.body.append(form);
  form.submit();
  setTimeout(() => form.remove(), 1000);
}

export function lines(v: string): string[] {
  return v
    .split(/\r?\n/)
    .map((s) => s.trim())
    .filter(Boolean);
}

export function initNav(): void {
  document.documentElement.classList.add("js");
  const btn = $<HTMLButtonElement>(".menu-toggle");
  const side = $(".sidebar");
  if (!btn || !side) return;
  btn.addEventListener("click", () => {
    const open = side.classList.toggle("open");
    btn.setAttribute("aria-expanded", String(open));
  });
}

/** Wires every `[data-confirm]` form to ask before submitting. */
export function initConfirmForms(): void {
  for (const form of $$<HTMLFormElement>("form[data-confirm]")) {
    form.addEventListener("submit", async (e) => {
      if (form.dataset.confirmed === "1") return;
      e.preventDefault();
      const yes = await confirmDialog({ title: form.dataset.confirm ?? "Yakin?", message: form.dataset.confirmText ?? "", confirm: form.dataset.confirmLabel ?? "Ya", danger: true });
      if (yes) {
        form.dataset.confirmed = "1";
        form.requestSubmit();
      }
    });
  }
}

export function boot(fn?: () => void | Promise<void>): void {
  const run = () => {
    initNav();
    initConfirmForms();
    void fn?.();
  };
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", run);
  else run();
}
