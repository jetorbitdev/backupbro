import { $, api, busy, errorMessage, h, lines, setStatus } from "./lib";
import type { DatabaseSource, Destination, Discover, Job, RemoteSource, Retention, Schedule, Template } from "../types";

// ---------------------------------------------------------------- sources

type DbType = DatabaseSource["type"];
const DB_LABEL: Record<DbType, string> = { mysql: "MySQL / MariaDB", postgres: "PostgreSQL", mongo: "MongoDB", sqlite: "SQLite" };
const DB_PORT: Record<DbType, number> = { mysql: 3306, postgres: 5432, mongo: 27017, sqlite: 0 };
const DB_USER: Record<DbType, string> = { mysql: "root", postgres: "postgres", mongo: "", sqlite: "" };

export interface SourcesValue {
  name: string;
  template: string;
  description: string;
  sources: Job["sources"];
  hooks: Job["hooks"];
  secrets: {
    databases: Record<string, { password: string }>;
    remote: Record<string, { privateKey: string; password: string }>;
    databaseSsh: Record<string, { privateKey: string }>;
  };
}

interface DbRow {
  el: HTMLElement;
  collect(): { db: DatabaseSource; password: string; sshKey: string } | string;
}
interface RemoteRow {
  el: HTMLElement;
  collect(): { remote: RemoteSource; privateKey: string; password: string } | string;
}

let uid = 0;
const nextId = (p: string) => `${p}-${++uid}`;

function field(label: string, control: HTMLElement, hint?: string): HTMLElement {
  const id = control.id || nextId("f");
  control.id = id;
  const hintEl = hint ? h("div", { class: "hint", id: `${id}-h` }, hint) : null;
  if (hint) control.setAttribute("aria-describedby", `${id}-h`);
  return h("div", { class: "field" }, h("label", { for: id }, label), control, hintEl);
}

const textInput = (value: string | number | undefined, attrs: Record<string, string> = {}) =>
  h("input", { class: `input${attrs.mono ? " mono" : ""}`, value: value == null ? "" : String(value), spellcheck: "false", autocomplete: "off", ...attrs, mono: null });

function basename(p: string): string {
  return p.split("/").filter(Boolean).pop() ?? p;
}

function slug(s: string): string {
  return s.replace(/[^A-Za-z0-9_.-]+/g, "_").replace(/^_+|_+$/g, "") || "db";
}

function dbRow(initial: Partial<DatabaseSource>, onRemove: (r: DbRow) => void): DbRow {
  const type = h("select", { class: "select" }, ...(Object.keys(DB_LABEL) as DbType[]).map((t) => h("option", { value: t, selected: t === (initial.type ?? "mysql") }, DB_LABEL[t])));
  const name = textInput(initial.name ?? "", { mono: "1" });
  const host = textInput(initial.host ?? "127.0.0.1", { mono: "1" });
  const port = textInput(initial.port ?? DB_PORT[initial.type ?? "mysql"], { type: "number", min: "1", max: "65535" });
  const user = textInput(initial.user ?? DB_USER[initial.type ?? "mysql"], { mono: "1" });
  const pass = h("input", { class: "input", type: "password", autocomplete: "new-password", placeholder: initial.secretsSet?.includes("password") ? "Tersimpan. Kosongkan jika tidak diganti." : "" });
  const dlId = nextId("dbs");
  const database = textInput(initial.database ?? "*", { mono: "1", list: dlId });
  const datalist = h("datalist", { id: dlId });
  const path = textInput(initial.path ?? "", { mono: "1", placeholder: "/var/lib/app/app.db" });
  const sshOn = h("input", { type: "checkbox", checked: !!initial.ssh });
  const sshHost = textInput(initial.ssh?.host ?? "", { mono: "1" });
  const sshPort = textInput(initial.ssh?.port ?? 22, { type: "number" });
  const sshUser = textInput(initial.ssh?.user ?? "root", { mono: "1" });
  const sshKey = h("textarea", { class: "textarea", rows: 3, spellcheck: "false", placeholder: initial.secretsSet?.includes("sshPrivateKey") ? "Tersimpan. Kosongkan jika tidak diganti." : "-----BEGIN OPENSSH PRIVATE KEY-----" });
  const testBtn = h("button", { type: "button", class: "btn btn-sm" }, "Uji koneksi");
  const testOut = h("div", { class: "status-line", role: "status", "aria-live": "polite" });
  const title = h("h3", {}, initial.name ? initial.name : "Database");
  const remove = h("button", { type: "button", class: "btn btn-sm btn-danger" }, "Hapus");

  const netFields = h(
    "div",
    { class: "stack" },
    h("div", { class: "grid-2" }, field("Host", host), field("Port", port), field("User", user), field("Password", pass), field("Database", database, "Tulis * untuk semua database."), datalist),
    h("label", { class: "check center" }, sshOn, h("span", {}, "Jalankan dump di server lain lewat SSH")),
  );
  const sshFields = h("div", { class: "grid-2" }, field("Host SSH", sshHost), field("Port SSH", sshPort), field("User SSH", sshUser), field("Private key SSH", sshKey));
  const sqliteFields = h("div", {}, field("Path file .db di VPS", path));
  const el = h(
    "div",
    { class: "subform" },
    h("div", { class: "subform-head" }, title, remove),
    h("div", { class: "grid-2" }, field("Jenis", type), field("Nama di backup", name, "Dipakai sebagai nama file dump.")),
    netFields,
    sshFields,
    sqliteFields,
    h("div", { class: "actions" }, testBtn, testOut),
  );

  const sync = () => {
    const t = type.value as DbType;
    netFields.hidden = t === "sqlite";
    sshFields.hidden = t === "sqlite" || !sshOn.checked;
    sqliteFields.hidden = t !== "sqlite";
    testBtn.hidden = t === "sqlite";
  };
  type.addEventListener("change", () => {
    const t = type.value as DbType;
    port.value = String(DB_PORT[t] || "");
    user.value = DB_USER[t];
    sync();
  });
  sshOn.addEventListener("change", sync);
  name.addEventListener("input", () => (title.textContent = name.value || "Database"));
  sync();

  const row: DbRow = {
    el,
    collect() {
      const t = type.value as DbType;
      const nm = name.value.trim() || slug(t === "sqlite" ? basename(path.value.trim()).replace(/\.[^.]+$/, "") : database.value.trim() === "*" ? `${t}_semua` : database.value.trim());
      if (t === "sqlite") {
        if (!path.value.trim().startsWith("/")) return "Isi path file SQLite yang diawali /.";
        return { db: { name: nm, type: t, path: path.value.trim() }, password: "", sshKey: "" };
      }
      if (!host.value.trim()) return `Isi host database ${nm}.`;
      const ssh = sshOn.checked ? { host: sshHost.value.trim(), port: Number(sshPort.value) || 22, user: sshUser.value.trim() || "root" } : null;
      if (ssh && !ssh.host) return `Isi host SSH untuk database ${nm}.`;
      return {
        db: { name: nm, type: t, host: host.value.trim(), port: Number(port.value) || DB_PORT[t], user: user.value.trim(), database: database.value.trim() || "*", ssh },
        password: pass.value,
        sshKey: sshKey.value.trim(),
      };
    },
  };

  testBtn.addEventListener("click", () =>
    busy(testBtn, "Menguji…", async () => {
      const v = row.collect();
      if (typeof v === "string") return setStatus(testOut, v, "err");
      try {
        const r = await api<{ ok: boolean; databases: string[]; error: string }>("POST", "/api/databases/test", { ...v.db, secrets: { password: v.password, sshPrivateKey: v.sshKey } });
        if (r.ok) {
          datalist.replaceChildren(h("option", { value: "*" }), ...r.databases.map((d) => h("option", { value: d })));
          setStatus(testOut, r.databases.length ? `Terhubung. Database terlihat: ${r.databases.join(", ")}` : "Terhubung.", "ok");
        } else setStatus(testOut, r.error || "Tidak bisa terhubung.", "err");
      } catch (err) {
        setStatus(testOut, errorMessage(err), "err");
      }
    }),
  );
  remove.addEventListener("click", () => onRemove(row));
  return row;
}

function remoteRow(initial: Partial<RemoteSource>, onRemove: (r: RemoteRow) => void): RemoteRow {
  const name = textInput(initial.name ?? "", { mono: "1", placeholder: "app-server" });
  const host = textInput(initial.host ?? "", { mono: "1" });
  const port = textInput(initial.port ?? 22, { type: "number" });
  const user = textInput(initial.user ?? "root", { mono: "1" });
  const stored = initial.secretsSet ?? [];
  const key = h("textarea", { class: "textarea", rows: 3, spellcheck: "false", placeholder: stored.includes("privateKey") ? "Tersimpan. Kosongkan jika tidak diganti." : "-----BEGIN OPENSSH PRIVATE KEY-----" });
  const pass = h("input", { class: "input", type: "password", autocomplete: "new-password", placeholder: stored.includes("password") ? "Tersimpan. Kosongkan jika tidak diganti." : "" });
  const paths = h("textarea", { class: "textarea", rows: 3, spellcheck: "false", placeholder: "/srv/app" });
  paths.value = (initial.paths ?? []).join("\n");
  const remove = h("button", { type: "button", class: "btn btn-sm btn-danger" }, "Hapus");
  const el = h(
    "div",
    { class: "subform" },
    h("div", { class: "subform-head" }, h("h3", {}, "Server lain"), remove),
    h("div", { class: "grid-2" }, field("Nama", name, "Dipakai sebagai nama arsip."), field("Host", host), field("Port", port), field("User", user)),
    field("Private key (PEM)", key),
    field("Password (bila tidak memakai key)", pass),
    field("Folder di server itu", paths, "Satu path per baris."),
  );
  const row: RemoteRow = {
    el,
    collect() {
      const nm = slug(name.value.trim() || host.value.trim());
      if (!host.value.trim()) return "Isi host server lain.";
      const ps = lines(paths.value);
      if (!ps.length) return `Isi minimal satu folder di server ${nm}.`;
      if (ps.some((p) => !p.startsWith("/"))) return `Folder di server ${nm} harus diawali /.`;
      return { remote: { name: nm, host: host.value.trim(), port: Number(port.value) || 22, user: user.value.trim() || "root", paths: ps }, privateKey: key.value.trim(), password: pass.value };
    },
  };
  remove.addEventListener("click", () => onRemove(row));
  return row;
}

export interface SourcesApi {
  collect(): SourcesValue | string;
  applyTemplate(key: string): void;
  template(): string;
}

export function mountSources(root: HTMLElement, opts: { templates: Template[]; discover: Discover; initial?: Job | null; template?: string; withTemplates: boolean }): SourcesApi {
  const nameEl = $<HTMLInputElement>("#j-name", root)!;
  const pathsEl = $<HTMLTextAreaElement>("#j-paths", root)!;
  const exclEl = $<HTMLTextAreaElement>("#j-excludes", root)!;
  const dbList = $("#db-list", root)!;
  const rmList = $("#rm-list", root)!;
  const discoverArea = $("#discover-area", root)!;
  const before = $<HTMLTextAreaElement>("#j-before", root)!;
  const after = $<HTMLTextAreaElement>("#j-after", root)!;
  let dbs: DbRow[] = [];
  let remotes: RemoteRow[] = [];
  let template = opts.initial?.template ?? opts.template ?? "files";
  let nameTouched = !!opts.initial;
  nameEl.addEventListener("input", () => (nameTouched = true));

  const addDb = (d: Partial<DatabaseSource>) => {
    const r = dbRow(d, (x) => {
      dbs = dbs.filter((y) => y !== x);
      x.el.remove();
    });
    dbs.push(r);
    dbList.append(r.el);
  };
  const addRemote = (d: Partial<RemoteSource>) => {
    const r = remoteRow(d, (x) => {
      remotes = remotes.filter((y) => y !== x);
      x.el.remove();
    });
    remotes.push(r);
    rmList.append(r.el);
  };
  $("#db-add", root)?.addEventListener("click", () => addDb({ type: "mysql" }));
  $("#rm-add", root)?.addEventListener("click", () => addRemote({}));

  const togglePath = (p: string, on: boolean) => {
    const cur = lines(pathsEl.value);
    const next = on ? (cur.includes(p) ? cur : [...cur, p]) : cur.filter((x) => x !== p);
    pathsEl.value = next.join("\n");
  };

  const checkList = (title: string, items: { label: string; value: string; checked: boolean; note?: string }[], onToggle: (v: string, on: boolean) => void) =>
    h(
      "fieldset",
      { class: "subform" },
      h("legend", { class: "sr-only" }, title),
      h("div", { class: "label" }, title),
      ...items.map((it) => {
        const cb = h("input", { type: "checkbox", checked: it.checked });
        cb.addEventListener("change", () => onToggle(it.value, cb.checked));
        return h("label", { class: "check center" }, cb, h("span", { class: "mono" }, it.label), it.note ? h("span", { class: "xs muted" }, it.note) : null);
      }),
    );

  const reset = () => {
    pathsEl.value = "";
    exclEl.value = "";
    dbList.replaceChildren();
    rmList.replaceChildren();
    dbs = [];
    remotes = [];
    discoverArea.replaceChildren();
    discoverArea.hidden = true;
  };

  const applyWordpress = (idx: number) => {
    const wp = opts.discover.wordpress[idx];
    if (!wp) return;
    pathsEl.value = wp.path;
    exclEl.value = ["*.log", `${wp.path}/wp-content/cache`].join("\n");
    dbList.replaceChildren();
    dbs = [];
    addDb({ name: wp.dbName, type: "mysql", host: wp.dbHost === "localhost" ? "127.0.0.1" : wp.dbHost, port: 3306, user: wp.dbUser, database: wp.dbName });
  };

  const applyTemplate = (key: string) => {
    template = key;
    const t = opts.templates.find((x) => x.key === key);
    if (!nameTouched && t) nameEl.value = t.label;
    reset();
    const d = opts.discover;
    const note = (text: string) => {
      discoverArea.hidden = false;
      discoverArea.append(h("div", { class: "note" }, text));
    };
    switch (key) {
      case "wordpress":
        if (d.wordpress.length > 1) {
          discoverArea.hidden = false;
          const name = nextId("wp");
          discoverArea.append(
            h(
              "fieldset",
              { class: "subform" },
              h("legend", { class: "sr-only" }, "Instalasi WordPress yang ditemukan"),
              h("div", { class: "label" }, "Instalasi WordPress yang ditemukan"),
              ...d.wordpress.map((wp, i) => {
                const r = h("input", { type: "radio", name, checked: i === 0 });
                r.addEventListener("change", () => r.checked && applyWordpress(i));
                return h("label", { class: "check center" }, r, h("span", { class: "mono" }, wp.path), h("span", { class: "xs muted" }, `database ${wp.dbName}`));
              }),
            ),
          );
          applyWordpress(0);
        } else if (d.wordpress.length === 1) {
          note(`Ditemukan WordPress di ${d.wordpress[0]!.path} dengan database ${d.wordpress[0]!.dbName}. Isi password database di bawah.`);
          applyWordpress(0);
        } else {
          note("Tidak ditemukan instalasi WordPress di lokasi umum. Isi folder dan database secara manual.");
          addDb({ type: "mysql", database: "" });
        }
        break;
      case "mysql":
      case "postgres":
      case "mongo":
        addDb({ name: key === "mysql" ? "mysql_semua" : key === "postgres" ? "postgres_semua" : "mongo_semua", type: key, host: "127.0.0.1", port: DB_PORT[key], user: DB_USER[key], database: "*" });
        break;
      case "sqlite":
        if (d.sqlite.length) {
          discoverArea.hidden = false;
          discoverArea.append(
            checkList(
              "File SQLite yang ditemukan",
              d.sqlite.map((p) => ({ label: p, value: p, checked: false })),
              (p, on) => {
                if (on) addDb({ type: "sqlite", name: slug(basename(p).replace(/\.[^.]+$/, "")), path: p });
                else {
                  const r = dbs.find((x) => {
                    const v = x.collect();
                    return typeof v !== "string" && v.db.path === p;
                  });
                  if (r) {
                    dbs = dbs.filter((x) => x !== r);
                    r.el.remove();
                  }
                }
              },
            ),
          );
        } else {
          note("Tidak ditemukan file SQLite di lokasi umum. Tambahkan path file .db secara manual.");
          addDb({ type: "sqlite" });
        }
        break;
      case "docker":
        if (d.dockerVolumes.length) {
          discoverArea.hidden = false;
          discoverArea.append(checkList("Volume Docker yang ditemukan", d.dockerVolumes.map((v) => ({ label: v.name, value: v.path, checked: true, note: v.path })), togglePath));
          pathsEl.value = d.dockerVolumes.map((v) => v.path).join("\n");
          note("Database yang berjalan di container sebaiknya di-dump juga. Tambahkan lewat tombol Tambah database dengan host container-nya.");
        } else {
          note("Tidak ditemukan volume di /var/lib/docker/volumes.");
        }
        break;
      case "config": {
        const paths = d.configPaths.length ? d.configPaths : ["/etc", "/var/spool/cron"];
        discoverArea.hidden = false;
        discoverArea.append(checkList("Lokasi konfigurasi", paths.map((p) => ({ label: p, value: p, checked: true })), togglePath));
        pathsEl.value = paths.join("\n");
        break;
      }
      case "remote":
        addRemote({});
        break;
      default:
        break;
    }
    if (opts.withTemplates) renderTemplateGrid();
  };

  const grid = $("#tpl-grid", root);
  const renderTemplateGrid = () => {
    if (!grid) return;
    grid.replaceChildren(
      ...opts.templates.map((t) => {
        const b = h(
          "button",
          { type: "button", class: "choice sm", "aria-pressed": String(t.key === template), disabled: !t.available },
          h("span", { class: "choice-head" }, h("span", { class: "choice-title" }, t.label, !t.available ? h("span", { class: "soon" }, "Segera") : null)),
          h("span", { class: "choice-desc" }, t.description),
        );
        b.addEventListener("click", () => {
          applyTemplate(t.key);
          (grid.querySelector(`[aria-pressed="true"]`) as HTMLElement | null)?.focus();
        });
        return b;
      }),
    );
  };

  if (opts.initial) {
    const j = opts.initial;
    nameEl.value = j.name;
    pathsEl.value = j.sources.paths.join("\n");
    exclEl.value = j.sources.excludes.join("\n");
    for (const db of j.sources.databases) addDb(db);
    for (const r of j.sources.remote) addRemote(r);
    before.value = j.hooks.before;
    after.value = j.hooks.after;
    if (j.hooks.before || j.hooks.after) ($("#hooks-details", root) as HTMLDetailsElement | null)?.setAttribute("open", "");
    if (j.sources.excludes.length) (exclEl.closest("details") as HTMLDetailsElement | null)?.setAttribute("open", "");
  } else {
    applyTemplate(template);
  }

  return {
    template: () => template,
    applyTemplate,
    collect(): SourcesValue | string {
      const name = nameEl.value.trim();
      if (!name) return "Isi nama jadwal.";
      const paths = lines(pathsEl.value);
      const bad = paths.find((p) => !p.startsWith("/"));
      if (bad) return `Folder "${bad}" harus berupa path lengkap yang diawali /.`;
      const secrets: SourcesValue["secrets"] = { databases: {}, remote: {}, databaseSsh: {} };
      const databases: DatabaseSource[] = [];
      for (const r of dbs) {
        const v = r.collect();
        if (typeof v === "string") return v;
        if (databases.some((d) => d.name === v.db.name)) return `Nama database "${v.db.name}" dipakai dua kali. Beri nama yang berbeda.`;
        databases.push(v.db);
        if (v.password) secrets.databases[v.db.name] = { password: v.password };
        if (v.sshKey) secrets.databaseSsh[v.db.name] = { privateKey: v.sshKey };
      }
      const remote: RemoteSource[] = [];
      for (const r of remotes) {
        const v = r.collect();
        if (typeof v === "string") return v;
        if (remote.some((x) => x.name === v.remote.name)) return `Nama server "${v.remote.name}" dipakai dua kali.`;
        remote.push(v.remote);
        if (v.privateKey || v.password) secrets.remote[v.remote.name] = { privateKey: v.privateKey, password: v.password };
      }
      if (!paths.length && !databases.length && !remote.length) return "Pilih minimal satu folder, database, atau server lain untuk dibackup.";
      const t = opts.templates.find((x) => x.key === template);
      const description = opts.initial?.description && opts.initial.template === template ? opts.initial.description : t ? `Template ${t.label}` : "";
      return {
        name,
        template,
        description,
        sources: { paths, excludes: lines(exclEl.value), remote, databases },
        hooks: { before: before.value.trim(), after: after.value.trim() },
        secrets,
      };
    },
  };
}

// ---------------------------------------------------------------- schedule

const DOW = ["Minggu", "Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu"];

export function scheduleFrom(freq: string, time: string, dow: number, cron: string): Schedule | string {
  const [hh, mm] = (time || "02:00").split(":").map((x) => Number(x));
  const H = Number.isFinite(hh) ? hh! : 2;
  const M = Number.isFinite(mm) ? mm! : 0;
  const t = `${String(H).padStart(2, "0")}:${String(M).padStart(2, "0")}`;
  switch (freq) {
    case "hourly":
      return { cron: "0 * * * *", label: "Setiap jam" };
    case "6h":
      return { cron: "0 */6 * * *", label: "Setiap 6 jam" };
    case "12h":
      return { cron: "0 */12 * * *", label: "Setiap 12 jam" };
    case "daily":
      return { cron: `${M} ${H} * * *`, label: `Setiap hari, ${t}` };
    case "weekly":
      return { cron: `${M} ${H} * * ${dow}`, label: `${DOW[dow] ?? "Minggu"}, ${t}` };
    default: {
      const c = cron.trim().replace(/\s+/g, " ");
      if (c.split(" ").length !== 5) return "Ekspresi cron harus 5 bagian: menit jam tanggal bulan hari.";
      return { cron: c, label: `Cron ${c}` };
    }
  }
}

export function parseCron(cron: string): { freq: string; time: string; dow: number } {
  const c = cron.trim().replace(/\s+/g, " ");
  if (c === "0 * * * *") return { freq: "hourly", time: "02:00", dow: 0 };
  if (c === "0 */6 * * *") return { freq: "6h", time: "02:00", dow: 0 };
  if (c === "0 */12 * * *") return { freq: "12h", time: "02:00", dow: 0 };
  let m = /^(\d{1,2}) (\d{1,2}) \* \* \*$/.exec(c);
  if (m) return { freq: "daily", time: `${m[2]!.padStart(2, "0")}:${m[1]!.padStart(2, "0")}`, dow: 0 };
  m = /^(\d{1,2}) (\d{1,2}) \* \* ([0-6])$/.exec(c);
  if (m) return { freq: "weekly", time: `${m[2]!.padStart(2, "0")}:${m[1]!.padStart(2, "0")}`, dow: Number(m[3]) };
  return { freq: "custom", time: "02:00", dow: 0 };
}

const RET_PRESETS: Record<string, Omit<Retention, "label"> & { label: string }> = {
  d7: { keepLast: 0, keepHourly: 0, keepDaily: 7, keepWeekly: 0, keepMonthly: 0, label: "7 hari terakhir" },
  d14: { keepLast: 0, keepHourly: 0, keepDaily: 14, keepWeekly: 0, keepMonthly: 0, label: "14 hari terakhir" },
  d30: { keepLast: 0, keepHourly: 0, keepDaily: 30, keepWeekly: 0, keepMonthly: 0, label: "30 hari terakhir" },
  w8: { keepLast: 0, keepHourly: 0, keepDaily: 0, keepWeekly: 8, keepMonthly: 0, label: "8 minggu terakhir" },
  d30m12: { keepLast: 0, keepHourly: 0, keepDaily: 30, keepWeekly: 0, keepMonthly: 12, label: "30 hari + 12 bulan" },
  last10: { keepLast: 10, keepHourly: 0, keepDaily: 0, keepWeekly: 0, keepMonthly: 0, label: "10 backup terakhir" },
};

export function retentionLabel(r: Omit<Retention, "label">): string {
  const parts: string[] = [];
  if (r.keepLast) parts.push(`${r.keepLast} terakhir`);
  if (r.keepHourly) parts.push(`${r.keepHourly} per jam`);
  if (r.keepDaily) parts.push(`${r.keepDaily} harian`);
  if (r.keepWeekly) parts.push(`${r.keepWeekly} mingguan`);
  if (r.keepMonthly) parts.push(`${r.keepMonthly} bulanan`);
  return parts.length ? `Simpan ${parts.join(", ")}` : "Simpan semua";
}

function matchRetention(r: Retention): string {
  for (const [k, p] of Object.entries(RET_PRESETS)) {
    if (p.keepLast === r.keepLast && p.keepHourly === r.keepHourly && p.keepDaily === r.keepDaily && p.keepWeekly === r.keepWeekly && p.keepMonthly === r.keepMonthly) return k;
  }
  return "custom";
}

export interface ScheduleValue {
  schedule: Schedule;
  retention: Retention;
  destinationId: string;
  copyDestinationIds: string[];
  enabled: boolean;
}

export interface ScheduleApi {
  collect(): ScheduleValue | string;
  setDestinations(list: Destination[], primaryId: string): void;
}

export function mountSchedule(root: HTMLElement, opts: { initial?: Job | null; destinations: Destination[]; primaryId?: string; defaults?: { freq: string; ret: string } }): ScheduleApi {
  const freq = $<HTMLSelectElement>("#j-freq", root)!;
  const time = $<HTMLInputElement>("#j-time", root)!;
  const dow = $<HTMLSelectElement>("#j-dow", root)!;
  const cron = $<HTMLInputElement>("#j-cron", root)!;
  const ret = $<HTMLSelectElement>("#j-ret", root)!;
  const retCustom = $("#j-ret-custom", root)!;
  const destSel = $<HTMLSelectElement>("#j-dest", root);
  const copies = $("#j-copies", root)!;
  const copiesEmpty = $("#j-copies-empty", root)!;
  const enabled = $<HTMLInputElement>("#j-enabled", root);
  const keep = (k: string) => $<HTMLInputElement>(`#j-keep-${k}`, root)!;
  let dests = opts.destinations;
  let primary = opts.primaryId ?? opts.initial?.destinationId ?? dests[0]?.id ?? "";
  const selectedCopies = new Set(opts.initial?.copyDestinationIds ?? []);

  const syncFreq = () => {
    for (const el of root.querySelectorAll<HTMLElement>("[data-freq]")) el.hidden = !(el.dataset.freq ?? "").split(" ").includes(freq.value);
  };
  const syncRet = () => {
    retCustom.hidden = ret.value !== "custom";
  };
  freq.addEventListener("change", syncFreq);
  ret.addEventListener("change", syncRet);

  // Retention never runs where this VM cannot delete.
  const retLocked = $("#j-ret-locked", root)!;
  const syncLocked = () => {
    const names = dests.filter((d) => (d.id === primary || selectedCopies.has(d.id)) && d.check && !d.check.error && (!d.check.canDelete || d.check.appendOnly)).map((d) => d.name);
    retLocked.hidden = names.length === 0;
    retLocked.textContent = names.length ? `Retention tidak berjalan di ${names.join(", ")} karena VM ini tidak bisa menghapus di sana. Restore point lama tetap tersimpan dan storage terus bertambah.` : "";
  };

  const renderCopies = () => {
    syncLocked();
    const others = dests.filter((d) => d.id !== primary);
    copiesEmpty.hidden = others.length > 0;
    copies.replaceChildren(
      ...others.map((d) => {
        const cb = h("input", { type: "checkbox", value: d.id, checked: selectedCopies.has(d.id) });
        cb.addEventListener("change", () => {
          if (cb.checked) selectedCopies.add(d.id);
          else selectedCopies.delete(d.id);
          syncLocked();
        });
        return h("label", { class: "check center" }, cb, h("span", {}, `Salin juga ke ${d.name}`, d.check?.immutable ? h("span", { class: "xs text-ok" }, " · tahan ransomware") : null));
      }),
    );
  };
  const renderDestSelect = () => {
    if (!destSel) return;
    destSel.replaceChildren(...dests.map((d) => h("option", { value: d.id, selected: d.id === primary }, d.name)));
  };
  destSel?.addEventListener("change", () => {
    primary = destSel.value;
    selectedCopies.delete(primary);
    renderCopies();
  });

  if (opts.initial) {
    const p = parseCron(opts.initial.schedule.cron);
    freq.value = p.freq;
    time.value = p.time;
    dow.value = String(p.dow);
    cron.value = opts.initial.schedule.cron;
    const r = opts.initial.retention;
    ret.value = matchRetention(r);
    keep("last").value = String(r.keepLast);
    keep("hourly").value = String(r.keepHourly);
    keep("daily").value = String(r.keepDaily);
    keep("weekly").value = String(r.keepWeekly);
    keep("monthly").value = String(r.keepMonthly);
    if (enabled) enabled.checked = opts.initial.enabled;
  } else {
    freq.value = opts.defaults?.freq ?? "daily";
    ret.value = opts.defaults?.ret ?? "d30";
  }
  syncFreq();
  syncRet();
  renderDestSelect();
  renderCopies();

  return {
    setDestinations(list, primaryId) {
      dests = list;
      primary = primaryId;
      renderDestSelect();
      renderCopies();
    },
    collect(): ScheduleValue | string {
      const s = scheduleFrom(freq.value, time.value, Number(dow.value), cron.value);
      if (typeof s === "string") return s;
      let retention: Retention;
      if (ret.value === "custom") {
        const n = (k: string) => Math.max(0, Math.round(Number(keep(k).value) || 0));
        const r = { keepLast: n("last"), keepHourly: n("hourly"), keepDaily: n("daily"), keepWeekly: n("weekly"), keepMonthly: n("monthly") };
        if (!r.keepLast && !r.keepHourly && !r.keepDaily && !r.keepWeekly && !r.keepMonthly) return "Isi minimal satu angka retention, atau pilih salah satu pilihan siap pakai.";
        retention = { ...r, label: retentionLabel(r) };
      } else {
        retention = { ...RET_PRESETS[ret.value]! };
      }
      if (!primary) return "Pilih tujuan utama.";
      return { schedule: s, retention, destinationId: primary, copyDestinationIds: [...selectedCopies].filter((id) => id !== primary && dests.some((d) => d.id === id)), enabled: enabled ? enabled.checked : true };
    },
  };
}
