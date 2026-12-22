import type { FC } from "hono/jsx";
import { DestConnect, DestTypePicker, JobSchedule, JobSources, TestPreviewAside } from "./forms";
import { AppLayout, PageHead, Steps, TopLayout, type PageCtx } from "./ui";

const WIZ_STEPS = ["Tujuan backup", "Hubungkan & uji", "Apa yang dibackup", "Jadwal & notifikasi", "Recovery Kit"];

export const KitStep: FC = () => (
  <>
    <div>
      <h1 tabindex={-1}>Simpan Recovery Kit di luar VM ini</h1>
      <p class="lead">Recovery Kit berisi alamat dan password backup Anda. Kalau VM ini rusak atau terkena ransomware, hanya file ini yang bisa membuka backup. Tidak ada pihak lain yang bisa membantu tanpanya.</p>
    </div>
    <div class="split">
      <section aria-labelledby="isi-kit" class="card split-main stack">
        <h2 id="isi-kit">Isi Recovery Kit</h2>
        <div id="kit-pass-box" class="stack-sm" hidden>
          <p class="small muted">Recovery Kit sudah pernah dikonfirmasi, jadi panel meminta password admin dulu.</p>
          <div class="inline-input">
            <label class="sr-only" for="kit-pass">
              Password admin
            </label>
            <input class="input" id="kit-pass" type="password" autocomplete="current-password" placeholder="Password admin" />
            <button type="button" class="btn" id="kit-unlock">
              Buka
            </button>
          </div>
        </div>
        <dl class="kv" id="kit-dl" aria-busy="true">
          <div>
            <dt>Alamat backup</dt>
            <dd>
              <span class="mono" id="kit-repo">
                Memuat…
              </span>
            </dd>
          </div>
          <div>
            <dt>Jenis storage</dt>
            <dd id="kit-storage">–</dd>
          </div>
          <div>
            <dt>Password backup</dt>
            <dd>
              <span class="mono" id="kit-pw">
                –
              </span>
            </dd>
          </div>
          <div>
            <dt>Dibuat</dt>
            <dd id="kit-created">–</dd>
          </div>
          <div>
            <dt>Langkah restore</dt>
            <dd>Buat VM baru, pasang BackupBro, pilih "Pulihkan dari backup yang sudah ada", lalu tempel isi file ini.</dd>
          </div>
        </dl>
        <label class="check boxed">
          <input type="checkbox" id="kit-creds" />
          <span>
            <strong>Sertakan kredensial storage</strong> (<span id="kit-creds-what">key akses storage</span>)
            <br />
            <span class="small muted">Restore jadi lebih cepat, tapi siapa pun yang memegang file ini bisa masuk ke storage Anda. Tanpa kredensial, Anda membuat key baru di provider saat restore.</span>
          </span>
        </label>
        <div class="actions">
          <button type="button" class="btn btn-primary" id="kit-pdf">
            Unduh PDF
          </button>
          <button type="button" class="btn" id="kit-txt">
            Unduh teks (.txt)
          </button>
          <button type="button" class="btn" id="kit-email">
            Kirim ke email saya
          </button>
        </div>
        <div class="status-line" id="kit-status" role="status" aria-live="polite"></div>
        <p class="small muted">Kirim ke email menyimpan password backup di kotak masuk Anda. Pakai email pribadi yang dilindungi verifikasi dua langkah.</p>
      </section>

      <aside aria-labelledby="konfirmasi" class="card split-side stack-md">
        <h2 id="konfirmasi">Sebelum backup pertama</h2>
        <p class="small muted">Simpan di minimal satu tempat ini:</p>
        <ul class="plain-list">
          <li>Password manager (Bitwarden, 1Password)</li>
          <li>Laptop atau flashdisk Anda</li>
          <li>Email pribadi, bukan email di VM ini</li>
        </ul>
        <div class="ok-line" id="kit-saved" role="status" hidden>
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="#067647" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M5 12l5 5L20 7"></path>
          </svg>
          Recovery Kit sudah diunduh
        </div>
        <label class="check">
          <input type="checkbox" id="kit-confirm" />
          <span>Saya sudah menyimpan Recovery Kit di tempat selain VM ini</span>
        </label>
        <button type="button" class="btn btn-primary" id="kit-finish" disabled aria-describedby="kit-hint">
          Simpan dan jalankan backup pertama
        </button>
        <div id="kit-hint" class="hint">
          Unduh atau kirim Recovery Kit, lalu centang konfirmasi.
        </div>
      </aside>
    </div>
  </>
);

export interface WizardData {
  templates: unknown;
  discover: unknown;
  destinations: unknown;
  notifications: unknown;
  hostname: string;
}

export const WizardPage: FC<{ ctx: PageCtx; data: WizardData }> = ({ ctx, data }) => (
  <TopLayout title="Setup backup" ctx={ctx} sub="Setup backup" script="wizard" data={data} exit={{ href: "/", label: "Keluar dari wizard" }}>
    <Steps labels={WIZ_STEPS} current={0} id="wiz-steps" />

    <section data-step="0" class="stack-lg">
      <div>
        <h1 tabindex={-1}>Ke mana backup disimpan?</h1>
        <p class="lead">Pilih tempat di luar VM ini. Tujuan berlabel "Tahan ransomware" tidak bisa dihapus dari VM, jadi backup tetap aman meski VM diambil alih penyerang.</p>
      </div>
      <div class="split">
        <div class="split-main">
          <DestTypePicker />
        </div>
        <TestPreviewAside />
      </div>
      <div class="footer-nav">
        <a href="/mulai" class="btn">
          Kembali
        </a>
        <button type="button" class="btn btn-primary" data-next>
          Lanjut: hubungkan S3
        </button>
      </div>
    </section>

    <section data-step="1" class="stack-lg" hidden>
      <div>
        <h1 tabindex={-1}>Hubungkan dan uji tujuan</h1>
        <p class="lead">Masukkan data koneksi, lalu tekan Uji koneksi. BackupBro memastikan backup bisa ditulis dan dibaca, dan memeriksa apakah kredensial ini bisa menghapus.</p>
      </div>
      <DestConnect runtime={ctx.runtime} />
      <div class="footer-nav">
        <button type="button" class="btn" data-back>
          Kembali
        </button>
        <div class="row-tight">
          <span class="status-line" id="d-save-status" role="status" aria-live="polite"></span>
          <button type="button" class="btn btn-primary" id="d-save" disabled>
            Simpan tujuan dan lanjut
          </button>
        </div>
      </div>
    </section>

    <section data-step="2" class="stack-lg" hidden>
      <div>
        <h1 tabindex={-1}>Apa yang dibackup?</h1>
        <p class="lead">Pilih template yang paling mirip dengan isi VPS Anda. BackupBro sudah memindai server ini dan mengisi lokasi yang ditemukan.</p>
      </div>
      <JobSources runtime={ctx.runtime} withTemplates />
      <div class="footer-nav">
        <button type="button" class="btn" data-back>
          Kembali
        </button>
        <button type="button" class="btn btn-primary" id="src-next">
          Lanjut: jadwal
        </button>
      </div>
    </section>

    <section data-step="3" class="stack-lg" hidden>
      <div>
        <h1 tabindex={-1}>Kapan backup berjalan?</h1>
        <p class="lead">Pilih jadwal dan berapa lama titik pemulihan disimpan. Notifikasi membuat Anda tahu kalau backup gagal.</p>
      </div>
      <JobSchedule withDestination={false} />
      <section aria-labelledby="qn-h" class="card stack">
        <h2 id="qn-h">Notifikasi</h2>
        <p class="small muted">Opsional. Bisa diatur lagi nanti di halaman Notifikasi.</p>
        <details class="more" id="qn-tg">
          <summary>Telegram</summary>
          <div class="stack">
            <p class="small muted">Buat bot lewat @BotFather, kirim satu pesan ke bot itu, lalu isi token dan chat ID Anda.</p>
            <div class="grid-2">
              <div class="field">
                <label for="qn-tg-token">Token bot</label>
                <input class="input mono" id="qn-tg-token" type="password" autocomplete="off" spellcheck={false} />
              </div>
              <div class="field">
                <label for="qn-tg-chat">Chat ID</label>
                <input class="input mono" id="qn-tg-chat" inputmode="numeric" spellcheck={false} />
              </div>
            </div>
          </div>
        </details>
        <details class="more" id="qn-mail">
          <summary>Email</summary>
          <div class="grid-2">
            <div class="field">
              <label for="qn-smtp-host">Server SMTP</label>
              <input class="input mono" id="qn-smtp-host" placeholder="smtp.gmail.com" spellcheck={false} />
            </div>
            <div class="field">
              <label for="qn-smtp-port">Port</label>
              <input class="input" id="qn-smtp-port" type="number" value="587" />
            </div>
            <div class="field">
              <label for="qn-smtp-user">User SMTP</label>
              <input class="input" id="qn-smtp-user" autocomplete="off" spellcheck={false} />
            </div>
            <div class="field">
              <label for="qn-smtp-pass">Password SMTP</label>
              <input class="input" id="qn-smtp-pass" type="password" autocomplete="new-password" />
            </div>
            <div class="field">
              <label for="qn-mail-to">Kirim ke</label>
              <input class="input" id="qn-mail-to" type="email" spellcheck={false} />
            </div>
          </div>
        </details>
        <div class="field">
          <label for="qn-mode">Kirim</label>
          <select class="select" id="qn-mode">
            <option value="failures">Hanya saat gagal</option>
            <option value="all">Setiap backup</option>
          </select>
        </div>
      </section>
      <div class="footer-nav">
        <button type="button" class="btn" data-back>
          Kembali
        </button>
        <div class="row-tight">
          <span class="status-line" id="job-save-status" role="status" aria-live="polite"></span>
          <button type="button" class="btn btn-primary" id="job-save">
            Simpan jadwal dan lanjut
          </button>
        </div>
      </div>
    </section>

    <section data-step="4" class="stack-lg" hidden>
      <KitStep />
      <div class="footer-nav">
        <button type="button" class="btn" data-back>
          Kembali
        </button>
      </div>
    </section>
  </TopLayout>
);

/** /tujuan/baru: wizard steps 1–2 on their own. */
export const DestNewPage: FC<{ ctx: PageCtx; data: unknown }> = ({ ctx, data }) => (
  <TopLayout title="Tambah tujuan" ctx={ctx} sub="Tambah tujuan backup" script="destedit" data={data} exit={{ href: "/tujuan", label: "Batal" }}>
    <Steps labels={["Tujuan backup", "Hubungkan & uji"]} current={0} id="wiz-steps" />
    <section data-step="0" class="stack-lg">
      <div>
        <h1 tabindex={-1}>Ke mana salinan ini disimpan?</h1>
        <p class="lead">Tujuan kedua di provider atau jenis storage lain melengkapi aturan 3-2-1. Pilih yang tahan ransomware bila bisa.</p>
      </div>
      <div class="split">
        <div class="split-main">
          <DestTypePicker />
        </div>
        <TestPreviewAside />
      </div>
      <div class="footer-nav">
        <a href="/tujuan" class="btn">
          Batal
        </a>
        <button type="button" class="btn btn-primary" data-next>
          Lanjut: hubungkan S3
        </button>
      </div>
    </section>
    <section data-step="1" class="stack-lg" hidden>
      <div>
        <h1 tabindex={-1}>Hubungkan dan uji tujuan</h1>
        <p class="lead">Masukkan data koneksi, lalu tekan Uji koneksi.</p>
      </div>
      <DestConnect runtime={ctx.runtime} />
      <div class="footer-nav">
        <button type="button" class="btn" data-back>
          Kembali
        </button>
        <div class="row-tight">
          <span class="status-line" id="d-save-status" role="status" aria-live="polite"></span>
          <button type="button" class="btn btn-primary" id="d-save" disabled>
            Simpan tujuan
          </button>
        </div>
      </div>
    </section>
  </TopLayout>
);

/** /tujuan/:id/ubah: change credentials or connection data. */
export const DestEditPage: FC<{ ctx: PageCtx; data: { mode: "edit"; destination: { id: string; name: string } } }> = ({ ctx, data }) => (
  <AppLayout title={`Ubah ${data.destination.name}`} ctx={ctx} active="tujuan" script="destedit" data={data} head={
<PageHead title={`Ubah ${data.destination.name}`} sub="Ganti kredensial atau data koneksi. Rahasia yang dikosongkan tetap memakai nilai lama." />
}>
    <DestConnect runtime={ctx.runtime} standaloneEdit />
    <div class="footer-nav">
      <a href="/tujuan" class="btn">
        Batal
      </a>
      <div class="row-tight">
        <span class="status-line" id="d-save-status" role="status" aria-live="polite"></span>
        <button type="button" class="btn btn-primary" id="d-save" disabled>
          Simpan perubahan
        </button>
      </div>
    </div>
  </AppLayout>
);
