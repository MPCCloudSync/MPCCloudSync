#!/bin/sh
# MPC Cloud Sync's launcher: the Cloud Sync tile in the mode menu (MPC 3.11 and later, with the Launchers enhancement
# on). Each tap installs or repairs the sync service and starts it, so one tap brings syncing back after a firmware
# update. It's safe to run any number of times, and it never touches sign-ins or settings.
#
# MPC runs launch32.sh or launch64.sh (launcher.json), which run this with the build's chip: armv7 or aarch64. It runs as
# root in its own systemd unit, with AZ0X_SCRIPT_SRCDIR set to this folder (mpc-sdk: features/code/launchers/docs/
# launching.md). The one-line installer and Update now run it the same way, as  sh launch.sh [armv7|aarch64].
#
# 1. Copy the program into /data/mpc-addins/mpccloudsync when it's missing, damaged, older than this folder's copy, or a
#    different build of the same version.
# 2. Put mpccloudsync.service in /usr/lib/systemd/system when it's missing or different. A firmware update removes it.
#    systemd reads unit files before /etc is mounted (/etc is an overlay kept on /data), so a unit in /etc wouldn't start
#    at power-on. The system files are read-only: they're made writable only while the two files are written.
# 3. Start the service and check that it's running.
# 4. Tapped on the MPC: show Cloud Sync's screens with mpccloudsync-screen, which pauses MPC while they're shown and
#    wakes it when you return, so the project stays open. An MPC that can't be paused is stopped and started again
#    instead (launching.md describes stopping MPC). Syncing carries on throughout.
# What it did goes to /data/mpc-addins/mpccloudsync/launcher.log.

R=${MPCCLOUDSYNC_ROOT-}   # for tests only: a folder that stands in for /
SRC=${AZ0X_SCRIPT_SRCDIR:-$(cd "$(dirname "$0")" && pwd)}
D=$R/data/mpc-addins/mpccloudsync
UNITDIR=$R/usr/lib/systemd/system
UNIT=mpccloudsync.service
LOCK=$R/run/mpccloudsync-launcher.lock
LOG=$D/launcher.log
FILES="mpccloudsyncd mpccloudsync-nsmount mpccloudsync-screen"

mkdir -p "$D"
log() {
    # (the folder is gone once Uninstall, tapped on the screens, has finished)
    [ ! -d "$D" ] || echo "$(date '+%Y-%m-%d %H:%M:%S') $*" >> "$LOG"
    echo "Cloud Sync: $*" >&2
}
fail() {
    log "$*"
    exit 1
}
if [ -f "$LOG" ] && [ "$(wc -c < "$LOG")" -gt 131072 ]; then
    tail -n 400 "$LOG" > "$LOG.tmp" && mv -f "$LOG.tmp" "$LOG"
fi

# Each tap starts a new copy of this script, so only one runs at a time. The lock is in /run, so it's gone after a restart.
mkdir -p "$R/run"
if ! mkdir "$LOCK" 2>/dev/null; then
    old=$(cat "$LOCK/pid" 2>/dev/null)
    if [ -n "$old" ] && kill -0 "$old" 2>/dev/null; then
        log "already running (process $old)"
        exit 0
    fi
    rm -rf "$LOCK"
    mkdir "$LOCK" 2>/dev/null || fail "couldn't take the lock $LOCK"
fi
echo $$ > "$LOCK/pid"
trap 'rm -rf "$LOCK"' EXIT
trap 'exit 1' HUP INT TERM

ARCH=${1:-}
if [ -z "$ARCH" ]; then
    case "$(uname -m)" in
    aarch64 | arm64) ARCH=aarch64 ;;
    arm*) ARCH=armv7 ;;
    esac
fi
case "$ARCH" in
armv7 | aarch64) ;;
*) fail "this MPC's chip, $(uname -m), isn't one MPC Cloud Sync is built for" ;;
esac
P=$SRC/$ARCH
WANT=$(cat "$SRC/VERSION" 2>/dev/null)
HAVE=$(cat "$D/VERSION" 2>/dev/null)
log "tap: launcher $WANT ($ARCH) in $SRC; installed ${HAVE:-nothing}"

# newer A B: version A is later than version B (dotted numbers; anything else counts as 0).
newer() {
    a=$1 b=$2
    while [ -n "$a$b" ]; do
        x=${a%%.*} y=${b%%.*}
        if [ "$a" = "$x" ]; then a=; else a=${a#*.}; fi
        if [ "$b" = "$y" ]; then b=; else b=${b#*.}; fi
        x=${x%%[!0-9]*} y=${y%%[!0-9]*}
        x=${x:-0} y=${y:-0}
        [ "$x" -gt "$y" ] && return 0
        [ "$x" -lt "$y" ] && return 1
    done
    return 1
}
# installed_ok: every installed file is there and as it was installed.
installed_ok() {
    [ -f "$D/VERSION" ] && [ -f "$D/installed.sha256" ] && (cd "$D" && sha256sum -c installed.sha256 > /dev/null 2>&1)
}
# payload_ok: this folder's copy of the program is complete (the build wrote its checksums).
payload_ok() {
    [ -f "$P/SHA256SUMS" ] && (cd "$P" && sha256sum -c SHA256SUMS > /dev/null 2>&1)
}

# same_build: what is installed came from this folder's build (the recorded checksums are compared, not the files).
same_build() {
    [ -s "$P/SHA256SUMS" ] && [ -f "$D/installed.sha256" ] || return 1
    while read -r sum; do grep -qxF "$sum" "$D/installed.sha256" || return 1; done < "$P/SHA256SUMS"
}
unit_ok() {
    cmp -s "$SRC/$UNIT" "$UNITDIR/$UNIT" && [ "$(readlink "$UNITDIR/multi-user.target.wants/$UNIT")" = "../$UNIT" ]
}
record_dir() { # where this folder is, for Update now and Uninstall (only a real launcher folder, not an unpacked update)
    case "$SRC" in
    */Launchers/*) [ "$(cat "$D/launcher-dir" 2>/dev/null)" = "$SRC" ] || echo "$SRC" > "$D/launcher-dir" ;;
    esac
}
# show_screens: tapped on the MPC, show Cloud Sync's screens and wait until MPC is back.
show_screens() {
    # The lock is for installing only: Update now runs this script again while the screens are open.
    rm -rf "$LOCK"
    trap - EXIT
    log "showing Cloud Sync's screens until you return to MPC"
    "${MPCCLOUDSYNC_SCREEN:-$D/mpccloudsync-screen}" 2>> "$LOG"
    rc=$?
    # MPC always comes back, whatever happened to the screens. (2: nothing was shown, or another tap's screens are open.)
    if [ "$rc" != 2 ] && [ "$(systemctl show -p FreezerState --value acvs)" = frozen ]; then
        log "waking MPC"
        systemctl thaw acvs
    fi
    if ! systemctl is-active --quiet acvs; then
        log "starting MPC"
        systemctl start acvs
    fi
    case $rc in
    0) log "back to MPC" ;;
    2) log "the screens couldn't be shown, so MPC kept running (the lines above say why)" ;;
    *) log "the screens ended with status $rc; MPC is running" ;;
    esac
}
# The installer and Update now set MPCCLOUDSYNC_NO_SCREEN=1: they run in a terminal or a job, not from the tile.
TAPPED=
[ -z "${AZ0X_SCRIPT_SRCDIR:-}" ] || [ "${MPCCLOUDSYNC_NO_SCREEN:-}" = 1 ] || TAPPED=1

# ---- 0. the usual tap: everything is in place and syncing runs, so open the screens at once ----
if [ -n "$TAPPED" ] && [ "$WANT" = "$HAVE" ] && systemctl is-active --quiet "$UNIT" && unit_ok && same_build &&
    [ -s "$D/mpccloudsync-screen" ]; then
    record_dir
    show_screens
    # The files themselves are checked once MPC is back, so a tap never waits for it. VERSION is gone after an uninstall.
    if [ -f "$D/VERSION" ] && ! installed_ok; then
        log "an installed file is damaged: repairing"
        MPCCLOUDSYNC_NO_SCREEN=1 sh "$SRC/launch.sh" "$ARCH"
    fi
    exit 0
fi

# ---- 1. the program ----
why=
if ! installed_ok; then
    why="the installed program is missing or damaged"
elif newer "$WANT" "$HAVE"; then
    why="$WANT replaces $HAVE"
elif [ "$WANT" = "$HAVE" ] && ! same_build && payload_ok; then
    why="this folder has a different build of $WANT" # a test build published again under the same version
fi
CHANGED=
if [ -n "$why" ]; then
    payload_ok || {
        installed_ok && fail "this folder's copy of $WANT is incomplete, so $HAVE remains installed. Copy the Cloud Sync folder again."
        fail "this folder's copy of the program is incomplete, and nothing usable is installed. Copy the Cloud Sync folder again."
    }
    log "installing: $why"
    for f in $FILES; do
        cp "$P/$f" "$D/.$f.new" && chmod 755 "$D/.$f.new" && cmp -s "$P/$f" "$D/.$f.new" ||
            { rm -f "$D"/.*.new; fail "couldn't copy $f to $D (is /data full?)"; }
    done
    cp "$SRC/uninstall-cloudsync.sh" "$D/.uninstall-cloudsync.sh.new" ||
        { rm -f "$D"/.*.new; fail "couldn't copy uninstall-cloudsync.sh to $D"; }
    # A rename replaces each file in one step, so the running service never sees a missing or half-written program.
    for f in $FILES uninstall-cloudsync.sh; do
        mv -f "$D/.$f.new" "$D/$f"
    done
    (cd "$D" && sha256sum $FILES uninstall-cloudsync.sh | sed "s/ \*/  /" > .installed.sha256.new) && mv -f "$D/.installed.sha256.new" "$D/installed.sha256"
    echo "$WANT" > "$D/.VERSION.new" && mv -f "$D/.VERSION.new" "$D/VERSION"
    sync
    CHANGED=1
    log "installed $WANT"
fi
record_dir

# ---- 2. the service file ----
# mount_of PATH: the options and mount point of the file system PATH is on ("rw,relatime /").
mount_of() {
    awk -v p="$1" '{
        m = $2; gsub(/\\040/, " ", m)
        if ((m == "/" || p == m || index(p, m "/") == 1) && length(m) >= length(best)) { best = m; o = $4 }
    } END { print o " " best }' "$R/proc/mounts"
}
install_unit() {
    set -- $(mount_of "${UNITDIR#$R}")
    opts=$1 mp=$2
    rw=
    case ",$opts," in
    *,ro,*)
        mount -o remount,rw "$mp" || { log "couldn't make $mp writable"; return 1; }
        rw=1
        ;;
    esac
    ok=
    mkdir -p "$UNITDIR/multi-user.target.wants" &&
        cp "$SRC/$UNIT" "$UNITDIR/.$UNIT.new" && chmod 644 "$UNITDIR/.$UNIT.new" &&
        mv -f "$UNITDIR/.$UNIT.new" "$UNITDIR/$UNIT" &&
        ln -sfn "../$UNIT" "$UNITDIR/multi-user.target.wants/$UNIT" && ok=1
    rm -f "$UNITDIR/.$UNIT.new"
    sync
    if [ -n "$rw" ]; then
        mount -o remount,ro "$mp" || log "couldn't make $mp read-only again (it is read-only again after a restart)"
    fi
    [ -n "$ok" ] || { log "couldn't write $UNITDIR/$UNIT"; return 1; }
    systemctl daemon-reload
}
UNIT_FAILED=
if ! unit_ok; then
    log "putting $UNIT in $UNITDIR, so syncing starts when you turn on the MPC"
    if install_unit; then
        log "$UNIT is in place"
    else
        UNIT_FAILED=1
        log "syncing starts now, but not when you turn on the MPC: tap Cloud Sync after each restart"
    fi
fi

# ---- 3. start ----
if [ -n "$UNIT_FAILED" ] && [ ! -f "$UNITDIR/$UNIT" ]; then
    # No unit file: run the same command in a unit of its own, until the next restart.
    if [ -n "$CHANGED" ] || ! systemctl is-active --quiet "$UNIT"; then
        systemctl stop "$UNIT" 2>/dev/null
        systemctl reset-failed "$UNIT" 2>/dev/null
        systemd-run --unit=mpccloudsync --collect --quiet -p Restart=always -p RestartSec=5 -p TimeoutStopSec=30 \
            "$D/mpccloudsyncd" --dir "$D"
    fi
else
    # A unit of the same name started with systemd-run (by an earlier version, or above) gives way to the unit file.
    case "$(systemctl show -p FragmentPath --value "$UNIT" 2>/dev/null)" in
    /run/systemd/transient/*)
        systemctl stop "$UNIT"
        CHANGED=1
        ;;
    esac
    systemctl reset-failed "$UNIT" 2>/dev/null
    if [ -n "$CHANGED" ]; then
        systemctl restart "$UNIT"
    else
        systemctl start "$UNIT"
    fi
fi
sleep 3
if systemctl is-active --quiet "$UNIT"; then
    log "syncing is running ($(cat "$D/VERSION"))"
else
    fail "the service didn't start: $(systemctl show -p ActiveState,SubState,Result --value "$UNIT" 2>/dev/null | tr '\n' ' ')"
fi

# ---- 4. the screens, when MPC ran this tile ----
[ -z "$TAPPED" ] || show_screens
[ -z "$UNIT_FAILED" ] || exit 1
exit 0
