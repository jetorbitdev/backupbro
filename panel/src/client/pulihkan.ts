import { $, api, boot, confirmDialog, errorMessage, h, icon, pollTask, readJson, renderTask, tz } from "./lib";
import { fmtBytes, fmtDateTime } from "../format";
import type { LsEntry, Point, PointItem, PointsResponse } from "../types";

interface Data {
  jobs: { id: string; name: string; destinationId: string }[];
  selected: string;
  folder: string;
}

const PAGE = 10;
const DB_TYPE: Record<string, string> = { mysql: "MySQL", postgres: "PostgreSQL", mongo: "MongoDB", sqlite: "SQLite" };

export function noteBadge(note: string): HTMLElement | string {
  if (!note) return "";
  if (/lolos/i.test(note)) return h("span", { class: "pill pill-ok" }, note);
  return note;
}

boot(() => {
  const data = readJson<Data | null>("page-data", null);
  if (!data || !data.jobs.length) return;

  const jobSel = $<HTMLSelectElement>("#job")!;
  const body = $("#points-body")!;
  const more = $<HTMLButtonElement>("#points-more")!;
  const total = $("#points-total")!;
  const sub = $("#point-sub")!;
  const dbFs = $("#db-fieldset")!;
  const dbTree = $("#db-tree")!;
  const fileFs = $("#file-fieldset")!;
  const fileTree = $("#file-tree")!;
  const searchField = $("#search-field")!;
  const search = $<HTMLInputElement>("#cari")!;
  const results = $("#search-results")!;
  const summary = $("#selection-summary")!;
  const targetFs = $("#target-fieldset")!;
  const newPath = $<HTMLInputElement>("#newpath")!;
  const newPathField = $("#newpath-field")!;
  const targetNewLabel = $("#target-new-label")!;
  const actions = $("#restore-actions")!;
  const restoreBtn = $<HTMLButtonElement>("#restore-btn")!;
  const taskBox = $("#restore-task")!;

  let points: Point[] = [];
  let destinationId = "";
  let selected: Point | null = null;
  const dbSel = new Map<string, PointItem>(); // key snapshotId|dbName
  const fileSel = new Map<string, { snapshotId: string; kind: string; path: string; type: string; size: number }>(); // key snapshotId|path

  // ---------- points list ----------
  const rowFor = (p: Point) => {
    const btn = h("button", { type: "button", class: "row-btn" }, fmtDateTime(p.time, tz()));
    const tr = h(
      "tr",
      { class: "selectable", "aria-selected": "false" },
      h("th", { scope: "row" }, btn),
      h("td", { class: "num" }, fmtBytes(p.bytesAdded)),
      h("td", { class: "small muted" }, noteBadge(p.note || (p.trigger === "manual" ? "Backup manual" : ""))),
    );
    tr.addEventListener("click", () => selectPoint(p, tr));
    return tr;
  };

  const loadPoints = async (reset: boolean) => {
    const jobId = jobSel.value;
    if (reset) {
      points = [];
      body.replaceChildren(h("tr", {}, h("td", { colspan: 3, class: "muted" }, "Memuat titik pemulihan…")));
      clearPoint();
    }
    more.disabled = true;
    try {
      const q = new URLSearchParams({ limit: String(PAGE) });
      const last = points[points.length - 1];
      if (!reset && last) q.set("before", last.time);
      const r = await api<PointsResponse>("GET", `/api/jobs/${encodeURIComponent(jobId)}/points?${q}`);
      if (jobSel.value !== jobId) return;
      destinationId = r.destinationId;
      if (reset) body.replaceChildren();
      points.push(...r.points);
      for (const p of r.points) body.append(rowFor(p));
      if (!points.length) body.replaceChildren(h("tr", {}, h("td", { colspan: 3, class: "muted" }, "Belum ada titik pemulihan untuk jadwal ini.")));
      total.textContent = `${r.total} titik pemulihan`;
      more.hidden = points.length >= r.total || r.points.length < PAGE;
      if (reset && points[0]) selectPoint(points[0], body.querySelector("tr"));
    } catch (err) {
      if (reset) body.replaceChildren(h("tr", {}, h("td", { colspan: 3, class: "text-danger" }, errorMessage(err))));
    } finally {
      more.disabled = false;
    }
  };

  // ---------- selection ----------
  const clearPoint = () => {
    selected = null;
    dbSel.clear();
    fileSel.clear();
    for (const el of [dbFs, fileFs, searchField, results, summary, targetFs, actions]) el.hidden = true;
    sub.textContent = "Pilih waktu backup di sebelah kiri.";
  };

  const updateSummary = () => {
    const parts: string[] = [];
    const dbs = [...dbSel.values()].map((i) => i.dbName ?? i.label);
    if (dbs.length) parts.push(`database ${dbs.join(", ")}`);
    const files = [...fileSel.values()];
    if (files.length === 1) parts.push(`${files[0]!.type === "dir" ? "folder" : "file"} ${files[0]!.path.split("/").filter(Boolean).pop() ?? files[0]!.path}`);
    else if (files.length > 1) parts.push(`${files.length} file/folder`);
    const bytes = [...dbSel.values()].reduce((a, i) => a + (i.bytes || 0), 0) + files.reduce((a, f) => a + (f.size || 0), 0);
    const any = parts.length > 0;
    summary.hidden = !any;
    summary.textContent = any ? `Dipilih: ${parts.join(" dan ")}${bytes ? ` · ${fmtBytes(bytes)}` : ""}` : "";
    targetFs.hidden = !any;
    actions.hidden = !selected;
    restoreBtn.disabled = !any;
    const target = (document.querySelector('input[name="target"]:checked') as HTMLInputElement | null)?.value ?? "new";
    newPathField.hidden = target !== "new" || files.length === 0;
    const label: (string | Node)[] = ["Lokasi baru untuk dicek dulu"];
    const bits: (string | Node)[] = [];
    if (dbs.length) bits.push("database ", h("strong", {}, dbs.map((d) => `${d}_pulih`).join(", ")));
    if (files.length) bits.push(bits.length ? " dan folder " : "folder ", h("span", { class: "mono" }, newPath.value || data.folder));
    if (bits.length) label.push(": ", ...bits);
    targetNewLabel.replaceChildren(...label);
  };
  newPath.addEventListener("input", updateSummary);
  for (const r of document.querySelectorAll<HTMLInputElement>('input[name="target"]')) r.addEventListener("change", updateSummary);

  // ---------- tree ----------
  const node = (entry: { name: string; path: string; type: string; size: number }, item: PointItem, depth: number, parentChecked: boolean): HTMLElement => {
    const key = `${item.snapshotId}|${entry.path}`;
    const isDir = entry.type === "dir";
    const wrap = h("div", {});
    const children = h("div", { class: "tree", hidden: true });
    const cb = h("input", { type: "checkbox", checked: parentChecked || fileSel.has(key), disabled: parentChecked });
    const row = h("div", { class: "tree-row" });
    row.style.paddingLeft = `${10 + depth * 24}px`;
    let loaded = false;
    const toggle = isDir
      ? h("button", { type: "button", class: "tree-toggle", "aria-expanded": "false", "aria-label": `Buka ${entry.name}` }, icon("right"))
      : h("span", { class: "tree-spacer" });
    const sizeText = entry.size ? fmtBytes(entry.size) : "";
    row.append(
      toggle,
      h("label", { class: "tree-label" }, cb, icon(isDir ? "folder" : "file"), h("span", { class: "tree-name" }, entry.name)),
      h("span", { class: "tree-size" }, sizeText),
    );
    row.classList.toggle("checked", cb.checked);
    cb.addEventListener("change", () => {
      if (cb.checked) fileSel.set(key, { snapshotId: item.snapshotId, kind: item.kind, path: entry.path, type: entry.type, size: entry.size });
      else fileSel.delete(key);
      row.classList.toggle("checked", cb.checked);
      // A checked folder already includes everything below it.
      for (const child of children.querySelectorAll<HTMLInputElement>("input[type=checkbox]")) {
        child.checked = cb.checked || fileSel.has(child.dataset.key ?? "");
        child.disabled = cb.checked;
        if (cb.checked) fileSel.delete(child.dataset.key ?? "");
      }
      updateSummary();
    });
    cb.dataset.key = key;
    if (isDir && toggle instanceof HTMLButtonElement) {
      toggle.addEventListener("click", async () => {
        const open = toggle.getAttribute("aria-expanded") === "true";
        toggle.setAttribute("aria-expanded", String(!open));
        toggle.setAttribute("aria-label", `${open ? "Buka" : "Tutup"} ${entry.name}`);
        toggle.replaceChildren(icon(open ? "right" : "down"));
        children.hidden = open;
        if (open || loaded) return;
        loaded = true;
        children.replaceChildren(h("div", { class: "tree-msg" }, "Memuat…"));
        try {
          const r = await api<{ entries: LsEntry[] }>("GET", `/api/snapshots/${encodeURIComponent(destinationId)}/${encodeURIComponent(item.snapshotId)}/ls?${new URLSearchParams({ path: entry.path })}`);
          const sorted = [...r.entries].sort((a, b) => (a.type === "dir" ? 0 : 1) - (b.type === "dir" ? 0 : 1) || a.name.localeCompare(b.name));
          children.replaceChildren(...sorted.map((e) => node(e, item, depth + 1, cb.checked)));
          if (!sorted.length) children.replaceChildren(h("div", { class: "tree-msg" }, "Folder kosong."));
        } catch (err) {
          loaded = false;
          children.replaceChildren(h("div", { class: "tree-msg text-danger" }, errorMessage(err)));
        }
      });
    }
    wrap.append(row, children);
    return wrap;
  };

  const selectPoint = (p: Point, tr: Element | null) => {
    selected = p;
    dbSel.clear();
    fileSel.clear();
    for (const r of body.querySelectorAll("tr")) {
      r.setAttribute("aria-selected", String(r === tr));
      const badge = r.querySelector(".js-picked");
      badge?.remove();
    }
    tr?.querySelector("td:last-child")?.append(h("span", { class: "pill pill-white js-picked" }, "Dipilih"));
    sub.textContent = `${fmtDateTime(p.time, tz())} · ${fmtBytes(p.totalBytes)} total`;
    const dbItems = p.items.filter((i) => i.kind === "db");
    const fileItems = p.items.filter((i) => i.kind !== "db");
    dbFs.hidden = !dbItems.length;
    dbTree.replaceChildren(
      ...dbItems.map((i) => {
        const key = `${i.snapshotId}|${i.dbName ?? i.label}`;
        const cb = h("input", { type: "checkbox" });
        const row = h(
          "div",
          { class: "tree-row" },
          h("span", { class: "tree-spacer" }),
          h("label", { class: "tree-label" }, cb, icon("db"), h("span", { class: "tree-name sans" }, i.dbName ?? i.label, " ", h("span", { class: "muted" }, `(${DB_TYPE[i.dbType ?? ""] ?? i.dbType ?? "database"})`))),
          h("span", { class: "tree-size" }, i.bytes ? fmtBytes(i.bytes) : ""),
        );
        cb.addEventListener("change", () => {
          if (cb.checked) dbSel.set(key, i);
          else dbSel.delete(key);
          row.classList.toggle("checked", cb.checked);
          updateSummary();
        });
        return row;
      }),
    );
    fileFs.hidden = !fileItems.length;
    searchField.hidden = !fileItems.length;
    search.value = "";
    results.hidden = true;
    fileTree.replaceChildren(
      ...fileItems.flatMap((i) => {
        const roots = i.kind === "files" ? (i.paths ?? []) : [i.path ?? i.paths?.[0] ?? "/"];
        return roots.map((path) => node({ name: path, path, type: i.kind === "files" ? "dir" : "file", size: roots.length === 1 ? i.bytes : 0 }, i, 0, false));
      }),
    );
    taskBox.hidden = true;
    updateSummary();
  };

  // ---------- search ----------
  let searchTimer: ReturnType<typeof setTimeout> | null = null;
  let searchSeq = 0;
  search.addEventListener("input", () => {
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(runSearch, 400);
  });
  const runSearch = async () => {
    const q = search.value.trim();
    const p = selected;
    if (!p || q.length < 2) {
      results.hidden = true;
      return;
    }
    const seq = ++searchSeq;
    results.hidden = false;
    results.replaceChildren(h("div", { class: "tree-msg" }, "Mencari…"));
    const items = p.items.filter((i) => i.kind !== "db");
    try {
      const found = await Promise.all(
        items.map(async (i) => {
          const r = await api<{ entries: LsEntry[] }>("GET", `/api/snapshots/${encodeURIComponent(destinationId)}/${encodeURIComponent(i.snapshotId)}/find?${new URLSearchParams({ q })}`);
          return r.entries.map((e) => ({ e, i }));
        }),
      );
      if (seq !== searchSeq) return;
      const flat = found.flat();
      results.replaceChildren(
        h("div", { class: "label" }, flat.length ? `Hasil pencarian (${flat.length}${flat.length >= 200 ? "+" : ""})` : "Tidak ada yang cocok."),
        ...flat.map(({ e, i }) => {
          const key = `${i.snapshotId}|${e.path}`;
          const cb = h("input", { type: "checkbox", checked: fileSel.has(key) });
          cb.addEventListener("change", () => {
            if (cb.checked) fileSel.set(key, { snapshotId: i.snapshotId, kind: i.kind, path: e.path, type: e.type, size: e.size });
            else fileSel.delete(key);
            updateSummary();
          });
          return h(
            "div",
            { class: "tree-row" },
            h("label", { class: "tree-label" }, cb, icon(e.type === "dir" ? "folder" : "file"), h("span", { class: "tree-name" }, e.path)),
            h("span", { class: "tree-size" }, e.size ? fmtBytes(e.size) : ""),
          );
        }),
      );
    } catch (err) {
      if (seq === searchSeq) results.replaceChildren(h("div", { class: "tree-msg text-danger" }, errorMessage(err)));
    }
  };

  // ---------- restore ----------
  restoreBtn.addEventListener("click", async () => {
    const target = (document.querySelector('input[name="target"]:checked') as HTMLInputElement | null)?.value === "original" ? "original" : "new";
    const items: { snapshotId: string; kind: string; dbName?: string; paths?: string[] }[] = [];
    for (const i of dbSel.values()) items.push({ snapshotId: i.snapshotId, kind: "db", dbName: i.dbName ?? i.label });
    const bySnap = new Map<string, { kind: string; paths: string[] }>();
    for (const f of fileSel.values()) {
      const g = bySnap.get(f.snapshotId) ?? { kind: f.kind, paths: [] };
      g.paths.push(f.path);
      bySnap.set(f.snapshotId, g);
    }
    for (const [snapshotId, g] of bySnap) items.push({ snapshotId, kind: g.kind, paths: g.paths });
    if (!items.length) return;
    if (target === "original") {
      const yes = await confirmDialog({
        title: "Timpa data sekarang?",
        message: `${summary.textContent}. File di lokasi asli dan database dengan nama yang sama akan diganti dengan isi backup ${selected ? fmtDateTime(selected.time, tz()) : ""}. Langkah ini tidak bisa dibatalkan.`,
        confirm: "Ya, timpa data",
        danger: true,
      });
      if (!yes) return;
    }
    const path = newPath.value.trim() || data.folder;
    if (target === "new" && bySnap.size && !path.startsWith("/")) {
      taskBox.hidden = false;
      taskBox.replaceChildren(h("div", { class: "status-line err" }, "Folder tujuan harus diawali /."));
      return;
    }
    restoreBtn.disabled = true;
    taskBox.hidden = false;
    taskBox.replaceChildren(h("div", { class: "status-line" }, "Memulai pemulihan…"));
    try {
      const { taskId } = await api<{ taskId: string }>("POST", "/api/restore", { destinationId, items, target, newPath: path, dbSuffix: "_pulih" });
      const t = await pollTask(taskId, (t) => renderTask(taskBox, t, target === "new" ? `Selesai. File ada di ${path}${dbSel.size ? `, database dengan akhiran _pulih` : ""}.` : "Selesai. Data sudah dikembalikan ke lokasi asli."));
      if (t.status !== "running") restoreBtn.disabled = false;
    } catch (err) {
      taskBox.replaceChildren(h("div", { class: "status-line err" }, errorMessage(err)));
      restoreBtn.disabled = false;
    }
  });

  jobSel.addEventListener("change", () => {
    history.replaceState(null, "", `/pulihkan?job=${encodeURIComponent(jobSel.value)}`);
    void loadPoints(true);
  });
  more.addEventListener("click", () => void loadPoints(false));
  void loadPoints(true);
});
