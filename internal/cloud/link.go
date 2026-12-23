package cloud

import (
	"context"
	"sync"
	"sync/atomic"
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

// WithHurry marks requests that someone may be waiting for, such as a file that MPC opens: while h is true, a request
// that gets no answer fails in seconds, and isn't retried for minutes.
func WithHurry(ctx context.Context, h *atomic.Bool) context.Context {
	return context.WithValue(ctx, hurryKey{}, h)
}

func hurry(ctx context.Context) bool {
	h, _ := ctx.Value(hurryKey{}).(*atomic.Bool)
	return h != nil && h.Load()
}

// AnswerWithin is how long a request may take to start answering; 0 means that the client's own limits apply.
func (l *Link) AnswerWithin(ctx context.Context) time.Duration {
	switch {
	case !hurry(ctx):
		return 0
	case l.Down():
		return 5 * time.Second
	}
	return 15 * time.Second
}

// Retry reports whether to send a request again that got no answer. began is when it was first sent.
func (l *Link) Retry(ctx context.Context, began time.Time) bool {
	return !hurry(ctx) || !l.Down() && time.Since(began) < 5*time.Second
}
