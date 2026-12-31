# Design decisions

This is the record of what was decided for MPC Cloud Sync and why. Add each new decision here when it's made, in the
section it belongs to, with the month. When a decision changes, edit it and say what it replaced, so the history
remains readable. Open questions go at the end until they're settled.

## Product and scope

- **A service with an app in the MPC's menu, not a VST plugin.** Cloud Sync is a service that runs alongside MPC and
  has a Cloud Sync app in the MPC's menu. A plugin lives on a track, which is the wrong place for storage. MPC also
  loads a plugin only when someone picks it, so a plugin can't start syncing at power-on (mpc-sdk
  `features/code/plugins/docs/host-behaviour.md`). (Nov 2026; the tile is a launcher since Dec 2026, see below)
- **Sign in with a QR code.** The MPC screen is too small for typing passwords, so sign-in uses the device-code flow:
  scan a QR code with a phone and finish there. (Nov 2026)
- **OneDrive first, then Google Drive.** OneDrive works with personal and work or school accounts, and the user can
  switch between them. Google Drive has to work for everyone, so there is no personal-only setup. (Nov–Dec 2026)
- **Add a folder opens right after a sign-in.** An account does nothing until it has a folder, so there's no "Signed in"
  screen to tap through. Both clouds open the same screen, with the new account chosen already. It names that account
  and has **+ Add another account**, so adding a second one doesn't go through the home screen. Signing in again
  to an account that has folders goes back to where it started. (Dec 2026)
- **Don't show what an account can't do.** **A folder in the cloud** needs OneDrive. It isn't shown after a Google Drive
  sign-in or with only Google Drive accounts, and Google Drive accounts aren't listed for it. The website and manual
  explain why. (Dec 2026)
- **Google Drive uses the `drive.file` permission.** Cloud Sync sees only the files it creates or is given, not the
  whole Drive. This keeps Google's review light and keeps the app's reach small. (Dec 2026)
- **SD cards and external drives only.** The first versions don't use the MPC's internal drive. (Dec 2026)
- **Targets first- and second-generation MPCs.** Only a first-generation MPC One has been tested. (Nov 2026)

## Folders and syncing

- **Two folder types only: Cloud Sync Folder and Backup Folder.** A Cloud Sync Folder syncs both ways; a Backup
  Folder copies one way, from the MPC to the cloud. Both terms are capitalized. (Dec 2026)
- **One "+ Add folder" flow, and the account comes first.** With no account, it signs in. With one, it uses that one.
  With more, it asks which, and offers to add another. Then it asks where the files are, "A folder on the MPC" or
  "A folder in the cloud", then for the folder, and for a folder on the MPC, its type. Before, the account was asked
  last, beside the folder type, so other accounts still showed up after one was chosen. Now each screen shows only
  the chosen account and what it can do, and it's the same flow as after a sign-in. (Dec 2026)
- **Only what works is offered.** From the MPC, a folder is a Cloud Sync Folder or a Backup Folder, with either cloud.
  From the cloud (OneDrive only), it's always a Cloud Sync Folder, because there's nothing on the MPC to back up. A
  folder that already syncs is marked and can't be opened or chosen, and a whole drive offers only Backup Folder. The
  rules are in `CantAdd` and `CantAddCloud`, which both the screens and the adding itself use. A OneDrive folder around
  one that syncs, such as Documents, can still be added, because each of them gets every change. (Dec 2026)
- **Cloud folders appear under `Cloud/<account>/<folder>` on the drive.** Files download when they're opened, and
  files not used for a while can be freed up from the MPC while they remain in the cloud. (Dec 2026)
- **Conflicts keep both copies.** Nothing is overwritten silently. (Nov 2026)
- **The person chooses which version gets the file's name.** Until then, the cloud's version has it. The MPC's version is
  chosen to begin with, because it's the one being worked on. The other version is renamed and never deleted. Each file is
  a conflict of its own, with no special treatment for projects. Resolve all is on the list, not on a file. (Dec 2026)
- **A conflict is known by its file names only.** `name (MPC conflict date time)` beside `name` is a conflict, so
  conflicts from earlier versions, or from before a reinstall, can be resolved too. (Dec 2026)
- **A Backup Folder keeps one conflict copy.** When a file was changed in the cloud, that version keeps the name and is
  never replaced. The MPC's version goes beside it once, and later saves update that copy. (Dec 2026)
- **A file counts as changed in the cloud only if its content changed.** Google Drive raises a file's version number on
  its own after an upload, so Cloud Sync compares the content's fingerprint. (Dec 2026)
- **Two identical versions are never a conflict, and neither is one that this MPC sent.** If the connection drops at the
  end of an upload, the cloud has the file, but the MPC never gets the answer. The new version then looks like someone
  else's. So Cloud Sync notes the fingerprint of each version before it sends it, until one is known to have arrived, and
  compares the file itself with the cloud's version (`oursLocked`). It does this wherever it would otherwise make a
  conflict, for both folder types. (Dec 2026)
- **A file uploads 10 seconds after the program writing it closes it, if it stays closed.** The rule is the same for both
  folder types, for new and changed files, and after a restart. It's in one place, `internal/vault/quiet.go`. A wait alone
  isn't enough: opening Cloud Sync pauses MPC, so a half-written file can sit unchanged for as long as the screens are
  open. The 10 seconds are for programs that close a file and open it again to write more. A longer wait would make it
  more likely that someone turns the MPC off before a save is in the cloud. (Dec 2026)
- **An error on a screen says what happened, what it means for the files, and what to do.** What the system or the cloud
  answered goes in the **Details** line, never first. (Dec 2026)
- **An upload counts only when the cloud's checksum matches the file on the MPC.** Until then, the file is still waiting,
  and it's never freed up. If they differ because the file changed during the upload, the wait starts again. If the
  cloud's copy is wrong, the file uploads again, and after 3 tries it's listed as a file that can't sync. If the cloud
  gives no checksum, even when it's asked again, the file counts as uploaded but isn't freed up. A cloud that changes a
  file on its own, as OneDrive for work or school can do with Office documents, shows up as a file that can't sync.
  It's in `internal/vault/confirm.go`, for both clouds and both folder types. (Dec 2026)
- **An unfinished upload is forgotten only once the cloud has answered.** Cloud Sync keeps each unfinished upload's address,
  and asks the cloud how much it has before it carries on. No answer, or a busy cloud, says nothing about the upload, so
  the address is kept and the upload is tried again later. Up to 1.4.9, no answer counted as "the upload is gone". A
  long outage, or a restart without a connection, then started a OneDrive upload over, and the forgotten upload held a
  new file's name. The same goes for an upload that has to be canceled first, because the file
  changed. The rule is the same for both clouds, and `internal/testnet` cuts the connection in the tests. (Dec 2026)
- **The time when an upload expires isn't a reason to forget it.** OneDrive's uploads expire after 15 minutes, but every
  part that arrives makes that later. Up to 1.4.10, Cloud Sync kept only the first time. After a restart, it forgot any
  upload that had begun more than 15 minutes before, started over, and waited because the forgotten one held the name.
  OneDrive is now always asked. An address that nothing asks for is removed a week after that time
  (`internal/cloud/uploads.go`). (Dec 2026)
- **Deleting a file while it uploads is the same as deleting it just before.** The upload stops between two parts, never
  during one, because only then is it certain that the cloud doesn't have the whole file. The unfinished upload is
  canceled in the cloud too, so it doesn't hold the name. If all of the file has arrived already, the folder's own rule
  decides: a Backup Folder keeps it unless **Delete from the cloud too** is on. (Dec 2026)
- **Events, not polling.** In a Cloud Sync Folder, every open, write, and close goes through Cloud Sync. In a Backup Folder,
  Linux reports them (inotify), including when a program closes a file it was writing. Cloud Sync sleeps until then, and
  one timer runs until the next file is due. It searches all open files only when it can't know from events: at the
  start, for new folders, after events were lost, and when a waiting file was opened again. The fsnotify library didn't
  offer the close event, so `internal/vault/watch.go` asks Linux itself. A look at the whole folder every 15 minutes is
  only a safety net. (Dec 2026)
- **One file in the cloud is on the list once.** If an upload finds its name taken by a file the list has under another
  name, that file was renamed in the cloud: the rename is applied first. A list that has a file twice is repaired at the
  start, and what's on the MPC is uploaded again rather than guessed about. (Dec 2026)
- **Names the cloud rejects are never renamed.** Renaming would break MPC projects, including on MPC for a computer.
  Such files remain on the MPC only, and Cloud Sync says they can't sync and why. (Dec 2026)

## Screens and words

- **Blue accent, touch only.** Cloud Sync keeps its blue rather than Akai's red, and uses the touch screen only, with
  no data wheel or Q-Link control. (Dec 2026)
- **Design for many accounts, folders, and files.** Every list scrolls, rows of cards become one row that opens a list
  past about three, and long names are shortened. See AGENTS.md and `TestStress`. (Dec 2026)
- **Words follow the Microsoft Writing Style Guide plus the project style sheet.** The style sheet is
  STYLE.md. "Tap" on the MPC, "select" on the web; "remain", never "stay". All text was checked against both in
  December 2026, and lists of three or more got Microsoft's comma before "and". `TestStyle` and `TestWords` look for
  words that the style sheet replaces. (Dec 2026)
- **The name is "MPC Cloud Sync".** The tile says "Cloud Sync". File, repo, and code names use `MPCCloudSync`, with no
  spaces in URLs. (Dec 2026)

- **Ask first only when something is lost or stops.** Uninstalling, stopping a folder, and signing out of an account that
  has folders ask first. Free up space now, Update now, and signing out of an account without folders don't: nothing
  is lost, and each can be undone or simply done again. (Dec 2026)

## Updates, stats, and removal

- **The list left in a folder that stops syncing is for the MPC only.** It names the files that stayed in the cloud. When
  the folder syncs with the same place again, it's deleted first, and a Backup Folder never copies it. A file of that
  name that isn't Cloud Sync's list isn't deleted. (Dec 2026)
- **An update check at startup, on by default.** It can be turned off in Settings. (Dec 2026)
- **A check-in, and nothing else.** Cloud Sync sends a random install ID, its version, and the processor type, after each
  start and then once a day. It's called a check-in, not an install count: the MPC sends no count, and the sheet does
  the counting by install ID, so more than one a day changes nothing. (Dec 2026)
- **Uninstalling asks about changes that haven't synced, and restoring files never syncs.** Uninstall lists the waiting
  changes, says that the files are saved on the MPC, and offers **Finish syncing** or **Uninstall now**. When the syncing
  is done, it waits for a tap: it never uninstalls on its own. The restore command only moves files back to their
  folders and changes nothing in the cloud (`Options.Releasing`). Before 1.4.8, both spent up to a minute on a last sync,
  which could be too short, hid what was left, and could delete files in the cloud that were deleted on the MPC.
  (Dec 2026)
- **An uninstall checks in as version 0.** Without it, an install that's gone looks the same as one that's offline. It
  needs no change to the form, and the install's earlier rows say which version it was. It isn't sent if the update
  check is off. An MPC that's offline can't say so, and neither can a Cloud Sync that was deleted while it wasn't running. (Dec 2026)
- **The update check and the check-in are best effort, and nothing waits for them.** They run in the background,
  one request each with a time limit, with no retry until the next check, and hold no lock while they wait. The update
  check goes first. An uninstall gives its check-in 5 seconds at most, while it ends the sign-ins. (Dec 2026)
- **Check-ins go to a Google Form owned by the project Gmail.** The form "MPC Cloud Sync installs" and its sheet
  belong to mpccloudsync@gmail.com, and 1.3.1 and later post to it. The old form went with the old project Google
  account, so installs of 1.3.0 and earlier still sync but aren't counted. SETUP.md has the steps and the formulas for
  reading the counts. (Dec 2026)
- **Uninstall is in the app.** Settings › Uninstall Cloud Sync. It never leaves files hidden: every folder becomes a
  plain folder first, after downloading files if the user chooses. Nothing is deleted from the cloud. The website
  documents no uninstall command. (Dec 2026)

## Install

- **One install command:** `wget -qO- mpccloudsync.com/i | sh`. It checks the zip's SHA-256 checksum, puts the
  Cloud Sync tile in `MPC Documents/Launchers` and runs it once. The MPC must be online; there is no offline install,
  because Cloud Sync needs the internet anyway. Copying the tile's folder to `Launchers` on a USB drive or SD card and
  tapping it works too. (Dec 2026)
- **No dependency on open-mpc.** open-mpc's projects were a reference, not a requirement. Up to 1.2.18 the tile code
  came from open-mpc/plugin-manager and the installer scripts from open-mpc/mpc-vst-plugins. From 1.3.0 neither is
  used: the tile is an MPC launcher, and the tile's own `launch.sh` installs Cloud Sync. (Dec 2026)
- **Third-party code is used under its license and credited.** NOTICE.md credits it, and every release zip has
  `THIRD-PARTY-LICENSES.txt` with each license and copyright notice in full. (Dec 2026)
- **Updates don't restart MPC.** Only the service restarts. MPC restarted before because the old tile
  code was loaded into MPC. (Dec 2026)
- **Dead connections close after 30 seconds without an answer** (`internal/netclient`, TCP_USER_TIMEOUT). Without it,
  requests kept using a connection from the MPC's old address until the kernel gave up on it, about 15 minutes later.
  Every client that talks to a cloud comes from this package. (Dec 2026)

## Screens and website

- **A folder's screen uses full-width bands:** the name, status, and paths, then the counts as cards, the settings side by
  side, and the actions along the bottom. Names and paths were cut off in a card half the screen wide. Each card says
  in plain words what it counts, because "Files" and "Cloud only" weren't clear to someone new. (Dec 2026)
- **The website's pictures are drawn by the app** (`TestSitePictures`), from made-up accounts, so they match it. After a
  change to a screen, copy the ones GitHub drew: the `site` folder in the `pictures` file of the **Tests** run.
  `go run ./cmd/mksite` builds the pages. (Dec 2026)
- **Say what can surprise people about their files:** deleting syncs both ways in a Cloud Sync Folder, and the folder
  looks empty when Cloud Sync isn't running, because its files are in `.mpccloudsync` on the drive. The website also
  says what was tested, and that Akai doesn't test or support launchers. (Dec 2026)
- **Files can always be put back without Cloud Sync.** `launcher/rescue.sh`, at mpccloudsync.com/u, needs neither a
  working program nor its settings. `folder.txt` beside each folder's files says where they belong, and *Where your
  files are.txt* says it to a person with the card in a computer. It overwrites nothing, and removes Cloud Sync only
  after every file is back. The address is /u, not /fu, which reads as an insult. People see it as restoring files, not
  as a rescue: "rescue" sounds as if the files were lost. It says how many files it will move, and their size, before
  it changes anything, and doesn't ask, because it only moves files back and overwrites nothing. (Dec 2026)
- **A file on the MPC is never overwritten by one that Cloud Sync only thinks is missing.** A new folder's files are taken in
  before anything reads the cloud (`startRoot`). Up to 1.4.1 that was a race, and a file that lost it counted as in the
  cloud only, so opening it downloaded the cloud's version over it. Each start looks for such files (`ClaimUnseen`), and
  a download first gives an unknown file a name of its own (`setAside`). (Dec 2026)
- **A file that was deleted on the MPC is never matched with a new one.** While a delete waits to be sent, whatever the
  cloud still says about that item is ignored (`applyLocked`), and so are lists asked for before the delete was done
  (`goneLocked`). Up to 1.4.5, a new file with the same name and content was taken for the deleted one, so the waiting
  delete removed it too. If the item changed in the cloud, the delete finds out and the cloud's version comes back. A
  delete is also dropped if something on the MPC is that very item. (Dec 2026)
- **A folder is deleted in the cloud only after everything that was moved out of it has been moved there too**
  (`inFoldersLocked`). Deleting it first deleted those files. The cloud's list of changes can still have those files in
  the deleted folder, for example because they were uploaded to it a moment before. That says where they were, and isn't
  someone moving them out of the synced folder (`applyLocked`). Up to 1.4.8, Cloud Sync took it for that, removed the
  files from the MPC, and forgot to move them in the cloud, so the folder's delete took them along. In the same way, a
  file that was moved on the MPC into a folder that someone deletes in the cloud stays. (Dec 2026)
- **A folder is deleted in the cloud only when it's empty there.** What was in it on the MPC is deleted first, one by one,
  and then Cloud Sync looks into the folder (`keepsFolder`). If someone changed a file in it or added one, the folder is
  kept. A Cloud Sync Folder gets it back, and a Backup Folder leaves it in the cloud. Up to 1.4.10, a changed file could
  be deleted with its folder, and a Backup Folder with **Delete from the cloud too** didn't look at all. In Google Drive,
  Cloud Sync can't see what someone else added, but Google refuses to delete a folder that has it, so that's kept too.
  (Dec 2026)
- **Every kind of change runs several at once, in the same way in both folder types.** That's uploads, new folders, moves,
  deletes, background downloads, and reading a cloud folder. They all go through `inParallel`, with one limit that all
  folders share. A change waits only for those that matter to it, such as the delete that frees its name. Those rules
  are all in `internal/vault/order.go`. Before, a delete or a move waited for everything else and ran alone.
  `TestRandomChanges` makes random changes while others are being sent, for both folder types. (Dec 2026)
- **A save never waits for a large file.** A large file can upload or download for many minutes. So `inParallel` looks for
  new work whenever something changes and when a file's 10 seconds are over, not only when a job ends. Changes go next to
  large files that already upload, and next to background downloads. No new background download starts until they're
  sent. Something that failed is tried again after 10 seconds, even if a large file is still uploading. Up to 1.4.10, a
  project that was saved while a 500 MB file uploaded waited for the whole file. (Dec 2026)
- **A background download ends when nobody wants the file anymore.** That's when it's deleted, on the MPC or in the cloud,
  when it gets a new version, when **Keep all files on the MPC** is turned off, and when the folder is paused. A program
  that has the file open still gets it. If the file itself remains, what's downloaded is kept, and the next download
  carries on from there. Everything else that's left of downloads is removed when Cloud Sync starts. The list of files to
  download is made again when something changes, so new files don't wait for a large one. Up to 1.4.10, a deleted file
  was downloaded to the end, the files after it waited for that, and a part of it could remain on the SD card. (Dec 2026)
- **Background downloads take turns to write to the card.** Small pieces at the lowest priority weren't enough. Linux
  allows only 50 KB in all files together that isn't on the card yet. Above that, it writes at a priority of its own, and 12
  small downloads at once were always above it. So a piece now remains in memory until its turn comes, and is on the card
  before the next one starts (`internal/lowio`). On an MPC One, with a test program that writes in the same way, the usual
  wait for the card went from about 40 to 10 ms with small files, and from 19 to 10 ms with large ones at full speed.
  Pieces of 32 KB weren't clearly better, and slowed large downloads by a third. There's still no speed limit: the highest
  speed hardly changed. In real use on the same MPC, the usual wait with many small files went from about 30 to 11 ms, but
  the slowest 1% of the waits remained at up to 70 ms. No sound was lost in either version. (Dec 2026)
- **Nothing is written for a folder that stopped syncing.** A transfer can still end after **Stop syncing**, and its save
  made the folder's list on the drive again. `Root.Close` ends that before the list is deleted. Uninstalling also deletes
  lists that earlier versions left, but only if they have no files with them, and not if another MPC keeps its sign-ins on
  the same drive, because a list could be from one of its folders. (Dec 2026)
- **Changes that wait for each other are sorted out with a temporary name in the cloud.** A folder is renamed, a new one
  gets its old name, and the old one is moved into it. Or two files change places. Neither can go first, so the cloud's
  copy of one is called `name (moving date time)` for a moment. A conflict name, or uploading everything again, would be a
  poor answer to a rename. (Dec 2026)
- **A rename in a Backup Folder is a rename in the cloud.** Linux reports a move as two events that belong together, so the
  watcher tells the index (`movedOnDrive`), and the move is sent as in a Cloud Sync Folder. Nothing is uploaded again, no
  matter how large the folder is. This doesn't depend on **Delete from the cloud too**, because a rename deletes nothing.
  Up to 1.4.10, a renamed folder was a deleted one and a new one. That's still so for a rename that Linux doesn't report,
  for example one made in a computer. (Dec 2026)
- **A project that MPC saves again is a new version of the same file.** MPC first moves the old project into a hidden
  folder, `.MPC_tmp_backups`, writes the new one, and then deletes the hidden folder. For a large project, that takes
  10 seconds or more. What's in that folder is only set aside: nothing is deleted or moved in the cloud until MPC is
  done, and what takes its place takes over its file in the cloud. So the version history carries on, and the cloud has
  the whole project at any time, even if the MPC is turned off during the save. The folder itself isn't uploaded. Up to
  1.4.10, a Backup Folder took the old project for deleted. If **Delete from the cloud too** was off, each save that took
  more than 2 seconds became another conflict copy. A Cloud Sync Folder sent every step to the cloud. It's in
  `internal/vault/aside.go`, for both folder types. (Dec 2026)
- **Offline is shown from what's known, not from what failed.** A request is tried again for up to several minutes, which is
  right for syncing in the background, but too long for a status or for someone who opens a file. The status is
  Offline as soon as the MPC has no network address, or when an account's cloud hasn't answered for 10 seconds
  (`cloud.Link`). A download that MPC waits for gives up in seconds (`cloud.WithHurry`). (Dec 2026)
- **Uninstalling needs every drive that has Cloud Sync Folders.** Without the drive, its files would remain in
  `.mpccloudsync` with nothing to show them. For a drive that's gone for good, the restore command takes `lost`.
  (Dec 2026)
- **An app, not a tile or an add-in.** That's the word people know. Akai's word, launcher, is used once in the
  manual, before the installation, and on the license page. The website has a License and warranty page. (Dec 2026)
- **Backing up the SD card is good practice, not a required step.** The website, README, installer, and release notes
  recommend it as a precaution. (Dec 2026)
- **Pause is for a folder, not for all of Cloud Sync.** Each folder's screen has **Pause**, and the folder remains paused after a
  restart, until someone taps **Resume**. There's no switch that stops the service: it runs until Cloud Sync is
  uninstalled, and without it, Cloud Sync Folders look empty. (Dec 2026)

## Identity, hosting, and accounts

- **Nothing personal in the project.** No personal domain, email address, or name anywhere, except the GitHub account that
  publishes releases and the donation link. Commits use the project's name and address. (Dec 2026)
- **Donations go to the author's PayPal.Me link,** on the home page and at the bottom of each page. It's the one place on
  the website with a personal name. A donation doesn't buy support, features, or a warranty. (Dec 2026)
- **The home page gets people started, and nothing more.** It says what Cloud Sync does, then the requirements, and then
  asks one question: SD card or internet. A table shows what works with OneDrive and Google Drive. Setting up a cloud,
  uninstalling and restoring files aren't on it. `TestHomePageIsShort` checks that. (Dec 2026)
- **The manual is one page that reads in order:** before you install, install, open, connect a cloud, use, update or
  uninstall, and last, troubleshooting, and restoring files. There's no separate install page. When there was, people who
  followed its links left the steps they were in. A choice, such as an SD card or the internet, opens its steps in place
  (`details.pick`). Requirements and the table of what works are written once, in `docs/src/*.part.html`. (Dec 2026)
- **Reassure, don't scare.** Before you install says how Cloud Sync is tested, and then has one sentence about backing up
  and the warranty, and one about launchers, all in one box. The license page has the rest. What it says about tests has to
  be true for every release. (Dec 2026)
- **Each set of steps is complete.** Google Drive's limits are said before its steps. Each starts with the enhancements it
  needs: **Launchers** for an SD card, **Launchers** and **Developer Panel** for the internet, and **Developer Panel** for
  the restore command. The last two turn off **Developer Panel** at the end, as good practice for security. (Dec 2026)
- **`setup.html` goes to the manual.** It was the install page, and installed versions, the installer and old release notes
  show its address. `mksite` makes it, and `oldPlaces` says where each place on it is now. (Dec 2026)
- **The download is the zip itself.** It's a step for the SD card, not a button at the top of the site, and it never leads to
  a page on GitHub. `mksite` takes the address from `latest.json`, so each release updates it, and a test checks it.
  (Dec 2026)
- **Pictures of the MPC's own screens** (`mpc-*.png`) are taken on an MPC. They must show no addresses, serial numbers,
  accounts or project names. A setting is shown as just its name and check box, so it's clear which one is meant. The restore command's messages are text on the page, not a picture, because running it
  removes Cloud Sync, and text is easy to keep the same as the script. (Dec 2026)
- **The top menu is Home, Install, User manual, and GitHub.** Install goes to the start of the manual. Privacy and License and
  warranty are linked at the bottom of every
  page. `privacy.html` keeps its address, because the Google and Microsoft sign-in pages link to it. (Dec 2026)
- **Home: mpccloudsync.com and the MPCCloudSync GitHub org.** The website is GitHub Pages from `main` `/docs`. DNS is
  at Squarespace. (Dec 2026)
- **Nothing paid.** Support mail to support@mpccloudsync.com forwards for free to the project Gmail, and replies go
  from that Gmail address. The Microsoft sign-in app lives in a free Azure tenant owned by the project Gmail, and the
  Google project is owned by the same Gmail. (Dec 2026)
- **Version numbers continue.** 1.2.18 is the first release in the new repo. Old release notes are kept in
  CHANGELOG.md, stripped of personal details and old URLs. The old repo is deleted once everything has moved.
  (Dec 2026)
- **Secrets are never committed.** The Google client secret is added at build time only. (Dec 2026)
- **GitHub Actions makes the release builds.** The Google client ID and secret are the repository's Actions secrets, so
  they aren't on anyone's computer. A build starts only when a `build-<version>` tag is pushed, never for a pull request.
  It runs all the tests on Linux and makes a draft release, which someone tries on an MPC and then publishes. The secret
  can still be read from the finished program, as in any app that runs on people's own devices. What protects files is
  each account's token, which stays on the MPC. (Dec 2026)

## MPC 3.11 and the official SDK

- **Move to the official MPC SDK.** MPC 3.11 added Launchers, an official way to add apps to the MPC's menu
  ([inmusic-software/mpc-sdk](https://github.com/inmusic-software/mpc-sdk), `features/code/launchers`). Cloud Sync
  moves to them instead of the tile code that hooks into MPC, which stops working with every new MPC build. The
  installer is rebuilt around this. (Dec 2026)
- **No check of the MPC's version.** Up to 1.2.18, Cloud Sync refused any MPC build its tile code didn't know. Launchers are an
  official feature, so 1.3.0 checks only that its program runs on the MPC. It needs MPC 3.11 or later, with
  **Enable Enhancements** on (mpc-sdk `features/code/launchers/docs/enabling.md`). (Dec 2026)
- **Syncing runs in its own systemd service, installed and repaired by the tile.** `mpccloudsync.service` is wanted by
  `multi-user.target`, so it starts at power-on, and `Restart=always` restarts it if it stops. It doesn't depend on
  MPC, so it keeps running when MPC restarts. It stops only when Cloud Sync is uninstalled. The SDK gives launchers
  no start-up hook: they run only when tapped (mpc-sdk `features/code/launchers/docs/launching.md`), so the tap
  installs the service and systemd starts it from then on. Each tap runs `launch.sh` as root in its own unit. It
  takes a lock, because every tap starts a new copy. Then it copies the program into `/data/mpc-addins/mpccloudsync`
  when it's missing, damaged (SHA-256), or older than the tile's copy, puts the unit file back when it's missing or
  different, and starts the service. Sign-ins and settings are never touched. What it did goes to `launcher.log`
  there, because a launcher has no screen. (Dec 2026)
- **The unit file is in `/usr/lib/systemd/system`, not `/etc/systemd/system`.** On the MPC, `/etc` is an overlay kept
  on `/data`, and it's mounted after systemd has read its unit files. A unit there isn't loaded at power-on. This is
  what stopped 1.2.18 after the 3.11 update: its startup file in `/etc` was still there, but systemd hadn't loaded it.
  The system files are read-only, so the tile makes them writable only while it writes the unit and its
  `multi-user.target.wants` link, then makes them read-only again. An MPC update replaces the system files and
  removes the unit. The program and settings on `/data` remain, so one tap on the tile puts the unit back. If the
  system files can't be made writable, the tap starts syncing anyway until the next restart, and says so. (Dec 2026)
- **One zip for both builds of MPC.** `launcher.json` names `launch32.sh` (`file32`) and `launch64.sh` (`file64`), and
  each runs `launch.sh` with its chip, armv7 or aarch64 (mpc-sdk `features/code/launchers/docs/launcher-format.md`).
  Update now and the install command use the same zip. (Dec 2026)
- **The build needs only Go.** The C helper is built from `helper/nsmount.c` when the cross compilers are there, and
  otherwise the copies in `helper/`, built from the same source, are used. The tile's icon is drawn by
  `internal/glyph`, which has no Linux-only code. (Dec 2026)
- **The tile shows Cloud Sync full-screen, and MPC is paused meanwhile, not closed.** A launcher gets no screen inside
  MPC, and the screens are the only way to sign in, add folders, and uninstall. The MPC SDK's way to show one is to stop
  MPC (`features/code/launchers/docs/launching.md`), which loses unsaved work, and it gives a launcher no way to warn
  about that. So a tap runs `mpccloudsync-screen`, which freezes MPC's service (`systemctl freeze acvs`). MPC keeps
  its memory, with the project open, and carries on from the same spot when it's thawed, sound included. MPC is never
  stopped or started. The SDK doesn't describe this. (Dec 2026)
  - **It always asks about saving first,** and there's no setting to skip it. MPC doesn't say whether anything is
    unsaved, and a paused MPC is still lost if the power goes or it can't carry on. Go back returns to MPC, and so do 30
    seconds without an answer.
  - **The picture.** A paused MPC still holds the display, so the framebuffer isn't seen. The screens are drawn into
    the picture MPC has on the panel (`cmd/mpccloudsync-screen/shown.go`), and MPC's own is put back before it wakes. No
    display setting changes. Showing our picture on a display layer above a running MPC was rejected as too dependent
    on the hardware.
  - **Touches.** MPC gets every tap made while it was paused when it wakes, so the touch screen is taken over for the
    visit, and taken and given back only with no finger on it.
  - **Notes.** What's played on a MIDI keyboard meanwhile waits in MPC's queue in the kernel, and MPC would record it all
    at once when it wakes. It's taken out just before, through MPC's own open connection (`notes.go`). Only the end of a
    note or pedal that was held since before gets through, so nothing keeps sounding. Pad hits come another way, and MPC
    doesn't record those.
  - **Outside synths.** A paused MPC can't end a note it started on another instrument, so right after the pause each MIDI
    output it uses gets "pedal up", "all notes off", and "all sound off" (`outputs.go`). MIDI clock stops with MPC, and
    CV outputs keep their last value: nothing is done about those. Not checked with a real synth.
  - **Drives.** A drive has to be ejected in MPC before it's removed, which a paused MPC can't do, so the manual says to
    return to MPC first. Removing one during a visit isn't supported or tested.
  - **No time limit.** The screens stay until you leave them, because watching a long sync is a reason to have them open.
    Only the question about saving gives up, after 30 seconds.
  - **MPC always wakes:** with the home screen's back arrow, when Cloud Sync is uninstalled, and on a
    signal or a crash. A guard in a systemd unit of its own wakes it if the screen host dies, and `launch.sh` checks once
    more. Only one screen host runs at a time.
  - **When MPC can't be paused** (systemd can't freeze it, or the picture isn't of a known kind), it's stopped and
    started again, as in 1.3. If a pause that should work fails, MPC keeps running and nothing is shown, because
    closing it then would lose work without warning.
  - Checked only on a first-generation MPC One, with MPC 3.11.0.
- **The screens open and respond quickly.** When syncing runs and the installed build is this tile's, a tap opens the
  screens at once; the files' checksums are checked after MPC is back. The service hands the screen host raw pixels
  (`frame.raw`), because packing and unpacking a PNG for every touch was slow, and the host copies only what changed to
  the panel. A touched control lights up on the last picture, before anything is drawn again. A paused MPC is
  back at once. One that had to be stopped takes several seconds to start, so "Returning to MPC..." shows until it
  draws. (Dec 2026)
- **Nothing is drawn while nobody sees the screens.** Drawing one picture takes about 0.2 seconds of an MPC One's
  processor, and the MPC is an instrument. The screens count as closed when the screen host says so, or when nothing has
  come from it for 10 seconds, whatever its last message was. (Dec 2026)
- **MPC's graphics cache is cleared before MPC starts again,** when it had to be stopped. Each time MPC
  starts, it writes about 160 MB of graphics files under new names to `/var/tmp/filmstrips`, on `/data`. Akai's
  `/usr/lib/tmpfiles.d/acvs-filmstrips.conf` empties the folder only at power-on, so each visit to Cloud Sync would
  leave another 160 MB until then. While MPC is stopped, the screen host removes the old files, as a power-on would.
  MPC doesn't keep them open, and the SDK doesn't mention them. (Dec 2026)
- **Sign-ins and the sync history are sealed on the drive for cloud files, with a key kept on the MPC.** Everything
  that runs code on an MPC runs as root (MPC, plugins, launchers, SSH), and root can read any file and any key on
  the MPC, so no encryption with a key on the MPC keeps out a program running there. A key from the unit's serial
  number was rejected: the serial is printed on the unit and has few possible values, so a lost card could be
  opened by trying them. Instead the key is 32 random bytes in `token.key` in the service's folder, and the tokens
  and the history are sealed with AES-256-GCM in `<drive>/.mpccloudsync/mpc-<key id>/` (`internal/tokenbox`,
  `internal/app/private.go`). Neither half is useful alone: a lost card can't be read, an MPC given away without
  its card has no sign-ins, another MPC can't open the card's files, and uninstalling deletes the key. Account names
  and emails stay on the MPC, so the screens can show which account waits for the drive. While the drive is out,
  accounts show "Drive not connected" and start when it's back. The history is kept in memory then, never on the
  MPC, and merged into the drive's history when it's back; losing it doesn't matter. (Dec 2026)
- **Signing out of Google, and uninstalling, revoke the sign-in at Google.** A copy of the tokens made earlier then
  stops working too. Microsoft has no way to revoke one app's tokens (only to sign out everywhere), so the privacy
  page links to Microsoft's app-access page. (Dec 2026)
- **Test builds are private draft releases.** GitHub Actions makes the draft, and its zip is copied to an MPC to try
  before it's published. The public test installer at mpccloudsync.com/ti and the `test` pre-release are gone, because
  anyone could install an old test build from them. (Dec 2026)
- **Every release is tested on a real MPC with a written plan.** TESTPLAN.md lists the tests, for both clouds and both
  folder types, and keeps the results for each release. The automated tests use a stand-in for the clouds, which
  missed problems that the real Google Drive showed. (Dec 2026)
- **Tests run on GitHub, then on an MPC, never on a PC.** Cloud Sync runs only on an MPC. A PC has another file system,
  no FUSE and no inotify, so its results don't count, whether a test passes or fails. GitHub goes first, because it
  can't disturb an MPC. It runs every test on each push that changes code (`.github/workflows/test.yml`), and saves the
  test programs for an MPC, so nothing has to be compiled on a PC either. Tests that change the firewall, mount folders
  inside MPC, or pause it run only on GitHub, and aren't in those programs. (Dec 2026)
- **Processor and memory use have limits, and every release is measured on an MPC.** Cloud Sync runs while someone plays,
  and 1.4.6 once used 18% of a core with nothing to do, which no other test noticed. `testplan/usage.sh` measures each
  stage in TESTPLAN.md's section H and fails above its limit. The limits are well above what 1.4.8 used, so they catch a
  change for the worse without failing on chance. GitHub tests only the script, because its computers say nothing about
  an MPC's processor and SD card. Uploads and downloads are limited for each MB/s, because they use more of the
  processor on a faster connection. The first-generation MPC keeps two of its four cores for sound and MIDI, and Cloud
  Sync can't run on those. (Dec 2026)

## Open questions

- **Partial transfers.** Sending only the changed part of a file isn't possible: neither cloud's documentation offers a
  way to change part of a file, and an upload session must send all of it. Splitting files into pieces in the cloud
  would work, but nobody could open them there or on another device. An interrupted transfer already continues where
  it stopped, and a file that's saved without changes, renamed, or moved isn't sent again. Downloads can be partial:
  both clouds accept a Range. A large file could open while the rest of it still downloads. That isn't decided. The
  file would be used before its checksum is known, and a lost connection would fail in the middle of a read instead of
  when the file opens. (Dec 2026)
- **Background work at low priority, for 1.5.** Uploads, checksums, and downloads that nobody waits for run in a second
  program at the lowest priority for the processor and the SD card, so MPC goes first. They also use the card in small
  pieces, because a card can't stop what it has started. There's no speed limit, because that would slow uploads down when
  the MPC has nothing else to do. The service itself remains at normal priority,
  because MPC opens files through it. Up to 12 small jobs in a folder run at once instead of 2. All folders share
  the extra ones equally, so many folders don't add up to more than the MPC and the clouds can take. The plan is in
  [plans/1.5-background-limits.md](plans/1.5-background-limits.md). 1.4.10 has none of this. (Dec 2026)
- **Second-generation MPCs.** The 64-bit build is untested on a device.
