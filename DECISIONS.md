# Design decisions

This is the record of what was decided for MPC Cloud Sync and why. Add each new decision here when it's made, in the
section it belongs to, with the month. When a decision changes, edit it and say what it replaced, so the history
remains readable. Open questions go at the end until they're settled.

## Product and scope

- **An add-in with a tile in Menu, not a VST plugin.** Cloud Sync is a service that runs alongside MPC and appears as
  a Cloud Sync tile in the Menu. A plugin lives on a track, which is the wrong place for storage. (Nov 2026)
- **Sign in with a QR code.** The MPC screen is too small for typing passwords, so sign-in uses the device-code flow:
  scan a QR code with a phone and finish there. (Nov 2026)
- **OneDrive first, then Google Drive.** OneDrive works with personal and work or school accounts, and the user can
  switch between them. Google Drive has to work for everyone, so there is no personal-only setup. (Nov–Dec 2026)
- **Google Drive uses the `drive.file` permission.** Cloud Sync sees only the files it creates or is given, not the
  whole Drive. This keeps Google's review light and keeps the app's reach small. (Dec 2026)
- **SD cards and external drives only.** The first versions don't use the MPC's internal drive. (Dec 2026)
- **Targets first- and second-generation MPCs.** Only a first-generation MPC One has been tested. (Nov 2026)

## Folders and syncing

- **Two folder types only: Cloud Sync Folder and Backup Folder.** A Cloud Sync Folder syncs both ways; a Backup
  Folder copies one way, from the MPC to the cloud. Both terms are capitalized. (Dec 2026)
- **One "+ Add folder" flow.** It asks where the folder is: "A folder on the MPC" or "A folder in the cloud", then
  walks through the rest. (Dec 2026)
- **Cloud folders appear under `Cloud/<account>/<folder>` on the drive.** Files download when they're opened, and
  files not used for a while can be freed up from the MPC while they remain in the cloud. (Dec 2026)
- **Conflicts keep both copies.** Nothing is overwritten silently. (Nov 2026)
- **Names the cloud rejects are never renamed.** Renaming would break MPC projects, including on MPC for a computer.
  Such files remain on the MPC only, and Cloud Sync says they can't sync and why. (Dec 2026)

## Screens and words

- **Blue accent, touch only.** Cloud Sync keeps its blue rather than Akai's red, and uses the touch screen only, with
  no data wheel or Q-Link control. (Dec 2026)
- **Design for many accounts, folders and files.** Every list scrolls, rows of cards become one row that opens a list
  past about three, and long names are shortened. See AGENTS.md and `TestStress`. (Dec 2026)
- **Words follow the Microsoft Writing Style Guide plus the project style sheet.** The style sheet is the Claude Doc
  "MPC Cloud Sync style sheet". "Tap" on the MPC, "select" on the web; "remain", never "stay". (Dec 2026)
- **The name is "MPC Cloud Sync".** The tile says "Cloud Sync". File, repo and code names use `MPCCloudSync`, with no
  spaces in URLs. (Dec 2026)

## Updates, stats and removal

- **An update check at startup, on by default.** It can be turned off in Settings. (Dec 2026)
- **Install counts only.** Cloud Sync sends a random install ID, its version and the processor type, nothing else.
  (Dec 2026)
- **Uninstall is in the app.** Settings › Uninstall Cloud Sync. It never leaves files hidden: every folder becomes a
  plain folder first, after downloading files if the user chooses. Nothing is deleted from the cloud. The website
  documents no uninstall command. (Dec 2026)

## Install

- **One install command:** `wget -qO- mpccloudsync.com/i | sh`. It picks the build for the MPC and checks its
  SHA-256 checksum. The MPC must be online; there is no offline install, because Cloud Sync needs the internet
  anyway. (Dec 2026)
- **No dependency on open-mpc's Plugin Manager or Addin Restore.** open-mpc's projects were a reference, not a
  requirement. The docs don't mention either. Whether second-generation MPCs need something to load add-ins after a
  restart is untested. (Dec 2026)
- **Third-party code is used under its license and credited.** The tile code comes from open-mpc/plugin-manager and
  the installer scripts from open-mpc/mpc-vst-plugins, both MIT. NOTICE.md credits them, and from 1.2.19 every
  release zip has `THIRD-PARTY-LICENSES.txt` with each license and copyright notice in full. (Dec 2026)

## Identity, hosting and accounts

- **Nothing personal in the project.** No joncas.net or joncas.me, and no personal name anywhere except the GitHub
  account that publishes releases. (Dec 2026)
- **Home: mpccloudsync.com and the MPCCloudSync GitHub org.** The website is GitHub Pages from `main` `/docs`. DNS is
  at Squarespace. (Dec 2026)
- **Nothing paid.** Support mail to support@mpccloudsync.com forwards for free to the project Gmail, and replies go
  from that Gmail address. The Microsoft sign-in app lives in a free Azure tenant owned by the project Gmail, and the
  Google project is owned by the same Gmail. (Dec 2026)
- **Version numbers continue.** 1.2.18 is the first release in the new repo. Old release notes are kept in
  CHANGELOG.md, stripped of personal details and old URLs. The old repo is deleted once everything has moved.
  (Dec 2026)
- **Secrets are never committed.** The Google client secret is added at build time only. (Dec 2026)

## MPC 3.11 and the official SDK

- **Move to the official MPC SDK.** MPC 3.11 added Launchers, an official way to add tiles to the mode menu
  ([inmusic-software/mpc-sdk](https://github.com/inmusic-software/mpc-sdk), `features/code/launchers`). Cloud Sync
  moves to them instead of the tile code that hooks into MPC, which stops working with every new MPC build. The
  installer is rebuilt around this. (Dec 2026)

## Open questions

- **How Cloud Sync shows its screens under 3.11.** A launcher gets no screen inside MPC. The plan is for the tile to
  stop MPC, show Cloud Sync full-screen, then start MPC again. This needs a check of the MPC's screen and touch
  devices, and users must save first.
- **How syncing starts at power-on.** Launchers run only when tapped. Options: a small startup service installed
  with Cloud Sync, or a tap on the tile after each power-on.
- **Install counts form.** The Google Form for install counts still belongs to the old project Google account. It
  has to move to the project Gmail before that account is deleted.
