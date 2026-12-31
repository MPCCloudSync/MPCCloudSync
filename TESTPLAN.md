# Release test plan

Run these tests on a real MPC before each release. They use the draft release that GitHub makes, a real OneDrive
account and a real Google Drive account.

The automated tests run on GitHub for every build, and a build that fails them makes no draft. They use a stand-in for
OneDrive and Google Drive, so they can't catch everything. The false conflicts in Google Drive that 1.4.5 fixed were
found only with the real service.

## Rules

- **Test the draft you'll publish.** If anything changes after a test, make a new draft and run the tests that the
  change could affect again. For a change to syncing, that's all of sections B and C, with both clouds.
- **Run each cloud on its own.** A pass with OneDrive says nothing about Google Drive.
- **Record what happened.** Fill in [Results](#results) for each release, including tests you skipped and why.
- **A lost or replaced file stops the release.** So does an extra copy, or a file that shows up twice.
- **Turn each bug you find into an automated test.** Then add the case here if the automated test can't cover it.
- **Publish only when the project's owner says so.**

## Before you start

You need:

- An MPC with MPC 3.11 or later, connected to the internet, with an SD card or USB drive.
- A OneDrive account and a Google Drive account that you can sign in to again. Section E signs you out.
- A computer with the OneDrive app and a web browser.
- A backup of the SD card, and of any folder on it that already syncs.

Then prepare:

1. Save the project that's open on the MPC.
2. Write down the checksums of the files in folders that already sync. You compare them at the end.
3. Create a folder named `Cloud Sync test` on the drive. Put about 12 small files in it, in two or more subfolders. Use
   different contents in each file, so you can tell the versions apart.

Use only the test folder for sections B and C. Never test with your own projects.

### Make a conflict

1. On the folder's screen, tap **Pause**.
2. Change a file on the MPC.
3. Change the same file in the cloud, with different contents:
   - **OneDrive:** Change it on the computer. Wait until the OneDrive app shows that it's uploaded, about 30 seconds. If
     you tap **Resume** too soon, the OneDrive app makes a copy of its own, with the computer's name in it.
   - **Google Drive:** In the browser, open the file's menu and go to **File information** > **Manage versions** >
     **Upload new version**. A new file that you add on the website never reaches the MPC, because Google Drive shows
     Cloud Sync only the files it created.
4. Tap **Resume**.

### Compare the files

After each test in sections B and C, check these:

- Each file is on the MPC once and in the cloud once, with the contents you expect. Compare checksums, not only names.
- The folder's status is **Up to date**.
- No file has "MPC conflict" in its name, unless the test makes a conflict.

## A. Install and open

| Test | Steps | Expected |
| --- | --- | --- |
| A1. Update with the draft | On an MPC that has the previous release, replace Cloud Sync's folder in `Launchers` with the draft's. Tap **Cloud Sync**. | Settings shows the new version. Accounts, folders, and settings remain. Nothing uploads again. |
| A2. Ask before opening | With a project playing, tap **Cloud Sync**. Tap **Go back**. Open it again and wait 30 seconds. | Both times, the MPC carries on with the project open. |
| A3. Open and return | Tap **Continue**. Look at each screen, and then tap the arrow in the upper-left corner of the home screen. | The MPC pauses. When you return, playback carries on where it was. Taps and notes you played while it was paused do nothing. |
| A4. Restart | Turn the MPC off and on. Don't open Cloud Sync. Save a file in a synced folder. | The file uploads. Cloud Sync Folders show their files. |
| A5. Processor use when closed | Run H1. Then send only a touch to the service's `input.sock`, wait 15 seconds, and run H1 again. | It passes both times. |

## B. Cloud Sync Folder

Add `Cloud Sync test` as a Cloud Sync Folder. Run every test with OneDrive, and then with Google Drive.

| Test | Steps | Expected |
| --- | --- | --- |
| B1. First sync | Add the folder. | Every file uploads once. The files open in the same place in the Browser. |
| B2. Quick saves | Save the same file five times within a minute. | One file in the cloud, with the last version. No conflict. |
| B3. Delete right after an upload | Save a file. As soon as it's uploaded, delete it on the MPC. | The file is deleted in the cloud and doesn't come back. No conflict. |
| B4. Change in the cloud | Change a file in the cloud only. Wait about a minute. Open it on the MPC. | The MPC has the new version. No conflict. |
| B5. Conflict | Make a conflict. Open the file on the MPC right after it appears. | The cloud's version has the name and opens right away. The MPC's version is beside it, with "MPC conflict" in its name. Both are in the cloud. The home screen shows **1 conflict to resolve**. |
| B6. Use the MPC's version | Resolve the conflict with **Use the MPC's version**. | The MPC's version has the name, on the MPC and in the cloud. The other one remains, named for the cloud with its date and time. |
| B7. Use the cloud's version | Make another conflict. Choose the cloud's version. | The cloud's version has the name. The other one remains, named `MPC` with its date and time. |
| B8. Resolve all | Make three conflicts. Tap **Resolve all**, and choose one side. | Every file has the version you chose. Every other version remains. No conflicts are left. |
| B9. Renamed in the cloud | Tap **Pause**. Add a new file on the MPC. In the cloud, rename a different file to the new file's name. Tap **Resume**. | The renamed file has the name. The MPC's new file is beside it as a conflict copy. Each file is listed once. |
| B10. Free up and download | Save a file, and tap **Free up space now** right away, before it's uploaded. Tap it again when the status is **Up to date**. Open a file. | The first time, the file you saved stays on the MPC. The second time, it's freed up too. The files remain in the Browser. The file downloads and opens, with the same checksum as before. |
| B11. Offline | Save a file and let it upload. Disconnect the MPC right away. Save the file again, and replace another file by deleting it and copying a new one to the same name. Open a file that's only in the cloud. Look at the home screen, and then connect again. | The status shows **Offline**. Files on the MPC open. The file that's only in the cloud gives an error within a minute. After you connect, both changes upload, no file is missing on the MPC or in the cloud, and no conflict is listed. |
| B12. Moved while offline | Disconnect the MPC. Move two files out of a folder to another one, one of them a file that's only in the cloud. Delete the folder they were in. Connect again. | Both files are in their new folder, on the MPC and in the cloud. The old folder is gone from both. |
| B13. Add again | Tap **Stop syncing**. Change one file on the MPC. Add the folder again, to the same account. | The file you changed is a conflict, with both versions kept. The other files don't upload again and have no extra copies. |
| B14. A file that's still being written | Copy a file of at least 500 MB into the folder. While it copies, save a project in the folder. | The project uploads while the large file is still copying. The large file uploads once, about 10 seconds after it's complete. |
| B15. Deleted while it uploads | Copy a file of at least 100 MB into the folder. When it's partly uploaded, delete it on the MPC. Then save a small file with the same name. | The upload stops within about 15 seconds, and the large file isn't in the cloud. The small file uploads once. |
| B16. Moved right after an upload | Make a folder in the test folder, and save two files in it. As soon as the status is **Up to date**, move both files to another folder, and delete the folder they were in. Do it online, and again with the MPC disconnected before you move them. Connect again. | Both files are in their new folder, on the MPC and in the cloud. The old folder is gone from both. |
| B17. Offline while a large file uploads | Copy a new file of at least 100 MB into the folder. When it's partly uploaded, disconnect the MPC for five minutes, and then connect it again. Do it once more, but restart Cloud Sync while the MPC is disconnected. With OneDrive, also restart Cloud Sync when a file has been uploading for more than 15 minutes. | The upload continues where it stopped, instead of starting over. The file is in the cloud once, with the same checksum. |
| B18. Many changes at once | Copy 300 files of about 60 KB into ten new folders. When they're uploaded, move them all to another folder, rename that folder, and then delete it all. Then tap **Free up space now** on 300 other files, and turn on **Keep all files on the MPC**. | Each step finishes with up to 12 changes at once. The cloud and the MPC have the same files. No conflicts, and nothing under Problems. |
| B19. Changes that depend on each other | Replace a name three times: delete X3, rename X2 to X3, rename X1 to X2, and save a new X1. Move two files out of a folder, delete the folder, make it again, and move one file back. Rename a folder, and make a new one with the old name. Rename another folder, make a new one with the old name, and move the first one into it. | The cloud has the same files and folders as the MPC, with the same content. No conflicts. |
| B20. A deleted folder that's in use in the cloud | Tap **Pause**. Delete a folder on the MPC. In the cloud, add a file to that folder. Tap **Resume**. | The folder and the new file are in the cloud and on the MPC. The other files in the folder are gone. **Recent activity** says why. |
| B21. Saved while a large file is on its way | Copy a file of 500 MB into the folder. When the folder shows **Uploading**, save a project in the folder, make a folder with files in it, and rename and delete files. When everything is uploaded, tap **Free up space now**, turn on **Keep all files on the MPC**, and do the same while the large file downloads. | Each change is in the cloud within about 30 seconds, while the large file is still on its way. |
| B22. Deleted while it downloads | Copy a file of 500 MB and 20 small files into the folder. When they're uploaded, tap **Free up space now**, and turn on **Keep all files on the MPC**. When the large file is partly downloaded, delete it on the MPC, and add a small file in the cloud. | The download stops within a few seconds, and nothing is listed under **Problems**. The new file is on the MPC soon after the next check of the cloud. |
| B23. A project saved again | Save a project with at least 100 samples in the folder. When it's uploaded, change it in MPC, and save it again, twice. | In the cloud, the project file has a version history, and its samples have the dates of the first upload. There's no conflict copy, no second project, and no folder named `.MPC_tmp_backups`. |
| B24. The same change on both sides | Pause the folder. Change two files on the MPC. In the cloud, replace the first one with the same new version, and the second one with a different one. Tap **Resume**. | The first file has no conflict. For the second one, both versions are kept, and it's listed as a conflict. |

## C. Backup Folder

Add `Cloud Sync test` as a Backup Folder. Run every test with OneDrive, and then with Google Drive.

| Test | Steps | Expected |
| --- | --- | --- |
| C1. First backup | Add the folder. | Every file is in the cloud. Nothing on the MPC moves or changes. |
| C2. Delete on the MPC | Delete a file on the MPC. Then turn on **Delete from the cloud too**, and delete another. | The first file remains in the cloud. The second one is deleted there. |
| C3. Add again, no changes | Tap **Stop syncing**. Add the folder again. | Nothing uploads again. There are no extra copies. |
| C4. Add again, one change | Tap **Stop syncing**. Change one file on the MPC. Add the folder again. | The cloud's version remains, with the MPC's version beside it once. |
| C5. Changed in the cloud, then saved | Change a file in the cloud. Save the same file on the MPC three times, and let each save upload. | The cloud's version is never replaced. There's one conflict copy, with the last save. The MPC's file is unchanged by Cloud Sync. |
| C6. A file that's still being written | Copy a file of at least 500 MB into the folder. While it copies, save a project in the folder. Then record a sample for a few minutes and save it there. Watch **Recent activity**. | The project uploads while the large file is still copying. Each file uploads once, about 10 seconds after it's complete. |
| C7. Paused while writing | Start recording a sample to the folder, or start copying a large file to it with MPC's Browser. While it's being written, tap **Cloud Sync** and **Continue**. Leave Cloud Sync open for a minute, and then go back to MPC and let it finish. | While Cloud Sync is open, the file doesn't upload. It uploads once, after it's complete. |
| C8. Deleted while it uploads | Back up a file. Replace it with one of at least 100 MB, and delete it on the MPC when the new one is partly uploaded. Do it with **Delete from the cloud too** off, and then on. | The upload stops within about 15 seconds. With the setting off, the first version is still in the cloud. With it on, the file is gone. |
| C9. Offline while a large file uploads | The same as B17. | The same as B17. |
| C10. Many changes at once | The same as B18 without the downloads, with **Delete from the cloud too** on. | The same as B18. |
| C11. Changes that depend on each other | The same as B19, with **Delete from the cloud too** on. | The same as B19. |
| C12. A deleted folder that's in use in the cloud | The same as B20, with **Delete from the cloud too** on. | The folder and the new file remain in the cloud. The MPC doesn't get them back. |
| C13. Renamed on the MPC | With **Delete from the cloud too** off, rename a folder with 100 files in it, and move one file to another folder. | In a few seconds, the cloud has the new names. Nothing uploads again, and nothing has the old names. |
| C14. Saved while a large file uploads | The same as B21 without the download, with **Delete from the cloud too** on. | The same as B21. |
| C15. A project saved again | The same as B23, once with **Delete from the cloud too** off, and once with it on. | The same as B23. |
| C16. The same change on both sides | Do B24 in the Backup Folder. | The first file has no conflict. For the second one, the MPC's version is next to the one in the cloud, as a conflict copy. |

## D. A folder in the cloud and files that can't sync

| Test | Steps | Expected |
| --- | --- | --- |
| D0. Only what works is offered | With a folder already syncing, tap **+ Add folder** and choose OneDrive. Tap **A folder on the MPC**, look at the drive itself, and then go back and tap **A folder in the cloud** and open *Documents › MPCCloudSync › this MPC*. Then do the same on a drive where nothing syncs, and choose Google Drive for a folder on the MPC. | The folder that syncs is marked **Already synced** in both lists and doesn't open. **Use this folder** can't be tapped for its drive, and the screen says why. A drive where nothing syncs offers only **Backup Folder**. For Google Drive, **Cloud Sync Folder** says that files added from a computer don't come to the MPC. |
| D1. A folder in the cloud, OneDrive only | With accounts for both clouds, tap **+ Add folder**, choose OneDrive, tap **A folder in the cloud**, and choose a folder. Then tap **+ Add folder** and choose Google Drive. | Every file is listed with its size. A file downloads when you open it. Each screen shows only the account you chose. Google Drive offers only **A folder on the MPC**. |
| D2. A name OneDrive doesn't allow | Add a file named `CON.wav` to a folder that syncs with OneDrive. (SD cards usually don't allow `?` in a name.) | The status shows a file that can't sync, with the reason. The file isn't renamed. The other files sync. |

## H. Processor and memory use

Cloud Sync works while you play, so it has to leave the MPC enough processor time and memory. These tests measure both at
each stage with `testplan/usage.sh`, and compare them with a limit. The script counts the service, its low-priority
program, and the screens together. A failed limit means that something changed for the worse, even if everything still
syncs.

Copy `testplan/usage.sh` to the MPC's `/tmp`. For each test, start the stage, and then run the command while it's going
on. The script only reads, prints **Passed** or **Failed**, and takes the number of seconds that you add to the command.
`sh /tmp/usage.sh list` shows the limits. Processor use is in percent of one core. A first-generation MPC has four, and
keeps two of them for sound and MIDI. Cloud Sync can't use those two.

Run one stage at a time, with every other folder **Up to date** and Cloud Sync's screens closed, except in H2. Use the
test folder from section B, and run H3 to H6 with each cloud. The two clouds use different checksums.

| Test | Steps | Command | Limit |
| --- | --- | --- | --- |
| H1. Nothing to do | Close Cloud Sync, and wait until every folder is **Up to date**. | `sh /tmp/usage.sh idle 60` | 2%, 64 MB |
| H2. Screens open | Open Cloud Sync, and leave the home screen open. | `sh /tmp/usage.sh screens 20` | 30%, 128 MB |
| H3. Writing | Copy a file of 500 MB into the Cloud Sync Folder. | `sh /tmp/usage.sh write 20` | 30%, 64 MB |
| H4. Checksum | About 10 seconds after H3's file is complete, Cloud Sync reads it before it uploads. Measure then. | `sh /tmp/usage.sh checksum 8` | 60%, 64 MB |
| H5. Uploading | Wait until the folder shows **Uploading**. | `sh /tmp/usage.sh upload 25` | 40% for each MB/s sent, 64 MB |
| H6. Downloading | After the upload, tap **Free up space now**, and then open the file on the MPC. | `sh /tmp/usage.sh download 20` | 40% for each MB/s received, 64 MB |
| H7. Adding a folder | Put 3,000 small files in a new folder, and add it as a Backup Folder. Measure from the moment you tap **Start**. Then tap **Stop syncing** while files still upload. A minute later, `.mpccloudsync/roots` on the drive has no folder for it. | `sh /tmp/usage.sh add 20` | 60%, 64 MB |

Record the numbers in the results, not only **Passed**, so you can compare releases.

## I. Playing and loading while Cloud Sync works

These tests show what MPC itself notices. The `mpc-tests` file of a **Tests** run on GitHub has the program `playback`
(`testplan/playback`). Copy it to the MPC's `/tmp`. Also put a file of 256 MB with random contents on the SD card, outside
every synced folder, for it to read.

Open a project that keeps the MPC busy, such as one with several plug-ins. Turn on **Loop**, and play it during all the
tests. Don't use screen sharing or open Cloud Sync meanwhile. Use the same project and files to compare two versions.

| Test | Steps | Command | Expected |
| --- | --- | --- | --- |
| I1. Nothing to do | Wait until every folder is **Up to date**. | `/tmp/playback -seconds 30 -card FILE` | These are the numbers to compare with. |
| I2. Checksum | Copy a file of 500 MB into a synced folder. Measure from about 10 seconds after it's complete. | The same | No dropouts. The usual waits for the processor and the card are no more than 1 ms and 5 ms longer than in I1. |
| I3. Uploading | Measure when the folder shows **Uploading**. | The same | The same |
| I4. Downloading in the background | Tap **Free up space now**, and then turn on **Keep all files on the MPC**. | The same | No dropouts. The usual wait for the card is no more than 5 ms longer than in I1. |
| I5. Loading a project | During I1, I2, and I3, read the folder of a project of at least 200 MB. | `/tmp/playback -load FOLDER` | It takes at most 15% longer in I2 and I3 than in I1. |
| I6. Opened while it downloads | Do I4 again with a file of at least 100 MB, and open it on the MPC when it's partly downloaded. | None | It opens as soon as it's downloaded, and the download gets faster if the MPC is busy. |
| I7. Many small files | Copy 300 files of about 60 KB into a folder for each cloud, at the same time. Measure about 6 seconds later, and then read the project's folder as in I5. | The commands of I1 and I5 | No dropouts. Both folders make progress. The slowest 1% of the waits for the card is under 25 ms. Reading the project's folder takes at most 15% longer than in I1. |
| I8. Many deletes | Delete the 300 files of I7 for each cloud, at the same time. Measure right away, and then read the project's folder as in I5. | The commands of I1 and I5 | The same as I7 |
| I9. Many small downloads | Free up space for 700 files of about 60 KB, and then turn on **Keep all files on the MPC**. Measure while they download, and then read the project's folder as in I5. | The commands of I1 and I5 | No dropouts. Reading the project's folder takes at most 15% longer than in I1. The slowest 1% of the waits for the card can be up to 100 ms. |

## E. Uninstall and restore

Run these last. They delete Cloud Sync's sign-ins, so you have to sign in and add your folders again. Don't run them on
an MPC that someone else set up unless they agree.

| Test | Steps | Expected |
| --- | --- | --- |
| E1. Uninstall | Go to **Settings** and tap **Uninstall Cloud Sync**. Leave cloud-only files in the cloud. | Every file that was on the MPC is in its folder, unchanged. Each Cloud Sync Folder with cloud-only files has a list of them. Nothing is deleted from the cloud. Cloud Sync, its folder in `Launchers`, and `.mpccloudsync` on the drive are gone. The check-in sheet has one new row with this MPC's install number and version 0. |
| E1b. Changes that haven't synced | Before E1, disconnect the MPC from the network. Save a project and delete a file in a Cloud Sync Folder. Go to **Settings** > **Uninstall Cloud Sync** and tap **Uninstall**. Connect the network again, and tap **Finish syncing**. | Both changes are listed, each with why it's waiting. After the network is back, the list empties, and Cloud Sync doesn't uninstall until you tap **Uninstall** and confirm. The cloud has the project, and the deleted file is gone there. |
| E2. Install on a clean MPC | Copy the draft's folder to `Launchers` on the drive. Tap **Cloud Sync**. Sign in to one account, tap **+ Add another account**, and sign in to the other. Add the folders again. | Cloud Sync installs and opens. After each sign-in, **Add a folder** opens. After Google Drive, it offers only **A folder on the MPC**. Files that didn't change aren't uploaded again. |
| E3. Restore command | Run the file `u` from the build's `website-files` artifact on the MPC. | Before anything changes, it shows how many files each folder has, and their size, and both are right. Nothing in the cloud changes, even if a change was waiting. Every file is back in its folder, unchanged. Cloud Sync, its sign-ins and *Where your files are.txt* are gone. The MPC software keeps running. |

Afterward, install Cloud Sync again if the MPC is one you use.

## F. Before you publish

- CHANGELOG.md has the version, and says what changed for the person using it.
- The message in `packaging/latest.json.in` describes this version. **Update now** shows it on every MPC.
- The manual matches the screens, and what it says about tests under Before you install is true.
- The draft's zip has the same SHA-256 checksum as the one you tested.

## G. After you publish

| Test | Steps | Expected |
| --- | --- | --- |
| G1. Public download | On mpccloudsync.com, go to **Install** and tap the download button. | The zip downloads right away, without a page on GitHub. Its checksum matches the draft you tested, and the one in `latest.json` on the website. |
| G2. Website | Open mpccloudsync.com/i, /u and /latest.json. | They match the files in `docs/`, with the new version. |
| G3. Update now | On an MPC with the previous release, go to **Settings** and tap **Check now**, and then **Update now**. | The new version installs. Accounts, folders, and settings remain. |
| G4. Install command | On the MPC, enter `wget -qO- mpccloudsync.com/i \| sh`. | It finishes without an error. Accounts, folders, and settings remain. |

## Clean up

1. On the MPC, tap **Stop syncing** for the test folder, and delete the folder from the drive.
2. Delete `Cloud Sync test` in OneDrive and in Google Drive.
3. Compare the checksums you wrote down with the files in your own folders. They have to be the same.

## Results

Add a table for each release, newest first. For each test, enter **Passed**, **Failed** or **Not run**. If a test ran on an
earlier draft, say so. Don't include addresses, account names, serial numbers or passwords.

### 1.5.2, December 31, 2026

First-generation MPC One, MPC 3.11.0. Everything here, except G, ran on the draft release. All automated tests passed on GitHub.
With the fixes switched off, four of the new ones failed, as they should. On the MPC, all 153 tests of the changed parts
and the clouds passed.

Only the fixes and what they could affect were tested again, in a Cloud Sync Folder and a Backup Folder in each cloud. No
file was lost, there were no dropouts, and MPC kept running.

| Test | OneDrive | Google Drive |
| --- | --- | --- |
| The cloud's answers get lost while 20 files upload, and some files are saved again meanwhile, Cloud Sync Folder | Passed, four times. No conflict. | Passed, in the same way |
| The same, Backup Folder | Passed, twice | Passed, twice |
| B24 and C16. The same change on both sides | Passed. The identical file had no conflict, and both versions of the other one were kept. | Passed, in the same way |
| H7, only stopping during an upload | Passed, with 212 files left to upload. No list remained 40 seconds later, and every file was on the MPC. | Passed, in the same way, with 305 files left |

| Test | Result |
| --- | --- |
| A1. Update with the draft | Passed, over 1.5.1, with the draft's `launch.sh` instead of a tap |
| The text while offline | Passed. Two seconds after the network port went off, a file that was uploading said "Waiting for the network." |
| The text for one file that can't sync | Checked only by an automated test |
| E1. Uninstall | Not run. That it removes old lists is checked by an automated test. |
| G1. Public download | Passed. The checksum matches. |
| G2. Website | Passed |
| G3. Update now | Not run, because the MPC already had 1.5.2 |
| G4. Install command | Passed, over the installed 1.5.2. MPC kept running. |

For the waits for the card, 300 small files and one of 100 MB downloaded in the background in each cloud at once.
1.5.1 ran the same test an hour before, with the same files. With nothing to do, the waits were 6.2 ms usually, and 6.6 ms in the
slowest 1%.

| Waits for the card, usually and in the slowest 1% | 1.5.1 | 1.5.2 |
| --- | --- | --- |
| Small and large files | 31.9 and 111 ms | 11.1 and 29 ms |
| Small and large files, 10 seconds later | 29.2 and 70 ms | 11.7 and 70 ms |
| Only the large files | 12.6 and 46 ms | 11.9 and 66 ms |
| Until the small files were done | 45 s | 26 s |

The usual wait with small files is a third of what it was, and is now about at the limit in I4 (11.2 ms).
**The slowest 1% didn't clearly improve**, and with only large files there's no clear difference. The rest of section I wasn't run.

### 1.5.1, December 30, 2026

First-generation MPC One, MPC 3.11.0. Everything here ran on the draft release. Only text changed since 1.5.0. All automated tests passed
on GitHub, and 214 on the MPC. One of those, `TestRandomChanges`, failed once while it removed its own temporary folder,
and passed 15 times after that.

Sections A to D, H, and I ran in four test folders: a Cloud Sync Folder and a Backup Folder in each cloud. No file was
lost, and there were no dropouts. Three things need work. They are also in 1.5.0, because the code for syncing is the
same:

- **A conflict with two identical versions.** After B11 on OneDrive, a file that was changed only on the MPC was listed as
  a conflict. Both versions had the same checksum. When Cloud Sync's own upload comes back in the cloud's list of changes
  before the upload is confirmed, the MPC's file isn't compared with it. That's how the code reads; no automated test
  shows it yet. It happened once in four runs.
- **The waits for the card in I4, I7, I8, and I9** were over the limit, as the last table shows.
- **A leftover list.** After **Stop syncing** during the upload in H7, the folder's list of files remained in
  `.mpccloudsync` on the card, 660 KB. It does nothing there. The cause isn't known yet. **Uninstall** doesn't remove such a list
  either.

There's also a small mistake in the text: for a single file, Problems says "to stop syncing them."

| Test | OneDrive | Google Drive |
| --- | --- | --- |
| B1 to B4 | Passed | Passed |
| B5. Conflict | Passed, with seven conflicts | Passed, with seven conflicts |
| B6 and B7. Use the MPC's or the cloud's version | Passed | Passed |
| B8. Resolve all | Passed, with 10 conflicts in both folders and the MPC's versions | The same |
| B9 and B10 | Passed | Passed |
| B11. Offline | Both changes uploaded and no file was missing, but there was one false conflict. It passed without internet. | Passed |
| B12. Moved while offline | Passed | Passed |
| B13 and B14 | Passed | Passed |
| B15. Deleted while it uploads | Passed. It stopped after 8 seconds. | Passed, in the same way |
| B16. Moved right after an upload | Passed, online and twice offline | Passed, in the same way |
| B17. Offline while a large file uploads | Passed, for 5 minutes, and for 11 minutes with a restart of Cloud Sync 17 minutes into the upload | Passed, in the same way |
| B18. Many changes at once | Passed, with 300 files | Passed, with 300 files |
| B19 and B20 | Passed | Passed |
| B21. Saved while a large file is on its way | Passed, during an upload and a download | Passed, in the same way |
| B22. Deleted while it downloads | Passed. It stopped within 3 seconds. | Passed, in the same way |
| B23. A project saved again | Passed, with a save in MPC and with a script that does what MPC does | Passed, with the script |
| C1 to C5 | Passed | Passed |
| C6. A file that's still being written | Passed, without recording in MPC | Passed, in the same way |
| C7. Paused while writing | Passed, with a file from a script | Passed, in the same way |
| C8. Deleted while it uploads | Passed, with the switch off and on. It stopped after 8 and 6 seconds. | Passed, in the same way |
| C9. Offline while a large file uploads | Passed, for 5 minutes, and for 11 minutes with a restart of Cloud Sync 17 minutes into the upload | Passed, in the same way |
| C10. Many changes at once | Passed, with 300 files | Passed, with 300 files |
| C11 to C13 | Passed | Passed |
| C14. Saved while a large file uploads | Passed, after 3 to 17 seconds | Passed, in the same way |
| C15. A project saved again | Passed, with the script, and the switch off and on | Passed, in the same way, and with a save in MPC while the switch was off |

B11, B12, and B16 ran with the network port off, and with the network on but no internet. In B12, one of the two files was
only in the cloud.

| Test | Result |
| --- | --- |
| A1. Update with the draft | Passed. Installed with the draft's `launch.sh` instead of a tap. Accounts, the folder, and settings remained. |
| The new text on the MPC | Passed on every screen that the tests opened. The error texts were checked only in the pictures from GitHub. |
| A2. Ask before opening | Passed, with a project playing and a script that does what the tile does, and once with the tile itself |
| A3. Open and return | Passed, in the same way |
| A4. Restart | Passed, with a restart instead of the power switch. Cloud Sync started by itself, all 18 files in a Cloud Sync Folder and a Backup Folder were the same, and a new file in each uploaded without opening it. |
| A5. Processor use when closed | Passed, 0.3% and 0.2% |
| D0. Only what works is offered | Passed, except for a drive where nothing syncs, because the MPC had only one drive |
| D1. A folder in the cloud, OneDrive only | Passed, with four files and 9.7 MB. Every checksum matched. |
| D2. A name OneDrive doesn't allow | Passed |
| E1. Uninstall | Passed, in 5 seconds. Every file on the MPC was the same, no file was missing from either cloud, the six cloud-only files were listed in the folder, and the check-in with version 0 arrived and was counted. An old list from another folder remained in `.mpccloudsync`. |
| E1b. Changes that haven't synced | Passed, with a new file and a deleted one. For the first seconds offline, the new file said "Uploading now." instead of why it's waiting. |
| E2. Install on a clean MPC | Passed. The tile from the card installed Cloud Sync in 3 seconds, and it opened on **Choose a drive for cloud files**. Both accounts signed in, and **Add a folder** opened after each sign-in. For Google Drive, **Add a folder** offered only **A folder on the MPC**. The two test folders and a folder from OneDrive were added again, and nothing was uploaded again: files kept their IDs in OneDrive and their times in Google Drive, with no second copies. The files on the MPC kept their checksums. The 6 files only in the cloud were back in the folder, and one of them opened with the right checksum. |
| E3. Restore command | Not run |
| F. Before you publish | Not run |
| G1. Public download | Passed on December 31. The checksum matches. |
| G2. Website | Passed on December 31 |
| G3. Update now | Not run, because the MPC already had 1.5.1 |
| G4. Install command | Passed on December 31, over the installed 1.5.1. MPC kept running. |

| 300 files, in both folders of each cloud at once | Upload | Move to another folder | Rename the folder | Delete |
| --- | --- | --- | --- | --- |
| OneDrive | 55 s | 34 s | 5 to 6 s | 15 to 17 s |
| Google Drive | 78 to 80 s | 41 to 42 s | Not measured | 27 to 31 s |

| Processor and memory use | Result |
| --- | --- |
| H1. Nothing to do | 0.3%, 47 MB |
| H2. Screens open | 8.3%, 90 MB |
| H3. Writing | 7.2%, 36 MB |
| H4. Checksum | 15.1%, 28 MB |
| H5. Uploading | 32.8% at 1.9 MB/s, 34 MB, with both clouds at once |
| H6. Downloading | 73% at 4.1 MB/s, which is 18% for each MB/s, 46 MB, with both clouds at once |
| H7. Adding a folder | 25.7%, 40 MB, with 3,000 files as a Backup Folder on OneDrive. About 1,100 of them were in the cloud after 90 seconds. |

| While a project played in a loop | Dropouts | Waiting for the card, usually and in the slowest 1% | Loading a project | Result |
| --- | --- | --- | --- | --- |
| I1. Nothing to do | 0 | 6.2 and 7.6 ms | 18.2 s | |
| I2. Checksum | 0 | 9.7 and 38 ms | 18.7 s | Passed |
| I3. Uploading | 0 | 6.3 and 8.5 ms | 18.5 s | Passed |
| I4. Downloading in the background, two runs | 0 | 19.9 and 76 ms, 18.8 and 73 ms | 21.8 and 21.4 s | **Over the limit** of about 11 ms for the usual wait |
| I7. Many small files, two runs | 0 | 6.4 and 34 ms, 6.4 and 22 ms | 19.6 and 20.2 s | **Over the limit** of 25 ms once |
| I8. Many deletes, two runs | 0 | 6.3 and 29 ms, 6.3 and 28 ms | 18.6 and 18.6 s | **Over the limit** of 25 ms |
| I9. Many small downloads, OneDrive | 0 | 17 and 77 ms | 20.4 s | Passed |
| I9. Many small downloads, Google Drive | 0 | 20 and 115 ms | 20.9 s | **Over the limit** of 100 ms |

- I5 and I6 passed.
- Part of these waits comes from the card. When another program wrote 3 MB/s and Cloud Sync had nothing to do, the slowest
  1% took 58 and 60 ms. The usual wait was only 6.6 ms, so the card alone doesn't explain I4.
- On 1.5.0, I4 had 9.8 and 44 ms with the same code for syncing. Why it's longer now isn't known.

### 1.5.0, December 29, 2026

First-generation MPC One, MPC 3.11.0. Everything here ran on draft releases, on December 28 and 29.
All automated tests passed on GitHub, and the ones for syncing, both clouds, and low priority passed on the MPC.

A project with six plug-in tracks played in a loop during all the measurements. Both test folders worked at the same time.
**1.4.10** is the public release, measured on the same day with the same files. **First draft** has low priority only.
**1.5.0** also uses the SD card in small pieces.

| Loading a project, 201 MB in 121 files | 1.4.10 | First draft | 1.5.0 |
| --- | --- | --- | --- |
| Nothing to do | 18.2 s | 18.2 s | 18.3 s |
| During checksums | 47 and 62 s | 20.1 s | 18.6 s |
| During uploads | 18.5 s | 18.3 s | 18.3 s |
| During background downloads | 22.3 s | 22.8 s | 19.5 s |

| Waiting for the SD card, usually and in the slowest 1% | 1.4.10 | First draft | 1.5.0 |
| --- | --- | --- | --- |
| Nothing to do | 6.2 and 7.9 ms | 6.2 and 7.6 ms | 6.2 and 7.5 ms |
| Checksums | 27 and 38 ms | 24 and 37 ms | 9.6 and 18 ms |
| Uploads | 6.2 and 7.6 ms | 6.2 and 7.7 ms | 6.2 and 7.6 ms |
| Background downloads | 22 to 28 and 62 ms | 19 and 51 ms | 8.2 and 28 ms |

| Waiting for the processor, slowest 1% | 1.4.10 | First draft | 1.5.0 |
| --- | --- | --- | --- |
| Nothing to do | 1.1 ms | 1.1 ms | 1.1 ms |
| Checksums | 1.8 ms | 1.2 ms | 1.1 ms |
| Uploads | 2.9 ms | 1.7 ms | 1.9 ms |
| Background downloads | 3.7 ms | 1.3 ms | 2.1 ms |

- **There were no dropouts in any version.** So 1.4.10 didn't interrupt the sound with this project either. The emptiest
  that the sound buffer got was 9% on 1.4.10 and 12% on 1.5.0, once each. That varies from run to run.
- Uploads ran at the same speed, about 2.5 MB/s for both folders together. Background downloads ran at 3 to 4.5 MB/s in
  all versions.
- Memory was 22 to 32 MB for both programs together, and 23 to 26 MB for the one program of 1.4.10.
- While a program copies large files to the card, the wait for the card is about 40 ms in all versions. That's the copy
  itself, not Cloud Sync.
- Opening a file 6 seconds into its background download raised the program to normal priority, and it went back afterward.
  It took 44 s for 120 MB from OneDrive and 35 s from Google Drive. Without the background download, it took 46 and 39 s.

| Test | OneDrive | Google Drive |
| --- | --- | --- |
| B2. Quick saves | Passed | Passed |
| B10. Free up and download | Passed | Passed |
| B15. Deleted while it uploads | Passed. It stopped after 7 seconds. | Passed |
| B17. Offline while a large file uploads | Passed, for 100 seconds only | Passed, in the same way |
| 60 small files, a delete, and a move | Passed | Passed |
| I1 to I6 | Passed | Passed, with both folders at once |
| H1. Nothing to do | 0.1%, 36 MB, with both accounts and both programs | The same measurement |

In B17, the MPC sent 141 MB for 120 MB of files. Afterward, all files were freed up and downloaded again, and their
checksums matched.

The measurements found that the low-priority program also had the synced folders' connections to Linux open. If the service
had crashed during a transfer, a folder could have stopped responding until the transfer ended. The draft was built again
with a fix, and only the automated tests and a short upload and download ran on that one.

**More small files at once.** Later that day, the draft was built again. Up to 12 small files in a folder now upload at
once instead of 2, and Cloud Sync's list of files is saved in small pieces. All automated tests passed on GitHub, and 118
of them on the MPC. The same project played in a loop.

| Files of 60 KB, one cloud at a time | OneDrive | Google Drive |
| --- | --- | --- |
| 60 files, 2 at once | 30 s | 42 to 45 s |
| 60 files, 4 at once | 15 to 17 s | 22 to 23 s |
| 60 files, 6 at once | 10 to 14 s | 14 to 19 s |
| 60 files, 8 at once | 9 s | 12 to 16 s |
| 60 files, 12 at once | 7 s | 9 s |
| 300 files, 6 at once | 47 s | 68 s |
| 300 files, 12 at once | 22 s | 52 s |

| I7, with 300 files for each cloud | Nothing to do | 4 at once in all | 14 at once | 14 at once, list in small pieces |
| --- | --- | --- | --- | --- |
| Dropouts | 0 | 0 | 0 | 0 |
| Waiting for the card, slowest 1% | 7.4 ms | 68 ms | 51 ms | 17 ms |
| Waiting for the processor, slowest 1% | 1.3 ms | 1.8 ms | 2.4 ms | 2.4 ms |
| Loading a project | 18.3 s | 20.5 s | 19.8 s | 20.4 and 20.9 s |
| Cloud Sync's processor use | 0.2% | 17% | 47% | 47% |

- Memory was 31 to 38 MB with every limit.
- 2,582 files arrived in each cloud, and none was listed under Problems.
- Loading takes about 12% longer during small uploads, with the old limit too.
- Quick saves, a delete, a move, and a file deleted while it uploads passed again in both clouds.

**Every change several at once.** The draft was built again, with deletes, moves, new folders, and background downloads
through the same code as uploads, for both folder types. All automated tests passed on GitHub, and 137 on the MPC.

| 120 files of 60 KB | Upload | Move to another folder | Rename the folder | Delete |
| --- | --- | --- | --- | --- |
| OneDrive, Cloud Sync Folder | 24.1 s | 8.3 s | 3.0 s | 6.2 s |
| OneDrive, Backup Folder | 21.0 s | 8.4 s | At once | 6.9 s |
| Google Drive, Cloud Sync Folder | 24.1 s | 12.5 s | 3.0 s | 10.4 s |
| Google Drive, Backup Folder | 26.4 s | 13.8 s | At once | 12.2 s |
| OneDrive, Backup Folder, 60 files on the draft before | 18.4 s | 21.2 s | 19.3 s | 14.5 s |
| Google Drive, Backup Folder, 60 files on the draft before | 19.4 s | 49.7 s | 20.3 s | Not measured |

Uploads include the 10 seconds that Cloud Sync waits after a file is closed.

| While the project played | Dropouts | Waiting for the card, slowest 1% | Waiting for the processor, slowest 1% | Cloud Sync's processor use |
| --- | --- | --- | --- | --- |
| Small uploads in all four folders | 0 | 15 ms | 2.8 ms | 61% of one core |
| Moves in all four folders | 0 | 14 ms | 2.1 ms | 18% |
| Deletes in all four folders | 0 | 12 ms | 2.1 ms | 13% |
| 12 small downloads at once | 0 | 70 to 82 ms | 1.9 to 2.6 ms | 64% |

- Loading a project took 19.4 s with nothing to do, and 34.9 s during small downloads. Their files are now finished on the
  card one after the other, at the lowest priority. That brought it down to 20.1 s.
- The long waits for the card during small downloads remain, and their cause isn't known yet. Writing in whole pieces
  didn't shorten them. Version 1.4.10 had 62 ms, with large files.
- Memory was 31 to 39 MB. With nothing to do, Cloud Sync used 0.3% of one core.

| Test | OneDrive | Google Drive |
| --- | --- | --- |
| B18 and C10. Many changes at once | Passed, with 120 files, and with 300 in a Cloud Sync Folder | The same |
| B19 and C11. Changes that depend on each other | Passed. Every checksum in the cloud matched. | Passed. The names in the cloud were compared. |
| B20 and C12. A deleted folder that's in use in the cloud | Passed | Passed, after a fix. It was kept, but listed as an error. |
| C13. Renamed on the MPC | Passed | Passed |
| I8 and I9 | Passed | I8 passed. I9 ran only on OneDrive. |

The tests of this part ran on several builds of the same day. On the last one, only the automated tests, the folder in
use on Google Drive, I9, and H1 ran.

**The whole plan.** That evening and night, sections A to D, H, and I ran in all four test folders: a Cloud Sync Folder and
a Backup Folder in each cloud. They found five problems, which are also in 1.4.10. Each one was fixed, the draft was
built again, and the tests that the fix concerns ran again. The end of this part says what ran on the last builds.

- A save waited until a large file in the same folder was uploaded or downloaded. It now goes next to it, and is in the
  cloud after 12 to 18 seconds.
- After a restart, a OneDrive upload that had begun more than 15 minutes before was forgotten. It started over, and
  the name could remain taken for longer than an hour. It now continues where it stopped.
- A file that was deleted while it downloaded in the background downloaded to the end, and a part of it remained on the
  card. The download now stops within 2 seconds, and nothing remains.
- MPC moves a project out of the way while it saves a new version. In a Backup Folder with **Delete from the cloud
  too** off, a save that took more than 2 seconds became a conflict copy. In a Cloud Sync Folder, the project was deleted
  and uploaded as a new file. A save is now a new version of the same file, in both folder types.
- When someone opened Cloud Sync during a large upload, the home screen counted from 0%. It now shows how much is
  uploaded, as **Recent activity** does.

In OneDrive, every file's checksum was compared with the MPC's. In Google Drive, Cloud Sync's own comparison of the
checksums after each upload counts.

| Test | OneDrive | Google Drive |
| --- | --- | --- |
| B1. First sync | Passed | Passed |
| B2. Quick saves | Passed | Passed |
| B3. Delete right after an upload | Passed | Passed |
| B4. Change in the cloud | Passed | Passed |
| B5. Conflict | Passed, with six conflicts | Passed, with six conflicts |
| B6. Use the MPC's version | Passed | Passed |
| B7. Use the cloud's version | Passed | Passed |
| B8. Resolve all | Passed, with the MPC's versions | Passed, with the cloud's versions |
| B9. Renamed in the cloud | Passed | Passed |
| B10. Free up and download | Passed | Passed |
| B11. Offline | Passed | Passed |
| B12. Moved while offline | Passed | Passed |
| B13. Add again | Passed | Passed |
| B14. A file that's still being written | Passed | Passed |
| B15. Deleted while it uploads | Passed. It stopped after 13 seconds. | Passed, in the same way |
| B16. Moved right after an upload | Passed, four times online and once offline | Passed, in the same way |
| B17. Offline while a large file uploads | Passed, for five minutes, and with a restart while offline. After a fix, also with a restart 22 minutes into the upload. | Passed, for five minutes, and with a restart while offline |
| B18. Many changes at once | Passed, with 120 files | Passed, with 120 files |
| B19. Changes that depend on each other | Passed | Passed |
| B20. A deleted folder that's in use in the cloud | Passed, earlier that day | Passed, earlier that day |
| B21. Saved while a large file is on its way | Passed, after a fix | Passed, after a fix |
| B22. Deleted while it downloads | Passed, after a fix | Passed, after a fix |
| B23. A project saved again | Passed, after a fix, with a script that does what MPC does | Passed, after a fix, with two saves in MPC |
| C1. First backup | Passed | Passed |
| C2. Delete on the MPC | Passed | Passed |
| C3. Add again, no changes | Passed | Passed |
| C4. Add again, one change | Passed | Passed |
| C5. Changed in the cloud, then saved | Passed | Passed |
| C6. A file that's still being written | Passed, without recording in MPC | Passed, in the same way |
| C7. Paused while writing | Passed, with a file from a script | Passed, in the same way |
| C8. Deleted while it uploads | Passed, with the switch off and on. It stopped after 13 and 12 seconds. | Passed, in the same way |
| C9. Offline while a large file uploads | Passed, like B17, without the last part | Passed, like B17 |
| C10. Many changes at once | Passed, with 120 files | Passed, with 120 files |
| C11. Changes that depend on each other | Passed | Passed |
| C12. A deleted folder that's in use in the cloud | Passed, earlier that day | Passed, earlier that day |
| C13. Renamed on the MPC | Passed | Passed |
| C14. Saved while a large file uploads | Passed, after a fix | Passed, after a fix |
| C15. A project saved again | Passed, after a fix, with a save in MPC and with the script | Passed, after a fix, with the script |

In B17 and C9, one 110 MB file in each of the four folders went through both outages at the same time, and every upload
kept its address. B11 and B12 ran with the network port off, and with the network on but no internet. In B12, one of the two
files was only in the cloud. B23 and C15 used a project of 200 MB with 105 samples. All 107 files and folders in the cloud
remained the same ones, and only the project file got a new version.

| Test | Result |
| --- | --- |
| A1. Update with the draft | Passed. The draft was installed over an earlier build of the same day, over the network. |
| A2. Ask before opening | Passed, with a project playing. Cloud Sync was opened by a script that does what the tile does. The question closed by itself after 34 seconds. |
| A3. Open and return | Passed, in the same way, with **Settings**, **Recent activity**, a folder, and **Which account?**. The project was playing again afterward. |
| A4. Restart | Passed on the last build, on December 29, with a restart instead of the power switch, and a Cloud Sync Folder on OneDrive. |
| A5. Processor use when closed | Passed, 0.2% both times |
| D0. Only what works is offered | Passed, except for a drive where nothing syncs, because the MPC had only one drive |
| D1. A folder in the cloud, OneDrive only | Passed, with four files and 30.6 MB. Every checksum matched. |
| D2. A name OneDrive doesn't allow | Passed |
| E1 to E3 | Not run. They remove Cloud Sync from an MPC that's in use. |

| Processor and memory use | Result |
| --- | --- |
| H1. Nothing to do | 0.2%, 37 MB |
| H2. Screens open | 7.5%, 72 MB |
| H3. Writing | 6.9%, 60 MB, with all four folders at once |
| H4. Checksum | 15.5%, 50 MB, with all four folders at once |
| H5. Uploading | 14.2% at 0.8 MB/s, 38 MB, with both clouds at once |
| H6. Downloading | 56.5% at 3.0 MB/s, which is 19% for each MB/s, 30 MB, with both clouds at once |
| H7. Adding a folder | 50%, 48 MB, with 3,000 files as a Backup Folder on OneDrive. About 1,000 of them were in the cloud after 90 seconds. |

| While a project played in a loop | Dropouts | Waiting for the card, usually and in the slowest 1% | Loading a project |
| --- | --- | --- | --- |
| I1. Nothing to do | 0 | 6.2 and 7.4 ms | 18.2 s |
| I2. Checksum | 0 | 9.6 and 27 ms | 18.8 s |
| I3. Uploading | 0 | 6.3 and 10 ms | 18.7 s |
| I4. Downloading in the background, one large file for each folder | 0 | 9.8 and 44 ms | 19.6 s |
| I4, with four large files at once | 0 | 11.3 and 55 ms | 21.4 s |
| I7. Many small files | 0 | 6.4 and 12 ms | 19.7 s |
| I8. Many deletes | 0 | 6.3 and 14 ms | 18.5 s |
| I9. Many small downloads, Google Drive | 0 | 18 and 80 ms | 20.3 s |

- I1 to I9 passed. With four large downloads at once, which is more than I4 asks for, the wait for
  the card was 5.1 ms longer than in I1, just over the limit of 5 ms.
- In one of the measurements for I3, the wait for the card was 70 ms. That didn't happen again, even with the same
  files, and its cause isn't known.

**What ran on the last builds.** The last build differs from the one before it only in the percentage on the home screen.
On the last build, all automated tests passed on GitHub, and the percentage was checked on the MPC. On the one before it:

- 135 automated tests passed on the MPC. One of them, `TestFlush`, failed at first, because the tests were started at the
  lowest priority for the card, and it expects the usual one. It passed when it was started in the usual way.
- B14 and C6 on OneDrive, B23, C15, A5, H1, and H7 ran.

A4 ran on the last build the next morning. Cloud Sync started by itself, and MPC showed all 242 files in the folder. A file
saved right before the restart and one saved after it were both uploaded, without opening Cloud Sync. Their checksums
matched.

The other tests ran on one of the four builds before those. Not run: E1 to E3, a recording in MPC in C6, and I9 on
OneDrive that evening. It passed on an earlier build of the same day.

**After publishing**, on December 29:

| Test | Result |
| --- | --- |
| G1. Public download | Passed |
| G2. Website | Passed |
| G3. Update now | Not run. The MPC already had 1.5.0. |
| G4. Install command | Passed, over the installed 1.5.0. MPC kept running. |

### 1.4.10, December 26, 2026

First-generation MPC One, MPC 3.11.0. Everything here ran on the draft release. The automated tests for both clouds
and for syncing passed on the same MPC before the draft was installed.

| Test | OneDrive | Google Drive |
| --- | --- | --- |
| B1. First sync | Passed | Passed |
| B2. Quick saves | Passed | Passed |
| B3. Delete right after an upload | Passed | Passed |
| B4. Change in the cloud | Passed | Passed |
| B5. Conflict | Passed, with six conflicts | Passed, with six conflicts |
| B6. Use the MPC's version | Passed | Passed |
| B7. Use the cloud's version | Passed | Passed |
| B8. Resolve all | Passed | Passed |
| B9. Renamed in the cloud | Passed | Passed |
| B10. Free up and download | Passed | Passed |
| B11. Offline | Passed | Passed |
| B12. Moved while offline | Passed | Passed |
| B13. Add again | Passed | Passed |
| B14. A file that's still being written | Passed. See below. | Passed, in the same way |
| B15. Deleted while it uploads | Passed | Passed |
| B16. Moved right after an upload | Passed, four times online and once offline | Passed, in the same way |
| B17. Offline while a large file uploads | Passed, for five minutes and with Cloud Sync restarted while offline | Passed, in the same way |
| C1. First backup | Passed | Passed |
| C2. Delete on the MPC | Passed | Passed |
| C3. Add again, no changes | Passed | Passed |
| C4. Add again, one change | Passed | Passed |
| C5. Changed in the cloud, then saved | Passed | Passed |
| C6. A file that's still being written | Passed, without recording in MPC | Passed, in the same way |
| C7. Paused while writing | Passed, with a file from a script | Passed, in the same way |
| C8. Deleted while it uploads | Passed, with the switch off and on | Passed, with the switch off and on |
| C9. Offline while a large file uploads, five minutes | Passed. **Failed** on 1.4.9, which started over after about three minutes. | Passed, also on 1.4.9 |
| C9. The same, with Cloud Sync restarted while offline | Passed. **Failed** on 1.4.9 after about 35 seconds. | Passed, also on 1.4.9 |

In B14, a mistake in a test script very probably used up the MPC's memory, and the MPC restarted. The two 500 MB files
were on the MPC but hadn't uploaded yet. They uploaded after the restart, and the OneDrive copy had the same checksum.

In C9, both files kept their upload addresses. The MPC sent 216 MB for 200 MB of files after the restart, and 130 MB
for 120 MB after the five minutes. In B17, one 300 MB file in each folder went through both outages, and the checksums
matched. On 1.4.9, OneDrive then held both files' names, and the files still hadn't uploaded when the tests ended. An
outage of 100 seconds is short enough that 1.4.9 continued too.

B11 and B12 ran with the network port off, and with the network on but no internet. In B12, one of the two files was
only in the cloud.

| Test | Result |
| --- | --- |
| A1. Update with the draft | Passed. The draft was copied to the MPC over the network, not from an SD card. |
| A2. Ask before opening | Passed. Cloud Sync was opened by a script that does what the tile does. Nobody checked the sound. The question closed by itself after 34 seconds. |
| A3. Open and return | Passed, in the same way, with the home screen, **Settings**, **Recent activity**, a folder and **Which account?**. The screens were open for a minute, and MPC carried on afterward. |
| A4. Restart | Not run. After the restart in B14, Cloud Sync started by itself, and the waiting files uploaded. |
| A5. Processor use when closed | Passed: 0.2% after closing, and 0.1% after a lone touch |
| D0 to D2 | Not run. Nothing they cover changed. |
| E1 to E3 | Not run. They remove Cloud Sync from an MPC that's in use. |

| Processor and memory use | OneDrive | Google Drive |
| --- | --- | --- |
| H1. Nothing to do | 0.2%, 32 MB, with both accounts | The same measurement |
| H2. Screens open | 7%, 74 MB, with both accounts. 36% while two large files uploaded at the same time. | The same measurement |
| H3. Writing | 8%, 21 MB, with both folders at once | The same measurement |
| H4. Checksum | 28%, 16 MB, with both folders at once | The same measurement |
| H5. Uploading | 21% at 1.2 MB/s, 17 MB, with both folders at once | The same measurement |
| H6. Downloading | 21% at 1.0 MB/s, 34 MB | 73% at 4.2 MB/s, 28 MB, with both folders at once |
| H7. Adding a folder | Not run | Not run |

### 1.4.9, December 25, 2026

First-generation MPC One, MPC 3.11.0. All of sections B and C ran on the first draft, where B12 failed. The fix for it is
in the second draft. Tests marked "both drafts" ran again on that one. The automated tests for syncing passed on the same
MPC before each draft was installed.

| Test | OneDrive | Google Drive |
| --- | --- | --- |
| B1. First sync | Passed | Passed |
| B2. Quick saves | Passed | Passed |
| B3. Delete right after an upload | Passed | Passed |
| B4. Change in the cloud | Passed, both drafts | Passed. The second draft ran only with files that were renamed, moved out and deleted in the cloud. |
| B5. Conflict | Passed, with six conflicts | Passed, with six conflicts |
| B6. Use the MPC's version | Passed | Passed |
| B7. Use the cloud's version | Passed | Passed |
| B8. Resolve all | Passed | Passed |
| B9. Renamed in the cloud | Passed | Passed |
| B10. Free up and download | Passed | Passed |
| B11. Offline | Passed, both drafts | Passed, both drafts |
| B12. Moved while offline | **Failed** on the first draft. Passed on the second. | **Failed** on the first draft. Passed on the second. |
| B13. Add again | Passed, second draft only | Passed, second draft only |
| B14. A file that's still being written | Passed | Passed |
| B15. Deleted while it uploads | Passed | Passed |
| B16. Moved right after an upload | Passed on the second draft: five times online and once offline | Passed, in the same way |
| C1. First backup | Passed | Passed |
| C2. Delete on the MPC | Passed | Passed |
| C3. Add again, no changes | Passed | Passed |
| C4. Add again, one change | Passed | Passed |
| C5. Changed in the cloud, then saved | Passed | Passed |
| C6. A file that's still being written | Passed, without recording in MPC | Passed, in the same way |
| C7. Paused while writing | Passed, both drafts, with a file from a script | Passed, in the same way |
| C8. Deleted while it uploads | Passed, with the switch off and on | Passed, with the switch off and on |

In B12, two files had been moved into a new folder shortly before the internet connection was lost. When it came back,
the files disappeared from the MPC and from both clouds, together with that folder. They were in the trash. Earlier
versions, including 1.4.8, have the same fault. B16 is a new test for it. On the first draft, it lost three of four files.

B11 and B12 ran with the network port off, and with the network on but no internet. On the second draft, both files that
B12 moves were on the MPC. The plan asks for one that's only in the cloud.

| Test | Result |
| --- | --- |
| A1. Update with the draft | Passed, both drafts. The draft was copied to the MPC over the network, not from an SD card. The second one was installed while four folders were synced, and they didn't change. |
| A2. Ask before opening | Passed, both drafts. Cloud Sync was opened by a script that does what the tile does. The question closed by itself after 33 seconds. |
| A3. Open and return | Passed, both drafts, in the same way. The screens were open for a minute, and MPC carried on afterward. |
| A4. Restart | Not run |
| A5. Processor use when closed | Passed: 0.2% |
| D0 to D2 | Not run. Nothing they cover changed. |
| E1 to E3 | Not run. They remove Cloud Sync from an MPC that's in use. |

| Processor and memory use | OneDrive | Google Drive |
| --- | --- | --- |
| H1. Nothing to do | 0.2%, 21 MB, with both accounts | The same measurement |
| H2. Screens open | 8%, 76 MB, with both accounts | The same measurement |
| H3. Writing | 9%, 24 MB, with both folders at once | The same measurement |
| H4. Checksum | 14%, 21 MB, with both folders at once | The same measurement |
| H5. Uploading | 47% at 2.9 MB/s, 21 MB, with both folders at once | The same measurement |
| H6. Downloading | 52% at 2.9 MB/s, 21 MB | Not measured. The file downloaded and its checksum was right. |
| H7. Adding a folder | Not run | Not run |

H1 and H2 ran on the second draft, and the others on the first.

### 1.4.8, December 25, 2026

First-generation MPC One, MPC 3.11.0. Everything here ran on the draft release. The automated tests ran on the same MPC
first, except those that run only on GitHub, and all of them passed.

| Test | OneDrive | Google Drive |
| --- | --- | --- |
| B1. First sync | Passed | Passed |
| B2. Quick saves | Passed | Passed |
| B3. Delete right after an upload | Passed | Passed |
| B4. Change in the cloud | Passed | Passed |
| B5. Conflict | Passed, with four conflicts | Passed, with four conflicts |
| B6. Use the MPC's version | Passed | Passed |
| B7. Use the cloud's version | Passed | Passed |
| B8. Resolve all | Passed | Passed |
| B9. Renamed in the cloud | Passed | Passed |
| B10. Free up and download | Passed | Passed |
| B11. Offline | Passed | Passed |
| B12. Moved while offline | Passed | Passed |
| B13. Add again | Passed | Passed |
| B14. A file that's still being written | Passed | Passed |
| C1. First backup | Passed | Passed |
| C2. Delete on the MPC | Passed | Passed |
| C3. Add again, no changes | Passed | Passed |
| C4. Add again, one change | Passed | Passed |
| C5. Changed in the cloud, then saved | Passed | Passed |
| C6. A file that's still being written | Passed, without recording in MPC (see below) | Passed, in the same way |
| C7. Paused while writing | Passed, with a file from a script (see below) | Passed, in the same way |

B11 and B12 ran twice: once with the network port off, and once with the network on but no internet. A file that's only in
the cloud gave an error at once without a network, and after 9 and 15 seconds without internet. The home screen showed
**Offline** within 30 seconds.

In C6 and C7, a script wrote the files, because recording needs a person. In C7, it left a half-written file open for more
than a minute while Cloud Sync's screens were open. The file uploaded once, 26 seconds after it was complete.

| Test | Result |
| --- | --- |
| A1. Update with the draft | Passed. The draft was copied to the MPC over the network, not from an SD card. |
| A2. Ask before opening | Passed. Cloud Sync was opened by a script that does what the tile does. No project was playing, and nobody checked the sound. The question closed by itself after 31 seconds. |
| A3. Open and return | Passed, in the same way, with the home screen, **Settings**, **Recent activity**, a folder and **Which account?**. The screens were open for a minute, and MPC carried on afterward. |
| A4. Restart | Not run |
| A5. Processor use when closed | Passed: 0.2% after closing, and 0.1% after a lone touch |
| D0. Only what works is offered | Passed |
| D1. A folder in the cloud, OneDrive only | Passed |
| D2. A name OneDrive doesn't allow | Passed, with `CON.wav` |
| E1 to E3 | Not run. They remove Cloud Sync from an MPC that's in use. The uninstaller and the restore command changed in 1.4.8, so only the automated tests have covered those changes. |

| Processor and memory use | OneDrive | Google Drive |
| --- | --- | --- |
| H1. Nothing to do | 0.1%, 27 MB, with both accounts | The same measurement |
| H2. Screens open | 6%, 76 MB, with both accounts | The same measurement |
| H3. Writing | 7%, 21 MB | 15%, 18 MB |
| H4. Checksum | 25%, 18 MB | 24%, 19 MB |
| H5. Uploading | 5%, 18 MB | 23%, 19 MB |
| H6. Downloading | 38% at 2.0 MB/s, 32 MB | 86% at 5.0 MB/s, 34 MB |
| H7. Adding a folder | 13%, 26 MB | Not run |

Two uploads at once, one to each cloud, used 15% at 0.9 MB/s and 26 MB. MPC itself used about 75% of a core throughout,
no matter what Cloud Sync did.

Found, and not fixed:

- If you delete a file while it uploads, Cloud Sync uploads the rest of it, and then deletes it from the cloud. A large
  file uses the connection for nothing. Until it's done, the folder shows **Uploading** with no changes waiting.
  **Pause** waits for the same upload. In a Backup Folder, the file is deleted from the cloud even if **Delete from the
  cloud too** is off. That was found in the code after the release. Fixed in 1.4.9.
- If one file is only in the cloud, **Stop syncing** says that "the 1 file only in the cloud remain there". Fixed in
  1.4.9.

### 1.4.7, December 22, 2026

First-generation MPC One, MPC 3.11.0. All of these ran on the draft release. 1.4.7 only changes when Cloud Sync stops
drawing its screens, so sections B and C were only sampled.

| Test | OneDrive | Google Drive |
| --- | --- | --- |
| B1. First sync | Passed | Passed |
| B2. Quick saves | Passed | Passed |
| B3. Delete right after an upload | Passed | Passed |
| B4. Change in the cloud | Passed | Not run |
| B10. Free up and download | Not run | Passed |
| Others in B, and C1 to C5 | Not run | Not run |

| Test | Result |
| --- | --- |
| A1. Update with the draft | Passed. The draft was copied to the MPC over the network, not from an SD card. |
| A2. Ask before opening | Passed. Cloud Sync was opened by a script that does what the tile does. No project was playing, and nobody checked the sound. |
| A3. Open and return | Passed, in the same way, with the home screen and **Settings** only. The screens also stayed open for 25 seconds without a touch. |
| A4. Restart | Not run |
| A5. Processor use when closed | Passed: 0.3% after closing, and 0.2% after a lone touch. 1.4.6 used 18% after the same touch. |
| D1, D2 | Not run |
| E1. Uninstall | Not run. It passed with 1.4.1, and the uninstaller hasn't changed since. |
| E2. Install on a clean MPC | Partly run, after E3. The install command installed Cloud Sync. Signing in and adding the folders again wasn't part of the test. |
| E3. Rescue command | Passed after the release, on December 23, with `wget -qO- mpccloudsync.com/u \| sh`. It took 5 seconds. All 167 synced files that were on the MPC were back, with the same checksums and dates. Nothing else on the drives changed, the cloud still had all 7,962 files in Projects, and the MPC software kept running. Cloud Sync was working, so it put the files back itself. There was no Backup Folder, and the MPC wasn't restarted afterward. |
| G1. Public download | Passed |
| G2. Website | Passed |
| G3. Update now | Not run |
| G4. Install command | Passed, over the installed 1.4.7 |

Found, and not fixed: If a Cloud Sync Folder has no files, **Stop syncing** asks what to do with "0 files" that are only in
the cloud. Both choices are safe.

### 1.4.6, December 22, 2026

First-generation MPC One, MPC 3.11.0. Sections A to D ran on the draft release, which was published unchanged.

| Test | OneDrive | Google Drive |
| --- | --- | --- |
| B1. First sync | Passed | Passed |
| B2. Quick saves | Passed | Passed |
| B3. Delete right after an upload | Passed | Passed |
| B4. Change in the cloud | Passed | Passed |
| B5. Conflict | Passed, also with a new file of the same name on both sides | Passed |
| B6. Use the MPC's version | Passed | Passed |
| B7. Use the cloud's version | Passed | Passed, with **Resolve all** only |
| B8. Resolve all | Passed, with two conflicts | Passed, with two conflicts |
| B9. Renamed in the cloud | Passed | Passed |
| B10. Free up and download | Passed | Passed |
| B11. Offline | Passed | Passed |
| B12. Moved while offline | Passed | Passed |
| B13. Add again | Passed | Passed |
| C1. First backup | Passed, over files that were already in the cloud | Passed, in the same way |
| C2. Delete on the MPC | Passed | Passed |
| C3. Add again, no changes | Passed, together with C4 | Passed, together with C4 |
| C4. Add again, one change | Passed | Passed |
| C5. Changed in the cloud, then saved | Passed | Passed |

| Test | Result |
| --- | --- |
| A1. Update with the draft | Passed. The draft was copied to the MPC over the network, not from an SD card. |
| A2 to A4 | Not run. 1.4.6 doesn't change how Cloud Sync opens, pauses MPC or starts. |
| D1. A folder in the cloud | Passed |
| D2. A name OneDrive doesn't allow | Passed, with `CON.wav` |
| E1 to E3 | Not run. They remove Cloud Sync from an MPC that's in use. E3 hasn't run since 1.4.5 changed the rescue command. |
| G1. Public download | Passed |
| G2. Website | Passed |
| G3. Update now | Not run |
| G4. Install command | Passed, over the installed 1.4.6 |

B11 and B12 ran twice: once with the network port off, and once with the network on but no internet. A file that's only in
the cloud gave an error at once without a network, and after 15 seconds without internet. Without internet, the home
screen showed **Offline** within 30 seconds.

### 1.4.5, December 22, 2026

First-generation MPC One, MPC 3.11.0. This plan was written after the release. A2 to A4, B4, B10, B11, C2, C3 with
OneDrive, D1, D2 and G4 ran on the released version, after it was public.

| Test | OneDrive | Google Drive |
| --- | --- | --- |
| B1. First sync | Passed | Passed |
| B2. Quick saves | Passed on an earlier draft | Passed |
| B3. Delete right after an upload | Passed on an earlier draft | Passed |
| B4. Change in the cloud | Passed | Passed |
| B5. Conflict | Passed | Passed |
| B6. Use the MPC's version | Passed | Passed |
| B7. Use the cloud's version | Passed | Passed |
| B8. Resolve all | Passed | Passed on an earlier draft |
| B9. Renamed in the cloud | Passed | Passed on an earlier draft |
| B10. Free up and download | Passed | Passed |
| B11. Offline | **Failed** | **Failed** |
| B13. Add again (B12 then) | Passed | Passed, without changing a file first |
| C1. First backup | Passed | Passed |
| C2. Delete on the MPC | Passed | Passed |
| C3. Add again, no changes | Passed | Passed |
| C4. Add again, one change | Passed | Passed on an earlier draft |
| C5. Changed in the cloud, then saved | Passed | Passed |

| Test | Result |
| --- | --- |
| A1. Update with the draft | Passed. The draft was copied to the MPC over the network, not from an SD card. |
| A2. Ask before opening | Passed. Cloud Sync was opened by a script that does what the tile does. Nobody checked the sound. |
| A3. Open and return | Passed, in the same way. The pads weren't played while the MPC was paused. |
| A4. Restart | Passed, with a restart instead of the power switch. |
| D1. A folder in the cloud | Passed |
| D2. A name OneDrive doesn't allow | Passed, with `CON.wav` and a name that starts with a space |
| E1 to E3 | Not run. 1.4.5 changed the rescue command, so run E3 for the next release. |
| G1. Public download | Passed |
| G2. Website | Passed |
| G3. Update now | Not run |
| G4. Install command | Passed, over the installed 1.4.5 |

B11 found three problems in the released version. 1.4.6 fixes them:

- **A file can be lost.** If a file is uploaded, and then deleted and written again under the same name before Cloud Sync
  has read its own upload back from the cloud, the new file is matched with the old one in the cloud. The waiting delete
  then removes it from the cloud, and after that from the MPC. With different contents, the new file remains, but only as
  a conflict copy. It happened to three test files after the MPC was offline, with both clouds. The files were written
  with the MPC's `cp` command, which deletes the old file first. How MPC itself replaces a file when it saves wasn't
  checked. `TestReplacedWhileOffline` reproduces it with OneDrive.
- **A file that's only in the cloud doesn't say that the MPC is offline.** Opening one was still waiting after three
  minutes.
- **The status doesn't show Offline.** After about a minute offline, the home screen still showed the accounts as
  connected and the folders as syncing.

Also known and not fixed: If you change a Backup Folder to a Cloud Sync Folder while it has a conflict copy, a second,
identical copy is added.
