package app

import (
	"context"
	"time"
)

// offline: the MPC isn't on a network, or the account's cloud hasn't answered for a while. Requests are still being tried
// again at that point, so the account's own state doesn't say it yet.
func (a *App) offline(ac *account) bool {
	return a.opt.Connected != nil && !a.opt.Connected() || ac.link.Down()
}

// watchNetwork shows a lost connection within seconds, and syncs again as soon as it's back.
func (a *App) watchNetwork(ctx context.Context) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	was := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for _, ac := range a.accountList() {
			id := ac.file.ID
			now := a.offline(ac)
			if now == was[id] {
				continue
			}
			was[id] = now
			if !now {
				a.wakeAccount(id)
				for _, rt := range a.rootsOf(id) {
					rt.r.Wake()
				}
			}
			a.notify()
		}
	}
}
