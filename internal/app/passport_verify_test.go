package app

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"douyin/internal/dy"
)

const testPassportHeldReply = `{"http":200,"code":null,"text":"","passport":"{\"account_flow\":\"verify\",\"event_params\":{\"verify_scene\":\"/aweme/v1/web/commit/item/digg/\"}}"}`

// passportScriptedWeb simulates Douyin's WebView for both dy.Client (writes +
// RefreshGuard) and app.web (readyState wait + captchaState polls).
type passportScriptedWeb struct {
	mu            sync.Mutex
	writeReplies  []string
	captchaStates []string
	writeCalls    int
	guardCalls    int
	openedURLs    []string
}

func (w *passportScriptedWeb) eval(_ context.Context, js string) ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case strings.Contains(js, "innerWidth > 0 && innerHeight > 0"):
		return []byte("true"), nil
	case strings.Contains(js, "security-sdk/s_sdk_crypt_sdk"):
		w.guardCalls++
		return []byte("null"), nil
	case strings.Contains(js, captchaSelector):
		state := `"none"`
		if len(w.captchaStates) > 0 {
			state = w.captchaStates[0]
			if len(w.captchaStates) > 1 {
				w.captchaStates = w.captchaStates[1:]
			}
		}
		return []byte(state), nil
	default:
		w.writeCalls++
		reply := `{"http":200,"code":0,"text":"{\"status_code\":0}"}`
		if len(w.writeReplies) > 0 {
			reply = w.writeReplies[0]
			if len(w.writeReplies) > 1 {
				w.writeReplies = w.writeReplies[1:]
			}
		}
		return []byte(reply), nil
	}
}

func newPassportTestApp(t *testing.T, script *passportScriptedWeb) (*app, *dy.Client) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	origWait, origPoll := passportWaitTimeout, captchaPollInterval
	passportWaitTimeout = 40 * time.Millisecond
	captchaPollInterval = 5 * time.Millisecond
	t.Cleanup(func() {
		passportWaitTimeout = origWait
		captchaPollInterval = origPoll
	})

	p := stub("推荐", 1)
	p.list[0].v = dy.Video{ID: "v1", Author: "博主甲", AuthorID: "sec-a", AuthorUID: "uid-a", Likes: 10}
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status_code":0,"followings":[]}`)
	})
	a := withRoots(&app{
		pages:    []*page{p},
		c:        c,
		signedIn: true,
		me:       dy.User{ID: "sec-me", UID: "uid-me", Name: "我自己", Following: 5},
		posted:   make(chan func(), 32),
	})
	a.web.a = a
	a.web.openFn = func(u string) error {
		script.mu.Lock()
		script.openedURLs = append(script.openedURLs, u)
		script.mu.Unlock()
		return nil
	}
	a.web.evalFn = script.eval
	a.web.cookiesFn = func() ([]dy.Cookie, error) {
		return []dy.Cookie{{Name: "sessionid", Value: "sess1"}}, nil
	}
	c.SetWeb(&a.web)
	a.setLiked = c.SetLiked
	a.setSaved = c.SetSaved
	a.setFollowed = c.SetFollowed
	a.likeComment = c.SetCommentLiked
	a.setLater = c.SetWatchLater
	a.sendDanmaku = func(id string, at time.Duration, text string) error {
		return c.SendDanmaku(id, a.me.UID, at, text)
	}
	return a, c
}

func pumpUntil(t *testing.T, a *app, cond func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for !cond() {
		select {
		case fn := <-a.posted:
			fn()
		case <-deadline:
			t.Fatalf("timed out waiting for condition (loginOpen=%v toast=%q)", a.loginOpen, a.toast)
		}
	}
}

func TestPassportVerifyResendsWriteActions(t *testing.T) {
	t.Run("like and double-click like", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies: []string{
				testPassportHeldReply, // initial hidden-page attempt
				testPassportHeldReply, // round 1 in visible page triggers SDK verification
				`{"http":200,"code":0,"text":"{\"status_code\":0,\"is_digg\":0}"}`,
			},
			captchaStates: []string{`"none"`, `"shown"`, `"shown"`, `"none"`},
		}
		a, _ := newPassportTestApp(t, script)
		s := a.pages[0].list[0]

		a.triggerDoubleClickLike(a.pages[0], s, 200, 200, time.Now())
		pumpUntil(t, a, func() bool { return a.toast == "验证通过，已点赞" })

		if !s.v.Liked || s.v.Likes != 11 || a.loginOpen {
			t.Fatalf("after passport like: liked=%v likes=%d loginOpen=%v toast=%q", s.v.Liked, s.v.Likes, a.loginOpen, a.toast)
		}
		script.mu.Lock()
		defer script.mu.Unlock()
		if script.writeCalls != 3 || script.guardCalls != 1 || len(script.openedURLs) != 1 || script.openedURLs[0] != douyinHome {
			t.Fatalf("calls=%d guard=%d opened=%v", script.writeCalls, script.guardCalls, script.openedURLs)
		}
	})

	t.Run("follow", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies: []string{
				testPassportHeldReply,
				testPassportHeldReply,
				`{"http":200,"code":0,"text":"{\"status_code\":0,\"follow_status\":2}"}`,
			},
			captchaStates: []string{`"shown"`, `"none"`},
		}
		a, _ := newPassportTestApp(t, script)
		profileUser := dy.User{ID: "sec-a", UID: "uid-a", Name: "博主甲", Followers: 50}
		a.pages = append(a.pages, &page{title: "@博主甲", authorID: "sec-a", user: &profileUser})

		a.toggleFollow("sec-a", "uid-a", "博主甲", 0)
		pumpUntil(t, a, func() bool { return a.toast == "已关注 博主甲" })
		pumpUntil(t, a, func() bool { return !a.accountSync().follows.busy })

		if a.followStatus("sec-a", 0) != 2 || a.me.Following != 6 || profileUser.Followers != 51 || a.loginOpen {
			t.Fatalf("after passport follow: st=%d following=%d followers=%d loginOpen=%v",
				a.followStatus("sec-a", 0), a.me.Following, profileUser.Followers, a.loginOpen)
		}
	})

	t.Run("comment like", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies: []string{
				testPassportHeldReply,
				`{"http":200,"code":0,"text":"{\"status_code\":0}"}`,
			},
		}
		a, _ := newPassportTestApp(t, script)
		sh := &sheet{v: dy.Video{ID: "v1"}, items: []dy.Comment{{ID: "c1", Text: "评论", Likes: 3}}}
		a.sheet = sh

		a.toggleCommentLike(sh, "c1", false)
		pumpUntil(t, a, func() bool { return a.toast == "验证通过，已赞评论" })

		if !sh.items[0].Liked || sh.items[0].Likes != 4 {
			t.Fatalf("after passport comment like: %+v", sh.items[0])
		}
	})

	t.Run("watch later", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies: []string{
				testPassportHeldReply,
				`{"http":200,"code":0,"text":"{\"status_code\":0}"}`,
			},
		}
		a, _ := newPassportTestApp(t, script)

		a.toggleLater(dy.Video{ID: "v1"})
		pumpUntil(t, a, func() bool { return a.toast == "已加入稍后再看" })

		if !a.later["v1"] {
			t.Fatal("watch later not marked added after verification")
		}
	})

	t.Run("collect", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies: []string{
				testPassportHeldReply,
				`{"http":200,"code":0,"text":"{\"status_code\":0}"}`,
			},
		}
		a, _ := newPassportTestApp(t, script)
		s := a.pages[0].list[0]
		s.v.Collects = 7

		a.collect(s)
		pumpUntil(t, a, func() bool { return a.toast == "验证通过，已收藏" })

		if !s.v.Saved || s.v.Collects != 8 {
			t.Fatalf("after passport collect: saved=%v collects=%d", s.v.Saved, s.v.Collects)
		}
	})

	t.Run("follow invalid status after resend reports error", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies: []string{
				testPassportHeldReply,
				`{"http":200,"code":0,"text":"{\"status_code\":0,\"follow_status\":0}"}`,
			},
		}
		a, _ := newPassportTestApp(t, script)

		a.toggleFollow("sec-a", "uid-a", "博主甲", 0)
		pumpUntil(t, a, func() bool { return strings.Contains(a.toast, "关注没成功：抖音未更新关注状态") })

		if a.followStatus("sec-a", 0) != 0 || a.me.Following != 5 {
			t.Fatalf("invalid resent follow mutated state: st=%d following=%d", a.followStatus("sec-a", 0), a.me.Following)
		}
	})

	t.Run("bullet comment", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies: []string{
				testPassportHeldReply,
				`{"http":200,"code":0,"text":"{\"status_code\":0}"}`,
			},
		}
		a, _ := newPassportTestApp(t, script)
		a.dmText = "好看"

		a.sendBullet(a.pages[0].list[0])
		pumpUntil(t, a, func() bool { return a.toast == "弹幕已发送" })
	})
}

func TestPassportVerifyGuardsAndFailureModes(t *testing.T) {
	t.Run("already open login panel does not hijack", func(t *testing.T) {
		script := &passportScriptedWeb{}
		a, _ := newPassportTestApp(t, script)
		a.loginOpen = true
		landed := false
		if !a.verifyPassport(&dy.PassportError{}, func([]byte) { landed = true }) {
			t.Fatal("verifyPassport returned false for PassportError")
		}
		if landed || len(script.openedURLs) != 0 {
			t.Fatalf("hijacked open login panel: landed=%v opened=%v", landed, script.openedURLs)
		}
	})

	t.Run("captcha never appears times out cleanly", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies:  []string{testPassportHeldReply, testPassportHeldReply},
			captchaStates: []string{`"none"`},
		}
		a, _ := newPassportTestApp(t, script)
		s := a.pages[0].list[0]

		a.like(s)
		pumpUntil(t, a, func() bool { return strings.Contains(a.toast, "抖音的身份验证没有出现") })

		if s.v.Liked || s.v.Likes != 10 || a.loginOpen {
			t.Fatalf("timeout left dirty state: liked=%v likes=%d loginOpen=%v", s.v.Liked, s.v.Likes, a.loginOpen)
		}
	})

	t.Run("stops after three resend attempts", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies:  []string{testPassportHeldReply},
			captchaStates: []string{`"shown"`, `"none"`, `"shown"`, `"none"`},
		}
		a, _ := newPassportTestApp(t, script)
		s := a.pages[0].list[0]

		a.like(s)
		pumpUntil(t, a, func() bool { return strings.Contains(a.toast, "身份验证没有完成") })

		script.mu.Lock()
		calls := script.writeCalls
		script.mu.Unlock()
		// 1 initial send + 3 resend rounds in passPassport = 4 total writes.
		if calls != 4 || s.v.Liked || a.loginOpen {
			t.Fatalf("max rounds: calls=%d liked=%v loginOpen=%v toast=%q", calls, s.v.Liked, a.loginOpen, a.toast)
		}
	})

	t.Run("user closing panel cancels without calling landed", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies:  []string{testPassportHeldReply, testPassportHeldReply},
			captchaStates: []string{`"shown"`}, // stays shown until cancelled
		}
		a, _ := newPassportTestApp(t, script)
		s := a.pages[0].list[0]

		a.like(s)
		pumpUntil(t, a, func() bool { return a.loginOpen && a.login.stop != nil })
		a.login.stop()
		a.loginOpen = false
		a.loginGen++

		// Wait briefly for the background goroutine to post and be ignored by loginGen mismatch.
		time.Sleep(30 * time.Millisecond)
		for len(a.posted) > 0 {
			(<-a.posted)()
		}
		if s.v.Liked || s.v.Likes != 10 {
			t.Fatalf("closed verification mutated state: liked=%v likes=%d", s.v.Liked, s.v.Likes)
		}
	})

	t.Run("non-passport error returns false", func(t *testing.T) {
		script := &passportScriptedWeb{}
		a, _ := newPassportTestApp(t, script)
		if a.verifyPassport(dy.ErrNeedLogin, func([]byte) {}) {
			t.Fatal("ErrNeedLogin matched verifyPassport")
		}
	})
}

func TestHibernateAndSwitchModeCancelPassportVerify(t *testing.T) {
	t.Run("hibernateForTray cancels in-flight verifyPassport and clears download modals", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies:  []string{testPassportHeldReply, testPassportHeldReply},
			captchaStates: []string{`"shown"`},
		}
		a, _ := newPassportTestApp(t, script)
		s := a.pages[0].list[0]
		a.dl.open = true
		a.dlConfirm = &downloadConfirm{slot: s}

		a.like(s)
		pumpUntil(t, a, func() bool { return a.loginOpen && a.login.stop != nil })
		genBefore := a.loginGen

		a.hibernateForTray()
		if a.loginOpen || a.web.layout || a.login.stop != nil || a.loginGen == genBefore {
			t.Fatalf("hibernateForTray left login state dirty: open=%v layout=%v stop=%v gen=%d/%d",
				a.loginOpen, a.web.layout, a.login.stop != nil, a.loginGen, genBefore)
		}
		if a.dl.open || a.dlConfirm != nil {
			t.Fatalf("hibernateForTray left download modals open: dl.open=%v dlConfirm=%v", a.dl.open, a.dlConfirm != nil)
		}

		// Drain any late post from the cancelled verifyPassport goroutine; it must be ignored.
		a.toast = ""
		time.Sleep(30 * time.Millisecond)
		for len(a.posted) > 0 {
			(<-a.posted)()
		}
		if s.v.Liked || a.toast != "" {
			t.Fatalf("cancelled verifyPassport mutated state after hibernateForTray: liked=%v toast=%q", s.v.Liked, a.toast)
		}
	})

	t.Run("switchMode leaving Douyin cancels verifyPassport and clears download modals", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies:  []string{testPassportHeldReply, testPassportHeldReply},
			captchaStates: []string{`"shown"`},
		}
		a, _ := newPassportTestApp(t, script)
		a.hg = &hgApp{stack: []*hgPage{{kind: hgPageRoot}}, svc: &fakeHGService{}}
		s := a.pages[0].list[0]
		a.dl.open = true
		a.dlConfirm = &downloadConfirm{slot: s}

		a.like(s)
		pumpUntil(t, a, func() bool { return a.loginOpen && a.login.stop != nil })
		genBefore := a.loginGen

		a.switchMode(modeHongguo)
		if a.mode != modeHongguo {
			t.Fatalf("mode = %v, want modeHongguo", a.mode)
		}
		if a.loginOpen || a.web.layout || a.login.stop != nil || a.loginGen == genBefore {
			t.Fatalf("switchMode left login state dirty: open=%v layout=%v stop=%v gen=%d/%d",
				a.loginOpen, a.web.layout, a.login.stop != nil, a.loginGen, genBefore)
		}
		if a.web.v != nil {
			t.Fatal("switchMode leaving unpassed verification should destroy webview")
		}
		if a.dl.open || a.dlConfirm != nil {
			t.Fatalf("switchMode left download modals open: dl.open=%v dlConfirm=%v", a.dl.open, a.dlConfirm != nil)
		}

		a.toast = ""
		time.Sleep(30 * time.Millisecond)
		for len(a.posted) > 0 {
			(<-a.posted)()
		}
		if s.v.Liked || a.toast != "" {
			t.Fatalf("cancelled verifyPassport mutated state after switchMode: liked=%v toast=%q", s.v.Liked, a.toast)
		}
	})
}
