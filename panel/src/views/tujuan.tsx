import type { FC } from "hono/jsx";
import type { Destination, Overview } from "../types";
import { fmtBytes, fmtDateTime } from "../format";
import { AppLayout, CheckItem, Icon, PageHead, Pill, type PageCtx } from "./ui";

const str = (v: unknown) => (typeof v === "string" ? v : typeof v === "number" ? String(v) : "");

export function destDetail(d: Destination): string {
  const c = d.config;
  switch (d.type) {
    case "s3":
      return [str(c.bucket) + (str(c.prefix) ? `/${str(c.prefix)}` : ""), str(c.region) || str(c.endpoint)].filter(Boolean).join(" · ");
    case "sftp":
      return `${str(c.user)}@${str(c.host)}${str(c.port) && str(c.port) !== "22" ? `:${str(c.port)}` : ""}:${str(c.path)}`;
    case "ftp":
      return `${c.tls ? "ftps" : "ftp"}://${str(c.host)}${str(c.path)}`;
    case "rest":
      return str(c.url);
    case "local":
      return str(c.path);
    case "gdrive":
      return [str(c.path), str(c.teamDrive) ? "shared drive" : ""].filter(Boolean).join(" · ");
  }
  return d.repository;
}

const TYPE_LABEL: Record<string, string> = { s3: "S3", sftp: "SFTP", ftp: "FTP", rest: "rest-server", local: "Folder lokal", gdrive: "Google Drive" };

const DestCard: FC<{ d: Destination; ctx: PageCtx; jobNames: Map<string, string> }> = ({ d, ctx, jobNames }) => {
  const ch = d.check;
  const lock = ch?.objectLock;
  const pill = !ch ? (
    <Pill tone="muted">Belum dicek</Pill>
  ) : !ch.ok ? (
    <Pill tone="danger" large>
      Gagal terhubung
    </Pill>
  ) : ch.immutable ? (
    <Pill tone="ok" large>
      <Icon name="lock" size={14} stroke={2.2} />
      Tahan ransomware
    </Pill>
  ) : (
    <Pill tone="warn" large>
      Bisa dihapus dari VM ini
    </Pill>
  );

  let protTitle = "Perlindungan";
  let protValue = "Tidak ada";
  let protNote = "Backup bisa dihapus dari VM ini";
  const r2 = d.type === "s3" && (d.config.provider === "r2" || String(d.config.endpoint ?? "").includes(".r2.cloudflarestorage.com"));
  if (r2) {
    protTitle = "Bucket lock R2";
    protValue = !ch ? "Belum diuji" : ch.canDelete ? "Tidak aktif" : "Aktif";
    protNote = !ch || ch.canDelete ? "Settings → Bucket lock rules" : "Objek tidak bisa dihapus";
  } else if (d.type === "s3") {
    protTitle = "Object Lock";
    protValue = lock?.enabled ? `Aktif · ${lock.days} hari` : "Tidak aktif";
    protNote = lock?.enabled ? `Mode ${lock.mode.toLowerCase()}` : "Bucket tanpa kunci";
  } else if (d.type === "rest") {
    protTitle = "Append-only";
    protValue = ch?.appendOnly ? "Aktif" : "Tidak aktif";
    protNote = ch?.appendOnly ? "VM ini tidak bisa menghapus" : "Jalankan rest-server dengan --append-only";
  }
  const used = d.usedBy.map((id) => jobNames.get(id) ?? id);

  return (
    <section aria-labelledby={`d-${d.id}`} class="card stack-lg" data-dest-id={d.id}>
      <div class="row-between">
        <div>
          <h2 id={`d-${d.id}`} class="protection-title">
            {d.name}
          </h2>
          <div class="page-sub mono">
            {TYPE_LABEL[d.type] ?? d.type} · {destDetail(d)}
          </div>
        </div>
        {pill}
      </div>
      <div class="grid-tiles">
        <div class="tile">
          <div class="tile-label">{protTitle}</div>
          <div class="tile-value">{protValue}</div>
          <div class="tile-note">{protNote}</div>
        </div>
        <div class="tile">
          <div class="tile-label">Terpakai</div>
          <div class="tile-value">{d.stats ? fmtBytes(d.stats.bytes) : "–"}</div>
          <div class="tile-note">{d.stats ? `${d.stats.snapshots} snapshot restic` : "Belum ada data"}</div>
        </div>
        <div class="tile">
          <div class="tile-label">Dipakai oleh</div>
          <div class="tile-value">{d.usedBy.length} jadwal</div>
          <div class="tile-note wrap-any">{used.length ? used.join(", ") : "Belum dipakai jadwal mana pun"}</div>
        </div>
        <div class="tile">
          <div class="tile-label">Cek terakhir</div>
          <div class="tile-value">{ch ? fmtDateTime(ch.at, ctx.tz, ctx.now) : "Belum pernah"}</div>
          <div class={`tile-note${ch && !ch.ok ? " text-danger" : ""}`}>{ch ? (ch.ok ? "Terhubung" : "Gagal terhubung") : "Tekan Cek ulang sekarang"}</div>
        </div>
      </div>
      {ch ? (
        <div class="split">
          <div class="col-half">
            <h3>Hasil cek hak kredensial</h3>
            <ul class="checklist mt-12">
              <CheckItem state={ch.canWrite ? "ok" : "bad"}>Bisa menulis ke storage</CheckItem>
              <CheckItem state={ch.canRead ? "ok" : "bad"}>Bisa membaca untuk restore</CheckItem>
              <CheckItem state={ch.canDelete ? "warn" : "ok"}>
                {ch.canDelete ? (
                  "Bisa menghapus backup"
                ) : (
                  <>
                    <strong>Tidak</strong> bisa menghapus backup
                  </>
                )}
              </CheckItem>
              {r2 ? (
                <CheckItem state={ch.canDelete ? "warn" : "ok"}>{ch.canDelete ? "Bucket lock R2 tidak aktif" : "Bucket lock R2 aktif"}</CheckItem>
              ) : d.type === "s3" ? (
                <CheckItem state={lock?.enabled ? "ok" : "warn"}>{lock?.enabled ? `Object Lock aktif, retention ${lock.days} hari` : "Object Lock tidak aktif"}</CheckItem>
              ) : d.type === "rest" ? (
                <CheckItem state={ch.appendOnly ? "ok" : "warn"}>{ch.appendOnly ? "Mode append-only aktif" : "Mode append-only tidak aktif"}</CheckItem>
              ) : null}
            </ul>
          </div>
          <div class="col-half stack-sm">
            {ch.error ? (
              <div class="form-error" role="alert">
                {ch.error}
              </div>
            ) : null}
            <div class="note">
              {ch.immutable
                ? `Penyerang yang menguasai VM ini tidak bisa menghapus atau mengubah backup di sini${lock?.enabled ? ` sampai masa kunci ${lock.days} hari habis` : ""}. Karena itu, kredensial di VM ini sengaja dibuat tanpa izin hapus.`
                : ch.canDelete
                  ? d.type === "gdrive"
                    ? "Token Google Drive selalu bisa menghapus backup. Kalau VM ini diambil alih, backup di sini ikut bisa dihapus. Pakai sebagai salinan kedua, dengan tujuan utama yang tahan ransomware."
                    : r2
                    ? "Token R2 selalu bisa menghapus backup. Kalau VM ini diambil alih, backup di sini ikut bisa dihapus. Aktifkan bucket lock di bucket ini (Settings → Bucket lock rules), lalu uji ulang."
                    : "Kredensial ini bisa menghapus backup. Kalau VM ini diambil alih, backup di sini ikut bisa dihapus. Buat key tanpa izin hapus, atau aktifkan Object Lock, lalu ganti kredensial."
                  : "Kredensial tidak bisa menghapus, tetapi storage ini belum terbukti tahan ransomware."}
            </div>
            {ch.messages.map((m) => (
              <div class="small muted">{m}</div>
            ))}
          </div>
        </div>
      ) : null}
      <div class="actions">
        <button type="button" class="btn" data-check={d.id}>
          Cek ulang sekarang
        </button>
        <a class="btn" href={`/tujuan/${encodeURIComponent(d.id)}/ubah`}>
          Ganti kredensial
        </a>
        <button type="button" class="btn" data-verify={d.id}>
          Verifikasi data
        </button>
        <button type="button" class="btn" data-restore-test={d.id}>
          Uji restore
        </button>
        <button type="button" class="btn btn-danger" data-delete={d.id} data-name={d.name} disabled={d.usedBy.length > 0} aria-describedby={d.usedBy.length ? `del-h-${d.id}` : undefined}>
          Hapus
        </button>
        {d.usedBy.length ? (
          <span class="hint" id={`del-h-${d.id}`}>
            Hapus dulu jadwal yang memakai tujuan ini.
          </span>
        ) : null}
      </div>
      <div class="stack-sm" data-task-box hidden></div>
    </section>
  );
};

export const TujuanPage: FC<{ ctx: PageCtx; destinations: Destination[]; overview: Overview | null; jobNames: Map<string, string> }> = ({ ctx, destinations, overview, jobNames }) => (
  <AppLayout title="Tujuan backup" ctx={ctx} active="tujuan" script="tujuan" head={
<PageHead title="Tujuan backup" sub="Tempat backup disimpan, di luar VM ini.">
      <a href="/tujuan/baru" class="btn btn-primary">
        + Tambah tujuan
      </a>
    </PageHead>
}>
    <div class="status-line" id="tujuan-status" role="status" aria-live="polite"></div>
    {destinations.length === 0 ? (
      <section class="card stack-md">
        <h2>Belum ada tujuan</h2>
        <p class="small muted">Tambahkan tempat penyimpanan di luar VM ini, misalnya bucket S3 dengan Object Lock.</p>
        <div>
          <a href="/tujuan/baru" class="btn btn-primary">
            Tambah tujuan
          </a>
        </div>
      </section>
    ) : (
      destinations.map((d) => <DestCard d={d} ctx={ctx} jobNames={jobNames} />)
    )}

    {overview ? (
      <section aria-labelledby="r32110" class="card stack">
        <div class="row-between baseline">
          <h2 id="r32110">Seberapa aman backup Anda: 3-2-1-1-0</h2>
          <span class="rule-score">
            {overview.rule32110.score} dari {overview.rule32110.max}
          </span>
        </div>
        <p class="small muted">Aturan praktis untuk backup yang bisa diandalkan: 3 salinan data, di 2 jenis media, 1 salinan di luar lokasi, 1 salinan yang tidak bisa dihapus (immutable), dan 0 error saat backup diverifikasi dan diuji restore.</p>
        <ul class="rule-list">
          {overview.rule32110.items.map((it) => (
            <li>
              <Icon name={it.ok ? "check" : "x"} size={18} stroke={2.4} color={it.ok ? "#067647" : "#B42318"} />
              <span>
                <strong>{it.label}</strong>
                <span class="sr-only">{it.ok ? " (terpenuhi)" : " (belum terpenuhi)"}</span> · <span class="muted">{it.detail}</span>
              </span>
            </li>
          ))}
        </ul>
        {overview.rule32110.items.some((i) => i.key === "copies" && !i.ok) ? (
          <div class="note">
            Untuk 3 salinan, tambah tujuan kedua lalu pilih sebagai "Salinan ke tujuan kedua" di jadwal. Salinan dibuat dengan restic copy setelah backup utama berhasil.
          </div>
        ) : null}
      </section>
    ) : null}
  </AppLayout>
);
