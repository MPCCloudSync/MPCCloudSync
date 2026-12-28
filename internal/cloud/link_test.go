package cloud

import (
	"context"
	"testing"
	"time"
)

func TestLink(t *testing.T) {
	var none *Link
	none.Failed()
	none.Answered()
	if none.Down() {
		t.Error("no link is down")
	}
	l := &Link{}
	l.Failed()
	if l.Down() {
		t.Error("down after one failure")
	}
	l.since = time.Now().Add(-downAfter)
	l.Failed()
	if !l.Down() {
		t.Error("not down after failing for a while")
	}
	h := NewHurry(false)
	ctx := WithHurry(context.Background(), h)
	if l.AnswerWithin(ctx) != 0 || !l.Retry(ctx, time.Now()) {
		t.Error("a request that nobody waits for is cut short")
	}
	h.Start()
	if l.AnswerWithin(ctx) == 0 || l.Retry(ctx, time.Now()) {
		t.Error("a request that someone waits for is tried again while the cloud is out of reach")
	}
	l.Answered()
	if l.Down() || !l.Retry(ctx, time.Now()) || l.Retry(ctx, time.Now().Add(-time.Minute)) {
		t.Error("after an answer")
	}
}
