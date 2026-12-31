#!/bin/sh
# Tests launch.sh and uninstall-cloudsync.sh against a folder that stands in for the MPC's /, with stand-ins for
# systemctl, systemd-run and mount that only record what they're asked. Nothing on this computer's system is touched.
#   ./build.sh && sh launcher/test.sh [build/MPCCloudSync-<version>]
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
PKG=${1:-$(ls -d "$HERE"/../build/MPCCloudSync-* 2>/dev/null | tail -n 1)}
[ -f "$PKG/launcher.json" ] || { echo "build first (./build.sh), or name the built folder" >&2; exit 2; }
PKG=$(cd "$PKG" && pwd)
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
FAILS=0
ok() { echo "ok   $*"; }
bad() { echo "FAIL $*"; FAILS=$((FAILS + 1)); }
fails() { # description, then a command that must fail
    d=$1
    shift
    if "$@"; then bad "$d"; else ok "$d"; fi
}
check() { # description, then a command that must succeed
    d=$1
    shift
    if "$@"; then ok "$d"; else bad "$d"; fi
}

# ---- stand-ins ----
mkdir -p "$T/bin" "$T/state"
cat > "$T/bin/systemctl" <<'EOF'
#!/bin/sh
for u; do :; done # the unit: the last argument
echo "systemctl $*" >> "$STATE/calls"
case "$1" in
show)
    case "$*" in
    *FragmentPath*) cat "$STATE/fragment" 2>/dev/null ;;
    *FreezerState*) if [ -f "$STATE/frozen" ]; then echo frozen; else echo running; fi ;;
    *) echo failed ;;
    esac ;;
is-active) [ -f "$STATE/active.$u" ] && ! { [ "$u" = mpccloudsync.service ] && [ -f "$STATE/wont-start" ]; }; exit ;;
start | restart) [ "$u" = mpccloudsync.service ] && [ -f "$STATE/wont-start" ] || touch "$STATE/active.$u" ;;
stop) rm -f "$STATE/active.$u" ;;
thaw) rm -f "$STATE/frozen" ;;
esac
exit 0
EOF
cat > "$T/bin/systemd-run" <<'EOF'
#!/bin/sh
echo "systemd-run $*" >> "$STATE/calls"
touch "$STATE/active.mpccloudsync.service"
EOF
cat > "$T/bin/mount" <<'EOF'
#!/bin/sh
echo "mount $*" >> "$STATE/calls"
[ ! -f "$STATE/mount-fails" ]
EOF
printf '#!/bin/sh\necho "sleep $*" >> "$STATE/calls"\n' > "$T/bin/sleep"
if ! { ln -s x "$T/l" 2>/dev/null && [ -L "$T/l" ]; }; then
    # no symbolic links here: a "link" is a file holding its target
    printf '#!/bin/sh\nfor a; do t=$l; l=$a; done\nprintf %%s "$t" > "$l"\n' > "$T/bin/ln"
    printf '#!/bin/sh\n[ -f "$1" ] && cat "$1"\n' > "$T/bin/readlink"
fi
chmod +x "$T/bin/"*
export STATE="$T/state" PATH="$T/bin:$PATH"

# ---- a fake MPC ----
R=$T/root
export MPCCLOUDSYNC_ROOT=$R
export MPCCLOUDSYNC_NO_SCREEN=1 # the screens have their own section below
mkdir -p "$R/proc" "$R/data" "$R/run" "$R/usr/lib/systemd/system" "$R/media/acvs-content/MPC Documents/Launchers"
printf '/dev/root / ext4 ro,relatime 0 0\n/dev/mmcblk0p8 /data ext4 rw,relatime 0 0\noverlay /etc overlay rw 0 0\n' > "$R/proc/mounts"
L="$R/media/acvs-content/MPC Documents/Launchers/Cloud Sync"
cp -R "$PKG" "$L"
D=$R/data/mpc-addins/mpccloudsync
U=$R/usr/lib/systemd/system
V=$(cat "$PKG/VERSION")
tap() { : > "$STATE/calls"; AZ0X_SCRIPT_SRCDIR=$L sh "$L/launch32.sh" 2> "$T/stderr"; }
called() { grep -q "^$1\$" "$STATE/calls"; }
notcalled() { ! grep -q "^$1" "$STATE/calls"; }
linked() { [ "$(readlink "$U/multi-user.target.wants/mpccloudsync.service")" = "../mpccloudsync.service" ]; }

echo "== first tap: installs the program and the unit, starts the service"
check "exits 0" tap
check "program installed" cmp -s "$PKG/armv7/mpccloudsyncd" "$D/mpccloudsyncd"
check "helper installed" cmp -s "$PKG/armv7/mpccloudsync-nsmount" "$D/mpccloudsync-nsmount"
check "screen host installed" cmp -s "$PKG/armv7/mpccloudsync-screen" "$D/mpccloudsync-screen"
[ "$(uname -s)" != Linux ] || check "program is executable" test -x "$D/mpccloudsyncd"
check "uninstaller installed" cmp -s "$PKG/uninstall-cloudsync.sh" "$D/uninstall-cloudsync.sh"
check "version recorded" test "$(cat "$D/VERSION")" = "$V"
check "tile folder recorded" test "$(cat "$D/launcher-dir")" = "$L"
check "unit in /usr/lib/systemd/system" cmp -s "$PKG/mpccloudsync.service" "$U/mpccloudsync.service"
check "wanted by multi-user.target" linked
check "/ made writable, then read-only" sh -c 'grep -q "^mount -o remount,rw /$" "$STATE/calls" && grep -q "^mount -o remount,ro /$" "$STATE/calls"'
check "systemd reloaded" called "systemctl daemon-reload"
check "service restarted" called "systemctl restart mpccloudsync.service"
check "no leftovers" sh -c '! ls -a "$0" "$1" | grep -q "\.new"' "$D" "$U"
check "lock released" test ! -e "$R/run/mpccloudsync-launcher.lock"
check "logged" grep -q "installed $V" "$D/launcher.log"

echo "== second tap: nothing to do but make sure it runs"
check "exits 0" tap
check "/ not touched" notcalled "mount"
check "no reload" notcalled "systemctl daemon-reload"
check "start, not restart" sh -c 'grep -q "^systemctl start mpccloudsync.service$" "$STATE/calls" && ! grep -q restart "$STATE/calls"'

echo "== after an MPC update (the unit is gone): one tap puts it back"
rm -rf "$U/mpccloudsync.service" "$U/multi-user.target.wants"
rm -f "$STATE/active.mpccloudsync.service"
check "exits 0" tap
check "unit back" cmp -s "$PKG/mpccloudsync.service" "$U/mpccloudsync.service"
check "link back" linked
check "reloaded" called "systemctl daemon-reload"
check "started (program unchanged)" called "systemctl start mpccloudsync.service"
check "program not copied again" sh -c '! grep -q "installing:" "$0"' "$T/stderr"

echo "== a damaged program is replaced"
echo broken > "$D/mpccloudsyncd"
check "exits 0" tap
check "program repaired" cmp -s "$PKG/armv7/mpccloudsyncd" "$D/mpccloudsyncd"
check "restarted" called "systemctl restart mpccloudsync.service"

echo "== a newer installed version (from Update now) isn't replaced by an older tile folder"
echo 99.0.0 > "$D/VERSION"
check "exits 0" tap
check "kept 99.0.0" test "$(cat "$D/VERSION")" = 99.0.0
check "not restarted" notcalled "systemctl restart"
echo "$V" > "$D/VERSION"

echo "== an older installed version is replaced"
echo 1.0.0 > "$D/VERSION"
check "exits 0" tap
check "now $V" test "$(cat "$D/VERSION")" = "$V"
check "restarted" called "systemctl restart mpccloudsync.service"

echo "== another build of the same version (a test build published again): installed"
cp "$L/armv7/mpccloudsyncd" "$T/build1"
printf "\nbuild 2\n" >> "$L/armv7/mpccloudsyncd"
sum=$(sha256sum < "$L/armv7/mpccloudsyncd" | cut -d" " -f1)
sed -i "s/^[0-9a-f]*  mpccloudsyncd\$/$sum  mpccloudsyncd/" "$L/armv7/SHA256SUMS"
check "exits 0" tap
check "installed" cmp -s "$L/armv7/mpccloudsyncd" "$D/mpccloudsyncd"
check "restarted" called "systemctl restart mpccloudsync.service"
check "the next tap has nothing to do" tap
check "not restarted" notcalled "systemctl restart"

echo "== an incomplete tile folder with nothing installed: refused, nothing changed"
mv "$D" "$T/saved"
cp "$L/armv7/mpccloudsyncd" "$T/good"
echo truncated > "$L/armv7/mpccloudsyncd"
fails "exits 1" tap
check "nothing installed" test ! -f "$D/mpccloudsyncd"
check "says why" grep -q "incomplete" "$D/launcher.log"
cp "$T/good" "$L/armv7/mpccloudsyncd"
rm -rf "$D"
mv "$T/saved" "$D"

echo "== another tap while one is running: the second does nothing"
mkdir "$R/run/mpccloudsync-launcher.lock"
/usr/bin/sleep 30 &
echo $! > "$R/run/mpccloudsync-launcher.lock/pid"
check "exits 0" tap
check "did nothing" sh -c '! grep -q "^systemctl \(start\|restart\)" "$STATE/calls"'
kill %1 2>/dev/null
wait 2>/dev/null
check "a stale lock is taken over" tap
check "and it ran" called "systemctl start mpccloudsync.service"

echo "== the system files can't be made writable: syncing starts anyway, until the next restart"
rm -rf "$U/mpccloudsync.service" "$U/multi-user.target.wants"
rm -f "$STATE/active.mpccloudsync.service"
touch "$STATE/mount-fails"
fails "exits 1" tap
check "no unit" test ! -f "$U/mpccloudsync.service"
check "started with systemd-run" grep -q "^systemd-run --unit=mpccloudsync" "$STATE/calls"
check "says so" grep -q "not when you turn on the MPC" "$D/launcher.log"
rm -f "$STATE/mount-fails"
echo "/run/systemd/transient/mpccloudsync.service" > "$STATE/fragment"
check "the next tap installs the unit" tap
check "and the unit file takes over from systemd-run" sh -c 'grep -q "^systemctl stop mpccloudsync.service$" "$STATE/calls" && grep -q "^systemctl restart mpccloudsync.service$" "$STATE/calls"'
rm -f "$STATE/fragment"

echo "== the service doesn't start: the tap says so"
touch "$STATE/wont-start"
rm -f "$STATE/active.mpccloudsync.service"
fails "exits 1" tap
check "says so" grep -q "didn't start" "$D/launcher.log"
rm -f "$STATE/wont-start"

echo "== a tap on the MPC shows the screens; MPC always comes back"
touch "$STATE/active.acvs"
cat > "$T/bin/screen" <<'STUB'
#!/bin/sh
echo "screen $*" >> "$STATE/calls"
[ ! -e "$MPCCLOUDSYNC_ROOT/run/mpccloudsync-launcher.lock" ] || echo "screen saw the lock" >> "$STATE/calls"
case "${SCREEN_DOES:-stop}" in
stop) [ "${SCREEN_RC:-0}" = 2 ] || rm -f "$STATE/active.acvs" ;; # it stopped MPC, and (like a crash) didn't start it
pause) ;;                                                        # it paused MPC and woke it again
leave-paused) touch "$STATE/frozen" ;;                           # it paused MPC, and (like a crash) didn't wake it
esac
echo "screen says hello" >&2
exit "${SCREEN_RC:-0}"
STUB
chmod +x "$T/bin/screen"
screentap() { : > "$STATE/calls"; MPCCLOUDSYNC_NO_SCREEN= MPCCLOUDSYNC_SCREEN="$T/bin/screen" AZ0X_SCRIPT_SRCDIR=$L sh "$L/launch32.sh" 2> "$T/stderr"; }
check "exits 0" screentap
check "showed the screens" grep -q "^screen" "$STATE/calls"
check "after releasing the lock (Update now runs launch.sh meanwhile)" sh -c '! grep -q "screen saw the lock" "$STATE/calls"'
check "MPC started again" called "systemctl start acvs"
check "a tap while syncing runs" screentap
check "at once: no waiting when syncing already runs" notcalled "sleep"
check "and the service isn't touched" sh -c '! grep -q "^systemctl .*start mpccloudsync" "$STATE/calls"'
check "the screens' messages are in the log" grep -q "screen says hello" "$D/launcher.log"
touch "$STATE/active.acvs"
export SCREEN_DOES=pause
check "a visit with MPC paused runs" screentap
check "MPC isn't started again: it never stopped" notcalled "systemctl start acvs"
check "and is awake already" notcalled "systemctl thaw acvs"
export SCREEN_DOES=leave-paused
check "the screens fail with MPC paused" screentap
check "MPC is woken" called "systemctl thaw acvs"
check "and not started again" notcalled "systemctl start acvs"
export SCREEN_RC=2
check "a second tap while the screens are open" screentap
check "leaves MPC paused for them" notcalled "systemctl thaw acvs"
rm -f "$STATE/frozen"
unset SCREEN_DOES
export SCREEN_RC=2
check "exits 0 when they can't be shown" screentap
check "and MPC, never stopped, isn't started" notcalled "systemctl start acvs"
check "says so" grep -q "couldn't be shown" "$D/launcher.log"
unset SCREEN_RC
echo broken > "$D/mpccloudsync-nsmount"
check "a damaged file doesn't hold up the screens" screentap
check "and is repaired once MPC is back" cmp -s "$L/armv7/mpccloudsync-nsmount" "$D/mpccloudsync-nsmount"
printf '#!/bin/sh\nrm -rf "%s"\n' "$D" > "$T/bin/uninstalled"
chmod +x "$T/bin/uninstalled"
cp -R "$D" "$T/kept"
MPCCLOUDSYNC_NO_SCREEN= MPCCLOUDSYNC_SCREEN="$T/bin/uninstalled" AZ0X_SCRIPT_SRCDIR=$L sh "$L/launch32.sh" 2> /dev/null
check "uninstalled from the screens: not installed again" test ! -e "$D"
mv "$T/kept" "$D"
: > "$STATE/calls"
check "the installer and Update now (not run by MPC) don't show them" sh -c 'MPCCLOUDSYNC_NO_SCREEN= MPCCLOUDSYNC_SCREEN="$0" sh "$1/launch.sh" armv7 2>/dev/null && ! grep -q "^screen" "$STATE/calls"' "$T/bin/screen" "$L"
: > "$STATE/calls"
touch "$STATE/wont-start"
rm -f "$STATE/active.mpccloudsync.service"
fails "no screens when syncing doesn't start" screentap
check "and MPC isn't stopped" notcalled "screen"
rm -f "$STATE/wont-start"

echo "== uninstall: stops syncing safely, then removes the unit, the tile and the program"
printf '#!/bin/sh\necho "mpccloudsyncd $*" >> "$STATE/calls"\n' > "$D/mpccloudsyncd"
: > "$STATE/calls"
check "exits 0" sh "$D/uninstall-cloudsync.sh" -y > /dev/null
check "stopped first" sh -c 'head -n 1 "$STATE/calls" | grep -q "^systemctl stop mpccloudsync.service$"'
check "released every folder" grep -q -- "--restore" "$STATE/calls"
check "unit removed" test ! -e "$U/mpccloudsync.service"
check "link removed" test ! -e "$U/multi-user.target.wants/mpccloudsync.service"
check "reloaded" called "systemctl daemon-reload"
check "/ read-only again" grep -q "^mount -o remount,ro /$" "$STATE/calls"
check "tile removed" test ! -e "$L"
check "Launchers kept" test -d "$R/media/acvs-content/MPC Documents/Launchers"
check "program removed" test ! -e "$D"

echo "== uninstall stops if a folder can't be released"
cp -R "$PKG" "$L"
tap
printf '#!/bin/sh\nexit 1\n' > "$D/mpccloudsyncd"
check "exits 1" sh -c '! sh "$0/uninstall-cloudsync.sh" -y > /dev/null 2>&1' "$D"
check "nothing removed" sh -c 'test -f "$0/VERSION" && test -f "$1/mpccloudsync.service" && test -d "$2"' "$D" "$U" "$L"

# ---- the rescue command (rescue.sh, mpccloudsync.com/u) ----
cat > "$T/bin/umount" <<'EOF'
#!/bin/sh
echo "umount $*" >> "$STATE/calls"
[ -f "$STATE/umount-fails" ] && exit 1
for m; do :; done
e=$(printf %s "$m" | sed 's/ /\\040/g')
grep -Fv " $e fuse.mpccloudsync" "$MPCCLOUDSYNC_ROOT/proc/mounts" > "$STATE/mounts"
cat "$STATE/mounts" > "$MPCCLOUDSYNC_ROOT/proc/mounts"
EOF
chmod +x "$T/bin/umount"
SD="$R/media/MY SD"
esc() { printf %s "$1" | sed 's/ /\\040/g'; }
# a card with one Cloud Sync Folder: fresh PLACE ID [FOLDER.TXT]
fresh() {
    rm -rf "${R:?}/media" "${R:?}/data" "$STATE/active.mpccloudsync.service" "$STATE/umount-fails"
    mkdir -p "$SD/$1" "$SD/.mpccloudsync/roots/$2/files/Song_[ProjectData]" "$SD/.mpccloudsync/roots/$2/partial" "$R/media/acvs-content/MPC Documents/Launchers" "$D"
    printf 'song' > "$SD/.mpccloudsync/roots/$2/files/Song.xpj"
    printf 'kick' > "$SD/.mpccloudsync/roots/$2/files/Song_[ProjectData]/Kick & Snare 100%.wav"
    printf 'dot' > "$SD/.mpccloudsync/roots/$2/files/.hidden"
    printf '{}' > "$SD/.mpccloudsync/roots/$2/index.json"
    [ -z "${3:-}" ] || printf '%s\n' "$3" > "$SD/.mpccloudsync/roots/$2/folder.txt"
    printf '/dev/root / ext4 ro,relatime 0 0\n/dev/sda1 %s exfat rw 0 0\n' "$(esc "$SD")" > "$R/proc/mounts"
    : > "$STATE/calls"
}
settings() { # ID PLACE: the settings, as Cloud Sync writes them
    printf '{\n  "storage_drive": "%s",\n  "roots": [\n    {\n      "id": "b-1",\n      "kind": "backup",\n      "label": "Kits",\n      "drive": "%s/gone"\n    },\n    {\n      "id": "%s",\n      "kind": "cloudbacked",\n      "label": "My folder",\n      "mount_path": "%s",\n      "store_dir": "x",\n      "drive": "%s"\n    }\n  ]\n}\n' \
        "$SD" "$R/media" "$1" "$SD/$2" "$SD" > "$D/config.json"
}
program() { printf '#!/bin/sh\n%s\n' "$1" > "$D/mpccloudsyncd"; chmod +x "$D/mpccloudsyncd"; }
rescue() { sh -s "$@" < "$HERE/rescue.sh" > "$STATE/out" 2>&1; } # as it comes through the pipe
back() { # PLACE: every file is there, unchanged
    [ "$(cat "$SD/$1/Song.xpj")" = song ] && [ "$(cat "$SD/$1/Song_[ProjectData]/Kick & Snare 100%.wav")" = kick ] && [ "$(cat "$SD/$1/.hidden")" = dot ]
}

echo "== rescue: Cloud Sync is broken"
fresh Projects w-1 Projects
settings w-1 Projects
program 'exit 1'
cp -R "$PKG" "$L"
mkdir -p "$U/multi-user.target.wants"
touch "$U/mpccloudsync.service" "$U/multi-user.target.wants/mpccloudsync.service"
printf 'mpccloudsync %s fuse.mpccloudsync rw 0 0\n' "$(esc "$SD/Projects")" >> "$R/proc/mounts"
check "exits 0" rescue
check "files are back" back Projects
check "says how much, before it stops anything" test "$(sed -n 2p "$STATE/out")/$(grep -n 'Stopping' "$STATE/out" | cut -d: -f1)" = "  MY SD/Projects: 3 files, 11 bytes/4"
check "unmounted first" called "umount $SD/Projects"
check "Cloud Sync's folder on the card is gone" test ! -e "$SD/.mpccloudsync"
check "app, program and unit removed" test ! -e "$L" -a ! -e "$D" -a ! -e "$U/mpccloudsync.service"
check "/ read-only again" grep -q "^mount -o remount,ro /$" "$STATE/calls"
check "MPC started if it wasn't running" called "systemctl start acvs.service"

echo "== rescue: with a Backup Folder, sign-ins and a history on the card"
fresh Projects w-1 Projects
settings w-1 Projects
program 'exit 1'
mkdir -p "$SD/Kits" "$SD/.mpccloudsync/roots/b-1"
printf 'kit' > "$SD/Kits/Kit.xpm"
printf '{}' | tee "$SD/.mpccloudsync/roots/b-1/index.json" > "$SD/.mpccloudsync/roots/b-1/index.json.bak"
printf 'note' > "$SD/.mpccloudsync/Where your files are.txt"
printf '0123456789abcdef0123456789abcdef' > "$D/token.key"
for k in 285564603595 0123456789ab; do # this MPC's, and one from another MPC
    mkdir -p "$SD/.mpccloudsync/mpc-$k/accounts"
    printf 'sealed' | tee "$SD/.mpccloudsync/mpc-$k/activity.sealed" > "$SD/.mpccloudsync/mpc-$k/accounts/od-1.sealed"
done
check "exits 0" rescue
check "files are back" back Projects
check "the Backup Folder is unchanged" test "$(cat "$SD/Kits/Kit.xpm")" = kit
check "its list is gone" test ! -e "$SD/.mpccloudsync/roots"
check "the note is gone" test ! -e "$SD/.mpccloudsync/Where your files are.txt"
check "this MPC's sign-ins and history are gone" test ! -e "$SD/.mpccloudsync/mpc-285564603595"
check "another MPC's are still there" test -f "$SD/.mpccloudsync/mpc-0123456789ab/accounts/od-1.sealed"

echo "== rescue: only the card is left"
fresh Projects w-1 Projects
rm -rf "${D:?}"
check "exits 0" rescue
check "files are back" back Projects

echo "== rescue: more than one folder, one of them large"
fresh Projects w-1 Projects
mkdir -p "$SD/.mpccloudsync/roots/w-2/files/A - b"
printf 'Samples\n' > "$SD/.mpccloudsync/roots/w-2/folder.txt"
dd if=/dev/zero of="$SD/.mpccloudsync/roots/w-2/files/A - b/-rw 1 long name.wav" bs=1 count=0 seek=3000000000 2> /dev/null
check "exits 0" rescue
check "each folder and its size" grep -qx "  MY SD/Samples: 1 file, 3.0 GB" "$STATE/out"
check "the total" grep -qx "  In total: 4 files, 3.0 GB" "$STATE/out"
check "both are back" test -f "$SD/Samples/A - b/-rw 1 long name.wav" -a -f "$SD/Projects/Song.xpj"

echo "== rescue: a card from 1.4.0, without folder.txt"
fresh "Beats & Loops" w-1
settings w-1 'Beats \u0026 Loops'
check "exits 0" rescue
check "files are back" back "Beats & Loops"

echo "== rescue: a folder that started in the cloud"
fresh "Cloud/OneDrive - Studio/Library" c-1 "Cloud/OneDrive - Studio/Library"
check "exits 0" rescue
check "files are back" back "Cloud/OneDrive - Studio/Library"

echo "== rescue: something was saved in the folder meanwhile"
fresh Projects w-1 Projects
printf 'new song' > "$SD/Projects/Song.xpj"
printf 'other' > "$SD/Projects/Other.xpj"
check "exits 0" rescue
check "nothing is overwritten" test "$(cat "$SD/Projects/Song.xpj")" = "new song"
check "both are kept" test "$(cat "$SD/Projects/Recovered by Cloud Sync/Song.xpj")" = song
check "the rest is back" test -f "$SD/Projects/.hidden" -a -f "$SD/Projects/Other.xpj" -a -d "$SD/Projects/Song_[ProjectData]"
check "says so" grep -q "Song.xpj was already in the folder" "$STATE/out"

echo "== rescue: the card isn't connected"
fresh Projects w-1 Projects
settings w-1 Projects
printf '/dev/root / ext4 ro,relatime 0 0\n' > "$R/proc/mounts"
program 'exit 0'
check "exits 1" sh -c '! sh -s < "$0/rescue.sh" > "$STATE/out" 2>&1' "$HERE"
check "nothing changed" test -f "$D/config.json" -a -f "$SD/.mpccloudsync/roots/w-1/files/Song.xpj"
check "not even stopped" sh -c '! grep -q "systemctl stop" "$STATE/calls"'
check "names the folder and the drive" grep -q "My folder, on MY SD" "$STATE/out"
rm -rf "${SD:?}"
check "lost: exits 0" rescue lost
check "lost: removed" test ! -e "$D"
check "lost: says there's nothing to put back" grep -q "No files to put back" "$STATE/out"

echo "== rescue: nobody knows where the files belong"
fresh Projects w-1
check "exits 0" rescue
check "files are in a folder of their own" back "Recovered by Cloud Sync/w-1"

echo "== rescue: a damaged folder.txt can't point outside the card"
fresh Projects w-1 "../../data/x"
check "exits 0" rescue
check "files are on the card" back "Recovered by Cloud Sync/w-1"
check "nothing outside it" test ! -e "$R/data/x"

echo "== rescue: Cloud Sync hangs"
fresh Projects w-1 Projects
settings w-1 Projects
program 'while :; do :; done'
check "exits 0" rescue
check "files are back" back Projects

echo "== rescue: the folder is still in use"
fresh Projects w-1 Projects
settings w-1 Projects
printf 'mpccloudsync %s fuse.mpccloudsync rw 0 0\n' "$(esc "$SD/Projects")" >> "$R/proc/mounts"
touch "$STATE/umount-fails"
check "exits 1" sh -c '! sh -s < "$0/rescue.sh" > "$STATE/out" 2>&1' "$HERE"
check "nothing moved or removed" test -f "$SD/.mpccloudsync/roots/w-1/files/Song.xpj" -a -f "$D/config.json"

echo
[ "$FAILS" = 0 ] && echo "all passed" || echo "$FAILS failed"
[ "$FAILS" = 0 ]
