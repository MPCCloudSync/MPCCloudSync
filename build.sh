#!/bin/sh
# Build the MPC Cloud Sync addin zips.
#   ./build.sh [VERSION]            -> dist/MPCCloudSync-<VERSION>-mpc-armv7.zip (Gen1 MPC, Force) and ...-aarch64.zip (Gen2)
# Environment:
#   MPCCLOUDSYNC_MS_CLIENT_ID           Microsoft app (client) ID, built in (SETUP.md); config.json's client_id overrides it
#   MPCCLOUDSYNC_GOOGLE_CLIENT_ID       Google OAuth client ("TVs and Limited Input devices") and its secret,
#   MPCCLOUDSYNC_GOOGLE_CLIENT_SECRET   built in; config.json's google_client_id / google_client_secret override them
#   MPC_VST               an open-mpc/mpc-vst-plugins checkout (tools/release_addin.py, tools/catalog_check.py)
#   SHIM_SRC              the mode slot shim's sources (default: shim/, vendored)
# Needs Go 1.24, arm-linux-gnueabihf-gcc and aarch64-linux-gnu-gcc (Debian/Ubuntu: gcc-arm-linux-gnueabihf
# gcc-aarch64-linux-gnu), python3. Go dependencies are vendored (vendor/), so no network is needed.
set -eu
cd "$(dirname "$0")"
VERSION=${1:-1.2.18}
CLIENT_ID=${MPCCLOUDSYNC_MS_CLIENT_ID-9f63e653-16af-4d94-af00-cbf1e3802864}
MPC_VST=${MPC_VST:-../mpc-vst-plugins}
SHIM_SRC=${SHIM_SRC:-shim}
[ -f "$MPC_VST/tools/release_addin.py" ] || { echo "set MPC_VST to an open-mpc/mpc-vst-plugins checkout" >&2; exit 1; }
[ -n "$CLIENT_ID" ] || echo "note: no MPCCLOUDSYNC_MS_CLIENT_ID; put client_id in /data/mpc-addins/mpccloudsync/config.json on the MPC (SETUP.md)" >&2

OUT=$(pwd)/dist
BUILD=$(pwd)/build
mkdir -p "$OUT" "$BUILD"
GOOGLE_ID=${MPCCLOUDSYNC_GOOGLE_CLIENT_ID-}
GOOGLE_SECRET=${MPCCLOUDSYNC_GOOGLE_CLIENT_SECRET-}
[ -n "$GOOGLE_ID" ] || echo "note: no MPCCLOUDSYNC_GOOGLE_CLIENT_ID: Google Drive sign-in needs google_client_id in config.json" >&2
LDFLAGS="-s -w -X main.version=$VERSION -X main.clientID=$CLIENT_ID -X main.googleID=$GOOGLE_ID -X main.googleSecret=$GOOGLE_SECRET"
go run ./cmd/mkassets "$BUILD/assets"

# Every license whose code is in the package, in full: MIT and BSD ask for the notice in each copy, binaries included.
third_party() {   # name, what it's used for, license file
    printf '%s\n%s\n\n' "== $1" "Used for: $2"
    cat "$3"
    printf '\n\n'
}
{
    printf 'Third-party software in MPC Cloud Sync %s\n\n' "$VERSION"
    third_party "Mode slot shim, from open-mpc/plugin-manager" "modeslot.so, the Cloud Sync tile in MENU" shim/LICENSE
    third_party "Add-in installer, from open-mpc/mpc-vst-plugins" "install.sh, uninstall.sh and addin-lib.sh" "$MPC_VST/LICENSE"
    third_party "The Go programming language" "the runtime and standard library built into mpccloudsyncd" "$(go env GOROOT)/LICENSE"
    awk '/^# /{print $2, $3}' vendor/modules.txt | while read -r mod ver; do
        third_party "$mod $ver" "built into mpccloudsyncd" "vendor/$mod/LICENSE"
    done
    printf '%s\n%s\n' "== Titillium Web" "Used for: the tile's text. Its license, the SIL Open Font License 1.1, is in OFL-TitilliumWeb.txt."
} > "$BUILD/THIRD-PARTY-LICENSES.txt"
cp LICENSE "$BUILD/LICENSE.txt"

pkg() {   # arch goarch goarm cc
    arch=$1 goarch=$2 goarm=$3 cc=$4
    st="$BUILD/stage-$arch"
    rm -rf "$st"
    mkdir -p "$st"
    echo "== $arch"
    CGO_ENABLED=0 GOOS=linux GOARCH=$goarch GOARM=$goarm go build -trimpath -ldflags "$LDFLAGS" -o "$st/mpccloudsyncd" ./cmd/mpccloudsyncd
    $cc -O2 -Wall -Wextra -static -s -o "$st/mpccloudsync-nsmount" helper/nsmount.c
    case $arch in
    aarch64) $cc -O2 -Wall -Wextra -std=gnu11 -fPIC -fvisibility=hidden -mbranch-protection=standard -shared -Wl,-z,now,-z,relro \
                 "$SHIM_SRC/modeslot.c" "$SHIM_SRC/arch_a64.c" "$SHIM_SRC/page_host.c" "$SHIM_SRC/hook.S" -o "$st/modeslot.so" ;;
    armv7)   $cc -O2 -Wall -Wextra -std=gnu11 -fPIC -fvisibility=hidden -marm -shared -Wl,-z,now,-z,relro \
                 "$SHIM_SRC/modeslot.c" "$SHIM_SRC/arch_a32.c" "$SHIM_SRC/hooks_a32.c" "$SHIM_SRC/page_host.c" -o "$st/modeslot.so" ;;
    esac
    ${cc%gcc}strip "$st/modeslot.so"
    cp packaging/addin.manifest packaging/tile.slot packaging/mpccloudsync-start.sh packaging/uninstall-cloudsync.sh \
       SETUP.md NOTICE.md internal/ui/fonts/OFL-TitilliumWeb.txt "$BUILD/assets/icon.png" "$BUILD/assets/tile-page.png" \
       "$BUILD/THIRD-PARTY-LICENSES.txt" "$BUILD/LICENSE.txt" "$st/"
    python3 "$MPC_VST/tools/release_addin.py" --dir "$st" --version "$VERSION" --license MIT --repo MPCCloudSync/MPCCloudSync \
        --about "OneDrive and Google Drive on the MPC: OneDrive folders in the browser (files download when you open them), MPC folders backed up or cloud-backed, and a Cloud Sync tile in MENU with QR sign-in." \
        --requires "An SD card or external drive (the internal drive is not used). MPC OS 3.10.1 (the version with app tiles in MENU; others are refused). FUSE in the kernel for cloud folders." \
        -o "$OUT"
}
pkg armv7 arm 7 arm-linux-gnueabihf-gcc
pkg aarch64 arm64 "" aarch64-linux-gnu-gcc
for z in "$OUT"/MPCCloudSync-"$VERSION"-mpc-*.zip; do
    python3 "$MPC_VST/tools/catalog_check.py" "$z" --catalog --expect-id mpccloudsync --expect-repo MPCCloudSync/MPCCloudSync
done
# docs/get.sh, the one-line installer on the website: this version and these zips' checksums.
sha() { sha256sum "$OUT/MPCCloudSync-$VERSION-mpc-$1.zip" | cut -d' ' -f1; }
sed -e "s/@VERSION@/$VERSION/" -e "s/@SHA_armv7@/$(sha armv7)/" -e "s/@SHA_aarch64@/$(sha aarch64)/" packaging/get.sh.in > docs/get.sh
cp docs/get.sh docs/i   # the same script at a short address, for typing on the MPC (MENU > Developer)
# docs/latest.json, what the update check reads: this version (edit packaging/latest.json.in for a message, or a
# notice for older versions: {"text": "...", "before": "2.0.0"}).
sed -e "s/@VERSION@/$VERSION/g" -e "s/@SHA_armv7@/$(sha armv7)/" -e "s/@SHA_aarch64@/$(sha aarch64)/" packaging/latest.json.in > docs/latest.json
ls -la "$OUT"
