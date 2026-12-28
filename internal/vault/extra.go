package vault

import "sync"

// PushWorkers is how many uploads (and new folders) each folder can always run at once, whatever their size. Two large
// files already use most of a connection.
var PushWorkers = 2

// smallUpload is the size up to which a file can also use an extra upload. Sending such a file takes less time than
// waiting for the cloud's answer, so several at once are faster.
var smallUpload int64 = 1 << 20

// Extra lets folders upload more small files at once. All folders share it, so that many folders don't add up to more
// uploads than the MPC and the clouds can take. Folders that need it at the same time get equal shares. Otherwise the
// folder with the fastest cloud would get nearly all of it.
type Extra struct {
	mu      sync.Mutex
	n, used int
	held    map[*Root]int // the folders that need it, and how many each one has
	changed chan struct{} // closed when it's worth another try; nil when nobody waits for that
}

func NewExtra(n int) *Extra { return &Extra{n: n, held: map[*Root]int{}} }

// take reports whether r can start one more. If not, changed is closed when it's worth another try. A nil Extra has none.
func (x *Extra) take(r *Root) (ok bool, changed <-chan struct{}) {
	if x == nil {
		return false, nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.held[r] += 0 // it needs some
	share := (x.n + len(x.held) - 1) / len(x.held)
	if x.used < x.n && x.held[r] < share {
		x.used++
		x.held[r]++
		return true, nil
	}
	if x.changed == nil {
		x.changed = make(chan struct{})
	}
	return false, x.changed
}

// give returns one.
func (x *Extra) give(r *Root) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.used--
	x.held[r]--
	x.wakeLocked()
}

// leave notes that r has no more small files for now, so the others can have its share. It still gives back those it has.
func (x *Extra) leave(r *Root) {
	if x == nil {
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if n, ok := x.held[r]; ok && n == 0 {
		delete(x.held, r)
		x.wakeLocked()
	}
}

func (x *Extra) wakeLocked() {
	if x.changed != nil {
		close(x.changed)
		x.changed = nil
	}
}
