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

// DefaultStatsURL counts installs: a Google Form (still owned by the old project Google account; see DECISIONS.md) whose answers go to a Google Sheet.
// It gets the random install ID, the version and the CPU, nothing else. {id}, {v} and {a} are filled in, and the
// query is posted as the form's fields.
var DefaultStatsURL = "https://docs.google.com/forms/d/e/1FAIpQLSfyinVt2TYuZW4xF1Q_OiBPSJWb0GEGQeNVAJ-PpDgBjkSvaA/formResponse" +
	"?entry.1980783528={id}&entry.96078816={v}&entry.863413972={a}"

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
		if !off {
			a.countInstall(ctx) // not when checks are off and someone tapped Check now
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
		if err != nil {
			a.logf("update check: %v", err)
			a.notify()
			wait = 30 * time.Minute
			if off {
				wait = 24 * time.Hour
			}
			continue
		}
		if newer(l.Version, a.opt.Version) {
			a.logf("update: %s is available (this is %s)", l.Version, a.opt.Version)
		}
		a.notify()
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

// countInstall sends this install's random ID, version and CPU, at most once a day and only while the update check
// is on. Best effort: a failure is logged and tried again at the next check.
func (a *App) countInstall(ctx context.Context) {
	u := a.opt.StatsURL
	if u == "" {
		u = DefaultStatsURL
	}
	if u == "" || u == "-" {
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
	base, query, _ := strings.Cut(u, "?")
	form, err := url.ParseQuery(query)
	if err != nil {
		return
	}
	fill := map[string]string{"{id}": id, "{v}": a.opt.Version, "{a}": runtime.GOARCH}
	for k, vs := range form {
		for i, v := range vs {
			if f, ok := fill[v]; ok {
				vs[i] = f
			}
		}
		form[k] = vs
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base, strings.NewReader(form.Encode()))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "MPCCloudSync/"+a.opt.Version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.logf("install count: %v", err)
		return
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		a.logf("install count: %s", resp.Status)
		return
	}
	a.mu.Lock()
	a.pingedAt = time.Now()
	a.mu.Unlock()
}
