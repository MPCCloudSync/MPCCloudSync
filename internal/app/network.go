package app

import (
	"context"
	"time"

	"mpccloudsync.com/cloudsync/internal/vault"
)

// offline: the MPC isn't on a network, or the account's cloud hasn't answered for a while. Requests are still being tried
// again at that point, so the account's own state doesn't say it yet.
func (a *App) offline(ac *account) bool {
	return a.opt.Connected != nil && !a.opt.Connected() || ac.link.Down()
}

// waitForNetwork corrects what uploads that have begun say while nothing gets through: it takes a while until they give up.
// account: its cloud is out of reach. folder: the folder's last try failed for that reason, so one that hasn't sent
// anything yet may fail, too.
func waitForNetwork(ws []vault.WaitingChange, account, folder bool) {
	for i := range ws {
		if w := &ws[i]; w.Now && (account || folder && w.Done == 0) {
			w.Now, w.Why = false, "Waiting for the network."
		}
	}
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
