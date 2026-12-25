package ui

import (
	"image"

	"mpccloudsync.com/cloudsync/internal/app"
)

// On-screen help: a "?" in the header opens the screen's help page, and a small "?" after a setting's name explains
// just that setting in a dialog.

type helpTopic struct{ title, text string }

// helper screens have a help page.
type helper interface{ Help() []helpTopic }

// Info shows a short explanation in a dialog with one button.
func (u *UI) Info(title, text string) {
	u.modal = &modal{title: title, text: text, yes: "Got it"}
	u.Invalidate()
}

// helpDot draws the small "?" badge centred on (cx, cy).
func helpDot(c *Canvas, cx, cy, rad int) {
	c.Circle(cx, cy, rad, cPanel2)
	c.TextCenter(image.Rect(cx-rad, cy-rad, cx+rad, cy+rad), "?", float64(rad)*1.3, true, cText)
}

// infoAfter puts a "?" right after the label (only where the label has room: not next to a stepper's buttons) of a toggle, stepper or row drawn in r (with the same label and sub as
// that widget) and opens title/text when tapped. Call it after drawing the widget so its tap wins over the row's.
func (u *UI) infoAfter(c *Canvas, r image.Rectangle, label, sub, title, text string) {
	ty := r.Min.Y + r.Dy()/2 + 9
	if sub != "" {
		ty = r.Min.Y + 40
	}
	cx := r.Min.X + 24 + TextWidth(label, 26, true) + 26
	cy := ty - 9
	helpDot(c, cx, cy, 15)
	// a bigger target than the dot: fingers on a 7" screen
	u.onTap(image.Rect(cx-30, cy-26, cx+30, cy+26).Add(image.Pt(c.DX, c.DY)), func() { u.Info(title, text) })
}

// helpScreen shows a screen's help topics as cards that scroll.
type helpScreen struct {
	of     string
	topics []helpTopic
	st     listState
}

func (h *helpScreen) Title() string { return "Help: " + h.of }

func (h *helpScreen) Draw(u *UI, c *Canvas, body image.Rectangle, s *app.Snapshot) {
	view := image.Rect(28, body.Min.Y+20, u.w-200, body.Max.Y-20)
	tw := view.Dx() - 64
	heights := make([]int, len(h.topics))
	total := 0
	for i, t := range h.topics {
		heights[i] = 40 + 40 + 32*len(Wrap(t.text, tw, 22, false)) + 12
		total += heights[i] + 14
	}
	h.st.view = view.Dy()
	h.st.content = total - 14
	h.st.clamp()
	u.hits = append(u.hits, hit{r: view, list: &h.st})
	cc := c.clipped(view)
	y := view.Min.Y - h.st.offset
	for i, t := range h.topics {
		r := image.Rect(view.Min.X, y, view.Max.X, y+heights[i])
		if r.Max.Y > view.Min.Y && r.Min.Y < view.Max.Y {
			cc.RoundRect(r, 16, cPanel)
			cc.Text(r.Min.X+32, r.Min.Y+50, t.title, 26, true, cText)
			cc.Paragraph(r.Min.X+32, r.Min.Y+92, tw, t.text, 22, false, cDim, 32)
		}
		y += heights[i] + 14
	}
	if h.st.content > h.st.view {
		u.scrollButtons(c, u.w-168, view.Min.Y, &h.st)
		track := image.Rect(view.Max.X+6, view.Min.Y, view.Max.X+12, view.Max.Y)
		c.RoundRect(track, 3, cPanel)
		th := max(40, track.Dy()*h.st.view/h.st.content)
		ty := track.Min.Y + (track.Dy()-th)*h.st.offset/max(1, h.st.content-h.st.view)
		c.RoundRect(image.Rect(track.Min.X, ty, track.Max.X, ty+th), 3, cDim)
	}
}

// ---- what each screen says

const (
	helpConflicts = "If a file changes on the MPC and in the cloud before they sync, Cloud Sync keeps both. The cloud's " +
		"version keeps the name, and the MPC's version is saved beside it as \"name (MPC conflict date time)\". To choose " +
		"the version you want to use, go to Recent activity, tap Conflicts, and then tap Resolve. The version you choose gets the " +
		"file's name, on the MPC and in the cloud. The other one remains in the same folder, with a name that says where it " +
		"came from. To choose once for every file, tap Resolve all."
	helpFreeUp = "Removes files you haven't opened for this long from the MPC, but only after they're safely in the cloud. " +
		"They remain in the Browser and download when you open them. Opening a file restarts its count. Tap - or + to " +
		"change the number, or tap the number to enter any number of days."
	helpKeepAll = "Downloads every file in this folder and never frees up space, so the whole folder works without " +
		"internet, for example at a gig. Syncing continues in both directions."
	helpUpdates = "After it starts, and then once a day, Cloud Sync checks mpccloudsync.com for a newer version and tells " +
		"you when one is available. It also sends an anonymous check-in: a random install number, the version and the chip " +
		"type. When you uninstall Cloud Sync, a last check-in says that it's gone. Nothing about you, your accounts or your " +
		"files is sent. Turn this off to stop all of it."
	helpUpdateNow = "Downloads the new version, checks it against its SHA-256 checksum and installs it. " +
		"Cloud Sync then restarts, and syncing continues. Check now looks for a new version right away."
	helpDrive = "The drive that keeps files you open from the cloud. A folder named Cloud appears on it in the Browser. " +
		"Only SD cards and USB drives are supported. You can change the drive only if you have no folders that started in the cloud."
	helpMirror = "Off by default, so deleting a file on the MPC leaves its copy in the cloud. When it's on, deleting a " +
		"file on the MPC deletes it in the cloud too, and the cloud keeps it in its recycle bin or trash for a while."
)

// helpStatuses explains each status a folder or account can show.
var helpStatuses = []helpTopic{
	{"Up to date", "Every change has synced."},
	{"Changes waiting", "Changes on the MPC or in the cloud haven't synced yet. Cloud Sync checks about once a minute."},
	{"Offline", "The MPC isn't connected to the internet. Files already on the MPC still open, and changes sync when the connection returns."},
	{"Sign in again", "OneDrive or Google Drive ended Cloud Sync's access, for example after you changed your password. Open the account and sign in to the same account. Folders wait until you do, and no files are lost."},
	{"Drive not connected", "The folder's SD card or USB drive isn't connected. Syncing continues when you connect it."},
	{"Files can't sync", "Some files can't sync. Tap the status to see which files and why."},
}

func (h *homeScreen) Help() []helpTopic {
	t := []helpTopic{
		{"Accounts", "Your OneDrive and Google Drive accounts. Tap an account to see its storage, sign in again or sign out. Add account signs in to another account with a QR code."},
		{"+ Add folder", "If you have more than one account, choose the one to use. Then choose where the files are now. For A folder on the MPC, choose the folder and the folder type. A Cloud Sync Folder syncs both ways, and a Backup Folder copies one way. For A folder in the cloud, choose a folder that's already in OneDrive. It appears in the Browser as a Cloud Sync Folder, and its files download when you open them."},
		{"Synced folders", "The badge on each folder's icon shows its type: arrows both ways for a Cloud Sync Folder, and a green up arrow for a Backup Folder. Each folder shows its cloud and account, its status and a bar. The bar shows how many files are on the MPC. For a Backup Folder, it shows how many are backed up. Tap a status such as 2 changes waiting to see those changes. When there are more accounts or folders than fit, each list scrolls on its own."},
	}
	t = append(t, helpStatuses...)
	return append(t,
		helpTopic{"Conflicts", helpConflicts},
		helpTopic{"Top right", "The list icon opens Recent activity. The gear opens Settings."},
		helpTopic{"Back to the MPC", "The MPC pauses while Cloud Sync is open. The arrow at the top left returns to the MPC, which carries on where it was. Syncing carries on in the background. To open Cloud Sync again, press Menu and tap Cloud Sync."})
}

func (p *providerScreen) Help() []helpTopic {
	return []helpTopic{
		{"OneDrive", "Personal, work and school Microsoft accounts. Supports folders on the MPC and folders that are already in the cloud."},
		{"Google Drive", "Any Google account. Supports MPC folders only, because Google Drive lets Cloud Sync see only the files Cloud Sync creates."},
	}
}

func (si *signInScreen) Help() []helpTopic {
	return []helpTopic{
		{"Signing in", "Scan the QR code with your phone, or open the address on any computer. Enter the code, sign in and approve access. The MPC never sees your password and remains signed in until you sign out."},
		{"Work or school accounts", "Some organizations allow only apps an administrator has approved. If Microsoft says you need approval, ask your IT department or use a personal account."},
		{"Expired code", "A code lasts about 15 minutes. To get a new one, go back and start again."},
	}
}

func (a *accountScreen) Help() []helpTopic {
	return []helpTopic{
		{"Storage", "The storage used across the whole account, not only by the MPC."},
		helpStatuses[3],
		{"Sign out", "Removes this account's folders from the MPC's Browser. Nothing is deleted from the cloud. For each Cloud Sync Folder, you choose whether to leave cloud-only files in the cloud or download them first."},
	}
}

func (d *driveScreen) Help() []helpTopic {
	return []helpTopic{
		{"Drive for cloud files", helpDrive},
		{"Choosing a drive", "Choose the drive with the most free space. Files you open from the cloud use space on it until they're freed up."},
	}
}

func (r *remoteBrowseScreen) Help() []helpTopic {
	return []helpTopic{
		{"Choosing a folder", "Tap a folder to open it, then tap Add to Browser. Add only the folders you use. Every file is listed on the MPC, but a file downloads only when you open it. It's always a Cloud Sync Folder: changes sync both ways, including files you delete. Folders that already sync are marked, and can't be chosen again."},
	}
}

func (l *localBrowseScreen) Help() []helpTopic {
	return []helpTopic{
		{"Choosing an MPC folder", "Open an SD card or USB drive and choose a folder, such as Projects or Samples. Then tap Use this folder. Folders on the MPC's internal drive aren't supported. Folders that already sync are marked, and can't be chosen again. A whole drive can only be a Backup Folder."},
	}
}

func (w *workModeScreen) Help() []helpTopic {
	return []helpTopic{
		{"Sync to", "The account you chose for this folder. To use another one, go back and choose it first."},
		{"Cloud Sync Folder", "Syncs both ways, including files you delete. Changes on the MPC go to the cloud, and changes in the cloud come to the MPC. With Google Drive, files you add from a computer don't come to the MPC, because of a Google limit. Files you haven't opened for a while are removed from the MPC after they're safely in the cloud. They download when you open them. The folder remains in the same place in the Browser."},
		{"Backup Folder", "Copies one way. Each change on the MPC is copied to the cloud. Nothing on the MPC is removed, and changes made in the cloud don't come back to it. A file you delete on the MPC remains in the cloud, unless you turn on Delete from the cloud too."},
		{"Where it's stored", "In the cloud, the folder is in MPCCloudSync › this MPC's name › the folder's name. In OneDrive, that's inside Documents. Each MPC has its own folder, so files from different MPCs never mix."},
	}
}

func (f *folderScreen) Help() []helpTopic {
	return []helpTopic{
		{"Status", "Tap the status to see what's behind it: the changes that are waiting, the files that can't sync, Sign in again or the sync history. While files transfer, the bar beside it shows how much is done."},
		{"File counts", "All files is every file in this folder. Files on the MPC open without internet. Cloud-only files download when you open them. Waiting to sync is how many changes haven't synced yet. Not syncing is how many files you stopped syncing. They're on the MPC only. In a Backup Folder, Backed up is how many files have been copied to the cloud."},
		{"Sync now", "Syncs this folder right away instead of at the next check, which happens about once a minute. The button shows Syncing… until it finishes. The status at the top shows the result."},
		{"Pause", "Stops syncing this folder until you tap Resume. Files already on the MPC still open, and changes wait."},
		{"Sync history", "Everything this folder uploaded and downloaded, newest first, with the files transferring now at the top. Tap an entry to see all of it."},
		{"Keep all files on the MPC", helpKeepAll},
		{"Free up after", helpFreeUp + " Default uses the setting in Settings."},
		{"Free up space now", "Removes every file that's safely in the cloud from the MPC right away."},
		{"Delete from the cloud too", helpMirror},
		{"Stop syncing", "Nothing is deleted from the cloud. A Backup Folder stops copying and remains as it is. A Cloud Sync Folder becomes a plain folder in the same place, and you choose whether to leave cloud-only files in the cloud or download them first."},
	}
}

func (st *settingsScreen) Help() []helpTopic {
	return []helpTopic{
		{"Drive for cloud files", helpDrive},
		{"Free up after", helpFreeUp + " This is the default. Each folder can have its own setting."},
		{"Check for updates", helpUpdates},
		{"Update now", helpUpdateNow},
		{"App ID", "The Microsoft and Google app registrations that Cloud Sync signs in with. To use your own, see SETUP.md on GitHub."},
		{"Uninstall Cloud Sync", "Removes Cloud Sync from the MPC. Every folder stops syncing, and the files on the MPC remain where they are. Nothing is deleted from the cloud."},
	}
}

func (us *uninstallScreen) Help() []helpTopic {
	return []helpTopic{
		{"What remains", "Every file on the MPC remains where it is. A Backup Folder remains as it is. A Cloud Sync Folder becomes a plain folder in the same place in the Browser. Cloud-only files remain in the cloud, and a note in the folder lists them. Nothing is deleted from OneDrive or Google Drive."},
		{"Download", "Downloads a folder's cloud-only files before uninstalling, so every file is on the MPC. It's offered only when the files fit on the drive, with room to spare. Download all turns it on for every folder that fits."},
		{"Changes that haven't synced", "If changes are waiting to sync, Cloud Sync asks whether to finish syncing first. The files are saved on the MPC and remain there either way."},
		{"Uninstall", "Downloads what you chose, then removes Cloud Sync from the MPC. If a download fails, nothing is uninstalled. To use Cloud Sync again, install it again and add your folders."},
	}
}

func (us *unsyncedScreen) Help() []helpTopic {
	return []helpTopic{
		{"The list", "The changes on the MPC that the cloud doesn't have yet, and why each one is waiting. Tap one to see all of it."},
		{"Finish syncing", "Syncs the changes now, also in folders you paused. This needs internet. When everything has synced, tap Uninstall. Cloud Sync doesn't uninstall on its own."},
		{"Uninstall now", "Uninstalls without syncing these changes. Changed and new files remain on the MPC, and the cloud keeps the versions it has. Files you deleted on the MPC remain in the cloud."},
	}
}

func (a *activityScreen) Help() []helpTopic {
	return []helpTopic{
		{"Filters", "Waiting: changes that haven't reached the cloud yet, and why each one is waiting. All: everything, newest first. Uploaded and Downloaded: only those. Problems: errors, and the folders with files that can't sync. Conflicts: files with two versions, for you to choose from."},
		{"Each entry", "On the left, the OneDrive or Google Drive icon shows which cloud, and the arrow shows the direction: green up arrows are uploads to the cloud, and blue down arrows are downloads to the MPC. The second line is the folder in the cloud, starting with the account. The third line says what happened, or why a change is waiting."},
		{"Entries", "Tap an entry to see all of it, including the full path, the exact time and any details from the cloud. The history keeps the latest 2,000 entries for all folders, and it remains after Cloud Sync restarts or updates."},
		{"Conflicts", helpConflicts},
	}
}

// updateNotice shows, once after the service starts and only on the home screen while someone is looking, that a
// newer version is out (and any notice published for this version).
func (u *UI) updateNotice(s *app.Snapshot) {
	up := s.Update
	if u.noted || !u.shown || u.modal != nil || up == nil || (up.Newer == "" && len(up.Notices) == 0) {
		return
	}
	if _, home := u.top().(*homeScreen); !home {
		return
	}
	u.noted = true
	title, text := "Message about Cloud Sync", ""
	if up.Newer != "" {
		title = "Update available"
		text = "Cloud Sync " + up.Newer + " is available. This MPC has " + up.Current + ". "
		if up.Message != "" {
			text += up.Message + " "
		}
		if up.CanUpdate {
			text += "Tap Update now to install it, or update later in Settings."
		} else {
			text += "To update, run the install command again. It's at mpccloudsync.com/setup.html."
		}
	}
	for _, n := range up.Notices {
		if text != "" {
			text += "\n\n"
		}
		text += n
	}
	m := &modal{title: title, text: text + "\n\nYou can turn update checks off in Settings.", yes: "Got it"}
	if up.Newer != "" && up.CanUpdate {
		m.yes, m.no, m.onYes = "Update now", "Later", u.updateNow
	}
	u.modal = m
}

func (p *problemsScreen) Help() []helpTopic {
	return []helpTopic{
		{"Files that can't sync", "Files the cloud refused, or that failed three times in a row. The rest of the folder syncs normally. Nothing is renamed, because renaming a file would break projects that use it."},
		{"Try again", "Tries every listed file again. Sync now and restarting Cloud Sync do too. A name the cloud doesn't allow fails again."},
		{"Stop syncing this file", "Stops trying the file and stops the warning. The file remains on the MPC and isn't synced or freed up. Stop syncing all does this for every listed file."},
		{"Resume syncing", "Tries the file again right away. If it still can't sync, it returns to the list with the reason."},
	}
}
