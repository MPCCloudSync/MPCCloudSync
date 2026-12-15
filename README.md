# MPC Cloud Sync

MPC Cloud Sync adds OneDrive and Google Drive to a standalone Akai MPC. It runs as a startup add-in with its own **Cloud Sync** tile in **Menu**.

**Website, setup guide and user manual: https://mpccloudsync.com** · [Download](https://github.com/MPCCloudSync/MPCCloudSync/releases/latest) · [Privacy policy](https://mpccloudsync.com/privacy.html)

## Install

Turn on Developer Mode: on the MPC, go to **Preferences** > **Enhancements**, and turn on **Enable Enhancements** and then **Developer Panel**. Then, in Developer Mode on the MPC or over SSH, which Developer Mode turns on, enter this command. Over SSH, sign in as `root`; by default, there's no password.

```
wget -qO- mpccloudsync.com/i | sh
```

## Features

- **Cloud Sync Folders** Sync both ways with OneDrive or Google Drive. The folder remains in the same place. Files not opened for a set number of days, 365 by default, are removed from the MPC after they're safely in the cloud, and they download when opened. Tap **+ Add folder** and start from a folder on the MPC. With OneDrive, you can also start from a folder that's already in the cloud. It appears on the drive for cloud files, in *Cloud › the account's name › the folder's name*.
- **Backup Folders** Copy one way to OneDrive or Google Drive. The folder remains as it is on the MPC, and each change is copied to the cloud.
- **Sign in with a QR code** You never type on the MPC. Personal, work and school Microsoft accounts and any Google account are supported, several at a time.
- **Conflicts keep both versions** The MPC's version is saved as `name (MPC conflict <date>).ext`.
- **Files that can't sync** A file the cloud refuses, such as a name OneDrive doesn't allow, is never renamed. It's listed with the reason, and you can stop syncing it so it remains on the MPC only.
- **MPC OS 3.10.1 only** The installer checks the MPC's build and installs nothing on other builds, and the service doesn't start on them.
- **Update check and install count** Once a day, Cloud Sync checks the website's `latest.json` for a newer version and tells you on the MPC when one is available. It also sends a random install number, the version and the chip type to a Google Form whose sheet counts installations by version. Nothing else is sent. Both are on by default, and one switch in **Settings** turns both off.
- **SD cards and USB drives only** The MPC's internal drive is never used.

Google Drive supports MPC folders only. When an app signs in to Google with a code on another device, Google allows only the `drive.file` permission, so Cloud Sync sees only the files it creates and can't list folders already in someone's Drive.

To build MPC Cloud Sync with your own app registrations, see **[SETUP.md](SETUP.md)**. MPC Cloud Sync uses the MIT license.

## How it fits on the MPC

```
MPC process ── LD_PRELOAD modeslot.so (open-mpc's mode slot shim, multi-tile)
   │             ├─ MENU tile "Cloud Sync" in a free mode slot (0x2090/0x2092/0x2099)
   │             ├─ page: /run/openmpc-page/slots/mpccloudsync/frame.png  ◀── drawn by mpccloudsyncd
   │             ├─ touches ──▶ /run/openmpc-page/slots/mpccloudsync/input.sock
   │             └─ at start: runs mpccloudsync-start.sh ──▶ systemd-run --unit=mpccloudsync mpccloudsyncd
   └─ browser ── <drive>/Cloud/<account>/<folder>  (FUSE, served by mpccloudsyncd)
                 <drive>/Projects                   (Cloud Sync Folder: FUSE over the same path)

mpccloudsyncd (Go, static)
   accounts ── device-code sign-in (Microsoft, Google), tokens; change feeds (Graph root delta, Drive changes) every 60 s
   folders  ── index + local copies; downloads on open (resumable, checked with QuickXorHash or MD5); uploads after a
               quiet period (OneDrive: PUT or upload session, If-Match; Drive: multipart or resumable, version check); deletes/moves/mkdirs; free-up; conflicts
   UI       ── 1280×800 frames for the tile, and its touches
   helper   ── mpccloudsync-nsmount: mounts inside MPC's own mount namespace when MPC can't see a mount (Gen2)
```

## Repository

| Path | What |
|---|---|
| `cmd/mpccloudsyncd` | The daemon. `go run -tags demo ./cmd/mpccloudsyncd --demo` runs it against a built-in fake OneDrive and shows the screens in a web browser at localhost:8791. Release builds leave out the demo. |
| `internal/msauth` | Device code flow and token refresh |
| `internal/onedrive` | Microsoft Graph client for items, children, root delta, ranged downloads, uploads, mkdir, move and delete |
| `internal/qxhash` | QuickXorHash, OneDrive's content hash |
| `internal/vault` | One synced folder: index, local copies, FUSE file system, push and pull, conflicts, free-up and backup scanning |
| `internal/app` | Accounts, folders, mounts, drives and settings, as used by the UI |
| `internal/device` | The MPC's drives, the MPC process's PID and mount namespace, and FUSE |
| `internal/ui` | The tile's screens |
| `internal/web` | The screens in a web browser, for `--demo` only |
| `internal/firmware` | The supported MPC builds, matching the shim's profiles by build ID |
| `internal/fakegraph`, `internal/fakegdrive` | In-memory stand-ins for Microsoft and Google sign-in, OneDrive and Google Drive, for tests and `--demo` |
| `helper/nsmount.c` | The namespace mount helper |
| `shim/` | The mode slot shim, vendored from open-mpc/plugin-manager with two changes. One shim can show several tiles, and another add-in's `page.png` is no longer taken for the Plugin Manager's. |
| `upstream/` | Those two changes as patches for open-mpc/plugin-manager, to apply in order with `git am upstream/*.patch` |
| `packaging/` | The add-in manifest, tile registration, and start and uninstall scripts |

## Build

```
MPCCLOUDSYNC_MS_CLIENT_ID=<Microsoft app id> \
MPCCLOUDSYNC_GOOGLE_CLIENT_ID=<Google client id> MPCCLOUDSYNC_GOOGLE_CLIENT_SECRET=<Google client secret> \
MPC_VST=../mpc-vst-plugins ./build.sh 1.2.18
```

This command makes `dist/MPCCloudSync-1.2.18-mpc-armv7.zip` for first-generation MPCs and the Force, and `-mpc-aarch64.zip` for second-generation MPCs. It also writes `docs/get.sh`, the one-line installer with this version's checksums, and a copy at `docs/i`, the short address. Both zips are packaged and checked with open-mpc's `tools/release_addin.py` and `tools/catalog_check.py`, so they're ready for the catalog. Go dependencies are vendored.

## Tests

```
go test -race ./...                                          # host: includes real FUSE mounts (root, /dev/fuse)
GOARCH=arm GOARM=7 go test -exec qemu-arm-static ./internal/...   # 32-bit ARM (Gen1, Force)
GOARCH=arm64 go test -exec qemu-aarch64-static ./internal/...     # Gen2
shim/test.sh                                                 # the shim's hooks on both architectures
SHOTS=/tmp/shots go test -run TestScreens ./internal/ui/     # every screen as a PNG
```

All tests run offline. They cover:

- **Providers** Sign-in (pending, declined, no app ID), refresh after expiry, throttling retries, paging, uploads
  (small, sessions, If-Match, conflicts), ranged downloads, delta and resets, bad names.
- **Folders, through a real FUSE mount** Listing without downloading; download on open; new, edited and renamed
  files; the save-to-temp-then-rename pattern (it keeps the OneDrive item, so its version history continues); deletes;
  changes made in the cloud; both-sides conflicts; free-up and re-download; the index surviving a restart; backup
  folders (never touched locally, re-uploaded if deleted in the cloud); Cloud Sync Folders adopted and freed up; offline then
  recovery.
- **App** First run, signing in, a folder that starts in the cloud, a Cloud Sync Folder from an MPC folder, a Backup Folder, a restart (remounts, and
  changes made while it was stopped arrive), bringing a Cloud Sync Folder back, folders waiting for their drive, and
  uninstalling offline (nothing downloaded, cloud-only files listed, unsent edits kept).
- **Namespace helper** A fake "MPC" in a private mount namespace sees the mount, and nothing leaks into ours.
- **Shim** Two tiles' names, registrations, Menu list, icons, pages, frames and touches; switching between them; slot
  files; two copies loaded together.

## Tested on hardware

- **MPC One, first generation, MPC OS 3.10.1** Installation, the Cloud Sync tile in **Menu**, QR code sign-in to OneDrive and Google Drive, OneDrive folders, and MPC folders on OneDrive.
- **Not yet tested on a device** Second-generation MPCs such as the Live III, the Force, and MPC folders on Google Drive. They pass the same tests in emulation.

## Limits

- **SD cards and USB drives only** Cloud files, the Cloud folder and synced folders never use the MPC's own storage: Akai's partitions under `/media`, including `az01-*`, `acvs-*` and internal storage, the second-generation NVMe drive, `/sdcard` and `/data`. That storage isn't offered and can't be chosen. A folder set up there by an earlier version waits, untouched. An SSD you installed in a Live or X counts as an external drive.
- **Google Drive supports MPC folders only** Google's device sign-in grants access only to files the app creates, so folders already in someone's Drive can't appear in the Browser.
- **Whole-file downloads** A file downloads completely when opened. Downloads resume after interruptions, and their content is checked.
- **MPC OS 3.10.1 only** These are the builds the shim has profiles for: first-generation MPC, Force, and second-generation 3.10.1.12.
- **Names OneDrive refuses** Names with `" * : < > ? / \ |` or a trailing period are listed as files that can't sync. Cloud Sync doesn't rename them, because renaming breaks projects.
