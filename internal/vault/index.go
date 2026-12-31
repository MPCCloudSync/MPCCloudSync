package vault

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mpccloudsync.com/cloudsync/internal/lowio"
)

// Entry is what the vault knows about one file or folder, keyed by its path relative to the root ("" is the root).
type Entry struct {
	Dir   bool      `json:"d,omitempty"`
	RID   string    `json:"rid,omitempty"`  // remote item id; "" = not in the cloud yet
	ETag  string    `json:"etag,omitempty"` // the remote version this entry is based on
	Hash  string    `json:"hash,omitempty"` // remote content hash for that version
	Size  int64     `json:"size,omitempty"`
	MTime time.Time `json:"mtime"`
	Local bool      `json:"local,omitempty"` // the content is on the MPC
	Dirty bool      `json:"dirty,omitempty"` // the local content has to be uploaded
	Moved bool      `json:"moved,omitempty"` // renamed or moved here; the cloud copy still has the old name
	Stale bool      `json:"stale,omitempty"` // the local copy is older than the cloud's: fetch again on next open
	Pin   bool      `json:"pin,omitempty"`   // always keep on the MPC
	// Local file's size and time when it last matched the cloud (backup roots: detects changes made while not watching).
	LSize  int64     `json:"lsize,omitempty"`
	LMTime time.Time `json:"lmtime"`
	Access time.Time `json:"access"`
	Err    string    `json:"err,omitempty"` // why it can't be uploaded (shown on the tile)
	// Left: the person chose Leave on the MPC only for it (it couldn't sync). It isn't synced, warned about or freed
	// up until they choose Sync it again; a file keeps its waiting upload, so it never leaves the MPC.
	Left bool `json:"left,omitempty"`
	// Tech: the cloud's own words for the last failure behind Err, for a Details line.
	Tech string `json:"tech,omitempty"`
	// After: the remote id of a file that has to be renamed in the cloud first, because this one takes its name (Resolve).
	After string `json:"after,omitempty"`
	// As is only for a Backup Folder: the file's name in the cloud, when a different version has its own name there (beside).
	As string `json:"as,omitempty"`
	// From, while Moved: the remote id of the folder that this is still in, in the cloud.
	From string `json:"from,omitempty"`
	// Was, while Moved: the name that it still has there.
	Was string `json:"was,omitempty"`
	// Sent, while Dirty: the checksums of the versions that Cloud Sync began to upload since the last one that it knows
	// arrived. If the cloud has one of them, it's from this MPC, and not a change by someone else (oursLocked).
	Sent []string `json:"sent,omitempty"`
	ino  uint64
}

// Tombstone is a cloud item to delete.
type Tombstone struct {
	RID    string `json:"rid"`
	ETag   string `json:"etag,omitempty"`
	Hash   string `json:"hash,omitempty"` // the content that was deleted
	Path   string `json:"path"`
	Dir    bool   `json:"d,omitempty"`
	Parent string `json:"parent,omitempty"` // the remote id of the folder it's in, in the cloud
	Name   string `json:"name,omitempty"`   // and its name there
}

// index holds the entries with lookups by remote id and by folder.
type index struct {
	RootRID string            `json:"root_rid"`
	Entries map[string]*Entry `json:"entries"`
	Tomb    []Tombstone       `json:"tomb,omitempty"`

	byRID   map[string]string
	kids    map[string]map[string]bool
	nextIno uint64
}

func newIndex() *index {
	ix := &index{Entries: map[string]*Entry{}}
	ix.rebuild()
	return ix
}

// splitTwins puts right a list where two names stand for one file in the cloud, as 1.4.4 and earlier could leave it.
// Which name is right isn't known here, so none keeps the file: what's on the MPC counts as not uploaded yet, and the
// cloud folder is read again before anything is uploaded or deleted. It reports whether there was anything to do.
func (ix *index) splitTwins(backup bool) bool {
	paths := map[string][]string{}
	for p, e := range ix.Entries {
		if p != "" && e.RID != "" {
			paths[e.RID] = append(paths[e.RID], p)
		}
	}
	found := false
	for rid, ps := range paths {
		if len(ps) < 2 {
			continue
		}
		found = true
		for _, p := range ps {
			e := ix.Entries[p]
			if !e.Dir && !e.Local && !backup {
				delete(ix.Entries, p) // in the cloud only: reading the folder brings it back
				continue
			}
			e.RID, e.ETag, e.Hash, e.Moved, e.Stale, e.After, e.As = "", "", "", false, false, "", ""
			e.Dirty = !e.Dir
		}
		// one of the names was deleted: the other still needs the file
		var tomb []Tombstone
		for _, t := range ix.Tomb {
			if t.RID != rid {
				tomb = append(tomb, t)
			}
		}
		ix.Tomb = tomb
	}
	if found {
		ix.RootRID = "" // so the cloud folder is read again first
		ix.rebuild()
	}
	return found
}

func (ix *index) rebuild() {
	ix.byRID = map[string]string{}
	ix.kids = map[string]map[string]bool{}
	if ix.Entries == nil {
		ix.Entries = map[string]*Entry{}
	}
	if ix.Entries[""] == nil {
		ix.Entries[""] = &Entry{Dir: true}
	}
	ix.Entries[""].Dir = true
	ix.Entries[""].RID = ix.RootRID
	ix.nextIno = 1
	keys := make([]string, 0, len(ix.Entries))
	for p := range ix.Entries {
		keys = append(keys, p)
	}
	sort.Strings(keys)
	for _, p := range keys {
		e := ix.Entries[p]
		ix.nextIno++
		e.ino = ix.nextIno
		if e.RID != "" {
			ix.byRID[e.RID] = p
		}
		if p != "" {
			ix.link(p)
		}
	}
	// Parents a crash left out.
	for _, p := range keys {
		for d := parentOf(p); d != ""; d = parentOf(d) {
			if ix.Entries[d] == nil {
				ix.put(d, &Entry{Dir: true, MTime: time.Now()})
			}
		}
	}
}

func parentOf(p string) string {
	d := path.Dir(p)
	if d == "." || d == "/" {
		return ""
	}
	return d
}

func baseOf(p string) string { return path.Base(p) }

func join(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

func (ix *index) link(p string) {
	d := parentOf(p)
	if ix.kids[d] == nil {
		ix.kids[d] = map[string]bool{}
	}
	ix.kids[d][baseOf(p)] = true
}

func (ix *index) unlink(p string) {
	d := parentOf(p)
	if k := ix.kids[d]; k != nil {
		delete(k, baseOf(p))
	}
}

func (ix *index) get(p string) *Entry { return ix.Entries[p] }

func (ix *index) put(p string, e *Entry) {
	if old := ix.Entries[p]; old != nil && old.RID != "" && old.RID != e.RID {
		delete(ix.byRID, old.RID)
	}
	if e.ino == 0 {
		ix.nextIno++
		e.ino = ix.nextIno
	}
	ix.Entries[p] = e
	if e.RID != "" {
		ix.byRID[e.RID] = p
	}
	if p != "" {
		ix.link(p)
	}
}

func (ix *index) setRID(p, rid string) {
	e := ix.Entries[p]
	if e == nil {
		return
	}
	if e.RID != "" {
		delete(ix.byRID, e.RID)
	}
	e.RID = rid
	if rid != "" {
		ix.byRID[rid] = p
	}
	if p == "" {
		ix.RootRID = rid
	}
}

// del removes p and everything under it.
func (ix *index) del(p string) {
	for name := range ix.kids[p] {
		ix.del(join(p, name))
	}
	delete(ix.kids, p)
	if e := ix.Entries[p]; e != nil && e.RID != "" {
		delete(ix.byRID, e.RID)
	}
	delete(ix.Entries, p)
	ix.unlink(p)
}

// move renames p (and everything under it) to q. q must be free.
func (ix *index) move(p, q string) {
	var paths []string
	for k := range ix.Entries {
		if k == p || strings.HasPrefix(k, p+"/") {
			paths = append(paths, k)
		}
	}
	sort.Strings(paths)
	moved := map[string]*Entry{}
	for _, k := range paths {
		moved[q+strings.TrimPrefix(k, p)] = ix.Entries[k]
	}
	for _, k := range paths {
		if e := ix.Entries[k]; e.RID != "" {
			delete(ix.byRID, e.RID)
		}
		delete(ix.Entries, k)
		delete(ix.kids, k)
		ix.unlink(k)
	}
	keys := make([]string, 0, len(moved))
	for k := range moved {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ix.put(k, moved[k])
	}
}

// children of dir p, sorted.
func (ix *index) children(p string) []string {
	var out []string
	for name := range ix.kids[p] {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// pathOfRID returns the path for a remote id.
func (ix *index) pathOfRID(rid string) (string, bool) {
	if rid != "" && rid == ix.RootRID {
		return "", true
	}
	p, ok := ix.byRID[rid]
	return p, ok
}

func loadIndex(file string) (*index, error) {
	b, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return newIndex(), nil
	}
	if err != nil {
		return nil, err
	}
	ix := &index{}
	if err := json.Unmarshal(b, ix); err != nil {
		return nil, err
	}
	ix.rebuild()
	return ix, nil
}

func (ix *index) save(file string) error {
	b, err := json.Marshal(ix)
	if err != nil {
		return err
	}
	return writeFileAtomic(file, b, 0o600)
}

// openIndex loads the saved index. If it can't be read it falls back to a finished save that hadn't replaced it yet
// (index.json.new), then to the one before (index.json.bak), and if none can be read, to a new index. The damaged
// files are kept aside. note says what happened when it wasn't the saved index itself: the root then adds what the
// copy doesn't know from the files on the MPC, and the cloud listing does the rest.
func openIndex(file string) (ix *index, note string, err error) {
	var broken []string
	for _, f := range []string{file, file + ".new", file + ".bak"} {
		if _, serr := os.Stat(f); serr != nil {
			continue
		}
		ix, lerr := loadIndex(f)
		if lerr != nil {
			broken = append(broken, f)
			continue
		}
		if len(broken) == 0 && f == file {
			return ix, "", nil
		}
		note = "The list of files was out of date. It was updated from the files on the MPC and in the cloud."
		if len(broken) > 0 {
			keepDamaged(broken)
			note = "The list of files was damaged. An earlier copy was used, and updated from the files on the MPC and in the cloud."
		}
		return ix, note, nil
	}
	if len(broken) == 0 {
		return newIndex(), "", nil // a new folder
	}
	keepDamaged(broken)
	return newIndex(), "The list of files was damaged. It was rebuilt from the files on the MPC and in the cloud.", nil
}

func keepDamaged(files []string) {
	stamp := time.Now().Format("20060102-150405")
	for _, f := range files {
		os.Rename(f, f+".damaged-"+stamp)
	}
}

// saveIndexFile writes the index next to the old one, then keeps the old one as index.json.bak.
func saveIndexFile(file string, b []byte, gently bool) error {
	if err := writeSynced(file+".new", b, 0o600, gently); err != nil {
		return err
	}
	if _, err := os.Stat(file); err == nil {
		if err := os.Rename(file, file+".bak"); err != nil {
			return err
		}
	}
	return os.Rename(file+".new", file)
}

func writeFileAtomic(file string, b []byte, mode os.FileMode) error {
	if err := writeSynced(file+".new", b, mode, false); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}

// writeSynced writes the file and waits until it is on the disk. Gently, it goes there in small pieces at low priority.
func writeSynced(file string, b []byte, mode os.FileMode, gently bool) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	for off := 0; gently && len(b) > lowio.WritePiece; off += lowio.WritePiece {
		if err := lowio.Write(f, b[:lowio.WritePiece], int64(off), nil); err != nil {
			f.Close()
			return err
		}
		b = b[lowio.WritePiece:]
	}
	if gently {
		err = lowio.Finish(f, b, nil)
	} else if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
