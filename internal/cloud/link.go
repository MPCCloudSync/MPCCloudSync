package cloud

import (
	"context"
	"sync"
	"time"
)

// downAfter is how long requests go unanswered before the cloud counts as out of reach. A shorter gap is common on Wi-Fi.
const downAfter = 10 * time.Second

// Link knows whether an account's cloud answers. Requests are retried for a while before they fail, so without it a lost
// connection would show only minutes later. A nil Link does nothing.
type Link struct {
	mu    sync.Mutex
	since time.Time // the first request without an answer since the last answer
}

// Failed notes a request that got no answer.
func (l *Link) Failed() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if l.since.IsZero() {
		l.since = time.Now()
	}
	l.mu.Unlock()
}

// Answered notes any answer, an error included.
func (l *Link) Answered() {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.since = time.Time{}
	l.mu.Unlock()
}

// Down reports whether the cloud is out of reach.
func (l *Link) Down() bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.since.IsZero() && time.Since(l.since) >= downAfter
}

type hurryKey struct{}

// Hurry says whether MPC is waiting for a piece of work. It can start halfway, when MPC opens a file that's already
// downloading in the background, and it doesn't end before the work does. A nil Hurry never starts.
type Hurry struct {
	once sync.Once
	c    chan struct{}
}

func NewHurry(now bool) *Hurry {
	h := &Hurry{c: make(chan struct{})}
	if now {
		h.Start()
	}
	return h
}

func (h *Hurry) Start() { h.once.Do(func() { close(h.c) }) }

// C is closed once MPC is waiting.
func (h *Hurry) C() <-chan struct{} {
	if h == nil {
		return nil
	}
	return h.c
}

func (h *Hurry) Is() bool {
	select {
	case <-h.C():
		return true
	default:
		return false
	}
}

// WithHurry marks work that someone may be waiting for, such as a file that MPC opens: once h starts, a request that gets no
// answer fails in seconds and isn't retried for minutes, and nothing is done at low priority (internal/background).
func WithHurry(ctx context.Context, h *Hurry) context.Context {
	return context.WithValue(ctx, hurryKey{}, h)
}

// HurryOf is the Hurry that ctx came with, or nil.
func HurryOf(ctx context.Context) *Hurry {
	h, _ := ctx.Value(hurryKey{}).(*Hurry)
	return h
}

// AnswerWithin is how long a request may take to start answering; 0 means that the client's own limits apply.
func (l *Link) AnswerWithin(ctx context.Context) time.Duration {
	switch {
	case !HurryOf(ctx).Is():
		return 0
	case l.Down():
		return 5 * time.Second
	}
	return 15 * time.Second
}

// Retry reports whether to send a request again that got no answer. began is when it was first sent.
func (l *Link) Retry(ctx context.Context, began time.Time) bool {
	return !HurryOf(ctx).Is() || !l.Down() && time.Since(began) < 5*time.Second
}
