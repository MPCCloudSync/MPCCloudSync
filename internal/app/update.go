package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// DefaultUpdateURL is where the newest version is published (docs/latest.json on the website).
const DefaultUpdateURL = "https://mpccloudsync.com/latest.json"

// DefaultStatsURL is where each install checks in, so that installs can be counted: the "MPC Cloud Sync installs" Google Form, owned by mpccloudsync@gmail.com, whose answers go to a Google Sheet.
// It gets the random install ID, the version (uninstalledVersion at an uninstall) and the CPU, nothing else. {id}, {v} and {a} are filled in, and the
// query is posted as the form's fields.
var DefaultStatsURL = "https://docs.google.com/forms/d/e/1FAIpQLSdgMyURV5x3QWlooZk3m3ee8bCF1pE9N-PkEnyIn5LmsEt3KQ/formResponse" +
	"?entry.1278034373={id}&entry.807387714={v}&entry.1288960613={a}"

// Latest is docs/latest.json: the newest version, what's new in it, and notices for older installs.
type Latest struct {
	Version   string              `json:"version"`
	Message   string              `json:"message,omitempty"`
	Notices   []Notice            `json:"notices,omitempty"`
	Downloads map[string]Download `json:"downloads,omitempty"` // by chip: "armv7", "aarch64"
}

// Download is a release zip for one chip, and its SHA-256.
type Download struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// Notice is a message for installs older than Before (every install when Before is empty).
type Notice struct {
	Text   string `json:"text"`
	Before string `json:"before,omitempty"`
}

// UpdateView is what the UI shows about updates.
type UpdateView struct {
	On        bool         // checking is on (the default)
	Current   string       // this build's version
	Newer     string       // a newer version, when there is one
	Message   string       // what's new in it
	Notices   []string     // notices for this version
	CheckedAt time.Time    // last successful check
	CanUpdate bool         // Update now can install Newer on this MPC
	Checking  bool         // Check now is under way
	CheckErr  string       // why the last Check now failed
	Install   *InstallView // Update now, while it runs
}

// SetCheckUpdates turns the update check on or off (on by default).
func (a *App) SetCheckUpdates(on bool) error {
	a.mu.Lock()
	a.cfg.NoUpdateCheck = !on
	if !on {
		a.latest = nil
	}
	err := a.saveConfig()
	a.mu.Unlock()
	if on {
		select {
		case a.updWake <- struct{}{}:
		default:
		}
	}
	a.notify()
	return err
}

func (a *App) updateView() *UpdateView {
	v := &UpdateView{On: !a.cfg.NoUpdateCheck, Current: a.opt.Version, CheckedAt: a.checkedAt, Checking: a.checking,
		CheckErr: a.checkErr}
	if l := a.latest; l != nil && v.On {
		if newer(l.Version, a.opt.Version) {
			v.Newer, v.Message = l.Version, l.Message
			d, ok := l.Downloads[a.arch()]
			v.CanUpdate = ok && d.URL != "" && len(d.SHA256) == 64
		}
		for _, n := range l.Notices {
			if n.Text != "" && (n.Before == "" || newer(n.Before, a.opt.Version)) {
				v.Notices = append(v.Notices, n.Text)
			}
		}
	}
	if a.inst != nil {
		iv := *a.inst
		v.Install = &iv
	}
	return v
}

// CheckUpdatesNow checks for a newer version right away (Settings > Check now), even with daily checks off.
func (a *App) CheckUpdatesNow() {
	a.mu.Lock()
	a.checking, a.checkErr = true, ""
	a.mu.Unlock()
	a.notify()
	select {
	case a.updWake <- struct{}{}:
	default:
	}
}

// checkUpdates runs for the life of the app: a first check soon after start, then once a day (sooner after a
// failure, at once when the setting is turned back on).
//
// This and the check-in are best effort, and nothing waits for them: they have their own goroutine, make one request
// each with a time limit, don't try again until the next check, and never hold a.mu while they wait for the network.
func (a *App) checkUpdates(ctx context.Context) {
	url := a.opt.UpdateURL
	if url == "" {
		url = DefaultUpdateURL
	}
	wait := a.opt.UpdateFirst
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		case <-a.updWake:
		}
		a.mu.Lock()
		off, asked := a.cfg.NoUpdateCheck, a.checking
		a.mu.Unlock()
		if off && !asked {
			wait = 24 * time.Hour
			continue
		}
		l, err := a.fetchLatest(ctx, url)
		a.mu.Lock()
		a.checking = false
		if err != nil {
			a.checkErr = "Couldn't reach mpccloudsync.com. Check that the MPC is connected to the internet."
		} else {
			a.latest, a.checkedAt, a.checkErr = l, time.Now(), ""
		}
		a.mu.Unlock()
		a.notify()
		if !off { // not when checks are off and someone tapped Check now. After the check, so it can't hold that up
			a.checkIn(ctx)
		}
		if err != nil {
			a.logf("update check: %v", err)
			wait = 30 * time.Minute
			if off {
				wait = 24 * time.Hour
			}
			continue
		}
		if newer(l.Version, a.opt.Version) {
			a.logf("update: %s is available (this is %s)", l.Version, a.opt.Version)
		}
		wait = 24 * time.Hour
	}
}

func (a *App) fetchLatest(ctx context.Context, url string) (*Latest, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "MPCCloudSync/"+a.opt.Version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	var l Latest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&l); err != nil {
		return nil, err
	}
	if l.Version == "" {
		return nil, fmt.Errorf("%s: no version", url)
	}
	return &l, nil
}

// newer: is version a later than b? Dotted numbers ("1.10.0" > "1.9.2"); anything after a "-" is ignored.
func newer(a, b string) bool {
	pa, pb := parts(a), parts(b)
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func parts(v string) []int {
	v, _, _ = strings.Cut(strings.TrimPrefix(strings.TrimSpace(v), "v"), "-")
	var out []int
	for _, f := range strings.Split(v, ".") {
		n, err := strconv.Atoi(f)
		if err != nil {
			return out
		}
		out = append(out, n)
	}
	return out
}

// uninstalledVersion is the version in the check-in when Cloud Sync is uninstalled: this install is gone.
// The install's earlier rows say which version it was.
const uninstalledVersion = "0"

// checkIn sends this install's random ID, version and CPU: after each start, then once a day, only while the update check
// is on. Best effort: a failure is logged and tried again at the next check.
func (a *App) checkIn(ctx context.Context) {
	if a.opt.StatsURL == "-" {
		return
	}
	a.mu.Lock()
	if !a.pingedAt.IsZero() && time.Since(a.pingedAt) < 20*time.Hour {
		a.mu.Unlock()
		return
	}
	if a.cfg.InstallID == "" {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			a.mu.Unlock()
			return
		}
		a.cfg.InstallID = hex.EncodeToString(b)
		if err := a.saveConfig(); err != nil {
			a.logf("install id: %v", err)
		}
	}
	id := a.cfg.InstallID
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := a.sendCheckIn(ctx, id, a.opt.Version); err != nil {
		a.logf("check-in: %v", err)
		return
	}
	a.mu.Lock()
	a.pingedAt = time.Now()
	a.mu.Unlock()
}

// CheckInUninstalled says that this install is gone, at the end of an uninstall. It sends nothing if the
// update check is off, or if this install never checked in. It tries once, in the background, for a few seconds at
// most, and the uninstall goes on whatever happens. The channel closes when it's done, so that the program doesn't end
// before the request is sent.
func (a *App) CheckInUninstalled() <-chan struct{} {
	done := make(chan struct{})
	a.mu.Lock()
	id, off := a.cfg.InstallID, a.cfg.NoUpdateCheck
	a.mu.Unlock()
	if id == "" || off || a.opt.StatsURL == "-" {
		close(done)
		return done
	}
	limit := a.opt.UninstallCheckIn
	if limit == 0 {
		limit = 5 * time.Second
	}
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		if err := a.sendCheckIn(ctx, id, uninstalledVersion); err != nil {
			a.logf("check-in at uninstall: %v", err)
		}
	}()
	return done
}

// sendCheckIn posts one row to the form.
func (a *App) sendCheckIn(ctx context.Context, id, version string) error {
	u := a.opt.StatsURL
	if u == "" {
		u = DefaultStatsURL
	}
	base, query, _ := strings.Cut(u, "?")
	form, err := url.ParseQuery(query)
	if err != nil {
		return err
	}
	fill := map[string]string{"{id}": id, "{v}": version, "{a}": runtime.GOARCH}
	for _, vs := range form {
		for i, v := range vs {
			if f, ok := fill[v]; ok {
				vs[i] = f
			}
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "MPCCloudSync/"+a.opt.Version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", resp.Status)
	}
	return nil
}
