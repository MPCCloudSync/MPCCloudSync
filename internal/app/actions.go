package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/msauth"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// ---- sign-in ----

// StartSignIn begins a device-code sign-in for "onedrive" or "gdrive". The code shows in Snapshot().SignIn.
func (a *App) StartSignIn(provider string) {
	if provider == "" {
		provider = "onedrive"
	}
	a.CancelSignIn()
	ctx, cancel := context.WithCancel(a.ctx)
	st := &signIn{provider: provider, state: "starting", cancel: cancel}
	a.mu.Lock()
	a.sign = st
	a.mu.Unlock()
	a.notify()
	cfg := a.authFor(provider)
	go func() {
		set := func(f func()) {
			a.mu.Lock()
			if a.sign == st {
				f()
			}
			a.mu.Unlock()
			a.notify()
		}
		fail := func(err error) {
			msg := err.Error()
			switch {
			case errors.Is(err, msauth.ErrNoClient):
				msg = "No app ID is set up for this service. See SETUP.md."
			case errors.Is(err, msauth.ErrDeclined):
				msg = "You declined access, so Cloud Sync isn't signed in."
			case errors.Is(err, msauth.ErrExpired):
				msg = "The code expired. Try again."
			case errors.Is(err, context.Canceled):
				return
			case errors.Is(err, ErrNoDriveAccess): // says it all
			default:
				msg = "Check that the MPC is connected to the internet, and try again. Details: " + err.Error()
				var oe *msauth.OAuthError
				if errors.As(err, &oe) && strings.Contains(oe.Desc, "AADSTS") {
					msg = "Microsoft didn't let Cloud Sync sign in. Details: " + oe.Error()
					if strings.Contains(oe.Desc, "AADSTS50105") || strings.Contains(oe.Desc, "AADSTS65001") || strings.Contains(oe.Desc, "AADSTS90094") {
						msg = "Your organization requires an administrator to approve MPC Cloud Sync first."
					}
				}
			}
			set(func() { st.state, st.err = "error", msg })
		}
		code, err := cfg.Start(ctx)
		if err != nil {
			fail(err)
			return
		}
		set(func() { st.code, st.state = code, "waiting" })
		tok, err := cfg.Wait(ctx, code)
		if err != nil {
			fail(err)
			return
		}
		who, err := a.finishSignIn(ctx, provider, tok)
		if err != nil {
			fail(err)
			return
		}
		set(func() { st.state, st.who = "done", who })
	}()
}

// CancelSignIn stops a sign-in in progress (and clears a finished one).
func (a *App) CancelSignIn() {
	a.mu.Lock()
	if a.sign != nil {
		a.sign.cancel()
		a.sign = nil
	}
	a.mu.Unlock()
	a.notify()
}

// ErrNoDriveAccess: a Google sign-in that didn't grant access to Drive.
var ErrNoDriveAccess = errors.New("Google didn't give MPC Cloud Sync access to Google Drive. Try again, and on the " +
	"approval page, allow access to the Google Drive files that MPC Cloud Sync creates.")

func (a *App) finishSignIn(ctx context.Context, provider string, tok msauth.Token) (string, error) {
	if provider == "gdrive" && tok.Scope != "" && !strings.Contains(" "+tok.Scope+" ", " "+msauth.GoogleDriveScope+" ") {
		return "", ErrNoDriveAccess
	}
	src := msauth.NewSource(a.authFor(provider), tok, nil)
	info, err := a.newProvider(provider, src).Info(ctx)
	if err != nil {
		if provider == "gdrive" && strings.Contains(err.Error(), "insufficientPermissions") {
			return "", ErrNoDriveAccess
		}
		return "", err
	}
	tok2 := tok
	a.mu.Lock()
	// the same person again: new tokens for the account they already have
	for _, ac := range a.accounts {
		if ac.file.UserID == info.UserID && ac.file.Provider == provider {
			ac.file.Token = tok2
			f := ac.file
			a.mu.Unlock()
			if err := a.saveAccount(f); err != nil {
				a.logf("saving tokens: %v", err)
			}
			// a fresh source, so a "sign in again" state clears
			a.mu.Lock()
			delete(a.accounts, f.ID)
			a.mu.Unlock()
			if ac.cancel != nil {
				ac.cancel()
			}
			nac := a.addAccount(f)
			a.mu.Lock()
			nac.info = info // the screens read it as soon as the account is there
			a.mu.Unlock()
			a.runAccount(nac)
			for _, rt := range a.rootsOf(f.ID) {
				rt.r.Wake()
			}
			return info.Email, nil
		}
	}
	label := a.labelFor(provider, info)
	prefix := map[string]string{"onedrive": "od-", "gdrive": "gd-"}[provider]
	af := AccountFile{ID: prefix + newID(info.UserID), Provider: provider, Label: label, UserID: info.UserID,
		DisplayName: info.DisplayName, Email: info.Email, DriveType: info.DriveType, Token: tok2}
	a.mu.Unlock()
	if err := a.saveAccount(af); err != nil {
		return "", err
	}
	ac := a.addAccount(af)
	a.mu.Lock()
	ac.info = info
	a.mu.Unlock()
	a.runAccount(ac)
	a.emit(vault.Event{Time: time.Now(), Kind: "info", Text: "Signed in to " + label + " as " + info.Email})
	return info.Email, nil
}

// labelFor names an account the way its folder shows in the browser (a.mu held).
func (a *App) labelFor(provider string, info cloud.AccountInfo) string {
	label := "OneDrive"
	if provider == "gdrive" {
		label = "Google Drive"
	} else if info.DriveType == "business" {
		dom := info.Email
		if i := strings.LastIndexByte(dom, '@'); i >= 0 {
			dom = dom[i+1:]
		}
		label = "OneDrive - " + dom
	}
	taken := func(l string) bool {
		for _, ac := range a.accounts {
			if ac.file.Label == l {
				return true
			}
		}
		return false
	}
	if taken(label) {
		user := info.Email
		if i := strings.IndexByte(user, '@'); i > 0 {
			user = user[:i]
		}
		label = label + " (" + user + ")"
	}
	for n := 2; taken(label); n++ {
		label = fmt.Sprintf("%s %d", strings.TrimRight(label, " 0123456789"), n)
	}
	return safeLabel(label)
}

func safeLabel(s string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune("\"*:<>?/\\|", r) {
			return '-'
		}
		return r
	}, s)
}

// RemoveAccount signs an account out and removes its folders. Cloud-backed folders become plain folders again:
// with every file downloaded first (bringBack), or with the files on the MPC only, the rest staying in the cloud
// and listed in the folder.
func (a *App) RemoveAccount(id string, bringBack bool) error {
	for _, rt := range a.rootsOf(id) {
		var err error
		if bringBack {
			err = a.RemoveRoot(rt.r.SpecCopy().ID, true)
		} else {
			err = a.RemoveRootLeaveInCloud(rt.r.SpecCopy().ID)
		}
		if err != nil {
			return err
		}
	}
	a.mu.Lock()
	var waiting []string
	for wid, s := range a.waiting {
		if s.Account == id {
			waiting = append(waiting, wid)
		}
	}
	a.mu.Unlock()
	for _, wid := range waiting {
		if err := a.RemoveRoot(wid, true); err != nil {
			return err
		}
	}
	a.mu.Lock()
	ac := a.accounts[id]
	delete(a.accounts, id)
	a.mu.Unlock()
	if ac != nil && ac.cancel != nil {
		ac.cancel()
	}
	if ac != nil {
		// end the sign-in at the provider where it can (Google), so a copy made earlier stops working too
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		a.mu.Lock()
		f := ac.file
		a.mu.Unlock()
		a.revoke(ctx, f)
		cancel()
	}
	a.forgetToken(id)
	os.Remove(a.accountFile(id))
	os.Remove(a.uploadsFile(id))
	a.notify()
	return nil
}

// ---- storage ----

// ErrInternal: version 1 works on SD cards and external drives only, never the MPC's own internal drive.
// ErrNoGoogleCloudFolders: Google's device sign-in only allows drive.file, which can't see folders already in a Drive.
var ErrNoGoogleCloudFolders = errors.New("Google Drive can't show folders that are already in your Drive. To sync a folder on your MPC, tap + Add folder, then A folder on the MPC.")

var ErrInternal = errors.New("Cloud Sync supports SD cards and USB drives only, not the MPC's internal drive.")

// Drives lists the drives Cloud Sync may use: SD cards and external drives that can be written to.
func (a *App) Drives() []device.Drive {
	var out []device.Drive
	for _, d := range device.Drives() {
		if !d.ReadOnly && !d.Internal && !device.IsSystemPath(d.Path) {
			out = append(out, d)
		}
	}
	return out
}

// isInternal reports whether p is on the MPC's own storage.
func (a *App) isInternal(p string) bool {
	if p == "" {
		return false
	}
	if device.IsSystemPath(p) {
		return true
	}
	mr := a.mountRoot(p)
	for _, d := range device.Drives() {
		if d.Path == mr {
			return d.Internal
		}
	}
	return false
}

// external returns the SD card or external drive p is on.
func (a *App) external(p string) (device.Drive, error) {
	if a.isInternal(p) {
		return device.Drive{}, ErrInternal
	}
	mr := a.mountRoot(p)
	for _, d := range a.Drives() {
		if d.Path == mr {
			return d, nil
		}
	}
	return device.Drive{}, errors.New("That folder isn't on a connected SD card or USB drive that Cloud Sync can write to.")
}

// SetStorageDrive picks the drive for downloaded cloud files and the Cloud folder. Only before any cloud folder exists.
func (a *App) SetStorageDrive(p string) error {
	if d, err := a.external(p); err != nil {
		return err
	} else if d.Path != p {
		return errors.New("Choose the drive itself, not a folder on it.")
	}
	a.mu.Lock()
	for _, s := range a.cfg.Roots {
		if s.Kind == vault.KindCloud {
			a.mu.Unlock()
			return errors.New("Stop syncing the folders that started in the cloud first. Their files are on the current drive.")
		}
	}
	old := a.cfg.StorageDrive
	a.cfg.StorageDrive = p
	err := a.saveConfig()
	a.mu.Unlock()
	if err == nil && old != p {
		a.movePrivate(old) // sign-ins and the history go with it
	}
	go a.notify()
	return err
}

// cloudDir is where cloud folders appear in the browser (a.mu held).
func (a *App) cloudDir() (string, error) {
	if a.cfg.StorageDrive == "" {
		return "", errors.New("Choose a drive for cloud files first.")
	}
	if a.isInternal(a.cfg.StorageDrive) {
		return "", ErrInternal
	}
	for _, d := range device.Drives() {
		if d.Path == a.cfg.StorageDrive {
			return filepath.Join(device.DocumentsDir(d), "Cloud"), nil
		}
	}
	if fi, err := os.Stat(a.cfg.StorageDrive); err == nil && fi.IsDir() {
		return filepath.Join(a.cfg.StorageDrive, "Cloud"), nil
	}
	return "", errors.New("The drive for cloud files isn't connected.")
}

func (a *App) storeDir(onDrive, id string) string {
	return filepath.Join(onDrive, ".mpccloudsync", "roots", id)
}

// ---- browsing ----

// RemoteFolder is a folder in a cloud drive.
type RemoteFolder struct {
	Name, Path string
	Synced     bool // already syncs with this MPC, or is inside a folder that does
}

// cantOpenRemote says why a cloud folder's list can't be shown, and what to do.
func cantOpenRemote(err error) error {
	switch {
	case errors.Is(err, cloud.ErrAuth):
		return fmt.Errorf("Sign in to this account again. Details: %w", err)
	case errors.Is(err, cloud.ErrNotFound):
		return fmt.Errorf("This folder is no longer in the cloud. Go back and choose another one. Details: %w", err)
	}
	return fmt.Errorf("Couldn't open this folder. Check that the MPC is connected to the internet, and try again. Details: %w", err)
}

// ListRemoteFolders lists the folders in a cloud folder (for "Add a cloud folder").
func (a *App) ListRemoteFolders(ctx context.Context, acct, p string) ([]RemoteFolder, int, error) {
	prov, err := a.provider(acct)()
	if err != nil {
		return nil, 0, err
	}
	it, err := prov.ItemByPath(ctx, p)
	if err != nil {
		return nil, 0, cantOpenRemote(err)
	}
	kids, err := prov.Children(ctx, it.ID)
	if err != nil {
		return nil, 0, cantOpenRemote(err)
	}
	var out []RemoteFolder
	files := 0
	for _, k := range kids {
		if k.Folder {
			full := strings.TrimRight(p, "/") + "/" + k.Name
			out = append(out, RemoteFolder{Name: k.Name, Path: full, Synced: a.CantAddCloud(acct, full) != ""})
		} else {
			files++
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, files, nil
}

// LocalFolder is a folder on the MPC.
type LocalFolder struct {
	Name, Path string
	Synced     bool // already a synced folder (or inside one)
}

// ListLocalFolders lists the folders in p ("" = the drives).
func (a *App) ListLocalFolders(p string) ([]LocalFolder, error) {
	var out []LocalFolder
	if p == "" {
		for _, d := range a.Drives() {
			out = append(out, LocalFolder{Name: d.Label, Path: d.Path})
		}
		return out, nil
	}
	if _, err := a.external(p); err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(p)
	if err != nil {
		return nil, fmt.Errorf("Couldn't open this folder. Check that its drive is connected. Details: %w", err)
	}
	a.mu.Lock()
	cloudDir, _ := a.cloudDir()
	roots := append([]vault.Spec(nil), a.cfg.Roots...)
	a.mu.Unlock()
	for _, e := range ents {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		full := filepath.Join(p, e.Name())
		if full == cloudDir {
			continue
		}
		lf := LocalFolder{Name: e.Name(), Path: full}
		for _, s := range roots {
			lp := s.LocalPath
			if lp != "" && (full == lp || strings.HasPrefix(full, lp+"/")) {
				lf.Synced = true
			}
		}
		out = append(out, lf)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// ---- adding and removing folders ----

func (a *App) addSpec(s vault.Spec) error {
	a.mu.Lock()
	a.cfg.Roots = append(a.cfg.Roots, s)
	err := a.saveConfig()
	a.mu.Unlock()
	if err != nil {
		return err
	}
	if err := a.startRoot(s, true); err != nil {
		return err
	}
	a.wakeAccount(s.Account)
	a.notify()
	return nil
}

func (a *App) wakeAccount(id string) {
	a.mu.Lock()
	ac := a.accounts[id]
	a.mu.Unlock()
	if ac != nil {
		select {
		case ac.wake <- struct{}{}:
		default:
		}
	}
}

// CantAddCloud says why a folder in an account can't be added to the Browser, or "". The screens ask before they offer
// it. A folder that already syncs, or is inside one, would be on the MPC twice. A folder with a synced folder in it,
// such as Documents, is fine: each of them gets every change.
func (a *App) CantAddCloud(acct, remotePath string) string {
	p := strings.ToLower(strings.TrimRight(remotePath, "/"))
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.cfg.Roots {
		q := strings.ToLower(strings.TrimRight(s.RemotePath, "/"))
		if s.Account == acct && p == q {
			return "This folder already syncs with the MPC."
		}
		if s.Account == acct && strings.HasPrefix(p, q+"/") {
			return "This folder is inside a folder that already syncs with the MPC."
		}
	}
	return ""
}

// CantAdd says why a folder on the MPC can't be added at all (cant), or not as a Cloud Sync Folder (cantSync), or "". The
// screens ask before they offer it.
func (a *App) CantAdd(local string) (cant, cantSync string) {
	local = filepath.Clean(local)
	if _, err := a.external(local); err != nil {
		return err.Error(), ""
	}
	base, mr := filepath.Base(local), a.mountRoot(local)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.cfg.Roots {
		for _, p := range []string{s.LocalPath, s.MountPath} {
			switch {
			case p == "":
			case local == p || strings.HasPrefix(local, p+"/"):
				return "This folder already syncs.", ""
			case strings.HasPrefix(p, local+"/"):
				return base + " has a folder in it that already syncs. Choose another folder in it.", ""
			}
		}
	}
	if dir, _ := a.cloudDir(); dir != "" && (local == dir || strings.HasPrefix(local, dir+"/")) {
		return "This folder is inside the Cloud folder.", ""
	}
	if mr == local || (filepath.Dir(local) == mr && (base == "MPC Documents" || base == "Force Documents")) {
		return "", base + " can only be a Backup Folder. For a Cloud Sync Folder, choose a folder in it, such as Projects."
	}
	return "", ""
}

// AddCloudFolder shows a cloud folder in the browser.
func (a *App) AddCloudFolder(acct, remotePath string, keepLocal bool) error {
	a.mu.Lock()
	ac := a.accounts[acct]
	if ac != nil && ac.file.Provider == "gdrive" {
		a.mu.Unlock()
		return ErrNoGoogleCloudFolders
	}
	dir, err := a.cloudDir()
	drive := a.cfg.StorageDrive
	a.mu.Unlock()
	if ac == nil {
		return errors.New("That account isn't signed in.")
	}
	if why := a.CantAddCloud(acct, remotePath); why != "" {
		return errors.New(why)
	}
	if err != nil {
		return err
	}
	name := filepath.Base(remotePath)
	if remotePath == "/" || remotePath == "" {
		name, remotePath = "My files", "/"
	}
	mp := filepath.Join(dir, ac.file.Label, name)
	a.mu.Lock()
	for _, s := range a.cfg.Roots {
		if s.MountPath == mp {
			mp = mp + " 2"
		}
	}
	a.mu.Unlock()
	id := "c-" + newID(remotePath)
	return a.addSpec(vault.Spec{ID: id, Kind: vault.KindCloud, Account: acct, Label: name, RemotePath: remotePath,
		MountPath: mp, StoreDir: a.storeDir(drive, id), KeepLocal: keepLocal, FreeUpDays: -1, Drive: a.mountRoot(drive)})
}

// AddWorkingFolder keeps an MPC folder in the cloud: as a backup (mode backup) or converted to a cloud-backed folder
// that frees up space (mode cloudbacked).
func (a *App) AddWorkingFolder(acct, local string, kind vault.Kind) error {
	local = filepath.Clean(local)
	fi, err := os.Stat(local)
	if err != nil || !fi.IsDir() {
		return errors.New("That folder no longer exists.")
	}
	if _, err := a.external(local); err != nil {
		return err
	}
	cant, cantSync := a.CantAdd(local)
	if cant != "" {
		return errors.New(cant)
	}
	if cantSync != "" && kind == vault.KindCloudBacked {
		return errors.New(cantSync)
	}
	mr := a.mountRoot(local)
	a.mu.Lock()
	ac := a.accounts[acct]
	devName := a.cfg.DeviceName
	a.mu.Unlock()
	if ac == nil {
		return errors.New("That account isn't signed in.")
	}
	name := filepath.Base(local)
	base := a.cloudBase(acct) + "/MPCCloudSync/" + devName
	remote := base + "/" + name
	a.mu.Lock()
	for taken := true; taken; {
		taken = false
		for _, s := range a.cfg.Roots {
			if s.Account == acct && strings.EqualFold(s.RemotePath, remote) {
				taken = true
				remote = base + "/" + name + " (" + filepath.Base(mr) + ")"
				if strings.EqualFold(s.RemotePath, remote) {
					remote += " " + newID(local)
				}
			}
		}
	}
	a.mu.Unlock()
	id := "w-" + newID(local)
	switch kind {
	case vault.KindBackup:
		store := a.storeDir(mr, id)
		return a.addSpec(vault.Spec{ID: id, Kind: vault.KindBackup, Account: acct, Label: name, RemotePath: remote,
			LocalPath: local, StoreDir: store, FreeUpDays: 0, Drive: mr})
	case vault.KindCloudBacked:
		return a.convert(id, acct, name, remote, local, mr)
	}
	return errors.New("unknown kind")
}

func (a *App) setBusy(text string, done float64) {
	a.mu.Lock()
	a.busy, a.busyDone = text, done
	a.mu.Unlock()
	a.notify()
}

// convert turns a working folder into a cloud-backed one: its contents move to a store on the same drive (a rename,
// nothing is copied) and the folder is served from there.
func (a *App) convert(id, acct, name, remote, local, mountRoot string) error {
	if a.fuseErr != "" && !a.opt.NoMount {
		return errors.New(a.fuseErr + " Details: " + a.fuseTech)
	}
	store := a.storeDir(mountRoot, id)
	spec := vault.Spec{ID: id, Kind: vault.KindCloudBacked, Account: acct, Label: name, RemotePath: remote,
		MountPath: local, LocalPath: local, StoreDir: store, FreeUpDays: -1, Drive: mountRoot}
	a.setBusy("Moving "+name+" into the cloud folder", 0)
	defer a.setBusy("", 0)
	files := filepath.Join(store, "files")
	if err := os.MkdirAll(filepath.Dir(files), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(files); err == nil {
		return errors.New("Cloud Sync's storage for this folder already exists at " + files + ".")
	}
	a.dropOldNote(local, spec)
	if err := os.Rename(local, files); err != nil {
		return fmt.Errorf("Couldn't move the folder. Close any project from it and try again. Details: %w", err)
	}
	if err := os.Mkdir(local, 0o755); err != nil {
		os.Rename(files, local)
		return err
	}
	a.mu.Lock()
	a.cfg.Roots = append(a.cfg.Roots, spec)
	err := a.saveConfig()
	a.mu.Unlock()
	if err != nil {
		os.Remove(local)
		os.Rename(files, local)
		return err
	}
	if err := a.startRoot(spec, true); err != nil {
		return err
	}
	a.mu.Lock()
	rt := a.roots[id]
	a.mu.Unlock()
	rt.r.Save() // startRoot took in the folder's files
	a.wakeAccount(acct)
	a.emit(vault.Event{Time: time.Now(), Root: id, Kind: "info", Text: name + " is now a Cloud Sync Folder. Uploading its files."})
	return nil
}

// RemoveRoot stops syncing a folder. A Cloud Sync Folder is brought back to a plain folder on the MPC first, in the
// same place in the Browser, with every file downloaded. force skips waiting for changes still to upload (they remain
// in the folder on the MPC).
func (a *App) RemoveRoot(id string, force bool) error {
	a.mu.Lock()
	rt := a.roots[id]
	ws, waiting := a.waiting[id]
	a.mu.Unlock()
	if rt == nil && waiting {
		if ws.Kind == vault.KindCloudBacked {
			return errors.New("Connect the folder's drive first. Its files need to return to it.")
		}
		a.mu.Lock()
		delete(a.waiting, id)
		a.removeSpecLocked(id)
		err := a.saveConfig()
		a.mu.Unlock()
		a.notify()
		return err
	}
	if rt == nil {
		a.mu.Lock()
		f, failed := a.failed[id]
		a.mu.Unlock()
		if !failed {
			return errors.New("That folder isn't syncing.")
		}
		return a.removeFailed(f.spec)
	}
	s := rt.r.SpecCopy()
	ctx := a.ctx
	st := rt.r.Status()
	if s.Kind == vault.KindCloud && st.Pending > 0 && !force {
		pctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		rt.r.Push(pctx)
		cancel()
		if rt.r.Status().Pending > 0 {
			return fmt.Errorf("%d changes haven't synced yet. Wait for them to finish, then try again.", rt.r.Status().Pending)
		}
	}
	if s.Kind == vault.KindCloudBacked || s.Kind == vault.KindCloud {
		if err := a.bringBack(ctx, rt); err != nil {
			return err
		}
	} else {
		a.stopRoot(rt)
		if s.MountPath != "" {
			os.Remove(s.MountPath) // empty once unmounted
			os.Remove(filepath.Dir(s.MountPath))
		}
		os.RemoveAll(s.StoreDir)
	}
	a.mu.Lock()
	delete(a.roots, id)
	a.removeSpecLocked(id)
	err := a.saveConfig()
	a.mu.Unlock()
	a.notePlaces(s.Drive)
	a.notify()
	return err
}

func (a *App) removeSpecLocked(id string) {
	for i, x := range a.cfg.Roots {
		if x.ID == id {
			a.cfg.Roots = append(a.cfg.Roots[:i], a.cfg.Roots[i+1:]...)
			return
		}
	}
}

// bringBack downloads everything of a Cloud Sync Folder and puts it back as a plain folder, in the same place in the
// Browser.
func (a *App) bringBack(ctx context.Context, rt *rootRT) error {
	s := rt.r.SpecCopy()
	if err := roomFor(rt); err != nil {
		return err
	}
	if p, err := a.fetchAll(ctx, rt, "Bringing "+s.Label+" back to the MPC"); err != nil {
		return fmt.Errorf("Couldn't download %s, so %s remains a Cloud Sync Folder. Details: %w", p, s.Label, err)
	}
	a.setBusy("Putting "+s.Label+" back", 1)
	defer a.setBusy("", 0)
	pctx, cancel := context.WithTimeout(ctx, time.Minute)
	rt.r.Push(pctx) // a last upload of recent changes; everything is on the MPC either way
	cancel()
	if _, err := a.releaseCloudBacked(rt); err != nil {
		return err
	}
	a.emit(vault.Event{Time: time.Now(), Kind: "info", Text: s.Label + " is a plain folder on the MPC again"})
	return nil
}

// fetchAll downloads every file of a folder that's in the cloud only, saying how far it has got in the busy bar. On a
// failure it returns the file that didn't download.
func (a *App) fetchAll(ctx context.Context, rt *rootRT, what string) (string, error) {
	defer a.setBusy("", 0)
	// It looks again when it's done, because a file can come from the cloud or get a new name meanwhile.
	for round := 0; ; round++ {
		paths := rt.r.CloudOnlyPaths()
		if len(paths) == 0 {
			return "", ctx.Err()
		}
		if round == 5 {
			return paths[0], errors.New("Files in this folder are still changing. Try again later.")
		}
		busy := func(n int) {
			a.setBusy(fmt.Sprintf("%s: %s of %s", what, commas(min(n+1, len(paths))), commas(len(paths))), float64(n)/float64(len(paths)))
		}
		busy(0)
		bad, first := "", error(nil)
		rt.r.FetchAll(ctx, paths, func(n int, p string, err error) bool {
			if err != nil && first == nil {
				bad, first = p, err
			}
			busy(n)
			return first == nil
		})
		if first == nil {
			first = ctx.Err()
		}
		if first != nil {
			return bad, first
		}
	}
}

// ---- options ----

func (a *App) updateSpec(id string, f func(*vault.Spec)) error {
	a.mu.Lock()
	rt := a.roots[id]
	if rt == nil {
		a.mu.Unlock()
		return errors.New("That folder isn't syncing.")
	}
	for i := range a.cfg.Roots {
		if a.cfg.Roots[i].ID == id {
			f(&a.cfg.Roots[i])
		}
	}
	err := a.saveConfig()
	a.mu.Unlock()
	rt.r.UpdateSpec(f) // under the folder's own lock, after a.mu (the folder's events take a.mu)
	a.notify()
	return err
}

// SetKeepLocal keeps every file of a folder on the MPC (and downloads the rest), or lets them be freed up again.
func (a *App) SetKeepLocal(id string, on bool) error {
	err := a.updateSpec(id, func(s *vault.Spec) { s.KeepLocal = on })
	a.wakeRoot(id)
	return err
}

// SetRootFreeUpDays sets a folder's free-up period (-1 = the default, 0 = never).
func (a *App) SetRootFreeUpDays(id string, days int) error {
	if days < -1 || days > MaxFreeUpDays {
		return fmt.Errorf("Enter 1 to %s days.", commas(MaxFreeUpDays))
	}
	return a.updateSpec(id, func(s *vault.Spec) { s.FreeUpDays = days })
}

// SetRootPaused pauses or resumes a folder's syncing.
func (a *App) SetRootPaused(id string, on bool) error {
	err := a.updateSpec(id, func(s *vault.Spec) { s.Paused = on })
	a.wakeRoot(id)
	return err
}

// SetMirrorDeletes makes a backup folder delete cloud copies of files deleted on the MPC.
func (a *App) SetMirrorDeletes(id string, on bool) error {
	return a.updateSpec(id, func(s *vault.Spec) { s.MirrorDeletes = on })
}

func (a *App) wakeRoot(id string) {
	a.mu.Lock()
	rt := a.roots[id]
	a.mu.Unlock()
	if rt != nil {
		rt.r.Wake()
	}
}

// SyncNow checks the cloud and pushes changes now (one folder, or all with id "").
func (a *App) SyncNow(id string) {
	a.mu.Lock()
	var rts []*rootRT
	for rid, rt := range a.roots {
		if id == "" || rid == id {
			rts = append(rts, rt)
		}
	}
	a.mu.Unlock()
	for _, rt := range rts {
		if rt.r.SpecCopy().Kind == vault.KindBackup {
			rt.r.Scan()
		}
		rt.r.RetryProblems() // files that couldn't sync get another go
		rt.r.Wake()
		a.wakeAccount(rt.r.Spec.Account)
	}
}

// FreeUpNow removes every local copy of a folder that is safely in the cloud.
func (a *App) FreeUpNow(id string) int64 {
	a.mu.Lock()
	rt := a.roots[id]
	a.mu.Unlock()
	if rt == nil {
		return 0
	}
	return rt.r.FreeUp(true)
}

// SetFreeUpDays sets the default free-up period.
func (a *App) SetFreeUpDays(days int) error {
	if days < 0 || days > MaxFreeUpDays {
		return fmt.Errorf("Enter 1 to %s days.", commas(MaxFreeUpDays))
	}
	a.mu.Lock()
	a.cfg.FreeUpDays = days
	err := a.saveConfig()
	a.mu.Unlock()
	a.notify()
	return err
}

// removeFailed stops syncing a folder that couldn't start. Its files can't be checked against the cloud without its
// index, so nothing is downloaded or deleted: a cloud-backed folder's files go back to where the folder is on the
// drive, as they are.
func (a *App) removeFailed(s vault.Spec) error {
	if place(s) != "" {
		dest := browserPath(s)
		files := filepath.Join(s.StoreDir, "files")
		if fi, err := os.Stat(files); err == nil && fi.IsDir() {
			// it never mounted this run, but one may be left from before it failed
			if device.IsMountPoint(s.MountPath) {
				device.Unmount(s.MountPath)
			}
			if pid := device.MPCPid(); pid != 0 && a.opt.NSHelper != "" {
				device.NSUnmount(a.opt.NSHelper, pid, s.MountPath)
			}
			if err := os.Remove(dest); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("Couldn't restore %s because %s isn't empty.", s.Label, dest)
			}
			if err := os.Rename(files, dest); err != nil {
				os.Mkdir(dest, 0o755)
				return fmt.Errorf("Couldn't restore %s. Details: %v", s.Label, err)
			}
			os.RemoveAll(s.StoreDir) // only its list and unfinished downloads are left
		}
	}
	a.mu.Lock()
	delete(a.failed, s.ID)
	a.removeSpecLocked(s.ID)
	err := a.saveConfig()
	a.mu.Unlock()
	a.notePlaces(s.Drive)
	a.notify()
	return err
}

// cloudBase is where MPC folders go in an account: in OneDrive, inside the Documents folder (its name depends on the
// account's language), where Windows shows it when OneDrive backs up Documents; in Google Drive, at the top.
func (a *App) cloudBase(acct string) string {
	p, err := a.provider(acct)()
	if err != nil {
		return ""
	}
	d, ok := p.(interface {
		DocumentsName(context.Context) (string, error)
	})
	if !ok {
		return ""
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	name, err := d.DocumentsName(ctx)
	if err != nil || strings.ContainsAny(name, "/\\") {
		a.logf("documents folder: %v", err)
		return "/Documents"
	}
	return "/" + name
}

// RemoveRootLeaveInCloud stops syncing a folder without downloading anything: a Cloud Sync Folder becomes a plain
// folder in the same place with the files that are on the MPC, and the rest remain in the cloud, listed in a note in
// the folder.
func (a *App) RemoveRootLeaveInCloud(id string) error {
	a.mu.Lock()
	rt := a.roots[id]
	a.mu.Unlock()
	if rt == nil || (rt.r.SpecCopy().Kind != vault.KindCloudBacked && rt.r.SpecCopy().Kind != vault.KindCloud) {
		return a.RemoveRoot(id, true)
	}
	s := rt.r.SpecCopy()
	pctx, cancel := context.WithTimeout(a.ctx, time.Minute)
	rt.r.Push(pctx) // a last upload of recent changes
	cancel()
	line, err := a.releaseCloudBacked(rt)
	if err != nil {
		return err
	}
	a.mu.Lock()
	delete(a.roots, id)
	a.removeSpecLocked(id)
	err = a.saveConfig()
	a.mu.Unlock()
	a.notePlaces(s.Drive)
	a.emit(vault.Event{Time: time.Now(), Root: s.ID, Kind: "info", Text: line})
	a.notify()
	return err
}

// BringBackNeed is what bringing a cloud-backed folder back would download, and the free space on its drive
// (free is -1 when it can't be told).
func (a *App) BringBackNeed(id string) (need, free int64) {
	a.mu.Lock()
	rt := a.roots[id]
	a.mu.Unlock()
	if rt == nil {
		return 0, -1
	}
	for _, f := range rt.r.CloudOnlyFiles() {
		need += f.Size
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(rt.r.FilesDir(), &st); err != nil {
		return need, -1
	}
	return need, int64(st.Bavail) * int64(st.Bsize)
}

// LeaveOnMPC stops trying (and warning about) a folder's files that can't sync: these paths, or all with none.
func (a *App) LeaveOnMPC(rootID string, paths ...string) (int, error) {
	a.mu.Lock()
	rt := a.roots[rootID]
	a.mu.Unlock()
	if rt == nil {
		return 0, errors.New("That folder isn't syncing.")
	}
	n := rt.r.LeaveOnMPC(paths...)
	if n > 0 {
		a.emit(vault.Event{Time: time.Now(), Root: rootID, Kind: "info", Text: "Stopped syncing " + plural(n, "file", "files") + "."})
	}
	return n, nil
}

// cloudName is the cloud a folder syncs with, as it's called on the screens.
func (a *App) cloudName(account string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, ac := range a.accounts {
		if ac.file.ID == account {
			return CloudName(ac.file.Provider)
		}
	}
	return CloudName("")
}

// CloudName is what a provider's cloud is called on the screens and in file names.
func CloudName(provider string) string {
	if provider == "gdrive" {
		return "Google Drive"
	}
	return "OneDrive"
}

// ResolveConflict gives the file's name to the MPC's version or the cloud's. The other one remains, with a new name.
func (a *App) ResolveConflict(rootID, copyPath string, useMPC bool) error {
	a.mu.Lock()
	rt := a.roots[rootID]
	a.mu.Unlock()
	if rt == nil {
		return errors.New("That folder isn't syncing.")
	}
	_, err := rt.r.Resolve(copyPath, useMPC, a.cloudName(rt.r.SpecCopy().Account))
	return err
}

// ResolveAllConflicts does the same for every conflict in a folder, or in all folders ("").
func (a *App) ResolveAllConflicts(rootID string, useMPC bool) (int, error) {
	a.mu.Lock()
	var rs []*vault.Root
	for id, rt := range a.roots {
		if rootID == "" || id == rootID {
			rs = append(rs, rt.r)
		}
	}
	a.mu.Unlock()
	n := 0
	var first error
	for _, r := range rs {
		k, err := r.ResolveAll(useMPC, a.cloudName(r.SpecCopy().Account))
		n += k
		if first == nil {
			first = err
		}
	}
	return n, first
}

// SyncAgain undoes LeaveOnMPC: these paths (all left ones with none) are tried again now.
func (a *App) SyncAgain(rootID string, paths ...string) (int, error) {
	a.mu.Lock()
	rt := a.roots[rootID]
	a.mu.Unlock()
	if rt == nil {
		return 0, errors.New("That folder isn't syncing.")
	}
	return rt.r.SyncAgain(paths...), nil
}
