package vault

import "sync"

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
	freed   chan struct{} // closed when one is given back; nil when nobody waits for that
}

func NewExtra(n int) *Extra { return &Extra{n: n} }

// take reports whether there was one left. If not, freed is closed when it's worth another try. A nil Extra has none.
func (x *Extra) take() (ok bool, freed <-chan struct{}) {
	if x == nil {
		return false, nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.used < x.n {
		x.used++
		return true, nil
	}
	if x.freed == nil {
		x.freed = make(chan struct{})
	}
	return false, x.freed
}

func (x *Extra) give() {
	x.mu.Lock()
	x.used--
	if x.freed != nil {
		close(x.freed)
		x.freed = nil
	}
	x.mu.Unlock()
}
