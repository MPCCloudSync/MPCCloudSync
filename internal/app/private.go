package app

// Sign-in tokens and the sync history are sealed with a key that stays on the MPC (token.key, in the service's
// folder on /data) and kept on the drive for cloud files, in a folder named for that key:
// <drive>/.mpccloudsync/mpc-<key id>/. So the MPC without that drive has no sign-ins, a lost drive can't be read,
// and uninstalling (which deletes the key) makes every copy useless. Before a drive is chosen, sign-ins are sealed
// in the service's folder instead (the screens ask for the drive first), and the history is kept
// in memory only. This doesn't keep out a program running as root on the MPC while the drive is in (DECISIONS.md).
//
// Account names and emails, which the screens show while the drive is out, remain in accounts/<id>.json without
// tokens.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"mpccloudsync.com/cloudsync/internal/msauth"
	"mpccloudsync.com/cloudsync/internal/tokenbox"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// errNoDrive: the drive for cloud files isn't connected, so sealed files can't be read or written now.
var errNoDrive = errors.New("the drive for cloud files isn't connected")

// privateState holds the key and what's waiting for the drive (its own lock: a.mu isn't held during file work).
type privateState struct {
	mu        sync.Mutex
	box       *tokenbox.Box
	actLoaded bool                // the history on the drive has been read (or there was none to read)
	waiting   map[string]struct{} // accounts whose tokens are on the drive, which isn't connected
}

func (a *App) keyFile() string { return filepath.Join(a.opt.Dir, "token.key") }

// sealBox is the MPC's key, made on first use when create is set.
func (a *App) sealBox(create bool) (*tokenbox.Box, error) {
	a.priv.mu.Lock()
	defer a.priv.mu.Unlock()
	if a.priv.box != nil {
		return a.priv.box, nil
	}
	load := tokenbox.LoadKey
	if create {
		load = tokenbox.LoadOrCreateKey
	}
	k, err := load(a.keyFile())
	if err != nil {
		return nil, err
	}
	b, err := tokenbox.New(k)
	if err != nil {
		return nil, err
	}
	a.priv.box = b
	return b, nil
}

// privateDirFor is the sealed files' folder for a drive for cloud files ("" before one is chosen).
func (a *App) privateDirFor(drive string, b *tokenbox.Box) (string, error) {
	if drive == "" {
		return filepath.Join(a.opt.Dir, "private"), nil
	}
	if a.isInternal(drive) {
		return "", ErrInternal
	}
	// connected, and really the drive (not an empty mount point it would land under)
	if fi, err := os.Stat(drive); err != nil || !fi.IsDir() || a.mountRoot(drive) != drive {
		return "", errNoDrive
	}
	return filepath.Join(drive, ".mpccloudsync", "mpc-"+b.ID()), nil
}

func (a *App) privateDir(create bool) (string, *tokenbox.Box, error) {
	b, err := a.sealBox(create)
	if err != nil {
		return "", nil, err
	}
	a.mu.Lock()
	drive := a.cfg.StorageDrive
	a.mu.Unlock()
	dir, err := a.privateDirFor(drive, b)
	return dir, b, err
}

func sealJSON(b *tokenbox.Box, file, label string, v any) error {
	plain, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s, err := b.Seal(label, plain)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp := file + ".new"
	if err := os.WriteFile(tmp, s, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

func openJSON(b *tokenbox.Box, file, label string, v any) error {
	s, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	plain, err := b.Open(label, s)
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, v)
}

func tokenFile(dir, id string) string { return filepath.Join(dir, "accounts", id+".sealed") }
func tokenLabel(id string) string     { return "token " + id }

// saveToken seals an account's tokens on the drive for cloud files.
func (a *App) saveToken(id string, t msauth.Token) error {
	dir, b, err := a.privateDir(true)
	if err != nil {
		return err
	}
	return sealJSON(b, tokenFile(dir, id), tokenLabel(id), t)
}

// loadToken opens an account's sealed tokens: errNoDrive while the drive is out; another error when they can't be
// read (no key, another MPC's drive, damaged), which means signing in again.
func (a *App) loadToken(id string) (msauth.Token, error) {
	var t msauth.Token
	dir, b, err := a.privateDir(false)
	if err != nil {
		return t, err
	}
	err = openJSON(b, tokenFile(dir, id), tokenLabel(id), &t)
	return t, err
}

// saveAccount writes an account: its name and email to accounts/<id>.json, its tokens sealed on the drive. With the
// drive out, the tokens are kept in memory and saved when it's back.
func (a *App) saveAccount(f AccountFile) error {
	tok := f.Token
	f.Token = msauth.Token{}
	if err := saveJSON(a.accountFile(f.ID), f, 0o600); err != nil {
		return err
	}
	err := a.saveToken(f.ID, tok)
	if errors.Is(err, errNoDrive) {
		a.logf("account %s: the drive for cloud files is out, so its sign-in is saved when it's back", f.ID)
		a.priv.mu.Lock()
		if a.priv.waiting == nil {
			a.priv.waiting = map[string]struct{}{}
		}
		a.priv.waiting["save "+f.ID] = struct{}{}
		a.priv.mu.Unlock()
		return nil
	}
	return err
}

// saveAccountMeta writes the account without touching its tokens (a new change cursor, say).
func (a *App) saveAccountMeta(f AccountFile) error {
	f.Token = msauth.Token{}
	return saveJSON(a.accountFile(f.ID), f, 0o600)
}

// withToken fills in an account's tokens as it's loaded. It says whether the account can run now: false while the
// drive is out. Tokens from before they were sealed are sealed now.
func (a *App) withToken(af *AccountFile) bool {
	if af.Token.Refresh != "" || af.Token.Access != "" {
		if err := a.saveAccount(*af); err != nil {
			a.logf("account %s: sealing its sign-in: %v", af.ID, err)
		}
		return true
	}
	t, err := a.loadToken(af.ID)
	switch {
	case err == nil:
		af.Token = t
	case errors.Is(err, errNoDrive):
		a.priv.mu.Lock()
		if a.priv.waiting == nil {
			a.priv.waiting = map[string]struct{}{}
		}
		a.priv.waiting[af.ID] = struct{}{}
		a.priv.mu.Unlock()
		return false
	default:
		// no key, another MPC's drive, or damaged: the account asks to sign in again
		a.logf("account %s: its sign-in can't be read (%v): sign in again", af.ID, err)
	}
	return true
}

// retryPrivate runs while the drive for cloud files may have come back: accounts waiting for their sign-in start,
// sign-ins made meanwhile are saved, and the history on the drive is merged in.
func (a *App) retryPrivate() {
	if _, _, err := a.privateDir(false); err != nil && !errors.Is(err, tokenbox.ErrNoKey) {
		return
	}
	a.loadActivityFromDrive()
	a.priv.mu.Lock()
	var ids []string
	for id := range a.priv.waiting {
		ids = append(ids, id)
	}
	a.priv.mu.Unlock()
	for _, id := range ids {
		if len(id) > 5 && id[:5] == "save " {
			aid := id[5:]
			a.mu.Lock()
			ac := a.accounts[aid]
			var f AccountFile
			if ac != nil {
				f = ac.file
			}
			a.mu.Unlock()
			if ac == nil || a.saveToken(aid, f.Token) == nil {
				a.priv.mu.Lock()
				delete(a.priv.waiting, id)
				a.priv.mu.Unlock()
			}
			continue
		}
		var af AccountFile
		if err := loadJSON(a.accountFile(id), &af); err != nil {
			continue
		}
		if !a.withToken(&af) {
			continue
		}
		a.priv.mu.Lock()
		delete(a.priv.waiting, id)
		a.priv.mu.Unlock()
		a.logf("account %s: the drive for cloud files is back: starting", id)
		a.mu.Lock()
		old := a.accounts[id]
		delete(a.accounts, id)
		a.mu.Unlock()
		if old != nil && old.cancel != nil {
			old.cancel()
		}
		a.runAccount(a.addAccount(af))
		for _, rt := range a.rootsOf(id) {
			rt.r.Wake()
		}
		a.notify()
	}
}

// accountWaiting: the account's sign-in is on the drive for cloud files, which isn't connected.
func (a *App) accountWaiting(id string) bool {
	a.priv.mu.Lock()
	defer a.priv.mu.Unlock()
	_, ok := a.priv.waiting[id]
	return ok
}

// ---- the history ----

// The sync history is kept on the drive for cloud files only, sealed like the sign-ins. While that drive is out, or
// before one is chosen, it's kept in memory only, never on the MPC: losing it then doesn't matter.

const activityLabel = "activity"

// loadActivityFromDrive reads the history on the drive once the drive is there, and puts what was kept in memory
// meanwhile after it. Until then nothing is saved, so the drive's history is never replaced by a shorter one.
func (a *App) loadActivityFromDrive() {
	a.priv.mu.Lock()
	loaded := a.priv.actLoaded
	a.priv.mu.Unlock()
	a.mu.Lock()
	drive := a.cfg.StorageDrive
	a.mu.Unlock()
	if loaded || drive == "" {
		return
	}
	var old []vault.Event
	b, err := a.sealBox(false)
	switch {
	case errors.Is(err, tokenbox.ErrNoKey):
		// nothing was ever sealed on this MPC, so no drive has a history of it
	case err != nil:
		return
	default:
		dir, err := a.privateDirFor(drive, b)
		if err != nil {
			return // the drive is out: try again when it's back
		}
		if err := openJSON(b, filepath.Join(dir, "activity.sealed"), activityLabel, &old); err != nil && !os.IsNotExist(err) {
			a.logf("the sync history can't be read (%v): starting a new one", err)
		}
	}
	a.mu.Lock()
	if len(old) > 0 {
		a.activity = append(old, a.activity...)
		if len(a.activity) > KeepActivity {
			a.activity = append([]vault.Event(nil), a.activity[len(a.activity)-KeepActivity:]...)
		}
	}
	a.actDirty = a.actDirty || len(a.activity) > len(old)
	a.mu.Unlock()
	a.priv.mu.Lock()
	a.priv.actLoaded = true
	a.priv.mu.Unlock()
	if len(old) > 0 {
		a.notify()
	}
}

// sealActivity writes the history to the drive; false when it can't now (the drive is out, or none is chosen).
func (a *App) sealActivity(ev []vault.Event) bool {
	if len(ev) == 0 {
		if _, err := a.sealBox(false); errors.Is(err, tokenbox.ErrNoKey) {
			return true // nothing to keep, and nothing sealed yet: no key or folder is made for it
		}
	}
	a.priv.mu.Lock()
	loaded := a.priv.actLoaded
	a.priv.mu.Unlock()
	a.mu.Lock()
	drive := a.cfg.StorageDrive
	a.mu.Unlock()
	if !loaded || drive == "" {
		return false
	}
	dir, b, err := a.privateDir(true)
	if err != nil {
		return false
	}
	if err := sealJSON(b, filepath.Join(dir, "activity.sealed"), activityLabel, ev); err != nil {
		a.logf("saving the history: %v", err)
		return false
	}
	return true
}

// ---- moving and forgetting ----

// movePrivate moves the sealed files after the drive for cloud files changed: sign-ins and the history are sealed
// on the new drive from what's in memory, and the old folder is removed.
func (a *App) movePrivate(oldDrive string) {
	a.saveActivity() // the history in memory goes to the new drive (merged with any it already has)
	b, err := a.sealBox(false)
	if err != nil {
		return // no sign-in was ever sealed
	}
	for _, ac := range a.accountList() {
		a.mu.Lock()
		f := ac.file
		a.mu.Unlock()
		if f.Token.Refresh != "" || f.Token.Access != "" {
			if err := a.saveToken(f.ID, f.Token); err != nil {
				a.logf("account %s: moving its sign-in: %v", f.ID, err)
			}
		}
	}
	if old, err := a.privateDirFor(oldDrive, b); err == nil {
		os.RemoveAll(old)
		if oldDrive != "" {
			os.Remove(filepath.Dir(old)) // .mpccloudsync, only if nothing else is in it
		}
	}
}

// ForgetPrivate is the end of an uninstall: Google sign-ins are revoked (Microsoft has no way to revoke one app's
// tokens), the sealed files are removed, and the key is deleted, so any copy left anywhere can't be opened.
func (a *App) ForgetPrivate() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, ac := range a.accountList() {
		a.mu.Lock()
		f := ac.file
		a.mu.Unlock()
		a.revoke(ctx, f)
	}
	if b, err := a.sealBox(false); err == nil {
		a.mu.Lock()
		drive := a.cfg.StorageDrive
		a.mu.Unlock()
		for _, d := range []string{drive, ""} {
			if dir, err := a.privateDirFor(d, b); err == nil {
				os.RemoveAll(dir)
				if d != "" {
					os.Remove(filepath.Dir(dir))
				}
			}
		}
	}
	os.Remove(a.keyFile())
	a.priv.mu.Lock()
	a.priv.box = nil
	a.priv.mu.Unlock()
}

// revoke tells the account's provider to end this sign-in, where it can (Google). Best effort: offline, the key's
// deletion still makes the sealed copy useless.
func (a *App) revoke(ctx context.Context, f AccountFile) {
	tok := f.Token.Refresh
	if tok == "" {
		tok = f.Token.Access
	}
	if tok == "" {
		return
	}
	if err := a.authFor(f.Provider).Revoke(ctx, tok); err != nil {
		a.logf("account %s: revoking its sign-in: %v", f.ID, err)
	}
}

// forgetToken removes one account's sealed tokens (signing out).
func (a *App) forgetToken(id string) {
	if dir, _, err := a.privateDir(false); err == nil {
		os.Remove(tokenFile(dir, id))
	}
	a.priv.mu.Lock()
	delete(a.priv.waiting, id)
	delete(a.priv.waiting, "save "+id)
	a.priv.mu.Unlock()
}
