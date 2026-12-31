# MPC Cloud Sync

MPC Cloud Sync adds OneDrive and Google Drive to a standalone Akai MPC. Syncing runs in its own system service, which starts when you turn on the MPC and keeps running while you use it. A **Cloud Sync** app in the MPC's menu installs the service, repairs it, and shows Cloud Sync's screens.

**Website and user manual: https://mpccloudsync.com** · [Install](https://mpccloudsync.com/manual.html#install) · [Privacy policy](https://mpccloudsync.com/privacy.html)

## Install

As a precaution, it's good practice to back up your SD card first. MPC Cloud Sync comes without a warranty, and you use it at your own risk. For details, see [License and warranty](https://mpccloudsync.com/license.html).

You need MPC 3.11 or later, with **Preferences** > **Enhancements** > **Enable Enhancements** and **Launchers** selected. That shows launchers, such as the Cloud Sync app, in the MPC's menu.

For the steps with pictures, see [Install MPC Cloud Sync](https://mpccloudsync.com/manual.html#install). In short:

- **From an SD card or USB drive** [Download the zip](https://mpccloudsync.com/manual.html#sd-card), unzip it, and copy the folder in it into a folder named `Launchers` at the top level of the drive. Put the drive in the MPC, press **Menu**, and tap **Cloud Sync**.
- **From the internet on the MPC** Turn on **Developer Panel** in **Preferences** > **Enhancements**. Then press **Menu** and tap **Developer**, or connect over SSH as `root`, and enter this command. It puts the Cloud Sync app in `MPC Documents/Launchers` on the internal drive and runs it once. Turn off **Developer Panel** afterward. That's good practice for security, and Cloud Sync doesn't need it after it's installed.

  ```
  wget -qO- mpccloudsync.com/i | sh
  ```

If Cloud Sync was deleted without being uninstalled, or doesn't open or uninstall, `wget -qO- mpccloudsync.com/u | sh` moves your files back to their original folders and removes it. For details, see [If something goes wrong](https://mpccloudsync.com/manual.html#rescue).

After an MPC update, press **Menu** and tap **Cloud Sync** once. That brings syncing back, with your sign-ins and folders as they were.

## Features

- **Cloud Sync Folders** Sync both ways with OneDrive or Google Drive. The folder remains in the same place. Files not opened for a set number of days, 365 by default, are removed from the MPC after they're safely in the cloud, and they download when opened. Tap **+ Add folder** and start from a folder on the MPC. With OneDrive, you can also start from a folder that's already in the cloud. It appears on the drive for cloud files, in *Cloud › the account's name › the folder's name*.
- **Backup Folders** Copy one way to OneDrive or Google Drive. The folder remains as it is on the MPC, and each change is copied to the cloud.
- **Sign in with a QR code** You never type on the MPC. Personal, work, and school Microsoft accounts and any Google account are supported, several at a time.
- **Conflicts keep both versions** The MPC's version is saved as `name (MPC conflict <date>).ext`, and you choose which one gets the file's name.
- **Files that can't sync** A file the cloud refuses, such as a name OneDrive doesn't allow, is never renamed. It's listed with the reason, and you can stop syncing it so it remains on the MPC only.
- **Always running** The service starts when you turn on the MPC, restarts if it stops, and keeps running when the MPC software restarts. It stops only when you uninstall Cloud Sync.
- **Update check and check-in** After it starts, and then once a day, Cloud Sync checks the website's `latest.json` for a newer version and tells you on the MPC when one is available. It also sends an anonymous check-in to a Google Form, whose sheet is used to count installations by version: a random install number, the version, and the chip type. When you uninstall, it sends a last check-in with `0` as the version. Nothing else is sent. All of this is on by default, and one switch in **Settings** turns it off.
- **SD cards and USB drives only** The MPC's internal drive is never used for your files.

Google Drive supports MPC folders only. When an app signs in to Google with a code on another device, Google allows only the `drive.file` permission, so Cloud Sync sees only the files it creates and can't list folders already in someone's Drive.

To build MPC Cloud Sync with your own app registrations, see **[SETUP.md](SETUP.md)**. MPC Cloud Sync uses the MIT license.

## How it fits on the MPC

```
MPC's menu ── Cloud Sync app (an MPC launcher: <drive>/Launchers/Cloud Sync, or MPC Documents/Launchers)
   │           tap ──▶ launch32.sh or launch64.sh ──▶ launch.sh, as root, in its own systemd unit
   │                     1. program ──▶ /data/mpc-addins/mpccloudsync (if missing, damaged or older)
   │                     2. mpccloudsync.service ──▶ /usr/lib/systemd/system (if missing: an MPC update removes it)
   │                     3. systemctl start mpccloudsync, and check it runs
   │                     4. mpccloudsync-screen: pauses MPC, shows the service's page full-screen, wakes MPC
   │
systemd ── mpccloudsync.service (multi-user.target, Restart=always) ──▶ mpccloudsyncd
   │
MPC process ── browser ── <drive>/Cloud/<account>/<folder>  (FUSE, served by mpccloudsyncd)
                          <drive>/Projects                   (Cloud Sync Folder: FUSE over the same path)

mpccloudsyncd (Go, static)
   accounts ── device-code sign-in (Microsoft, Google), tokens; change feeds (Graph root delta, Drive changes) every 60 s
   folders  ── index + local copies; downloads on open (resumable, checked with QuickXorHash or MD5); uploads after a
               quiet period (OneDrive: PUT or upload session, If-Match; Drive: multipart or resumable, version check); deletes/moves/mkdirs; free-up; conflicts
   UI       ── 1280×800 frames in /run/mpccloudsync/page, and touches from its input.sock
   helper   ── mpccloudsync-nsmount: mounts inside MPC's own mount namespace when MPC can't see a mount (Gen2)
```

The unit file is in `/usr/lib/systemd/system`, not `/etc/systemd/system`, because systemd reads its unit files before `/etc` (an overlay kept on `/data`) is mounted. An MPC update replaces the system files and removes the unit. The program, sign-ins, and settings in `/data` remain, so one tap on the app puts the unit back. [DECISIONS.md](DECISIONS.md) has the reasons.

## Repository

| Path | What |
|---|---|
| `cmd/mpccloudsyncd` | The service. `go run -tags demo ./cmd/mpccloudsyncd --demo` runs it against a built-in fake OneDrive and shows the screens in a web browser at localhost:8791. Release builds leave out the demo. |
| `launcher/` | The Cloud Sync app that the MPC's menu shows: `launcher.json`, `launch.sh` (install and repair), the unit file, the uninstaller, and `test.sh`, their tests |
| `cmd/mpccloudsync-screen` | Shows the screens full-screen when the app is tapped: the framebuffer, the touch screen, and stopping and starting MPC |
| `internal/msauth` | Device code flow and token refresh |
| `internal/onedrive` | Microsoft Graph client for items, children, root delta, ranged downloads, uploads, mkdir, move, and delete |
| `internal/qxhash` | QuickXorHash, OneDrive's content hash |
| `internal/vault` | One synced folder: index, local copies, FUSE file system, push and pull, conflicts, free-up, and backup scanning |
| `internal/app` | Accounts, folders, mounts, drives, settings, Update now, and Uninstall, as used by the UI |
| `internal/device` | The MPC's drives, the MPC process's PID and mount namespace, and FUSE |
| `internal/ui` | Cloud Sync's screens |
| `internal/glyph` | The logo, and the app's `button.png` |
| `internal/tokenbox` | Sealing sign-ins and the history with the MPC's key (AES-256-GCM) |
| `internal/web` | The screens in a web browser, for `--demo` only |
| `internal/fakegraph`, `internal/fakegdrive` | In-memory stand-ins for Microsoft and Google sign-in, OneDrive, and Google Drive, for tests and `--demo` |
| `helper/nsmount.c` | The namespace mount helper, and copies built from it for each chip |
| `packaging/` | Templates for the one-line installer and `latest.json` |
| `cmd/mkassets`, `cmd/mkzip` | Build tools: the app's icon, and the release zip |

## Build

```
MPCCLOUDSYNC_MS_CLIENT_ID=<Microsoft app id> \
MPCCLOUDSYNC_GOOGLE_CLIENT_ID=<Google client id> MPCCLOUDSYNC_GOOGLE_CLIENT_SECRET=<Google client secret> \
./build.sh 1.3.1
```

This command makes `dist/MPCCloudSync-1.3.1.zip`. Its one folder is the Cloud Sync app for both builds of MPC: `armv7` for first-generation MPCs and the Force, and `aarch64` for second-generation MPCs, such as the MPC Live III and the MPC XL. It also writes `docs/get.sh`, the one-line installer with this zip's checksum, a copy at `docs/i`, the short address, `docs/latest.json`, and the website's pages, whose download link is this zip. The build needs only Go. Go dependencies are vendored.

## Tests

Tests run on GitHub first, and then on an MPC. They don't run on a PC, because a PC has another file system, no FUSE, and no inotify. The **Tests** workflow runs on each push that changes code. It runs every test as root, with real FUSE mounts, and saves two files with the run:

- `pictures` Every screen as a PNG, and the website's pictures.
- `mpc-tests` The test programs for a first-generation MPC. To run one, copy the folder to the MPC's `/tmp`, go to the program's folder, such as `internal/vault`, and run `./test -test.v`.

The app's own test, `launcher/test.sh`, needs a finished build and runs on Linux.

`testplan/usage.sh` measures Cloud Sync's processor and memory use on an MPC, and compares it with a limit for each stage. See section H of [TESTPLAN.md](TESTPLAN.md).

All tests use stand-ins for the clouds. They cover:

- **Providers** Sign-in (pending, declined, no app ID), refresh after expiry, throttling retries, paging, uploads
  (small, sessions, If-Match, conflicts), ranged downloads, delta and resets, and bad names.
- **Folders, through a real FUSE mount** Listing without downloading; download on open; new, edited, and renamed
  files; the save-to-temp-then-rename pattern (it keeps the OneDrive item, so its version history continues); deletes;
  changes made in the cloud; both-sides conflicts; free-up and re-download; the index surviving a restart; backup
  folders (never touched locally, re-uploaded if deleted in the cloud); Cloud Sync Folders adopted and freed up; offline then
  recovery.
- **App** First run, signing in, a folder that starts in the cloud, a Cloud Sync Folder from an MPC folder, a Backup Folder, a restart (remounts, and
  changes made while it was stopped arrive), bringing a Cloud Sync Folder back, folders waiting for their drive, and
  uninstalling offline (nothing downloaded, cloud-only files listed, unsent edits kept).
- **Namespace helper** A fake "MPC" in a private mount namespace sees the mount, and nothing leaks into ours.
- **The app in the menu** In a folder standing in for the MPC's `/`: a first install, a tap with nothing to do, a tap after an MPC
  update removed the unit, a damaged or older program, a newer program kept, an incomplete app folder, two taps at
  once, read-only system files, a service that won't start, showing the screens (MPC always started again), and
  uninstalling.

## Tested on hardware

- **MPC One, first generation, MPC 3.11.0** Version 1.5.0, with OneDrive and Google Drive, in Cloud Sync Folders and Backup Folders. [TESTPLAN.md](TESTPLAN.md) has the tests and their results.
- **Not yet tested on a device** Second-generation MPCs, such as the MPC Live III, and Force. They pass the same tests in emulation.

## Limits

- **The MPC pauses while Cloud Sync is open** A launcher gets no screen inside the MPC software, so Cloud Sync pauses it while it shows Cloud Sync's screens and wakes it afterward. The project remains open, and playback carries on where it was. On an MPC that can't be paused, the MPC software closes and starts again instead, and unsaved changes are lost. The screens are checked only on a first-generation MPC One. What each tap did is in `/data/mpc-addins/mpccloudsync/launcher.log`.
- **MPC 3.11 or later, with enhancements on** Launchers are a beta enhancement in MPC 3.11. They appear only while **Enable Enhancements** is on.
- **SD cards and USB drives only** Cloud files, the Cloud folder, and synced folders never use the MPC's own storage: Akai's partitions under `/media`, including `az01-*`, `acvs-*`, and internal storage, the second-generation NVMe drive, `/sdcard`, and `/data`. That storage isn't offered and can't be chosen. A folder set up there by an earlier version waits, untouched. An SSD you installed in a Live or X counts as an external drive.
- **Google Drive supports MPC folders only** Google's device sign-in grants access only to files the app creates, so folders already in someone's Drive can't appear in the Browser.
- **Whole-file downloads** A file downloads completely when opened. Downloads resume after interruptions, and their content is checked. After each upload, the cloud's checksum is compared with the file on the MPC.
- **Names OneDrive refuses** Names with `" * : < > ? / \ |` or a trailing period are listed as files that can't sync. Cloud Sync doesn't rename them, because renaming breaks projects.
