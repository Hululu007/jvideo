package app

import (
	"testing"

	"douyin/internal/dy"
)

// #260: a recommendation Douyin holds for identity verification brings the
// verification up, to be sent again once passed.
func TestVideoFeedbackHeldForPassportOpensVerification(t *testing.T) {
	p := stub("推荐", 1)
	p.list[0].v.ID = "1"
	ready(t, p.list[0])
	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 8), signedIn: true})
	a.web.a = a
	a.setRecommended = func(string, bool) error { return &dy.PassportError{} }
	tt := newTester(a)
	tt.Frame()
	for _, label := range []string{"更多", "推荐给朋友"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	// No window in tests: the verification page cannot open, which shows it was asked for.
	waitFor(t, a, tt, func() bool { return tt.HasText("验证页打不开：窗口还没打开") })
	if a.videoRecommended(p.list[0]) {
		t.Fatal("a held recommendation shows as done")
	}
}

func TestVideoFeedbackHeldForPassportResendsRecommendAndNotInterested(t *testing.T) {
	t.Run("recommend", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies: []string{
				testPassportHeldReply,
				testPassportHeldReply,
				`{"http":200,"code":0,"text":"{\"status_code\":0}"}`,
			},
			captchaStates: []string{`"shown"`, `"none"`},
		}
		a, c := newPassportTestApp(t, script)
		a.setRecommended = c.SetRecommended
		s := a.pages[0].list[0]

		a.sendVideoFeedback(s, feedbackRecommend)
		pumpUntil(t, a, func() bool {
			return a.feedbackNotice != nil && a.feedbackNotice.text == "已推荐给朋友"
		})
		if !a.videoRecommended(s) || a.loginOpen {
			t.Fatalf("after passport recommend: recommended=%v loginOpen=%v", a.videoRecommended(s), a.loginOpen)
		}
	})

	t.Run("not interested advances video", func(t *testing.T) {
		script := &passportScriptedWeb{
			writeReplies: []string{
				testPassportHeldReply,
				testPassportHeldReply,
				`{"http":200,"code":0,"text":"{\"status_code\":0}"}`,
			},
			captchaStates: []string{`"shown"`, `"none"`},
		}
		a, c := newPassportTestApp(t, script)
		p := stub("推荐", 2)
		p.list[0].v.ID, p.list[1].v.ID = "v1", "v2"
		a.pages = []*page{p}
		a.feed = p
		a.markNotInterested = c.MarkNotInterested

		a.sendVideoFeedback(p.list[0], feedbackNotInterested)
		pumpUntil(t, a, func() bool {
			return a.feedbackNotice != nil && a.feedbackNotice.text == "已标记不感兴趣"
		})
		if p.idx != 1 || a.loginOpen {
			t.Fatalf("after passport not interested: idx=%d loginOpen=%v", p.idx, a.loginOpen)
		}
	})
}
