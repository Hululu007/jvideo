package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

func hasRedHeartPixel(tt *ui.Tester, cx, cy int, minR uint8) bool {
	img := tt.Image()
	b := img.Bounds()
	for dy := -36; dy <= 36; dy += 3 {
		for dx := -36; dx <= 36; dx += 3 {
			x, y := cx+dx, cy+dy
			if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
				continue
			}
			px := img.RGBAAt(x, y)
			if px.R >= minR && px.G < 90 && px.B < 130 && int(px.R) > int(px.G)*3 {
				return true
			}
		}
	}
	return false
}

func TestDoubleClickLikesVideoWithoutPausing(t *testing.T) {
	p := stub("推荐", 2)
	p.list[0].v = dy.Video{ID: "vid-1", Author: "作者", Likes: 10}
	ready(t, p.list[0])
	defer p.list[0].vp.Close()

	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 8)})
	var sent []string
	a.setLiked = func(id string, on bool) error {
		sent = append(sent, fmt.Sprintf("%s:%t", id, on))
		return nil
	}
	tt := newTester(a)
	tt.Frame()

	// Double-click the video picture.
	tt.ClickAt(600, 360)
	tt.Advance(100 * time.Millisecond)
	tt.ClickAt(600, 360)
	tt.Frame()

	s := p.list[0]
	if !s.v.Liked || s.v.Likes != 11 {
		t.Fatalf("after double-click: liked=%v likes=%d, want true/11", s.v.Liked, s.v.Likes)
	}
	if a.paused {
		t.Fatal("double-click paused playback")
	}
	if len(a.likeHearts) != 1 {
		t.Fatalf("expected 1 floating heart, got %d", len(a.likeHearts))
	}
	if !hasRedHeartPixel(tt, 600, 360, 160) {
		t.Fatal("expected visible red heart immediately around double-click point")
	}

	// At peak pop-in (~100ms), heart reaches full brightness and scale.
	tt.Advance(100 * time.Millisecond)
	if !hasRedHeartPixel(tt, 600, 360, 230) {
		t.Fatal("expected full-brightness red heart at peak pop-in")
	}

	// Waiting past the single-click delay must still keep playback unpaused.
	tt.Advance(pictureDoubleClickDelay)
	if a.paused {
		t.Fatal("pending single-click fired after double-click")
	}

	waitFor(t, a, tt, func() bool { return !s.liking })
	if len(sent) != 1 || sent[0] != "vid-1:true" {
		t.Fatalf("setLiked calls = %v, want [vid-1:true]", sent)
	}

	// Heart animation finishes and cleans itself up.
	tt.Advance(likeHeartDuration)
	tt.Frame()
	if len(a.likeHearts) != 0 {
		t.Fatalf("expected floating hearts cleared after animation, got %d", len(a.likeHearts))
	}
}

func TestDoubleClickDoesNotUnlikeAndSupportsRapidBurst(t *testing.T) {
	p := stub("推荐", 1)
	p.list[0].v = dy.Video{ID: "vid-2", Author: "作者", Likes: 20, Liked: true}
	ready(t, p.list[0])
	defer p.list[0].vp.Close()

	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 8)})
	calls := 0
	a.setLiked = func(id string, on bool) error {
		calls++
		return nil
	}
	tt := newTester(a)
	tt.Frame()

	// Double-click + 2 rapid burst follow-ups on an already-liked video.
	tt.ClickAt(560, 340)
	tt.Advance(90 * time.Millisecond)
	tt.ClickAt(565, 345)
	tt.Advance(110 * time.Millisecond)
	tt.ClickAt(620, 310)
	tt.Advance(110 * time.Millisecond)
	tt.ClickAt(540, 380)
	tt.Frame()

	s := p.list[0]
	if !s.v.Liked || s.v.Likes != 20 {
		t.Fatalf("already-liked video mutated: liked=%v likes=%d", s.v.Liked, s.v.Likes)
	}
	if calls != 0 {
		t.Fatalf("setLiked called %d times on already-liked video, want 0", calls)
	}
	if len(a.likeHearts) != 3 {
		t.Fatalf("expected 3 burst hearts, got %d", len(a.likeHearts))
	}

	tt.Advance(pictureLikeBurstWindow + pictureDoubleClickDelay)
	if a.paused {
		t.Fatal("rapid burst toggled pause")
	}
}

func TestDoubleClickKeepsPausedVideoPaused(t *testing.T) {
	p := stub("推荐", 1)
	p.list[0].v = dy.Video{ID: "vid-3", Author: "作者", Likes: 5}
	ready(t, p.list[0])
	defer p.list[0].vp.Close()

	a := withRoots(&app{pages: []*page{p}, paused: true, posted: make(chan func(), 8)})
	a.setLiked = func(string, bool) error { return nil }
	tt := newTester(a)
	tt.Frame()

	tt.ClickAt(600, 360)
	tt.Advance(100 * time.Millisecond)
	tt.ClickAt(615, 370) // slight drift within pictureDoubleClickSlop
	tt.Advance(pictureDoubleClickDelay + 50*time.Millisecond)

	if !p.list[0].v.Liked || p.list[0].v.Likes != 6 {
		t.Fatalf("paused video not liked on double-click: %+v", p.list[0].v)
	}
	if !a.paused {
		t.Fatal("double-click resumed a paused video")
	}
}

func TestDoubleClickSlowReleaseDoesNotFlashPause(t *testing.T) {
	p := stub("推荐", 1)
	p.list[0].v = dy.Video{ID: "vid-4", Author: "作者", Likes: 1}
	ready(t, p.list[0])
	defer p.list[0].vp.Close()

	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 8)})
	a.setLiked = func(string, bool) error { return nil }
	tt := newTester(a)
	tt.Frame()

	// Click 1 at t=0.
	tt.ClickAt(600, 360)
	// Click 2 starts 40ms before pictureDoubleClickDelay...
	tt.Advance(pictureDoubleClickDelay - 40*time.Millisecond)
	tt.Press(600, 360)
	// ...and is released 30ms after pictureDoubleClickDelay.
	tt.Advance(70 * time.Millisecond)
	if a.paused {
		t.Fatal("paused mid-press during second click of a double-click")
	}
	tt.Release(600, 360)
	tt.Frame()

	if !p.list[0].v.Liked {
		t.Fatal("slow-release double-click did not like")
	}
	if a.paused {
		t.Fatal("slow-release double-click toggled pause")
	}
}

func TestDoubleClickRelaxedIntervalLikesWithoutPausing(t *testing.T) {
	p := stub("推荐", 1)
	p.list[0].v = dy.Video{ID: "vid-relaxed", Author: "作者", Likes: 4}
	ready(t, p.list[0])
	defer p.list[0].vp.Close()

	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 8)})
	a.setLiked = func(string, bool) error { return nil }
	tt := newTester(a)
	tt.Frame()

	// Relaxed double-click (280ms between release and press) must neither pause
	// briefly at 250ms nor miss the like.
	tt.ClickAt(600, 360)
	tt.Advance(250 * time.Millisecond)
	if a.paused {
		t.Fatal("paused at 250ms during relaxed double-click")
	}
	tt.Advance(30 * time.Millisecond)
	tt.ClickAt(600, 360)
	tt.Frame()

	if !p.list[0].v.Liked || p.list[0].v.Likes != 5 {
		t.Fatalf("relaxed double-click did not like: liked=%v likes=%d", p.list[0].v.Liked, p.list[0].v.Likes)
	}
	if a.paused {
		t.Fatal("relaxed double-click paused playback")
	}
	if len(a.likeHearts) != 1 {
		t.Fatalf("expected 1 floating heart, got %d", len(a.likeHearts))
	}
	tt.Advance(pictureDoubleClickDelay + 50*time.Millisecond)
	if a.paused {
		t.Fatal("pending single-click fired after relaxed double-click")
	}
}

func TestSingleClickThenSlowSecondClickResumesPlayback(t *testing.T) {
	p := stub("推荐", 1)
	p.list[0].v = dy.Video{ID: "vid-5", Author: "作者", Likes: 3}
	ready(t, p.list[0])
	defer p.list[0].vp.Close()

	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 8)})
	a.setLiked = func(string, bool) error { return nil }
	tt := newTester(a)
	tt.Frame()

	// Single click pauses after pictureDoubleClickDelay.
	tt.ClickAt(600, 360)
	tt.Advance(pictureDoubleClickDelay)
	if !a.paused {
		t.Fatal("first single click did not pause")
	}

	// Clicking again 150ms later (total 400ms, still inside OS 500ms double-click
	// window) must resume playback instead of double-click liking.
	tt.Advance(150 * time.Millisecond)
	tt.ClickAt(600, 360)
	tt.Advance(pictureDoubleClickDelay)
	if a.paused {
		t.Fatal("second slow click did not resume playback")
	}
	if p.list[0].v.Liked {
		t.Fatal("slow click after pause unexpectedly liked video")
	}
}

func TestSpaceCancelsPendingSingleClick(t *testing.T) {
	p := stub("推荐", 1)
	p.list[0].v = dy.Video{ID: "vid-6", Author: "作者"}
	ready(t, p.list[0])
	defer p.list[0].vp.Close()

	a := withRoots(&app{pages: []*page{p}})
	tt := newTester(a)
	tt.Frame()

	// Mouse click followed by Space: Space cancels the pending mouse click so
	// only Space settles into a single pause (never pause-then-unpause).
	tt.ClickAt(600, 360)
	tt.Advance(100 * time.Millisecond)
	tt.Key(0, ui.KeySpace)
	tt.Advance(pictureDoubleClickDelay)
	if !a.paused {
		t.Fatal("Space did not pause after delay")
	}
	tt.Advance(pictureDoubleClickDelay + 50*time.Millisecond)
	if !a.paused {
		t.Fatal("stale pending single-click unpaused after Space")
	}

	// Reverse: Space followed by mouse click cancels pending Space so only the
	// click settles into a single resume.
	tt.Key(0, ui.KeySpace)
	tt.Advance(100 * time.Millisecond)
	tt.ClickAt(600, 360)
	tt.Advance(pictureDoubleClickDelay)
	if a.paused {
		t.Fatal("click did not resume after cancelling pending Space")
	}
	tt.Advance(pictureDoubleClickDelay + 50*time.Millisecond)
	if a.paused {
		t.Fatal("stale pending Space re-paused after click")
	}
}

func TestLiveRoomScreenClickDoesNotPauseAndWakesHUD(t *testing.T) {
	p := stub("直播", 1)
	p.list[0].v = dy.Video{ID: "live-1", Author: "主播", Live: &dy.Live{RoomID: "1", WebRID: "2"}}
	ready(t, p.list[0])
	defer p.list[0].vp.Close()

	a := withRoots(&app{pages: []*page{p}, autoHideHUD: true})
	calls := 0
	a.setLiked = func(string, bool) error {
		calls++
		return nil
	}
	tt := newTester(a)
	tt.Frame()

	// Let auto-hide HUD fade away while pointer rests on stage.
	tt.Move(600, 360)
	tt.Frame()
	tt.Advance(controlsHideAfter + 300*time.Millisecond)
	tt.Frame()
	if _, ok := tt.Access("暂停"); ok {
		t.Fatal("expected live HUD controls to hide after idle")
	}

	// Single click on live screen wakes HUD without pausing or liking.
	tt.ClickAt(600, 360)
	tt.Advance(pictureDoubleClickDelay + 50*time.Millisecond)
	tt.Frame()
	if a.paused {
		t.Fatal("live room single-click on screen should not pause playback")
	}
	if _, ok := tt.Access("暂停"); !ok {
		t.Fatalf("live room screen click did not wake HUD controls; texts=%q", tt.Texts())
	}
	if calls != 0 || len(a.likeHearts) != 0 {
		t.Fatalf("live room should not trigger like: calls=%d hearts=%d", calls, len(a.likeHearts))
	}

	// Double-click on live screen also does not pause or trigger short-video like.
	tt.ClickAt(600, 360)
	tt.Advance(90 * time.Millisecond)
	tt.ClickAt(600, 360)
	tt.Advance(pictureDoubleClickDelay + 50*time.Millisecond)
	if a.paused {
		t.Fatal("live room double-click on screen paused playback")
	}
	if calls != 0 || len(a.likeHearts) != 0 {
		t.Fatalf("live room double-click should not trigger like: calls=%d hearts=%d", calls, len(a.likeHearts))
	}

	// Bottom toolbar pause button still pauses; clicking live canvas while paused
	// must not unexpectedly resume; Space still toggles immediately.
	if err := tt.Click("暂停"); err != nil {
		t.Fatalf("click live toolbar pause button: %v", err)
	}
	tt.Frame()
	if !a.paused {
		t.Fatal("live toolbar pause button did not pause")
	}
	tt.ClickAt(600, 360)
	tt.Advance(pictureDoubleClickDelay + 50*time.Millisecond)
	if !a.paused {
		t.Fatal("clicking paused live screen unexpectedly resumed playback")
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if a.paused {
		t.Fatal("Space did not immediately resume live room")
	}
}

func TestDoubleClickLikesAlbumWithoutPausingSlideshow(t *testing.T) {
	a, tt, fm := newAlbumApp(t, albumVideo("alb-1", 3, "https://x.test/m.mp3"))
	a.setLiked = func(string, bool) error { return nil }
	s := a.cur().list[0]

	tt.ClickAt(450, 320)
	tt.Advance(90 * time.Millisecond)
	tt.ClickAt(450, 320)
	tt.Advance(pictureDoubleClickDelay + 50*time.Millisecond)

	if !s.v.Liked {
		t.Fatal("double-click on album did not like")
	}
	if a.paused || !fm.Playing() {
		t.Fatalf("double-click on album paused slideshow: paused=%v music=%v", a.paused, fm.Playing())
	}
}

func TestVideoSwitchCancelsPendingClickAndClearsHearts(t *testing.T) {
	p := stub("推荐", 2)
	p.list[0].v = dy.Video{ID: "v1", Author: "作者1"}
	p.list[1].v = dy.Video{ID: "v2", Author: "作者2"}
	ready(t, p.list[0])
	ready(t, p.list[1])
	defer p.list[0].vp.Close()
	defer p.list[1].vp.Close()

	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 8)})
	a.setLiked = func(string, bool) error { return nil }
	tt := newTester(a)
	tt.Frame()

	// Double-click spawns a heart, then switching videos clears it.
	tt.ClickAt(600, 360)
	tt.Advance(80 * time.Millisecond)
	tt.ClickAt(600, 360)
	tt.Frame()
	if len(a.likeHearts) != 1 {
		t.Fatalf("expected 1 heart before switch, got %d", len(a.likeHearts))
	}
	a.step(1)
	tt.Frame()
	if len(a.likeHearts) != 0 {
		t.Fatalf("expected hearts cleared after switching video, got %d", len(a.likeHearts))
	}

	// Single click on video 2, then switch back before deadline: must not pause video 1.
	tt.ClickAt(600, 360)
	tt.Advance(80 * time.Millisecond)
	a.stepVideo(p, -1, time.Now().Add(time.Second))
	tt.Advance(pictureDoubleClickDelay + 50*time.Millisecond)
	if p.idx != 0 {
		t.Fatalf("expected switched back to video 0, got %d", p.idx)
	}
	if a.paused {
		t.Fatal("pending single-click from previous video paused after switching")
	}

	// Single Space tap on video 1, then switch to video 2 before deadline: must not pause video 2.
	tt.Key(0, ui.KeySpace)
	tt.Advance(80 * time.Millisecond)
	a.stepVideo(p, 1, time.Now().Add(2*time.Second))
	tt.Advance(pictureDoubleClickDelay + 50*time.Millisecond)
	if p.idx != 1 {
		t.Fatalf("expected switched to video 1, got %d", p.idx)
	}
	if a.paused {
		t.Fatal("pending Space tap from previous video paused after switching")
	}
}

func TestDoubleClickWorksInClearAndTheaterModes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		clear   bool
		theater bool
	}{
		{"clear", true, false},
		{"theater", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := stub("推荐", 1)
			p.list[0].v = dy.Video{ID: "vid-" + tc.name, Author: "作者", Likes: 7}
			ready(t, p.list[0])
			defer p.list[0].vp.Close()

			a := withRoots(&app{pages: []*page{p}, clear: tc.clear, theater: tc.theater, posted: make(chan func(), 8)})
			a.setLiked = func(string, bool) error { return nil }
			tt := newTester(a)
			tt.Frame()

			tt.ClickAt(550, 350)
			tt.Advance(100 * time.Millisecond)
			tt.ClickAt(550, 350)
			tt.Advance(pictureDoubleClickDelay + 50*time.Millisecond)

			if !p.list[0].v.Liked || p.list[0].v.Likes != 8 || a.paused {
				t.Fatalf("%s: liked=%v likes=%d paused=%v", tc.name, p.list[0].v.Liked, p.list[0].v.Likes, a.paused)
			}
		})
	}
}
