#!/bin/sh
# MPC Cloud Sync: remove it safely. Every folder stops syncing first, without downloading anything: a Cloud Sync Folder
# becomes a plain folder in the same place, with the files that are on the MPC, plus a list of the ones that remain in
# the cloud. Nothing is deleted from OneDrive or Google Drive, and no network is needed. MPC keeps running.
# Then the service, its unit file, the Cloud Sync tile and the program with its sign-ins and settings are removed.
#   sh /data/mpc-addins/mpccloudsync/uninstall-cloudsync.sh [-y]
R=${MPCCLOUDSYNC_ROOT-}   # for tests only: a folder that stands in for /
D=$R/data/mpc-addins/mpccloudsync
UNITDIR=$R/usr/lib/systemd/system
UNIT=mpccloudsync.service

if [ "${1:-}" != "-y" ] && [ -t 0 ]; then
    printf 'Remove MPC Cloud Sync? Your folders remain on the MPC and in the cloud. [y/N] '
    read -r a || a=
    case "$a" in y | Y | yes) ;; *)
        echo "Nothing was removed."
        exit 0
        ;;
    esac
fi

echo "Stopping the Cloud Sync service..."
systemctl stop "$UNIT" 2>/dev/null
# a copy started some other way (pkill isn't on every MPC: systemctl stop is what counts)
command -v pkill > /dev/null && pkill -f "$D/mpccloudsyncd"
sleep 1
echo "Stopping syncing without downloading anything. Files in the cloud remain there."
if ! "$D/mpccloudsyncd" --dir "$D" --restore; then
    echo "Couldn't stop syncing every folder. The messages above say why. MPC Cloud Sync wasn't removed." >&2
    echo "To start syncing again, open Cloud Sync from the MPC's menu." >&2
    exit 1
fi

echo "Removing the service..."
if [ -e "$UNITDIR/$UNIT" ] || [ -L "$UNITDIR/multi-user.target.wants/$UNIT" ]; then
    # the system files are read-only: writable only while the two files are removed (as the tile does to add them)
    set -- $(awk -v p="${UNITDIR#$R}" '{
        m = $2; gsub(/\\040/, " ", m)
        if ((m == "/" || p == m || index(p, m "/") == 1) && length(m) >= length(best)) { best = m; o = $4 }
    } END { print o " " best }' "$R/proc/mounts")
    rw=
    case ",$1," in *,ro,*) mount -o remount,rw "$2" && rw=1 ;; esac
    rm -f "$UNITDIR/multi-user.target.wants/$UNIT" "$UNITDIR/$UNIT"
    sync
    [ -z "$rw" ] || mount -o remount,ro "$2"
    systemctl daemon-reload
fi

# The Cloud Sync tile's folder, if the tile recorded it, and it's really the tile's.
L=$(cat "$D/launcher-dir" 2>/dev/null)
case "$L" in
*/Launchers/?*)
    if [ -f "$L/launcher.json" ] && [ -f "$L/$UNIT" ] && [ -f "$L/launch.sh" ]; then
        echo "Removing the Cloud Sync app..."
        rm -rf "$L"
    fi
    ;;
esac

echo "Removing the program, sign-ins, and settings..."
cd / && rm -rf "$D"
rm -rf "$R/run/mpccloudsync"
echo "MPC Cloud Sync is removed."
