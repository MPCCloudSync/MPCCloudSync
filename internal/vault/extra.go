package vault

import "sync"

// PushWorkers is how many jobs each folder can always run at once, whatever their size. Two large files already use most of
// a connection.
var PushWorkers = 2

// smallFile is the size up to which a file is a small job, which can also be an extra one. Sending such a file takes less
// time than waiting for the cloud's answer, so several at once are faster. Everything that isn't a file is small.
var smallFile int64 = 1 << 20

// Extra lets folders run more small jobs at once. All folders share it, so that many folders don't add up to more
// than the MPC and the clouds can take. Folders that need it at the same time get equal shares. Otherwise the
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

// inParallel runs jobs of r several at once: up to PushWorkers of any size, and more small ones while the extra ones that
// all folders share allow it. Everything that has to do with the cloud and isn't waited for goes through here: changes
// (Push), downloads (FetchAll), and reading the cloud folder (Relist).
//
// next gives a job that can start now, or none. It's asked again after each job, and inParallel returns when it has none
// and nothing runs. With small, it may only give a small one. next and done are never called at the same time.
func inParallel[J any](r *Root, next func(small bool) (J, bool), run func(J) error, done func(J, error)) {
	type result struct {
		j     J
		extra bool
		err   error
	}
	x, results := r.env.Extra, make(chan result)
	running, extras := 0, 0 // running includes the extra ones
	defer x.leave(r)
	for {
		var changed <-chan struct{} // set when other folders have the extra ones
		for {
			extra := running-extras >= PushWorkers
			if extra {
				var ok bool
				if ok, changed = x.take(r); !ok {
					break
				}
			}
			j, ok := next(extra)
			if !ok {
				if extra {
					x.give(r)
				}
				x.leave(r)
				break
			}
			running++
			if extra {
				extras++
			}
			go func() { results <- result{j, extra, run(j)} }()
		}
		if running == 0 {
			return
		}
		select {
		case d := <-results:
			running--
			if d.extra {
				extras--
				x.give(r)
			}
			done(d.j, d.err)
		case <-changed:
		}
	}
}
