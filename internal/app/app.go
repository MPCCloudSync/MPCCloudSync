// Package app ties accounts, synced folders, mounts and settings together. The tile UI drives it
// through Snapshot and the action methods.
package app

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hanwen/go-fuse/v2/fuse"

	"mpccloudsync.com/cloudsync/internal/background"
	"mpccloudsync.com/cloudsync/internal/cloud"
	"mpccloudsync.com/cloudsync/internal/device"
	"mpccloudsync.com/cloudsync/internal/gdrive"
	"mpccloudsync.com/cloudsync/internal/msauth"
	"mpccloudsync.com/cloudsync/internal/onedrive"
	"mpccloudsync.com/cloudsync/internal/vault"
)

// Options are fixed at start.
type Options struct {
	Dir          string // config.json and accounts/ (the addin's folder)
	ClientID     string // built-in app registration; config.json's client_id wins
	GoogleID     string // built-in Google OAuth client; config.json's google_client_id wins
	GoogleSecret string
	GoogleAuth   string // tests: a fake Google sign-in server (…/device/code, …/token)
	GoogleAPI    string // tests: a fake Drive API base
	Authority    string // tests and demo: a fake sign-in server
	Graph        string // tests and demo: a fake Graph
	PollEvery    time.Duration
	NoMount      bool                     // tests: no FUSE
	MountRoot    func(path string) string // tests: where a folder's drive starts (default: from the mount table)
	Logf         func(string, ...any)
	NSHelper     string        // mpccloudsync-nsmount, for an MPC in its own mount namespace
	DriveEvery   time.Duration // how often to look for drives that came back (default 10 s)
	Version      string        // this build; no version (tests) means no update check
	UpdateURL    string        // default DefaultUpdateURL
	UpdateFirst  time.Duration // first update check this long after start (default 20 s, for the network to come up)
	StatsURL     string        // where the check-in goes (default DefaultStatsURL; "-" for none)

	Releasing        bool          // only to make every folder a plain folder again (ReleaseAll): nothing syncs or checks for updates
	UninstallCheckIn time.Duration // how long an uninstall gives its check-in at most (default 5 s)
	// Update now: where the download is unpacked (default /tmp), this MPC's chip as named in latest.json (default
	// from the build), and how the install is started so it outlives this process (default systemd-run).
	UpdateTmp   string
	Arch        string
	RunDetached func(script string) error
	// Connected reports whether the MPC is on a network (default: always, for tests).
	Connected func() bool
	// Background does transfers and checksums at low priority, in a program of its own. Without it, the service does them.
	Background *background.Helper
}

type account struct {
	file   AccountFile
	src    *msauth.Source
	prov   cloud.Provider
	info   cloud.AccountInfo
	state  string
	detail string
	infoAt time.Time
	link   *cloud.Link
	wake   chan struct{}
	cancel context.CancelFunc
}

type rootRT struct {
	mnt       sync.Mutex // the mount fields below, and mounting/unmounting one at a time
	r         *vault.Root
	srv       *fuse.Server
	cancel    context.CancelFunc
	mountErr  string // what's wrong, in words for the screen
	mountTech string // and its technical details
	hidden    bool   // mounted, but MPC doesn't see it
	nsPid     int    // mounted inside this MPC's mount namespace with the helper
}

type signIn struct {
	provider string
	code     *msauth.DeviceCode
	state    string // "starting", "waiting", "done", "error"
	err      string
	who      string
	cancel   context.CancelFunc
}

// App is the running service.
type App struct {
	opt Options

	mu          sync.Mutex
	cfg         Config
	accounts    map[string]*account
	roots       map[string]*rootRT
	waiting     map[string]vault.Spec // folders whose drive isn't connected
	failed      map[string]failedRoot // folders that couldn't start: shown with why, and can still be removed
	sign        *signIn
	activity    []vault.Event
	actSaved    time.Time // when the history was last saved
	actDirty    bool      // and it has changed since
	priv        privateState
	busy        string
	busyDone    float64
	fuseErr     string // why this MPC can't show folders
	fuseTech    string // and its technical details
	changed     chan struct{}
	ctx         context.Context
	latest      *Latest      // the newest version, from the last update check
	inst        *InstallView // Update now, while it runs
	updatedFrom string       // set when this run is the first after an update
	checking    bool         // Check now asked for a check
	checkErr    string       // and it failed
	instDir     string       // its working folder
	checkedAt   time.Time
	pingedAt    time.Time // last check-in sent
	updWake     chan struct{}
	extra       *vault.Extra
}

// extraJobs is how many more small jobs run at once, in all folders together: small files, deletes, and moves, for example.
// With 12 at once in one folder, uploads were 4 to 5 times as fast as with 2, and MPC didn't notice. See TESTPLAN.md, 1.5.0.
const extraJobs = 10

func New(opt Options) (*App, error) {
	if opt.PollEvery == 0 {
		opt.PollEvery = 60 * time.Second
	}
	if opt.Logf == nil {
		opt.Logf = log.Printf
	}
	a := &App{opt: opt, cfg: defaultConfig(), accounts: map[string]*account{}, roots: map[string]*rootRT{},
		waiting: map[string]vault.Spec{}, failed: map[string]failedRoot{}, changed: make(chan struct{}, 1), updWake: make(chan struct{}, 1),
		extra: vault.NewExtra(extraJobs)}
	if err := loadJSON(filepath.Join(opt.Dir, "config.json"), &a.cfg); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("config.json: %w", err)
	}
	if a.cfg.DeviceName == "" {
		a.cfg.DeviceName = device.Name()
	}
	a.loadActivityFromDrive()
	if opt.Version != "" && a.cfg.LastVersion != opt.Version {
		if a.cfg.LastVersion != "" || len(a.cfg.Roots) > 0 {
			a.updatedFrom = a.cfg.LastVersion // an update
			if a.updatedFrom == "" {
				a.updatedFrom = "an earlier version"
			}
		}
		a.cfg.LastVersion = opt.Version
		if _, err := os.Stat(filepath.Join(opt.Dir, "config.json")); err == nil {
			a.saveConfig()
		}
	}
	return a, nil
}

func (a *App) logf(f string, v ...any) { a.opt.Logf(f, v...) }

// Changed is signalled (coalesced) whenever something visible changes.
func (a *App) Changed() <-chan struct{} { return a.changed }

func (a *App) notify() {
	select {
	case a.changed <- struct{}{}:
	default:
	}
}

func (a *App) saveConfig() error {
	return saveJSON(filepath.Join(a.opt.Dir, "config.json"), a.cfg, 0o600)
}

func (a *App) authCfg() *msauth.Config { return a.authFor("onedrive") }

// authFor is the sign-in for a provider: "onedrive" (Microsoft) or "gdrive" (Google).
func (a *App) authFor(provider string) *msauth.Config {
	if provider == "gdrive" {
		id, secret := a.cfg.GoogleID, a.cfg.GoogleSecret
		if id == "" {
			id, secret = a.opt.GoogleID, a.opt.GoogleSecret
		}
		c := msauth.Google(id, secret, msauth.GoogleScopes)
		if a.opt.GoogleAuth != "" {
			c.DeviceURL, c.TokenURL, c.RevokeURL = a.opt.GoogleAuth+"/device/code", a.opt.GoogleAuth+"/token", a.opt.GoogleAuth+"/revoke"
		}
		return c
	}
	id := a.cfg.ClientID
	if id == "" {
		id = a.opt.ClientID
	}
	return &msauth.Config{ClientID: id, Tenant: a.cfg.Tenant, Authority: a.opt.Authority}
}

// newProvider is the cloud client for a provider, on a token source.
func (a *App) newProvider(provider string, src *msauth.Source) cloud.Provider {
	if provider == "gdrive" {
		c := gdrive.New(src)
		if a.opt.GoogleAPI != "" {
			c.Base = a.opt.GoogleAPI
		}
		return c
	}
	c := onedrive.New(src)
	if a.opt.Graph != "" {
		c.Graph = a.opt.Graph
	}
	return c
}

// KeepActivity is how many history entries are kept (all folders together), across restarts and updates.
const KeepActivity = 2000

// saveActivity writes the history now, sealed on the drive for cloud files (private.go), so a restart or an update
// doesn't empty it. While the drive is out it stays in memory and is saved once the drive is back.
func (a *App) saveActivity() {
	a.loadActivityFromDrive()
	a.mu.Lock()
	ev := append([]vault.Event(nil), a.activity...)
	a.actSaved, a.actDirty = time.Now(), false
	a.mu.Unlock()
	if !a.sealActivity(ev) {
		a.mu.Lock()
		a.actDirty = true
		a.mu.Unlock()
	}
}

func (a *App) emit(e vault.Event) {
	a.mu.Lock()
	a.activity = append(a.activity, e)
	if len(a.activity) > KeepActivity {
		a.activity = append([]vault.Event(nil), a.activity[len(a.activity)-KeepActivity:]...)
	}
	a.actDirty = true
	// at most one save every 15 seconds, however busy, to spare the card's flash: Stop saves the rest, so only a power
	// cut loses anything, and then at most about 15 seconds of entries
	due := time.Since(a.actSaved) > 15*time.Second
	a.mu.Unlock()
	if due {
		a.saveActivity()
	}
	if e.Kind == "error" || e.Kind == "conflict" {
		a.logf("%s %s: %s %s", e.Kind, e.Root, e.Path, e.Text)
	}
	a.notify()
}

// Start loads accounts and roots and starts their work. It returns at once.
func (a *App) Start(ctx context.Context) error {
	a.ctx = ctx
	if !a.opt.NoMount {
		if err := device.FUSE(); err != nil {
			a.fuseErr, a.fuseTech = "This MPC can't show Cloud Sync Folders.", err.Error()
			a.logf("%v", err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(a.opt.Dir, "accounts", "*.json"))
	for _, f := range files {
		var af AccountFile
		if err := loadJSON(f, &af); err != nil {
			a.logf("account %s: %v", f, err)
			continue
		}
		ready := a.withToken(&af)
		ac := a.addAccount(af)
		if !ready {
			a.mu.Lock()
			ac.state, ac.detail = "nodrive", "Connect the drive for cloud files"
			a.mu.Unlock()
		}
	}
	a.mu.Lock()
	specs := append([]vault.Spec(nil), a.cfg.Roots...)
	a.mu.Unlock()
	for _, s := range specs {
		if err := a.startRoot(s, false); err != nil {
			a.logf("folder %s: %v", s.Label, err)
		}
	}
	for _, ac := range a.accountList() {
		if !a.opt.Releasing && !a.accountWaiting(ac.file.ID) { // the others start when the drive with their sign-in is back
			a.runAccount(ac)
		}
	}
	if !a.opt.NoMount {
		go a.watchMPC(ctx)
	}
	if a.opt.Version != "" && !a.opt.Releasing {
		if a.opt.UpdateFirst == 0 {
			a.opt.UpdateFirst = 20 * time.Second
		}
		go a.checkUpdates(ctx)
	}
	go a.watchDrives(ctx)
	go a.watchNetwork(ctx)
	go func() {
		<-ctx.Done()
		a.Stop()
	}()
	return nil
}

// Stop unmounts everything and saves indexes.
func (a *App) Stop() {
	a.mu.Lock()
	rts := make([]*rootRT, 0, len(a.roots))
	for _, rt := range a.roots {
		rts = append(rts, rt)
	}
	a.mu.Unlock()
	for _, rt := range rts {
		a.stopRoot(rt)
	}
	a.mu.Lock()
	dirty := a.actDirty
	a.mu.Unlock()
	if dirty {
		a.saveActivity()
	}
}

func (a *App) accountList() []*account {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]*account, 0, len(a.accounts))
	for _, ac := range a.accounts {
		out = append(out, ac)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].file.Label < out[j].file.Label })
	return out
}

func (a *App) accountFile(id string) string {
	return filepath.Join(a.opt.Dir, "accounts", id+".json")
}

// uploadsFile keeps an account's unfinished uploads, so they carry on after a restart.
func (a *App) uploadsFile(id string) string {
	return filepath.Join(a.opt.Dir, "uploads", id+".json")
}

func (a *App) addAccount(af AccountFile) *account {
	ac := &account{file: af, state: "starting", link: &cloud.Link{}, wake: make(chan struct{}, 1)}
	if af.Provider == "" {
		af.Provider = "onedrive"
	}
	ac.file.Provider = af.Provider
	ac.src = msauth.NewSource(a.authFor(af.Provider), af.Token, func(t msauth.Token) {
		a.mu.Lock()
		ac.file.Token = t
		f := ac.file
		a.mu.Unlock()
		if err := a.saveAccount(f); err != nil {
			a.logf("saving tokens: %v", err)
		}
	})
	ac.prov = a.newProvider(af.Provider, ac.src)
	switch c := ac.prov.(type) {
	case *onedrive.Client:
		c.Link = ac.link
		c.Bulk = a.bulk()
		c.Uploads = &cloud.Uploads{File: a.uploadsFile(af.ID)}
	case *gdrive.Client:
		c.Link = ac.link
		c.Bulk = a.bulk()
		c.Uploads = &cloud.Uploads{File: a.uploadsFile(af.ID)}
	}
	a.mu.Lock()
	a.accounts[af.ID] = ac
	a.mu.Unlock()
	return ac
}

// bulk sends uploads and downloads through the background program (nil without one: the cloud's client has its own).
func (a *App) bulk() *http.Client {
	if a.opt.Background == nil {
		return nil
	}
	return &http.Client{Transport: a.opt.Background.Transport()}
}

func (a *App) provider(acctID string) func() (cloud.Provider, error) {
	return func() (cloud.Provider, error) {
		a.mu.Lock()
		ac := a.accounts[acctID]
		a.mu.Unlock()
		if ac == nil {
			return nil, fmt.Errorf("%w: the account was removed", cloud.ErrAuth)
		}
		if err := ac.src.NeedsSignIn(); err != nil {
			return nil, fmt.Errorf("%w: %v", cloud.ErrAuth, err)
		}
		return ac.prov, nil
	}
}

func (a *App) setAccountState(ac *account, state, detail string) {
	a.mu.Lock()
	changed := ac.state != state || ac.detail != detail
	ac.state, ac.detail = state, detail
	a.mu.Unlock()
	if changed {
		a.notify()
	}
}

func (a *App) rootsOf(acctID string) []*rootRT {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []*rootRT
	for _, rt := range a.roots {
		if rt.r.Spec.Account == acctID {
			out = append(out, rt)
		}
	}
	return out
}

// runAccount keeps an account's info and change feed going until the account is removed.
func (a *App) runAccount(ac *account) {
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	ac.cancel = cancel
	a.mu.Unlock()
	go func() {
		backoff := time.Duration(0)
		for ctx.Err() == nil {
			err := a.pollAccount(ctx, ac)
			wait := a.opt.PollEvery
			switch {
			case err == nil:
				backoff = 0
				a.setAccountState(ac, "ok", "")
			case ctx.Err() != nil:
				return
			case errors.Is(err, cloud.ErrAuth):
				a.setAccountState(ac, "signin", "Sign in again")
				wait = 10 * time.Minute
			case cloud.Temporary(err):
				a.setAccountState(ac, "offline", "No connection")
				if backoff == 0 {
					backoff = 10 * time.Second
				} else if backoff < time.Minute {
					backoff *= 2
				}
				wait = backoff
			default:
				a.setAccountState(ac, "error", err.Error())
				wait = 2 * time.Minute
			}
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-ac.wake:
			case <-t.C:
			}
			t.Stop()
		}
	}()
}

func (a *App) pollAccount(ctx context.Context, ac *account) error {
	a.mu.Lock()
	stale := time.Since(ac.infoAt) > 15*time.Minute
	a.mu.Unlock()
	if stale {
		info, err := ac.prov.Info(ctx)
		if err != nil {
			return err
		}
		a.mu.Lock()
		ac.info, ac.infoAt = info, time.Now()
		a.mu.Unlock()
	}
	a.mu.Lock()
	cursor := ac.file.Cursor
	a.mu.Unlock()
	saveCursor := func(c string) {
		a.mu.Lock()
		ac.file.Cursor = c
		f := ac.file
		a.mu.Unlock()
		a.saveAccountMeta(f)
	}
	if cursor == "" {
		c, err := ac.prov.LatestCursor(ctx)
		if err != nil {
			return err
		}
		cursor = c
		saveCursor(c)
		for _, rt := range a.rootsOf(ac.file.ID) {
			if err := rt.r.Relist(ctx); err != nil {
				return err
			}
		}
	}
	// roots added since (or whose index is new) are listed once
	for _, rt := range a.rootsOf(ac.file.ID) {
		if !rt.r.Ready() {
			if err := rt.r.Relist(ctx); err != nil {
				return err
			}
			if rt.r.Spec.Kind == vault.KindBackup {
				rt.r.Scan()
			}
		} else {
			rt.r.MarkReady()
		}
	}
	asked := time.Now()
	ch, err := ac.prov.Delta(ctx, cursor)
	if err != nil {
		return err
	}
	if ch.Reset {
		c, err := ac.prov.LatestCursor(ctx)
		if err != nil {
			return err
		}
		for _, rt := range a.rootsOf(ac.file.ID) {
			if err := rt.r.Relist(ctx); err != nil {
				return err
			}
		}
		saveCursor(c)
		return nil
	}
	if len(ch.Items) > 0 {
		for _, rt := range a.rootsOf(ac.file.ID) {
			rt.r.ApplyChanges(ch.Items, asked)
		}
		a.notify()
	}
	if ch.Next != cursor {
		saveCursor(ch.Next)
	}
	return nil
}

// ---- roots ----

func (a *App) env(acct string) vault.Env {
	return vault.Env{
		Provider:  a.provider(acct),
		Emit:      a.emit,
		Connected: a.opt.Connected,
		HashFile: func(r io.Reader) (string, error) {
			a.mu.Lock()
			ac := a.accounts[acct]
			a.mu.Unlock()
			if ac == nil {
				return "", errors.New("The account was removed.")
			}
			return ac.prov.HashFile(r)
		},
		HashLow: a.hashLow(acct),
		Extra:   a.extra,
		FreeUpDays: func() int {
			a.mu.Lock()
			defer a.mu.Unlock()
			return a.cfg.FreeUpDays
		},
	}
}

// hashLow works out checksums for an account's cloud in the background program (nil without one).
func (a *App) hashLow(acct string) func(context.Context, *os.File) (string, error) {
	if a.opt.Background == nil {
		return nil
	}
	return func(ctx context.Context, f *os.File) (string, error) {
		a.mu.Lock()
		ac := a.accounts[acct]
		a.mu.Unlock()
		if ac == nil {
			return "", errors.New("The account was removed.")
		}
		return a.opt.Background.Hash(ctx, ac.prov.Kind(), f)
	}
}

func (a *App) mountRoot(p string) string {
	if a.opt.MountRoot != nil {
		return a.opt.MountRoot(p)
	}
	return device.MountRoot(p)
}

// driveReady: the folder's drive is connected (a card or stick may be mounted after the service starts, or be out).
// Nothing is started, made or mounted for a folder whose drive is away, so nothing lands on the wrong file system.
func (a *App) driveReady(s vault.Spec) bool {
	if a.isInternal(s.Drive) || a.isInternal(s.StoreDir) || a.isInternal(s.LocalPath) || a.isInternal(s.MountPath) {
		return false // the internal drive: not in version 1 (a folder set up by a test build stays put, untouched)
	}
	if s.Drive == "" {
		return true
	}
	fi, err := os.Stat(s.Drive)
	return err == nil && fi.IsDir() && a.mountRoot(s.Drive) == s.Drive
}

// watchDrives starts folders whose drive has come back.
func (a *App) watchDrives(ctx context.Context) {
	every := a.opt.DriveEvery
	if every == 0 {
		every = 10 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		a.retryPrivate() // sign-ins and the history on the drive for cloud files, if it's back
		a.mu.Lock()
		late := a.actDirty && time.Since(a.actSaved) > 15*time.Second // entries left unsaved when things went quiet
		a.mu.Unlock()
		if late {
			a.saveActivity()
		}
		a.mu.Lock()
		var ready []vault.Spec
		for id, s := range a.waiting {
			if a.driveReady(s) {
				ready = append(ready, s)
				delete(a.waiting, id)
			}
		}
		a.mu.Unlock()
		for _, s := range ready {
			a.logf("drive %s is back: starting %s", s.Drive, s.Label)
			if err := a.startRoot(s, false); err != nil {
				a.logf("folder %s: %v", s.Label, err)
			}
			a.wakeAccount(s.Account)
			a.notify()
		}
	}
}

// startRoot opens a root, mounts it if it has a mount point, and starts its workers.
func (a *App) startRoot(s vault.Spec, fresh bool) error {
	if !a.driveReady(s) {
		a.mu.Lock()
		a.waiting[s.ID] = s
		a.mu.Unlock()
		a.logf("folder %s: waiting for its drive %s", s.Label, s.Drive)
		return nil
	}
	r, err := vault.Open(s, a.env(s.Account))
	if err != nil {
		a.mu.Lock()
		a.failed[s.ID] = failedRoot{spec: s, err: err.Error()}
		a.mu.Unlock()
		a.notify()
		return err
	}
	a.mu.Lock()
	delete(a.failed, s.ID)
	a.mu.Unlock()
	// The files on the drive are taken in before anything reads the cloud or opens a file.
	if fresh && s.Kind != vault.KindBackup {
		if err := r.Adopt(); err != nil {
			a.logf("folder %s: %v", s.Label, err)
		}
	} else if n := r.ClaimUnseen(); n > 0 {
		a.logf("folder %s: %d files on the MPC were listed as in the cloud only", s.Label, n)
	}
	if r.Recovered != "" {
		a.logf("folder %s: %s", s.Label, r.Recovered)
		a.emit(vault.Event{Time: time.Now(), Root: s.ID, Kind: "info", Text: s.Label + ": " + r.Recovered})
	}
	ctx, cancel := context.WithCancel(a.ctx)
	rt := &rootRT{r: r, cancel: cancel}
	a.mu.Lock()
	a.roots[s.ID] = rt
	a.mu.Unlock()
	a.notePlaces(s.Drive)
	if s.Kind != vault.KindBackup && !a.opt.NoMount {
		a.mount(rt)
	}
	if !a.opt.Releasing {
		go r.Run(ctx)
		if s.Kind == vault.KindBackup {
			go r.Watch(ctx, 15*time.Minute)
		}
	}
	go func() { // save the index now and then, and on the way out
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				r.Save()
				return
			case <-t.C:
				r.Save()
			}
		}
	}()
	return nil
}

func (a *App) stopRoot(rt *rootRT) {
	rt.cancel()
	a.unmount(rt)
	rt.r.Save()
}

func (a *App) unmount(rt *rootRT) {
	rt.mnt.Lock()
	defer rt.mnt.Unlock()
	if rt.srv == nil {
		return
	}
	if rt.nsPid != 0 {
		device.NSUnmount(a.opt.NSHelper, rt.nsPid, rt.r.Spec.MountPath)
		rt.nsPid = 0
	} else if err := rt.srv.Unmount(); err != nil {
		device.Unmount(rt.r.Spec.MountPath)
	}
	rt.srv = nil
}

// mount serves a cloud or cloud-backed root at its mount point.
func (a *App) mount(rt *rootRT) {
	rt.mnt.Lock()
	defer rt.mnt.Unlock()
	s := rt.r.SpecCopy()
	if a.fuseErr != "" {
		rt.mountErr, rt.mountTech = a.fuseErr, a.fuseTech
		return
	}
	rt.mountTech = ""
	dir := s.MountPath
	if dir == "" {
		rt.mountErr = "Not in the Browser yet."
		return
	}
	if device.IsMountPoint(dir) {
		device.Unmount(dir) // left by a crashed run
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		rt.mountErr, rt.mountTech = cantShow, err.Error()
		return
	}
	a.dropOldNote(dir, s)
	// Anything MPC saved into the folder while it wasn't mounted goes into the root first.
	if n, err := a.takeStray(rt.r, dir); err != nil {
		rt.mountErr = err.Error()
		return
	} else if n > 0 {
		rt.r.Adopt()
		a.emit(vault.Event{Time: time.Now(), Root: s.ID, Kind: "info", Text: fmt.Sprintf("Added %d items saved while Cloud Sync wasn't running", n)})
	}
	srv, err := rt.r.Mount(dir)
	if err != nil {
		rt.mountErr, rt.mountTech = cantShow, "mount: "+err.Error()
		a.logf("mount %s: %v", dir, err)
		return
	}
	rt.srv = srv
	rt.mountErr = ""
	rt.hidden = false
	if vis, ok := device.VisibleToMPC(dir); ok && !vis {
		a.logf("mount %s is not visible in MPC's mount namespace", dir)
		a.mountInMPC(rt)
	}
}

// cantShow is what a folder's screen says when the folder couldn't be put in the Browser.
const cantShow = "The MPC can't show this folder. Your files aren't lost. To try again, restart the MPC."

// CouldntStart is what a folder's screen says when its list of files couldn't be read at the start.
const CouldntStart = "Couldn't start syncing this folder. Your files aren't lost. To try again, restart the MPC."

// mountInMPC mounts a root inside MPC's own mount namespace (Gen2 runs MPC in one) with the helper (rt.mnt held).
func (a *App) mountInMPC(rt *rootRT) {
	dir := rt.r.Spec.MountPath
	pid := device.MPCPid()
	if a.opt.NSHelper == "" || pid == 0 {
		rt.hidden = true
		return
	}
	if _, err := os.Stat(a.opt.NSHelper); err != nil {
		rt.hidden = true
		return
	}
	if rt.srv != nil {
		if err := rt.srv.Unmount(); err != nil {
			device.Unmount(dir)
		}
		rt.srv = nil
	}
	fd, err := device.NSMount(a.opt.NSHelper, pid, dir)
	if err != nil {
		rt.mountErr, rt.mountTech = cantShow, "mount in MPC's namespace: "+err.Error()
		a.logf("%s", rt.mountTech)
		return
	}
	srv, err := rt.r.MountFD(fd)
	if err != nil {
		device.NSUnmount(a.opt.NSHelper, pid, dir)
		rt.mountErr, rt.mountTech = cantShow, "serving: "+err.Error()
		return
	}
	rt.srv, rt.nsPid, rt.hidden = srv, pid, false
	a.logf("mounted %s inside MPC's mount namespace (pid %d)", dir, pid)
}

// watchMPC remounts folders that were mounted inside MPC's namespace when MPC restarts (its namespace goes with it).
func (a *App) watchMPC(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		pid := device.MPCPid()
		if pid == 0 {
			continue
		}
		a.mu.Lock()
		var all []*rootRT
		for _, rt := range a.roots {
			all = append(all, rt)
		}
		a.mu.Unlock()
		for _, rt := range all {
			rt.mnt.Lock()
			if (rt.nsPid != 0 && rt.nsPid != pid) || rt.hidden {
				rt.nsPid = 0 // that namespace went with the old MPC, and its mount with it
				rt.srv = nil
				a.mountInMPC(rt)
				a.notify()
			}
			rt.mnt.Unlock()
		}
	}
}

// takeStray moves whatever is in an unmounted mount point into the root's store.
func (a *App) takeStray(r *vault.Root, dir string) (int, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range ents {
		from := filepath.Join(dir, e.Name())
		to := filepath.Join(r.FilesDir(), e.Name())
		if _, err := os.Lstat(to); err == nil {
			ext := path.Ext(e.Name())
			to = filepath.Join(r.FilesDir(), fmt.Sprintf("%s (MPC %s)%s", strings.TrimSuffix(e.Name(), ext), time.Now().Format("2006-01-02 1504"), ext))
		}
		if err := os.Rename(from, to); err != nil {
			return n, fmt.Errorf("Couldn't add %s. Details: %v", from, err)
		}
		n++
	}
	return n, nil
}

func newID(seed string) string {
	h := sha1.Sum([]byte(seed + time.Now().String()))
	return hex.EncodeToString(h[:4])
}

// ---- snapshot ----

type AccountView struct {
	ID, Label, Name, Email, DriveType string
	Provider                          string // "onedrive" or "gdrive"
	State, Detail                     string
	Used, Total                       int64
	Folders                           int
}

type RootView struct {
	ID, Kind, Label, Account, AccountLabel string
	RemotePath, Where, LocalPath           string
	KeepLocal, Paused, MirrorDeletes       bool
	FreeUpDays                             int
	Problem                                string
	ProblemTech                            string                // its technical details, for the Details line
	ProblemFiles                           []vault.ProblemFile   // files that can't sync (a few), with why
	LeftFiles                              []vault.ProblemFile   // files left on the MPC only, by choice (a few)
	Waiting                                []vault.WaitingChange // changes waiting to reach the cloud, and why (the first few hundred)
	Conflicts                              []vault.Conflict      // files with two versions to choose between
	Status                                 vault.Status
}

type SignInView struct {
	Code, URL, State, Err, Who string
	Provider                   string
	ExpiresIn                  time.Duration
}

type Snapshot struct {
	Accounts      []AccountView
	Roots         []RootView
	SignIn        *SignInView
	Storage       *device.Drive
	NeedsStorage  bool
	FreeUpDays    int
	ClientIDSet   bool
	FUSEProblem   string
	FUSETech      string
	Busy          string
	BusyDone      float64
	Activity      []vault.Event
	DeviceName    string
	Paused        bool
	NamespaceNote string
	Update        *UpdateView
	UpdatedFrom   string // this run is the first after an update from this version
}

func (a *App) Snapshot() Snapshot {
	a.mu.Lock()
	cfg := a.cfg
	s := Snapshot{FreeUpDays: cfg.FreeUpDays, FUSEProblem: a.fuseErr, FUSETech: a.fuseTech,
		Busy: a.busy, BusyDone: a.busyDone, DeviceName: cfg.DeviceName, Paused: cfg.Paused,
		ClientIDSet: cfg.ClientID != "" || a.opt.ClientID != "", Update: a.updateView(), UpdatedFrom: a.updatedFrom}
	s.Activity = append(s.Activity, a.activity...)
	labels, cloudNames := map[string]string{}, map[string]string{}
	counts := map[string]int{}
	for _, rt := range a.roots {
		counts[rt.r.Spec.Account]++
	}
	offline := map[string]bool{}
	for _, ac := range a.accounts {
		state, detail := ac.state, ac.detail
		if a.offline(ac) {
			offline[ac.file.ID] = true
			if state == "ok" || state == "starting" || state == "error" {
				state, detail = "offline", "No connection"
			}
		}
		labels[ac.file.ID], cloudNames[ac.file.ID] = ac.file.Label, CloudName(ac.file.Provider)
		s.Accounts = append(s.Accounts, AccountView{ID: ac.file.ID, Provider: ac.file.Provider, Label: ac.file.Label, Name: ac.file.DisplayName,
			Email: ac.file.Email, DriveType: ac.file.DriveType, State: state, Detail: detail,
			Used: ac.info.Used, Total: ac.info.Total, Folders: counts[ac.file.ID]})
	}
	var rts []*rootRT
	for _, rt := range a.roots {
		rts = append(rts, rt)
	}
	if a.sign != nil {
		v := &SignInView{State: a.sign.state, Err: a.sign.err, Who: a.sign.who, Provider: a.sign.provider}
		if a.sign.code != nil {
			v.Code, v.URL = a.sign.code.UserCode, a.sign.code.VerificationURI
			v.ExpiresIn = time.Until(a.sign.code.ExpiresAt)
		}
		s.SignIn = v
	}
	a.mu.Unlock()

	for _, rt := range rts {
		sp := rt.r.SpecCopy()
		v := RootView{ID: sp.ID, Kind: string(sp.Kind), Label: sp.Label, Account: sp.Account, AccountLabel: labels[sp.Account],
			RemotePath: sp.RemotePath, LocalPath: sp.LocalPath, KeepLocal: sp.KeepLocal, Paused: sp.Paused, MirrorDeletes: sp.MirrorDeletes,
			FreeUpDays: sp.FreeUpDays, Status: rt.r.Status()}
		if offline[sp.Account] {
			switch v.Status.State {
			case "ok", "syncing", "listing", "starting":
				v.Status.State, v.Status.Detail = "offline", "Waiting for the network"
				v.Status.Transfers = nil // they're waiting too
			}
		}
		if v.Status.Problems > 0 {
			v.ProblemFiles = rt.r.ProblemFiles(50, false)
		}
		if v.Status.Conflicts > 0 {
			v.Conflicts = rt.r.Conflicts(cloudNames[sp.Account])
		}
		if v.Status.Left > 0 {
			v.LeftFiles = rt.r.ProblemFiles(50, true)
		}
		if v.Status.Pending > 0 {
			v.Waiting, _ = rt.r.WaitingChanges(300)
			waitForNetwork(v.Waiting, offline[sp.Account], v.Status.State == "offline")
		}
		rt.mnt.Lock()
		v.Problem, v.ProblemTech = rt.mountErr, rt.mountTech
		hidden := rt.hidden
		rt.mnt.Unlock()
		if hidden && v.Problem == "" {
			v.Problem, v.ProblemTech = cantShow, "MPC runs in its own mount namespace and doesn't see the folder"
		}
		switch sp.Kind {
		case vault.KindBackup:
			v.Where = BrowserPath(sp.LocalPath)
		default:
			v.Where = BrowserPath(sp.MountPath)
		}
		s.Roots = append(s.Roots, v)
	}
	a.mu.Lock()
	for _, f := range a.failed {
		sp := f.spec
		v := RootView{ID: sp.ID, Kind: string(sp.Kind), Label: sp.Label, Account: sp.Account, AccountLabel: labels[sp.Account],
			RemotePath: sp.RemotePath, LocalPath: sp.LocalPath, KeepLocal: sp.KeepLocal, Paused: sp.Paused,
			FreeUpDays: sp.FreeUpDays, Problem: CouldntStart, ProblemTech: f.err, Status: vault.Status{State: "error"}}
		if sp.Kind == vault.KindBackup {
			v.Where = BrowserPath(sp.LocalPath)
		} else {
			v.Where = BrowserPath(sp.MountPath)
		}
		s.Roots = append(s.Roots, v)
	}
	for _, sp := range a.waiting {
		v := RootView{ID: sp.ID, Kind: string(sp.Kind), Label: sp.Label, Account: sp.Account, AccountLabel: labels[sp.Account],
			RemotePath: sp.RemotePath, LocalPath: sp.LocalPath, KeepLocal: sp.KeepLocal, Paused: sp.Paused,
			FreeUpDays: sp.FreeUpDays, Problem: "The drive " + filepath.Base(sp.Drive) + " isn't connected.",
			Status: vault.Status{State: "waiting"}}
		if a.isInternal(sp.Drive) || a.isInternal(sp.StoreDir) || a.isInternal(sp.LocalPath) || a.isInternal(sp.MountPath) {
			v.Problem = "Folders on the MPC's internal drive aren't supported."
			v.Status.State = "internal"
		}
		if sp.Kind == vault.KindBackup {
			v.Where = BrowserPath(sp.LocalPath)
		} else {
			v.Where = BrowserPath(sp.MountPath)
		}
		s.Roots = append(s.Roots, v)
	}
	a.mu.Unlock()
	sort.Slice(s.Roots, func(i, j int) bool {
		if s.Roots[i].Kind != s.Roots[j].Kind {
			return s.Roots[i].Kind < s.Roots[j].Kind
		}
		return s.Roots[i].Label < s.Roots[j].Label
	})
	sort.Slice(s.Accounts, func(i, j int) bool { return s.Accounts[i].Label < s.Accounts[j].Label })
	if cfg.StorageDrive != "" && !a.isInternal(cfg.StorageDrive) {
		for _, d := range device.Drives() {
			if d.Path == cfg.StorageDrive {
				d := d
				s.Storage = &d
			}
		}
		if s.Storage == nil {
			s.Storage = &device.Drive{Path: cfg.StorageDrive, Label: filepath.Base(cfg.StorageDrive)}
		}
	} else {
		s.NeedsStorage = true
	}
	return s
}

// BrowserPath turns a device path into what MPC's browser shows ("MPC SSD › Cloud › OneDrive").
func BrowserPath(p string) string {
	if p == "" {
		return ""
	}
	for _, pre := range []string{"/media/az01-internal-sd/", "/media/az01-internal/", "/sdcard/", "/nvme/"} {
		if strings.HasPrefix(p, pre) {
			rest := strings.TrimPrefix(p, pre)
			rest = strings.TrimPrefix(strings.TrimPrefix(rest, "MPC Documents/"), "Force Documents/")
			return "Internal › " + strings.ReplaceAll(rest, "/", " › ")
		}
	}
	if strings.HasPrefix(p, "/media/") {
		return strings.ReplaceAll(strings.TrimPrefix(p, "/media/"), "/", " › ")
	}
	return p
}

// failedRoot is a folder that couldn't start, and why.
type failedRoot struct {
	spec vault.Spec
	err  string
}
