# Engine API (kontrak engine Go ↔ panel Bun)

Transport: HTTP/1.1 lewat unix socket `$BB_DATA/run/engine.sock` (default `/data/run/engine.sock`).
Untuk pengembangan, engine juga bisa mendengarkan TCP jika `BB_ENGINE_ADDR=127.0.0.1:8081` diset; panel memakai `BB_ENGINE_URL=http://127.0.0.1:8081` bila diset, selain itu unix socket.

Setiap request wajib header `X-Engine-Token: <isi $BB_DATA/engine.token>`. Engine membuat file token (32 byte hex, mode 0600) saat start jika belum ada. Tanpa token yang cocok → `401`.

Semua body JSON UTF-8. Waktu dalam RFC 3339 (UTC). Ukuran dalam byte (integer). ID berupa string pendek acak (12 karakter `[a-z0-9]`).

Error: status 4xx/5xx dengan body `{"error": "pesan dalam bahasa Indonesia", "code": "snake_case"}`.

## Rahasia (secrets)

Field rahasia selalu dikirim di objek `secrets` terpisah dari `config`. Respons GET tidak pernah mengembalikan nilai rahasia; sebagai gantinya ada `secretsSet: ["secretAccessKey", ...]`. Pada PUT, rahasia yang dikirim string kosong atau tidak dikirim → nilai lama dipertahankan.

---

## Sistem

### `GET /v1/health`
```json
{"ok": true, "version": "0.1.0", "resticVersion": "0.18.1", "hostname": "vps-toko-01", "os": "Ubuntu 24.04", "time": "2026-12-15T02:00:00Z", "timezone": "Asia/Jakarta"}
```

### `GET /v1/state`
Dipakai panel untuk memutuskan halaman pertama.
```json
{"configured": false, "destinations": 0, "jobs": 0, "recoveryKitConfirmedAt": null}
```
`configured` = minimal 1 tujuan dan 1 jadwal.

### `GET /v1/settings` · `PUT /v1/settings`
```json
{
  "hostname": "vps-toko-01",
  "timezone": "Asia/Jakarta",
  "limitUploadKiB": 0,
  "limitDownloadKiB": 0,
  "verify": {
    "checkCron": "0 4 * * 0",
    "checkSubsetPercent": 5,
    "restoreTestCron": "0 5 1 * *"
  }
}
```

---

## Beranda

### `GET /v1/overview`
```json
{
  "host": {"hostname": "vps-toko-01", "os": "Ubuntu 24.04"},
  "protection": {
    "state": "ok",            // ok | warning | danger | unconfigured
    "title": "Data Anda terlindungi",
    "message": "Backup terakhir berhasil hari ini pukul 06:00. Backup berikutnya hari ini pukul 12:00.",
    "immutable": true          // ada tujuan tahan ransomware
  },
  "lastRun": {"id": "r1", "jobId": "j1", "jobName": "Volume Docker", "status": "success", "startedAt": "...", "finishedAt": "...", "durationMs": 48000},
  "nextRun": {"jobId": "j1", "jobName": "Volume Docker", "at": "...", "activeJobs": 3},
  "restorePoints": {"count": 68, "jobs": 3, "bytes": 19756849561},
  "primaryDestination": {"id": "d1", "name": "Backblaze B2", "detail": "Object Lock aktif · 30 hari"},
  "history": {
    "days": [{"date": "2026-12-09", "success": 5, "failed": 0}],   // 7 item, terlama → hari ini (zona waktu settings)
    "success": 35, "failed": 1,
    "lastFailure": {"runId": "r9", "jobName": "Volume Docker", "at": "...", "error": "koneksi ke tujuan terputus", "recovered": true}
  },
  "rule32110": {
    "score": 4, "max": 5,
    "items": [
      {"key": "copies",    "ok": true,  "label": "3 salinan",  "detail": "Data asli + 2 tujuan backup"},
      {"key": "media",     "ok": true,  "label": "2 media",    "detail": "S3 dan SFTP"},
      {"key": "offsite",   "ok": true,  "label": "1 offsite",  "detail": "Backblaze B2 di luar VM ini"},
      {"key": "immutable", "ok": true,  "label": "1 immutable","detail": "Object Lock 30 hari"},
      {"key": "errors",    "ok": false, "label": "0 error",    "detail": "Uji restore belum pernah dijalankan"}
    ]
  },
  "recoveryKit": {"confirmedAt": "2026-09-14T02:00:00Z", "daysAgo": 92, "due": true},
  "notifications": [{"key": "telegram", "label": "Telegram", "enabled": true, "detail": "Aktif"}, {"key": "healthchecks", "label": "Dead man's switch", "enabled": true, "detail": "Aktif", "lastPingAt": "..."}],
  "jobs": [ /* JobSummary, lihat di bawah */ ]
}
```
`recoveryKit.due` = belum pernah dikonfirmasi atau > 90 hari.

---

## Tujuan (destinations)

### Objek Destination
```json
{
  "id": "d1",
  "name": "Backblaze B2",
  "type": "s3",                      // s3 | sftp | ftp | rest | local | gdrive
  "config": { /* per type, lihat bawah */ },
  "secretsSet": ["accessKeyId", "secretAccessKey"],
  "repoPasswordSet": true,
  "repository": "s3:https://s3.us-west-004.backblazeb2.com/backupbro-toko",   // string restic -r
  "createdAt": "...",
  "check": {                          // null jika belum pernah dicek
    "at": "...",
    "ok": true,
    "canWrite": true, "canRead": true, "canDelete": false,
    "objectLock": {"enabled": true, "mode": "COMPLIANCE", "days": 30},  // null jika tidak relevan
    "appendOnly": false,
    "immutable": true,
    "repoInitialized": true,
    "messages": ["Key ini tidak bisa menghapus objek. Bagus."],
    "error": ""
  },
  "stats": {"bytes": 19756849561, "snapshots": 68, "at": "..."},    // null jika belum ada
  "usedBy": ["j1", "j2"]
}
```

Config per type (field rahasia ada di `secrets`):

| type | config | secrets |
|---|---|---|
| `s3` | `endpoint` (contoh `s3.us-west-004.backblazeb2.com`), `bucket`, `prefix`, `region`, `provider` (`b2`\|`wasabi`\|`aws`\|`r2`\|`minio`\|`other`; R2: endpoint `ACCOUNT_ID.r2.cloudflarestorage.com`, region `auto`) | `accessKeyId`, `secretAccessKey` |
| `sftp` | `host`, `port` (22), `user`, `path` | `password` atau `privateKey` (PEM) |
| `ftp` | `host`, `port` (21), `user`, `path`, `tls` (bool, explicit FTPS) | `password` |
| `rest` | `url` (contoh `https://backup.example.com:8000/toko`), `user` | `password` |
| `local` | `path` (path di dalam container, misal `/data/local-repo` atau `/host/mnt/disk2/backup`) | — |
| `gdrive` | `path` (folder di Google Drive, contoh `backupbro/vps-toko-01`; garis miring di awal/akhir dibuang, kosong → `backupbro`), `rootFolderId` (opsional), `teamDrive` (opsional, ID shared drive), `clientId` (opsional, OAuth client sendiri) | `token` (JSON token OAuth rclone, wajib berisi `refresh_token`; didapat dari `/v1/gdrive/auth/*`), `clientSecret` (opsional) |

`gdrive`: `repository` = `gdrive:<path>`. restic memakai backend rclone (`rclone:<alias>:<path>`, `type=drive`, `scope=drive.file`, `use_trash=false` supaya prune benar-benar mengosongkan ruang). Token yang di-refresh rclone ditulis ke file config sementara per repository, bukan ke `$HOME`. Cek tujuan selalu `immutable: false` (token selalu bisa menghapus) dan menambahkan sisa ruang Drive ke `messages` bila tersedia. Token tanpa `refresh_token` → `400 invalid_request`.

`repoPassword` (password repository restic) dikirim di `secrets.repoPassword`. Jika kosong saat membuat tujuan, engine membuat password acak yang mudah dibaca (contoh `tebing-mangga-7Q-sepatu-arus-41`).

### `GET /v1/destinations` → `{"destinations": [Destination]}`
### `GET /v1/destinations/:id` → `Destination`

### `POST /v1/destinations/test`
Menguji tanpa menyimpan. Body: `{"type": "s3", "config": {...}, "secrets": {...}}`. Respons: objek `check` di atas (`repoInitialized` = sudah ada repository restic di alamat itu).

### `POST /v1/destinations`
Body: `{"name": "...", "type": "...", "config": {...}, "secrets": {..., "repoPassword": ""}, "init": true}`.
Engine menyimpan, menjalankan cek, lalu `restic init` jika `init` true dan repository belum ada. Respons `201` `Destination`.
Jika repository sudah ada dan password salah → `409 {"code": "wrong_repo_password"}`.

### `PUT /v1/destinations/:id`
Body sama seperti POST (tanpa `init`). Respons `Destination`.

### `DELETE /v1/destinations/:id`
Tidak menghapus data di storage. `409 {"code": "in_use"}` jika masih dipakai jadwal.

### `POST /v1/destinations/:id/check` → `Destination` (dengan `check` baru dan `stats` diperbarui)

### `POST /v1/destinations/:id/verify`
Menjalankan `restic check --read-data-subset=<settings>%` sebagai task. Respons `202 {"taskId": "t1"}`.

### `POST /v1/destinations/:id/restore-test`
Uji restore: memulihkan sampel dari snapshot terbaru ke folder sementara dengan `--verify`, lalu dibersihkan. `202 {"taskId": "t2"}`.

---

### Cloudflare R2 otomatis

Token setup Cloudflare (account-owned, izin *Workers R2 Storage: Edit* dan *Account API Tokens: Edit*) hanya dipakai selama satu permintaan dan tidak disimpan atau dicatat.

### `POST /v1/cloudflare/r2/inspect`
Body `{"token", "accountId"?, "jurisdiction"?: ""|"eu"}` → `{"accounts": [{"id","name"}], "accountId", "buckets": [{"name", ...}]}`. Bila `accountId` kosong dan token melihat lebih dari satu akun, `accountId` kosong dan `buckets` kosong: panel meminta pengguna memilih. Token yang tidak melihat akun mana pun → `400 cloudflare_account_needed`. Token ditolak → `400 cloudflare_denied` dengan nama izin yang kurang.

### `POST /v1/cloudflare/r2/setup`
Body `{"token", "accountId", "jurisdiction": ""|"eu", "bucket", "create": bool, "locationHint": ""|"apac"|"eeur"|"enam"|"weur"|"wnam"|"oc", "prefix", "lockDays": 0..3650}`. Langkahnya:
1. `create`: buat bucket (bucket yang sudah ada di akun yang sama dipakai saja).
2. `lockDays > 0`: baca aturan bucket lock, ganti aturan BackupBro untuk prefix ini (`backupbro-<prefix>-*`), pertahankan aturan lain. Yang dikunci (umur) adalah `config`, `keys/`, `data/`, `index/`, `snapshots/`, dan `.backupbro-check/` di bawah prefix; `locks/` sengaja tidak dikunci supaya restic bisa menghapus lock-nya.
3. Buat token account-owned dengan permission group *Workers R2 Storage Bucket Item Write* yang hanya berlaku untuk resource `com.cloudflare.edge.r2.bucket.<account>_<jurisdiction>_<bucket>`. Access key = id token, secret = SHA-256 hex dari nilai token.
4. Tunggu hingga 45 detik sampai key baru bisa me-list bucket.

→ `{"config": {endpoint, bucket, prefix, region: "auto", provider: "r2"}, "secrets": {"accessKeyId","secretAccessKey"}, "tokenName", "createdBucket", "lockDays", "ready", "messages": []}`. Hasilnya belum disimpan; panel mengisi form tujuan, menguji, lalu menyimpan lewat `POST /v1/destinations` seperti biasa.

### Google Drive: login OAuth

Server tidak punya browser dan panel bisa dibuka dari jauh, jadi engine menjalankan `rclone authorize drive` di server (mendengarkan `127.0.0.1:53682`) dan pengguna menempelkan alamat redirect Google kembali ke panel. Hanya satu sesi berjalan; memulai sesi baru menghentikan sesi lama. Sesi habis setelah 10 menit. Token tidak pernah dicatat di log.

### `POST /v1/gdrive/auth/start`
Body `{"clientId": "", "clientSecret": ""}` (keduanya opsional; kosong = OAuth client bawaan rclone). →
```json
{"sessionId": "3f9c…", "authUrl": "https://accounts.google.com/o/oauth2/auth?…", "expiresAt": "2026-12-21T07:10:00Z"}
```
Panel membuka `authUrl` di tab baru. rclone tidak bisa dijalankan atau port 53682 sedang dipakai → `503 gdrive_auth_unavailable`.

### `POST /v1/gdrive/auth/finish`
Body `{"sessionId": "…", "redirectUrl": "…"}`. Setelah pengguna menekan Izinkan, Google mengalihkan browser ke `http://127.0.0.1:53682/?state=…&code=…`, yang gagal dibuka di komputer pengguna. `redirectUrl` boleh berupa alamat lengkap itu, query string-nya saja, atau kode saja. → `{"token": "<JSON token rclone>"}`. Panel mengirim token itu sebagai `secrets.token` saat menguji atau menyimpan tujuan `gdrive`.

Error:
- `404 gdrive_session_expired`: `sessionId` bukan sesi yang sedang berjalan. `410 gdrive_session_expired`: sesi sudah lewat 10 menit atau proses rclone berhenti. Pesan: "Sesi login Google sudah habis. Mulai lagi."
- `400 gdrive_auth_failed`: akses ditolak di halaman Google, alamat tanpa kode, `state` milik login lain (sesi tetap berjalan), atau Google menolak kode (sesi berakhir). `error` berisi alasannya.

## Jadwal (jobs)

### Objek Job
```json
{
  "id": "j1",
  "name": "Website & database",
  "template": "wordpress",            // files | wordpress | mysql | postgres | mongo | sqlite | docker | config | remote
  "description": "Template WordPress + MySQL",
  "enabled": true,
  "schedule": {"cron": "0 2 * * *", "label": "Setiap hari, 02:00"},
  "retention": {"keepLast": 0, "keepHourly": 0, "keepDaily": 30, "keepWeekly": 0, "keepMonthly": 0, "label": "30 hari terakhir"},
  "sources": {
    "paths": ["/var/www/toko"],       // path HOST (tanpa prefix /host)
    "excludes": ["*.log", "/var/www/toko/wp-content/cache"],
    "remote": [                        // folder di server lain lewat SSH (opsional)
      {"name": "app-server", "host": "10.0.0.5", "port": 22, "user": "root", "paths": ["/srv/app"], "secretsSet": ["privateKey"]}
    ],
    "databases": [
      {"name": "toko_db", "type": "mysql", "host": "127.0.0.1", "port": 3306, "user": "root", "database": "toko_db",
       "ssh": null,                    // atau {"host","port","user"} untuk menjalankan dump di server lain lewat SSH
       "secretsSet": ["password"]}
      // type sqlite: {"name","type":"sqlite","path":"/var/lib/app/app.db"}
      // database "*" = semua database (mysql/postgres/mongo)
    ]
  },
  "hooks": {"before": "", "after": ""},   // perintah shell, dijalankan di container (sh -c)
  "destinationId": "d1",
  "copyDestinationIds": ["d2"],
  "createdAt": "...",
  "last": {"runId": "r1", "status": "success", "at": "...", "durationMs": 48000, "warnings": []},   // null jika belum pernah
  "next": "2026-12-15T05:00:00Z"
}
```

Rahasia sumber dikirim saat create/update dalam `secrets`:
```json
{"databases": {"toko_db": {"password": "..."}}, "remote": {"app-server": {"privateKey": "...", "password": ""}}, "databaseSsh": {"toko_db": {"privateKey": "..."}}}
```
Kunci = `name` database / remote.

`JobSummary` (dipakai di overview) = Job tanpa `sources`/`hooks`, plus `sourcesLabel` (contoh "/etc, crontab, Nginx" atau "4 volume").

### `GET /v1/jobs` → `{"jobs": [Job]}`
### `GET /v1/jobs/:id` → `Job`
### `POST /v1/jobs` body `{...Job tanpa id/last/next, "secrets": {...}}` → `201 Job`
### `PUT /v1/jobs/:id` → `Job`
### `DELETE /v1/jobs/:id` → `204` (snapshot di storage tidak dihapus)
### `POST /v1/jobs/:id/run` → `202 {"runId": "r2"}`. Jika job itu sedang berjalan/antre → `409 {"code": "already_queued"}`.

### `GET /v1/templates`
```json
{"templates": [
  {"key": "wordpress", "label": "WordPress", "description": "Database, wp-content, dan wp-config.php", "available": true},
  {"key": "mysql", "label": "MySQL / MariaDB", "description": "Semua database atau sebagian", "available": true},
  {"key": "files", "label": "Folder biasa", "description": "", "available": true},
  {"key": "postgres", "label": "PostgreSQL", "description": "pg_dump per database", "available": true},
  {"key": "mongo", "label": "MongoDB", "description": "mongodump per database", "available": true},
  {"key": "sqlite", "label": "SQLite", "description": "Salinan konsisten file .db", "available": true},
  {"key": "docker", "label": "Volume Docker", "description": "/var/lib/docker/volumes", "available": true},
  {"key": "config", "label": "Konfigurasi server", "description": "/etc, crontab, Nginx atau Apache", "available": true},
  {"key": "remote", "label": "Server lain lewat SSH", "description": "Folder dan database", "available": true}
]}
```

### `GET /v1/discover`
Memindai host (lewat `HOST_ROOT`) untuk membantu template.
```json
{
  "wordpress": [{"path": "/var/www/toko", "dbName": "toko_db", "dbUser": "toko", "dbHost": "localhost"}],
  "dockerVolumes": [{"name": "app_data", "path": "/var/lib/docker/volumes/app_data/_data", "bytes": 0}],
  "configPaths": ["/etc", "/var/spool/cron", "/etc/nginx"],
  "sqlite": ["/var/lib/app/app.db"]
}
```
Field `bytes` boleh 0 (tidak dihitung bila mahal).

### `POST /v1/databases/test`
Body: satu objek database + `secrets` (`{"password": "...", "sshPrivateKey": "..."}`). Respons `{"ok": true, "databases": ["toko_db", "wp2"], "error": ""}` (daftar database yang terlihat).

---

## Run & riwayat

### Objek Run
```json
{
  "id": "r1", "jobId": "j1", "jobName": "Website & database",
  "trigger": "schedule",              // schedule | manual
  "status": "success",                // queued | running | success | failed | partial
  "startedAt": "...", "finishedAt": "...", "durationMs": 48000,
  "bytesAdded": 88080384, "filesNew": 120, "filesChanged": 4,
  "snapshots": [{"id": "1a2b3c4d", "kind": "db", "label": "toko_db (MySQL)"}],
  "copies": [{"destinationId": "d2", "status": "success", "error": ""}],
  "error": "",
  "warnings": []                      // masalah yang tidak merusak backup, misalnya retention gagal
}
```
`warnings` tidak mengubah `status`. Run sukses dengan `warnings` membuat `protection.state` di overview menjadi `warning`, dan notifikasinya juga dikirim ke kanal ber-mode `failures`. Nilainya `null` pada run dari engine versi lama.

### `GET /v1/runs?jobId=&limit=50` → `{"runs": [Run]}` (terbaru dulu)
### `GET /v1/runs/:id` → `Run` + `"log": "teks log lengkap"`

---

## Restore point & restore

### `GET /v1/jobs/:id/points?limit=50&before=<RFC3339>`
Dibaca dari `restic snapshots --json --tag bb-job:<id>` di tujuan utama (di-cache engine, diperbarui setelah tiap run dan maksimal tiap 5 menit).
```json
{
  "destinationId": "d1",
  "total": 31,
  "points": [
    {
      "runId": "r1", "time": "...", "trigger": "schedule",
      "bytesAdded": 88080384, "totalBytes": 2254857830,
      "note": "",                      // "Backup manual" | "Uji restore lolos" | ""
      "items": [
        {"snapshotId": "1a2b3c4d", "kind": "db", "label": "toko_db (MySQL)", "dbType": "mysql", "dbName": "toko_db", "path": "/db/mysql/toko_db.sql", "bytes": 327155712},
        {"snapshotId": "5e6f7a8b", "kind": "files", "label": "File", "paths": ["/var/www/toko"], "bytes": 1932735283}
      ]
    }
  ]
}
```

### `GET /v1/snapshots/:destinationId/:snapshotId/ls?path=/var/www/toko`
Isi satu level folder. Path dalam format HOST (tanpa `/host`).
```json
{"path": "/var/www/toko", "entries": [{"name": "wp-content", "path": "/var/www/toko/wp-content", "type": "dir", "size": 0, "mtime": "..."}, {"name": "wp-config.php", "path": "/var/www/toko/wp-config.php", "type": "file", "size": 4096, "mtime": "..."}]}
```
Tanpa `path` → level paling atas (path sumber snapshot).

### `GET /v1/snapshots/:destinationId/:snapshotId/find?q=logo.png` → `{"entries": [...] }` (maks 200)

### `POST /v1/restore`
```json
{
  "destinationId": "d1",
  "items": [
    {"snapshotId": "1a2b3c4d", "kind": "db", "dbName": "toko_db"},
    {"snapshotId": "5e6f7a8b", "kind": "files", "paths": ["/var/www/toko/wp-content/uploads"]}
  ],
  "target": "new",                     // original | new
  "newPath": "/root/pulihkan-15des",   // path host untuk file (target new); default /root/pulihkan-<tgl>
  "dbSuffix": "_pulih",                // nama database baru = nama asli + suffix (target new)
  "databaseOverrides": {}              // opsional: {"toko_db": {"host": "...", "port": 3306, "user": "...", "password": "..."}} saat memulihkan di VM baru
}
```
→ `202 {"taskId": "t3"}`

### `GET /v1/tasks/:id`
```json
{"id": "t3", "kind": "restore", "status": "running", "startedAt": "...", "finishedAt": null, "progress": 0.42, "message": "Memulihkan toko_db…", "log": "...", "error": ""}
```
`kind`: `restore` | `verify` | `restore-test` | `recover`. `status`: `running` | `success` | `failed`.

---

## Recovery Kit

### `GET /v1/recovery-kit?destinationId=d1&includeCredentials=false`
Tanpa `destinationId` → tujuan utama jadwal pertama (atau satu-satunya tujuan).
```json
{
  "destinationId": "d1",
  "repository": "s3:https://s3.us-west-004.backblazeb2.com/backupbro-toko",
  "storageLabel": "Backblaze B2 · Object Lock 30 hari",
  "repoPassword": "tebing-mangga-7Q-sepatu-arus-41",
  "createdAt": "...", "hostname": "vps-toko-01",
  "includesCredentials": false,
  "text": "BACKUPBRO RECOVERY KIT\n...",   // isi file .txt siap unduh
  "filename": "backupbro-recovery-kit-vps-toko-01.txt"
}
```
Format teks:
```
BACKUPBRO RECOVERY KIT
Alamat backup: s3:https://s3.us-west-004.backblazeb2.com/backupbro-toko
Jenis storage: Backblaze B2 (Object Lock 30 hari)
Password backup: tebing-mangga-7Q-sepatu-arus-41
Dibuat: 15 Des 2026 dari vps-toko-01

Langkah restore: buat VM baru, pasang BackupBro, pilih "Pulihkan dari
backup yang sudah ada", lalu tempel seluruh isi file ini.

-----BEGIN BACKUPBRO KIT-----
<base64 JSON: {"v":1,"type":"s3","config":{...},"repoPassword":"...","hostname":"...","createdAt":"...","secrets":{...opsional}}>
-----END BACKUPBRO KIT-----
```

### `POST /v1/recovery-kit/confirm` → `{"confirmedAt": "..."}`

### `POST /v1/recovery-kit/email` body `{"includeCredentials": false}` → `{"ok": true}` (pakai SMTP di pengaturan notifikasi; `400 {"code":"smtp_not_configured"}` jika belum)

---

## Pulihkan ke VM baru

### `POST /v1/recover/parse`
Body `{"text": "<isi Recovery Kit>"}`. Respons:
```json
{"ok": true, "type": "s3", "config": {...}, "repository": "s3:...", "storageLabel": "Backblaze B2", "hostname": "vps-toko-01", "createdAt": "...", "hasCredentials": false, "needsSecrets": ["accessKeyId", "secretAccessKey"]}
```
`400 {"code": "invalid_kit"}` bila tidak terbaca. Parser menerima blok base64 maupun baris "Alamat backup:"/"Password backup:" saja.

### `POST /v1/recover/open`
Body `{"text": "...", "secrets": {"accessKeyId": "...", "secretAccessKey": "..."}}`. Engine membuka repository (`restic snapshots`), membaca `/backupbro/config.json` terbaru.
```json
{
  "ok": true,
  "jobs": [{"id": "j1", "name": "Website & database", "schedule": {"label": "Setiap hari, 02:00"}, "points": 31}],
  "points": 68,
  "latest": "...",
  "configFound": true
}
```

### `POST /v1/recover/import`
Body sama dengan `/recover/open`. Menyimpan tujuan + jadwal dari config (jadwal dibuat `enabled: false` sampai restore selesai), mengembalikan `{"destinationId": "d1", "jobIds": ["j1", "j2"]}`. Setelah itu panel memakai `/v1/jobs/:id/points` dan `/v1/restore` seperti biasa (`target: "original"`).

---

## Notifikasi

### `GET /v1/notifications` · `PUT /v1/notifications`
```json
{
  "telegram": {"enabled": true, "chatId": "123456", "mode": "all", "secretsSet": ["botToken"]},
  "email": {"enabled": true, "smtpHost": "smtp.gmail.com", "smtpPort": 587, "smtpUser": "me@gmail.com", "from": "me@gmail.com", "to": "me@gmail.com", "tls": "starttls", "mode": "failures", "secretsSet": ["smtpPassword"]},
  "discord": {"enabled": false, "mode": "failures", "secretsSet": []},          // secrets: webhookUrl
  "webhook": {"enabled": false, "url": "", "mode": "all", "secretsSet": []},    // secrets: secret (dikirim sebagai header X-BackupBro-Signature HMAC-SHA256)
  "healthchecks": {"enabled": true, "url": "https://hc-ping.com/3f1c…", "graceHours": 26, "lastPingAt": "...", "lastPingOk": true},
  "events": {"storageLow": true, "restoreTest": true}
}
```
`mode`: `all` | `failures`. Rahasia pada PUT: `{"secrets": {"telegram": {"botToken": "..."}, "email": {"smtpPassword": "..."}, "discord": {"webhookUrl": "..."}, "webhook": {"secret": "..."}}}`.

### `POST /v1/notifications/test` body `{"channel": "telegram"}` (kosong = semua yang aktif) → `{"results": [{"channel": "telegram", "ok": true, "error": ""}]}`

---

## Lanjutan

### `GET /v1/tasks?limit=20` → `{"tasks": [Task]}`
### `GET /v1/logs?lines=500` → `{"text": "..."}` (log engine)
