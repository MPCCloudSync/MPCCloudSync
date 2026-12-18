# Third-party software in MPC Cloud Sync

| Component | Licence | Use |
|---|---|---|
| [go-fuse](https://github.com/hanwen/go-fuse) v2.7.2 | BSD-3-Clause | the FUSE file system behind cloud folders |
| [fsnotify](https://github.com/fsnotify/fsnotify) v1.8.0 | BSD-3-Clause | watching backed-up folders |
| [golang.org/x/sys](https://go.googlesource.com/sys), [x/image](https://go.googlesource.com/image), [x/text](https://go.googlesource.com/text) | BSD-3-Clause | system calls, drawing the tile, font loading |
| [rsc.io/qr](https://github.com/rsc/qr) | BSD-3-Clause | the sign-in QR code |
| Titillium Web (Accademia di Belle Arti di Urbino) | SIL Open Font License 1.1 (`internal/ui/fonts/OFL-TitilliumWeb.txt`) | the tile's text, built into `mpccloudsyncd` |
| Mode slot shim, from [open-mpc/plugin-manager](https://github.com/open-mpc/plugin-manager) | MIT (`shim/LICENSE`) | `modeslot.so`, the MENU tile |
| Add-in installer, from [open-mpc/mpc-vst-plugins](https://github.com/open-mpc/mpc-vst-plugins) | MIT | `install.sh`, `uninstall.sh`, `addin-lib.sh` |
| QuickXorHash test vectors, from [rclone](https://github.com/rclone/rclone) | MIT | `internal/qxhash` tests only |

The Go dependencies' sources are in `vendor/`, each with its own licence file. Each release also has `THIRD-PARTY-LICENSES.txt`, with the full licence text and copyright notice of everything built into it.

## Trademarks

The OneDrive and Google Drive icons come from Wikimedia Commons
([OneDrive](https://commons.wikimedia.org/wiki/File:Microsoft_OneDrive_Icon_(2025_-_present).svg),
[Google Drive](https://commons.wikimedia.org/wiki/File:Google_Drive_icon_(2026).svg)), where they are public domain as
artwork. OneDrive is a trademark of Microsoft, and Google Drive is a trademark of Google. They are shown only to say
which service an account is. MPC Cloud Sync isn't made by, endorsed by or affiliated with Microsoft, Google, Akai
Professional or inMusic. MPC is a trademark of inMusic Brands.
