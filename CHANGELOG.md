# Release notes

What changed in each version of MPC Cloud Sync, newest first. To install or update, see the [user manual](https://mpccloudsync.com/manual.html#install).

## 1.5.2

Fixes for conflicts that weren't real, and less waiting for the SD card.

- While files download in the background, the MPC now waits less for the SD card, most of all with many small files. Downloads take their turns to write to the card, and still have no speed limit.
- Fixed: If the connection dropped at the end of an upload, a file could be listed as a conflict although nobody else had changed it. Cloud Sync now knows its own uploads, and also compares the file with the one in the cloud. Two identical files are never a conflict.
- Fixed: If you tapped **Stop syncing** during an upload, the folder's list of files could remain on the SD card. **Uninstall** now also removes such lists from before.
- Fixed: While the MPC was offline, a file that waited for the network said "Uploading now." for a while.
- When one file can't sync, the message about it no longer says "them."

## 1.5.1

Clearer text. Syncing works as in 1.5.0.

- When a folder can't be shown or can't start, its screen now says that your files aren't lost and how to try again. The technical part is on a **Details** line. Before, only the technical part appeared.
- When you tap **Stop syncing** for a folder with a problem, the message now says what happens to its files. That depends on the problem, so there are three messages. Before, one message was shown for all of them, and it didn't mention that files could download first.
- When an account can't connect, it now says **Can't connect**, and the account's screen shows the details.
- Errors when you sign in, or when you open a folder to add it, now say what to do.
- **Keep all on the MPC** is now **Keep all files on the MPC** when you add a folder, as on the folder's own screen.
- The help is easier to read, with shorter sentences.

## 1.5.0

Cloud Sync now gives way to music.

- Uploads, background downloads, and file checks now run at the lowest priority, so the MPC goes first when you play or load a project. They have no speed limit.
- A file that you open on the MPC still downloads at normal priority. If it's already downloading in the background, Cloud Sync speeds it up.
- Many small files now upload 4 to 5 times as fast, because up to 12 in a folder upload at once instead of 2.
- Deletes, moves, new folders, and background downloads now also run up to 12 at once. Before, they ran one at a time or two at a time.
- Cloud Sync Folders and Backup Folders now send changes in the same way.
- When you rename or move a file or folder in a Backup Folder, it's now renamed or moved in the cloud too. Before, everything in it uploaded again, and unless **Delete from the cloud too** was on, the old copy remained in the cloud as well.
- While files upload, Cloud Sync no longer holds up the SD card when it saves its list of your files.
- Fixed: If you deleted a folder on the MPC while someone changed or added a file in it in the cloud, that file could be deleted with the folder. The folder and the file are now kept.
- Fixed: In a Backup Folder with **Delete from the cloud too** on, a file that someone changed in the cloud was deleted when you deleted it on the MPC. It now remains in the cloud.
- Fixed: When you saved a project while a large file uploaded from the same folder, the project waited until the large file was done. It now uploads next to it.
- Fixed: In a Backup Folder with **Delete from the cloud too** off, saving a larger project again left the old version under the project's name in the cloud. The new version was beside it as a conflict copy, with one more for each save. A save now updates the project in the cloud.
- When you save a project again, the cloud now gets a new version of the same file, so its version history carries on. Before, the project was deleted and uploaded as a new file.
- Fixed: Changes on the MPC waited until all background downloads in the folder were done. They now go first, even while a large file downloads. Turning off **Keep all files on the MPC**, or tapping **Pause**, now also stops the downloads.
- Fixed: If you deleted a file while it downloaded in the background, Cloud Sync downloaded the rest of it anyway, and other files waited for that. A part of the file could also remain on the SD card.
- Fixed: If the MPC restarted during a OneDrive upload that had already taken more than 15 minutes, the upload started over, and could wait another 30 minutes before that. It now continues where it stopped.
- Fixed: If you deleted a file while it downloaded, it was listed as a failed download. In **Stop syncing**, the whole folder's download stopped with an error.
- Fixed: If you deleted a file while it uploaded, and another file took its name, the other file's old copy could remain in the cloud.
- Fixed: In a Backup Folder with **Delete from the cloud too** on, the old copy of a file could remain in the cloud if you renamed the file just as a change to it was about to upload.
- Fixed: If you renamed a folder, made a new one with its old name, and moved the old one into it before it had synced, the folder could stop syncing. Two files that changed places could get a conflict copy.
- Fixed: If you opened Cloud Sync during a large upload, the folder's percentage started at 0. It now shows how much is uploaded.
- Fixed: If a program saved a file again just as its upload began, the upload could stand still for a minute.

## 1.4.10

Large uploads now continue after a longer outage.

- Fixed: If the MPC was offline for a few minutes, or restarted while it was offline, a file larger than 4 MB that was uploading to OneDrive started over. A new file could then wait even longer, because OneDrive held its name for the first upload. The upload now continues where it stopped.
- Fixed: An upload to Google Drive could start over too, but only if the connection dropped just as the upload was about to continue.

## 1.4.9

Fixes for files you delete or move on the MPC shortly after you add them, or while they upload.

- Fixed: If you moved files out of a Cloud Sync Folder's subfolder and deleted that subfolder soon after the files had uploaded, Cloud Sync could delete the files on the MPC and in the cloud. They're still in the recycle bin of OneDrive or in the trash of Google Drive for a while, in the deleted folder.
- Fixed: If you moved a file into a folder on the MPC while someone deleted that folder in the cloud, the file could disappear from the MPC. It was still in the cloud.
- Fixed: In a Backup Folder, if you deleted or renamed a file on the MPC while a change to it was uploading, Cloud Sync also deleted the file from the cloud, even if **Delete from the cloud too** was off. The file now remains in the cloud.
- If you delete a file on the MPC while it uploads, the upload now stops. Before, Cloud Sync uploaded all of a large file first.
- **Stop syncing** and **Uninstall** now say it correctly when one file is only in the cloud.

## 1.4.8

Fewer steps from signing in to adding a folder, and more reliable Backup Folders.

- After you sign in to OneDrive or Google Drive, **Add a folder** opens right away, with the new account already chosen. To sign in to more accounts first, tap **+ Add another account** there. If you sign in again to an account that already has folders, you return to the screen you started from.
- **+ Add folder** now asks which account to use first, if you have more than one. You can add another account there too. The next screens show only that account.
- **Add a folder** now shows only what works with the account. **A folder in the cloud** needs OneDrive, so it no longer appears for Google Drive.
- You can now choose only folders that can be added. Folders that already sync are marked, and the screen says why a folder can't be chosen. A whole SD card or USB drive offers only **Backup Folder**. Before, you got an error at the end. You could also add a OneDrive folder that already synced from the MPC, which put its files on the MPC twice.
- For Google Drive, **Cloud Sync Folder** now says that files you add to Google Drive from a computer don't come to the MPC.
- When you choose a folder on the MPC and only one SD card or USB drive is connected, its folders show right away.
- The back arrow in the folder list now goes back to **Add a folder**, not to the home screen.
- Fixed: In a Backup Folder, a new file could upload while it was still being written, such as during a long recording or a large copy, and then upload again when it was done. Cloud Sync now waits until the program that's writing a file closes it, and then 10 more seconds, in both folder types.
- Fixed: In a Backup Folder, a file that kept changing could hold up the uploads of other changed files.
- Fixed: In a Backup Folder, if a file had a date in the future, for example because the MPC's clock was wrong, later changes to it weren't backed up until that date.
- After each upload, Cloud Sync now compares the cloud's checksum with the file on the MPC. If they don't match, it uploads the file again. Before, it checked only downloads this way.
- **Free up after** and **Free up space now** now remove a file from the MPC only if its checksum in the cloud matched, and the file hasn't changed since.
- Fixed: If you turned the MPC off right after a file downloaded, the file on the MPC could be damaged.
- **Check-in:** The anonymous install count is now called a check-in, because that's what it is: the MPC sends a random install number, the version and the chip type, and they're counted later. When you uninstall Cloud Sync, it sends a last check-in with `0` as the version, which says that this installation is gone. If **Check for updates** is off in **Settings**, nothing is sent. For details, see the [privacy policy](https://mpccloudsync.com/privacy.html).
- **Check now** in **Settings** no longer waits for the check-in.
- The privacy policy now says correctly how often check-ins are sent: after each time Cloud Sync starts, and then once a day. It said at most once a day.
- When you uninstall Cloud Sync and some changes haven't synced yet, it now lists them and asks whether to finish syncing first. Your files are saved on the MPC either way. Before, it tried to sync them for up to a minute, and didn't always say what was left.
- The command that restores your files now only moves them back to their folders. It no longer syncs anything first, so your files in the cloud remain as they are.
- The command that restores your files, for when Cloud Sync was deleted or doesn't open, now shows how many files it will move back, and their size, before it changes anything.

## 1.4.7

A small fix for how much of the MPC's processor Cloud Sync uses.

- Fixed: If Cloud Sync closed at the wrong moment, such as while it was opening, it could keep drawing its screens in the background. On an MPC One, that used about 20% of one processor core until you opened and closed Cloud Sync again or restarted the MPC. It now stops after 10 seconds.

## 1.4.6

An important fix for changes you make while the MPC is offline.

- Fixed: If you deleted a file and saved a new one with the same name soon after an upload, Cloud Sync could delete the new file from the MPC and the cloud, or make a copy with "MPC conflict" in its name. This was most likely when the MPC was offline.
- Fixed: If you moved files out of a folder and then deleted the folder while the MPC was offline, the files you moved could be deleted when the MPC connected again.
- Fixed: Without internet, opening a file that's only in the cloud could wait for minutes. It now gives an error right away if the MPC isn't on a network, or in less than a minute if the network has no internet.
- Fixed: The status could take several minutes to show **Offline**. It now shows it within seconds if the MPC isn't on a network, or within a minute or two if the network has no internet. When the connection returns, syncing continues sooner.
- Fixed: If a file you deleted on the MPC was changed in OneDrive or Google Drive at the same time, the changed file could be missing on the MPC, though it was kept in the cloud.

## 1.4.5

False conflicts in Google Drive, and files changed or renamed in the cloud.

- Fixed: In Google Drive, saving a file again within a minute or so of its last upload could make a copy with "MPC conflict" in its name, though nobody else had changed the file.
- Fixed: In a Backup Folder, if you changed a file in the cloud, the next change on the MPC could replace your version. Your version is now always kept, and the MPC's version is saved beside it.
- Fixed: After that, each time you saved the file on the MPC, another copy with "MPC conflict" in its name was added in the cloud. There's now one copy, and it's updated.
- Fixed: If you renamed a file in OneDrive or Google Drive to the name of a file that was waiting to upload from the MPC, the file you renamed could show up twice on the MPC. Deleting one of the two then deleted the file in the cloud. It now shows up once, and a folder that already has this problem is repaired when Cloud Sync starts.
- Fixed: For up to a minute after Cloud Sync found a conflict, the version from OneDrive or Google Drive couldn't be opened on the MPC.
- When every file of a Cloud Sync Folder is on the MPC, **Stop syncing** no longer asks what to do with files that are only in the cloud.
- Fixed: "Google Drive's version becomes" was cut off when you resolved a conflict.
- Fixed: After the rescue command, the note *Where your files are.txt* could remain on the drive and name a place that no longer exists. The encrypted sign-ins and sync history of the removed Cloud Sync could remain too. The command now removes them.
- The manual says how to end Cloud Sync's access to Google Drive and OneDrive after the rescue command.

## 1.4.4

A fix for Google Drive.

- Fixed: If you added a folder that was already in Google Drive, for example after you reinstalled Cloud Sync, files that hadn't changed could be uploaded again as extra copies with "MPC conflict" in their names. Cloud Sync now recognizes them. Extra copies that are already there remain. Before you delete one, make sure it's the same as the original.

## 1.4.3

Choose which version to use when a file changed on the MPC and in the cloud.

- **Conflicts to resolve:** The home screen and each folder show how many files have two versions. Tap to see them.
- **This version or that one:** For each file, Cloud Sync shows the date, time and size of both versions, and what each one will be named. The MPC's version is chosen to begin with. The version you choose gets the file's name, on the MPC and in the cloud, so a project opens with its samples.
- **Nothing is deleted:** The other version remains in the same folder, with a name that says where it came from.
- **Resolve all:** Choose once for every file.
- **Conflicts have their own filter** in **Recent activity** and **Sync history**, separate from **Problems**.
- Fixed: When you renamed or moved a file on the MPC, its modified date in OneDrive changed to the time of the rename. It now keeps its date.

## 1.4.2

An important fix. Install it before you add a folder that's already in the cloud, for example after you reinstall Cloud Sync.

- Fixed: If you added a folder from the MPC and the cloud already had it, Cloud Sync could miss some of the files on the MPC. If one of them was different from the cloud's version, opening it later could replace it with the cloud's version. Cloud Sync now sees every file, and when two versions are different, it keeps both.
- Fixed: The list of files that remain in the cloud could name files that were on the MPC too.
- **More careful with your files:** A download never replaces a file on the MPC that Cloud Sync doesn't know about.

## 1.4.1

The folder screen is easier to read.

- **Full width:** A folder's name and paths use the whole width of the screen, so long ones are no longer cut off.
- **Clearer counts:** **All files**, **On the MPC**, **In the cloud only** and **Waiting to sync** each say what they mean.
- **Upload progress** is at the top, beside the status.
- **Rescue command:** If Cloud Sync doesn't open or uninstall, enter `wget -qO- mpccloudsync.com/u | sh` on the MPC. It puts your files back in their folders and removes Cloud Sync.
- **Where your files are:** A note in the folder `.mpccloudsync` on your card says where each folder's files are, in case you open the card on a computer.
- **QR code in Settings:** Scan it to open mpccloudsync.com, with the setup guide and the manual.
- **Deleting files:** When you choose a folder type, Cloud Sync says that a Cloud Sync Folder also syncs the files you delete. This isn't new, but it wasn't clear.
- **Clearer help:** The help says "cloud-only files" where "files in the cloud only" could be misread.
- Fixed: The OneDrive path on the folder type screen left out your Documents folder.
- Fixed: Uninstalling while an SD card or USB drive was out left that drive's files in Cloud Sync's folder. Cloud Sync now asks for the drive first.

## 1.4.0

MPC no longer closes when you open Cloud Sync. It pauses, and your project stays open.

- **MPC pauses:** While Cloud Sync is open, MPC is paused. When you return, it carries on where it was, with your project open, and there's no wait for MPC to start.
- **Save your project first?** Cloud Sync asks each time you open it. Tap **Go back** to save your project, or **Continue** to open Cloud Sync. Without an answer, it goes back to MPC after 30 seconds.
- **Drives:** Return to MPC before you connect or remove an SD card or USB drive.
- **Keyboards and other gear:** What you play on a MIDI keyboard while MPC is paused is ignored. Notes that MPC is playing on other gear over MIDI end when it pauses, and MIDI clock stops until you return.
- **No time limit:** Cloud Sync stays open until you return to MPC, so you can watch a long sync.
- **On an MPC that can't be paused,** MPC closes and starts again, as before. Unsaved changes are lost, so save first.

## 1.3.1

A small update.

- **Install count:** The anonymous install count now goes to a form owned by the MPC Cloud Sync project. It still sends only a random install number, the version and the chip type. To turn it off, go to **Settings** and turn off **Check for updates**.

## 1.3.0

MPC Cloud Sync now works with MPC 3.11 and later. Its tile in the mode menu is an MPC launcher, and syncing runs in its own system service.

- **Cloud Sync tile:** Tapping **Cloud Sync** installs the sync service, repairs it, and starts it. After a firmware update, tap it once to bring syncing back, with your sign-ins and folders as they were. Launchers appear while **Preferences** > **Enhancements** > **Enable Enhancements** is on.
- **Always running:** The service starts at power-on, restarts if it stops, and keeps running when MPC restarts.
- **Quicker reconnecting:** When the network gives the MPC a new address, syncing carries on in about a minute. Before, it could stall for many minutes.
- **Updates don't restart MPC.** **Update now** downloads, checks and installs the new version in one tap.
- **Quicker screens:** Cloud Sync opens sooner, controls light up as soon as you touch them, and "Returning to MPC" shows while MPC starts.
- **Fewer questions:** Free up space now, Update now, and signing out of an account that has no folders no longer ask first.
- **The list of files that stayed in the cloud**, left in a folder that stopped syncing, no longer goes to the cloud when you add the folder again.
- **Sign-ins are encrypted and kept on your drive for cloud files**, with the sync history. Only this MPC can read them, and only with that drive in it. Signing out of a Google account also ends the sign-in at Google, and so does uninstalling.
- **With the drive out**, a folder says "Drive not connected" and no longer "No files yet".
- **Full-screen:** Tapping **Cloud Sync** shows its screens. MPC closes while they're shown, so save your project first. To return to MPC, tap the arrow at the top left of the home screen. Syncing carries on in the background.
- **MPC 3.10.1 isn't supported** by this version. It has no launchers.

## 1.2.18

MPC Cloud Sync has a new home at mpccloudsync.com, a button to uninstall it, and one **+ Add folder** button that walks you through adding a folder.

- **New home:** The website, the update check and the sign-in apps moved to mpccloudsync.com. Sign in to each account again after you update.
- **Uninstall Cloud Sync:** In **Settings**, tap **Uninstall Cloud Sync**. It shows what each folder becomes. Files on the MPC remain where they are, and files that are only in the cloud are listed in a note in the folder. To bring a folder's cloud-only files back first, turn on **Download** for that folder, or tap **Download all**. It's offered only when the files fit on the drive.
- **+ Add folder:** Choose where the files are now, on the MPC or in the cloud. For a folder on the MPC, choose the account and the folder type (Cloud Sync Folder or Backup Folder). For a folder in the cloud, choose a OneDrive account. Google Drive accounts are shown as not supported, because Google Drive lets Cloud Sync see only the files it creates.
- **Many accounts:** Account lists scroll. With more than three accounts, **Sync to** is one row that opens the full list.

## 1.2.17

Sync history now shows where each file went, with filters, and the home screen is easier to read. There are now two folder types: Cloud Sync Folder and Backup Folder.

- **Sync history and Recent activity:** Each entry shows the OneDrive or Google Drive icon and an arrow for the direction, then the file's folder in the cloud, starting with the account, and what happened. Filters at the top show what's waiting (and why), uploads, downloads or problems.
- **Changes waiting:** Tap "changes waiting" at the top of the home screen, or on a folder, to see each waiting change and why it's waiting.
- **History remains:** The history is saved and remains after Cloud Sync restarts or updates. It keeps the latest 2,000 entries.
- **Files already in the cloud:** When a folder's files are already in the cloud with the same content, the history says so in one entry instead of showing nothing.
- **Home screen:** Accounts scroll on their own, so a fourth account is no longer hidden. Each folder shows its cloud, its status and a bar, such as "847 of 7,948 files on the MPC".
- **Two folder types:** A Cloud Sync Folder syncs both ways, and a Backup Folder copies one way. "+ Cloud Folder" is now "+ OneDrive folder", and a folder added from OneDrive is a Cloud Sync Folder. Folders you already have keep working.
- **New folder icons:** One blue folder with a badge: arrows both ways for a Cloud Sync Folder, and a green up arrow for a Backup Folder.
- **Safer uploads:** The record that lets an upload continue after a restart is written all the way to storage before it's used.

## 1.2.16

Uploads that stop partway now continue where they stopped, on OneDrive and Google Drive. Sync now just shows "Syncing…" while it works.

- **Resumed uploads:** When an upload stops partway, for example because the MPC restarts, Cloud Sync updates, or the network drops, Cloud Sync continues it from the last part the cloud received instead of starting over. If the file changed in the meantime, Cloud Sync cancels the old upload and uploads the new version.
- **OneDrive file names:** Because unfinished OneDrive uploads are continued or canceled, they no longer reserve a file's name. Files whose names are already reserved by an earlier version still try again every 30 minutes until OneDrive releases the name.
- **Sync now:** The button shows **Syncing…** until the sync finishes. No message appears afterward. The folder status shows the result.
- **Setup guide:** The guide now uses Akai's Developer Mode steps (**Preferences** > **Enhancements**) and explains how to sign in over SSH.

## 1.2.15

The upload progress bar now shows progress for all waiting files, not just the file being uploaded.

- **Whole-batch progress:** The bar fills once from empty to full for everything that's waiting. Files that you add while uploads are running join the total.
- **Amount uploaded:** A new line under the file count shows how much is uploaded so far, for example "11.5 MB of 26.1 MB".
- **Status percentage:** When the folder status shows a percentage, it uses the same batch total, so it matches the bar.

## 1.2.14

See every history entry in full, and see what Sync now did.

- **Tap an entry for details.** In Sync history and Recent activity, tap any entry to see all of it: the full message and the cloud's own details, the file's full path, the exact date and time, and the size.
- **Sync now tells you the result.** While a folder syncs, the button shows **Syncing…**. When it finishes, Cloud Sync tells you the result, for example "Everything is up to date." or "2 changes are still waiting. Tap the status to see why."

## 1.2.13

Fixes uploads that failed with "not found" after a restart, and replaces the blue message bar.

- Fixed: A file whose upload was cut off by a restart or an update failed with "not found" and was listed as a file that can't sync. OneDrive keeps an unfinished upload open and reserves the file's name until the upload expires. Cloud Sync now cancels an unfinished upload when it stops.
- **Held names wait.** If OneDrive still holds a file's name, for example after a power cut, the file waits instead of failing. Sync history says why, and Cloud Sync tries again every 30 minutes. **Try again** retries right away.
- **Details for files that can't sync.** Each file shows the cloud service's exact error on a Details line.
- **New confirmations and errors.** A confirmation appears as a small card in the middle of the screen for 3 seconds. An error appears in a dialog that remains until you tap **OK**.

## 1.2.12

Clearer wording throughout, based on the Microsoft Writing Style Guide, and a folder screen that fits any content.

- **New wording everywhere.** Every message, help panel, website page and document follows one style sheet. Folder types now have consistent names: Cloud Folder, Backup Folder and Cloud Sync Folder.
- **Readable folder errors.** A folder in error says what happened and what happens next. The technical text moves to a separate Details line.
- **Transfer bar.** While files move, the folder screen shows one bar with how many files are left and the progress. Tap it to open Sync history.
- **Stop syncing this file.** On the Files that can't sync screen, the buttons are now Stop syncing this file, Stop syncing all and Resume syncing.
- Fixed: Long names, long paths and errors no longer overlap on the folder screen, the setup screen for a new MPC folder, the Files that can't sync screen or the account screen.
- Fixed: Numbers of 1,000 and more now have thousands separators.

## 1.2.11

- **Google Drive folders work.** Adding an MPC folder on Google Drive stopped with "File not found" (1.2.10 didn't fix it). With access to only the files it creates, Google won't let an app read My Drive itself, though it can list it and create folders in it. Cloud Sync no longer asks.
- **Tap a folder's status** (the line with the colored dot) to see what's behind it: the files that can't sync, Sign in again, or the history.
- **Sync history** on each folder: what it uploaded and downloaded, live, with what's moving now at the top.
- **Leave on the MPC only** for files that can't sync: it stops trying and stops the warning. The file stays on the MPC and is never freed up. Leave all, and Sync it again to undo.
- **+ MPC folder asks which account first** when more than one is signed in (it used to take the first one).
- Sign in again after a password change is tested for OneDrive and Google, and its help no longer says only Microsoft.

## 1.2.10

Google Drive folders sync again: adding an MPC folder on Google Drive no longer stops with "File not found".

MPC Cloud Sync signs in to Google with access only to the files it creates (the drive.file scope). With that access, Google answers "File not found" when a request names My Drive by its real ID, so the first Google Drive folder could never be created. Requests now name My Drive as "root".

## 1.2.9

- **Names OneDrive doesn't allow are left alone.** A file or folder whose name OneDrive refuses (the same names Windows can't have: ending in a dot or space, CON/AUX/NUL and the like, `" * : < > ? \ |`, names starting with `~$`, desktop.ini) is never renamed or changed. It stays on the MPC only and keeps working there; projects that use it aren't touched.
- **The reason is spelled out** on "Files that can't sync" ("it ends with a dot", "CON is a name Windows keeps for itself", ...). A folder with such a name says that it and everything in it stay on the MPC only. The rename advice is gone.
- Nothing inside such a folder counts as waiting, so the status settles. Try again leaves name problems alone (retrying can't fix a name) and retries everything else.
- Work OneDrive accounts: new MPC folders go into Documents even when the account doesn't name a Documents folder of its own.

## 1.2.8

- **Files that can't sync get retried.** One failed upload no longer sets a file aside for good: it's tried on the next pushes, and only after 3 failures in a row is it shown as can't sync. Sync now, the new Try again button and each start of Cloud Sync try those files again.
- **"Not found" on upload is looked into**: if the file's folder is gone from the cloud, it's made again (with its files); otherwise the upload is simply tried again (an upload session that went away).
- **A screen for them**: on the folder screen, "N files can't sync: see why" opens a list with each file's name, its folder and the reason, at a readable size, with Try again. Names the cloud doesn't allow say which characters to take out.

## 1.2.7

- **The Cloud Sync screen no longer gets stuck after Update now.** When Cloud Sync restarted with its page open, the new version waited for an "page opened" message that only comes when you open the page, so it drew nothing new and the screen stayed frozen on its last picture. It now picks up the page host's regular size messages (and any touch) and draws again, on its home screen.
- The first time it runs after an update, it says "Cloud Sync is updated to 1.2.7".

## 1.2.6

- **Stopping a cloud-backed folder, or signing out, asks how.** *Leave them in the cloud*: nothing is downloaded (works with no space and no internet); the folder becomes a plain folder with the files already on the MPC, and a note in it lists the ones that stay in the cloud. *Bring everything back*: downloads the rest first, and is only offered when it fits on the drive. Before, both always downloaded everything.
- **Free up after** defaults to 365 days on a new install. − and + step through 7 days to 2 years and Never; tap the number to type any number of days (1 to 3650).
- **New OneDrive folders go in Documents** (Documents › MPCCloudSync › this MPC › folder), so they show up under Documents on a Windows PC. The Documents folder's own name is used, whatever the account's language. Folders already syncing stay where they are; Google Drive is unchanged.
- The status shows *Downloading* / *Uploading* instead of a percentage stuck at 0% on small files, or "1 transfer".

## 1.2.5

- **No more lag while a folder is matched with the cloud.** After its file list is rebuilt, a folder reads every file to match it with the cloud. 1.2.4 did that while holding the folder, so the MPC browser and Cloud Sync's screens waited. The reading now happens first.
- **A newly cloud-backed folder keeps its files on the MPC for the full Free up time.** Before, files whose dates were older than Free up after were moved to the cloud as soon as they were uploaded (file dates say when a file was changed, not opened). The count now starts when the folder becomes cloud-backed or its file list is rebuilt.
- **Pause stops uploads right away** (the ones running finish); the folder shows Pausing..., then Paused.
- **The folder screen shows everything**: paths wrap instead of being cut off, file names use the full width, and files that can't sync are listed by name with the reason.
- 2 uploads at a time (1.2.3 used 4), to compete less with MPC for the SD card.

## 1.2.4

- **A cloud-backed folder no longer disappears after a restart.** Two saves of a folder's file list (its index) could overlap and leave it cut off; Cloud Sync then refused to start the folder, and it vanished from the home screen. Saves now run one at a time and keep the previous copy. A damaged file list falls back to that copy, or is rebuilt from the files on the MPC and the cloud listing. Files already in the cloud are matched by their hash, not uploaded again.
- **A folder that can't start is shown** on the home screen with the reason, and Stop syncing still works (its files go back as a plain folder).
- **Update now** (Settings, and the update notice): downloads the next version over HTTPS, checks it against the SHA-256 in latest.json and that it supports this MPC's firmware, asks, then installs it. Only Cloud Sync restarts, unless the MENU tile changed. **Check now** in Settings looks for an update right away.
- Plainer message when the firmware isn't supported.

## 1.2.3

- Google Drive: MPC Cloud Sync now asks Google only for access to the files it creates (drive.file). If that box is left unticked on Google's approval page, the MPC says so instead of showing "HTTP 403 insufficientPermissions".
- The sign-in code is never cut off. Google's 11-character codes fit the box.
- Uploads run 4 at a time. A folder with thousands of small files syncs much faster, and the folder shows "Uploading, 8,700 left" instead of each small file's 0%.

## 1.2.2

OneDrive and Google Drive for the Akai MPC standalone, shown as **Cloud Sync** in the MENU.

**Fixed in 1.2.2**
- MENU could show a second tile named "Plugin Manager" that opened Cloud Sync. The tile shim took Cloud Sync's tile picture (`page.png`) for the Plugin Manager's. The picture is now `tile-page.png`, the old one is removed when you update, and the shim only treats its own folder as the Plugin Manager's when the Plugin Manager's start script is there. If you have the real open-mpc Plugin Manager, its tile is unaffected.

## 1.2.1

OneDrive and Google Drive for the Akai MPC standalone, shown as **Cloud Sync** in the MENU.

**New in 1.2.1: safer removal**
- Removing MPC Cloud Sync no longer downloads anything, so it works offline and can't fill your drive. A cloud-backed folder becomes a plain folder with the files that are on the MPC; files that were in the cloud only stay there, listed in `In the cloud only - MPC Cloud Sync.txt` in the folder. Backed-up folders are left as they are. A cloud folder's change that never reached the cloud is kept in `MPC Cloud Sync - not uploaded` on the drive.
- If the add-in is removed with its plain `uninstall.sh` (the way the open-mpc Plugin Manager removes add-ins), the service notices and does the same before it stops, so a cloud-backed folder never looks empty after a reboot.
- "Bring back to the MPC" checks the folder fits on its drive before downloading.
- Smaller download (the developer demo is no longer in release builds).

## 1.2.0

OneDrive and Google Drive for the Akai MPC standalone, shown as **Cloud Sync** in the MENU.

**New in 1.2.0**
- Anonymous install count. With the daily update check, the MPC sends a random install number (made on the MPC, not linked to you or your accounts), the version and the chip type, so the author can see how many MPCs run each version. Nothing else is sent. The same switch, Settings > Check for updates, turns both off. Details in the [privacy policy](https://mpccloudsync.com/privacy.html).

## 1.1.0

OneDrive and Google Drive for the Akai MPC standalone, shown as **Cloud Sync** in the MENU.

**New in 1.1.0**
- OneDrive and Google Drive icons on the account picker, account cards and account pages.
- Update check: once a day Cloud Sync asks the website for the newest version number (nothing else is sent), and tells you once after the MPC starts if there's a newer one. On by default; turn it off in Settings > Check for updates.
- The name in the app registrations, website and manual is now MPC Cloud Sync (still "Cloud Sync" in MENU).

## 1.0.1

OneDrive and Google Drive for the Akai MPC standalone, shown as **Cloud Sync** in the MENU.

**Changes**
- MPC OS 3.10.1 only, the version with app tiles in MENU. The installer checks the MPC's build and refuses any other; the service doesn't start on one.
- The phone page is gone.
- The new logo in Cloud Sync's title bar and welcome screen.

**What's in 1.0**
- Sign in with a QR code on your phone (Microsoft and Google accounts, several at once)
- OneDrive folders in the MPC browser; files download only when you open them
- MPC folders backed up to the cloud, or cloud-backed with optional free-up of unused files
- Cache on an SD card or USB drive, never the internal drive
- Conflicts keep both copies

## 1.0.0

First release. OneDrive and Google Drive for the Akai MPC standalone, shown as **Cloud Sync** in the MENU.

**What's in 1.0**
- Sign in with a QR code on your phone (Microsoft and Google accounts, several at once)
- Cloud folders appear in the MPC browser; files download only when you open them
- MPC folders backed up to the cloud, or cloud-backed with optional free-up of unused files
- Cache on an SD card or USB drive, never the internal drive
- Conflicts keep both copies

Needs open-mpc. The Cloud Sync tile needs MPC OS 3.10.1 or later; on older firmware it keeps syncing without the tile.
