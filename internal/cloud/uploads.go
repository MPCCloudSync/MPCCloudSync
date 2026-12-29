package cloud

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Uploads keeps the addresses of unfinished upload sessions in a file, so an upload cut off by a restart or a
// dropped connection carries on where it stopped instead of starting over. With OneDrive, starting over isn't only
// slower: an unfinished session holds the file's name ("A file with the same name is currently being uploaded")
// until it expires, so a fresh session for the same name fails.
//
// Only the cloud knows whether an upload is gone, so it's asked, however old the upload is. OneDrive's sessions expire
// after 15 minutes, but each part that arrives makes that later, and the MPC's clock can be wrong.
type Uploads struct {
	File string

	mu     sync.Mutex
	m      map[string]SavedUpload
	loaded bool
}

// SavedUpload is one unfinished upload: its session address and the version of the file it's for.
type SavedUpload struct {
	URL     string    `json:"url"`
	Size    int64     `json:"size"`
	MTime   int64     `json:"mtime"` // UnixNano of the file's modification time
	IfMatch string    `json:"ifMatch,omitempty"`
	Expires time.Time `json:"expires,omitempty"` // as the cloud said when it began; see forgetAfter
}

// forgetAfter is how long after that an upload is kept that nothing asked for again, such as one of a file that's gone.
const forgetAfter = 7 * 24 * time.Hour

// UploadKey names an upload: the file it replaces, or the name in its folder.
func UploadKey(parentID, name, existingID string) string {
	if existingID != "" {
		return "item:" + existingID
	}
	return parentID + "/" + strings.ToLower(name)
}

func (u *Uploads) load() {
	if u.loaded {
		return
	}
	u.loaded = true
	u.m = map[string]SavedUpload{}
	if b, err := os.ReadFile(u.File); err == nil {
		json.Unmarshal(b, &u.m)
	}
	now := time.Now()
	for k, s := range u.m {
		if !s.Expires.IsZero() && now.After(s.Expires.Add(forgetAfter)) {
			delete(u.m, k)
		}
	}
}

func (u *Uploads) save() {
	if u.File == "" {
		return
	}
	if len(u.m) == 0 {
		os.Remove(u.File)
		return
	}
	b, err := json.Marshal(u.m)
	if err != nil {
		return
	}
	os.MkdirAll(filepath.Dir(u.File), 0o700)
	// written through to storage before it replaces the old list, so a power cut leaves the old list or the new one
	tmp := u.File + ".new"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil {
		os.Remove(tmp)
		return
	}
	if os.Rename(tmp, u.File) == nil {
		if d, err := os.Open(filepath.Dir(u.File)); err == nil {
			d.Sync()
			d.Close()
		}
	}
}

func (u *Uploads) Get(key string) (SavedUpload, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.load()
	s, ok := u.m[key]
	return s, ok
}

func (u *Uploads) Put(key string, s SavedUpload) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.load()
	u.m[key] = s
	u.save()
}

func (u *Uploads) Del(key string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.load()
	if _, ok := u.m[key]; ok {
		delete(u.m, key)
		u.save()
	}
}

// Len is the number of unfinished uploads kept.
func (u *Uploads) Len() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.load()
	return len(u.m)
}
