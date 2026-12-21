import { $, $$, api, boot, busy, errorMessage, h, pollTask, renderTask, setStatus, tz } from "./lib";
import { showStep } from "./steps";
import { fmtBytes, fmtDate, fmtDateTime } from "../format";
import type { Point, PointsResponse } from "../types";

interface Parsed {
  ok: boolean;
  type: string;
  config: Record<string, unknown>;
  repository: string;
  storageLabel: string;
  hostname: string;
  createdAt: string;
  hasCredentials: boolean;
  needsSecrets: string[];
}

interface Opened {
  ok: boolean;
  jobs: { id: string; name: string; schedule: { label: string }; points: number }[];
  points: number;
  latest: string | null;
  configFound: boolean;
}

const SECRET_LABEL: Record<string, { label: string; area?: boolean; secret?: boolean }> = {
  accessKeyId: { label: "Key ID / access key" },
  secretAccessKey: { label: "Application key / secret key", secret: true },
  password: { label: "Password", secret: true },
  privateKey: { label: "Private key (PEM)", area: true },
  token: { label: "Token Google Drive (JSON dari rclone authorize)", area: true },
  repoPassword: { label: "Password backup", secret: true },
};

const DB_TYPE: Record<string, string> = { mysql: "MySQL", postgres: "PostgreSQL", mongo: "MongoDB", sqlite: "SQLite" };

boot(() => {
  const text = $<HTMLTextAreaElement>("#kit-text")!;
  const parseStatus = $("#parse-status");
  const secretFields = $("#secret-fields")!;
  const note = $("#secrets-note")!;
  const openBtn = $<HTMLButtonElement>("#open-btn")!;
  const importBtn = $<HTMLButtonElement>("#import-btn")!;
  const openResult = $("#open-result")!;
  let parsed: Parsed | null = null;
  let opened: Opened | null = null;
  let imported: { destinationId: string; jobIds: string[] } | null = null;
  let chosen: Point | null = null;
  let points: Point[] = [];
  let lastParsedText = "";

  const secrets = (): Record<string, string> => {
    const out: Record<string, string> = {};
    for (const el of $$<HTMLInputElement | HTMLTextAreaElement>("[data-secret-key]", secretFields)) if (el.value.trim()) out[el.dataset.secretKey!] = el.value.trim();
    return out;
  };
  const syncOpen = () => {
    const s = secrets();
    openBtn.disabled = !parsed || parsed.needsSecrets.some((k) => !s[k]);
  };

  const resetOpen = () => {
    opened = null;
    imported = null;
    importBtn.disabled = true;
    openResult.replaceChildren();
    $("#open-placeholder")!.hidden = false;
  };

  const parse = async () => {
    const t = text.value.trim();
    if (t === lastParsedText) return;
    lastParsedText = t;
    parsed = null;
    resetOpen();
    syncOpen();
    if (!t) return setStatus(parseStatus, "");
    try {
      setStatus(parseStatus, "Membaca Recovery Kit…");
      parsed = await api<Parsed>("POST", "/api/recover/parse", { text: t });
      const bucket = typeof parsed.config.bucket === "string" ? parsed.config.bucket : "";
      $("#kit-storage")!.textContent = [parsed.storageLabel, bucket].filter(Boolean).join(" · ") || parsed.repository;
      $("#kit-from")!.textContent = [parsed.hostname, parsed.createdAt ? fmtDate(parsed.createdAt, tz()) : ""].filter(Boolean).join(", ") || "–";
      setStatus(parseStatus, "Recovery Kit terbaca.", "ok");
      secretFields.replaceChildren(
        ...parsed.needsSecrets.map((k) => {
          const meta = SECRET_LABEL[k] ?? { label: k, secret: true };
          const id = `sec-${k}`;
          const control = meta.area
            ? h("textarea", { class: "textarea", id, rows: 4, spellcheck: "false", "data-secret-key": k })
            : h("input", { class: "input", id, type: meta.secret ? "password" : "text", autocomplete: "off", spellcheck: "false", "data-secret-key": k });
          control.addEventListener("input", syncOpen);
          return h("div", { class: "field" }, h("label", { for: id }, meta.label), control);
        }),
      );
      note.hidden = parsed.needsSecrets.length === 0;
      $("#secrets-note-text")!.replaceChildren(
        ...(parsed.type === "s3"
          ? ["Recovery Kit ini tidak menyertakan kredensial storage. Buat key baru di dashboard ", parsed.storageLabel || "provider", " dengan izin ", h("strong", {}, "baca"), bucket ? ` untuk bucket ${bucket}` : "", ", lalu isi di bawah."]
          : ["Recovery Kit ini tidak menyertakan kredensial storage. Isi kredensial untuk ", parsed.storageLabel || parsed.repository, " di bawah."]),
      );
      syncOpen();
    } catch (err) {
      $("#kit-storage")!.textContent = "–";
      $("#kit-from")!.textContent = "–";
      secretFields.replaceChildren();
      note.hidden = true;
      setStatus(parseStatus, errorMessage(err), "err");
    }
  };

  let timer: ReturnType<typeof setTimeout> | null = null;
  text.addEventListener("input", () => {
    if (timer) clearTimeout(timer);
    timer = setTimeout(parse, 600);
  });
  text.addEventListener("blur", () => void parse());

  const file = $<HTMLInputElement>("#kit-file")!;
  $("#kit-upload")?.addEventListener("click", () => file.click());
  file.addEventListener("change", async () => {
    const f = file.files?.[0];
    if (!f) return;
    if (f.size > 1024 * 1024) return setStatus(parseStatus, "File terlalu besar untuk sebuah Recovery Kit.", "err");
    text.value = await f.text();
    void parse();
  });

  openBtn.addEventListener("click", () =>
    busy(openBtn, "Membuka backup…", async () => {
      resetOpen();
      try {
        opened = await api<Opened>("POST", "/api/recover/open", { text: text.value.trim(), secrets: secrets() });
        $("#open-placeholder")!.hidden = true;
        openResult.replaceChildren(
          h("div", { class: "ok-line" }, "Backup berhasil dibuka"),
          h(
            "ul",
            { class: "plain-list" },
            h("li", {}, opened.configFound ? `${opened.jobs.length} jadwal backup beserta pengaturannya` : "Pengaturan jadwal tidak ditemukan"),
            h("li", {}, `${opened.points} titik pemulihan`),
            opened.latest ? h("li", {}, `Terbaru: ${fmtDateTime(opened.latest, tz())}`) : null,
          ),
        );
        importBtn.disabled = false;
      } catch (err) {
        openResult.replaceChildren(h("div", { class: "form-error", role: "alert" }, errorMessage(err)));
      }
    }),
  );

  // ---------- step 2 ----------
  const jobSel = $<HTMLSelectElement>("#vm-job")!;
  const tbody = $("#vm-points")!;
  const more = $<HTMLButtonElement>("#vm-more")!;
  const nextBtn = $<HTMLButtonElement>("#vm-next")!;

  const describe = (p: Point) => p.items.map((i) => (i.kind === "db" ? `${i.dbName ?? i.label} (${DB_TYPE[i.dbType ?? ""] ?? "database"})` : i.kind === "files" ? (i.paths ?? []).join(", ") : i.label)).join(" · ");

  const loadPoints = async (reset: boolean) => {
    if (!imported) return;
    if (reset) {
      points = [];
      chosen = null;
      nextBtn.disabled = true;
      $("#vm-selected")!.textContent = "Belum ada titik pemulihan yang dipilih.";
      tbody.replaceChildren(h("tr", {}, h("td", { colspan: 3, class: "muted" }, "Memuat…")));
    }
    const q = new URLSearchParams({ limit: "20" });
    const last = points[points.length - 1];
    if (!reset && last) q.set("before", last.time);
    try {
      const r = await api<PointsResponse>("GET", `/api/jobs/${encodeURIComponent(jobSel.value)}/points?${q}`);
      if (reset) tbody.replaceChildren();
      points.push(...r.points);
      for (const p of r.points) {
        const tr = h(
          "tr",
          { class: "selectable", "aria-selected": "false" },
          h("th", { scope: "row" }, h("button", { type: "button", class: "row-btn" }, fmtDateTime(p.time, tz()))),
          h("td", { class: "num" }, fmtBytes(p.totalBytes)),
          h("td", { class: "small muted wrap-any" }, describe(p)),
        );
        tr.addEventListener("click", () => {
          chosen = p;
          for (const r2 of tbody.querySelectorAll("tr")) r2.setAttribute("aria-selected", String(r2 === tr));
          $("#vm-selected")!.textContent = `${fmtDateTime(p.time, tz())} · ${fmtBytes(p.totalBytes)} · ${describe(p)}`;
          nextBtn.disabled = false;
        });
        tbody.append(tr);
      }
      if (!points.length) tbody.replaceChildren(h("tr", {}, h("td", { colspan: 3, class: "muted" }, "Tidak ada titik pemulihan untuk jadwal ini.")));
      more.hidden = points.length >= r.total || r.points.length < 20;
    } catch (err) {
      tbody.replaceChildren(h("tr", {}, h("td", { colspan: 3, class: "text-danger" }, errorMessage(err))));
    }
  };

  importBtn.addEventListener("click", () =>
    busy(importBtn, "Mengimpor pengaturan…", async () => {
      try {
        imported = await api<{ destinationId: string; jobIds: string[] }>("POST", "/api/recover/import", { text: text.value.trim(), secrets: secrets() });
        const names = new Map((opened?.jobs ?? []).map((j) => [j.id, j.name]));
        jobSel.replaceChildren(...imported.jobIds.map((id) => h("option", { value: id }, names.get(id) ?? id)));
        if (!imported.jobIds.length) {
          setStatus($("#import-status"), "Tujuan tersimpan, tetapi tidak ada jadwal di backup ini.", "err");
          return;
        }
        showStep(1, "vm-steps");
        void loadPoints(true);
      } catch (err) {
        setStatus($("#import-status"), errorMessage(err), "err");
      }
    }),
  );
  jobSel.addEventListener("change", () => void loadPoints(true));
  more.addEventListener("click", () => void loadPoints(false));

  // ---------- step 3 ----------
  nextBtn.addEventListener("click", () => {
    if (!chosen) return;
    $("#vm-summary")!.replaceChildren(
      h("li", {}, `Titik pemulihan ${fmtDateTime(chosen.time, tz())}`),
      ...chosen.items.map((i) =>
        h("li", {}, i.kind === "db" ? `Database ${i.dbName ?? i.label} (${DB_TYPE[i.dbType ?? ""] ?? "database"})` : i.kind === "files" ? `Folder ${(i.paths ?? []).join(", ")}` : i.label, i.bytes ? ` · ${fmtBytes(i.bytes)}` : ""),
      ),
    );
    const dbs = chosen.items.filter((i) => i.kind === "db" && i.dbType !== "sqlite");
    $("#vm-db-override")!.hidden = dbs.length === 0;
    $("#vm-db-fields")!.replaceChildren(
      ...dbs.map((i) => {
        const n = i.dbName ?? i.label;
        const f = (k: string, label: string, type = "text") => h("div", { class: "field" }, h("label", { for: `ov-${n}-${k}` }, label), h("input", { class: "input", id: `ov-${n}-${k}`, type, "data-db": n, "data-k": k, autocomplete: "off" }));
        return h("fieldset", { class: "subform" }, h("legend", {}, n), h("div", { class: "grid-2" }, f("host", "Host"), f("port", "Port", "number"), f("user", "User"), f("password", "Password", "password")));
      }),
    );
    $("#vm-task")!.hidden = true;
    $("#vm-done")!.hidden = true;
    showStep(2, "vm-steps");
  });

  for (const b of $$<HTMLButtonElement>("[data-back]")) {
    b.addEventListener("click", () => {
      const cur = Number(b.closest<HTMLElement>("section[data-step]")?.dataset.step ?? 1);
      showStep(Math.max(0, cur - 1), "vm-steps");
    });
  }

  const restoreBtn = $<HTMLButtonElement>("#vm-restore")!;
  restoreBtn.addEventListener("click", async () => {
    if (!chosen || !imported) return;
    const overrides: Record<string, Record<string, string | number>> = {};
    for (const el of $$<HTMLInputElement>("#vm-db-fields input")) {
      if (!el.value.trim()) continue;
      const o = (overrides[el.dataset.db!] ??= {});
      o[el.dataset.k!] = el.dataset.k === "port" ? Number(el.value) : el.value.trim();
    }
    const items = chosen.items.map((i) => (i.kind === "db" ? { snapshotId: i.snapshotId, kind: "db", dbName: i.dbName ?? i.label } : { snapshotId: i.snapshotId, kind: i.kind, paths: i.paths ?? (i.path ? [i.path] : []) }));
    const box = $("#vm-task")!;
    restoreBtn.disabled = true;
    box.hidden = false;
    box.replaceChildren(h("div", { class: "status-line" }, "Memulai pemulihan…"));
    try {
      const { taskId } = await api<{ taskId: string }>("POST", "/api/restore", { destinationId: imported.destinationId, items, target: "original", databaseOverrides: overrides });
      const t = await pollTask(taskId, (t) => renderTask(box, t, "Pemulihan selesai."));
      if (t.status === "success") $("#vm-done")!.hidden = false;
      else restoreBtn.disabled = false;
    } catch (err) {
      box.replaceChildren(h("div", { class: "status-line err" }, errorMessage(err)));
      restoreBtn.disabled = false;
    }
  });
});
