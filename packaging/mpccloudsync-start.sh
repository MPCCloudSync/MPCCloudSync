#!/bin/sh
# MPC Cloud Sync (Cloud Sync in MENU): start the daemon. The mode slot shim (modeslot.so, this addin's library) runs this, detached and without
# LD_PRELOAD, each time MPC starts. The daemon runs in its own transient unit, so it outlives MPC restarts (uploads carry
# on, mounts stay) and a crash restarts it.
D=$(cd "$(dirname "$0")" && pwd)
U=mpccloudsync
BIN="$D/mpccloudsyncd"
log() { echo "mpccloudsync: $*" >&2; }
[ -x "$BIN" ] || { log "no $BIN"; exit 1; }

# Register the tile for whichever copy of the shim owns the tiles on the next start (another addin's, say).
mkdir -p /data/mpc-addins/modeslot.d
if ! cmp -s "$D/tile.slot" /data/mpc-addins/modeslot.d/mpccloudsync.slot 2>/dev/null; then
    cp "$D/tile.slot" /data/mpc-addins/modeslot.d/mpccloudsync.slot.new && mv /data/mpc-addins/modeslot.d/mpccloudsync.slot.new /data/mpc-addins/modeslot.d/mpccloudsync.slot
fi
mkdir -p /run/openmpc-page/slots/mpccloudsync

pid=$(systemctl show -p MainPID --value "$U" 2>/dev/null)
if [ -n "$pid" ] && [ "$pid" != 0 ] && [ "$(readlink "/proc/$pid/exe")" = "$BIN" ]; then
    exit 0   # already running (MPC restarted, the daemon didn't)
fi
systemctl stop "$U" 2>/dev/null
systemctl reset-failed "$U" 2>/dev/null
if command -v systemd-run >/dev/null 2>&1; then
    systemd-run --unit="$U" --collect --quiet -p Restart=on-failure -p RestartSec=5 -p TimeoutStopSec=30 \
        "$BIN" --dir "$D" && log "started $BIN"
else
    nohup "$BIN" --dir "$D" >/dev/null 2>&1 &
    log "started $BIN (no systemd-run)"
fi
