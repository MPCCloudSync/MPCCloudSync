package vault

import (
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Conflict is a file with two versions that the person can choose between: the cloud's, which has the file's name, and
// the MPC's beside it, named "name (MPC conflict date time).ext" (splitConflictLocked). The names are all that makes it
// one, so it's still there after a restart or a reinstall, and it's over when either file is renamed or deleted.
type Conflict struct {
	Path, Copy         string // the cloud's version, and the MPC's
	MPCTime, CloudTime time.Time
	MPCSize, CloudSize int64
	// What the other version will be named, when the MPC's is chosen and when the cloud's is.
	IfMPC, IfCloud string
}

const conflictTag = " (MPC conflict "

var conflictRE = regexp.MustCompile(`^(.+) \(MPC conflict \d{4}-\d{2}-\d{2} \d{4}(?: \d+)?\)$`)

// copyOf reports whether name is a conflict copy of the file named orig, in the same folder.
func copyOf(name, orig string) bool {
	ext := path.Ext(orig)
	m := conflictRE.FindStringSubmatch(strings.TrimSuffix(name, ext))
	return m != nil && path.Ext(name) == ext && (m[1]+ext == orig || len(orig) > maxStem && strings.HasPrefix(orig, m[1]))
}

// conflictOfLocked is the path of the file that p is a conflict copy of, or "".
func (r *Root) conflictOfLocked(p string) string {
	if r.Spec.Kind == KindBackup || !strings.Contains(p, conflictTag) {
		return "" // a Backup Folder never has the cloud's version on the MPC
	}
	dir, name := parentOf(p), baseOf(p)
	ext := path.Ext(name)
	m := conflictRE.FindStringSubmatch(strings.TrimSuffix(name, ext))
	if m == nil {
		return ""
	}
	if e := r.ix.get(join(dir, m[1]+ext)); e != nil {
		if e.Dir {
			return ""
		}
		return join(dir, m[1]+ext)
	}
	if len(m[1])+len(ext) < maxStem-utf8.UTFMax { // a very long name was shortened (altName): the file it came from starts the same
		return ""
	}
	for _, n := range r.ix.children(dir) {
		if strings.HasPrefix(n, m[1]) && path.Ext(n) == ext && len(n) > maxStem && !strings.Contains(n, conflictTag) {
			return join(dir, n)
		}
	}
	return ""
}

// Conflicts lists the files with two versions, the latest first. Of one file's copies, the newest comes first.
// cloud is the cloud's name ("OneDrive"), for the new names.
func (r *Root) Conflicts(cloud string) []Conflict {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Conflict
	for p, e := range r.ix.Entries {
		if e.Dir {
			continue
		}
		if q := r.conflictOfLocked(p); q != "" {
			c := r.ix.get(q)
			f := Conflict{Path: q, Copy: p, MPCTime: e.MTime, CloudTime: c.MTime, MPCSize: e.Size, CloudSize: c.Size}
			f.IfMPC, f.IfCloud = r.otherName(f, true, cloud), r.otherName(f, false, cloud)
			out = append(out, f)
		}
	}
	latest := func(c Conflict) time.Time {
		if c.MPCTime.After(c.CloudTime) {
			return c.MPCTime
		}
		return c.CloudTime
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := latest(out[i]), latest(out[j])
		if !a.Equal(b) {
			return a.After(b)
		}
		if !out[i].MPCTime.Equal(out[j].MPCTime) {
			return out[i].MPCTime.After(out[j].MPCTime)
		}
		return out[i].Copy < out[j].Copy
	})
	return out
}

// maxStem is how long a file's name can be before altName shortens it: a name can have 255 bytes at most, and what's
// added needs up to 40.
const maxStem = 215

// altName is a name for another version of p, beside it: "name (what date time).ext", with a number if that's taken.
func (r *Root) altName(p, what string, t time.Time) string {
	dir, name := parentOf(p), baseOf(p)
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for len(stem)+len(ext) > maxStem && stem != "" {
		_, n := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-n]
	}
	stamp := t.Local().Format("2006-01-02 1504")
	for i := 1; ; i++ {
		n := fmt.Sprintf("%s (%s %s)%s", stem, what, stamp, ext)
		if i > 1 {
			n = fmt.Sprintf("%s (%s %s %d)%s", stem, what, stamp, i, ext)
		}
		q := join(dir, n)
		if r.ix.get(q) != nil {
			continue
		}
		if _, err := os.Lstat(r.local(q)); err == nil {
			continue // on the drive, but not in the index yet
		}
		return q
	}
}

// otherName is the new name of the version that isn't chosen.
func (r *Root) otherName(c Conflict, useMPC bool, cloud string) string {
	if useMPC {
		return r.altName(c.Path, cloud, c.CloudTime)
	}
	return r.altName(c.Path, "MPC", c.MPCTime)
}

// ErrNoConflict: one of the two versions has been renamed or deleted since.
var ErrNoConflict = errors.New("This conflict is already resolved.")

// ErrBusy: one of the two versions can't be renamed right now.
var ErrBusy = errors.New("One of these files is still syncing. Try again in a minute.")

// busyLocked: p is downloading, or a file that the index doesn't know about is in its place on the drive.
func (r *Root) busyLocked(p string, e *Entry) bool {
	if r.fetching[e] != nil {
		return true
	}
	_, err := os.Lstat(r.local(p))
	return err == nil && !e.Local
}

// Resolve gives the chosen version the file's name, on the MPC and in the cloud. The other version remains beside it,
// with a name that says whose it is (IfMPC, IfCloud). It works without internet too: the cloud's files are renamed when the
// connection returns. It returns the other version's new path.
func (r *Root) Resolve(copyPath string, useMPC bool, cloud string) (string, error) {
	other, err := r.resolve(copyPath, useMPC, cloud)
	if err == nil {
		err = r.Save() // the names on the drive and in the index have to match after a power cut
	}
	return other, err
}

// ResolveAll resolves every conflict the same way. If a file has several copies from the MPC, the newest is the MPC's
// version, and the older ones remain beside it. It returns how many it resolved, and the first error.
func (r *Root) ResolveAll(useMPC bool, cloud string) (n int, first error) {
	done := map[string]bool{}
	for _, c := range r.Conflicts(cloud) {
		_, err := r.resolve(c.Copy, useMPC && !done[c.Path], cloud)
		if err == nil {
			n++
			done[c.Path] = true
		} else if first == nil && err != ErrNoConflict {
			first = err
		}
	}
	if err := r.Save(); first == nil {
		first = err
	}
	return n, first
}

func (r *Root) resolve(copyPath string, useMPC bool, cloud string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.conflictOfLocked(copyPath)
	mine, theirs := r.ix.get(copyPath), r.ix.get(p)
	if p == "" || mine == nil || theirs == nil {
		return "", ErrNoConflict
	}
	if r.busyLocked(copyPath, mine) || r.busyLocked(p, theirs) {
		return "", ErrBusy
	}
	c := Conflict{Path: p, Copy: copyPath, MPCTime: mine.MTime, CloudTime: theirs.MTime}
	other := r.otherName(c, useMPC, cloud)
	rename := func(from, to string, e *Entry) error {
		if err := r.renameLocalLocked(from, to); err != nil {
			return fmt.Errorf("Couldn't rename %s. Nothing was changed. Details: %w", baseOf(from), err)
		}
		r.movedLocked(from, e)
		r.ix.move(from, to)
		return nil
	}
	if !useMPC {
		if err := rename(copyPath, other, mine); err != nil {
			return "", err
		}
	} else {
		moved := theirs.Moved
		if err := rename(p, other, theirs); err != nil {
			return "", err
		}
		if err := rename(copyPath, p, mine); err != nil {
			if r.renameLocalLocked(other, p) == nil { // back as it was
				r.ix.move(other, p)
				theirs.Moved = moved
			}
			return "", err
		}
		// in the cloud, the name is free only once the other version has its new one
		mine.After = theirs.RID
	}
	r.markDirty()
	r.Wake()
	who := cloud + "'s"
	if useMPC {
		who = "the MPC's"
	}
	r.emit("info", p, "You chose "+who+" version. The other one is now "+baseOf(other)+".", 0)
	return other, nil
}

// waitsLocked: e takes a name that another file in the cloud still has. It waits until that one is renamed there.
func (r *Root) waitsLocked(e *Entry) bool {
	if e.After == "" {
		return false
	}
	if p, ok := r.ix.pathOfRID(e.After); ok {
		if o := r.ix.get(p); o != nil && o != e && o.Moved && o.Err == "" && !o.Left {
			return true
		}
	}
	e.After = ""
	return false
}
