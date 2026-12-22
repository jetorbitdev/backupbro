import type { FC } from "hono/jsx";
import { enginePath, type Runtime } from "../runtime";
import { CheckItem, Icon, Soon } from "./ui";

// ---------- destination: step 1 (type) ----------

const DestChoice: FC<{ kind: string; title: string; desc: string; meta?: string; metaOk?: boolean; pressed?: boolean; small?: boolean; disabled?: boolean }> = (p) => (
  <button type="button" class={`choice${p.small ? " sm" : ""}`} data-kind={p.kind} aria-pressed={p.pressed ? "true" : "false"} disabled={p.disabled}>
    <span class="choice-head">
      <span class="choice-title">
        {p.title}
        {p.disabled ? <Soon /> : null}
      </span>
      <span class="choice-tick">
        <Icon name="check" size={12} color="#FFFFFF" stroke={3} />
      </span>
    </span>
    <span class="choice-desc">{p.desc}</span>
    {p.meta ? <span class={`choice-meta${p.metaOk ? " ok" : ""}`}>{p.meta}</span> : null}
  </button>
);

export const DestTypePicker: FC = () => (
  <div class="stack-lg" id="dest-type-picker">
    <section aria-labelledby="g-tahan">
      <div class="group-head ok">
        <Icon name="lock" size={16} color="#067647" stroke={2.2} />
        <h2 id="g-tahan">Tahan ransomware · disarankan</h2>
      </div>
      <div class="choice-grid mt-12">
        <DestChoice kind="s3-lock" title="S3 dengan Object Lock" desc="Backblaze B2, Wasabi, AWS S3, Cloudflare R2 (bucket lock), atau S3-compatible lain yang mendukung Object Lock." meta="Panduan tersedia per provider" metaOk pressed />
        <DestChoice kind="rest" title="Server sendiri (append-only)" desc="VPS kedua milik Anda yang menjalankan rest-server dengan mode append-only." meta="Butuh satu server tambahan" />
      </div>
    </section>
    <section aria-labelledby="g-biasa">
      <div class="group-head warn">
        <Icon name="warn" size={16} color="#B54708" stroke={2.2} />
        <h2 id="g-biasa">Tidak tahan ransomware</h2>
      </div>
      <p class="small muted mt-4">Bisa dipakai, tapi penyerang yang menguasai VM ini juga bisa menghapus backup di sini.</p>
      <div class="choice-grid sm mt-12">
        <DestChoice small kind="s3" title="S3 tanpa Object Lock" desc="Bucket S3 biasa" />
        <DestChoice small kind="sftp" title="SFTP" desc="Server lain via SSH" />
        <DestChoice small kind="ftp" title="FTP / FTPS" desc="Hosting atau storage box dengan FTP" />
        <DestChoice small kind="local" title="Folder lokal" desc="Disk lain di VM ini. Cocok untuk salinan kedua" />
        <DestChoice small kind="gdrive" title="Google Drive" desc="Login dengan akun Google. Cocok untuk salinan kedua" />
        <DestChoice small kind="onedrive" title="OneDrive" desc="Login di browser laptop, lalu tempel kodenya di sini" disabled />
      </div>
    </section>
  </div>
);

export const TestPreviewAside: FC = () => (
  <aside aria-labelledby="cek" class="card split-side stack-md">
    <h2 id="cek">Yang akan diuji di langkah 2</h2>
    <p class="small muted">Setelah Anda memasukkan kredensial, BackupBro menguji keempat hal ini sebelum backup pertama berjalan. Hasilnya muncul di langkah 2.</p>
    <ul class="checklist">
      <CheckItem state="pending">Bisa menulis ke storage</CheckItem>
      <CheckItem state="pending">Bisa membaca untuk restore</CheckItem>
      <CheckItem state="pending">
        <strong>Tidak</strong> bisa menghapus backup
      </CheckItem>
      <CheckItem state="pending">Object Lock atau bucket lock aktif, beserta masa retensinya</CheckItem>
    </ul>
    <div class="note">Kalau kredensial bisa menghapus, BackupBro menampilkan peringatan dan cara membuat key tanpa izin hapus.</div>
  </aside>
);

// ---------- destination: step 2 (connect & test) ----------

const Inp: FC<{ id: string; label: string; name: string; type?: string; hint?: string; placeholder?: string; value?: string; autocomplete?: string; mono?: boolean; secret?: boolean }> = (p) => (
  <div class="field">
    <label for={p.id}>{p.label}</label>
    <input
      class={`input${p.mono ? " mono" : ""}`}
      id={p.id}
      name={p.name}
      type={p.type ?? "text"}
      placeholder={p.placeholder}
      value={p.value}
      autocomplete={p.autocomplete ?? (p.secret ? "new-password" : "off")}
      spellcheck={false}
      data-secret={p.secret ? "1" : undefined}
      aria-describedby={p.hint ? `${p.id}-h` : undefined}
    />
    {p.hint ? (
      <div class="hint" id={`${p.id}-h`}>
        {p.hint}
      </div>
    ) : null}
  </div>
);

const CF_TOKEN_URL =
  "https://dash.cloudflare.com/?to=/:account/api-tokens&permissionGroupKeys=" +
  encodeURIComponent(JSON.stringify([{ key: "workers_r2", type: "edit" }, { key: "account_api_tokens", type: "edit" }])) +
  "&name=" +
  encodeURIComponent("BackupBro setup");

/** One-time Cloudflare token → bucket, bucket lock and a bucket-scoped key (R2 only). */
const CloudflareConnect: FC = () => (
  <section class="card-inset stack-md" id="cf-connect" aria-labelledby="cf-h" hidden>
    <div class="stack-sm">
      <h3 id="cf-h">
        Hubungkan otomatis dengan Cloudflare
      </h3>
      <p class="small muted">BackupBro membuat bucket, memasang bucket lock, dan membuat key yang hanya bisa mengakses bucket itu. Token setup hanya dipakai saat ini dan tidak disimpan.</p>
    </div>
    <ol class="small steps-list">
      <li>
        Buka{" "}
        <a id="cf-token-link" href={CF_TOKEN_URL} target="_blank" rel="noopener noreferrer">
          halaman token Cloudflare
        </a>
        . Izin <strong>Workers R2 Storage: Edit</strong> dan <strong>Account API Tokens: Edit</strong> sudah tercentang; centang manual bila belum. Tekan Continue to summary, lalu Create Token.
      </li>
      <li>Salin token dan tempel di sini.</li>
    </ol>
    <div class="field">
      <label for="cf-token">Token setup Cloudflare</label>
      <input class="input mono" id="cf-token" type="password" autocomplete="off" spellcheck={false} />
    </div>
    <div class="field" id="cf-account-field" hidden>
      <label for="cf-account">Akun Cloudflare</label>
      <select class="select" id="cf-account"></select>
    </div>
    <div class="field" id="cf-account-id-field" hidden>
      <label for="cf-account-id">Account ID</label>
      <input class="input mono" id="cf-account-id" autocomplete="off" spellcheck={false} aria-describedby="cf-account-id-h" />
      <div class="hint" id="cf-account-id-h">
        Ada di URL dashboard Cloudflare, tepat setelah dash.cloudflare.com/.
      </div>
    </div>
    <div class="actions">
      <button type="button" class="btn" id="cf-inspect">
        Baca akun Cloudflare
      </button>
      <span class="status-line" id="cf-inspect-status" role="status" aria-live="polite"></span>
    </div>

    <div class="stack-md" id="cf-step2" hidden>
      <div class="grid-2">
        <div class="field">
          <label for="cf-bucket">Bucket</label>
          <select class="select" id="cf-bucket"></select>
        </div>
        <div class="field" id="cf-new-bucket-field">
          <label for="cf-new-bucket">Nama bucket baru</label>
          <input class="input mono" id="cf-new-bucket" autocomplete="off" spellcheck={false} aria-describedby="cf-new-bucket-h" />
          <div class="hint" id="cf-new-bucket-h">
            Huruf kecil, angka, dan tanda minus.
          </div>
        </div>
        <div class="field">
          <label for="cf-jur">Jurisdiksi data</label>
          <select class="select" id="cf-jur">
            <option value="">Otomatis (global)</option>
            <option value="eu">Uni Eropa</option>
          </select>
        </div>
        <div class="field" id="cf-location-field">
          <label for="cf-location">Lokasi bucket baru</label>
          <select class="select" id="cf-location">
            <option value="apac">Asia Pasifik</option>
            <option value="">Otomatis (dekat server ini)</option>
            <option value="oc">Oseania</option>
            <option value="weur">Eropa Barat</option>
            <option value="eeur">Eropa Timur</option>
            <option value="wnam">Amerika Utara bagian barat</option>
            <option value="enam">Amerika Utara bagian timur</option>
          </select>
        </div>
        <div class="field">
          <label for="cf-lock-days">Bucket lock (hari)</label>
          <input class="input" id="cf-lock-days" type="number" min="0" max="3650" value="30" aria-describedby="cf-lock-days-h" />
          <div class="hint" id="cf-lock-days-h">
            Selama masa ini backup tidak bisa dihapus siapa pun, termasuk Anda. 0 = tanpa bucket lock (tidak tahan ransomware).
          </div>
        </div>
      </div>
      <div class="actions">
        <button type="button" class="btn btn-primary" id="cf-setup">
          Siapkan R2
        </button>
        <span class="status-line" id="cf-setup-status" role="status" aria-live="polite"></span>
      </div>
    </div>
    <div id="cf-result" class="stack-sm" aria-live="polite"></div>
    <p class="small muted">Atau isi data koneksi secara manual di bawah.</p>
  </section>
);

/** Google Drive OAuth: login in a new tab, paste the address Google redirects to. */
const GoogleDriveConnect: FC = () => (
  <section class="card-inset stack-md" id="gd-connect" aria-labelledby="gd-h">
    <div class="row-between">
      <h3 id="gd-h">Akun Google</h3>
      <span class="dot-status dot-muted" id="gd-state" role="status" aria-live="polite">
        Belum terhubung
      </span>
    </div>
    <ol class="small steps-list">
      <li>
        Tekan <strong>Login dengan Google</strong>. Halaman login Google terbuka di tab baru.
      </li>
      <li>Pilih akun, lalu izinkan akses.</li>
      <li>
        Browser lalu membuka alamat <span class="mono">127.0.0.1:53682</span> yang gagal dimuat. Itu wajar. Salin seluruh alamat dari address bar dan tempel di bawah.
      </li>
    </ol>
    <div class="actions">
      <button type="button" class="btn btn-primary" id="gd-start">
        Login dengan Google
      </button>
      <span class="status-line" id="gd-start-status" role="status" aria-live="polite"></span>
    </div>
    <div class="stack-sm" id="gd-finish-box" hidden>
      <div class="field">
        <label for="gd-code">Alamat dari address bar</label>
        <input class="input mono" id="gd-code" autocomplete="off" spellcheck={false} placeholder="http://127.0.0.1:53682/?state=…&code=…" />
      </div>
      <div class="actions">
        <button type="button" class="btn" id="gd-finish">
          Selesaikan login
        </button>
        <a class="link-btn" id="gd-reopen" href="#" target="_blank" rel="noopener noreferrer">
          Buka lagi halaman login
        </a>
        <span class="status-line" id="gd-finish-status" role="status" aria-live="polite"></span>
      </div>
    </div>
    <details class="more" id="gd-own-client">
      <summary>Muncul "Access blocked" atau rate_limit_exceeded? Pakai client OAuth sendiri</summary>
      <div class="stack-md">
        <p class="xs muted">
          Tanpa client sendiri, login memakai client bawaan rclone yang dipakai bersama semua pengguna rclone. Google kadang membatasi login di client itu. Client milik Anda sendiri gratis dan tidak kena batas bersama itu.
        </p>
        <ol class="small steps-list">
          <li>
            Buka{" "}
            <a href="https://console.cloud.google.com/projectcreate" target="_blank" rel="noopener noreferrer">
              Google Cloud Console
            </a>{" "}
            dan buat project baru, misalnya "BackupBro".
          </li>
          <li>
            Aktifkan{" "}
            <a href="https://console.cloud.google.com/apis/library/drive.googleapis.com" target="_blank" rel="noopener noreferrer">
              Google Drive API
            </a>{" "}
            untuk project itu.
          </li>
          <li>
            Buka{" "}
            <a href="https://console.cloud.google.com/auth/overview" target="_blank" rel="noopener noreferrer">
              Google Auth Platform
            </a>
            , tekan Get started, isi nama aplikasi dan email Anda, pilih audience <strong>External</strong>.
          </li>
          <li>
            Di menu <strong>Audience</strong>, tekan <strong>Publish app</strong>. Selama masih Testing, Google mencabut token setelah 7 hari dan backup akan berhenti.
          </li>
          <li>
            Di menu <strong>Clients</strong>, buat client baru dengan jenis <strong>Desktop app</strong>, lalu salin Client ID dan Client secret ke sini.
          </li>
          <li>Tekan Login dengan Google lagi. Bila Google menampilkan peringatan aplikasi belum diverifikasi, pilih Advanced, lalu lanjutkan ke aplikasi Anda.</li>
        </ol>
        <div class="grid-2">
          <Inp id="g-client-id" name="clientId" label="Client ID" mono placeholder="….apps.googleusercontent.com" />
          <Inp id="g-client-secret" name="clientSecret" label="Client secret" type="password" secret />
        </div>
      </div>
    </details>
    <details class="more" id="gd-manual">
      <summary>Sudah punya token dari rclone</summary>
      <div class="stack-sm">
        <p class="xs muted">
          Di komputer yang punya browser dan rclone, jalankan perintah ini, login, lalu tempel JSON token yang muncul.
        </p>
        <pre class="code" id="gd-cmd">rclone authorize "drive" "eyJzY29wZSI6ImRyaXZlLmZpbGUifQ"</pre>
        <div class="field">
          <label for="gd-token">Token</label>
          <textarea class="textarea" id="gd-token" name="token" rows={3} data-secret="1" spellcheck={false} placeholder='{"access_token":"…","refresh_token":"…"}'></textarea>
        </div>
      </div>
    </details>
  </section>
);

export const DestConnect: FC<{ runtime: Runtime; standaloneEdit?: boolean }> = ({ runtime, standaloneEdit }) => (
  <div class="split" id="dest-connect">
    <section aria-labelledby="dc-h" class="card split-main stack">
      <h2 id="dc-h">Data koneksi</h2>
      <Inp id="d-name" name="name" label="Nama tujuan" hint="Nama yang tampil di panel, misalnya Backblaze B2." />

      <div class="stack" data-panel="s3" hidden>
        <div class="field">
          <label for="d-provider">Provider</label>
          <select class="select" id="d-provider" name="provider">
            <option value="b2">Backblaze B2</option>
            <option value="wasabi">Wasabi</option>
            <option value="aws">AWS S3</option>
            <option value="r2">Cloudflare R2</option>
            <option value="minio">MinIO</option>
            <option value="idrive">IDrive e2</option>
            <option value="other">S3-compatible lain</option>
          </select>
        </div>
        <div class="note" id="d-guide" aria-live="polite"></div>
        <CloudflareConnect />
        <div class="grid-2">
          <Inp id="d-region" name="region" label="Region" mono />
          <Inp id="d-endpoint" name="endpoint" label="Endpoint" mono hint="Tanpa https://" />
          <Inp id="d-bucket" name="bucket" label="Nama bucket" mono />
          <Inp id="d-prefix" name="prefix" label="Folder di bucket (opsional)" mono placeholder="contoh: vps-toko-01" />
          <Inp id="d-key" name="accessKeyId" label="Access key" mono secret />
          <Inp id="d-secret" name="secretAccessKey" label="Secret key" type="password" secret />
        </div>
      </div>

      <div class="stack" data-panel="sftp" hidden>
        <div class="grid-2">
          <Inp id="s-host" name="host" label="Host" mono placeholder="backup.example.com" />
          <Inp id="s-port" name="port" label="Port" type="number" value="22" />
          <Inp id="s-user" name="user" label="User" mono />
          <Inp id="s-path" name="path" label="Folder di server" mono placeholder="/home/backup/vps-toko-01" />
        </div>
        <Inp id="s-pass" name="password" label="Password (kosongkan bila memakai private key)" type="password" secret />
        <div class="field">
          <label for="s-key">Private key (PEM)</label>
          <textarea class="textarea" id="s-key" name="privateKey" rows={4} data-secret="1" spellcheck={false} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"></textarea>
        </div>
      </div>

      <div class="stack" data-panel="ftp" hidden>
        <div class="grid-2">
          <Inp id="f-host" name="host" label="Host" mono />
          <Inp id="f-port" name="port" label="Port" type="number" value="21" />
          <Inp id="f-user" name="user" label="User" mono />
          <Inp id="f-pass" name="password" label="Password" type="password" secret />
          <Inp id="f-path" name="path" label="Folder" mono placeholder="/backup" />
        </div>
        <label class="check center">
          <input type="checkbox" id="f-tls" name="tls" checked />
          <span>Pakai FTPS (TLS eksplisit)</span>
        </label>
      </div>

      <div class="stack" data-panel="rest" hidden>
        <div class="note">Jalankan rest-server di server kedua dengan opsi --append-only supaya VM ini tidak bisa menghapus backup.</div>
        <Inp id="r-url" name="url" label="URL rest-server" mono placeholder="https://backup.example.com:8000/toko" />
        <div class="grid-2">
          <Inp id="r-user" name="user" label="User" mono />
          <Inp id="r-pass" name="password" label="Password" type="password" secret />
        </div>
      </div>

      <div class="stack" data-panel="gdrive" hidden>
        <GoogleDriveConnect />
        <Inp id="g-path" name="path" label="Folder di Google Drive" mono placeholder="backupbro/vps-toko-01" hint="Dibuat otomatis bila belum ada. BackupBro hanya bisa melihat file yang dibuatnya sendiri di Drive Anda." />
        <details class="more">
          <summary>Opsi lanjutan</summary>
          <div class="stack-md">
            <div class="grid-2">
              <div class="field">
                <label for="g-team-drive">Shared drive (opsional)</label>
                <input class="input mono" id="g-team-drive" name="teamDrive" autocomplete="off" spellcheck={false} placeholder="https://drive.google.com/drive/folders/…" aria-describedby="g-team-drive-h" />
                <div class="hint" id="g-team-drive-h">
                  Untuk Google Workspace; kosongkan untuk My Drive. Buka{" "}
                  <a href="https://drive.google.com/drive/shared-drives" target="_blank" rel="noopener noreferrer">
                    daftar shared drive
                  </a>
                  , masuk ke drive yang dipilih, lalu tempel alamat dari address bar di sini.
                </div>
              </div>
              <div class="field">
                <label for="g-root">Folder induk (opsional)</label>
                <input class="input mono" id="g-root" name="rootFolderId" autocomplete="off" spellcheck={false} placeholder="https://drive.google.com/drive/folders/…" aria-describedby="g-root-h" />
                <div class="hint" id="g-root-h">
                  Kosongkan supaya folder dibuat di root Drive. Untuk memakai folder tertentu, buka foldernya di{" "}
                  <a href="https://drive.google.com/drive/my-drive" target="_blank" rel="noopener noreferrer">
                    Google Drive
                  </a>
                  , lalu tempel alamat dari address bar di sini. Folder itu harus dibuat lewat BackupBro atau rclone, karena BackupBro hanya bisa melihat file buatannya sendiri.
                </div>
              </div>
            </div>
          </div>
        </details>
      </div>

      <div class="stack" data-panel="local" hidden>
        <div class="note">Folder lokal ada di VM yang sama. Pakai hanya sebagai salinan kedua, bukan satu-satunya tujuan.</div>
        {runtime.hostRoot === "/" ? (
          <Inp id="l-path" name="path" label="Path folder" mono placeholder="/mnt/disk2/backup" hint="Path di server ini, sebaiknya di disk lain. Contoh: /mnt/disk2/backup." />
        ) : (
          <Inp
            id="l-path"
            name="path"
            label="Path di dalam container"
            mono
            placeholder={enginePath(runtime, "/mnt/disk2/backup")}
            hint={`Folder host terlihat di bawah ${runtime.hostRoot}. Contoh: ${enginePath(runtime, "/mnt/disk2/backup")}.`}
          />
        )}
      </div>

      {standaloneEdit ? null : (
        <details class="more" id="d-repopass-more">
          <summary>Password repository (opsional)</summary>
          <div class="stack-sm">
            <Inp id="d-repopass" name="repoPassword" label="Password repository restic" type="password" secret hint="Kosongkan supaya BackupBro membuat password acak yang mudah dibaca. Isi hanya kalau repository sudah ada di alamat ini." />
          </div>
        </details>
      )}

      <div class="actions">
        <button type="button" class="btn" id="d-test">
          Uji koneksi
        </button>
        <span class="status-line" id="d-test-status" role="status" aria-live="polite"></span>
      </div>
    </section>

    <aside aria-labelledby="dc-result-h" class="card split-side stack-md">
      <h2 id="dc-result-h">Hasil uji</h2>
      <ul class="checklist" id="d-checklist">
        <CheckItem state="pending">Bisa menulis ke storage</CheckItem>
        <CheckItem state="pending">Bisa membaca untuk restore</CheckItem>
        <CheckItem state="pending">
          <strong>Tidak</strong> bisa menghapus backup
        </CheckItem>
        <CheckItem state="pending">Object Lock atau append-only aktif</CheckItem>
      </ul>
      <div id="d-messages" class="stack-sm"></div>
      <div class="note">Uji koneksi tidak menyimpan apa pun. Tujuan baru disimpan setelah Anda menekan tombol simpan.</div>
    </aside>
  </div>
);

// ---------- job: sources ----------

export const JobSources: FC<{ runtime: Runtime; withTemplates: boolean }> = ({ runtime, withTemplates }) => (
  <div class="stack-lg" id="job-sources">
    {withTemplates ? (
      <section aria-labelledby="tpl-h" class="stack-md">
        <h2 id="tpl-h">Pilih template</h2>
        <p class="small muted">Template mengisi folder dan database untuk Anda. Semua bisa diubah setelahnya.</p>
        <div class="choice-grid md" id="tpl-grid"></div>
      </section>
    ) : null}

    <section aria-labelledby="src-h" class="card stack">
      <h2 id="src-h">Isi backup</h2>
      <div class="field">
        <label for="j-name">Nama jadwal</label>
        <input class="input" id="j-name" name="name" required />
      </div>
      <div id="discover-area" class="stack-md" hidden></div>
      <div class="field">
        <label for="j-paths">Folder di VPS</label>
        <textarea class="textarea" id="j-paths" rows={4} spellcheck={false} aria-describedby="j-paths-h" placeholder="/var/www/toko"></textarea>
        <div class="hint" id="j-paths-h">
          Satu path per baris, path asli di VPS (bukan di dalam container).
        </div>
      </div>
      <details class="more">
        <summary>Kecualikan file atau folder</summary>
        <div class="field">
          <label for="j-excludes">Pola yang dilewati</label>
          <textarea class="textarea" id="j-excludes" rows={3} spellcheck={false} aria-describedby="j-excludes-h" placeholder="*.log"></textarea>
          <div class="hint" id="j-excludes-h">
            Satu pola per baris, format restic --exclude.
          </div>
        </div>
      </details>
    </section>

    <section aria-labelledby="db-h" class="card stack">
      <div class="row-between">
        <h2 id="db-h">Database</h2>
        <button type="button" class="btn btn-sm" id="db-add">
          + Tambah database
        </button>
      </div>
      <p class="small muted">Database di-dump langsung ke backup tanpa file sementara di disk.</p>
      <div id="db-list" class="stack"></div>
    </section>

    <section aria-labelledby="rm-h" class="card stack">
      <div class="row-between">
        <h2 id="rm-h">Server lain lewat SSH</h2>
        <button type="button" class="btn btn-sm" id="rm-add">
          + Tambah server
        </button>
      </div>
      <p class="small muted">Tarik folder dari server lain. BackupBro login dengan SSH key lalu menyimpan foldernya sebagai arsip tar.</p>
      <div id="rm-list" class="stack"></div>
    </section>

    <section aria-labelledby="hook-h" class="card">
      <details class="more" id="hooks-details">
        <summary id="hook-h">Langkah sebelum dan sesudah backup</summary>
        <div class="stack">
          <p class="small muted">{runtime.kind === "native" ? "Perintah shell yang dijalankan di server ini sebagai root (sh -c)." : "Perintah shell yang dijalankan di container BackupBro (sh -c)."} Kosongkan bila tidak perlu.</p>
          <div class="field">
            <label for="j-before">Sebelum backup</label>
            <textarea class="textarea" id="j-before" rows={3} spellcheck={false}></textarea>
          </div>
          <div class="field">
            <label for="j-after">Sesudah backup</label>
            <textarea class="textarea" id="j-after" rows={3} spellcheck={false}></textarea>
          </div>
        </div>
      </details>
    </section>
  </div>
);

// ---------- job: schedule & retention ----------

export const JobSchedule: FC<{ withDestination: boolean; withEnabled?: boolean }> = ({ withDestination, withEnabled }) => (
  <section aria-labelledby="sch-h" class="card stack" id="job-schedule">
    <h2 id="sch-h">Jadwal &amp; penyimpanan</h2>
    <div class="grid-2">
      <div class="field">
        <label for="j-freq">Seberapa sering</label>
        <select class="select" id="j-freq">
          <option value="hourly">Setiap jam</option>
          <option value="6h">Setiap 6 jam</option>
          <option value="12h">Setiap 12 jam</option>
          <option value="daily">Setiap hari</option>
          <option value="weekly">Setiap minggu</option>
          <option value="custom">Kustom (cron)</option>
        </select>
      </div>
      <div class="field" data-freq="daily weekly">
        <label for="j-time">Jam</label>
        <input class="input" id="j-time" type="time" value="02:00" step={60} />
      </div>
      <div class="field" data-freq="weekly" hidden>
        <label for="j-dow">Hari</label>
        <select class="select" id="j-dow">
          <option value="0">Minggu</option>
          <option value="1">Senin</option>
          <option value="2">Selasa</option>
          <option value="3">Rabu</option>
          <option value="4">Kamis</option>
          <option value="5">Jumat</option>
          <option value="6">Sabtu</option>
        </select>
      </div>
      <div class="field" data-freq="custom" hidden>
        <label for="j-cron">Ekspresi cron</label>
        <input class="input mono" id="j-cron" placeholder="0 2 * * *" aria-describedby="j-cron-h" spellcheck={false} />
        <div class="hint" id="j-cron-h">
          Menit, jam, tanggal, bulan, hari. Zona waktu mengikuti pengaturan di halaman Lanjutan.
        </div>
      </div>
    </div>
    <div class="grid-2">
      <div class="field">
        <label for="j-ret">Simpan titik pemulihan</label>
        <select class="select" id="j-ret">
          <option value="d7">7 hari terakhir</option>
          <option value="d14">14 hari terakhir</option>
          <option value="d30">30 hari terakhir</option>
          <option value="w8">8 minggu terakhir</option>
          <option value="d30m12">30 hari + 12 bulan</option>
          <option value="last10">10 backup terakhir</option>
          <option value="custom">Atur sendiri</option>
        </select>
      </div>
    </div>
    <div class="grid-2" id="j-ret-custom" hidden>
      <div class="field">
        <label for="j-keep-last">Backup terakhir</label>
        <input class="input" id="j-keep-last" type="number" min={0} value="0" />
      </div>
      <div class="field">
        <label for="j-keep-hourly">Per jam</label>
        <input class="input" id="j-keep-hourly" type="number" min={0} value="0" />
      </div>
      <div class="field">
        <label for="j-keep-daily">Harian</label>
        <input class="input" id="j-keep-daily" type="number" min={0} value="0" />
      </div>
      <div class="field">
        <label for="j-keep-weekly">Mingguan</label>
        <input class="input" id="j-keep-weekly" type="number" min={0} value="0" />
      </div>
      <div class="field">
        <label for="j-keep-monthly">Bulanan</label>
        <input class="input" id="j-keep-monthly" type="number" min={0} value="0" />
      </div>
    </div>
    <p class="small muted">Titik pemulihan yang lebih tua dari aturan ini dibersihkan otomatis. Pada tujuan dengan Object Lock, pembersihan menunggu masa kunci habis.</p>

    {withDestination ? (
      <div class="field">
        <label for="j-dest">Tujuan utama</label>
        <select class="select" id="j-dest"></select>
      </div>
    ) : null}
    <fieldset>
      <legend>Salinan ke tujuan kedua (3-2-1)</legend>
      <div id="j-copies" class="stack-sm"></div>
      <p class="hint" id="j-copies-empty" hidden>
        Belum ada tujuan lain. Tambahkan nanti di halaman Tujuan backup supaya backup punya salinan kedua.
      </p>
    </fieldset>
    {withEnabled ? (
      <label class="check center">
        <input type="checkbox" id="j-enabled" checked />
        <span>Jadwal aktif</span>
      </label>
    ) : null}
  </section>
);
