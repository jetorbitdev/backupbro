#!/bin/sh
# Pemasang BackupBro.
#   curl -fsSL https://raw.githubusercontent.com/jetorbitdev/backupbro/main/install.sh | sh
#
# Interaktif secara default. Untuk instalasi tanpa pertanyaan, isi variabel ini
# dan tambahkan BB_YES=1:
#   BB_ACCESS=local|domain|private|public   cara membuka panel (default local)
#   BB_PORT=8080                 port panel (default 9898 untuk public)
#   BB_DOMAIN=backup.contoh.com  untuk BB_ACCESS=domain
#   BB_BIND_IP=100.64.0.5        untuk BB_ACCESS=private
#   BB_PUBLIC_IP=203.0.113.7     untuk BB_ACCESS=public (default: dideteksi)
#   BB_INSTANCE=nama-vps         nama instance (default: hostname)
#   BB_ADMIN_USER=admin  BB_ADMIN_PASSWORD=...   (kosong = pakai kode setup di browser)
#   BB_RUNTIME=docker|native     Docker (default), atau langsung di sistem dengan
#                                systemd tanpa Docker
#   BB_SOURCE=auto|image|build   image jadi (native: binary rilis), atau build
#                                dari source di server ini
#   BB_REF=main                  branch/tag source
#   BB_SRC_DIR=/path/checkout   pakai source lokal, bukan unduhan GitHub (pengembangan)
#   BB_RELEASE_URL=https://…     native: folder berisi backupbro_linux_*.tar.gz dan
#                                SHA256SUMS, bukan rilis GitHub (mirror, pengujian)
#   BB_DIR=/opt/backupbro  BB_IMAGE=ghcr.io/jetorbitdev/backupbro:edge  TZ=Asia/Jakarta
#
# Bila BackupBro sudah terpasang, installer menawarkan update aplikasi
# (pengaturan tetap) atau ubah konfigurasi. Tanpa pertanyaan:
#   BB_ACTION=update        tarik image/binary/build source terbaru, pengaturan tetap
#   BB_ACTION=reconfigure   jalankan ulang semua langkah (default untuk BB_YES=1)
#   BB_FORCE=1              tetap update walau ada backup/restore yang berjalan
set -eu

BB_REPO="${BB_REPO:-jetorbitdev/backupbro}"
BB_DIR="${BB_DIR:-/opt/backupbro}"

# Alat untuk mode native, dipatok seperti di image. restic: samakan dengan
# Dockerfile. rclone: versi di Alpine image. Checksum dari rilis resmi.
# shellcheck disable=SC2034 # checksum dibaca lewat eval per arsitektur
{
  RESTIC_VERSION=0.20.0
  RESTIC_SHA256_amd64=0ccd9fa7885074a24603b051e01bf9bd8b5e45d6a1791e9d9887e9e9372107f7
  RESTIC_SHA256_arm64=1188daded239bccb5952a01d2ad33e77a0d3dc34f9d9fc1e7fdda618d44938ef
  RCLONE_VERSION=1.69.3
  RCLONE_SHA256_amd64=14c841f24de6dfb5b914900b345b02e6a00278ad20e7502041d856a4f1d4e221
  RCLONE_SHA256_arm64=c23f03c11931b2dd4c6ccc091a11ec508f1ca936cc8916ac69669be5b433941c
  CADDY_VERSION=2.11.9
  CADDY_SHA512_amd64=0e85544340290a16ce4bfb76fe7d65e9de1bf3a6e67f5ccfff30b30d27ea4c73e078077b7bf3e58ae60b6b12e44327705287059c775bca5782e8ee85ea7edd75
  CADDY_SHA512_arm64=9e5e76d7888542924de2c25353ae87c5f77e2a22c5b1198633cae13688922282e05383d142599205c88d8d80eee5e967d291214d7abce4835329a191b20dd6e0
}

say() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33mPerhatian:\033[0m %s\n' "$*"; }
die() { printf '\033[1;31mGagal:\033[0m %s\n' "$*" >&2; exit 1; }

# Pertanyaan dibaca dari /dev/tty supaya tetap jalan lewat `curl | sh`.
TTY=""
if [ -z "${BB_YES:-}" ] && (exec </dev/tty) 2>/dev/null; then TTY=/dev/tty; fi

ask() { # ask VAR "pertanyaan" default
  _var=$1 _q=$2 _def=$3 _ans=""
  if [ -n "$TTY" ]; then
    if [ -n "$_def" ]; then printf '%s [%s]: ' "$_q" "$_def" >/dev/tty; else printf '%s: ' "$_q" >/dev/tty; fi
    IFS= read -r _ans </dev/tty || _ans=""
  fi
  [ -n "$_ans" ] || _ans=$_def
  eval "$_var=\$_ans"
}

ask_secret() { # ask_secret VAR "pertanyaan"
  _var=$1 _q=$2 _ans=""
  printf '%s: ' "$_q" >/dev/tty
  stty -echo </dev/tty 2>/dev/null || true
  IFS= read -r _ans </dev/tty || _ans=""
  stty echo </dev/tty 2>/dev/null || true
  printf '\n' >/dev/tty
  eval "$_var=\$_ans"
}

confirm() { # confirm "pertanyaan" Y|N
  [ -n "$TTY" ] || return 0
  _def=$2
  if [ "$_def" = Y ]; then printf '%s (Y/n): ' "$1" >/dev/tty; else printf '%s (y/N): ' "$1" >/dev/tty; fi
  IFS= read -r _a </dev/tty || _a=""
  [ -n "$_a" ] || _a=$_def
  case "$_a" in [Yy]*) return 0 ;; *) return 1 ;; esac
}

port_in_use() {
  if command -v ss >/dev/null 2>&1; then
    ss -ltnH 2>/dev/null | awk '{print $4}' | grep -Eq "[:.]$1\$"
  elif command -v netstat >/dev/null 2>&1; then
    netstat -ltn 2>/dev/null | awk '{print $4}' | grep -Eq "[:.]$1\$"
  else
    return 1
  fi
}

# Port default: yang diberikan lewat BB_PORT, port lama bila mode aksesnya
# sama, selain itu default mode tersebut.
port_default() {
  if [ -n "${BB_PORT:-}" ]; then echo "$BB_PORT"
  elif [ "$PREV_ACCESS" = "$1" ] && [ -n "$PREV_PORT" ]; then echo "$PREV_PORT"
  else echo "$2"; fi
}

valid_port() { case "$1" in '' | *[!0-9]*) return 1 ;; esac; [ "$1" -ge 1 ] && [ "$1" -le 65535 ]; }

private_ips() {
  command -v ip >/dev/null 2>&1 || return 0
  ip -4 -o addr show 2>/dev/null | awk '{split($4, a, "/"); print $2, a[1]}' | while read -r dev addr; do
    case "$addr" in
      10.* | 192.168.* | 172.1[6-9].* | 172.2[0-9].* | 172.3[01].*) echo "$addr ($dev)" ;;
      100.6[4-9].* | 100.[7-9][0-9].* | 100.1[01][0-9].* | 100.12[0-7].*) echo "$addr ($dev)" ;;
    esac
  done
}

# Cek tanpa Docker apakah image bisa ditarik tanpa login.
image_available() {
  case "$1" in
    ghcr.io/*) ;;
    *) command -v docker >/dev/null 2>&1 && docker manifest inspect "$1" >/dev/null 2>&1; return ;;
  esac
  _ref=${1#ghcr.io/} _name=${_ref%:*} _tag=${_ref##*:}
  _tok=$(curl -fsS --max-time 8 "https://ghcr.io/token?scope=repository:$_name:pull" 2>/dev/null | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
  [ -n "$_tok" ] || return 1
  curl -fsS --max-time 8 -o /dev/null -H "Authorization: Bearer $_tok" \
    -H "Accept: application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json" \
    "https://ghcr.io/v2/$_name/manifests/$_tag" 2>/dev/null
}

# Tag image mengikuti CI: main → edge, tag rilis v1.2.3 → 1.2.3.
image_for_ref() {
  case "$1" in
    main) echo "ghcr.io/jetorbitdev/backupbro:edge" ;;
    v[0-9]*) echo "ghcr.io/jetorbitdev/backupbro:${1#v}" ;;
    *) echo "ghcr.io/jetorbitdev/backupbro:latest" ;;
  esac
}

# Commit terbaru BB_REF di GitHub (kosong bila API tidak terjangkau).
ref_sha() {
  curl -fsS --max-time 8 -H 'Accept: application/vnd.github.sha' \
    "https://api.github.com/repos/$BB_REPO/commits/$BB_REF" 2>/dev/null | grep -E '^[0-9a-f]{40}$' || true
}

public_ip() {
  curl -fsS4 --max-time 4 https://api.ipify.org 2>/dev/null ||
    curl -fsS4 --max-time 4 https://ifconfig.me 2>/dev/null || true
}

# ---------------------------------------------------------------- pemeriksaan

[ "$(id -u)" -eq 0 ] || die "jalankan sebagai root (sudo sh install.sh)."
command -v curl >/dev/null 2>&1 || die "butuh curl."

EXISTING="" PREV_ACCESS="" PREV_PORT="" PREV_IMAGE="" PREV_URL="" PREV_RUNTIME=""
if [ -f "$BB_DIR/.env" ]; then
  EXISTING=1
  # Nilai lama jadi default saat installer dijalankan ulang; variabel yang
  # diberikan langsung saat menjalankan installer tetap menang.
  while IFS='=' read -r _k _v; do
    case "$_k" in
      BB_ACCESS) PREV_ACCESS=$_v; [ -n "${BB_ACCESS:-}" ] || BB_ACCESS=$_v ;;
      BB_PORT) PREV_PORT=$_v ;;
      BB_IMAGE) PREV_IMAGE=$_v ;;
      BB_RUNTIME) PREV_RUNTIME=$_v ;;
      BB_PUBLIC_URL) PREV_URL=$_v ;;
      BB_DOMAIN | BB_HOSTNAME | BB_SOURCE | BB_REF | TZ) eval "[ -n \"\${$_k:-}\" ] || $_k=\$_v" ;;
      BB_LISTEN) [ -n "${BB_BIND_IP:-}" ] || BB_BIND_IP=${_v%:*} ;;
      BB_TLS_HOSTS) [ -n "${BB_PUBLIC_IP:-}" ] || BB_PUBLIC_IP=${_v%%,*} ;;
    esac
  done <"$BB_DIR/.env"
fi
# Instalasi lama tanpa BB_RUNTIME memakai Docker.
[ -z "$EXISTING" ] || PREV_RUNTIME=${PREV_RUNTIME:-docker}
BB_REF="${BB_REF:-main}"
BB_IMAGE_DEFAULT=$(image_for_ref "$BB_REF")
RAW="https://raw.githubusercontent.com/$BB_REPO/$BB_REF"

# ---------------------------------------------------------------- langkah bersama
# Dipakai instalasi/ubah konfigurasi dan update. Variabel global: SOURCE
# (image|build), IMAGE, USE_CADDY, BUILD_VERSION, SRC_REF.

# Versi untuk build dari source: ref plus commit pendek (main-1a2b3c4), atau
# tag rilis apa adanya. Source diunduh dari commit yang sama.
resolve_build_version() {
  SRC_REF=$BB_REF BUILD_VERSION=$BB_REF
  [ -z "${BB_SRC_DIR:-}" ] || { BUILD_VERSION="$BB_REF-lokal"; return 0; }
  case "$BB_REF" in v[0-9]*) return 0 ;; esac
  _sha=$(ref_sha)
  [ -n "$_sha" ] || return 0
  SRC_REF=$_sha
  BUILD_VERSION="$BB_REF-$(printf '%s' "$_sha" | cut -c1-7)"
}

fetch_compose() {
  if [ -n "${BB_SRC_DIR:-}" ]; then
    cp "$BB_SRC_DIR/docker-compose.yml" docker-compose.yml
  else
    say "Mengunduh docker-compose.yml ($BB_REF)"
    curl -fsSL "$RAW/docker-compose.yml" -o docker-compose.yml.new || die "gagal mengunduh docker-compose.yml"
    mv docker-compose.yml.new docker-compose.yml
  fi
}

fetch_source() { # fetch_source FOLDER-KOSONG
  if [ -n "${BB_SRC_DIR:-}" ]; then
    say "Menyalin source dari $BB_SRC_DIR"
    (cd "$BB_SRC_DIR" && tar -cf - --exclude=./.git --exclude='*/node_modules' --exclude=./design .) | tar -xf - -C "$1"
  else
    say "Mengunduh source $BB_REPO ($BUILD_VERSION)"
    curl -fsSL "https://github.com/$BB_REPO/archive/$SRC_REF.tar.gz" | tar -xz --strip-components=1 -C "$1" || die "gagal mengunduh source."
  fi
}

prepare_source() {
  if [ "$SOURCE" != build ]; then
    rm -f docker-compose.override.yml
    return 0
  fi
  MEM_KB=$(awk '/MemTotal/{print $2}' /proc/meminfo 2>/dev/null || echo 0)
  if [ "${MEM_KB:-0}" -lt 1500000 ]; then
    warn "RAM kurang dari 1,5 GB. Build bisa gagal kehabisan memori; tambahkan swap bila perlu."
  fi
  rm -rf src.new && mkdir src.new
  fetch_source src.new
  rm -rf src && mv src.new src
  cat > docker-compose.override.yml <<EOF
# Dibuat install.sh: build image dari ./src, bukan menarik dari registry.
services:
  backupbro:
    image: backupbro:local
    build:
      context: ./src
      args: { VERSION: "$BUILD_VERSION" }
EOF
}

build_or_pull() {
  # Image lama dihapus setelah container baru jalan, supaya disk VPS kecil
  # tidak penuh oleh image bekas tiap update.
  OLD_IMAGE_ID=$(docker inspect -f '{{.Image}}' backupbro 2>/dev/null || true)
  if [ "$SOURCE" = build ]; then
    say "Build image (beberapa menit)"
    docker compose build backupbro || die "build gagal."
  else
    say "Menarik image $IMAGE"
    docker compose pull backupbro || die "gagal menarik image $IMAGE."
    [ -z "$USE_CADDY" ] || docker compose pull caddy
  fi
}

start_and_wait() {
  say "Menjalankan BackupBro"
  docker compose up -d --remove-orphans
  say "Menunggu engine siap…"
  _i=0
  until docker compose exec -T backupbro test -S /data/run/engine.sock 2>/dev/null; do
    _i=$((_i + 1))
    [ $_i -lt 60 ] || die "engine tidak kunjung siap. Lihat: cd $BB_DIR && docker compose logs backupbro"
    sleep 1
  done
  _new=$(docker inspect -f '{{.Image}}' backupbro 2>/dev/null || true)
  if [ -n "$OLD_IMAGE_ID" ] && [ "$OLD_IMAGE_ID" != "$_new" ]; then
    docker image rm "$OLD_IMAGE_ID" >/dev/null 2>&1 || true
  fi
}

running_version() { docker compose exec -T backupbro bbengine version 2>/dev/null | tr -d '\r' || true; }

# Backup/restore yang sedang berjalan, dibaca dari socket engine di host.
# Kosong bila tidak ada atau engine tidak bisa ditanya.
busy_work() {
  _sock="$BB_DIR/data/run/engine.sock" _tok=""
  [ -S "$_sock" ] && [ -r "$BB_DIR/data/engine.token" ] || return 0
  _tok=$(tr -d ' \n\r' <"$BB_DIR/data/engine.token")
  _runs=$(curl -fsS --max-time 5 --unix-socket "$_sock" -H "X-Engine-Token: $_tok" "http://engine/v1/runs?limit=50" 2>/dev/null | grep -o '"status":"running"' | wc -l | tr -d ' ')
  _tasks=$(curl -fsS --max-time 5 --unix-socket "$_sock" -H "X-Engine-Token: $_tok" "http://engine/v1/tasks?limit=50" 2>/dev/null | grep -o '"status":"running"' | wc -l | tr -d ' ')
  [ "${_runs:-0}" -eq 0 ] || echo "$_runs backup"
  [ "${_tasks:-0}" -eq 0 ] || echo "$_tasks tugas (restore, cek, atau prune)"
}

# ---------------------------------------------------------------- native (tanpa Docker)
# Binary di $BB_DIR/bin, service systemd backupbro (dan backupbro-caddy untuk
# akses domain). Variabel global: ARCH, SOURCE (release|build), USE_CADDY.

host_arch() {
  case "$(uname -m)" in
    x86_64 | amd64) echo amd64 ;;
    aarch64 | arm64) echo arm64 ;;
  esac
}

# Alasan mode native tidak bisa dipakai di server ini; kosong bila bisa.
native_blocker() {
  [ -n "$(host_arch)" ] || { echo "arsitektur $(uname -m) belum didukung, hanya x86_64 dan arm64"; return 0; }
  [ -d /run/systemd/system ] || { echo "butuh systemd"; return 0; }
  # Binary panel dibuild untuk glibc; Alpine (musl) tetap memakai Docker.
  getconf GNU_LIBC_VERSION >/dev/null 2>&1 || ldd --version 2>&1 | grep -qiE 'glibc|gnu libc' ||
    echo "butuh glibc (Debian, Ubuntu, RHEL, dan sejenisnya)"
}

native_active() { command -v systemctl >/dev/null 2>&1 && systemctl is-active -q backupbro 2>/dev/null; }
docker_active() { command -v docker >/dev/null 2>&1 && docker ps --format '{{.Names}}' 2>/dev/null | grep -qx backupbro; }

# Caddy milik BackupBro sendiri tidak dihitung sebagai pemakai port 80/443.
own_caddy_active() {
  { command -v docker >/dev/null 2>&1 && docker ps --format '{{.Names}}' 2>/dev/null | grep -qx backupbro-caddy; } ||
    { command -v systemctl >/dev/null 2>&1 && systemctl is-active -q backupbro-caddy 2>/dev/null; }
}

# Rilis GitHub: main → edge (diperbarui CI tiap push), tag v1.2.3 → v1.2.3.
release_tag() {
  [ -z "${BB_RELEASE_URL:-}" ] || { echo "$BB_RELEASE_URL"; return 0; }
  case "$BB_REF" in
    main) echo edge ;;
    v[0-9]*) echo "$BB_REF" ;;
  esac
}
release_url() {
  if [ -n "${BB_RELEASE_URL:-}" ]; then echo "${BB_RELEASE_URL%/}/$1"; else echo "https://github.com/$BB_REPO/releases/download/$(release_tag)/$1"; fi
}
release_label() {
  if [ -n "${BB_RELEASE_URL:-}" ]; then echo "binary dari $BB_RELEASE_URL"; else echo "binary rilis $(release_tag) dari github.com/$BB_REPO"; fi
}
release_available() {
  [ -n "$(release_tag)" ] && curl -fsSLI --max-time 10 -o /dev/null "$(release_url "backupbro_linux_$ARCH.tar.gz")" 2>/dev/null
}

native_version() { "$BB_DIR/bin/bbengine" version 2>/dev/null || true; }

PKG=""
if command -v apt-get >/dev/null 2>&1; then PKG=apt
elif command -v dnf >/dev/null 2>&1; then PKG=dnf
elif command -v yum >/dev/null 2>&1; then PKG=yum
fi

# Paket penyedia sebuah perintah.
pkg_for() {
  case "$PKG:$1" in
    *:tar) echo tar ;;
    *:bunzip2) echo bzip2 ;;
    *:unzip) echo unzip ;;
    *:sha256sum | *:sha512sum) echo coreutils ;;
    *:ionice) echo util-linux ;;
    apt:ssh) echo openssh-client ;;
    *:ssh) echo openssh-clients ;;
    apt:sqlite3) echo sqlite3 ;;
    *:sqlite3) echo sqlite ;;
    apt:mysqldump) echo mariadb-client ;;
    *:mysqldump) echo mariadb ;;
    apt:pg_dump) echo postgresql-client ;;
    *:pg_dump) echo postgresql ;;
  esac
}

# --no-remove: jangan pernah mencopot paket lain (misalnya MySQL server yang
# bentrok dengan mariadb-client) demi memasang alat BackupBro.
pkg_install() {
  case "$PKG" in
    apt) DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends --no-remove "$@" ;;
    dnf | yum) "$PKG" install -y -q "$@" ;;
    *) return 1 ;;
  esac
}

# Alat pendukung dari paket distro, hanya yang belum ada. Klien database
# opsional: bila gagal, template terkait tampil tidak tersedia di panel.
native_packages() {
  _core="" _opt=""
  for _c in tar bunzip2 unzip sha256sum; do
    command -v "$_c" >/dev/null 2>&1 || _core="$_core $(pkg_for "$_c")"
  done
  if [ -n "$USE_CADDY" ] && ! command -v sha512sum >/dev/null 2>&1; then _core="$_core $(pkg_for sha512sum)"; fi
  for _c in ssh sqlite3 ionice; do
    command -v "$_c" >/dev/null 2>&1 || _opt="$_opt $(pkg_for "$_c")"
  done
  command -v mysqldump >/dev/null 2>&1 || command -v mariadb-dump >/dev/null 2>&1 || _opt="$_opt $(pkg_for mysqldump)"
  command -v pg_dump >/dev/null 2>&1 || _opt="$_opt $(pkg_for pg_dump)"
  # shellcheck disable=SC2086
  _core=$(printf '%s\n' $_core | sort -u | tr '\n' ' ' | sed 's/ *$//')
  _opt=$(printf '%s' "$_opt" | sed 's/^ *//')
  [ -n "$_core$_opt" ] || return 0

  if [ -z "$PKG" ]; then
    [ -z "$_core" ] || die "pasang dulu paket: $_core"
    warn "pengelola paket tidak dikenali. Pasang manual bila perlu: $_opt"
    return 0
  fi
  [ "$PKG" != apt ] || apt_preflight "paket pendukung BackupBro"
  if [ -n "$_core" ]; then
    say "Memasang paket: $_core"
    # shellcheck disable=SC2086
    pkg_install $_core || die "gagal memasang paket: $_core"
  fi
  for _p in $_opt; do
    say "Memasang $_p"
    pkg_install "$_p" >/dev/null 2>&1 || warn "$_p tidak terpasang. Fitur yang membutuhkannya tampil tidak tersedia di panel."
  done
}

fetch_verified() { # fetch_verified URL FILE sha256|sha512 CHECKSUM
  curl -fsSL --retry 2 "$1" -o "$2" || die "gagal mengunduh $1"
  echo "$4  $2" | "${3}sum" -c - >/dev/null 2>&1 || { rm -f "$2"; die "checksum $1 tidak cocok."; }
}

# Ganti binary lewat rename supaya proses yang sedang berjalan tidak terganggu.
put_bin() { # put_bin FILE NAMA
  cp "$1" "$BB_DIR/bin/.$2.new" && chmod 0755 "$BB_DIR/bin/.$2.new" && mv -f "$BB_DIR/bin/.$2.new" "$BB_DIR/bin/$2"
}

# restic, rclone, dan Caddy (bila dipakai) versi patokan. Yang sudah sesuai
# versinya tidak diunduh ulang.
native_tools() {
  _t=$(mktemp -d)
  mkdir -p "$BB_DIR/bin"
  if ! "$BB_DIR/bin/restic" version 2>/dev/null | grep -q "^restic $RESTIC_VERSION "; then
    say "Mengunduh restic $RESTIC_VERSION"
    eval "_sum=\$RESTIC_SHA256_$ARCH"
    fetch_verified "https://github.com/restic/restic/releases/download/v$RESTIC_VERSION/restic_${RESTIC_VERSION}_linux_$ARCH.bz2" "$_t/restic.bz2" sha256 "$_sum"
    { bunzip2 "$_t/restic.bz2" && put_bin "$_t/restic" restic; } || die "gagal memasang restic."
  fi
  if ! "$BB_DIR/bin/rclone" version 2>/dev/null | grep -q "^rclone v$RCLONE_VERSION\$"; then
    say "Mengunduh rclone $RCLONE_VERSION"
    eval "_sum=\$RCLONE_SHA256_$ARCH"
    fetch_verified "https://downloads.rclone.org/v$RCLONE_VERSION/rclone-v$RCLONE_VERSION-linux-$ARCH.zip" "$_t/rclone.zip" sha256 "$_sum"
    { unzip -q -j "$_t/rclone.zip" "*/rclone" -d "$_t" && put_bin "$_t/rclone" rclone; } || die "gagal memasang rclone."
  fi
  if [ -n "$USE_CADDY" ] && ! "$BB_DIR/bin/caddy" version 2>/dev/null | grep -q "^v$CADDY_VERSION "; then
    say "Mengunduh Caddy $CADDY_VERSION"
    eval "_sum=\$CADDY_SHA512_$ARCH"
    fetch_verified "https://github.com/caddyserver/caddy/releases/download/v$CADDY_VERSION/caddy_${CADDY_VERSION}_linux_$ARCH.tar.gz" "$_t/caddy.tar.gz" sha512 "$_sum"
    { tar -xzf "$_t/caddy.tar.gz" -C "$_t" caddy && put_bin "$_t/caddy" caddy; } || die "gagal memasang Caddy."
  fi
  rm -rf "${_t:?}"
}

native_tools_current() {
  "$BB_DIR/bin/restic" version 2>/dev/null | grep -q "^restic $RESTIC_VERSION " &&
    "$BB_DIR/bin/rclone" version 2>/dev/null | grep -q "^rclone v$RCLONE_VERSION\$" &&
    { [ -z "$USE_CADDY" ] || "$BB_DIR/bin/caddy" version 2>/dev/null | grep -q "^v$CADDY_VERSION "; }
}

native_can_build() { command -v go >/dev/null 2>&1 && command -v bun >/dev/null 2>&1; }

# bbengine dan bbpanel ke folder $1: dari rilis GitHub, atau build source di
# server ini (butuh Go dan Bun).
native_fetch_app() {
  if [ "$SOURCE" = release ]; then
    _f="backupbro_linux_$ARCH.tar.gz"
    say "Mengunduh BackupBro $(release_tag) ($ARCH)"
    curl -fsSL --retry 2 "$(release_url SHA256SUMS)" -o "$1/SHA256SUMS" || die "gagal mengunduh $(release_url SHA256SUMS)"
    curl -fsSL --retry 2 "$(release_url "$_f")" -o "$1/$_f" || die "gagal mengunduh $(release_url "$_f")"
    _sum=$(awk -v f="$_f" '$2 == f || $2 == "*" f { print $1 }' "$1/SHA256SUMS")
    if [ -z "$_sum" ] || ! echo "$_sum  $1/$_f" | sha256sum -c - >/dev/null 2>&1; then
      die "checksum $_f tidak cocok. Rilis mungkin sedang diperbarui; coba lagi beberapa menit lagi."
    fi
    tar -xzf "$1/$_f" -C "$1" bbengine bbpanel || die "arsip $_f rusak."
    return 0
  fi
  native_can_build || die "binary siap pakai untuk $BB_REF tidak tersedia, dan build di server ini butuh Go 1.25+ dan Bun 1.3+. Pasang keduanya, atau pilih Docker."
  mkdir "$1/src"
  fetch_source "$1/src"
  say "Build engine (Go)"
  (cd "$1/src/engine" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$BUILD_VERSION" -o "$1/bbengine" ./cmd/bbengine) ||
    die "build engine gagal."
  say "Build panel (Bun)"
  (cd "$1/src/panel" && bun install --frozen-lockfile --production >/dev/null &&
    bun build ./src/index.tsx --compile --minify --sourcemap=none \
      --define "process.env.BB_VERSION='$BUILD_VERSION'" --outfile "$1/bbpanel" >/dev/null) || die "build panel gagal."
}

write_units() {
  cat >/etc/systemd/system/backupbro.service <<EOF
# Dibuat install.sh. Jalankan ulang installer untuk mengubah pengaturan.
# Tambahan sendiri taruh lewat: systemctl edit backupbro
[Unit]
Description=BackupBro, panel backup berbasis restic
After=network-online.target
Wants=network-online.target

[Service]
Environment=PATH=$BB_DIR/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
Environment=BB_RUNTIME=native BB_DATA=$BB_DIR/data BB_HOST_ROOT=/ BB_PANEL_BIN=$BB_DIR/bin/bbpanel
Environment=RESTIC_BIN=$BB_DIR/bin/restic RCLONE_BIN=$BB_DIR/bin/rclone RESTIC_CACHE_DIR=$BB_DIR/data/cache GOMEMLIMIT=96MiB
EnvironmentFile=$BB_DIR/.env
ExecStart=$BB_DIR/bin/bbengine serve
Restart=always
RestartSec=5
TimeoutStopSec=30
# Sama dengan batas container: aman untuk VPS 1 GB.
MemoryMax=512M
CPUQuota=100%

[Install]
WantedBy=multi-user.target
EOF
  if [ -n "$USE_CADDY" ]; then
    # Data Caddy di $BB_DIR/caddy/caddy, sama dengan susunan container, jadi
    # sertifikat tetap terpakai saat pindah dari Docker.
    cat >/etc/systemd/system/backupbro-caddy.service <<EOF
# Dibuat install.sh: HTTPS otomatis untuk panel BackupBro.
[Unit]
Description=Caddy untuk panel BackupBro
After=network-online.target backupbro.service
Wants=network-online.target

[Service]
Environment=XDG_DATA_HOME=$BB_DIR/caddy XDG_CONFIG_HOME=$BB_DIR/caddy/config
ExecStart=$BB_DIR/bin/caddy run --config $BB_DIR/Caddyfile --adapter caddyfile
ExecReload=$BB_DIR/bin/caddy reload --config $BB_DIR/Caddyfile --adapter caddyfile --force
Restart=on-failure
MemoryMax=128M

[Install]
WantedBy=multi-user.target
EOF
  fi
  systemctl daemon-reload
}

native_start_and_wait() {
  say "Menjalankan service backupbro"
  systemctl enable -q backupbro
  systemctl restart backupbro
  say "Menunggu engine siap…"
  _i=0
  until BB_DATA="$BB_DIR/data" "$BB_DIR/bin/bbengine" healthcheck >/dev/null 2>&1; do
    _i=$((_i + 1))
    [ $_i -lt 60 ] || die "engine tidak kunjung siap. Lihat: journalctl -u backupbro -n 50"
    sleep 1
  done
  if [ -n "$USE_CADDY" ]; then
    systemctl enable -q backupbro-caddy
    systemctl restart backupbro-caddy
  elif [ -f /etc/systemd/system/backupbro-caddy.service ]; then
    systemctl disable -q --now backupbro-caddy 2>/dev/null || true
    rm -f /etc/systemd/system/backupbro-caddy.service
    systemctl daemon-reload
  fi
}

# Pindah dari Docker: container dihentikan dan image-nya dihapus. Data di
# $BB_DIR/data dipakai apa adanya oleh service.
remove_docker_install() {
  command -v docker >/dev/null 2>&1 || return 0
  _img=$(docker inspect -f '{{.Image}}' backupbro 2>/dev/null || true)
  if docker ps -a --format '{{.Names}}' 2>/dev/null | grep -qxE 'backupbro|backupbro-caddy'; then
    say "Menghentikan container Docker BackupBro"
    docker rm -f backupbro backupbro-caddy >/dev/null 2>&1 || true
  fi
  [ -z "$_img" ] || docker image rm "$_img" >/dev/null 2>&1 || true
  rm -rf "${BB_DIR:?}/docker-compose.yml" "${BB_DIR:?}/docker-compose.override.yml" "${BB_DIR:?}/src"
}

# Pindah ke Docker: service dan binary native dihapus.
remove_native_install() {
  [ -f /etc/systemd/system/backupbro.service ] || [ -d "$BB_DIR/bin" ] || return 0
  say "Menghentikan service backupbro"
  for _u in backupbro backupbro-caddy; do
    [ ! -f "/etc/systemd/system/$_u.service" ] || systemctl disable -q --now "$_u" 2>/dev/null || true
  done
  rm -f /etc/systemd/system/backupbro.service /etc/systemd/system/backupbro-caddy.service
  systemctl daemon-reload 2>/dev/null || true
  rm -rf "${BB_DIR:?}/bin"
}

do_update_native() {
  _why=$(native_blocker)
  [ -z "$_why" ] || die "mode native tidak bisa dipakai di server ini: $_why"
  cd "$BB_DIR"
  ARCH=$(host_arch)
  USE_CADDY=""
  [ ! -f /etc/systemd/system/backupbro-caddy.service ] || USE_CADDY=1
  SOURCE="${BB_SOURCE:-auto}"
  case "$SOURCE" in image) SOURCE=release ;; esac
  if [ "$SOURCE" = auto ]; then
    if release_available; then SOURCE=release; else SOURCE=build; fi
  fi
  case "$SOURCE" in release | build) ;; *) die "BB_SOURCE tidak dikenal: $SOURCE" ;; esac

  CURRENT=$(native_version)
  if [ "$SOURCE" = build ]; then
    resolve_build_version
    SOURCE_LABEL="build source $BB_REPO $BUILD_VERSION di server ini"
  else
    SOURCE_LABEL="$(release_label) ($ARCH)"
  fi

  cat <<EOF

Update BackupBro
  Folder   : $BB_DIR
  Instance : ${BB_HOSTNAME:-?}
  Akses    : ${PREV_URL:-localhost port ${PREV_PORT:-?}}
  Jalan    : service systemd, tanpa Docker
  Versi    : ${CURRENT:-tidak terbaca}
  Source   : $SOURCE_LABEL
EOF
  if [ "$SOURCE" = build ] && [ -n "$CURRENT" ] && [ "$CURRENT" = "$BUILD_VERSION" ] && [ -z "${BB_SRC_DIR:-}" ] && native_tools_current; then
    echo
    echo "Sudah versi terbaru ($CURRENT)."
    confirm "Build ulang tetap?" N || exit 0
  fi
  echo
  confirm "Lanjutkan update?" Y || { echo "Dibatalkan."; exit 0; }
  echo

  _new=$(mktemp -d)
  native_fetch_app "$_new"
  NEW=$("$_new/bbengine" version 2>/dev/null || true)
  if [ "$SOURCE" = release ] && [ -n "$NEW" ] && [ "$NEW" = "$CURRENT" ] && native_tools_current; then
    rm -rf "${_new:?}"
    echo "BackupBro sudah versi terbaru ($CURRENT)."
    exit 0
  fi

  BUSY=$(busy_work)
  if [ -n "$BUSY" ]; then
    echo
    warn "sedang berjalan:"
    printf '%s\n' "$BUSY" | sed 's/^/  - /'
    echo "  Update me-restart service, jadi pekerjaan itu terputus dan harus diulang."
    if [ -n "$TTY" ]; then
      confirm "Tetap update sekarang?" N || { rm -rf "${_new:?}"; echo "Dibatalkan. Jalankan lagi setelah selesai."; exit 0; }
    elif [ -z "${BB_FORCE:-}" ]; then
      rm -rf "${_new:?}"
      die "ada pekerjaan yang berjalan. Ulangi setelah selesai, atau tambahkan BB_FORCE=1."
    fi
  fi

  native_tools
  { put_bin "$_new/bbengine" bbengine && put_bin "$_new/bbpanel" bbpanel; } || die "gagal memasang binary baru."
  rm -rf "${_new:?}"
  write_units
  native_start_and_wait

  echo
  echo "BackupBro diperbarui: ${CURRENT:-?} → $(native_version)"
  echo "Panel: ${PREV_URL:-http://127.0.0.1:${PREV_PORT:-?} (lewat SSH tunnel)}"
  echo "Log  : journalctl -u backupbro -f"
}

# ---------------------------------------------------------------- update

do_update() {
  command -v docker >/dev/null 2>&1 || die "Docker tidak ditemukan. Pilih ubah konfigurasi untuk memasang ulang."
  docker compose version >/dev/null 2>&1 || die "butuh Docker Compose v2 (docker compose)."
  cd "$BB_DIR"

  USE_CADDY=""
  grep -q '^COMPOSE_PROFILES=.*domain' .env && USE_CADDY=1
  WAS_BUILD=""
  [ -f docker-compose.override.yml ] && WAS_BUILD=1
  IMAGE="${BB_IMAGE:-}"
  if [ -z "$IMAGE" ]; then
    case "$PREV_IMAGE" in '' | backupbro:local) IMAGE=$BB_IMAGE_DEFAULT ;; *) IMAGE=$PREV_IMAGE ;; esac
  fi
  SOURCE="${BB_SOURCE:-auto}"
  case "$SOURCE" in release) SOURCE=image ;; esac
  if [ "$SOURCE" = auto ]; then
    if image_available "$IMAGE"; then SOURCE=image; else SOURCE=build; fi
  fi
  case "$SOURCE" in image | build) ;; *) die "BB_SOURCE tidak dikenal: $SOURCE" ;; esac

  CURRENT=$(running_version)
  if [ "$SOURCE" = build ]; then
    resolve_build_version
    SOURCE_LABEL="build source $BB_REPO $BUILD_VERSION di server ini"
  else
    SOURCE_LABEL="image $IMAGE"
  fi

  cat <<EOF

Update BackupBro
  Folder   : $BB_DIR
  Instance : ${BB_HOSTNAME:-?}
  Akses    : ${PREV_URL:-localhost port ${PREV_PORT:-?}}
  Versi    : ${CURRENT:-container tidak berjalan}
  Source   : $SOURCE_LABEL
EOF
  if [ -n "$WAS_BUILD" ] && [ "$SOURCE" = image ]; then
    echo "  Image siap pakai kini tersedia; beralih dari build di server ke image (lebih cepat, hemat RAM)."
  elif [ -z "$WAS_BUILD" ] && [ "$SOURCE" = build ]; then
    warn "image $IMAGE tidak bisa ditarik; update dilakukan dengan build dari source."
  fi

  if [ "$SOURCE" = build ] && [ -n "$CURRENT" ] && [ "$CURRENT" = "$BUILD_VERSION" ] && [ -z "${BB_SRC_DIR:-}" ]; then
    echo
    echo "Sudah versi terbaru ($CURRENT)."
    confirm "Build ulang tetap?" N || exit 0
  fi

  BUSY=$(busy_work)
  if [ -n "$BUSY" ]; then
    echo
    warn "sedang berjalan:"
    printf '%s\n' "$BUSY" | sed 's/^/  - /'
    echo "  Update me-restart container, jadi pekerjaan itu terputus dan harus diulang."
    if [ -n "$TTY" ]; then
      confirm "Tetap update sekarang?" N || { echo "Dibatalkan. Jalankan lagi setelah selesai."; exit 0; }
    elif [ -z "${BB_FORCE:-}" ]; then
      die "ada pekerjaan yang berjalan. Ulangi setelah selesai, atau tambahkan BB_FORCE=1."
    fi
  fi
  echo
  confirm "Lanjutkan update?" Y || { echo "Dibatalkan."; exit 0; }
  echo

  fetch_compose
  prepare_source
  # BB_IMAGE di .env mengikuti source yang dipakai sekarang.
  if [ "$SOURCE" = build ]; then _img=backupbro:local; else _img=$IMAGE; fi
  if grep -q '^BB_IMAGE=' .env; then
    sed -i "s|^BB_IMAGE=.*|BB_IMAGE=$_img|" .env
  else
    echo "BB_IMAGE=$_img" >>.env
  fi
  build_or_pull
  start_and_wait

  NEW=$(running_version)
  echo
  if [ -n "$OLD_IMAGE_ID" ] && [ "$OLD_IMAGE_ID" = "$(docker inspect -f '{{.Image}}' backupbro 2>/dev/null)" ]; then
    echo "BackupBro sudah versi terbaru ($NEW)."
  else
    echo "BackupBro diperbarui: ${CURRENT:-?} → ${NEW:-?}"
  fi
  echo "Panel: ${PREV_URL:-http://127.0.0.1:${PREV_PORT:-?} (lewat SSH tunnel)}"
  echo "Log  : cd $BB_DIR && docker compose logs -f backupbro"
}

# ---------------------------------------------------------------- pilihan

ACTION="${BB_ACTION:-}"
case "$ACTION" in '' | update | reconfigure) ;; *) die "BB_ACTION tidak dikenal: $ACTION (update|reconfigure)" ;; esac
if [ -n "$EXISTING" ] && [ -z "$ACTION" ]; then
  if [ -n "$TTY" ]; then
    if [ "$PREV_RUNTIME" = native ]; then
      _ver=$(native_version)
      _run="service systemd, tanpa Docker"
    else
      _ver=$(cd "$BB_DIR" && command -v docker >/dev/null 2>&1 && running_version || true)
      _run="container Docker"
    fi
    cat >/dev/tty <<EOF

BackupBro sudah terpasang di $BB_DIR
  Instance : ${BB_HOSTNAME:-?}
  Akses    : ${PREV_URL:-localhost port ${PREV_PORT:-?}}
  Jalan    : $_run
  Versi    : ${_ver:-tidak berjalan}

Apa yang ingin dilakukan?
  1) Update aplikasi ke versi terbaru. Pengaturan, data, dan akun tetap.
  2) Ubah konfigurasi: cara jalan (Docker atau tanpa Docker), cara akses, port,
     nama instance, atau password admin.
  3) Batal
EOF
    while :; do
      ask ACT_CHOICE "Pilih" 1
      case "$ACT_CHOICE" in 1) ACTION=update; break ;; 2) ACTION=reconfigure; break ;; 3) echo "Dibatalkan." >/dev/tty; exit 0 ;; esac
      echo "Pilih 1, 2, atau 3." >/dev/tty
    done
  else
    ACTION=reconfigure
  fi
fi
if [ "$ACTION" = update ]; then
  [ -n "$EXISTING" ] || die "BB_ACTION=update butuh instalasi yang sudah ada di $BB_DIR."
  if [ "$PREV_RUNTIME" = native ]; then do_update_native; else do_update; fi
  exit 0
fi

# ---------------------------------------------------------------- pertanyaan

NATIVE_BLOCK=$(native_blocker)
RUNTIME="${BB_RUNTIME:-${PREV_RUNTIME:-docker}}"
case "$RUNTIME" in docker | native) ;; *) die "BB_RUNTIME tidak dikenal: $RUNTIME (docker|native)" ;; esac
if [ -n "$TTY" ]; then
  cat >/dev/tty <<'EOF'

Bagaimana BackupBro dijalankan?
  1) Docker (disarankan). Satu container berisi semua alat dengan versi yang
     sudah diuji. Docker dipasang otomatis bila belum ada.
  2) Langsung di sistem dengan systemd, tanpa Docker. Lebih ringan; klien
     database memakai paket distro.
EOF
  [ -z "$NATIVE_BLOCK" ] || echo "     Pilihan 2 tidak tersedia di server ini: $NATIVE_BLOCK." >/dev/tty
  _def=1
  [ "$RUNTIME" != native ] || _def=2
  while :; do
    ask RT_CHOICE "Pilih" "$_def"
    case "$RT_CHOICE" in
      1) RUNTIME=docker; break ;;
      2) if [ -z "$NATIVE_BLOCK" ]; then RUNTIME=native; break; fi
         echo "Mode tanpa Docker tidak tersedia: $NATIVE_BLOCK." >/dev/tty ;;
      *) echo "Pilih 1 atau 2." >/dev/tty ;;
    esac
  done
fi
[ "$RUNTIME" != native ] || [ -z "$NATIVE_BLOCK" ] || die "mode tanpa Docker tidak bisa dipakai di server ini: $NATIVE_BLOCK"

ACCESS_DEFAULT=1
case "${BB_ACCESS:-local}" in domain) ACCESS_DEFAULT=2 ;; private) ACCESS_DEFAULT=3 ;; public) ACCESS_DEFAULT=4 ;; esac

if [ -n "$TTY" ]; then
  cat >/dev/tty <<'EOF'

Dari mana panel BackupBro dibuka?
  1) Hanya dari server ini (localhost), lewat SSH tunnel. Paling aman.
  2) Domain dengan HTTPS, misalnya https://backup.contoh.com
  3) IP jaringan privat, misalnya Tailscale atau WireGuard
  4) IP publik dengan HTTPS self-signed. Browser menampilkan peringatan sertifikat.
EOF
fi
while :; do
  ask CHOICE "Pilih" "$ACCESS_DEFAULT"
  case "$CHOICE" in 1 | 2 | 3 | 4) break ;; esac
  [ -n "$TTY" ] || die "BB_ACCESS tidak dikenal."
  echo "Pilih 1, 2, 3, atau 4." >/dev/tty
done

BB_TLS=off BB_TLS_HOSTS="" BB_PUBLIC_URL="" PROFILES="" USE_CADDY="" DOMAIN=""
case "$CHOICE" in
  1)
    BB_ACCESS=local
    ask PORT "Port panel di 127.0.0.1" "$(port_default local 8080)"
    BIND=127.0.0.1
    ;;
  2)
    BB_ACCESS=domain
    while :; do
      ask DOMAIN "Domain panel (tanpa https://)" "${BB_DOMAIN:-}"
      DOMAIN=$(printf '%s' "$DOMAIN" | sed 's#^https\?://##; s#/.*$##')
      case "$DOMAIN" in *.*) break ;; esac
      [ -n "$TTY" ] || die "BB_DOMAIN wajib diisi untuk akses domain."
      echo "Isi domain lengkap, misalnya backup.contoh.com." >/dev/tty
    done
    ask PORT "Port internal panel di 127.0.0.1" "$(port_default domain 8080)"
    BIND=127.0.0.1
    BB_PUBLIC_URL="https://$DOMAIN"
    if ! own_caddy_active && { port_in_use 80 || port_in_use 443; }; then
      warn "port 80/443 sudah dipakai (misalnya Nginx, OpenResty, atau 1Panel)."
      echo "BackupBro tidak memasang Caddy. Arahkan reverse proxy yang sudah ada ke http://127.0.0.1:$PORT untuk $DOMAIN."
    else
      USE_CADDY=1
      PROFILES=domain
    fi
    ;;
  3)
    BB_ACCESS=private
    IPS=$(private_ips)
    FIRST=$(printf '%s\n' "$IPS" | sed -n '1s/ .*//p')
    if [ -n "$TTY" ] && [ -n "$IPS" ]; then
      echo "IP privat yang terdeteksi:" >/dev/tty
      printf '%s\n' "$IPS" | sed 's/^/  /' >/dev/tty
    fi
    while :; do
      ask BIND "IP privat untuk panel" "${BB_BIND_IP:-$FIRST}"
      case "$BIND" in *.*.*.*) break ;; esac
      [ -n "$TTY" ] || die "BB_BIND_IP wajib diisi untuk akses IP privat."
      echo "Isi alamat IPv4, misalnya 100.64.0.5." >/dev/tty
    done
    ask PORT "Port panel" "$(port_default private 8080)"
    BB_PUBLIC_URL="http://$BIND:$PORT"
    ;;
  4)
    BB_ACCESS=public
    DETECTED=$(public_ip)
    ask PUBIP "IP publik server ini" "${BB_PUBLIC_IP:-$DETECTED}"
    [ -n "$PUBIP" ] || die "IP publik tidak terdeteksi. Isi BB_PUBLIC_IP."
    ask PORT "Port HTTPS panel" "$(port_default public 9898)"
    BIND=0.0.0.0
    BB_TLS=self-signed
    BB_TLS_HOSTS=$PUBIP
    BB_PUBLIC_URL="https://$PUBIP:$PORT"
    ;;
esac
valid_port "$PORT" || die "port tidak valid: $PORT"
if port_in_use "$PORT" && ! { [ -n "$EXISTING" ] && { docker_active || native_active; }; }; then
  die "port $PORT sudah dipakai program lain. Jalankan ulang dan pilih port lain."
fi
BB_LISTEN="$BIND:$PORT"

ask BB_HOSTNAME "Nama instance (tampil di panel dan di snapshot)" "${BB_HOSTNAME:-${BB_INSTANCE:-$(hostname -s 2>/dev/null || hostname)}}"
case "$BB_HOSTNAME" in *[!A-Za-z0-9._-]*) die "nama instance hanya boleh huruf, angka, titik, garis bawah, dan tanda hubung." ;; esac

ADMIN_USER="${BB_ADMIN_USER:-admin}"
ADMIN_PASS="${BB_ADMIN_PASSWORD:-}"
if [ -n "$TTY" ] && [ -z "$ADMIN_PASS" ]; then
  ask ADMIN_USER "Nama akun admin" "$ADMIN_USER"
  HINT="minimal 12 karakter, tidak tampil saat diketik"
  [ -z "$EXISTING" ] || HINT="$HINT; kosongkan untuk tidak mengubah"
  while :; do
    ask_secret ADMIN_PASS "Password admin ($HINT)"
    if [ -z "$ADMIN_PASS" ] && [ -n "$EXISTING" ]; then break; fi
    if [ "${#ADMIN_PASS}" -lt 12 ]; then echo "Password minimal 12 karakter." >/dev/tty; continue; fi
    ask_secret ADMIN_PASS2 "Ulangi password"
    [ "$ADMIN_PASS" = "$ADMIN_PASS2" ] && break
    echo "Password tidak sama. Ulangi." >/dev/tty
  done
fi
case "$ADMIN_USER" in '' | *[!A-Za-z0-9._-]*) die "nama akun admin hanya boleh huruf, angka, titik, garis bawah, dan tanda hubung." ;; esac
[ -z "$ADMIN_PASS" ] || [ "${#ADMIN_PASS}" -ge 12 ] || die "BB_ADMIN_PASSWORD minimal 12 karakter."

# Sumber: image jadi (native: binary rilis) bila tersedia, selain itu build
# dari source.
SOURCE="${BB_SOURCE:-auto}"
IMAGE="${BB_IMAGE:-$BB_IMAGE_DEFAULT}"
if [ "$RUNTIME" = native ]; then
  ARCH=$(host_arch)
  case "$SOURCE" in image) SOURCE=release ;; esac
  if [ "$SOURCE" = auto ]; then
    if release_available; then SOURCE=release; else SOURCE=build; fi
  fi
  case "$SOURCE" in
    release) SOURCE_LABEL="$(release_label) ($ARCH)" ;;
    build)
      native_can_build || die "binary siap pakai untuk $BB_REF belum tersedia, dan build di server ini butuh Go 1.25+ dan Bun 1.3+. Pasang keduanya, atau pilih Docker."
      SOURCE_LABEL="https://github.com/$BB_REPO versi $BB_REF (build di server ini)"
      [ -z "${BB_SRC_DIR:-}" ] || SOURCE_LABEL="$BB_SRC_DIR (build di server ini)"
      ;;
    *) die "BB_SOURCE tidak dikenal: $SOURCE" ;;
  esac
  RUNTIME_LABEL="service systemd, tanpa Docker ($BB_DIR/bin)"
else
  case "$SOURCE" in release) SOURCE=image ;; esac
  if [ "$SOURCE" = auto ]; then
    if image_available "$IMAGE"; then SOURCE=image; else SOURCE=build; fi
  fi
  case "$SOURCE" in
    image) SOURCE_LABEL="image $IMAGE" ;;
    build)
      SOURCE_LABEL="https://github.com/$BB_REPO versi $BB_REF (build di server ini)"
      [ -z "${BB_SRC_DIR:-}" ] || SOURCE_LABEL="$BB_SRC_DIR (build di server ini)"
      IMAGE="backupbro:local"
      ;;
    *) die "BB_SOURCE tidak dikenal: $SOURCE" ;;
  esac
  RUNTIME_LABEL="container Docker"
fi

case "$CHOICE" in
  1) ACCESS_LABEL="localhost port $PORT, lewat SSH tunnel" ;;
  2) if [ -n "$USE_CADDY" ]; then ACCESS_LABEL="https://$DOMAIN (Caddy, HTTPS otomatis)"; else ACCESS_LABEL="https://$DOMAIN lewat reverse proxy Anda → 127.0.0.1:$PORT"; fi ;;
  3) ACCESS_LABEL="IP privat $BIND port $PORT" ;;
  4) ACCESS_LABEL="IP publik port $PORT, HTTPS self-signed" ;;
esac
if [ -n "$ADMIN_PASS" ]; then ADMIN_LABEL="$ADMIN_USER (instance $BB_HOSTNAME)"; elif [ -n "$EXISTING" ]; then ADMIN_LABEL="tidak diubah (instance $BB_HOSTNAME)"; else ADMIN_LABEL="dibuat di browser dengan kode setup (instance $BB_HOSTNAME)"; fi

cat <<EOF

Ringkasan:
  Folder   : $BB_DIR
  Jalan    : $RUNTIME_LABEL
  Akses    : $ACCESS_LABEL
  Admin    : $ADMIN_LABEL
  Source   : $SOURCE_LABEL
EOF
if [ -n "$EXISTING" ] && [ "$PREV_RUNTIME" != "$RUNTIME" ]; then
  echo
  if [ "$RUNTIME" = native ]; then
    echo "Container Docker BackupBro akan dihapus dan diganti service systemd."
    echo "Data, tujuan, dan jadwal tetap. Tujuan folder lokal yang path-nya diawali"
    echo "/host perlu diubah ke path aslinya di halaman Tujuan."
  else
    echo "Service systemd BackupBro akan dihapus dan diganti container Docker."
    echo "Data, tujuan, dan jadwal tetap. Tujuan folder lokal perlu diubah ke path"
    echo "di dalam container (diawali /host) di halaman Tujuan."
  fi
fi
confirm "Lanjutkan instalasi?" Y || { echo "Dibatalkan."; exit 0; }
echo

# ---------------------------------------------------------------- instalasi

is_proxmox() { [ -d /etc/pve ] || command -v pveversion >/dev/null 2>&1; }

# Nonaktifkan repo enterprise Proxmox (butuh langganan; tanpa itu apt-get
# update gagal 401). Format .list dikomentari, format deb822 (.sources) diberi
# "Enabled: no". Salinan asli disimpan sebagai *.bak-backupbro.
pve_disable_enterprise() {
  for _f in /etc/apt/sources.list /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources; do
    if [ ! -f "$_f" ] || ! grep -q 'enterprise\.proxmox\.com' "$_f"; then continue; fi
    cp -p "$_f" "$_f.bak-backupbro"
    case "$_f" in
      *.sources)
        awk '
          function flush(  i) {
            if (!n) return
            if (ent) {
              for (i = 1; i <= n; i++) if (blk[i] ~ /^Enabled:/) { blk[i] = "Enabled: no"; en = 1 }
              if (!en) blk[++n] = "Enabled: no"
            }
            for (i = 1; i <= n; i++) print blk[i]
            n = 0; ent = 0; en = 0
          }
          /^[ \t]*$/ { flush(); print; next }
          { blk[++n] = $0; if ($0 ~ /enterprise\.proxmox\.com/ && $0 !~ /^[ \t]*#/) ent = 1 }
          END { flush() }
        ' "$_f.bak-backupbro" >"$_f"
        ;;
      *) sed -i 's|^\([ \t]*deb .*enterprise\.proxmox\.com.*\)|# \1|' "$_f" ;;
    esac
    say "Repo enterprise Proxmox dinonaktifkan di $_f (cadangan: $_f.bak-backupbro)"
  done
  # Tanpa repo enterprise, host tetap butuh sumber update Proxmox.
  if ! grep -rqsE '^[^#]*pve-no-subscription' /etc/apt/sources.list /etc/apt/sources.list.d/; then
    _codename=$(sed -n 's/^VERSION_CODENAME=//p' /etc/os-release 2>/dev/null | tr -d '"')
    [ -n "$_codename" ] || return 0
    if [ -f /usr/share/keyrings/proxmox-archive-keyring.gpg ]; then
      printf 'Types: deb\nURIs: http://download.proxmox.com/debian/pve\nSuites: %s\nComponents: pve-no-subscription\nSigned-By: /usr/share/keyrings/proxmox-archive-keyring.gpg\n' \
        "$_codename" >/etc/apt/sources.list.d/pve-no-subscription.sources
      say "Repo pve-no-subscription ditambahkan (/etc/apt/sources.list.d/pve-no-subscription.sources)"
    else
      echo "deb http://download.proxmox.com/debian/pve $_codename pve-no-subscription" \
        >/etc/apt/sources.list.d/pve-no-subscription.list
      say "Repo pve-no-subscription ditambahkan (/etc/apt/sources.list.d/pve-no-subscription.list)"
    fi
  fi
}

# get.docker.com berhenti bila apt-get update gagal karena satu repo saja.
# Cek dulu di sini supaya penyebabnya jelas dan bisa diperbaiki.
apt_preflight() {
  command -v apt-get >/dev/null 2>&1 || return 0
  _log=$(mktemp)
  if apt-get -qq update >"$_log" 2>&1 && ! grep -q '^E:' "$_log"; then rm -f "$_log"; return 0; fi
  if grep -q 'enterprise\.proxmox\.com' "$_log" && is_proxmox; then
    warn "repo enterprise Proxmox menolak akses (401): host ini tidak berlangganan Proxmox."
    echo "  Installer bisa menonaktifkannya dan memakai repo pve-no-subscription (gratis)."
    if confirm "Ganti ke repo pve-no-subscription?" Y; then
      pve_disable_enterprise
      if apt-get -qq update >"$_log" 2>&1 && ! grep -q '^E:' "$_log"; then rm -f "$_log"; return 0; fi
    fi
  fi
  echo >&2
  grep -E '^(E|W):' "$_log" >&2 || cat "$_log" >&2
  rm -f "$_log"
  die "apt-get update gagal, jadi ${1:-Docker} tidak bisa dipasang. Perbaiki repository apt di atas (/etc/apt/sources.list*), lalu jalankan ulang installer."
}

write_caddyfile() {
  [ -n "$USE_CADDY" ] || return 0
  mkdir -p caddy
  cat > Caddyfile <<EOF
$DOMAIN {
	encode zstd gzip
	reverse_proxy 127.0.0.1:$PORT
}
EOF
}

write_env() {
  umask 077
  if [ "$RUNTIME" = native ]; then
    cat > .env <<EOF
# Dibuat install.sh. Jalankan ulang installer untuk mengubah, atau edit lalu
# systemctl restart backupbro.
BB_RUNTIME=native
EOF
  else
    cat > .env <<EOF
# Dibuat install.sh. Jalankan ulang installer untuk mengubah, atau edit lalu
# docker compose up -d.
BB_RUNTIME=docker
BB_IMAGE=$IMAGE
COMPOSE_PROFILES=$PROFILES
EOF
  fi
  cat >> .env <<EOF
BB_ACCESS=$BB_ACCESS
BB_LISTEN=$BB_LISTEN
BB_PORT=$PORT
BB_PUBLIC_URL=$BB_PUBLIC_URL
BB_DOMAIN=$DOMAIN
BB_TLS=$BB_TLS
BB_TLS_HOSTS=$BB_TLS_HOSTS
BB_HOSTNAME=$BB_HOSTNAME
BB_SOURCE=${BB_SOURCE:-auto}
BB_REF=$BB_REF
TZ=${TZ:-Asia/Jakarta}
EOF
  umask 022
}

if [ "$RUNTIME" = native ]; then
  native_packages
  mkdir -p "$BB_DIR/data" "$BB_DIR/bin"
  cd "$BB_DIR"
  [ "$SOURCE" != build ] || resolve_build_version
  APP_TMP=$(mktemp -d)
  native_fetch_app "$APP_TMP"
  native_tools
  write_caddyfile
  write_env
  remove_docker_install
  { put_bin "$APP_TMP/bbengine" bbengine && put_bin "$APP_TMP/bbpanel" bbpanel; } || die "gagal memasang binary BackupBro."
  rm -rf "${APP_TMP:?}"
  write_units
  native_start_and_wait
  if [ -n "$ADMIN_PASS" ]; then
    printf '%s' "$ADMIN_PASS" | BB_DATA="$BB_DIR/data" "$BB_DIR/bin/bbpanel" create-admin --username "$ADMIN_USER" ||
      die "gagal membuat akun admin."
  fi
else
  if ! command -v docker >/dev/null 2>&1; then
    if is_proxmox; then
      warn "ini host Proxmox VE. Docker bawaan mengubah kebijakan iptables FORWARD menjadi DROP,"
      echo "  yang bisa memutus jaringan VM/LXC di bridge. Installer akan memasang Docker dengan"
      echo "  ip-forward-no-drop supaya jaringan guest tidak terganggu. Alternatif yang lebih"
      echo "  rapi: pasang BackupBro di dalam LXC atau VM, atau tanpa Docker (pilihan 2 di awal)."
      confirm "Pasang Docker di host Proxmox ini?" Y || { echo "Dibatalkan."; exit 0; }
      if [ ! -f /etc/docker/daemon.json ]; then
        mkdir -p /etc/docker
        printf '{\n  "ip-forward-no-drop": true\n}\n' >/etc/docker/daemon.json
      elif ! grep -q 'ip-forward-no-drop' /etc/docker/daemon.json; then
        warn "/etc/docker/daemon.json sudah ada; tambahkan \"ip-forward-no-drop\": true secara manual."
      fi
    fi
    apt_preflight
    say "Docker belum terpasang. Memasang dari get.docker.com…"
    curl -fsSL https://get.docker.com | sh || die "gagal memasang Docker."
  fi
  docker compose version >/dev/null 2>&1 || die "butuh Docker Compose v2 (docker compose)."

  mkdir -p "$BB_DIR/data"
  cd "$BB_DIR"
  [ "$SOURCE" != build ] || resolve_build_version
  fetch_compose
  prepare_source
  write_caddyfile
  write_env

  build_or_pull
  remove_native_install
  [ -n "$USE_CADDY" ] || docker rm -f backupbro-caddy >/dev/null 2>&1 || true
  start_and_wait

  if [ -n "$ADMIN_PASS" ]; then
    printf '%s' "$ADMIN_PASS" | docker compose exec -T backupbro bbpanel create-admin --username "$ADMIN_USER" ||
      die "gagal membuat akun admin."
  fi
fi
ADMIN_PASS="" ADMIN_PASS2=""

if [ "$CHOICE" = 4 ] && command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q "Status: active"; then
  if confirm "Firewall ufw aktif. Buka port $PORT/tcp?" Y; then ufw allow "$PORT/tcp" >/dev/null && say "Port $PORT/tcp dibuka di ufw."; fi
fi

echo
echo "BackupBro berjalan."
echo
case "$CHOICE" in
  1)
    IP=$(public_ip)
    echo "Panel hanya terbuka di 127.0.0.1:$PORT. Dari laptop Anda:"
    echo "  ssh -L $PORT:127.0.0.1:$PORT root@${IP:-IP-VPS}"
    echo "lalu buka http://localhost:$PORT"
    ;;
  2)
    echo "Buka https://$DOMAIN"
    if [ -n "$USE_CADDY" ]; then
      echo "Pastikan DNS $DOMAIN mengarah ke server ini dan port 80/443 terbuka; Caddy mengambil sertifikat otomatis."
    else
      echo "Contoh konfigurasi Nginx untuk reverse proxy Anda:"
      cat <<EOF
  location / {
    proxy_pass http://127.0.0.1:$PORT;
    proxy_set_header Host \$host;
    proxy_set_header X-Forwarded-Proto \$scheme;
    proxy_set_header X-Forwarded-For \$remote_addr;
    proxy_read_timeout 300s;
  }
EOF
    fi
    ;;
  3) echo "Buka http://$BIND:$PORT dari perangkat di jaringan privat yang sama." ;;
  4)
    echo "Buka https://$PUBIP:$PORT"
    if [ "$RUNTIME" = native ]; then
      FP=$(BB_DATA="$BB_DIR/data" "$BB_DIR/bin/bbengine" tls-fingerprint 2>/dev/null || true)
    else
      FP=$(docker compose exec -T backupbro bbengine tls-fingerprint 2>/dev/null || true)
    fi
    if [ -n "$FP" ]; then
      echo "Browser akan memperingatkan sertifikat self-signed. Terima hanya jika sidik jari SHA-256-nya:"
      echo "  $FP"
    fi
    ;;
esac
if [ -s data/setup.token ]; then
  echo
  echo "Belum ada akun admin. Masukkan kode setup ini di panel:"
  echo "  $(cat data/setup.token)"
fi
if [ "$RUNTIME" = native ] && ! command -v mongodump >/dev/null 2>&1; then
  echo
  echo "Catatan: backup MongoDB butuh MongoDB Database Tools (mongodump), yang tidak ada di"
  echo "repo distro. Pasang dari repo MongoDB bila perlu, lalu: systemctl restart backupbro"
fi
echo
echo "Perintah berguna:"
if [ "$RUNTIME" = native ]; then
  echo "  journalctl -u backupbro -f                          # log"
  echo "  systemctl restart backupbro                         # restart"
else
  echo "  cd $BB_DIR && docker compose logs -f backupbro     # log"
fi
echo "  curl -fsSL $RAW/install.sh | sh                     # update atau ubah pengaturan"
