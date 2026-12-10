#!/usr/bin/env bash
# Installs the optional BookmarksSync NFS share helper on the host.
#
# The web interface can then mount and unmount NFS exports used as backup
# destinations. The service itself never gets root: it writes small JSON
# requests into a queue, and a root systemd unit validates them and runs
# mount(8)/umount(8) on fixed mount points under the mount root. SMB shares do
# not need this helper.
#
#   Docker:  sudo bash scripts/share-helper/setup.sh --image bookmarksync:local
#            then add compose.shares.yaml to your compose files and recreate.
#   Debian:  sudo bash scripts/share-helper/setup.sh --native
#            (uses /usr/local/bin/bookmarksync and the bookmarksync account)
#   Remove:  sudo bash scripts/share-helper/setup.sh --uninstall
set -Eeuo pipefail
umask 022

marker='# Managed by BookmarksSync share helper setup'
queue=/var/lib/bookmarksync-shares
mount_root=/srv/bookmarksync-shares
runtime=/usr/local/libexec/bookmarksync-share-helper
units=/etc/systemd/system
env_file=/etc/bookmarksync/bookmarksync.env
owner_text='BookmarksSync share helper queue'

fail() { printf 'BookmarksSync share helper setup: %s\n' "$1" >&2; exit 1; }
note() { printf 'BookmarksSync share helper setup: %s\n' "$1"; }

mode=''; image=''; binary=''; app_user=''; install_deps=0
while (($#)); do
  case "$1" in
    --image) [[ $# -ge 2 && -z "$mode" ]] || fail 'invalid --image'; mode=docker; image=$2; shift 2;;
    --native) [[ -z "$mode" ]] || fail 'choose one of --image, --native, --uninstall'; mode=native; shift;;
    --binary) [[ $# -ge 2 ]] || fail 'invalid --binary'; binary=$2; shift 2;;
    --app-user) [[ $# -ge 2 ]] || fail 'invalid --app-user'; app_user=$2; shift 2;;
    --install-deps) install_deps=1; shift;;
    --uninstall) [[ -z "$mode" ]] || fail 'choose one of --image, --native, --uninstall'; mode=uninstall; shift;;
    -h|--help) sed -n '2,15p' "$0"; exit 0;;
    *) fail "unknown option $1 (use --image IMAGE, --native or --uninstall)";;
  esac
done
[[ -n "$mode" ]] || fail 'use --image IMAGE (Docker), --native (Debian service) or --uninstall'
[[ "$(id -u)" = 0 ]] || fail 'run as root'
command -v systemctl >/dev/null || fail 'systemd is required'

managed_or_absent() {
  [[ ! -L "$1" ]] || fail "refusing symlinked $1"
  if [[ -e "$1" ]]; then grep -Fxq "$marker" "$1" || fail "refusing to replace unmanaged $1"; fi
}

if [[ "$mode" = uninstall ]]; then
  for unit in bookmarksync-shares.path bookmarksync-shares.service; do
    if [[ -f "$units/$unit" ]] && grep -Fxq "$marker" "$units/$unit"; then
      systemctl disable --now "$unit" >/dev/null 2>&1 || true
      rm -f -- "$units/$unit"
    fi
  done
  systemctl daemon-reload
  if [[ -d "$mount_root" ]]; then
    for point in "$mount_root"/*; do
      [[ -d "$point" ]] || continue
      if mountpoint -q -- "$point"; then umount -- "$point" || note "could not unmount $point (busy?)"; fi
      rmdir -- "$point" 2>/dev/null || true
    done
  fi
  if [[ -f "$runtime" ]] && grep -aFq 'share-helper' "$runtime"; then rm -f -- "$runtime"; fi
  if [[ -f "$queue/OWNER" ]] && grep -Fxq "$owner_text" "$queue/OWNER"; then rm -rf -- "$queue"; fi
  if [[ -f "$env_file" ]]; then sed -i '/^BOOKMARKSYNC_SHARE_\(HELPER_DIR\|MOUNT_ROOT\)=/d' "$env_file"; fi
  note 'removed. Remove compose.shares.yaml from your compose files (Docker) or restart bookmarksync (Debian).'
  exit 0
fi

# NFS client tools: mount.nfs comes from nfs-common on Debian.
if ! command -v mount.nfs >/dev/null && [[ ! -x /sbin/mount.nfs && ! -x /usr/sbin/mount.nfs ]]; then
  if ((install_deps)); then
    apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install --yes --no-install-recommends nfs-common
  else
    fail 'NFS client missing: run apt-get install nfs-common (or re-run with --install-deps)'
  fi
fi

work=$(mktemp -d /tmp/bookmarksync-share-setup.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT
if [[ "$mode" = docker ]]; then
  command -v docker >/dev/null || fail 'docker is required for --image'
  [[ "$image" =~ ^[A-Za-z0-9][A-Za-z0-9._/:@-]*$ ]] || fail 'invalid image name'
  cid=$(docker create --entrypoint /usr/local/bin/bookmarksync "$image" --version)
  docker cp "$cid:/usr/local/bin/bookmarksync" "$work/bookmarksync" >/dev/null || { docker rm "$cid" >/dev/null; fail 'could not copy the binary from the image'; }
  docker rm "$cid" >/dev/null
  binary=$work/bookmarksync
  app_user=${app_user:-65532}
else
  binary=${binary:-/usr/local/bin/bookmarksync}
  app_user=${app_user:-bookmarksync}
fi
[[ -f "$binary" && ! -L "$binary" ]] || fail "binary not found: $binary"
"$binary" share-helper --help >/dev/null 2>&1 || fail 'this BookmarksSync build has no share helper; update BookmarksSync first'
app_uid=$(id -u -- "$app_user" 2>/dev/null || true)
[[ -z "$app_uid" && "$app_user" =~ ^[0-9]+$ ]] && app_uid=$app_user
[[ "$app_uid" =~ ^[0-9]+$ && "$app_uid" != 0 ]] || fail "unknown or root service account: $app_user"

for target in "$queue" "$queue/inbox" "$queue/state" "$queue/desired" "$mount_root"; do
  [[ ! -L "$target" && ( ! -e "$target" || -d "$target" ) ]] || fail "unsafe path $target"
done
if [[ -e "$queue" ]]; then
  [[ -f "$queue/OWNER" ]] && grep -Fxq "$owner_text" "$queue/OWNER" || fail "refusing unmanaged $queue"
fi
managed_or_absent "$units/bookmarksync-shares.service"
managed_or_absent "$units/bookmarksync-shares.path"

install -d -o 0 -g 0 -m 755 "$queue" "$queue/state" "$mount_root" /usr/local/libexec
install -d -o 0 -g 0 -m 700 "$queue/desired"
install -d -o "$app_uid" -g 0 -m 700 "$queue/inbox"
printf '%s\n' "$owner_text" > "$queue/OWNER"; chmod 644 "$queue/OWNER"
install -o 0 -g 0 -m 755 "$binary" "$runtime"

cat > "$units/bookmarksync-shares.service" <<UNIT
$marker
[Unit]
Description=Mount NFS backup shares requested by BookmarksSync
Wants=network-online.target
After=network-online.target remote-fs-pre.target
Before=docker.service bookmarksync.service
[Service]
Type=oneshot
# The mount root is its own shared mount so that containers which bind it with
# rslave propagation see shares mounted later.
ExecStartPre=/bin/sh -c 'mountpoint -q $mount_root || mount --bind $mount_root $mount_root'
ExecStartPre=/bin/mount --make-shared $mount_root
ExecStart=$runtime share-helper --queue $queue --mount-root $mount_root
UMask=0022
NoNewPrivileges=true
TimeoutStartSec=15min
[Install]
WantedBy=multi-user.target
UNIT
cat > "$units/bookmarksync-shares.path" <<UNIT
$marker
[Unit]
Description=Watch BookmarksSync share requests
[Path]
DirectoryNotEmpty=$queue/inbox
Unit=bookmarksync-shares.service
[Install]
WantedBy=paths.target
UNIT
chmod 644 "$units/bookmarksync-shares.service" "$units/bookmarksync-shares.path"
systemctl daemon-reload
systemctl enable bookmarksync-shares.service >/dev/null
systemctl enable --now bookmarksync-shares.path >/dev/null
systemctl start bookmarksync-shares.service
"$runtime" share-helper --queue "$queue" --mount-root "$mount_root" --check >/dev/null

if [[ "$mode" = native ]]; then
  [[ -f "$env_file" && ! -L "$env_file" ]] || fail "service environment file missing: $env_file"
  sed -i '/^BOOKMARKSYNC_SHARE_\(HELPER_DIR\|MOUNT_ROOT\)=/d' "$env_file"
  printf 'BOOKMARKSYNC_SHARE_HELPER_DIR=%s\nBOOKMARKSYNC_SHARE_MOUNT_ROOT=%s\n' "$queue" "$mount_root" >> "$env_file"
  note 'installed. Restart the service: systemctl restart bookmarksync'
else
  note 'installed. Add compose.shares.yaml, for example:'
  note '  docker compose -f compose.yaml -f compose.shares.yaml up -d --force-recreate bookmarksync'
fi
