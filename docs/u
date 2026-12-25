#!/bin/sh
# MPC Cloud Sync's restore command: for when Cloud Sync was deleted without being uninstalled, or can't be opened or
# uninstalled. Run as root on the MPC, over SSH or typed in Developer Mode:
#   wget -qO- mpccloudsync.com/u | sh
# It says how many files it will put back, stops Cloud Sync, puts the files of every Cloud Sync Folder back where the
# folder is, and removes Cloud Sync. It needs neither a working Cloud Sync nor its settings: each folder's place is on
# the drive with its files.
# It never overwrites a file and deletes nothing from the cloud, and Cloud Sync is removed only after every file is back.
#   ... | sh -s lost    also when a drive with synced files is gone for good
# Everything is in main(), so sh has read the whole script before anything runs (it comes through a pipe).
# Every rm names its folder as ${VAR:?}: if one were ever empty, the script stops there instead of removing from /.
main() {
R=${MPCCLOUDSYNC_ROOT-}   # for tests only: a folder that stands in for /
D=$R/data/mpc-addins/mpccloudsync
UNITDIR=$R/usr/lib/systemd/system
UNIT=mpccloudsync.service
OTHER="Recovered by Cloud Sync"
FAILED=0

die() { echo "$*" >&2; exit 1; }
[ -n "$R" ] || [ "$(id -u)" = 0 ] || die "Run this command as root on the MPC."
[ -d "$R/media" ] || die "This command is for an MPC."

# mount points as /proc/mounts has them, one per line; $1: only Cloud Sync's own
mounts() {
    awk -v own="${1:-}" '(own == "" || $3 ~ /^fuse\.mpccloudsync/) {
        m = $2; gsub(/\\040/, " ", m); gsub(/\\011/, "\t", m); gsub(/\\134/, "\\", m); print m }' "$R/proc/mounts"
}
# the synced folders in the settings that have files to put back: id, drive, place, name (tab-separated)
folders() {
    [ -f "$D/config.json" ] || return 0
    awk 'function val(s) { sub(/^[^:]*: *"/, "", s); sub(/",?\r?$/, "", s); gsub(/\\u0026/, "\\&", s); return s }
        /^ *"id": /         { id = val($0); kind = place = label = "" }
        /^ *"kind": /       { kind = val($0) }
        /^ *"label": /      { label = val($0) }
        /^ *"mount_path": / { place = val($0) }
        /^ *"drive": /      { if (id != "" && kind != "backup") print id "\t" val($0) "\t" place "\t" label; id = "" }' "$D/config.json"
}
there() { [ -e "$1" ] || [ -L "$1" ]; }
empty() { [ -z "$(ls -A "$1" 2>/dev/null)" ]; }

TAB=$(printf '\t')
MISSING=$(folders | while IFS=$TAB read -r id drive place label; do
    mounts | grep -Fxq -- "$drive" || echo "  $label, on $(basename "$drive")"
done)
if [ -n "$MISSING" ] && [ "${1:-}" != lost ]; then
    echo "These folders are on a drive that isn't connected:" >&2
    echo "$MISSING" >&2
    echo "Nothing was changed. Connect the drive, and enter the command again." >&2
    echo "If you don't have the drive any more, enter: wget -qO- mpccloudsync.com/u | sh -s lost" >&2
    exit 1
fi

# where the files in STORE (.mpccloudsync/roots/<id> on a drive) belong
place_of() {
    drive=${1%/.mpccloudsync/roots/*}
    id=$(basename "$1")
    # the folder's place: on the drive with the files, or else in the settings
    place=
    if [ -f "$1/folder.txt" ]; then place=$drive/$(head -n 1 "$1/folder.txt" | tr -d '\r'); fi
    [ -n "$place" ] || place=$(folders | awk -F '\t' -v id="$id" '$1 == id { print $3 }')
    case "$place" in
    *"/../"* | *"/.." | "$drive/" | "$drive/.mpccloudsync"*) place="$drive/$OTHER/$id" ;;
    "$drive/"?*) ;;
    *) place="$drive/$OTHER/$id" ;;
    esac
    printf '%s\n' "$place"
}

# what will be put back, before anything changes. Sizes are written as on Cloud Sync's screens (1 GB = 1,000,000,000).
amount() { # FILES BYTES
    awk -v n="$1" -v b="$2" 'BEGIN {
        if (b < 1e3) s = b " bytes"; else if (b < 1e6) s = sprintf("%.0f KB", b / 1e3)
        else if (b < 1e9) s = sprintf("%.1f MB", b / 1e6); else if (b < 1e12) s = sprintf("%.1f GB", b / 1e9)
        else s = sprintf("%.1f TB", b / 1e12)
        print n (n == 1 ? " file, " : " files, ") s }'
}
FOLDERS=0 FILES=0 BYTES=0
for s in "$R"/media/*/.mpccloudsync/roots/*; do
    [ -d "$s/files" ] || continue
    [ $FOLDERS -gt 0 ] || echo "These files are on the MPC and go back to their folders:"
    c=$(ls -lnAR "$s/files" | awk '/^-/ { n++; b += $5 } END { printf "%.0f %.0f\n", n, b }')
    place=$(place_of "$s")
    echo "  ${place#"$R/media/"}: $(amount "${c% *}" "${c#* }")"
    FOLDERS=$((FOLDERS + 1)) FILES=$((FILES + ${c% *})) BYTES=$((BYTES + ${c#* }))
done
if [ $FOLDERS = 0 ]; then
    echo "No files to put back were found on the connected drives."
else
    [ $FOLDERS = 1 ] || echo "  In total: $(amount $FILES $BYTES)"
    echo "They're moved on the same drive. Files that are in the cloud only aren't downloaded."
fi

halt() { # stop Cloud Sync in every way it may be running, and take away its view of the folders
    systemctl stop "$UNIT" 2>/dev/null
    if [ -z "$R" ]; then
        for p in $(pidof mpccloudsyncd mpccloudsync-screen 2>/dev/null); do kill "$p" 2>/dev/null; done
        sleep 1
        for p in $(pidof mpccloudsyncd mpccloudsync-screen 2>/dev/null); do kill -9 "$p" 2>/dev/null; done
    fi
    mounts own | while IFS= read -r m; do umount "$m" 2>/dev/null || umount -l "$m" 2>/dev/null; done
}
echo "Stopping Cloud Sync..."
halt
systemctl thaw acvs.service 2>/dev/null # if the MPC was left paused

if [ -x "$D/mpccloudsyncd" ] && [ "${1:-}" != lost ]; then
    # the usual way, when it still works: it also lists the cloud-only files and ends the sign-ins. 3 minutes at most.
    echo "Asking Cloud Sync to put your files back. This can take a few minutes..."
    "$D/mpccloudsyncd" --dir "$D" --restore &
    p=$!
    n=0
    while kill -0 "$p" 2>/dev/null && [ $n -lt 180 ]; do sleep 1; n=$((n + 1)); done
    if kill -0 "$p" 2>/dev/null; then kill -9 "$p" 2>/dev/null; echo "It didn't finish."; fi
    wait "$p" 2>/dev/null || echo "Cloud Sync couldn't do it. Putting your files back without it."
    halt
fi
[ -z "$(mounts own)" ] || die "Cloud Sync's folders are still in use. Nothing was moved. Restart the MPC, and enter the command again."

# put_back STORE PLACE: the files in STORE/files go to the folder PLACE
put_back() {
    files=$1/files
    to=$2
    if [ ! -d "$to" ] && there "$to"; then to="$(dirname "$to")/$OTHER"; fi # a file has the folder's name
    if ! there "$to" || { [ -d "$to" ] && empty "$to"; }; then
        # the usual case: the folder is empty, so all its files go back in one step
        mkdir -p "$(dirname "$to")" && { ! there "$to" || rmdir "$to"; } && mv "$files" "$to" && return 0
        mkdir -p "$to" 2>/dev/null
    fi
    for e in "$files"/* "$files"/.[!.]* "$files"/..?*; do
        there "$e" || continue
        name=$(basename "$e")
        if ! there "$to/$name"; then
            mv "$e" "$to/$name" || return 1
            continue
        fi
        # the name is taken: both are kept
        d="$to/$OTHER"
        n=2
        while there "$d/$name"; do d="$to/$OTHER $n"; n=$((n + 1)); done
        mkdir -p "$d" && mv "$e" "$d/$name" || return 1
        echo "  $name was already in the folder. Cloud Sync's copy is in $(basename "$d")."
    done
    rmdir "$files"
}

echo "Looking for files to put back..."
for s in "$R"/media/*/.mpccloudsync/roots/*; do
    [ -d "$s/files" ] || continue
    place=$(place_of "$s")
    if put_back "$s" "$place"; then
        echo "  ${place#"$R/media/"}: its files are back."
        # only Cloud Sync's lists and unfinished downloads are left
        rm -rf "${s:?}/partial"
        rm -f "${s:?}/index.json" "${s:?}/index.json.bak" "${s:?}/folder.txt"
        rmdir "$s" 2>/dev/null
    else
        echo "  ${place#"$R/media/"}: some files couldn't be put back. They're in $s/files." >&2
        FAILED=1
    fi
done
sync
if [ "$FAILED" = 1 ]; then
    echo "Cloud Sync wasn't removed, and nothing was deleted. Restart the MPC, and enter the command again." >&2
    exit 1
fi
# this MPC's sign-ins and history on the drive are encrypted with the key in $D (internal/tokenbox names their folder
# after it). The key goes with Cloud Sync, so nothing can open them any more. Another MPC's stay.
SEALED=
if [ -s "$D/token.key" ]; then
    SEALED=$({ printf 'mpccloudsync token key id\000'; cat "$D/token.key"; } | sha256sum | cut -c 1-12)
fi
for d in "$R"/media/*/.mpccloudsync; do
    [ -d "$d" ] || continue
    [ -z "$SEALED" ] || rm -rf "${d:?}/mpc-${SEALED:?}"
    for s in "$d"/roots/*; do
        # a Backup Folder: its files were never moved, and only Cloud Sync's list of them is here
        if [ ! -d "$s" ] || [ -e "$s/files" ]; then continue; fi
        rm -rf "${s:?}/partial"
        rm -f "${s:?}/index.json" "${s:?}/index.json.bak" "${s:?}/folder.txt"
        rmdir "$s" 2>/dev/null
    done
    rmdir "$d/roots" 2>/dev/null
    [ -d "$d/roots" ] || rm -f "${d:?}/Where your files are.txt"
    rmdir "$d" 2>/dev/null
done

echo "Removing Cloud Sync..."
if there "$UNITDIR/$UNIT" || there "$UNITDIR/multi-user.target.wants/$UNIT"; then
    # the system files are read-only: writable only while the two files are removed
    set -- $(awk -v p="${UNITDIR#"$R"}" '{
        m = $2; gsub(/\\040/, " ", m)
        if ((m == "/" || p == m || index(p, m "/") == 1) && length(m) >= length(best)) { best = m; o = $4 }
    } END { print o " " best }' "$R/proc/mounts")
    rw=
    case ",$1," in *,ro,*) mount -o remount,rw "$2" && rw=1 ;; esac
    rm -f "${UNITDIR:?}/multi-user.target.wants/${UNIT:?}" "${UNITDIR:?}/${UNIT:?}"
    sync
    [ -z "$rw" ] || mount -o remount,ro "$2"
    systemctl daemon-reload
fi
for l in "$R"/media/*/Launchers/* "$R"/media/*/*" Documents"/Launchers/*; do
    if [ -f "$l/launcher.json" ] && [ -f "$l/$UNIT" ] && [ -f "$l/launch.sh" ]; then rm -rf "${l:?}"; fi
done
cd / && rm -rf "${D:?}"
rm -rf "${R:-}/run/mpccloudsync"
systemctl is-active acvs.service > /dev/null 2>&1 || systemctl start acvs.service 2>/dev/null

echo "Cloud Sync is removed, and your files are back in their folders. Nothing was deleted from the cloud."
echo "Files that were only in the cloud are still there. Open them in OneDrive or Google Drive."
echo "Restart the MPC now."
}
main "$@"; exit
