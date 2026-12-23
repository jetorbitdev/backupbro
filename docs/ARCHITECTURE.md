# Arsitektur BackupBro

BackupBro adalah dua proses kecil, dijalankan dalam satu container Docker atau sebagai service systemd `backupbro` tanpa Docker. Di mode tanpa Docker, `/data` menjadi `/opt/backupbro/data`, filesystem host dibaca langsung (`BB_HOST_ROOT=/`, bukan `/host`), dan `BB_RUNTIME=native` membuat panel menampilkan perintah dan path yang sesuai.

```
 browser ──SSH tunnel──▶ 127.0.0.1:8080
                         ┌──────────────────────────────┐
                         │ panel (Bun + Hono)           │  login, sesi, UI (SSR), CSRF,
                         │  /data/panel.db (bun:sqlite) │  proxy /api/* → engine
                         └──────────────┬───────────────┘
                                        │ HTTP lewat unix socket
                                        │ /data/run/engine.sock + X-Engine-Token
                         ┌──────────────▼───────────────┐
                         │ engine (Go, satu binary)     │  scheduler, antrean job, restic,
                         │  /data/engine.db (SQLite)    │  dump DB, cek tujuan, verifikasi,
                         │  /data/master.key            │  notifikasi, Recovery Kit
                         └──────────────┬───────────────┘
                                        │ exec
     restic · rclone (FTP, Google Drive) · ssh · mysqldump · pg_dump · mongodump · sqlite3
```

## Kenapa dibagi begini

- **Engine (Go)** memegang semua yang menyentuh data: konfigurasi backup, rahasia (terenkripsi AES-256-GCM dengan `/data/master.key`), jadwal, eksekusi restic. Satu binary statis tanpa cgo (`modernc.org/sqlite`), RAM idle sekitar 10–20 MB.
- **Panel (Bun + Hono)** hanya menyajikan UI dan autentikasi. Tidak menyimpan rahasia backup. Dikompilasi jadi satu binary (`bun build --compile`). Halaman dirender di server (hono/jsx) dengan sedikit JavaScript per halaman, jadi browser tidak memuat framework besar.
- Engine tidak membuka port TCP. Hanya panel yang bisa bicara dengannya, lewat unix socket di volume `/data` plus token bersama di `/data/engine.token`.

## Hemat sumber daya (VPS 512 MB / 1 vCPU)

- Satu job berjalan dalam satu waktu (antrean FIFO). Restic dijalankan dengan `nice -n 19`, `ionice -c 3`, `GOMAXPROCS=1`, cache di `/data/cache`.
- Dump database dialirkan langsung ke restic (`restic backup --stdin-from-command`), tanpa file sementara di disk.
- Engine memakai `GOMEMLIMIT`, panel memakai mode SSR tanpa bundle klien besar.
- Batas upload/download opsional (`--limit-upload`, `--limit-download`).

## Model data

| Konsep | Arti |
|---|---|
| **Tujuan** (destination) | Satu repository restic: S3, SFTP/SSH, FTP dan Google Drive (lewat rclone), rest-server, atau folder lokal. Punya password repository sendiri. |
| **Jadwal** (job) | Apa yang dibackup (folder host, folder server lain lewat SSH, database), kapan (cron), disimpan berapa lama, ke tujuan utama + tujuan salinan. |
| **Run** | Satu eksekusi job. Menghasilkan satu atau lebih snapshot restic yang semuanya diberi tag `bb-run:<runId>`. |
| **Restore point** | Satu run yang berhasil, dilihat dari daftar snapshot di repository (dikelompokkan per tag `bb-run`). |

### Tag snapshot restic

Setiap snapshot yang dibuat BackupBro diberi tag:

- `bb` — dibuat oleh BackupBro
- `bb-job:<jobId>`
- `bb-run:<runId>`
- `bb-kind:files` | `bb-kind:remote` | `bb-kind:db` | `bb-kind:config`
- `bb-trigger:schedule` | `bb-trigger:manual`
- `bb-root:<HOST_ROOT>` (hanya snapshot file) — titik mount host saat backup, supaya VM pemulih yang memakai mount berbeda tetap bisa memetakan path

Path di dalam snapshot:

- File host: path asli di host, diawali `HOST_ROOT` (default `/host`). UI menampilkan tanpa prefix itu.
- File server lain lewat SSH: satu file tar `/remote/<nama>/<nama>.tar`.
- Database: `/db/<mysql|postgres|mongo|sqlite>/<nama>.<sql|dump|archive|sql>`.
- Konfigurasi BackupBro: `/backupbro/config.json` (tag `bb-kind:config`), ditulis setelah setiap run dan setiap perubahan konfigurasi. Dipakai saat memulihkan ke VM baru.

## 3-2-1-1-0

Engine menilai setiap jadwal terhadap aturan ini dan menampilkannya di Beranda:

| Aturan | Terpenuhi jika |
|---|---|
| **3** salinan | Data asli + minimal 2 salinan backup (tujuan utama + minimal 1 tujuan salinan). |
| **2** media | Tujuan-tujuannya berbeda jenis atau berbeda host/provider. |
| **1** offsite | Minimal satu tujuan bukan folder lokal di VM ini. |
| **1** immutable | Minimal satu tujuan lolos cek "tidak bisa menghapus" (S3 Object Lock / key tanpa izin hapus, bucket lock Cloudflare R2, rest-server append-only). |
| **0** error | `restic check` terakhir lolos, uji restore terakhir (≤ 35 hari) lolos, dan run terakhir tidak gagal. |

Salinan ke tujuan kedua memakai `restic copy` setelah backup utama berhasil, sehingga isi snapshot identik.

### Tujuan immutable dan lock restic

Cloudflare R2 tidak punya API Object Lock S3 dan token R2 selalu boleh menghapus. Perlindungannya berasal dari bucket lock rules, yang hanya terlihat dari hapus yang ditolak (`403 ObjectLockedByBucketPolicy`). Cek tujuan R2 karena itu melewati `GetObjectLockConfiguration` dan menilai immutable dari hasil hapus file uji. Provider `r2` ditebak dari endpoint `*.r2.cloudflarestorage.com` (juga untuk tujuan lama ber-provider `other`), memakai region `auto`, dan rclone provider `Cloudflare` untuk tujuan salinan.

Panel bisa menyiapkan R2 dari satu token setup Cloudflare (`/v1/cloudflare/r2/*`): engine membuat bucket, memasang aturan bucket lock berbasis umur untuk berkas repository restic (kecuali `locks/`), dan membuat token khusus bucket itu. Token setup tidak disimpan; pengguna diminta menghapusnya setelah selesai.

Key tanpa izin hapus (S3 Object Lock, atau bucket lock R2) membuat restic tidak bisa menghapus file lock-nya sendiri. Akibatnya:

- Backup tetap berhasil; log berisi peringatan `Remove(<lock/…>) failed`. Ini wajar.
- Engine tidak pernah menjalankan `forget`/`prune` di tujuan seperti ini. Retention dijalankan dari luar VM, dengan `restic forget --prune` di mesin lain yang key-nya boleh menghapus. Jangan memakai lifecycle rule yang menghapus objek berdasarkan umur: data restic dideduplikasi, jadi objek lama masih dipakai snapshot baru dan repository akan rusak.
- `restic check` dijalankan dengan `--no-lock`, karena lock eksklusif tidak akan pernah didapat. Aman karena antrean engine membuat semua operasi berjalan berurutan dan tidak ada prune dari VM ini.

### Google Drive

restic mencapai Google Drive lewat backend rclone, sama seperti FTP: remote rclone hanya didefinisikan di environment (`RCLONE_CONFIG_<ALIAS>_*`, dari `internal/gdrive.RcloneValues`) dengan scope `drive.file`, jadi rclone hanya melihat file yang dibuatnya sendiri, dan `use_trash=false` supaya `prune` benar-benar mengosongkan ruang. Saat access token kedaluwarsa rclone menulis token baru ke file config; `RCLONE_CONFIG` diarahkan ke file sementara per repository di `/data/tmp` yang dihapus setelah selesai, sehingga token tidak tertinggal di `$HOME`. Refresh token tidak berubah, jadi token yang tersimpan terenkripsi tetap berlaku.

Token didapat lewat `rclone authorize drive` di server. Karena panel bisa dibuka dari jauh, alamat redirect `http://127.0.0.1:53682/…` dari Google ditempel pengguna ke panel, lalu engine meneruskannya ke rclone di server (`/v1/gdrive/auth/*`). Token Drive selalu bisa menghapus file, jadi Google Drive dihitung offsite tetapi tidak pernah immutable. Pakai sebagai salinan tambahan.

## Keamanan

- Default: panel hanya mendengarkan `127.0.0.1` (compose memakai `network_mode: host`), dibuka lewat SSH tunnel. Installer juga menawarkan domain HTTPS (Caddy di depan panel), IP jaringan privat, atau IP publik dengan HTTPS self-signed (`BB_TLS=self-signed`: engine membuat sertifikat ECDSA di `/data/tls` untuk `BB_TLS_HOSTS`, panel melayani TLS sendiri). `BB_ACCESS` hanya memengaruhi teks di panel.
- Akun admin bisa dibuat atau direset dari CLI: `bbpanel create-admin --username NAMA` dengan password dari stdin (dipakai installer, jadi password tidak muncul di argv atau riwayat shell). Tanpa akun, panel meminta kode setup dari `/data/setup.token`.
- Password admin di-hash dengan argon2id (`Bun.password`). Dikunci 15 menit setelah 5 kali salah.
- Sesi: cookie `HttpOnly; SameSite=Strict`, token acak 32 byte, disimpan sebagai hash SHA-256.
- Semua permintaan yang mengubah data wajib header `X-BB-CSRF` yang cocok dengan cookie `bb_csrf` (double-submit), plus cek `Origin`.
- Mengunduh ulang Recovery Kit wajib memasukkan ulang password admin.
