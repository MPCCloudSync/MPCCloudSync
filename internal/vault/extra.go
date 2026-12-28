package vault

import (
	"os"
	"sync"
)

// PushWorkers is how many uploads (and new folders) each folder can always run at once, whatever their size. Two large
// files already use most of a connection.
var PushWorkers = 2

// smallUpload is the size up to which a file can also use an extra upload. Sending such a file takes less time than
// waiting for the cloud's answer, so several at once are faster.
var smallUpload int64 = 1 << 20

// Extra lets folders upload more small files at once. All folders share it, so that many folders don't add up to more
// uploads than the clouds accept.
type Extra struct {
	mu      sync.Mutex
	n, used int
}

func NewExtra(n int) *Extra { return &Extra{n: n} }

// take reports whether there was one left. A nil Extra has none.
func (x *Extra) take() bool {
	if x == nil {
		return false
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.used >= x.n {
		return false
	}
	x.used++
	return true
}

func (x *Extra) give() {
	x.mu.Lock()
	x.used--
	x.mu.Unlock()
}

// small reports whether the file at p can use an extra upload.
func (r *Root) small(p string) bool {
	fi, err := os.Stat(r.local(p))
	return err == nil && fi.Size() <= smallUpload
}
