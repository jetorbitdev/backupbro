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
#   BB_SOURCE=auto|image|build   image jadi, atau build dari source di server ini
#   BB_REF=main                  branch/tag source
#   BB_SRC_DIR=/path/checkout   pakai source lokal, bukan unduhan GitHub (pengembangan)
#   BB_DIR=/opt/backupbro  BB_IMAGE=ghcr.io/jetorbitdev/backupbro:edge  TZ=Asia/Jakarta
#
# Bila BackupBro sudah terpasang, installer menawarkan update aplikasi
# (pengaturan tetap) atau ubah konfigurasi. Tanpa pertanyaan:
#   BB_ACTION=update        tarik image/build source terbaru, pengaturan tetap
#   BB_ACTION=reconfigure   jalankan ulang semua langkah (default untuk BB_YES=1)
#   BB_FORCE=1              tetap update walau ada backup/restore yang berjalan
set -eu

BB_REPO="${BB_REPO:-jetorbitdev/backupbro}"
BB_DIR="${BB_DIR:-/opt/backupbro}"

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

EXISTING="" PREV_ACCESS="" PREV_PORT="" PREV_IMAGE="" PREV_URL=""
if [ -f "$BB_DIR/.env" ]; then
  EXISTING=1
  # Nilai lama jadi default saat installer dijalankan ulang; variabel yang
  # diberikan langsung saat menjalankan installer tetap menang.
  while IFS='=' read -r _k _v; do
    case "$_k" in
      BB_ACCESS) PREV_ACCESS=$_v; [ -n "${BB_ACCESS:-}" ] || BB_ACCESS=$_v ;;
      BB_PORT) PREV_PORT=$_v ;;
      BB_IMAGE) PREV_IMAGE=$_v ;;
      BB_PUBLIC_URL) PREV_URL=$_v ;;
      BB_DOMAIN | BB_HOSTNAME | BB_SOURCE | BB_REF | TZ) eval "[ -n \"\${$_k:-}\" ] || $_k=\$_v" ;;
      BB_LISTEN) [ -n "${BB_BIND_IP:-}" ] || BB_BIND_IP=${_v%:*} ;;
      BB_TLS_HOSTS) [ -n "${BB_PUBLIC_IP:-}" ] || BB_PUBLIC_IP=${_v%%,*} ;;
    esac
  done <"$BB_DIR/.env"
fi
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
  if [ -n "${BB_SRC_DIR:-}" ]; then
    say "Menyalin source dari $BB_SRC_DIR"
    (cd "$BB_SRC_DIR" && tar -cf - --exclude=./.git --exclude='*/node_modules' --exclude=./design .) | tar -xf - -C src.new
  else
    say "Mengunduh source $BB_REPO ($BUILD_VERSION)"
    curl -fsSL "https://github.com/$BB_REPO/archive/$SRC_REF.tar.gz" | tar -xz --strip-components=1 -C src.new || die "gagal mengunduh source."
  fi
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
    _ver=$(cd "$BB_DIR" && command -v docker >/dev/null 2>&1 && running_version || true)
    cat >/dev/tty <<EOF

BackupBro sudah terpasang di $BB_DIR
  Instance : ${BB_HOSTNAME:-?}
  Akses    : ${PREV_URL:-localhost port ${PREV_PORT:-?}}
  Versi    : ${_ver:-container tidak berjalan}

Apa yang ingin dilakukan?
  1) Update aplikasi ke versi terbaru. Pengaturan, data, dan akun tetap.
  2) Ubah konfigurasi: cara akses, port, nama instance, atau password admin.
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
  do_update
  exit 0
fi

# ---------------------------------------------------------------- pertanyaan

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
    if port_in_use 80 || port_in_use 443; then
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
if port_in_use "$PORT" && ! { [ -n "$EXISTING" ] && docker ps --format '{{.Names}}' 2>/dev/null | grep -qx backupbro; }; then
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

# Sumber: image jadi bila tersedia, selain itu build dari source.
SOURCE="${BB_SOURCE:-auto}"
IMAGE="${BB_IMAGE:-$BB_IMAGE_DEFAULT}"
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
  Akses    : $ACCESS_LABEL
  Admin    : $ADMIN_LABEL
  Source   : $SOURCE_LABEL
EOF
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
  die "apt-get update gagal, jadi Docker tidak bisa dipasang. Perbaiki repository apt di atas (/etc/apt/sources.list*), lalu jalankan ulang installer."
}

if ! command -v docker >/dev/null 2>&1; then
  if is_proxmox; then
    warn "ini host Proxmox VE. Docker bawaan mengubah kebijakan iptables FORWARD menjadi DROP,"
    echo "  yang bisa memutus jaringan VM/LXC di bridge. Installer akan memasang Docker dengan"
    echo "  ip-forward-no-drop supaya jaringan guest tidak terganggu. Alternatif yang lebih"
    echo "  rapi: pasang BackupBro di dalam LXC atau VM."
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

if [ -n "$USE_CADDY" ]; then
  mkdir -p caddy
  cat > Caddyfile <<EOF
$DOMAIN {
	encode zstd gzip
	reverse_proxy 127.0.0.1:$PORT
}
EOF
fi

umask 077
cat > .env <<EOF
# Dibuat install.sh. Jalankan ulang installer untuk mengubah, atau edit lalu
# docker compose up -d.
BB_IMAGE=$IMAGE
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
COMPOSE_PROFILES=$PROFILES
TZ=${TZ:-Asia/Jakarta}
EOF
umask 022

build_or_pull
[ -n "$USE_CADDY" ] || docker rm -f backupbro-caddy >/dev/null 2>&1 || true
start_and_wait

if [ -n "$ADMIN_PASS" ]; then
  printf '%s' "$ADMIN_PASS" | docker compose exec -T backupbro bbpanel create-admin --username "$ADMIN_USER" ||
    die "gagal membuat akun admin."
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
    FP=$(docker compose exec -T backupbro bbengine tls-fingerprint 2>/dev/null || true)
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
echo
echo "Perintah berguna:"
echo "  cd $BB_DIR && docker compose logs -f backupbro     # log"
echo "  curl -fsSL $RAW/install.sh | sh                     # update atau ubah pengaturan"
