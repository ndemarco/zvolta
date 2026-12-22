#!/usr/bin/env bash
# Runs the packaged systemd unit against the test pool and checks that the
# daemon can create and destroy snapshots under the unit's restrictions, and
# that postinstall.sh restarts it only when the binary changed.
#
# For throwaway CI machines: it installs to /usr/local/bin, /etc and
# /lib/systemd. Needs the pool from setup-test-pool.sh.
# Usage: sudo ./scripts/test-service.sh <zvolta binary> <second build of it>
set -euo pipefail

BINARY="$1"
UPGRADE="$2"
DATASET="zvolta-test/data"
cd "$(dirname "$0")/.."

fail() {
    echo "FAIL: $*" >&2
    systemctl status zvolta --no-pager >&2 || true
    journalctl -u zvolta --no-pager -n 50 >&2 || true
    exit 1
}

snapshots() { zfs list -H -o name -t snapshot -r "$DATASET"; }
main_pid() { systemctl show -p MainPID --value zvolta; }

if [ -e /etc/zvolta/zvolta.toml ]; then
    echo "zvolta is already installed here; refusing to overwrite it" >&2
    exit 1
fi

install -m 0755 "$BINARY" /usr/local/bin/zvolta
install -D -m 0644 configs/zvolta.toml.example /etc/zvolta/zvolta.toml.example
echo 'datasets = ["zvolta-test"]' > /etc/zvolta/zvolta.toml
install -m 0644 configs/zvolta.service /lib/systemd/system/zvolta.service

# The older of these two is past retention, so the daemon must destroy it.
zfs snapshot "${DATASET}@zvolta_hourly_2020-01-01T00-00-00Z"
zfs set org.zvolta:autosnap=on org.zvolta:autoprune=on org.zvolta:snapshot-hourly=1 "$DATASET"

./scripts/postinstall.sh
[ "$(main_pid)" = 0 ] || fail "postinstall started a service that was not running"

# Type=notify: start returns only after the daemon reports that it is ready.
systemctl start zvolta || fail "service did not start"
for _ in $(seq 1 20); do
    snapshots | grep -q '@zvolta_20[2-9]' && ! snapshots | grep -q '@zvolta_hourly_2020' && break
    sleep 0.5
done
snapshots | grep -q '@zvolta_20[2-9]' || fail "no snapshot was created"
snapshots | grep -q '@zvolta_hourly_2020' && fail "the expired snapshot was not destroyed"
[ -f /run/zvolta/zvolta.pid ] || fail "no lock file in /run/zvolta"

pid="$(main_pid)"
./scripts/postinstall.sh
[ "$(main_pid)" = "$pid" ] || fail "postinstall restarted an unchanged binary"

install -m 0755 "$UPGRADE" /usr/local/bin/zvolta
./scripts/postinstall.sh
systemctl is-active --quiet zvolta || fail "service is not running after the upgrade"
[ "$(main_pid)" != "$pid" ] || fail "postinstall did not restart after the binary changed"

systemctl stop zvolta
echo "PASS: service creates and prunes snapshots, and restarts on upgrade"
