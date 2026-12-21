# BackupBro

Panel backup untuk VPS, dengan [restic](https://restic.net/) sebagai mesin backup. Satu container Docker, RAM sekitar 60 MB saat diam, cukup untuk VPS 512 MB.

- **Sumber:** folder di VPS, volume Docker, MySQL/MariaDB, PostgreSQL, MongoDB, SQLite, serta folder dan database di server lain lewat SSH.
- **Tujuan:** S3 dan S3-compatible (Backblaze B2, Wasabi, AWS, Cloudflare R2, MinIO, IDrive e2), SFTP/SSH, FTP/FTPS, Google Drive (termasuk shared drive), rest-server, folder lokal.
- **Pulihkan:** per file/folder atau per database, ke lokasi asli atau lokasi baru. Bisa juga memulihkan seluruh VPS ke VM baru dari Recovery Kit.
- **3-2-1-1-0:** Beranda menilai setiap jadwal: 3 salinan, 2 media, 1 offsite, 1 immutable, 0 error.

Idenya terinspirasi dari [Backrest](https://github.com/garethgeorge/backrest), panel web untuk restic karya Gareth George.

## Pasang

Di VPS, sebagai root:

```sh
curl -fsSL https://raw.githubusercontent.com/jetorbitdev/backupbro/main/install.sh | sh
```

Installer menanyakan beberapa hal, menampilkan ringkasan, lalu memasang setelah Anda setuju:

1. **Dari mana panel dibuka**
   1. Hanya dari server ini, lewat SSH tunnel (default, paling aman): `ssh -L 8080:127.0.0.1:8080 root@IP-VPS`, lalu buka `http://localhost:8080`.
   2. Domain dengan HTTPS: memasang Caddy yang mengambil sertifikat Let's Encrypt otomatis. Kalau port 80/443 sudah dipakai (Nginx, 1Panel, dll.), installer tidak memasang Caddy dan mencetak contoh konfigurasi untuk reverse proxy Anda.
   3. IP jaringan privat (Tailscale, WireGuard): panel mendengarkan di IP itu saja.
   4. IP publik dengan HTTPS self-signed: sertifikat dibuat engine, dan installer mencetak sidik jari SHA-256 untuk dicocokkan di browser. Port default 9898. Bila ufw aktif, installer menawarkan membuka port.
2. **Port**, **nama instance** (tampil di panel dan di snapshot), **akun admin** beserta password (minimal 12 karakter, tidak tampil saat diketik).
3. **Source**: image jadi dari `ghcr.io/jetorbitdev/backupbro` bila tersedia, selain itu build dari source GitHub di server ini (butuh RAM sekitar 1,5 GB saat build).

Bila Docker belum ada, installer memasangnya dari get.docker.com. Di host Proxmox VE tanpa langganan, repo `enterprise.proxmox.com` menolak `apt-get update` (401); installer menawarkan menonaktifkannya (salinan asli disimpan sebagai `*.bak-backupbro`) dan menambahkan repo `pve-no-subscription`. Docker di host Proxmox dipasang dengan `"ip-forward-no-drop": true` di `/etc/docker/daemon.json` supaya jaringan VM/LXC tidak terputus. Memasang BackupBro di dalam LXC atau VM tetap pilihan yang lebih rapi.

Tanpa pertanyaan (otomasi):

```sh
curl -fsSL https://raw.githubusercontent.com/jetorbitdev/backupbro/main/install.sh | \
  BB_YES=1 BB_ACCESS=domain BB_DOMAIN=backup.contoh.com BB_ADMIN_PASSWORD='…' sh
```

Variabel lengkapnya ada di kepala [install.sh](install.sh). File yang dibuat ada di `/opt/backupbro`: `docker-compose.yml`, `.env` (jawaban installer), `data/`, dan `Caddyfile` bila memakai domain.

### Update atau ubah konfigurasi

Jalankan perintah yang sama lagi. Bila `/opt/backupbro/.env` sudah ada, installer menampilkan versi yang berjalan dan menawarkan:

1. **Update aplikasi**: tanpa pertanyaan lain. Installer mengunduh `docker-compose.yml` terbaru, menarik image (atau build ulang dari source bila sebelumnya build), me-restart container, lalu menghapus image lama. Bila build dari source sudah di commit terbaru, build dilewati. Bila ada backup atau restore yang sedang berjalan, installer memperingatkan dulu karena restart memutus pekerjaan itu. Bila image GHCR sudah bisa ditarik, instalasi build otomatis beralih ke image.
2. **Ubah konfigurasi**: semua pertanyaan instalasi diulang dengan jawaban sebelumnya sebagai default (cara akses, port, nama instance, password admin; kosongkan password untuk tidak mengubah).

Data, tujuan, dan job backup tidak berubah di kedua pilihan. Tanpa pertanyaan: `curl -fsSL …/install.sh | BB_ACTION=update sh` (tambah `BB_FORCE=1` untuk tetap update walau ada pekerjaan berjalan).

Reset password admin: `cd /opt/backupbro && docker compose exec -T backupbro bbpanel create-admin --username admin` lalu ketik password baru dan tekan Ctrl-D. Semua sesi akun itu ikut dikeluarkan.

## Cara kerjanya

```
browser ─SSH tunnel─▶ panel (Bun + Hono, 127.0.0.1:8080) ─unix socket─▶ engine (Go) ─▶ restic, rclone, ssh, *dump
```

- **Engine (Go)** memegang jadwal, antrean job, restic, dump database, cek tujuan, verifikasi, notifikasi, dan Recovery Kit. Rahasia disimpan terenkripsi AES-256-GCM di `data/engine.db`.
- **Panel (Bun + Hono)** menangani login, sesi, dan halaman. Halaman dirender di server dengan sedikit JavaScript per halaman.
- Satu job berjalan dalam satu waktu. restic dijalankan dengan `nice`/`ionice`. Dump database dialirkan langsung ke restic tanpa file sementara.

Detailnya ada di [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md), dan kontrak engine ↔ panel di [docs/ENGINE-API.md](docs/ENGINE-API.md).

### Tahan ransomware

Tujuan diberi label "Tahan ransomware" hanya jika cek membuktikan kredensial di VM ini **tidak bisa menghapus** backup. Contohnya bucket S3 dengan Object Lock dan key tanpa izin hapus, bucket Cloudflare R2 dengan bucket lock rule (token R2 selalu bisa menghapus, jadi bucket lock satu-satunya perlindungan); panel bisa menyiapkan R2 otomatis dari satu token setup Cloudflare: bucket, bucket lock, dan key khusus bucket, atau rest-server mode `--append-only`. Untuk tujuan seperti ini engine tidak menjalankan `forget`/`prune`. Atur lifecycle rule di provider untuk membersihkan titik lama.

### Recovery Kit

Recovery Kit berisi alamat dan password repository. Simpan di luar VPS. Untuk memulihkan ke VM baru, pasang BackupBro di VM baru, pilih **Pulihkan dari backup yang sudah ada**, lalu tempel isi kit. Konfigurasi jadwal ikut dipulihkan dari snapshot `/backupbro/config.json` di repository.

## Data dan volume

| Path di container | Isi |
|---|---|
| `/data` | `engine.db`, `panel.db`, `master.key`, cache restic. **Backup juga folder ini**, atau setidaknya simpan Recovery Kit. |
| `/host` | Seluruh filesystem host (`/:/host`), untuk membaca data dan memulihkan ke lokasi asli. |

Compose memakai `network_mode: host`, sehingga database yang mendengarkan `127.0.0.1` di host bisa di-dump dengan host `127.0.0.1`. Database di container lain: pakai port yang di-publish ke host.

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

Desain tampilan ada di `design/project/` (satu file `.dc.html` per layar).

## Batasan saat ini

- Login SSH ke server sumber (folder/database jarak jauh) hanya dengan private key.
- `pg_dump` di image versi 17: server PostgreSQL 18 belum didukung.
- MongoDB dengan database `*` disimpan sebagai satu arsip, bukan per database.
- "Unduh PDF" Recovery Kit memakai dialog cetak browser.
- Google Drive tidak tahan ransomware (token selalu bisa menghapus), jadi cocok sebagai salinan tambahan saja.
- OneDrive dan ringkasan harian belum ada.
