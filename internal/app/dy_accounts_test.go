package app

import (
	"testing"

	"douyin/internal/dy"
)

// A switch leaves nothing of the account before: its profile, its lists,
// and what its 关注 and 推荐 loaded, which load anew for the next (#167).
func TestAccountSwitchDropsTheAccountBefore(t *testing.T) {
	none := func() ([]dy.Video, error) { return nil, nil }
	a := withRoots(&app{pages: []*page{stub("推荐", 2)}})
	a.feed.next, a.picks.next = none, none
	a.follow = stub("关注", 3)
	a.follow.restart = func() dy.Pager[dy.Video] { return none }
	a.tabPages = map[int]*page{0: a.picks}
	mine := stub("作品", 1)
	a.mine = map[string]*page{"作品": mine}
	a.pages = []*page{mine, stub("@某人", 1)}
	a.mineFrom = []*page{a.feed}
	a.me, a.follows, a.unread, a.signedIn = dy.User{ID: "secA", Name: "大号"}, []dy.User{{ID: "x"}}, 3, true
	a.followState = map[string]int{"x": 1}
	a.notes = &notes{}

	a.resetAccount()

	if a.me.ID != "" || a.follows != nil || a.mine != nil || a.mineFrom != nil || a.followState != nil || a.unread != 0 || a.signedIn || a.notes != nil {
		t.Fatalf("account state kept: me %+v follows %v mine %v mineFrom %v followState %v unread %d signedIn %v", a.me, a.follows, a.mine, a.mineFrom, a.followState, a.unread, a.signedIn)
	}
	if len(a.pages) != 1 || a.pages[0] != a.feed {
		t.Fatalf("pages after the switch: %d, first %q; want 推荐, the 抖音启动默认页, alone in place of 我的", len(a.pages), a.pages[0].title)
	}
	if len(a.follow.list) != 0 || len(a.feed.list) != 0 {
		t.Fatalf("关注 kept %d videos, 推荐 %d, of the account before", len(a.follow.list), len(a.feed.list))
	}
	if a.acctGen != 1 {
		t.Fatalf("acctGen %d: answers asked for the account before would land", a.acctGen)
	}
}

// Whatever root was open, the next account opens on the 抖音启动默认页 chosen
// in the settings, clears previous items, and asks for its first screen, not
// on a hard-coded 精选 (#836).
func TestAccountChangeOpensOnTheDefaultHome(t *testing.T) {
	none := func() ([]dy.Video, error) { return nil, nil }
	fresh := func(title string, grid bool) *page {
		p := stub(title, 1)
		p.grid = grid
		p.next = none
		p.restart = func() dy.Pager[dy.Video] { return none }
		return p
	}
	for _, start := range douyinStartPages {
		for _, from := range []string{"我的", "推荐", "精选", "关注", "朋友", "直播", "短剧"} {
			a := &app{startPage: start.key}
			a.feed = fresh("推荐", false)
			a.picks = fresh("精选", true)
			a.follow = fresh("关注", true)
			a.friends = fresh("朋友", true)
			a.live = fresh("直播", true)
			a.drama = fresh("短剧", true)
			a.tabPages = map[int]*page{0: a.picks}
			mine := stub("作品", 1)
			a.mine = map[string]*page{"作品": mine}
			roots := map[string]*page{
				"我的": mine,
				"推荐": a.feed,
				"精选": a.picks,
				"关注": a.follow,
				"朋友": a.friends,
				"直播": a.live,
				"短剧": a.drama,
			}
			a.pages = []*page{roots[from], stub("@某人", 1)}
			a.paused = true

			a.resetAccount()

			want := a.initialPage()
			if len(a.pages) != 1 || a.pages[0] != want {
				t.Fatalf("抖音启动默认页 %s, switched from %s: opens on %q (%d pages), want %q", start.label, from, a.pages[0].title, len(a.pages), want.title)
			}
			if a.paused || want.paused {
				t.Fatalf("抖音启动默认页 %s, switched from %s: paused kept (app=%v page=%v)", start.label, from, a.paused, want.paused)
			}
			if len(want.list) != 0 {
				t.Fatalf("抖音启动默认页 %s, switched from %s: %q kept %d stale videos", start.label, from, want.title, len(want.list))
			}
			if !want.fetching {
				t.Fatalf("抖音启动默认页 %s, switched from %s: %q does not ask for its first screen", start.label, from, want.title)
			}
		}
	}
}

func TestAccountResetEmptiesPicksWithoutTabPagesAndHandlesNilInitialPage(t *testing.T) {
	none := func() ([]dy.Video, error) { return nil, nil }
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, startPage: "picks"})
	a.picks.next = none
	a.picks.restart = func() dy.Pager[dy.Video] { return none }
	a.resetAccount()
	if len(a.pages) != 1 || a.pages[0] != a.picks || len(a.picks.list) != 0 || !a.picks.fetching {
		t.Fatalf("picks without tabPages: pages=%d len=%d fetching=%v", len(a.pages), len(a.picks.list), a.picks.fetching)
	}

	// Minimal test app with no root pages initialized should not panic.
	orphan := stub("临时页", 1)
	b := &app{pages: []*page{orphan}}
	b.resetAccount()
	if len(b.pages) != 1 || b.pages[0] != orphan {
		t.Fatalf("nil initialPage fallback: pages=%v", b.pages)
	}
}

func TestAccountResetPreservesTrayHibernateAndResetsLiveRoomAndSpeed(t *testing.T) {
	none := func() ([]dy.Video, error) { return nil, nil }

	// Hibernated in tray: keep paused state in sync so restoring never blasts audio.
	hib := withRoots(&app{
		pages:          []*page{stub("推荐", 1)},
		inTray:         true,
		trayHibernated: true,
		paused:         true,
	})
	hib.feed.next = none
	hib.resetAccount()
	if !hib.paused || !hib.pages[0].paused {
		t.Fatalf("tray-hibernated reset dropped paused state: app=%v page=%v", hib.paused, hib.pages[0].paused)
	}

	// Active Douyin mode: closes live room chat and restores default speed on playable home.
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, mode: modeDouyin})
	a.feed.next = none
	a.setDefaultSpeed(modeDouyin, 1.25)
	a.setSpeed(modeDouyin, 2.0)
	liveCanceled := false
	a.liveChat = &liveRoomView{cancel: func() { liveCanceled = true }}

	a.resetAccount()

	if a.liveChat != nil || !liveCanceled {
		t.Fatalf("resetAccount did not close live room: liveChat=%v canceled=%v", a.liveChat, liveCanceled)
	}
	if got := a.speedOf(modeDouyin); got != 1.25 {
		t.Fatalf("resetAccount speed = %.2f, want default 1.25", got)
	}
}
