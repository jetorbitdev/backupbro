import type { FC } from "hono/jsx";
import type { Job } from "../types";
import { restoreFolderName } from "../format";
import { AppLayout, Icon, PageHead, Steps, TopLayout, type PageCtx } from "./ui";

export const PulihkanPage: FC<{ ctx: PageCtx; jobs: Job[]; selected: string }> = ({ ctx, jobs, selected }) => {
  const folder = `/root/${restoreFolderName(ctx.now, ctx.tz)}`;
  return (
    <AppLayout title="Titik pemulihan" ctx={ctx} active="pulihkan" script="pulihkan" data={{ jobs: jobs.map((j) => ({ id: j.id, name: j.name, destinationId: j.destinationId })), selected, folder }} head={
<PageHead title="Titik pemulihan" sub="Pilih waktu, lalu pilih file, folder, atau database yang ingin dikembalikan.">
        <div class="field col-1">
          <label for="job">Jadwal backup</label>
          <select class="select" id="job" disabled={jobs.length === 0}>
            {jobs.length === 0 ? <option value="">Belum ada jadwal</option> : null}
            {jobs.map((j) => (
              <option value={j.id} selected={j.id === selected}>
                {j.name}
              </option>
            ))}
          </select>
        </div>
      </PageHead>
}>

      {jobs.length === 0 ? (
        <section class="card">
          <p class="small muted">
            Belum ada jadwal backup, jadi belum ada titik pemulihan. <a href="/wizard">Mulai setup</a> atau pulihkan dari <a href="/pulihkan-vm">Recovery Kit</a>.
          </p>
        </section>
      ) : (
        <div class="row">
          <section aria-labelledby="daftar" class="card card-sm col-half">
            <div class="row-between">
              <h2 id="daftar">Waktu backup</h2>
              <div class="small muted" id="points-total"></div>
            </div>
            <div class="table-wrap">
              <table class="table table-min-380">
                <thead>
                  <tr>
                    <th scope="col">Waktu</th>
                    <th scope="col" class="num">
                      Data baru
                    </th>
                    <th scope="col">Keterangan</th>
                  </tr>
                </thead>
                <tbody id="points-body">
                  <tr>
                    <td colspan={3} class="muted">
                      Memuat titik pemulihan…
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
            <button type="button" class="link-btn" id="points-more" hidden>
              Tampilkan lebih banyak
            </button>
          </section>

          <section aria-labelledby="isi-titik" class="card card-sm col-half stack" id="point-panel">
            <div class="card-head">
              <h2 id="isi-titik">Isi titik pemulihan</h2>
              <div class="xs muted" id="point-sub">
                Pilih waktu backup di sebelah kiri.
              </div>
            </div>
            <div class="field" id="search-field" hidden>
              <label for="cari">Cari file atau folder</label>
              <input class="input" id="cari" type="search" placeholder="contoh: logo.png" autocomplete="off" />
            </div>
            <div id="search-results" class="stack-sm" hidden></div>
            <fieldset id="db-fieldset" hidden>
              <legend>Database</legend>
              <div class="tree" id="db-tree"></div>
            </fieldset>
            <fieldset id="file-fieldset" hidden>
              <legend>File</legend>
              <div class="tree" id="file-tree"></div>
            </fieldset>
            <div class="note" id="selection-summary" hidden></div>
            <fieldset id="target-fieldset" hidden>
              <legend>Pulihkan ke</legend>
              <label class="check center">
                <input type="radio" name="target" value="original" />
                Lokasi asli (menimpa data sekarang)
              </label>
              <label class="check center">
                <input type="radio" name="target" value="new" checked />
                <span id="target-new-label">
                  Lokasi baru untuk dicek dulu
                </span>
              </label>
              <div class="field" id="newpath-field">
                <label for="newpath">Folder tujuan untuk file</label>
                <input class="input mono" id="newpath" value={folder} spellcheck={false} />
              </div>
            </fieldset>
            <div class="actions" id="restore-actions" hidden>
              <button type="button" class="btn btn-primary" id="restore-btn" disabled>
                Pulihkan yang dipilih
              </button>
            </div>
            <div id="restore-task" class="stack-sm" hidden></div>
          </section>
        </div>
      )}

      <section aria-labelledby="vmbaru" class="card row">
        <div class="icon-box">
          <Icon name="monitor" size={22} color="#344054" />
        </div>
        <div class="protection-body">
          <h2 id="vmbaru">VM terkena ransomware atau tidak bisa diakses?</h2>
          <p class="small muted mt-4">Buat VM baru, pasang BackupBro, lalu pilih "Pulihkan dari backup yang sudah ada" dan tempel isi Recovery Kit. Semua titik pemulihan di atas bisa dibuka dari sana.</p>
        </div>
        <a href="/pulihkan-vm" class="strong">
          Lihat alurnya
        </a>
      </section>
    </AppLayout>
  );
};

export const PulihkanVMPage: FC<{ ctx: PageCtx; fromSetup: boolean }> = ({ ctx, fromSetup }) => (
  <TopLayout title="Pulihkan dari backup" ctx={ctx} sub="Pulihkan dari backup" script="pulihkanvm" exit={{ href: fromSetup ? "/mulai" : "/", label: fromSetup ? "Kembali ke awal" : "Ke Beranda" }}>
    <Steps labels={["Recovery Kit", "Pilih titik pemulihan", "Pulihkan"]} current={0} id="vm-steps" />

    <section data-step="0" class="stack-lg">
      <div>
        <h1 tabindex={-1}>Tempel isi Recovery Kit</h1>
        <p class="lead">Buka file Recovery Kit yang Anda simpan saat setup, lalu salin seluruh isinya ke sini. BackupBro membaca alamat dan password backup dari teks itu.</p>
      </div>
      <div class="split">
        <section aria-labelledby="kit" class="card split-main stack">
          <h2 id="kit">Recovery Kit</h2>
          <div class="field">
            <label for="kit-text">Isi Recovery Kit</label>
            <textarea class="textarea" id="kit-text" rows={8} spellcheck={false} placeholder={"BACKUPBRO RECOVERY KIT\nAlamat backup: …\nPassword backup: …"}></textarea>
            <div class="hint row-tight">
              <span>Punya file .txt?</span>
              <button type="button" class="link-btn" id="kit-upload">
                Unggah file
              </button>
              <input type="file" id="kit-file" accept=".txt,text/plain" hidden />
              <span>Untuk PDF, buka file itu lalu salin teksnya.</span>
            </div>
          </div>
          <div class="status-line" id="parse-status" role="status" aria-live="polite"></div>
          <div class="banner banner-warn" id="secrets-note" hidden>
            <div class="banner-text" id="secrets-note-text"></div>
          </div>
          <div class="grid-2" id="secret-fields"></div>
          <div class="actions">
            <button type="button" class="btn btn-primary" id="open-btn" disabled>
              Buka backup
            </button>
          </div>
        </section>

        <aside aria-labelledby="terbaca" class="card split-side stack-md">
          <h2 id="terbaca">Terbaca dari Recovery Kit</h2>
          <dl class="kv-stack">
            <div>
              <dt>Storage</dt>
              <dd id="kit-storage">–</dd>
            </div>
            <div>
              <dt>Dibuat dari</dt>
              <dd id="kit-from">–</dd>
            </div>
          </dl>
          <div id="open-result" class="stack-sm" role="status"></div>
          <p class="small muted" id="open-placeholder">
            Daftar jadwal dan titik pemulihan muncul di sini setelah Anda menekan Buka backup.
          </p>
          <div class="note">
            <strong>Terkena ransomware?</strong> Di langkah berikutnya, pilih titik pemulihan dari sebelum serangan, bukan yang terbaru.
          </div>
        </aside>
      </div>
      <div class="footer-nav">
        <a href={fromSetup ? "/mulai" : "/"} class="btn">
          Kembali
        </a>
        <div class="row-tight">
          <span class="status-line" id="import-status" role="status" aria-live="polite"></span>
          <button type="button" class="btn btn-primary" id="import-btn" disabled>
            Lanjut: pilih titik pemulihan
          </button>
        </div>
      </div>
    </section>

    <section data-step="1" class="stack-lg" hidden>
      <div>
        <h1 tabindex={-1}>Pilih titik pemulihan</h1>
        <p class="lead">Jadwal dan pengaturannya sudah diimpor dalam keadaan nonaktif. Pilih jadwal lalu waktu backup yang ingin dikembalikan.</p>
      </div>
      <div class="split">
        <section class="card split-main stack" aria-labelledby="vm-points-h">
          <div class="row-between">
            <h2 id="vm-points-h">Waktu backup</h2>
            <div class="field col-1">
              <label for="vm-job">Jadwal</label>
              <select class="select" id="vm-job"></select>
            </div>
          </div>
          <div class="table-wrap">
            <table class="table table-min-380">
              <thead>
                <tr>
                  <th scope="col">Waktu</th>
                  <th scope="col" class="num">
                    Total
                  </th>
                  <th scope="col">Isi</th>
                </tr>
              </thead>
              <tbody id="vm-points"></tbody>
            </table>
          </div>
          <button type="button" class="link-btn" id="vm-more" hidden>
            Tampilkan lebih banyak
          </button>
        </section>
        <aside class="card split-side stack-md" aria-labelledby="vm-sel-h">
          <h2 id="vm-sel-h">Dipilih</h2>
          <p class="small muted" id="vm-selected">
            Belum ada titik pemulihan yang dipilih.
          </p>
          <div class="note">Semua jadwal yang diimpor tetap nonaktif sampai pemulihan selesai, supaya backup baru tidak menimpa titik pemulihan lama.</div>
        </aside>
      </div>
      <div class="footer-nav">
        <button type="button" class="btn" data-back>
          Kembali
        </button>
        <button type="button" class="btn btn-primary" id="vm-next" disabled>
          Lanjut: pulihkan
        </button>
      </div>
    </section>

    <section data-step="2" class="stack-lg" hidden>
      <div>
        <h1 tabindex={-1}>Pulihkan ke lokasi asli</h1>
        <p class="lead">File dikembalikan ke path aslinya di VM ini dan database diimpor ulang. Data yang sudah ada di path yang sama akan ditimpa.</p>
      </div>
      <section class="card stack" aria-labelledby="vm-sum-h">
        <h2 id="vm-sum-h">Yang akan dipulihkan</h2>
        <ul class="plain-list" id="vm-summary"></ul>
        <details class="more" id="vm-db-override" hidden>
          <summary>Database di VM baru memakai alamat atau password lain?</summary>
          <div class="stack" id="vm-db-fields"></div>
        </details>
        <div class="actions">
          <button type="button" class="btn btn-primary" id="vm-restore">
            Pulihkan sekarang
          </button>
        </div>
        <div id="vm-task" class="stack-sm" hidden></div>
        <div id="vm-done" class="banner banner-ok" hidden>
          <div class="banner-text">
            Pemulihan selesai. Periksa aplikasi Anda, lalu aktifkan lagi jadwal backup di halaman <a href="/jadwal">Jadwal backup</a>.
          </div>
          <a class="btn" href="/">
            Buka Beranda
          </a>
        </div>
      </section>
      <div class="footer-nav">
        <button type="button" class="btn" data-back>
          Kembali
        </button>
      </div>
    </section>
  </TopLayout>
);
