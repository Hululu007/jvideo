package app

import (
	"context"
	"errors"
	"time"

	"douyin/internal/dy"
	"douyin/internal/media"
)

// videoOptions is how the player fetches v.
func (a *app) videoOptions(dy.Video) media.StreamOptions {
	return media.StreamOptions{Headers: videoHeaders}
}

// liveOptions is videoOptions for a live room's stream.
func (a *app) liveOptions() media.StreamOptions {
	return media.StreamOptions{Headers: liveHeaders}
}

// fetchImage downloads Douyin covers and avatars.
func (a *app) fetchImage(u string) ([]byte, error) {
	if a.c != nil {
		return a.c.Image(u)
	}
	return nil, errors.New("image client unavailable")
}

// saveImageToTemp streams an original album photo (up to 64 MiB) into a
// temporary file in dir so large photos are not truncated at the 8 MiB display cap.
func (a *app) saveImageToTemp(ctx context.Context, u, dir string) (string, []byte, error) {
	if a.c != nil {
		return a.c.DownloadImage(ctx, u, dir)
	}
	return "", nil, errors.New("image client unavailable")
}

// openActiveLogin launches the Douyin login flow.
func (a *app) openActiveLogin() {
	a.openLogin()
}

// allUsers reads every page of next, and what it got before an error.
func allUsers(next dy.Pager[dy.User]) ([]dy.User, error) {
	var us []dy.User
	for {
		batch, err := next()
		if err != nil || len(batch) == 0 {
			return us, err
		}
		us = append(us, batch...)
	}
}

// setFollows keeps us as the accounts the Douyin account follows, atop 关注.
// A failed load says why, unless it got some, or there are some from before.
func (a *app) setFollows(us []dy.User, err error) {
	switch {
	case err == nil || len(us) > 0:
		a.follows, a.followMsg = us, ""
	case len(a.follows) == 0:
		a.followMsg = "关注列表没载入：" + err.Error()
	}
}

// accountCooldown is how long an account's counts, or the accounts it
// follows, once asked for, are taken as current: the card opened or 关注
// entered again within it asks for nothing.
const accountCooldown = 30 * time.Second

// syncGate lets one fetch of a thing run at a time, and none within
// accountCooldown of the last one's start. Only the UI goroutine touches it.
type syncGate struct {
	busy bool
	at   time.Time
}

func (g *syncGate) start() bool {
	if g.busy || time.Since(g.at) < accountCooldown {
		return false
	}
	g.busy, g.at = true, time.Now()
	return true
}

// accountSync is Douyin's gates: for its account's counts, and for the
// accounts it follows.
type accountSync struct{ me, follows syncGate }

func (a *app) accountSync() *accountSync {
	return &a.dySync
}

// refreshMe fetches the Douyin account anew, as its card opens or 关注 is
// entered, so a follow made on the phone or the web shows without a restart.
// 我的's tabs stay as they were.
func (a *app) refreshMe() {
	if a.c == nil || a.me.ID == "" {
		return
	}
	g := &a.dySync.me
	if !g.start() {
		return
	}
	fetch := a.c.Self
	go func() {
		me, err := fetch()
		a.post(func() {
			g.busy = false
			if err != nil {
				return
			}
			if a.me.ID == me.ID {
				a.me = me
			}
		})
	}()
}

// refreshFollows fetches the accounts the Douyin account follows anew, for the
// top of 关注.
func (a *app) refreshFollows() {
	if a.c == nil || a.me.ID == "" || !a.signedIn {
		return
	}
	g := &a.dySync.follows
	if !g.start() {
		return
	}
	next := a.c.Following(a.me.ID)
	gen := a.acctGen
	go func() {
		us, err := allUsers(next)
		a.post(func() {
			g.busy = false
			if a.acctGen != gen { // another Douyin account's now
				return
			}
			a.setFollows(us, err)
		})
	}()
}
