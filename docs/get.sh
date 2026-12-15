#!/bin/sh
# MPC Cloud Sync one-line installer, run as root on the MPC. Over SSH, or typed in Developer Mode on the MPC:
#   wget -qO- mpccloudsync.com/i | sh
# BusyBox wget doesn't check the website's certificate; the zip it then fetches is checked against its SHA-256.
# Picks the right download for this MPC, checks its SHA-256 and that the MPC runs 3.10.1 (the version with the
# app tiles in MENU), then runs its installer (which restarts MPC).
# Options are passed to the installer: -y (don't ask), -n (don't restart MPC).
# Everything is in main(), so sh has read the whole script before anything runs (it may come through a pipe).
main() {
set -e
VERSION=1.2.18
REPO=https://github.com/MPCCloudSync/MPCCloudSync
SHA_armv7=ae514549488195e33421a87dbca9964375dee832400943a61ad14912fd0630d2
SHA_aarch64=19ceb59be9506c33f97ca4f8392b27a7c47c3286a0c05a30519698e71c7f6b81

die() { echo "$*" >&2; exit 1; }
[ "$(id -u)" = 0 ] || die "Run this command as root on the MPC."
case "$(uname -m)" in
    armv7*) A=armv7; SHA=$SHA_armv7 ;;
    aarch64) A=aarch64; SHA=$SHA_aarch64 ;;
    *) die "This command is for an MPC (armv7l or aarch64). This machine is $(uname -m)." ;;
esac
fetch() {
    if command -v wget >/dev/null 2>&1; then wget -q -O "$2" "$1"
    elif command -v curl >/dev/null 2>&1; then curl -fsSL -o "$2" "$1"
    else die "This MPC has neither wget nor curl."; fi
}

# Piped into sh, stdin is the pipe: questions go to the terminal instead (or are skipped where there is none).
if [ ! -t 0 ]; then
    if (exec </dev/tty) 2>/dev/null; then exec </dev/tty; else set -- -y "$@"; fi
fi
W=$(mktemp -d /tmp/mpccloudsync.XXXXXX)
trap 'rm -rf "$W"' EXIT
Z=MPCCloudSync-$VERSION-mpc-$A.zip
echo "Downloading MPC Cloud Sync $VERSION for $A..."
fetch "$REPO/releases/download/v$VERSION/$Z" "$W/$Z" || die "The download failed. Check that the MPC is connected to the internet. Nothing was installed."
[ "$(sha256sum "$W/$Z" | cut -d' ' -f1)" = "$SHA" ] || die "The download doesn't match its checksum. Nothing was installed."
echo "The checksum is correct."
unzip -q "$W/$Z" -d "$W"
P="$W/MPCCloudSync-$VERSION"
chmod +x "$P/mpccloudsyncd"
"$P/mpccloudsyncd" --check-firmware || { echo "Nothing was installed."; exit 1; }

# The rest restarts MPC. In Developer Mode on the MPC this shell is part of MPC and stops with it, so there it runs on in
# its own systemd unit after asking here.
cat > "$W/finish.sh" <<FINISH
set -e
sh "$P/install.sh" "\$@"
FINISH
cat >> "$W/finish.sh" <<'FINISH'
echo "MPC Cloud Sync is installed. Press Menu and tap Cloud Sync. For the manual, go to https://mpccloudsync.com/."
FINISH
if grep -q 'acvs' "${GET_CGROUP:-/proc/self/cgroup}" 2>/dev/null && command -v systemd-run >/dev/null 2>&1; then
    case " $* " in *" -y "*) ;; *)
        printf 'The MPC restarts to load Cloud Sync. Save your project first. Continue? [y/N] '
        read -r a || a=
        case "$a" in y|Y|yes) ;; *) echo "Nothing was installed."; return 0 ;; esac ;;
    esac
    trap - EXIT
    echo "Installing. The MPC restarts in a few seconds. Then press Menu and tap Cloud Sync."
    systemd-run --quiet --collect --unit "mpccloudsync-install-$$" sh -c 'd=$1; shift; sh "$d/finish.sh" -y "$@"; rm -rf "$d"' sh "$W" "$@"
    return 0
fi
sh "$W/finish.sh" "$@"
}
main "$@"; exit
