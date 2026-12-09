#!/usr/bin/env bash
# Regression test for the Docker install helper (scripts/docker/install.sh), run as root on a disposable host.
#
#   sudo bash scripts/docker/test-installer.sh            # static checks + full Docker lifecycle
#   BMS_TEST_STATIC_ONLY=1 bash scripts/docker/test-installer.sh
#
# The lifecycle installs this checkout into a temporary directory with a temporary backup
# directory and port, then runs doctor, backup, update --force, add-admin, rollback and
# uninstall. It removes only its own throwaway Compose project and volumes at the end.
# Set BMS_BUILD=0 to reuse an existing bookmarksync:local image instead of building.
set -Eeuo pipefail
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
script="$root/scripts/docker/install.sh"
fail() { printf 'FAIL %s\n' "$1" >&2; exit 1; }

bash -n "$script" || fail 'syntax'
if command -v shellcheck >/dev/null 2>&1; then shellcheck -S warning -e SC2010 "$script" || fail 'shellcheck'; fi
bash "$script" help | grep -q 'update' || fail 'help text'
bash "$script" --ref 'bad ref' status >/dev/null 2>&1 && fail 'invalid ref accepted'
bash "$script" --dir relative status >/dev/null 2>&1 && fail 'relative dir accepted'
printf 'PASS static checks\n'
[[ "${BMS_TEST_STATIC_ONLY:-0}" = 1 ]] && exit 0
[[ "$(id -u)" = 0 ]] || fail 'lifecycle test needs root'

work=$(mktemp -d /tmp/bms-installer-test.XXXXXX)
app="$work/app"; backups="$work/backups"; log="$work/installer.log"
src="$work/src.git"
cleanup() {
  if [[ -f "$app/compose.yaml" ]]; then docker compose --project-directory "$app" -f "$app/compose.yaml" down -v >/dev/null 2>&1 || true; fi
  rm -rf -- "$work"
}
trap cleanup EXIT
# A bare copy of this checkout's HEAD under a branch name the installer can check out.
# A plain (non-preserving) copy is owned by root, so git's ownership check passes in CI,
# where this runs as root against a checkout owned by the runner user.
cp -r "$root/.git" "$src"
git --git-dir="$src" config core.bare true
git --git-dir="$src" update-ref refs/heads/installer-test "$(git --git-dir="$src" rev-parse HEAD)"
t() {
  env BMS_REPO_URL="file://$src" BMS_LOG="$log" BMS_SKIP_DOCKER_INSTALL=1 BMS_PORT=18088 BMS_ADMIN_USER=admin BMS_PROJECT=bmsinstallertest \
    bash "$script" --dir "$app" --backup-dir "$backups" --ref installer-test --yes "$@"
}
out=$(t install 2>&1) || { printf '%s\n' "$out"; fail 'install'; }
pass=$(printf '%s\n' "$out" | sed -n 's/^  Password: //p')
[[ ${#pass} -ge 20 ]] || fail 'no one-time administrator password printed'
! grep -qF "$pass" "$log" || fail 'administrator password written to the log'
[[ "$(stat -c %a "$app/.env")" = 600 ]] || fail '.env is not private'
code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' -H 'Origin: http://localhost:18088' \
  --data "{\"username\":\"admin\",\"password\":\"$pass\"}" http://localhost:18088/api/v1/auth/login)
[[ "$code" = 200 ]] || fail "administrator sign-in returned $code"
t install >/dev/null 2>&1 || fail 'second install is not idempotent'
t doctor >/dev/null 2>&1 || fail 'doctor'
t backup >/dev/null 2>&1 || fail 'backup'
t update --force >/dev/null 2>&1 || fail 'update --force'
t add-admin later >/dev/null 2>&1 || fail 'add-admin'
t rollback >/dev/null 2>&1 || fail 'rollback'
users=$(docker compose --project-directory "$app" -f "$app/compose.yaml" exec -T bookmarksync bookmarksync user list --data-dir /var/lib/bookmarksync)
grep -q '^1 *admin' <<<"$users" || fail 'admin missing after rollback'
! grep -q 'later' <<<"$users" || fail 'rollback did not restore the earlier data'
t doctor >/dev/null 2>&1 || fail 'doctor after rollback'
t uninstall >/dev/null 2>&1 || fail 'uninstall'
[[ -z "$(docker compose --project-directory "$app" -f "$app/compose.yaml" ps -a -q)" ]] || fail 'containers left after uninstall'
docker volume inspect bmsinstallertest_bookmarksync-data >/dev/null 2>&1 || fail 'uninstall removed the data volume'
printf 'PASS installer lifecycle\n'
