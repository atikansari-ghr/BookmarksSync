#!/usr/bin/env bash
# BookmarksSync: one-line installer and maintenance menu for a Debian LXC, VM or server.
# Installs the published, provenance-verified Linux build as a systemd service (no Docker).
#
#   bash -c "$(curl -fsSL https://raw.githubusercontent.com/atikansari-ghr/BookmarksSync/main/bookmarksync.sh)"
#
# Without a command it shows a menu. Commands (add them after `--`, e.g.
#   bash -c "$(curl -fsSL .../bookmarksync.sh)" -- update):
#   install          install the newest verified build, create the first administrator, start
#   update           back up, then upgrade to the newest verified build (rolls back on failure)
#   backup           make a verified backup now (default folder /var/backups/bookmarksync)
#   status           show the service, version and local readiness
#   repair           reinstall the installed build and service files (data is kept)
#   logs             show the last 200 log lines
#   uninstall        remove the service and program; data, settings and backups are kept
#   help             this text
# Options: --ref BRANCH (installer source, default main), --yes (no questions where possible)
#
# Unattended install settings (environment variables, all optional):
#   BOOKMARKSYNC_PUBLIC_URL, BOOKMARKSYNC_LISTEN (default 0.0.0.0:8080),
#   BOOKMARKSYNC_MANAGEMENT_CIDRS, BMS_BACKUP_DIR (default /var/backups/bookmarksync)
#
# Needs: Debian 12 or 13 (amd64) with systemd, root, Internet access to github.com.
# For Docker instead, follow "Install with Docker" in the README.
set -Eeuo pipefail
umask 027
export LANG=C.UTF-8 LC_ALL=C.UTF-8

REPO=atikansari-ghr/BookmarksSync
REF=main
YES=0
CMD=""
BACKUP_DIR=${BMS_BACKUP_DIR:-/var/backups/bookmarksync}
ENV_FILE=/etc/bookmarksync/bookmarksync.env
BINARY=/usr/local/bin/bookmarksync
LOG=/var/log/bookmarksync-installer.log

while [ $# -gt 0 ]; do
  case "$1" in
    --ref) [ $# -ge 2 ] || { echo "--ref needs a branch or tag" >&2; exit 2; }; REF=$2; shift 2 ;;
    --ref=*) REF=${1#--ref=}; shift ;;
    --yes|-y) YES=1; shift ;;
    -h|--help|help) CMD=help; shift ;;
    --) shift ;;
    -*) echo "Unknown option: $1 (see: help)" >&2; exit 2 ;;
    *) [ -z "$CMD" ] && CMD=$1 || { echo "Unexpected argument: $1" >&2; exit 2; }; shift ;;
  esac
done
[[ "$REF" =~ ^[A-Za-z0-9._/-]{1,100}$ ]] || { echo "Invalid --ref" >&2; exit 2; }
[[ "$BACKUP_DIR" = /* && "$BACKUP_DIR" =~ ^[A-Za-z0-9._/-]+$ && "$BACKUP_DIR" != *..* ]] || { echo "BMS_BACKUP_DIR must be a simple absolute path" >&2; exit 2; }

if [ -t 1 ]; then B=$'\033[1m'; G=$'\033[32m'; Y=$'\033[33m'; R=$'\033[31m'; C=$'\033[36m'; N=$'\033[0m'; else B=''; G=''; Y=''; R=''; C=''; N=''; fi
say() { printf '%s\n' "$*"; }
step() { printf '\n%s==> %s%s\n' "$B$C" "$*" "$N"; }
ok() { printf '%s✔ %s%s\n' "$G" "$*" "$N"; }
warn() { printf '%s! %s%s\n' "$Y" "$*" "$N" >&2; }
fail() { printf '%s✘ %s%s\n' "$R" "$*" "$N" >&2; exit 1; }

usage() { sed -n '2,/^set -Eeuo/p' "${BASH_SOURCE[0]:-$0}" 2>/dev/null | grep '^#' | sed 's/^# \{0,1\}//' || true; }
if [ "$CMD" = help ]; then
  usage
  [ -f "${BASH_SOURCE[0]:-}" ] || say "Commands: install | update | backup | status | repair | logs | uninstall | help"
  exit 0
fi

ask() { # ask VAR "Question" default
  local __var=$1 __q=$2 __def=${3:-} __a=""
  if [ "$YES" = 1 ] || [ ! -t 0 ]; then printf -v "$__var" '%s' "$__def"; return; fi
  read -rp "$__q [${__def}]: " __a || true
  printf -v "$__var" '%s' "${__a:-$__def}"
}
confirm() { [ "$YES" = 1 ] && return 0; [ -t 0 ] || return 1; local a=""; read -rp "$1 [y/N] " a || true; [[ "${a:-n}" =~ ^[Yy] ]]; }

# ------------------------------------------------------------------ checks
[ "$(id -u)" -eq 0 ] || fail "Run this as root (for example: sudo -i, or pct enter <id> on Proxmox)."
# shellcheck source=/dev/null
. /etc/os-release 2>/dev/null || true
[ "${ID:-}" = debian ] || fail "This installer is for Debian (found ${PRETTY_NAME:-an unknown system}). Use the Docker steps in the README instead."
[ "$(dpkg --print-architecture 2>/dev/null)" = amd64 ] || fail "BookmarksSync builds are published for amd64 only."
[ -d /run/systemd/system ] || fail "systemd is not running. Use a systemd-based Debian LXC or VM."
touch "$LOG" && chmod 600 "$LOG"
printf '\n===== %s bookmarksync.sh %s (ref %s)\n' "$(date -Is)" "${CMD:-menu}" "$REF" >>"$LOG"

installed() { [ -x "$BINARY" ] && [ -f "$ENV_FILE" ] && systemctl cat bookmarksync.service >/dev/null 2>&1; }
need_installed() { installed || fail "BookmarksSync is not installed here yet. Choose 'install' first."; }
env_get() { sed -n "s/^$1=//p" "$ENV_FILE" 2>/dev/null | tail -1; }
installed_commit() { "$BINARY" --version 2>/dev/null | sed -n 's/.*(commit \([0-9a-f]\{40\}\).*/\1/p'; }

ensure_tools() {
  local missing=()
  for t in curl python3 flock sha256sum; do command -v "$t" >/dev/null || missing+=("$t"); done
  dpkg -s ca-certificates >/dev/null 2>&1 || missing+=(ca-certificates)
  [ ${#missing[@]} -eq 0 ] && return
  step "Installing prerequisites: curl ca-certificates python3 util-linux"
  DEBIAN_FRONTEND=noninteractive apt-get update -q >>"$LOG" 2>&1
  DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends curl ca-certificates python3 util-linux coreutils >>"$LOG" 2>&1 \
    || fail "apt-get install failed (see $LOG)."
}

WORK=""
cleanup() { [ -z "$WORK" ] || rm -rf -- "$WORK"; }
trap cleanup EXIT
get_installer() { # download the Debian service installer for $REF into a private temp folder
  WORK=$(mktemp -d)
  INSTALLER="$WORK/bookmarksync-installer"
  curl -fsSL --proto '=https' "https://raw.githubusercontent.com/$REPO/$REF/scripts/debian/bookmarksync" -o "$INSTALLER" \
    || fail "Could not download the installer from GitHub ($REF)."
  head -n 2 "$INSTALLER" | grep -q 'Managed by BookmarksSync installer' || fail "The downloaded installer looks wrong."
  chmod 700 "$INSTALLER"
}

latest_tag() {
  curl -fsSL --proto '=https' -H 'Accept: application/vnd.github+json' "https://api.github.com/repos/$REPO/releases?per_page=30" | python3 -c '
import json, re, sys
rel = [r for r in json.load(sys.stdin) if re.fullmatch(r"build-[0-9a-f]{40}", r.get("tag_name", "")) and not r.get("draft") and r.get("published_at")]
rel.sort(key=lambda r: r["published_at"], reverse=True)
print(rel[0]["tag_name"] if rel else "")'
}

wait_ready() {
  local listen port
  listen=$(env_get BOOKMARKSYNC_LISTEN); port=${listen##*:}
  for _ in $(seq 1 30); do
    curl --noproxy '*' -fs -o /dev/null --max-time 3 "http://127.0.0.1:${port:-8080}/readyz" && return 0
    sleep 1
  done
  return 1
}

set_env() { # set_env KEY VALUE in the service environment file, keeping everything else
  local tmp
  tmp=$(mktemp /etc/bookmarksync/.env.XXXXXX)
  grep -v "^$1=" "$ENV_FILE" >"$tmp" || true
  printf '%s=%s\n' "$1" "$2" >>"$tmp"
  chmod 600 "$tmp"; mv -f -- "$tmp" "$ENV_FILE"
}

summary() {
  local url listen ip
  url=$(env_get BOOKMARKSYNC_PUBLIC_URL); listen=$(env_get BOOKMARKSYNC_LISTEN); ip=$(hostname -I 2>/dev/null | awk '{print $1}')
  say ""
  say "${B}BookmarksSync is running${N} ($("$BINARY" --version 2>/dev/null | awk '{print $2}'))"
  say "  Web interface:         ${url}"
  say "  Reverse proxy target:  http://${ip:-<this-server>}:${listen##*:}"
  say "  Floccus server URL:    ${url}  (create an app password under Connections)"
  say "  Settings:              $ENV_FILE    Data: /var/lib/bookmarksync"
  say "  Service:               systemctl status bookmarksync"
}

# ------------------------------------------------------------------ actions
do_install() {
  if installed; then
    warn "BookmarksSync is already installed ($("$BINARY" --version 2>/dev/null | awk '{print $2}'))."
    if confirm "Update it to the newest version instead?"; then do_update; fi
    return
  fi
  [ -t 0 ] || fail "The first install asks for the administrator password, so it needs a terminal."
  ensure_tools
  step "Settings"
  say "BookmarksSync sits behind an HTTPS reverse proxy (Caddy, Nginx Proxy Manager, Traefik, Pangolin...)."
  say "Browser sign-in only works on the exact public HTTPS address entered here. Floccus uses it too."
  local url cidrs listen
  ask url "Public HTTPS address (for example https://bookmarks.example.com)" "${BOOKMARKSYNC_PUBLIC_URL:-}"
  [[ "$url" =~ ^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?/?$ ]] || fail "Enter an https:// address such as https://bookmarks.example.com"
  ask listen "Listen address and port" "${BOOKMARKSYNC_LISTEN:-0.0.0.0:8080}"
  say ""
  say "Until a MaxMind country database is added (Administration > Security & Access), only these"
  say "management networks can reach the server. Include your LAN and your reverse proxy."
  ask cidrs "Management networks (comma-separated CIDRs)" "${BOOKMARKSYNC_MANAGEMENT_CIDRS:-10.0.0.0/8,172.16.0.0/12,192.168.0.0/16}"
  export BOOKMARKSYNC_PUBLIC_URL=${url%/} BOOKMARKSYNC_LISTEN=$listen BOOKMARKSYNC_MANAGEMENT_CIDRS=$cidrs
  get_installer
  step "Installing the newest verified build (GitHub CLI, checksum and build provenance)"
  say "You will be asked for the first administrator's username and password."
  "$INSTALLER" install || fail "Installation failed. Nothing is running yet; fix the error above and run this again."
  # Let administrators manage the MaxMind country database from the web interface.
  if [ -z "$(env_get BOOKMARKSYNC_GEOIP_UPDATES)" ]; then
    set_env BOOKMARKSYNC_GEOIP_UPDATES app
    set_env BOOKMARKSYNC_GEOIP_DB /var/lib/bookmarksync/geoip/GeoLite2-Country.mmdb
    systemctl restart bookmarksync.service
    wait_ready || fail "The service did not come back after enabling the web-managed country database (journalctl -u bookmarksync)."
  fi
  install -d -m 700 "$BACKUP_DIR"
  ok "Installed."
  summary
  say ""
  say "Next: point your reverse proxy at the target above, sign in, add a passkey, then enter a free"
  say "MaxMind licence key under Administration > Security & Access > Country database."
  say "Update later with the same one-line command (choose Update)."
}

do_update() {
  need_installed; ensure_tools
  local tag current
  tag=$(latest_tag); [[ "$tag" =~ ^build-[0-9a-f]{40}$ ]] || fail "Could not find a published build on GitHub."
  current=$(installed_commit)
  if [ "build-$current" = "$tag" ]; then ok "Already up to date (${tag:6:12})."; return; fi
  say "Updating ${current:0:12} -> ${tag:6:12}"
  get_installer
  step "Updating (a full backup and rollback snapshot is made first; a failed start rolls back)"
  "$INSTALLER" upgrade --tag "$tag" || fail "Update failed. The installer restored the previous version if it could (see above)."
  ok "Updated to ${tag:6:12}."
}

do_backup() {
  need_installed
  install -d -m 700 "$BACKUP_DIR"
  get_installer
  step "Backing up (the service stops for a moment)"
  "$INSTALLER" backup --output "$BACKUP_DIR/bookmarksync-$(date -u +%Y%m%dT%H%M%SZ).zip"
  say "Copy backups to another machine as well. Scheduled backups: Administration > Backups & Recovery."
}

do_repair() {
  need_installed
  local current; current=$(installed_commit)
  [[ "$current" =~ ^[0-9a-f]{40}$ ]] || fail "Cannot tell which build is installed; use update instead."
  get_installer
  "$INSTALLER" repair --tag "build-$current"
}

do_status() {
  need_installed
  get_installer
  "$INSTALLER" diagnostics || true
  summary
}

do_uninstall() {
  need_installed
  say "This removes the service and program. Data (/var/lib/bookmarksync), settings and backups are kept."
  confirm "Uninstall BookmarksSync?" || { say "Nothing changed."; return; }
  get_installer
  "$INSTALLER" uninstall
}

menu() {
  say "${B}BookmarksSync${N} for Debian LXC: installer and maintenance"
  if installed; then say "Installed: $("$BINARY" --version 2>/dev/null | awk '{print $2}')"; else say "Not installed on this machine yet."; fi
  say ""
  say "  1) Install"
  say "  2) Update to the newest version"
  say "  3) Back up now"
  say "  4) Status"
  say "  5) Repair"
  say "  6) Show logs"
  say "  7) Uninstall (keeps data)"
  say "  q) Quit"
  local c="" def; installed && def=2 || def=1
  read -rp "Choose [$def]: " c || true
  case "${c:-$def}" in
    1) do_install ;; 2) do_update ;; 3) do_backup ;; 4) do_status ;; 5) do_repair ;;
    6) journalctl -u bookmarksync.service -n 200 --no-pager ;; 7) do_uninstall ;; q|Q) say "Bye." ;;
    *) fail "Unknown choice: $c" ;;
  esac
}

case "${CMD:-}" in
  "") if [ -t 0 ] && [ "$YES" != 1 ]; then menu; elif installed; then do_update; else do_install; fi ;;
  install) do_install ;;
  update|upgrade) do_update ;;
  backup) do_backup ;;
  status) do_status ;;
  repair) do_repair ;;
  logs) need_installed; journalctl -u bookmarksync.service -n 200 --no-pager ;;
  uninstall) do_uninstall ;;
  *) fail "Unknown command: $CMD (see: help)" ;;
esac
say ""
say "Help: https://github.com/$REPO#readme"
