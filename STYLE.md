# MPC Cloud Sync style sheet

## Purpose and scope

All MPC Cloud Sync text follows the [Microsoft Writing Style Guide](https://learn.microsoft.com/style-guide/welcome/), with the product-specific rules below. Where this sheet is silent, the Microsoft guide decides.

This sheet covers:

- Everything shown on the MPC: screen titles, buttons, status, messages, toasts, and the help panels.
- The website: home, manual, license, and privacy pages.
- GitHub: README, SETUP.md, release notes, and commit-visible docs.
- Messages printed by the installer and the command line.

Code comments and test names are out of scope.

## Voice and tone

Write as a calm, expert colleague: direct, plain, and specific. The reader is a musician at the MPC, not an engineer.

- Address the reader as *you*. Refer to the product as *MPC Cloud Sync* (website, GitHub) or *Cloud Sync* (on the MPC). Don't use *we* except for a failure in Cloud Sync itself.
- Use present tense and active voice. Use past tense only for a finished event ("The upload stopped at 40%.").
- Lead with what matters to the reader: the result first, the reason second, the mechanism only if it changes what they do.
- One idea per sentence. Keep sentences under 20 words on the MPC and under 25 words in documentation.
- Use contractions (*it's*, *don't*, *can't*).
- Don't apologize, say *please*, or use exclamation marks. Apologize only when Cloud Sync itself fails or loses data ([sorry](https://learn.microsoft.com/style-guide/a-z-word-list-term-collections/s/sorry)).
- Don't blame the reader ("You entered an invalid name"). Describe the situation ("OneDrive doesn't allow this name").
- Avoid jargon: no *token*, *index*, *root*, *scope*, *API*, *daemon*, or *FUSE* outside developer documents.
- Be exact about safety: say plainly whether files are deleted, moved, kept, or downloaded. Say what could surprise the reader before it happens. For example, deleting a file in a Cloud Sync Folder deletes it on both sides.

## Terms

Use one name for each thing, everywhere. The left column is the name to use.

| Use | Meaning | Don't use |
| --- | --- | --- |
| MPC Cloud Sync | The product, on the website, on GitHub, and at first mention in a document | MPCCloudSync (except in folder names and URLs), the add-on, the add-in |
| app | What MPC Cloud Sync is: "a free app for Akai MPC standalone hardware", "the Cloud Sync app". Akai's word is *launcher*. Use it once in the manual, under Before you install, and on the license page. | add-in, tile, launcher (elsewhere) |
| user manual; install steps | The website's one page of instructions, `manual.html`. It starts with the install steps, at `manual.html#install`, and ends with restoring files. | setup guide, install page |
| From an SD card or USB drive; From the internet on the MPC | The two ways to install. | manual install, one-line install |
| the cloud | OneDrive and Google Drive together. Name the service when it matters which one, and say so when something works with only one. | the Cloud; OneDrive or Google Drive (when both are meant) |
| the MPC | The hardware and its software: "The MPC pauses while Cloud Sync is open". Write *the MPC software* only when the difference matters. | MPC (without *the*, except in names such as MPC 3.11) |
| this project | The people behind MPC Cloud Sync, when it has to be said: "This project never receives your files". The MIT license keeps its own words. | the author, the authors, the developer |
| Cloud Sync | The product on the MPC, and after first mention | CS, Sync |
| + Add folder; A folder on the MPC, A folder in the cloud | The button that adds a folder, and its two choices, named for where the files are now. A folder on the MPC becomes a Cloud Sync Folder or a Backup Folder. A folder in the cloud, OneDrive only, becomes a Cloud Sync Folder. | Cloud Folder, + Cloud Folder, + MPC folder, + OneDrive folder, remote folder |
| Which account?; Add another account | The first screen of + Add folder when there's more than one account, and the row that adds one. | destination, provider |
| Sync to; Folder type | The last screen for a folder on the MPC: the account that was chosen, then the choice of Cloud Sync Folder or Backup Folder. No type is chosen until the reader taps one. | destination, mode, sync with |
| changes waiting | Changes on the MPC or in the cloud that haven't synced yet. Tapping the status shows each one and why it's waiting. | pending, queued, in the queue |
| Sync history; Recent activity | Sync history lists one folder's uploads, downloads, and problems. Recent activity lists them for every folder. Both filter by Waiting, All, Uploaded, Downloaded, and Problems. | log, activity log, history (alone) |
| Uninstall Cloud Sync; Download; Download all | The Settings button and screen that remove Cloud Sync from the MPC. Download brings one folder's cloud-only files back first, and Download all does it for every folder. Uninstall confirms. | remove, delete, uninstall the add-in |
| Already synced | The mark on a folder in a list that can't be chosen, because it already syncs. | in use, added, taken |
| Finish syncing; Uninstall now | The two choices when someone uninstalls and changes haven't synced yet. Say that the files are saved on the MPC either way. | sync and uninstall, skip, no |
| check-in | The random install number, version, and chip type that Cloud Sync sends after it starts and then once a day, and the last one at an uninstall. This project counts installs from them. | install count, ping, telemetry, the count |
| restore your files; the restore command | Move the files on the MPC back to their original folders when Cloud Sync was deleted, or doesn't open or uninstall. Say that nothing is downloaded. | rescue, recover, repair |
| In the cloud only - MPC Cloud Sync.txt | The list left in a Cloud Sync Folder that stops syncing or is uninstalled, if it has cloud-only files. Where you name it, say that it's in that folder, or link to the manual's section about it. | readme, manifest, index |
| Backup Folder | An MPC folder copied one way to the cloud. Every file remains on the MPC, and changes made in the cloud don't come back to it. | backup folder, Keep backed up, Backed up (as a type) |
| Cloud Sync Folder | A folder that syncs both ways between the MPC and the cloud. It starts from a folder on the MPC or from a folder that's already in OneDrive. Files you haven't opened for a while remain in the cloud only and download when you open them. | Cloud Folder (as a separate type), cloud-backed, frees space, working folder, converted folder, two-way folder |
| MPC folder | Any folder on the MPC's SD card or drive (before or after it syncs) | local folder, working folder |
| free up, free up space | Remove a file from the MPC after it's safely in the cloud | evict, offload, release |
| in the cloud only; cloud-only files | Files that are in the cloud and not on the MPC. Write "Cloud-only files download when you open them". "Files in the cloud only download" can be read two ways. | remote, not local |
| All files; On the MPC; In the cloud only; Backed up; Waiting to sync; Not syncing | The numbers on a folder's screen. Each has a few plain words under its number, such as "Open without internet". Not syncing counts files the reader stopped syncing. | Files (alone), Cloud files, Cloud only, Waiting (alone), card (it reads as SD card) |
| pause, pauses | What MPC does while Cloud Sync is open: it doesn't close, and the project remains open. Also the folder button that stops syncing until the reader taps Resume. | freeze, suspend, sleep |
| the MPC's menu | What opens when you press **Menu**. Cloud Sync has a page of its own after the others, so steps say "tap the arrow on the right until you see **Cloud Sync**", not "go to the last page" | mode menu, launcher page |
| MPC update | A new version of the MPC's own software. After one, syncing starts again when someone opens Cloud Sync once. | firmware update |
| turn on the MPC, turn off the MPC | Say "when you turn on the MPC" for what starts by itself. | power on, power-on, boot |
| remain, remains | Doesn't move or change: a file on the MPC or in the cloud, a folder in the Browser, an account that's signed in | stay, stays |
| Stop syncing this file | Stop syncing a file that can't sync; it remains on the MPC. The buttons are Stop syncing this file and Stop syncing all; Resume syncing undoes it. Stop syncing alone is the folder button. | ignore, exclude |
| sync (verb), syncing, synced | Copy changes in either direction | synchronize, push, pull |
| sign in, sign out (verbs) | Start or end Cloud Sync's access to an account | log in, login, sign-in (as a noun) |
| account | A OneDrive or Google account signed in to Cloud Sync | provider, drive (for an account) |
| OneDrive, Google Drive | The services, by their own names; *work or school account* and *personal account* for OneDrive account types | provider, Graph, gdrive |
| Browser | The MPC's file browser, as Akai names it | browser (lowercase), file manager |
| conflict copy | The MPC's version saved beside the cloud's when both changed | duplicate, fork |
| conflicts to resolve; Resolve; Resolve all | Files with two versions for the reader to choose from. "The MPC's version" and "the cloud's version", or OneDrive's or Google Drive's, are the two. The one that isn't chosen *remains* with a new name. | merge, overwrite, winner, loser, local version, remote version |
| MPC 3.11 | The MPC's software version | MPC OS, firmware build, build ID (except in bug reports) |
| SD card, USB drive, internal drive | Where an MPC folder lives | SSD, disk, volume |

Keep the names Akai uses for the MPC itself (**Menu**, **Browser**, **Main** mode), with Akai's capitalization.

## Grammar, capitalization, and punctuation

- **Sentence case** for everything: screen titles, buttons, headings, table headers, and menu labels ("Free up space now", not "Free Up Space Now"). Capitalize only proper nouns and the first word.
- **Verbs for actions:** *tap* for buttons and items on the MPC's touchscreen, *press* for a physical MPC control ("Press **Menu**"), *enter* for typed values, *open* for screens and files, *go to* for a screen reached through others, *choose* when the reader picks one of several options, such as an account, a folder, or a folder type. Use *select* for things in a web page, and for the check boxes in the MPC's **Preferences**. Use *turn on* and *turn off* for switches and features, not *enable* and *disable*. Don't use *click*. This departs from Microsoft's device-neutral [guidance on describing UI interactions](https://learn.microsoft.com/style-guide/procedures-instructions/describing-interactions-with-ui) because the MPC is touch-only.
- **UI names in documents:** bold, with the capitalization shown on screen ("Tap **Sync now**"). Don't add *button* or *option*.
- **Periods:** end full sentences with a period, including in messages and help. Don't end buttons, labels, titles, status words or list items that aren't sentences with a period.
- **Colons:** only to introduce a list or a label's value ("Last checked: just now"). Don't join two sentences with a colon; write two sentences.
- **Commas in lists:** in a list of three or more, put a comma before *and* or *or* ("accounts, folders, and settings"). This is Microsoft's [rule](https://learn.microsoft.com/style-guide/punctuation/commas).
- **Parentheses:** avoid them. If the aside matters, make it a sentence; if it doesn't, cut it. They're fine around a count or a value in a label, such as "Waiting (3)" or "Default (365 days)".
- **Dashes:** an em dash (—) with no spaces, sparingly. Never two in one sentence.
- **Quotation marks:** straight quotes in code and commands; around a quoted message or file name in documents (the "Files that can't sync" list).
- **Lists:** two to seven items, all the same form (all nouns or all starting with a verb). Numbered for steps, bulleted otherwise.
- **Numbers:** numerals for all counts, sizes, days, and tries ("3 files", "5 GB", "365 days", "3 times in a row"). In other sentences, spell out zero through nine ("two ways to install"). A space between the number and its unit. Use commas in numbers of 1,000 and more.
- **Ellipsis (…):** only to show that something is in progress ("Checking for updates…"). Use the single ellipsis character, not three periods, except in installer and terminal output, which uses three periods because the MPC's terminal font may not have the character.
- **Abbreviations:** no *e.g.*, *i.e.*, *etc.*, *approx.* Write *for example*, *that is*, *and so on*.
- **Places on the screen:** *upper left*, *upper right*, *lower left*, and *lower right*, not *top left* or *bottom right*. Add a hyphen before a noun ("the upper-right corner").
- **American English** spelling (*color*, *canceled*, *license*, *anymore*).

## Patterns

| Text | Form | Example |
| --- | --- | --- |
| Button | Verb first, 1–4 words, sentence case, no period | Sync now · Stop syncing this file · Sign in again |
| Screen title | Noun phrase naming the screen | Files that can't sync · Sync history |
| Status | One to four words, no period; a count when it helps | Up to date · 3 changes waiting · Offline |
| Toast (short confirmation) | What happened, past tense, one sentence | 2 files remain on the MPC. |
| Error message | 1. What happened. 2. What it means for the files. 3. What to do. Each a short sentence; skip 2 or 3 if there's nothing to say | Can't upload "Kick.wav". OneDrive doesn't allow a "?" in names. The file remains on the MPC. |
| Confirmation question | The question, then the consequence, then buttons named for the outcome | Stop syncing? Changes are no longer copied. The copy in the cloud remains. **Stop syncing** · **Cancel** |
| Help (?) panel | A bold term, then 1–3 sentences: what it does, when to use it, what happens to files | **Free up after:** Removes files you haven't opened for this long from the MPC. They remain in the cloud and download when you open them. |
| Procedure (website, manual) | Numbered steps, one action each, starting with a verb; the result in a separate sentence when it isn't obvious | 1. On the MPC, press **Menu**. 2. Tap **Cloud Sync**. |
| Release notes | A one-sentence summary, then a bulleted list in order of impact: what changed for the reader, not how it was built. Bugs as "Fixed: …" | Fixed: Google Drive folders stopped with "File not found" when added. |

Show technical details (HTTP codes, IDs, paths) only in a **Details** line under the message or in logs, never as the message itself.

## Exceptions

- The **Thank you!** text above the donate button on the home page is a personal note. It keeps its exclamation marks and *I'm*.
- The MIT license keeps its own words.
- Release notes for versions that are already out keep their words, apart from spelling.

## Before and after

| Where | Before | After |
| --- | --- | --- |
| Folder error | not found: HTTP 404 notFound: File not found: 0AH6OQbi0qhk5Uk9PVA. | Can't reach this folder in Google Drive. Nothing was uploaded. To try again, tap **Sync now**. *Details: HTTP 404, file not found.* |
| Can't-sync list | Projects: 2 files are left out of syncing. Everything else carries on. Leave one on the MPC only to stop the warning: it isn't synced or freed up, and you can sync it again later. | 2 files in Projects can't sync. The rest of the folder synced normally. To stop the warning for a file, tap **Stop syncing this file**. The file remains on the MPC and isn't synced or freed up. |
| Can't-sync reason | The cloud couldn't find where this goes | The folder for this file is missing in OneDrive. |
| Folder type card | Cloud-backed, frees space — The folder stays in the same place in the browser, but files you haven't opened for 365 days are removed from the MPC once they're safely in the cloud. | **Cloud Sync Folder** Syncs both ways, including files you delete. Changes on the MPC go to the cloud, and changes in the cloud come to the MPC. Files you haven't opened for 365 days are removed from the MPC after they're safely in the cloud. They download when you open them. The folder remains in the same place in the Browser. |
| Help (?) | Shown when Microsoft or Google has ended the sign-in (a password change, say). | **Sign in again** Appears when OneDrive or Google Drive ends Cloud Sync's access, for example after you change your password. Sign in to the same account to continue. Folders wait until you do, and no files are lost. |
| Release notes | **Google Drive folders work.** Adding an MPC folder on Google Drive stopped with "File not found" (1.2.10 didn't fix it). | Fixed: Adding an MPC folder to Google Drive stopped with "File not found." |
