#!/bin/sh
# Build MPC Cloud Sync: dist/MPCCloudSync-<VERSION>.zip. Its one folder is the Cloud Sync tile (an MPC launcher, MPC 3.11
# and later) for both builds of MPC: armv7 for first-generation MPCs and Force, aarch64 for second-generation MPCs,
# MPC Live III and MPC XL.
#   ./build.sh [VERSION]          a release: also writes docs/get.sh, docs/i and docs/latest.json
#   ./build.sh --test [VERSION]   a test build: also writes docs/ti, the test installer (MPCCLOUDSYNC_TEST_URL: where
#                                 its zip is; default: the "test" pre-release on GitHub)
# Environment:
#   MPCCLOUDSYNC_MS_CLIENT_ID           Microsoft app (client) ID, built in (SETUP.md); config.json's client_id overrides it
#   MPCCLOUDSYNC_GOOGLE_CLIENT_ID       Google OAuth client ("TVs and Limited Input devices") and its secret,
#   MPCCLOUDSYNC_GOOGLE_CLIENT_SECRET   built in; config.json's google_client_id / google_client_secret override them
# Needs Go 1.24. The C helper (helper/nsmount.c) is built with arm-linux-gnueabihf-gcc and aarch64-linux-gnu-gcc when
# they're installed (Debian/Ubuntu: gcc-arm-linux-gnueabihf gcc-aarch64-linux-gnu); otherwise the copies in helper/,
# built from the same source, are used. Go dependencies are vendored (vendor/), so no network is needed.
set -eu
cd "$(dirname "$0")"
TEST=
if [ "${1:-}" = --test ]; then TEST=1; shift; fi
VERSION=${1:-1.3.0}
CLIENT_ID=${MPCCLOUDSYNC_MS_CLIENT_ID-9f63e653-16af-4d94-af00-cbf1e3802864}
[ -n "$CLIENT_ID" ] || echo "note: no MPCCLOUDSYNC_MS_CLIENT_ID; put client_id in /data/mpc-addins/mpccloudsync/config.json on the MPC (SETUP.md)" >&2
GOOGLE_ID=${MPCCLOUDSYNC_GOOGLE_CLIENT_ID-}
GOOGLE_SECRET=${MPCCLOUDSYNC_GOOGLE_CLIENT_SECRET-}
[ -n "$GOOGLE_ID" ] || echo "note: no MPCCLOUDSYNC_GOOGLE_CLIENT_ID: Google Drive sign-in needs google_client_id in config.json" >&2
export GOFLAGS=-mod=vendor
LDFLAGS="-s -w -X main.version=$VERSION -X main.clientID=$CLIENT_ID -X main.googleID=$GOOGLE_ID -X main.googleSecret=$GOOGLE_SECRET"

OUT=$(pwd)/dist
BUILD=$(pwd)/build
TOP=MPCCloudSync-$VERSION
ST=$BUILD/$TOP
rm -rf "$ST"
mkdir -p "$OUT" "$ST"

# Every license whose code is in the package, in full: MIT and BSD ask for the notice in each copy, binaries included.
third_party() {   # name, what it's used for, license file
    printf '%s\n%s\n\n' "== $1" "Used for: $2"
    cat "$3"
    printf '\n\n'
}
{
    printf 'Third-party software in MPC Cloud Sync %s\n\n' "$VERSION"
    third_party "The Go programming language" "the runtime and standard library built into mpccloudsyncd" "$(go env GOROOT)/LICENSE"
    awk '/^# /{print $2, $3}' vendor/modules.txt | while read -r mod ver; do
        third_party "$mod $ver" "built into mpccloudsyncd" "vendor/$mod/LICENSE"
    done
    printf '%s\n%s\n' "== Titillium Web" "Used for: Cloud Sync's text. Its license, the SIL Open Font License 1.1, is in OFL-TitilliumWeb.txt."
} > "$ST/THIRD-PARTY-LICENSES.txt"
cp LICENSE "$ST/LICENSE.txt"
cp NOTICE.md internal/ui/fonts/OFL-TitilliumWeb.txt "$ST/"
cp launcher/launcher.json launcher/launch.sh launcher/launch32.sh launcher/launch64.sh launcher/mpccloudsync.service \
   launcher/uninstall-cloudsync.sh "$ST/"
go run ./cmd/mkassets "$ST"
echo "$VERSION" > "$ST/VERSION"

# sha256 FILE: its SHA-256 alone (sha256sum marks binary files with * on Windows)
sha256() { sha256sum < "$1" | cut -d' ' -f1; }

arch() {   # arch goarch goarm cc
    a=$1 goarch=$2 goarm=$3 cc=$4
    echo "== $a"
    mkdir -p "$ST/$a"
    CGO_ENABLED=0 GOOS=linux GOARCH=$goarch GOARM=$goarm go build -trimpath -ldflags "$LDFLAGS" -o "$ST/$a/mpccloudsyncd" ./cmd/mpccloudsyncd
    CGO_ENABLED=0 GOOS=linux GOARCH=$goarch GOARM=$goarm go build -trimpath -ldflags "-s -w" -o "$ST/$a/mpccloudsync-screen" ./cmd/mpccloudsync-screen
    if command -v "$cc" >/dev/null 2>&1; then
        $cc -O2 -Wall -Wextra -static -s -o "$ST/$a/mpccloudsync-nsmount" helper/nsmount.c
    else
        echo "   no $cc: using helper/mpc-cloud-nsmount-$a"
        cp "helper/mpc-cloud-nsmount-$a" "$ST/$a/mpccloudsync-nsmount"
    fi
    # launch.sh checks this folder's copy against these before installing it
    for f in mpccloudsyncd mpccloudsync-nsmount mpccloudsync-screen; do
        printf '%s  %s\n' "$(sha256 "$ST/$a/$f")" "$f"
    done > "$ST/$a/SHA256SUMS"
}
arch armv7 arm 7 arm-linux-gnueabihf-gcc
arch aarch64 arm64 "" aarch64-linux-gnu-gcc

Z=$OUT/$TOP.zip
rm -f "$Z"
go run ./cmd/mkzip "$Z" "$BUILD" "$TOP"
SHA=$(sha256 "$Z")
REPO=https://github.com/MPCCloudSync/MPCCloudSync
if [ -n "$TEST" ]; then
    # docs/ti, the test installer: this zip from the "test" pre-release (or MPCCLOUDSYNC_TEST_URL). The release
    # installer and latest.json stay as they are, so nobody else gets the test build.
    URL=${MPCCLOUDSYNC_TEST_URL:-$REPO/releases/download/test/$TOP.zip}
    sed -e "s/@VERSION@/$VERSION/g" -e "s/@SHA@/$SHA/" -e "s|@URL@|$URL|" -e "s/@WHAT@/the MPC Cloud Sync test build/" \
        packaging/get.sh.in > docs/ti
    echo "docs/ti downloads $URL"
else
    # docs/get.sh, the one-line installer on the website, and docs/i, the same script at a short address for typing
    URL=$REPO/releases/download/v$VERSION/$TOP.zip
    sed -e "s/@VERSION@/$VERSION/g" -e "s/@SHA@/$SHA/" -e "s|@URL@|$URL|" -e "s/@WHAT@/MPC Cloud Sync/" \
        packaging/get.sh.in > docs/get.sh
    cp docs/get.sh docs/i
    # docs/latest.json, what Update now reads (edit packaging/latest.json.in for a message, or a notice for older
    # versions: {"text": "...", "before": "2.0.0"})
    sed -e "s/@VERSION@/$VERSION/g" -e "s/@SHA@/$SHA/" packaging/latest.json.in > docs/latest.json
fi
ls -la "$Z"
echo "SHA-256 $SHA"
