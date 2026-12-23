import { $, $$, api, busy, errorMessage, h, icon, setStatus, ApiError } from "./lib";
import type { DestCheck, DestType, Destination } from "../types";
import { mountCloudflare, slug } from "./cfconnect";
import { mountDrive } from "./gdconnect";

export type Kind = "s3-lock" | "rest" | "s3" | "sftp" | "ftp" | "local" | "gdrive";

interface S3Preset {
  label: string;
  provider: "b2" | "wasabi" | "aws" | "r2" | "minio" | "other";
  region: string;
  endpoint: (region: string) => string;
  keyLabel: string;
  secretLabel: string;
  guide: string;
}

export const S3_PRESETS: Record<string, S3Preset> = {
  b2: {
    label: "Backblaze B2",
    provider: "b2",
    region: "us-west-004",
    endpoint: (r) => `s3.${r}.backblazeb2.com`,
    keyLabel: "Key ID",
    secretLabel: "Application key",
    guide: "Di dashboard Backblaze: buat bucket dengan Object Lock aktif (atur default retention, misalnya 30 hari), lalu buat application key khusus bucket itu dengan izin baca dan tulis. Jangan beri izin deleteFiles. Region ada di endpoint bucket, misalnya us-west-004.",
  },
  wasabi: {
    label: "Wasabi",
    provider: "wasabi",
    region: "ap-southeast-1",
    endpoint: (r) => `s3.${r}.wasabisys.com`,
    keyLabel: "Access key",
    secretLabel: "Secret key",
    guide: "Buat bucket dengan Object Lock aktif, lalu buat user dengan policy yang hanya mengizinkan baca dan tulis ke bucket itu (tanpa s3:DeleteObject).",
  },
  aws: {
    label: "AWS S3",
    provider: "aws",
    region: "ap-southeast-3",
    endpoint: (r) => `s3.${r}.amazonaws.com`,
    keyLabel: "Access key ID",
    secretLabel: "Secret access key",
    guide: "Buat bucket dengan Object Lock (mode compliance) dan versioning, lalu buat IAM user dengan izin s3:PutObject, s3:GetObject, s3:ListBucket untuk bucket itu, tanpa s3:DeleteObject.",
  },
  r2: {
    label: "Cloudflare R2",
    provider: "r2",
    region: "auto",
    endpoint: () => "ACCOUNT_ID.r2.cloudflarestorage.com",
    keyLabel: "Access key ID",
    secretLabel: "Secret access key",
    guide: "Di dashboard Cloudflare: R2 → Manage API tokens → buat token dengan izin Object Read & Write khusus bucket ini, lalu salin Access Key ID dan Secret Access Key. Ganti ACCOUNT_ID di endpoint dengan account ID Anda (bucket di jurisdiksi EU: ACCOUNT_ID.eu.r2.cloudflarestorage.com). Region biarkan auto. Token R2 selalu bisa menghapus, jadi supaya tahan ransomware aktifkan bucket lock: bucket → Settings → Bucket lock rules → Add rule tanpa prefix, retention misalnya 30 hari.",
  },
  minio: {
    label: "MinIO",
    provider: "minio",
    region: "us-east-1",
    endpoint: () => "minio.example.com:9000",
    keyLabel: "Access key",
    secretLabel: "Secret key",
    guide: "Buat bucket dengan opsi --with-lock, lalu buat user dengan policy readwrite tanpa s3:DeleteObject.",
  },
  idrive: {
    label: "IDrive e2",
    provider: "other",
    region: "",
    endpoint: () => "",
    keyLabel: "Access key ID",
    secretLabel: "Secret access key",
    guide: "Salin endpoint dari dashboard IDrive e2 (misalnya x1y2.sg.idrivee2-12.com). Aktifkan Object Lock saat membuat bucket, lalu buat access key khusus bucket itu.",
  },
  other: {
    label: "S3",
    provider: "other",
    region: "us-east-1",
    endpoint: () => "",
    keyLabel: "Access key",
    secretLabel: "Secret key",
    guide: "Isi endpoint dan region dari provider Anda. Untuk tahan ransomware, aktifkan Object Lock di bucket dan pakai key tanpa izin hapus.",
  },
};

export const KIND_TYPE: Record<Kind, DestType> = { "s3-lock": "s3", s3: "s3", rest: "rest", sftp: "sftp", ftp: "ftp", local: "local", gdrive: "gdrive" };

export const NEXT_LABEL: Record<Kind, string> = {
  "s3-lock": "Lanjut: hubungkan S3",
  s3: "Lanjut: hubungkan S3",
  rest: "Lanjut: hubungkan server",
  sftp: "Lanjut: hubungkan SFTP",
  ftp: "Lanjut: hubungkan FTP",
  local: "Lanjut: pilih folder",
  gdrive: "Lanjut: hubungkan Google Drive",
};

export interface DestValue {
  name: string;
  type: DestType;
  config: Record<string, unknown>;
  secrets: Record<string, string>;
}

/** Accepts a Drive address (…/folders/ID, ?id=ID) or a bare ID. "" stays "", anything else is null. */
export function driveId(v: string): string | null {
  if (!v) return "";
  const m = /\/folders\/([A-Za-z0-9_-]+)/.exec(v) ?? /[?&]id=([A-Za-z0-9_-]+)/.exec(v);
  if (m) return m[1]!;
  return /^[A-Za-z0-9_-]{10,}$/.test(v) ? v : null;
}

const input = (id: string) => document.getElementById(id) as HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement | null;
const val = (id: string) => input(id)?.value.trim() ?? "";
const setVal = (id: string, v: unknown) => {
  const el = input(id);
  if (el && v != null) el.value = String(v);
};

/** Type picker buttons (wizard step 1). */
export function mountPicker(root: HTMLElement, onChange: (k: Kind) => void): { kind: () => Kind } {
  let kind: Kind = "s3-lock";
  for (const btn of $$<HTMLButtonElement>("button[data-kind]", root)) {
    btn.addEventListener("click", () => {
      if (btn.disabled) return;
      kind = btn.dataset.kind as Kind;
      for (const b of $$<HTMLButtonElement>("button[data-kind]", root)) b.setAttribute("aria-pressed", String(b === btn));
      onChange(kind);
    });
  }
  return { kind: () => kind };
}

function checkRow(state: "ok" | "bad" | "warn", text: string | Node): HTMLLIElement {
  const color = state === "ok" ? "#067647" : state === "warn" ? "#B54708" : "#B42318";
  return h("li", {}, icon(state === "ok" ? "check" : state === "warn" ? "warn" : "x", 18, color, 2.4), h("span", {}, text));
}

export function renderCheck(list: HTMLElement, msgs: HTMLElement, check: DestCheck, type: DestType, wantLock: boolean, provider = ""): void {
  const r2 = type === "s3" && provider === "r2";
  const rows: HTMLLIElement[] = [
    checkRow(check.canWrite ? "ok" : "bad", check.canWrite ? "Bisa menulis ke storage" : "Tidak bisa menulis ke storage"),
    checkRow(check.canRead ? "ok" : "bad", check.canRead ? "Bisa membaca untuk restore" : "Tidak bisa membaca"),
    checkRow(check.canDelete ? "warn" : "ok", check.canDelete ? "Bisa menghapus backup" : h("span", {}, h("strong", {}, "Tidak"), " bisa menghapus backup")),
  ];
  if (r2) {
    rows.push(checkRow(check.canDelete ? "warn" : "ok", check.canDelete ? "Bucket lock R2 tidak aktif untuk folder ini" : "Bucket lock R2 aktif"));
  } else if (type === "s3") {
    const l = check.objectLock;
    rows.push(checkRow(l?.enabled ? "ok" : "warn", l?.enabled ? `Object Lock aktif, retention ${l.days} hari (${l.mode.toLowerCase()})` : "Object Lock tidak aktif"));
  } else if (type === "rest") {
    rows.push(checkRow(check.appendOnly ? "ok" : "warn", check.appendOnly ? "Mode append-only aktif" : "Mode append-only tidak aktif"));
  } else {
    rows.push(checkRow("warn", "Tidak ada perlindungan hapus di jenis storage ini"));
  }
  list.replaceChildren(...rows);

  const out: HTMLElement[] = [];
  if (check.error) out.push(h("div", { class: "form-error", role: "alert" }, check.error));
  if (check.immutable) out.push(h("div", { class: "form-ok" }, "Tahan ransomware: backup di sini tidak bisa dihapus dari VM ini."));
  else if (type === "gdrive") {
    // the engine's check messages already explain that Drive tokens can delete
  }
  else if (check.canDelete && check.ok && r2)
    out.push(h("div", { class: "banner banner-warn" }, h("div", { class: "banner-text" }, "Token R2 selalu bisa menghapus backup, jadi penyerang yang menguasai VM ini juga bisa. Aktifkan bucket lock di bucket ini (Settings → Bucket lock rules), lalu uji lagi.")));
  else if (check.canDelete && check.ok)
    out.push(h("div", { class: "banner banner-warn" }, h("div", { class: "banner-text" }, "Kredensial ini bisa menghapus backup. Penyerang yang menguasai VM ini juga bisa. Sebaiknya buat key baru tanpa izin hapus, lalu uji lagi.")));
  if (wantLock && type === "s3" && !r2 && check.ok && !check.objectLock?.enabled)
    out.push(h("div", { class: "banner banner-warn" }, h("div", { class: "banner-text" }, "Bucket ini belum memakai Object Lock. Aktifkan Object Lock saat membuat bucket (tidak bisa diaktifkan belakangan di sebagian provider), atau pilih S3 tanpa Object Lock.")));
  if (check.repoInitialized) out.push(h("div", { class: "note" }, "Sudah ada repository restic di alamat ini. Isi password repository yang lama supaya BackupBro bisa memakainya."));
  for (const m of check.messages) out.push(h("div", { class: "small muted" }, m));
  msgs.replaceChildren(...out);
}

export interface ConnectApi {
  setKind(k: Kind): void;
  kind(): Kind;
  collect(): DestValue | string;
  tested(): DestCheck | null;
  onTested(cb: (c: DestCheck | null) => void): void;
  showCheck(c: DestCheck): void;
  save(existingId?: string): Promise<Destination | null>;
}

/** Connection form (wizard step 2, /tujuan/baru, /tujuan/:id/ubah). */
export function mountConnect(root: HTMLElement, opts: { initial?: Destination; hostname?: string }): ConnectApi {
  let kind: Kind = opts.initial ? (opts.initial.type as Kind) : "s3-lock";
  let lastCheck: DestCheck | null = null;
  let endpointTouched = false;
  let nameTouched = false;
  const listeners: ((c: DestCheck | null) => void)[] = [];
  const list = $("#d-checklist", root)!;
  const msgs = $("#d-messages", root)!;
  const testStatus = $("#d-test-status", root);
  const edit = !!opts.initial;

  const invalidate = () => {
    if (!lastCheck) return;
    lastCheck = null;
    listeners.forEach((cb) => cb(null));
  };
  root.addEventListener("input", (e) => {
    const t = e.target as HTMLElement;
    if (t.id === "d-endpoint") endpointTouched = true;
    if (t.id === "d-name") nameTouched = true;
    if (t.id !== "d-name") invalidate();
  });

  const preset = () => S3_PRESETS[val("d-provider")] ?? S3_PRESETS.other!;
  const cf = mountCloudflare(root, opts.hostname ?? "", {
    prefix: () => val("d-prefix").replace(/^\/+|\/+$/g, ""),
    apply: (config, secrets, ready) => {
      setVal("d-endpoint", config.endpoint);
      setVal("d-region", config.region);
      setVal("d-bucket", config.bucket);
      setVal("d-prefix", config.prefix);
      setVal("d-key", secrets.accessKeyId);
      setVal("d-secret", secrets.secretAccessKey);
      endpointTouched = true;
      invalidate();
      if (ready) $<HTMLButtonElement>("#d-test", root)?.click();
    },
  });
  const applyPreset = (keepValues: boolean) => {
    const p = preset();
    $("#d-guide", root)!.textContent = p.guide;
    cf.show(p.provider === "r2");
    const keyLabel = root.querySelector('label[for="d-key"]');
    const secretLabel = root.querySelector('label[for="d-secret"]');
    if (keyLabel) keyLabel.textContent = p.keyLabel;
    if (secretLabel) secretLabel.textContent = p.secretLabel;
    if (!keepValues) {
      setVal("d-region", p.region);
      if (!endpointTouched) setVal("d-endpoint", p.endpoint(p.region));
    }
    if (!nameTouched && !edit) setVal("d-name", p.label);
  };
  input("d-provider")?.addEventListener("change", () => applyPreset(false));
  input("d-region")?.addEventListener("input", () => {
    if (!endpointTouched) setVal("d-endpoint", preset().endpoint(val("d-region")));
  });

  const DEFAULT_NAME: Record<DestType, string> = { s3: "", sftp: "Server SFTP", ftp: "Server FTP", rest: "rest-server", local: "Folder lokal", gdrive: "Google Drive" };

  const drive = mountDrive(root, {
    client: () => ({ clientId: val("g-client-id"), clientSecret: val("g-client-secret") }),
    connected: () => {
      invalidate();
      $<HTMLButtonElement>("#d-test", root)?.click();
    },
  });
  if (!edit && !val("g-path")) setVal("g-path", `backupbro/${slug(opts.hostname || "server") || "server"}`);

  const setKind = (k: Kind) => {
    kind = k;
    const type = KIND_TYPE[k];
    for (const panel of $$<HTMLElement>("[data-panel]", root)) panel.hidden = panel.dataset.panel !== type;
    if (type === "s3") applyPreset(edit);
    else {
      cf.show(false);
      if (!nameTouched && !edit) setVal("d-name", DEFAULT_NAME[type]);
    }
    invalidate();
  };

  if (opts.initial) {
    const c = opts.initial.config;
    setVal("d-name", opts.initial.name);
    nameTouched = true;
    endpointTouched = true;
    switch (opts.initial.type) {
      case "s3": {
        const known = Object.entries(S3_PRESETS).find(([, p]) => p.provider === c.provider && p.provider !== "other")?.[0];
        const ep = String(c.endpoint ?? "");
        setVal("d-provider", known ?? (ep.includes("r2.cloudflarestorage") ? "r2" : ep.includes("idrivee2") ? "idrive" : "other"));
        setVal("d-region", c.region);
        setVal("d-endpoint", c.endpoint);
        setVal("d-bucket", c.bucket);
        setVal("d-prefix", c.prefix);
        break;
      }
      case "sftp":
        setVal("s-host", c.host);
        setVal("s-port", c.port ?? 22);
        setVal("s-user", c.user);
        setVal("s-path", c.path);
        break;
      case "ftp":
        setVal("f-host", c.host);
        setVal("f-port", c.port ?? 21);
        setVal("f-user", c.user);
        setVal("f-path", c.path);
        (input("f-tls") as HTMLInputElement).checked = !!c.tls;
        break;
      case "rest":
        setVal("r-url", c.url);
        setVal("r-user", c.user);
        break;
      case "local":
        setVal("l-path", c.path);
        break;
      case "gdrive":
        setVal("g-path", c.path);
        setVal("g-client-id", c.clientId);
        if (c.clientId) drive.openOwnClient();
        setVal("g-team-drive", c.teamDrive);
        setVal("g-root", c.rootFolderId);
        drive.markSaved(opts.initial.secretsSet.includes("token"));
        break;
    }
    for (const el of $$<HTMLInputElement>("[data-secret]", root)) el.placeholder = "Tersimpan. Kosongkan jika tidak diganti.";
    if (opts.initial.check) renderCheck(list, msgs, opts.initial.check, opts.initial.type, false, String(c.provider ?? ""));
  }
  setKind(kind);

  const collect = (): DestValue | string => {
    const type = KIND_TYPE[kind];
    const name = val("d-name");
    if (!name) return "Isi nama tujuan.";
    const secrets: Record<string, string> = {};
    const sec = (key: string, id: string) => {
      const v = val(id);
      if (v) secrets[key] = v;
    };
    const need = (...pairs: [string, string][]) => pairs.find(([id]) => !val(id))?.[1];
    let config: Record<string, unknown>;
    let missing: string | undefined;
    switch (type) {
      case "s3":
        missing = need(["d-endpoint", "endpoint"], ["d-bucket", "nama bucket"]);
        config = { endpoint: val("d-endpoint").replace(/^https?:\/\//, "").replace(/\/+$/, ""), bucket: val("d-bucket"), prefix: val("d-prefix").replace(/^\/+|\/+$/g, ""), region: val("d-region"), provider: preset().provider };
        sec("accessKeyId", "d-key");
        sec("secretAccessKey", "d-secret");
        if (!edit && (!secrets.accessKeyId || !secrets.secretAccessKey)) missing ??= "access key dan secret key";
        if (config.endpoint && String(config.endpoint).includes("ACCOUNT_ID")) return "Ganti ACCOUNT_ID di endpoint dengan account ID Cloudflare Anda.";
        break;
      case "sftp":
        missing = need(["s-host", "host"], ["s-user", "user"], ["s-path", "folder"]);
        config = { host: val("s-host"), port: Number(val("s-port")) || 22, user: val("s-user"), path: val("s-path") };
        sec("password", "s-pass");
        sec("privateKey", "s-key");
        if (!edit && !secrets.password && !secrets.privateKey) missing ??= "password atau private key";
        break;
      case "ftp":
        missing = need(["f-host", "host"], ["f-user", "user"]);
        config = { host: val("f-host"), port: Number(val("f-port")) || 21, user: val("f-user"), path: val("f-path") || "/", tls: (input("f-tls") as HTMLInputElement).checked };
        sec("password", "f-pass");
        break;
      case "rest":
        missing = need(["r-url", "URL"]);
        if (val("r-url") && !/^https?:\/\//.test(val("r-url"))) return "URL rest-server harus diawali http:// atau https://.";
        config = { url: val("r-url").replace(/\/+$/, ""), user: val("r-user") };
        sec("password", "r-pass");
        break;
      case "gdrive":
        config = { path: val("g-path").replace(/^\/+|\/+$/g, ""), clientId: val("g-client-id"), teamDrive: driveId(val("g-team-drive")), rootFolderId: driveId(val("g-root")) };
        if (config.teamDrive === null || config.rootFolderId === null) return "Alamat shared drive atau folder tidak dikenali. Tempel alamat dari address bar Google Drive, atau ID-nya saja.";
        sec("token", "gd-token");
        sec("clientSecret", "g-client-secret");
        if (secrets.token) {
          try {
            const t = JSON.parse(secrets.token) as { refresh_token?: string };
            if (!t.refresh_token) return "Token tidak berisi refresh_token. Login ulang dengan Google.";
          } catch {
            return "Token harus berupa JSON dari rclone authorize.";
          }
        }
        if (!edit && !secrets.token) missing = "akun Google: tekan Login dengan Google";
        if (edit && !secrets.token && config.clientId !== String(opts.initial?.config.clientId ?? "")) return "Client ID berubah. Tekan Login dengan Google lagi supaya token cocok dengan client baru.";
        break;
      case "local":
        missing = need(["l-path", "path"]);
        if (val("l-path") && !val("l-path").startsWith("/")) return "Path harus diawali /.";
        config = { path: val("l-path") };
        break;
    }
    if (missing) return `Isi ${missing}.`;
    sec("repoPassword", "d-repopass");
    return { name, type, config, secrets };
  };

  const showCheck = (c: DestCheck) => renderCheck(list, msgs, c, KIND_TYPE[kind], kind === "s3-lock", KIND_TYPE[kind] === "s3" ? preset().provider : "");

  $<HTMLButtonElement>("#d-test", root)?.addEventListener("click", (e) => {
    const v = collect();
    if (typeof v === "string") return setStatus(testStatus, v, "err");
    if (edit && Object.keys(v.secrets).filter((k) => k !== "repoPassword").length === 0 && KIND_TYPE[kind] !== "local") {
      return setStatus(testStatus, "Isi kredensial baru untuk diuji, atau langsung simpan untuk mengecek kredensial yang tersimpan.", "err");
    }
    void busy(e.currentTarget as HTMLButtonElement, "Menguji…", async () => {
      setStatus(testStatus, "Menguji koneksi. Bisa makan waktu hingga satu menit.");
      try {
        const check = await api<DestCheck>("POST", "/api/destinations/test", { type: v.type, config: v.config, secrets: v.secrets });
        lastCheck = check;
        showCheck(check);
        const ok = check.ok && check.canWrite && check.canRead;
        setStatus(testStatus, ok ? "Koneksi berhasil." : check.error || "Uji koneksi gagal.", ok ? "ok" : "err");
        if (check.repoInitialized) {
          const det = root.querySelector<HTMLDetailsElement>("#d-repopass-more");
          if (det) det.open = true;
        }
        listeners.forEach((cb) => cb(ok ? check : null));
      } catch (err) {
        setStatus(testStatus, errorMessage(err), "err");
      }
    });
  });

  const save = async (existingId?: string): Promise<Destination | null> => {
    const v = collect();
    const status = $("#d-save-status");
    if (typeof v === "string") {
      setStatus(status, v, "err");
      return null;
    }
    try {
      const d = existingId
        ? await api<Destination>("PUT", `/api/destinations/${encodeURIComponent(existingId)}`, v)
        : await api<Destination>("POST", "/api/destinations", { ...v, init: true });
      setStatus(status, "Tujuan tersimpan.", "ok");
      return d;
    } catch (err) {
      if (err instanceof ApiError && err.code === "wrong_repo_password") {
        const det = root.querySelector<HTMLDetailsElement>("#d-repopass-more");
        if (det) det.open = true;
        input("d-repopass")?.focus();
        setStatus(status, "Sudah ada repository di alamat ini dan password repository salah. Isi password repository yang lama.", "err");
      } else setStatus(status, errorMessage(err), "err");
      return null;
    }
  };

  return {
    setKind,
    kind: () => kind,
    collect,
    tested: () => lastCheck,
    onTested: (cb) => listeners.push(cb),
    showCheck,
    save,
  };
}
