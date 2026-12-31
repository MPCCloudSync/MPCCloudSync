#!/bin/sh
# MPC Cloud Sync one-line installer, run as root on the MPC. Over SSH, or typed in Developer Mode on the MPC:
#   wget -qO- mpccloudsync.com/i | sh
# BusyBox wget doesn't check the website's certificate; the zip it then fetches is checked against its SHA-256.
# Downloads the release, checks its SHA-256 and that its program runs on this MPC, puts the Cloud Sync tile's folder in
# MPC Documents/Launchers on the internal drive, and runs the tile once: that installs the sync service and starts it.
# MPC keeps running. To repair Cloud Sync later (after a firmware update, say), tap Cloud Sync in the mode menu.
# Everything is in main(), so sh has read the whole script before anything runs (it may come through a pipe).
main() {
set -e
VERSION=1.5.2
URL=https://github.com/MPCCloudSync/MPCCloudSync/releases/download/v1.5.2/MPCCloudSync-1.5.2.zip
SHA=7d57e9c877013e3d987ef346edfd1ab7c0a103fa181885e010f6329767b7d90e
WHAT="MPC Cloud Sync"

die() { echo "$*" >&2; exit 1; }
[ "$(id -u)" = 0 ] || die "Run this command as root on the MPC."
case "$(uname -m)" in
    armv7* | armv8l) A=armv7 ;;
    aarch64) A=aarch64 ;;
    *) die "This command is for an MPC with an armv7l or aarch64 chip. This machine has $(uname -m)." ;;
esac
fetch() {
    if command -v wget >/dev/null 2>&1; then wget -q -O "$2" "$1"
    elif command -v curl >/dev/null 2>&1; then curl -fsSL -o "$2" "$1"
    else die "This MPC has neither wget nor curl."; fi
}

W=$(mktemp -d /tmp/mpccloudsync.XXXXXX)
trap 'rm -rf "$W"' EXIT
Z=MPCCloudSync-$VERSION.zip
echo "MPC Cloud Sync comes without a warranty. As a precaution, it's good practice to back up your SD card."
echo "Downloading $WHAT $VERSION..."
fetch "$URL" "$W/$Z" || die "The download failed. Check that the MPC is connected to the internet. Nothing was installed."
[ "$(sha256sum "$W/$Z" | cut -d' ' -f1)" = "$SHA" ] || die "The download doesn't match its checksum. Nothing was installed."
echo "The checksum is correct."
unzip -q "$W/$Z" -d "$W"
P="$W/MPCCloudSync-$VERSION"
chmod +x "$P/$A/mpccloudsyncd" "$P/$A/mpccloudsync-nsmount" "$P/$A/mpccloudsync-screen"
[ "$("$P/$A/mpccloudsyncd" --version 2>/dev/null)" = "$VERSION" ] || die "This version doesn't run on this MPC ($A). Nothing was installed."

# MPC looks for launchers in MPC Documents/Launchers (Force Documents on Force) on the internal drive.
DOCS=
for d in /media/acvs-content /media/az01-internal /data; do
    for n in "MPC Documents" "Force Documents"; do
        if [ -d "$d/$n" ]; then DOCS="$d/$n"; break 2; fi
    done
done
[ -n "$DOCS" ] || die "Couldn't find MPC Documents on the internal drive. Nothing was installed. To install from an SD card, see the install steps at https://mpccloudsync.com/setup.html."
L="$DOCS/Launchers/Cloud Sync"
mkdir -p "$DOCS/Launchers"
# copied next to Launchers first, then moved into place in one step, so MPC never lists a half-copied tile
rm -rf "$DOCS/.cloudsync-new"
cp -R "$P" "$DOCS/.cloudsync-new"
rm -rf "$L"
mv "$DOCS/.cloudsync-new" "$L"
echo "The Cloud Sync app is in $L."

echo "Installing the sync service..."
if MPCCLOUDSYNC_NO_SCREEN=1 sh "$L/launch.sh" "$A"; then
    echo "MPC Cloud Sync is installed, and syncing runs. It starts by itself when you turn on the MPC."
else
    echo "Something didn't work. What happened is in /data/mpc-addins/mpccloudsync/launcher.log." >&2
fi
echo "To sign in and add folders, press Menu and tap Cloud Sync. The MPC pauses while Cloud Sync is open,"
echo "and carries on when you tap the arrow in the upper left. Save your project first, to be safe. Syncing carries on either way."
echo "It's in the menu while Preferences > Enhancements > Enable Enhancements is on. After an MPC update, tap it once"
echo "to bring syncing back."
}
main "$@"; exit
