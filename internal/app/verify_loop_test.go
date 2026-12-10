package app

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/dy"
)

// TestSearchVerifyNoFrameRetryStorm verifies that a Douyin search page hitting
// dy.ErrVerify neither hammers the endpoint on every UI frame while the
// verification modal is open nor re-opens verification in an infinite loop when
// Douyin still holds back the post-verify retry (#421).
func TestSearchVerifyNoFrameRetryStorm(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	p := &page{
		title:      "搜索：顾潇然",
		grid:       true,
		verifyPath: dy.SearchGeneralVerifyPath("顾潇然"),
		next: func() ([]dy.Video, error) {
			calls.Add(1)
			return nil, dy.ErrVerify
		},
	}
	a := withRoots(&app{
		pages:     []*page{p},
		posted:    make(chan func(), 32),
		loginOpen: true,
		login:     login{verify: true, stop: func() {}},
	})
	drain := func() {
		t.Helper()
		for {
			select {
			case fn := <-a.posted:
				fn()
			default:
				return
			}
		}
	}
	waitPost := func() {
		t.Helper()
		select {
		case fn := <-a.posted:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("fetch did not settle")
		}
		drain()
	}

	tt := newTester(a)
	tt.Frame()
	waitPost()

	for range 10 {
		tt.Frame()
		a.fill()
	}
	drain()
	if got := calls.Load(); got != 1 {
		t.Fatalf("search calls while verify open = %d, want 1", got)
	}
	if len(a.login.retry) != 1 {
		t.Fatalf("queued verify retries = %d, want 1", len(a.login.retry))
	}

	retries := a.login.retry
	a.loginOpen, a.login = false, login{}
	for _, r := range retries {
		r.run()
	}
	waitPost()

	for range 10 {
		tt.Frame()
		a.fill()
	}
	drain()
	if got := calls.Load(); got != 2 {
		t.Fatalf("search calls after post-verify ErrVerify = %d, want 2", got)
	}
	if a.loginOpen {
		t.Fatal("verification modal re-opened after post-verify ErrVerify")
	}
	if !strings.Contains(p.msg, "验证过了") {
		t.Fatalf("post-verify msg = %q, want 验证过了...", p.msg)
	}

	a.refresh(p)
	waitPost()
	if got := calls.Load(); got != 3 {
		t.Fatalf("search calls after explicit refresh = %d, want 3", got)
	}
}

// TestSearchVerifyCancelHaltsAutoFetch verifies that cancelling an active
// verification dialog clears verifying state and stops the search grid from
// auto-refiring on the next UI frame (#421).
func TestSearchVerifyCancelHaltsAutoFetch(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	p := &page{
		title:      "搜索：顾潇然",
		grid:       true,
		verifyPath: dy.SearchGeneralVerifyPath("顾潇然"),
		next: func() ([]dy.Video, error) {
			calls.Add(1)
			return nil, dy.ErrVerify
		},
	}
	a := withRoots(&app{
		pages:     []*page{p},
		posted:    make(chan func(), 32),
		loginOpen: true,
		login:     login{verify: true, stop: func() {}},
	})
	tt := newTester(a)
	tt.Frame()
	select {
	case fn := <-a.posted:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("initial search did not settle")
	}

	a.cancelLogin()

	for range 10 {
		tt.Frame()
		a.fill()
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("search calls after cancelled verify = %d, want 1", got)
	}
	if p.msg != "验证没有完成" {
		t.Fatalf("cancelled msg = %q, want 验证没有完成", p.msg)
	}
}

// TestCommentsAndRepliesVerifyDeduplicatesAndRecoversOnCancel verifies that
// comment and reply expansion do not duplicate verify retries while waiting and
// recover cleanly for manual retry if verification is cancelled (#421).
func TestCommentsAndRepliesVerifyDeduplicatesAndRecoversOnCancel(t *testing.T) {
	t.Parallel()
	var commentCalls, replyCalls atomic.Int32
	sh := &sheet{
		v:     dy.Video{ID: "v1"},
		total: 10,
		next: func() ([]dy.Comment, error) {
			if commentCalls.Add(1) == 1 {
				return nil, dy.ErrVerify
			}
			return []dy.Comment{{ID: "c1", Text: "ok"}}, nil
		},
	}
	th := &thread{
		video: "v1",
		cid:   "c1",
		open:  true,
		next: func() ([]dy.Comment, error) {
			if replyCalls.Add(1) == 1 {
				return nil, dy.ErrVerify
			}
			return []dy.Comment{{ID: "r1", Text: "reply ok"}}, nil
		},
	}
	a := &app{
		sheet:     sh,
		posted:    make(chan func(), 16),
		loginOpen: true,
		login:     login{verify: true, stop: func() {}},
	}
	waitPost := func() {
		t.Helper()
		select {
		case fn := <-a.posted:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("callback did not settle")
		}
	}

	a.moreComments(sh)
	waitPost()
	a.moreReplies(th)
	waitPost()

	a.moreComments(sh)
	a.moreComments(sh)
	a.moreReplies(th)
	a.moreReplies(th)
	if commentCalls.Load() != 1 || replyCalls.Load() != 1 {
		t.Fatalf("calls while verifying: comments=%d replies=%d, want 1, 1", commentCalls.Load(), replyCalls.Load())
	}
	if len(a.login.retry) != 2 {
		t.Fatalf("queued retries = %d, want 2 (1 comment + 1 reply)", len(a.login.retry))
	}

	a.cancelLogin()
	a.moreComments(sh)
	waitPost()
	a.moreReplies(th)
	waitPost()
	if len(sh.items) != 1 || len(th.items) != 1 {
		t.Fatalf("after manual retry: comments=%d replies=%d, want 1, 1", len(sh.items), len(th.items))
	}
}

// TestVerifyProbePassed rejects HTTP 200 verification-challenge payloads that
// previously caused passVerification to close the modal immediately (#421).
func TestVerifyProbePassed(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		status int
		header string
		body   string
		want   bool
	}{
		{"valid search json", 200, "", `{"status_code":0,"data":[{"aweme_info":{"aweme_id":"1"}}]}`, true},
		{"valid comments json", 200, "", `{"status_code":0,"comments":[],"has_more":0}`, true},
		{"search verify_check", 200, "", `{"status_code":0,"data":[],"search_nil_info":{"search_nil_type":"verify_check"}}`, false},
		{"nil_info verify", 200, "", `{"status_code":0,"nil_info":{"search_nil_type":"verify"}}`, false},
		{"verify_data present", 200, "", `{"status_code":0,"verify_data":"{\"fp\":\"abc\"}"}`, false},
		{"filter_detail verify", 200, "", `{"status_code":0,"filter_detail":{"filter_type":"verify"}}`, false},
		{"nonzero status_code", 200, "", `{"status_code":2154,"status_msg":"verify"}`, false},
		{"bdturing header", 200, `{"type":"verify"}`, `{"status_code":0,"data":[]}`, false},
		{"empty body", 200, "", "", false},
		{"html challenge", 200, "", `<html><body>verify</body></html>`, false},
		{"empty json object", 200, "", `{}`, false},
		{"http 500", 500, "", `{"status_code":0}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := verifyProbePassed(tc.status, tc.header, tc.body); got != tc.want {
				t.Fatalf("verifyProbePassed(%d, %q, %q) = %v, want %v", tc.status, tc.header, tc.body, got, tc.want)
			}
		})
	}
}

// TestRunVerificationLoopWaitsForCaptchaAfterVerifyJSON ensures that an
// immediate HTTP 200 verify_check response keeps the panel open until the
// captcha appears and is solved, then re-probes and succeeds (#421).
func TestRunVerificationLoopWaitsForCaptchaAfterVerifyJSON(t *testing.T) {
	t.Parallel()
	var step atomic.Int32
	var probes atomic.Int32
	stateFn := func(context.Context) captchaState {
		switch step.Load() {
		case 0:
			return captchaNone
		case 1:
			step.Store(2)
			return captchaShown
		default:
			return captchaNone
		}
	}
	probeFn := func(context.Context) bool {
		if probes.Add(1) == 1 {
			step.Store(1)
			return false
		}
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if !runVerificationLoop(ctx, 10*time.Millisecond, 200*time.Millisecond, stateFn, probeFn, nil) {
		t.Fatal("runVerificationLoop returned false, want true after captcha solved")
	}
	if got := probes.Load(); got != 2 {
		t.Fatalf("probe count = %d, want 2", got)
	}

	cctx, ccancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer ccancel()
	if runVerificationLoop(cctx, 10*time.Millisecond, 100*time.Millisecond,
		func(context.Context) captchaState { return captchaNone },
		func(context.Context) bool { return false },
		nil) {
		t.Fatal("runVerificationLoop returned true on cancelled context")
	}
	if !errors.Is(cctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", cctx.Err())
	}
}
