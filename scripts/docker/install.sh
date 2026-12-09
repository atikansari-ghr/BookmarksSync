#!/usr/bin/env bash
# BookmarksSync: Docker install helper and maintenance menu (Linux amd64).
#
# It automates the step-by-step Docker install in the README and adds update with
# automatic rollback. Run it from the deployment checkout (default /opt/bookmarksync):
#
#   sudo bash /opt/bookmarksync/scripts/docker/install.sh            # menu
#   sudo bash /opt/bookmarksync/scripts/docker/install.sh update
#
# For a Debian LXC without Docker, use the one-line installer bookmarksync.sh instead.
# Commands:
#   install          install Docker if needed, get the source, write .env, build, create the
#                    first administrator and start (safe to run again: finished steps are skipped)
#   update           verified backup + rollback record, then update to the latest version
#                    (data is kept; on a failed start the previous version and data come back)
#   rollback [REC]   go back to the version and data of a rollback record (default: the newest)
#   backup           make a verified backup now
#   status           show the container, version, address and backups
#   doctor           run health checks
#   logs             show the last 200 log lines
#   add-admin USER   create another administrator (prints a one-time password)
#   uninstall        remove the containers; data volumes, .env, images and backups are kept
#   help             this text
# Options: --ref BRANCH|TAG (default main), --dir DIR (default /opt/bookmarksync),
#          --backup-dir DIR (default /srv/bookmarksync-backups), --yes (no questions), --force
#
# Unattended install settings (environment variables, all optional):
#   BMS_PUBLIC_URL, BMS_PORT, BMS_BIND, BMS_MANAGEMENT_CIDRS, BMS_TRUSTED_PROXIES,
#   BMS_ADMIN_USER, BMS_ADMIN_PASSWORD, BMS_PROJECT (Compose project, default bookmarksync), BMS_KEEP_BACKUPS (default 10), BMS_KEEP_IMAGES (default 3)
#
# Needs: root, Linux x86_64, Internet access to github.com (and download.docker.com when Docker
# is missing). Docker is installed automatically on Debian and Ubuntu.
# Log: /var/log/bookmarksync-docker.log (passwords are never written to it).
set -Eeuo pipefail
umask 027
export LANG=C.UTF-8 LC_ALL=C.UTF-8

REPO_URL=${BMS_REPO_URL:-https://github.com/atikansari-ghr/BookmarksSync.git}
DIR=${BMS_DIR:-/opt/bookmarksync}
BACKUP_DIR=${BMS_BACKUP_DIR:-/srv/bookmarksync-backups}
LOG=${BMS_LOG:-/var/log/bookmarksync-docker.log}
KEEP_BACKUPS=${BMS_KEEP_BACKUPS:-10}
KEEP_IMAGES=${BMS_KEEP_IMAGES:-3}
REF=main
YES=0
FORCE=0
CMD=""
ARGS=()

while [ $# -gt 0 ]; do
  case "$1" in
    --ref) [ $# -ge 2 ] || { echo "--ref needs a branch or tag" >&2; exit 2; }; REF=$2; shift 2 ;;
    --ref=*) REF=${1#--ref=}; shift ;;
    --dir) [ $# -ge 2 ] || { echo "--dir needs a path" >&2; exit 2; }; DIR=$2; shift 2 ;;
    --dir=*) DIR=${1#--dir=}; shift ;;
    --backup-dir) [ $# -ge 2 ] || { echo "--backup-dir needs a path" >&2; exit 2; }; BACKUP_DIR=$2; shift 2 ;;
    --backup-dir=*) BACKUP_DIR=${1#--backup-dir=}; shift ;;
    --yes|-y) YES=1; shift ;;
    --force) FORCE=1; shift ;;
    -h|--help|help) CMD=help; shift ;;
    --) shift ;;
    -*) echo "Unknown option: $1 (see: help)" >&2; exit 2 ;;
    *) if [ -z "$CMD" ]; then CMD=$1; else ARGS+=("$1"); fi; shift ;;
  esac
done
[[ "$REF" =~ ^[A-Za-z0-9._/-]{1,100}$ ]] || { echo "Invalid --ref" >&2; exit 2; }
for p in "$DIR" "$BACKUP_DIR"; do
  [[ "$p" = /* && "$p" != / && "$p" =~ ^[A-Za-z0-9._/-]+$ && "$p" != *..* ]] || { echo "Paths must be absolute and simple: $p" >&2; exit 2; }
done
[[ "$KEEP_BACKUPS" =~ ^[0-9]+$ && "$KEEP_IMAGES" =~ ^[0-9]+$ ]] || { echo "BMS_KEEP_* must be numbers" >&2; exit 2; }

# ------------------------------------------------------------------ output
if [ -t 1 ]; then B=$'\033[1m'; G=$'\033[32m'; Y=$'\033[33m'; R=$'\033[31m'; C=$'\033[36m'; N=$'\033[0m'; else B=''; G=''; Y=''; R=''; C=''; N=''; fi
say() { printf '%s\n' "$*"; }
step() { printf '\n%s==> %s%s\n' "$B$C" "$*" "$N"; printf '\n==> %s\n' "$*" >>"$LOG" 2>/dev/null || true; }
ok() { printf '%s✔ %s%s\n' "$G" "$*" "$N"; }
warn() { printf '%s! %s%s\n' "$Y" "$*" "$N" >&2; }
fail() { printf '%s✘ %s%s\n' "$R" "$*" "$N" >&2; printf '  Log: %s\n' "$LOG" >&2; exit 1; }
run() { # run a command, logging its output
  printf '\n$ %s\n' "$*" >>"$LOG"
  "$@" 2>&1 | tee -a "$LOG"
  return "${PIPESTATUS[0]}"
}
quiet() { printf '\n$ %s\n' "$*" >>"$LOG"; "$@" >>"$LOG" 2>&1; }
on_error() { printf '%s✘ Failed (exit %s) at line %s. Details: %s%s\n' "$R" "$1" "$2" "$LOG" "$N" >&2; }
trap 'on_error $? $LINENO' ERR

usage() { sed -n '2,/^set -Eeuo/p' "${BASH_SOURCE[0]:-$0}" 2>/dev/null | grep '^#' | sed 's/^# \{0,1\}//' || true; }
if [ "$CMD" = help ]; then
  usage
  [ -f "${BASH_SOURCE[0]:-}" ] || say "Commands: install | update | rollback [RECORD] | backup | status | doctor | logs | add-admin USER | uninstall | help"
  exit 0
fi

ask() { # ask VAR "Question" default
  local __var=$1 __q=$2 __def=${3:-} __a=""
  if [ "$YES" = 1 ] || [ ! -t 0 ]; then printf -v "$__var" '%s' "$__def"; return; fi
  read -rp "$__q [${__def}]: " __a || true
  printf -v "$__var" '%s' "${__a:-$__def}"
}
confirm() { # confirm "Question" (default no)
  [ "$YES" = 1 ] && return 0
  [ -t 0 ] || return 1
  local a=""; read -rp "$1 [y/N] " a || true
  [[ "${a:-n}" =~ ^[Yy] ]]
}

# ------------------------------------------------------------------ checks
[ "$(id -u)" -eq 0 ] || fail "Run this as root (for example: sudo -i, or pct enter <id> on Proxmox)."
[ "$(uname -s)" = Linux ] || fail "BookmarksSync servers run on Linux only."
[ "$(uname -m)" = x86_64 ] || fail "BookmarksSync images are built for amd64 (x86_64); found $(uname -m)."
mkdir -p "$(dirname "$LOG")"; touch "$LOG"; chmod 600 "$LOG"
printf '\n===== %s docker/install.sh %s (ref %s, dir %s)\n' "$(date -Is)" "${CMD:-menu}" "$REF" "$DIR" >>"$LOG"

compose() { docker compose --project-directory "$DIR" -f "$DIR/compose.yaml" "$@"; }
maintain() { bash "$DIR/scripts/docker/maintain.sh" "$@"; }
container_id() { compose ps -a -q bookmarksync 2>/dev/null || true; }
installed() { [ -f "$DIR/compose.yaml" ] && [ -f "$DIR/.env" ] && command -v docker >/dev/null 2>&1 && [ -n "$(container_id)" ]; }
need_installed() { installed || fail "BookmarksSync is not installed in $DIR yet. Choose 'install' first (or pass --dir)."; }
env_get() { sed -n "s/^$1=//p" "$DIR/.env" 2>/dev/null | tail -1; }
host_ip() { hostname -I 2>/dev/null | awk '{print $1}'; }
short() { git -C "$DIR" rev-parse --short=12 HEAD; }

lock() {
  command -v flock >/dev/null || fail "flock (util-linux) is required."
  mkdir -p "$DIR/.tools"; chmod 700 "$DIR/.tools"
  exec 8>"$DIR/.tools/installer.lock"
  flock -n 8 || fail "Another install.sh command is running for $DIR."
}

ensure_tools() {
  local missing=()
  for t in git curl flock; do command -v "$t" >/dev/null || missing+=("$t"); done
  if [ ${#missing[@]} -gt 0 ]; then
    command -v apt-get >/dev/null || fail "Please install: ${missing[*]}"
    step "Installing prerequisites: git curl util-linux ca-certificates"
    quiet apt-get update -q
    quiet env DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends git curl util-linux ca-certificates
  fi
}

ensure_docker() {
  if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
    docker info >/dev/null 2>&1 || { systemctl start docker 2>/dev/null || true; docker info >/dev/null 2>&1 || fail "Docker is installed but not running (systemctl status docker)."; }
    return
  fi
  [ "${BMS_SKIP_DOCKER_INSTALL:-0}" = 1 ] && fail "Docker with the Compose plugin is required."
  # shellcheck source=/dev/null
  . /etc/os-release 2>/dev/null || true
  case "${ID:-}" in debian|ubuntu) ;; *) fail "Docker is missing. Install Docker Engine with the Compose plugin (https://docs.docker.com/engine/install/) and run again." ;; esac
  confirm "Docker is not installed. Install Docker Engine and the Compose plugin from download.docker.com?" || [ ! -t 0 ] || fail "Docker is required."
  step "Installing Docker Engine and the Compose plugin (official Docker repository)"
  quiet apt-get update -q
  quiet env DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends ca-certificates curl gnupg
  install -m 0755 -d /etc/apt/keyrings
  curl -fsSL "https://download.docker.com/linux/$ID/gpg" -o /etc/apt/keyrings/docker.asc
  chmod a+r /etc/apt/keyrings/docker.asc
  printf 'deb [arch=amd64 signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/%s %s stable\n' "$ID" "${VERSION_CODENAME:?unknown release codename}" >/etc/apt/sources.list.d/docker.list
  quiet apt-get update -q
  quiet env DEBIAN_FRONTEND=noninteractive apt-get install -y -q docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
  systemctl enable --now docker >>"$LOG" 2>&1 || true
  docker info >/dev/null 2>&1 || fail "Docker was installed but does not start. If this is a Proxmox LXC, enable 'nesting' and 'keyctl' for the container."
  ok "Docker $(docker version --format '{{.Server.Version}}' 2>/dev/null) with Compose $(docker compose version --short 2>/dev/null)"
}

fetch_source() { # clone or update $DIR to $REF without touching .env or local data
  step "Getting the source code ($REF)"
  if [ -d "$DIR/.git" ]; then
    if [ -n "$(git -C "$DIR" status --porcelain --untracked-files=no 2>/dev/null)" ]; then
      fail "$DIR has local changes to tracked files. Move them away (git -C $DIR stash) and run again."
    fi
    GIT_TERMINAL_PROMPT=0 quiet git -C "$DIR" fetch --quiet --tags origin || fail "Could not update $DIR from GitHub."
  else
    if [ -e "$DIR" ] && [ -n "$(ls -A "$DIR" 2>/dev/null | grep -v '^\.tools$' || true)" ]; then fail "$DIR exists and is not a BookmarksSync checkout."; fi
    rm -rf "$DIR.partial"
    GIT_TERMINAL_PROMPT=0 quiet git clone --quiet "$REPO_URL" "$DIR.partial" || fail "Could not download $REPO_URL."
    if [ -d "$DIR/.tools" ]; then mv "$DIR/.tools" "$DIR.partial/.tools"; fi
    rmdir "$DIR" 2>/dev/null || true
    mv "$DIR.partial" "$DIR"
  fi
  checkout "$REF"
}
checkout() {
  if git -C "$DIR" show-ref --verify --quiet "refs/remotes/origin/$1"; then git -C "$DIR" checkout --quiet --detach "origin/$1"
  else git -C "$DIR" checkout --quiet --detach "$1" 2>>"$LOG" || fail "Branch, tag or commit '$1' does not exist."; fi
  ok "Source: $DIR at $(short)"
}

set_env() { # set_env KEY VALUE: add or replace one line, keeping everything else
  local key=$1 val=$2 tmp
  tmp=$(mktemp "$DIR/.tools/env.XXXXXX")
  grep -v "^$key=" "$DIR/.env" >"$tmp" 2>/dev/null || true
  printf '%s=%s\n' "$key" "$val" >>"$tmp"
  chmod 600 "$tmp"; mv "$tmp" "$DIR/.env"
}
default_env() { [ -n "$(env_get "$1")" ] || grep -q "^$1=" "$DIR/.env" || set_env "$1" "$2"; }

write_env() {
  if [ -f "$DIR/.env" ]; then
    step "Keeping the existing settings in $DIR/.env"
  else
    step "Settings"
    say "BookmarksSync is meant to sit behind an HTTPS reverse proxy (Caddy, Nginx Proxy Manager,"
    say "Traefik, Pangolin...). Browser sign-in only works on the exact public address you enter here;"
    say "https is required except for http://localhost. Floccus sync works on any address."
    local url port bind cidrs proxies
    ask url "Public address (for example https://bookmarks.example.com)" "${BMS_PUBLIC_URL:-http://localhost:${BMS_PORT:-8080}}"
    local origin_re='^https?://[][A-Za-z0-9.:-]+/?$'
    [[ "$url" =~ $origin_re ]] || fail "That is not an origin like https://bookmarks.example.com"
    url=${url%/}
    local loop_re='^http://(localhost|127\.[0-9.]+|\[::1\])(:[0-9]+)?$'
    if [[ "$url" = http://* && ! "$url" =~ $loop_re ]]; then fail "Use https:// for anything other than localhost."; fi
    ask port "Port on this machine" "${BMS_PORT:-8080}"
    [[ "$port" =~ ^[0-9]{2,5}$ ]] || fail "Invalid port."
    if [[ "$url" = http://localhost* || "$url" = http://127.* ]]; then bind=${BMS_BIND:-127.0.0.1}; else bind=${BMS_BIND:-0.0.0.0}; fi
    ask bind "Listen address (0.0.0.0 = reachable from your network, 127.0.0.1 = this machine only)" "$bind"
    say ""
    say "Until a MaxMind country database is added (Administration > Security & Access), only the"
    say "management networks below can reach the server. The default is loopback plus private LAN ranges."
    ask cidrs "Management networks (comma-separated CIDRs)" "${BMS_MANAGEMENT_CIDRS:-127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16}"
    [[ ",$cidrs," = *,127.0.0.1/32,* || ",$cidrs," = *,127.0.0.0/8,* ]] || cidrs="127.0.0.1/32,$cidrs"
    ask proxies "Trusted reverse proxy addresses, if the proxy runs on another machine (CIDRs, empty for none)" "${BMS_TRUSTED_PROXIES:-}"
    mkdir -p "$DIR/.tools"
    install -m 600 /dev/null "$DIR/.env"
    {
      printf '# BookmarksSync deployment settings, written by scripts/docker/install.sh on %s.\n' "$(date -u +%F)"
      printf '# Private (mode 600). Change a value, then run: scripts/docker/install.sh update --force\n'
      printf 'COMPOSE_PROJECT_NAME=%s\n' "${BMS_PROJECT:-bookmarksync}"
      printf 'BOOKMARKSYNC_PUBLIC_URL=%s\n' "$url"
      printf 'BOOKMARKSYNC_HTTP_BIND=%s\n' "$bind"
      printf 'BOOKMARKSYNC_HTTP_PORT=%s\n' "$port"
      printf 'BOOKMARKSYNC_MANAGEMENT_CIDRS=%s\n' "$cidrs"
      printf 'BOOKMARKSYNC_TRUSTED_PROXIES=%s\n' "$proxies"
      printf '# The country database is managed in the web interface (MaxMind account ID and licence key).\n'
      printf 'BOOKMARKSYNC_GEOIP_UPDATES=app\n'
      printf 'BOOKMARKSYNC_GEOIP_DB=/var/lib/bookmarksync/geoip/GeoLite2-Country.mmdb\n'
    } >"$DIR/.env"
    ok "Settings saved to $DIR/.env (readable by root only)"
  fi
  default_env COMPOSE_PROJECT_NAME "${BMS_PROJECT:-bookmarksync}"
  # The container's own health check runs from loopback and needs this exception.
  local c; c=$(env_get BOOKMARKSYNC_MANAGEMENT_CIDRS)
  if [[ ",$c," != *,127.0.0.1/32,* && ",$c," != *,127.0.0.0/8,* ]]; then set_env BOOKMARKSYNC_MANAGEMENT_CIDRS "127.0.0.1/32${c:+,$c}"; warn "Added 127.0.0.1/32 to the management networks for the health check."; fi
  chmod 600 "$DIR/.env"
  # Paths the Compose file mounts even when their features are off.
  install -d -m 755 "$DIR/geoip"
  install -d -m 700 "$DIR/secrets"
  [ -e "$DIR/secrets/GeoIP.conf" ] || install -m 600 /dev/null "$DIR/secrets/GeoIP.conf"
  install -d -o 65532 -g 65532 -m 700 "$BACKUP_DIR"
}

build_image() {
  local commit date
  commit=$(git -C "$DIR" rev-parse HEAD)
  date=$(git -C "$DIR" show -s --format=%cI HEAD)
  if [ "${BMS_BUILD:-1}" = 0 ]; then # test hook: use an image that already exists
    docker image inspect bookmarksync:local >/dev/null 2>&1 || fail "BMS_BUILD=0 but bookmarksync:local does not exist."
    warn "Skipping the image build (BMS_BUILD=0)."; return
  fi
  step "Building the BookmarksSync image for ${commit:0:12} (a few minutes the first time)"
  BOOKMARKSYNC_COMMIT=$commit BOOKMARKSYNC_VERSION="0.0.0-${commit:0:12}" BOOKMARKSYNC_DATE=$date \
    run compose build bookmarksync || fail "The image build failed. Nothing was changed on the running server."
  docker tag bookmarksync:local "bookmarksync:${commit:0:12}"
  ok "Image bookmarksync:${commit:0:12}"
}

wait_ready() {

  for _ in $(seq 1 30); do
    if compose exec -T bookmarksync /usr/local/bin/bookmarksync healthcheck >/dev/null 2>&1; then return 0; fi
    sleep 3
  done
  return 1
}

random_password() { tr -dc 'A-HJ-NP-Za-km-z2-9' </dev/urandom 2>/dev/null | head -c 20 || true; }

create_admin() { # create_admin USER [PASSWORD] -> prints the password once (never logged)
  local user=$1 pass=${2:-}
  [[ "$user" =~ ^[A-Za-z0-9._@-]{1,64}$ ]] || fail "Invalid username: $user"
  [ -n "$pass" ] || pass=$(random_password)
  [ ${#pass} -ge 12 ] || fail "The administrator password must have at least 12 characters."
  printf '\n$ compose run bookmarksync user create --username %s --admin (password from stdin)\n' "$user" >>"$LOG"
  printf '%s\n' "$pass" | compose run --rm --no-deps -T bookmarksync user create --username "$user" --password-stdin --admin --data-dir /var/lib/bookmarksync >>"$LOG" 2>&1 \
    || fail "Could not create the administrator '$user' (does it exist already?)."
  ADMIN_PASS=$pass
}

data_empty() { compose run --rm --no-deps -T --entrypoint /bin/sh bookmarksync -c '[ -z "$(find /var/lib/bookmarksync -mindepth 1 -maxdepth 1 -print -quit)" ]' >/dev/null 2>&1; }

summary() {
  local url port bind ip
  url=$(env_get BOOKMARKSYNC_PUBLIC_URL); port=$(env_get BOOKMARKSYNC_HTTP_PORT); bind=$(env_get BOOKMARKSYNC_HTTP_BIND); ip=$(host_ip)
  say ""
  say "${B}BookmarksSync is running.${N}"
  say "  Web interface:   ${url:-not enabled}"
  if [ "$bind" = 127.0.0.1 ]; then ip=""; fi
  say "  Local port:      ${bind:-127.0.0.1}:${port:-8080}${ip:+  (reverse proxy target: http://$ip:${port:-8080})}"
  say "  Floccus server:  ${url:-http://$ip:${port:-8080}}  (Nextcloud Bookmarks; create an app password under Connections)"
  say "  Settings:        $DIR/.env      Backups: $BACKUP_DIR"
  say "  Update later:    sudo bash $DIR/scripts/docker/install.sh update"
}

# ------------------------------------------------------------------ actions
do_install() {
  ensure_tools
  if installed; then
    warn "BookmarksSync is already installed in $DIR (version $(short 2>/dev/null || echo unknown))."
    if confirm "Update it to the latest version instead?"; then do_update; fi
    return
  fi
  ensure_docker
  mkdir -p "$DIR"; lock
  fetch_source
  write_env
  build_image
  ADMIN_PASS=""
  local admin
  if data_empty; then
    step "Creating the first administrator"
    ask admin "Administrator username" "${BMS_ADMIN_USER:-admin}"
    create_admin "$admin" "${BMS_ADMIN_PASSWORD:-}"
  else
    warn "The data volume already holds data; keeping it and its accounts."
  fi
  step "Starting BookmarksSync"
  run compose up -d --no-build bookmarksync
  wait_ready || fail "BookmarksSync did not become ready. See: docker compose --project-directory $DIR logs bookmarksync"
  printf '%s %s install\n' "$(date -u +%FT%TZ)" "$(git -C "$DIR" rev-parse HEAD)" >>"$DIR/.tools/installer-history"
  ok "BookmarksSync is ready."
  summary
  if [ -n "$ADMIN_PASS" ]; then
    say ""
    say "${B}${Y}First administrator (shown only now, not saved anywhere):${N}"
    say "  Username: $admin"
    say "  Password: $ADMIN_PASS"
    say "Sign in, then change the password and add a passkey under Account > Security."
  fi
  say ""
  say "Next steps: point your HTTPS reverse proxy at this server, add a MaxMind licence key under"
  say "Administration > Security & Access > Country database, and connect Floccus (see README)."
}

take_backup() { # sets RECORD to a rollback record pairing the backup with the running image
  local out archive image hash
  image=$(docker inspect --format '{{.Image}}' "$(container_id)")
  step "Backing up (the app stops for a moment)"
  out=$(maintain backup "$BACKUP_DIR" 2>&1 | tee -a "$LOG") || { printf '%s\n' "$out" >&2; fail "Backup failed; nothing was changed."; }
  archive=$(printf '%s\n' "$out" | sed -n 's/^Verified independent backup: //p' | tail -1)
  [ -f "$archive" ] || fail "Backup finished but its archive was not found."
  hash=$(sha256sum -- "$archive"); hash=${hash%% *}
  RECORD="${archive%.zip}.snapshot"
  printf 'bookmarksync-docker-snapshot-v1\nimage=%s\narchive=%s\nsha256=%s\n' "$image" "$(basename -- "$archive")" "$hash" >"$RECORD"
  chmod 600 "$RECORD"
  ok "Verified backup $(basename -- "$archive") ($(du -h "$archive" | cut -f1))"
}

prune() {
  local f n=0
  if [ "$KEEP_IMAGES" -gt 0 ]; then
    for f in $(docker image ls --format '{{.Repository}}:{{.Tag}}' 'bookmarksync' | grep -E '^bookmarksync:rollback-' | tail -n +"$((KEEP_IMAGES + 1))" || true); do
      quiet docker image rm "$f" || true
    done
  fi
  if [ "$KEEP_BACKUPS" -gt 0 ]; then
    for f in $(find "$BACKUP_DIR" -maxdepth 1 -name 'bookmarksync-*.zip' -printf '%T@ %p\n' 2>/dev/null | sort -rn | cut -d' ' -f2 | tail -n +"$((KEEP_BACKUPS + 1))" || true); do
      rm -f -- "$f" "${f%.zip}.snapshot"; n=$((n + 1))
    done
    [ "$n" = 0 ] || say "Removed $n old backup(s); keeping the newest $KEEP_BACKUPS (BMS_KEEP_BACKUPS)."
  fi
}

do_update() {
  need_installed; ensure_tools; ensure_docker; lock
  local old new old_image
  old=$(git -C "$DIR" rev-parse HEAD)
  GIT_TERMINAL_PROMPT=0 quiet git -C "$DIR" fetch --quiet --tags origin || fail "Could not reach GitHub."
  if git -C "$DIR" show-ref --verify --quiet "refs/remotes/origin/$REF"; then new=$(git -C "$DIR" rev-parse "origin/$REF"); else new=$(git -C "$DIR" rev-parse "$REF^{commit}" 2>/dev/null) || fail "Unknown ref $REF."; fi
  if [ "$old" = "$new" ] && [ "$FORCE" != 1 ]; then
    ok "Already up to date at ${old:0:12}. (Use --force to rebuild and restart anyway.)"
    [ -n "$(compose ps --status running -q bookmarksync)" ] || run compose up -d --no-build bookmarksync
    return
  fi
  [ -n "$(git -C "$DIR" status --porcelain --untracked-files=no)" ] && fail "$DIR has local changes to tracked files."
  say "Updating ${old:0:12} -> ${new:0:12}"
  if ! compose exec -T bookmarksync /usr/local/bin/bookmarksync healthcheck >/dev/null 2>&1; then
    warn "The running version is not healthy, so its rollback record may not start either."
    confirm "Continue with the update anyway?" || fail "Update cancelled. Run 'doctor' and 'logs' first."
  fi
  write_env
  take_backup
  old_image=$(docker inspect --format '{{.Image}}' "$(container_id)")
  docker tag "$old_image" "bookmarksync:rollback-${old:0:12}"
  printf '%s %s %s\n' "$(date -u +%FT%TZ)" "$old" "$RECORD" >>"$DIR/.tools/installer-history"
  checkout "$new"
  if ! (build_image); then checkout "$old"; fail "Build failed; still running ${old:0:12}."; fi
  step "Starting the new version"
  run compose up -d --no-build bookmarksync
  if wait_ready; then
    ok "Updated to ${new:0:12}. Rollback record: $RECORD"
    printf '%s %s update\n' "$(date -u +%FT%TZ)" "$new" >>"$DIR/.tools/installer-history"
    prune
    return
  fi
  warn "The new version did not become ready. Restoring ${old:0:12} and its data."
  rollback_to "$RECORD" "$old"
  fail "Update to ${new:0:12} failed and was rolled back. Logs: docker compose --project-directory $DIR logs bookmarksync"
}

rollback_to() { # rollback_to RECORD [COMMIT]
  local record=$1 commit=${2:-} image
  image=$(sed -n 's/^image=//p' "$record")
  run maintain rollback "$record" "$BACKUP_DIR" || fail "Rollback failed. The app may be stopped; recovery files are kept in $BACKUP_DIR."
  docker tag "$image" bookmarksync:local
  [ -n "$commit" ] && checkout "$commit"
  ok "Rolled back to $(basename -- "$record")${commit:+ (source ${commit:0:12})}"
}

do_rollback() {
  need_installed; lock
  local record=${ARGS[0]:-} commit
  if [ -z "$record" ]; then # the newest record this script wrote before an update
    record=$(awk '$3 ~ /\.snapshot$/ {r=$3} END {print r}' "$DIR/.tools/installer-history" 2>/dev/null || true)
  fi
  [ -n "$record" ] && [ -f "$record" ] || fail "No rollback record found in $BACKUP_DIR (give one: rollback /path/to/file.snapshot)."
  commit=$(awk -v r="$record" '$3 == r {c=$2} END {print c}' "$DIR/.tools/installer-history" 2>/dev/null || true)
  say "This restores the data saved in $(basename -- "$record") and the version that was running then."
  say "Changes made since that backup are lost (a backup of the current state is made first)."
  confirm "Roll back now?" || { say "Nothing changed."; return; }
  rollback_to "$record" "$commit"
}

do_backup() { need_installed; lock; take_backup; say "Rollback record: $RECORD"; }

do_status() {
  need_installed
  say "${B}BookmarksSync${N} in $DIR"
  say "  Source:  $(short) ($(git -C "$DIR" log -1 --format=%cd --date=short))"
  say "  Version: $(compose exec -T bookmarksync /usr/local/bin/bookmarksync --version 2>/dev/null | head -1 || echo 'not running')"
  compose ps bookmarksync
  summary
  local n newest
  n=$(find "$BACKUP_DIR" -maxdepth 1 -name 'bookmarksync-*.zip' 2>/dev/null | wc -l)
  newest=$(find "$BACKUP_DIR" -maxdepth 1 -name 'bookmarksync-*.zip' -printf '%T@ %f\n' 2>/dev/null | sort -rn | head -1 | cut -d' ' -f2)
  say "  Backups: $n in $BACKUP_DIR, newest: ${newest:-none}"
}

do_doctor() {
  need_installed
  local bad=0 port c
  check() { if eval "$2" >/dev/null 2>&1; then ok "$1"; else warn "$1: FAILED"; bad=1; fi; }
  check "Docker daemon" "docker info"
  check "Container running" "[ -n \"\$(compose ps --status running -q bookmarksync)\" ]"
  check "Application health check" "compose exec -T bookmarksync /usr/local/bin/bookmarksync healthcheck"
  port=$(env_get BOOKMARKSYNC_HTTP_PORT)
  check "Port ${port:-8080} answers on this machine" "curl -s -o /dev/null --max-time 5 http://127.0.0.1:${port:-8080}/healthz"
  check ".env is private (mode 600)" "[ \"\$(stat -c %a $DIR/.env)\" = 600 ]"
  c=$(env_get BOOKMARKSYNC_MANAGEMENT_CIDRS)
  check "Management networks include 127.0.0.1" "[[ ',$c,' = *,127.0.0.1/32,* || ',$c,' = *,127.0.0.0/8,* ]]"
  check "Backup directory writable by the app (UID 65532)" "[ \"\$(stat -c %u $BACKUP_DIR)\" = 65532 ]"
  check "Disk space below 90%" "[ \"\$(df --output=pcent $DIR | tail -1 | tr -dc 0-9)\" -lt 90 ]"
  [ "$bad" = 0 ] && ok "All checks passed." || fail "Some checks failed (see above)."
}

do_add_admin() {
  need_installed
  local user=${ARGS[0]:-}
  [ -n "$user" ] || ask user "New administrator username" ""
  [ -n "$user" ] || fail "Give a username: add-admin USERNAME"
  create_admin "$user" "${BMS_ADMIN_PASSWORD:-}"
  say "Administrator '$user' created. One-time password (not saved): $ADMIN_PASS"
}

do_uninstall() {
  need_installed
  say "This removes the BookmarksSync containers. Data volumes, $DIR/.env, images and $BACKUP_DIR are kept."
  confirm "Remove the containers?" || { say "Nothing changed."; return; }
  lock
  run maintain uninstall
}

menu() {
  say "${B}BookmarksSync${N} installer and maintenance"
  if installed; then say "Installed in $DIR at $(short)."; else say "Not installed on this machine yet."; fi
  say ""
  say "  1) Install"
  say "  2) Update to the latest version"
  say "  3) Back up now"
  say "  4) Roll back to the last backup"
  say "  5) Status"
  say "  6) Health check"
  say "  7) Show logs"
  say "  8) Add an administrator"
  say "  9) Uninstall (keeps data)"
  say "  q) Quit"
  local c="" def; installed && def=2 || def=1
  read -rp "Choose [$def]: " c || true
  case "${c:-$def}" in
    1) do_install ;; 2) do_update ;; 3) do_backup ;; 4) do_rollback ;; 5) do_status ;; 6) do_doctor ;;
    7) compose logs --tail 200 bookmarksync ;; 8) do_add_admin ;; 9) do_uninstall ;; q|Q) say "Bye." ;;
    *) fail "Unknown choice: $c" ;;
  esac
}

case "${CMD:-}" in
  "") if [ -t 0 ] && [ "$YES" != 1 ]; then menu; elif installed; then do_update; else do_install; fi ;;
  install) do_install ;;
  update|upgrade) do_update ;;
  rollback) do_rollback ;;
  backup) do_backup ;;
  status) do_status ;;
  doctor) do_doctor ;;
  logs) need_installed; compose logs --tail 200 bookmarksync ;;
  add-admin) do_add_admin ;;
  uninstall) do_uninstall ;;
  *) fail "Unknown command: $CMD (see: help)" ;;
esac
say ""
say "Log: $LOG  ·  Help: https://github.com/atikansari-ghr/BookmarksSync#readme"
