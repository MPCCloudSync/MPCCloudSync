#!/bin/sh
# MPC Cloud Sync: remove the addin safely. Every folder stops syncing first, without downloading anything: a Cloud Sync
# Folder becomes a plain folder in the same place, with the files that are on the MPC, plus a list of the ones that
# remain in the cloud.
# Then the addin's own uninstaller runs. Nothing is deleted from OneDrive or Google Drive, and no network is needed.
#   sh /data/mpc-addins/mpccloudsync/uninstall-cloudsync.sh [-y]
D=$(cd "$(dirname "$0")" && pwd)
set -e
echo "Stopping the Cloud Sync service..."
systemctl stop mpccloudsync 2>/dev/null || true
pkill -f "$D/mpccloudsyncd" 2>/dev/null || true
sleep 1
echo "Stopping syncing without downloading anything. Files in the cloud remain there."
if ! "$D/mpccloudsyncd" --dir "$D" --restore; then
    echo "Couldn't stop syncing every folder. The messages above say why. MPC Cloud Sync wasn't removed." >&2
    exit 1
fi
# sign-ins and settings go too: nothing of the add-in's is left on the MPC
rm -rf "$D/accounts" "$D/uploads" "$D/config.json" "$D/activity.json" "$D"/*.json.tmp "$D"/*.json.new 2>/dev/null
rm -f /data/mpc-addins/modeslot.d/mpccloudsync.slot
rmdir /data/mpc-addins/modeslot.d 2>/dev/null || true
rm -rf /run/openmpc-page/slots/mpccloudsync
echo "Removing MPC Cloud Sync..."
exec sh "$D/uninstall.sh" "$@"
