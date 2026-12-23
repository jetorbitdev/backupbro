# BackupBro

Panel backup untuk VPS, dengan [restic](https://restic.net/) sebagai mesin backup. Berjalan sebagai satu container Docker atau langsung di sistem dengan systemd. RAM sekitar 60 MB saat diam, cukup untuk VPS 512 MB.

![Beranda BackupBro](docs/screenshots/beranda.png)

## Daftar isi

- [Fitur](#fitur)
- [Tampilan](#tampilan)
- [Pasang](#pasang)
  - [Cara membuka panel](#cara-membuka-panel)
  - [Tanpa Docker](#tanpa-docker)
  - [Tanpa pertanyaan](#tanpa-pertanyaan)
  - [Update atau ubah konfigurasi](#update-atau-ubah-konfigurasi)
  - [Reset password admin](#reset-password-admin)
- [Tujuan backup](#tujuan-backup)
  - [Tahan ransomware](#tahan-ransomware)
  - [Google Drive](#google-drive)
- [Retention](#retention)
- [Recovery Kit](#recovery-kit)
- [Cara kerjanya](#cara-kerjanya)
- [Data dan volume](#data-dan-volume)
- [Pengembangan](#pengembangan)
- [Batasan saat ini](#batasan-saat-ini)
- [Kredit](#kredit)

## Fitur

- **Sumber:** folder di VPS, volume Docker, MySQL/MariaDB, PostgreSQL, MongoDB, SQLite, serta folder dan database di server lain lewat SSH. Template siap pakai untuk WordPress, Docker, dan konfigurasi server.
- **Tujuan:** S3 dan S3-compatible (Backblaze B2, Wasabi, AWS, Cloudflare R2, MinIO, IDrive e2), SFTP/SSH, FTP/FTPS, Google Drive, rest-server, dan folder lokal. Satu jadwal bisa punya tujuan salinan kedua.
- **Retention:** per jadwal, misalnya 30 hari terakhir atau 30 hari + 12 bulan. Restore point lama dihapus otomatis di tujuan utama dan salinan. Lihat [Retention](#retention).
- **Pulihkan:** per file/folder atau per database, ke lokasi asli atau lokasi baru. Seluruh VPS juga bisa dipulihkan ke VM baru dari Recovery Kit.
- **3-2-1-1-0:** Beranda menilai setiap jadwal: 3 salinan, 2 media, 1 offsite, 1 immutable, 0 error.
- **Notifikasi:** Telegram, email, Discord, dan webhook, plus dead man's switch lewat healthchecks.io.
- **Verifikasi:** `restic check` dan uji restore terjadwal.

## Tampilan

| | |
|---|---|
| ![Jadwal backup](docs/screenshots/jadwal.png) | ![Restore point](docs/screenshots/restore-point.png) |
| **Jadwal backup:** apa yang dibackup, kapan, dan retention-nya. | **Restore point:** pilih waktu, lalu file, folder, atau database yang ingin dikembalikan. |
| ![Tujuan backup](docs/screenshots/tujuan.png) | ![Pilih tujuan](docs/screenshots/pilih-tujuan.png) |
| **Tujuan backup:** hasil cek hak kredensial dan penilaian 3-2-1-1-0. | **Tambah tujuan:** tujuan tahan ransomware ditawarkan lebih dulu. |
| ![Hubungkan Google Drive](docs/screenshots/google-drive.png) | ![Notifikasi](docs/screenshots/notifikasi.png) |
| **Google Drive:** login dengan akun Google, lalu uji koneksi. | **Notifikasi:** kanal pesan dan dead man's switch. |

Panel juga nyaman dipakai dari HP:

<img src="docs/screenshots/beranda-hp.png" alt="Beranda di layar HP" width="300">

## Pasang

Di VPS, sebagai root:

```sh
curl -fsSL https://raw.githubusercontent.com/jetorbitdev/backupbro/main/install.sh | sh
```

Installer menanyakan beberapa hal, menampilkan ringkasan, lalu memasang setelah Anda setuju:

1. **Cara menjalankan:** Docker (disarankan) atau [tanpa Docker](#tanpa-docker).
2. **Cara membuka panel** (lihat di bawah).
3. **Port**, **nama instance** (tampil di panel dan di snapshot), dan **akun admin** beserta password (minimal 12 karakter, tidak tampil saat diketik).
4. **Sumber image:** image jadi dari `ghcr.io/jetorbitdev/backupbro` bila tersedia. Bila tidak, image dibuild dari source GitHub di server ini (butuh RAM sekitar 1,5 GB saat build).

Bila Docker belum ada, installer memasangnya dari get.docker.com. File yang dibuat ada di `/opt/backupbro`: `docker-compose.yml`, `.env` (jawaban installer), `data/`, dan `Caddyfile` bila memakai domain.

<details>
<summary>Memasang di host Proxmox VE</summary>

Di host Proxmox VE tanpa langganan, repo `enterprise.proxmox.com` menolak `apt-get update` (401). Installer menawarkan menonaktifkannya (salinan asli disimpan sebagai `*.bak-backupbro`) dan menambahkan repo `pve-no-subscription`. Docker di host Proxmox dipasang dengan `"ip-forward-no-drop": true` di `/etc/docker/daemon.json` supaya jaringan VM/LXC tidak terputus. Memasang BackupBro di dalam LXC atau VM tetap pilihan yang lebih rapi.

</details>

### Cara membuka panel

| Pilihan | Keterangan |
|---|---|
| **SSH tunnel** (default, paling aman) | Panel hanya mendengarkan di server ini. Buka dengan `ssh -L 8080:127.0.0.1:8080 root@IP-VPS`, lalu `http://localhost:8080`. |
| **Domain dengan HTTPS** | Installer memasang Caddy yang mengambil sertifikat Let's Encrypt otomatis. Kalau port 80/443 sudah dipakai (Nginx, 1Panel, dll.), Caddy tidak dipasang dan installer mencetak contoh konfigurasi untuk reverse proxy Anda. |
| **IP jaringan privat** | Untuk Tailscale atau WireGuard. Panel hanya mendengarkan di IP itu. |
| **IP publik dengan HTTPS self-signed** | Engine membuat sertifikat, dan installer mencetak sidik jari SHA-256 untuk dicocokkan di browser. Port default 9898. Bila ufw aktif, installer menawarkan membuka port. |

### Tanpa Docker

Pilih **Langsung di sistem dengan systemd** di pertanyaan pertama installer, atau pasang tanpa pertanyaan dengan `BB_RUNTIME=native`. BackupBro lalu berjalan sebagai service `backupbro`:

| | Docker | Tanpa Docker |
|---|---|---|
| Program | Satu image berisi semua alat | `bbengine` dan `bbpanel` dari [rilis GitHub](https://github.com/jetorbitdev/backupbro/releases) di `/opt/backupbro/bin` |
| restic, rclone, Caddy | Di dalam image | Binary resmi dengan versi dan checksum yang dipatok, di `/opt/backupbro/bin` |
| Klien database | Versi di image (`pg_dump` 17, `mongodump`) | Paket distro: `mariadb-client`, `postgresql-client`, `sqlite3`. `mongodump` tidak dipasang |
| Isolasi | Container, filesystem host di `/host` | Proses root langsung di host |
| Log | `docker compose logs -f backupbro` | `journalctl -u backupbro -f` |

Syarat: Linux x86_64 atau arm64 dengan systemd dan glibc (Debian, Ubuntu, RHEL, AlmaLinux, Rocky, dan sejenisnya). Alpine tetap memakai Docker. Installer hanya memasang paket yang belum ada, dan tidak pernah mencopot paket lain. Misalnya, `mariadb-client` dilewati bila `mysqldump` dari MySQL sudah terpasang.

Perlu diperhatikan:

- `pg_dump` mengikuti versi distro. `pg_dump` tidak bisa men-dump server PostgreSQL yang lebih baru darinya; pasang `postgresql-client` versi yang sesuai dari [repo PostgreSQL](https://www.postgresql.org/download/linux/) bila perlu.
- Untuk backup MongoDB, pasang [MongoDB Database Tools](https://www.mongodb.com/docs/database-tools/installation/) lalu `systemctl restart backupbro`.
- Path yang dimasukkan di panel adalah path asli di server, tanpa awalan `/host`.

Pindah dari Docker ke tanpa Docker (atau sebaliknya) dilakukan lewat **Ubah konfigurasi**. Data, tujuan, jadwal, dan restore point tetap, dan restore point lama tetap bisa dipulihkan. Hanya dua hal yang berubah:

- Tujuan folder lokal yang path-nya diawali `/host` perlu diubah ke path aslinya di halaman Tujuan.
- Backup pertama setelah pindah membaca ulang semua file, karena path sumbernya berubah. Datanya tetap dideduplikasi.

### Tanpa pertanyaan

Untuk otomasi:

```sh
curl -fsSL https://raw.githubusercontent.com/jetorbitdev/backupbro/main/install.sh | \
  BB_YES=1 BB_ACCESS=domain BB_DOMAIN=backup.contoh.com BB_ADMIN_PASSWORD='…' sh

# tanpa Docker
curl -fsSL https://raw.githubusercontent.com/jetorbitdev/backupbro/main/install.sh | \
  BB_YES=1 BB_RUNTIME=native BB_ADMIN_PASSWORD='…' sh
```

Variabel lengkapnya ada di kepala [install.sh](install.sh).

### Update atau ubah konfigurasi

Jalankan perintah pasang yang sama lagi. Bila `/opt/backupbro/.env` sudah ada, installer menampilkan versi yang berjalan dan menawarkan dua pilihan:

1. **Update aplikasi**, tanpa pertanyaan lain. Installer mengunduh `docker-compose.yml` terbaru, menarik image (atau build ulang dari source), me-restart container, lalu menghapus image lama. Tanpa Docker: installer mengunduh binary rilis terbaru, mengganti binary di `/opt/backupbro/bin`, lalu me-restart service.
   - Bila build dari source sudah di commit terbaru, build dilewati.
   - Bila ada backup atau restore yang sedang berjalan, installer memperingatkan dulu karena restart memutus pekerjaan itu.
   - Bila image GHCR sudah bisa ditarik, instalasi yang tadinya build otomatis beralih ke image.
2. **Ubah konfigurasi.** Semua pertanyaan instalasi diulang dengan jawaban sebelumnya sebagai default. Kosongkan password untuk tidak mengubahnya.

Data, tujuan, dan jadwal backup tidak berubah di kedua pilihan. Tanpa pertanyaan: `curl -fsSL …/install.sh | BB_ACTION=update sh` (tambah `BB_FORCE=1` untuk tetap update walau ada pekerjaan berjalan).

### Reset password admin

```sh
cd /opt/backupbro && docker compose exec -T backupbro bbpanel create-admin --username admin

# tanpa Docker
BB_DATA=/opt/backupbro/data /opt/backupbro/bin/bbpanel create-admin --username admin
```

Ketik password baru, lalu tekan Ctrl-D. Semua sesi akun itu ikut dikeluarkan.

## Tujuan backup

| Tujuan | Tahan ransomware | Catatan |
|---|---|---|
| S3 dengan Object Lock (B2, Wasabi, AWS, MinIO, IDrive e2) | Ya, bila key tanpa izin hapus | Panduan per provider tersedia di panel. |
| Cloudflare R2 dengan bucket lock | Ya | Panel bisa menyiapkan bucket, bucket lock, dan key khusus bucket dari satu token setup. |
| rest-server `--append-only` | Ya | Butuh server kedua milik Anda. |
| S3 tanpa Object Lock, SFTP, FTP/FTPS | Tidak | |
| Google Drive | Tidak | Cocok sebagai salinan kedua. |
| Folder lokal | Tidak | Hanya sebagai salinan kedua di disk lain. |

### Tahan ransomware

Tujuan diberi label "Tahan ransomware" hanya jika cek membuktikan kredensial di VM ini **tidak bisa menghapus** backup. Token R2 selalu bisa menghapus, jadi di R2 bucket lock satu-satunya perlindungan.

Karena VM ini tidak bisa menghapus, retention juga tidak berjalan di tujuan seperti ini. Lihat [Retention di tujuan tahan ransomware](#retention-di-tujuan-tahan-ransomware).

### Google Drive

1. Pilih **Google Drive** saat menambah tujuan, lalu tekan **Login dengan Google**. Halaman login Google terbuka di tab baru.
2. Setelah Anda mengizinkan akses, browser membuka alamat `127.0.0.1:53682` yang gagal dimuat. Itu wajar: salin alamat itu dari address bar dan tempel di panel.
3. Engine meneruskan kode login ke `rclone authorize` yang berjalan di server, lalu menguji koneksi.

Token yang didapat hanya berizin `drive.file`, jadi BackupBro hanya bisa melihat file yang dibuatnya sendiri, bukan isi Drive Anda yang lain. Token dari `rclone authorize` yang dijalankan di komputer lain juga bisa ditempel langsung.

Tanpa pengaturan tambahan, login memakai client OAuth bawaan rclone yang dipakai bersama semua pengguna rclone. Bila Google menolak dengan **Access blocked** dan `rate_limit_exceeded`, client itu sedang kena batas login. Buat client OAuth sendiri (gratis):

1. Di [Google Cloud Console](https://console.cloud.google.com/projectcreate), buat project baru.
2. Aktifkan [Google Drive API](https://console.cloud.google.com/apis/library/drive.googleapis.com).
3. Di [Google Auth Platform](https://console.cloud.google.com/auth/overview), tekan Get started dan pilih audience **External**.
4. Di menu **Audience**, tekan **Publish app**. Selama masih Testing, Google mencabut token setelah 7 hari dan backup berhenti.
5. Di menu **Clients**, buat client jenis **Desktop app**.
6. Tempel Client ID dan Client secret di panel (bagian "Pakai client OAuth sendiri" di kotak Akun Google), lalu login lagi.

Di **Opsi lanjutan** Anda bisa memilih shared drive Google Workspace atau folder induk tertentu.

## Retention

Retention menentukan restore point mana yang tetap disimpan. Aturannya dipilih per jadwal, di bagian **Jadwal & retention**:

| Pilihan | Yang disimpan |
|---|---|
| 7, 14, atau 30 hari terakhir | Satu restore point per hari |
| 8 minggu terakhir | Satu restore point per minggu |
| 30 hari + 12 bulan | Satu restore point per hari selama 30 hari, lalu satu per bulan |
| 10 backup terakhir | 10 restore point terbaru |
| Atur sendiri | Gabungan `keep-last`, `keep-hourly`, `keep-daily`, `keep-weekly`, dan `keep-monthly` dari restic |

- Retention berjalan setelah setiap backup yang menghasilkan snapshot, di tujuan utama dan di setiap tujuan salinan (`restic forget`).
- Ruang storage dikosongkan oleh `restic prune`, paling sering seminggu sekali per tujuan. Jadi pemakaian storage tidak langsung turun setelah restore point lama dihapus.
- Yang dihitung adalah hari, minggu, atau bulan yang punya backup. Kalau backup berhenti, restore point terakhir tidak ikut terhapus.
- Bila retention gagal, backup tetap berstatus berhasil dengan peringatan. Peringatannya tampil di Beranda, di halaman Jadwal backup, dan di log, serta dikirim ke semua kanal notifikasi yang aktif, termasuk yang diatur hanya untuk kegagalan.

Yang tidak dihapus oleh retention:

- Restore point dari jadwal yang sudah dihapus.
- Sebagian restore point lama setelah daftar folder di jadwal diubah, karena restic menghitung retention per kombinasi folder.

### Retention di tujuan tahan ransomware

Di tujuan yang tidak bisa dihapus dari VM ini, restore point lama tetap tersimpan dan storage terus bertambah. Jalankan retention dari komputer lain yang tepercaya, dengan key yang boleh menghapus, saat tidak ada backup yang berjalan:

```sh
restic -r <repository> unlock
restic -r <repository> forget --prune --group-by host,paths --keep-daily 30
```

Alamat dan password repository ada di Recovery Kit. Objek yang masih terkunci baru bisa dihapus setelah masa kuncinya habis. Di bucket S3 dengan versioning, ruang baru kosong setelah versi lama (noncurrent version) ikut dihapus, misalnya oleh lifecycle rule khusus noncurrent version.

> [!WARNING]
> Jangan memakai lifecycle rule yang menghapus objek aktif berdasarkan umur. Data restic dideduplikasi, jadi objek lama masih dipakai restore point baru, dan repository akan rusak.

## Recovery Kit

Recovery Kit berisi alamat dan password repository. Simpan di luar VPS, misalnya di password manager atau email pribadi.

Untuk memulihkan ke VM baru:

1. Pasang BackupBro di VM baru.
2. Pilih **Pulihkan dari backup yang sudah ada**.
3. Tempel isi Recovery Kit.

Konfigurasi jadwal ikut dipulihkan dari snapshot `/backupbro/config.json` di repository.

## Cara kerjanya

```
browser ─SSH tunnel─▶ panel (Bun + Hono, 127.0.0.1:8080) ─unix socket─▶ engine (Go) ─▶ restic, rclone, ssh, *dump
```

- **Engine (Go)** memegang jadwal, antrean job, restic, dump database, cek tujuan, verifikasi, notifikasi, dan Recovery Kit. Rahasia disimpan terenkripsi AES-256-GCM di `data/engine.db`.
- **Panel (Bun + Hono)** menangani login, sesi, dan halaman. Halaman dirender di server dengan sedikit JavaScript per halaman.
- Satu job berjalan dalam satu waktu. restic dijalankan dengan `nice`/`ionice`. Dump database dialirkan langsung ke restic tanpa file sementara.

Detailnya ada di [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md), dan kontrak engine ↔ panel di [docs/ENGINE-API.md](docs/ENGINE-API.md).

## Data dan volume

| Path di container | Di host | Isi |
|---|---|---|
| `/data` | `/opt/backupbro/data` | `engine.db`, `panel.db`, `master.key`, cache restic. **Backup juga folder ini**, atau setidaknya simpan Recovery Kit. |
| `/host` | `/` | Seluruh filesystem host (`/:/host`), untuk membaca data dan memulihkan ke lokasi asli. |

Tanpa Docker, engine membaca `/opt/backupbro/data` dan filesystem host secara langsung. Unit systemd ada di `/etc/systemd/system/backupbro.service` (dan `backupbro-caddy.service` untuk akses domain).

Compose memakai `network_mode: host`, sehingga database yang mendengarkan `127.0.0.1` di host bisa di-dump dengan host `127.0.0.1`. Untuk database di container lain, pakai port yang di-publish ke host.

## Pengembangan

Butuh Go 1.24+ dan Bun 1.3+.

```sh
# engine
cd engine && go test ./...           # tes yang memakai restic: set RESTIC_BIN
BB_DATA=./dev-data BB_HOST_ROOT=/ BB_ENGINE_ADDR=127.0.0.1:18081 go run ./cmd/bbengine serve

# panel (terminal lain)
cd panel && bun install
BB_ENGINE_URL=http://127.0.0.1:18081 BB_DATA=../engine/dev-data bun run dev
# atau tanpa engine sungguhan: bun run mock  (engine palsu dengan data contoh)
bun test && bun run typecheck

# image
docker build -t backupbro:dev .
```

Desain tampilan ada di `design/project/` (satu file `.dc.html` per layar). Screenshot di README diambil dari panel yang terhubung ke `bun run mock`.

## Batasan saat ini

- Login SSH ke server sumber (folder/database jarak jauh) hanya dengan private key.
- `pg_dump` di image versi 17: server PostgreSQL 18 belum didukung. Tanpa Docker, versinya mengikuti distro.
- MongoDB dengan database `*` disimpan sebagai satu arsip, bukan per database.
- "Unduh PDF" Recovery Kit memakai dialog cetak browser.
- Google Drive tidak tahan ransomware (token selalu bisa menghapus), jadi cocok sebagai salinan tambahan saja.
- OneDrive dan ringkasan harian belum ada.

## Kredit

Idenya terinspirasi dari [Backrest](https://github.com/garethgeorge/backrest), panel web untuk restic karya Gareth George.
