package app

import (
	"context"
	"image/color"
	"testing"
	"time"

	"douyin/internal/dy"
	"douyin/internal/hg"
)

func isDarkCorner(px color.RGBA) bool {
	return px.R < 20 && px.G < 20 && px.B < 20
}

// #436: Theater/fullscreen mode in Light Theme must square all outer stage
// corners (radius = 0) instead of clipping rounded corners to expose white
// window background across Douyin, Hongguo, and Bilibili stages.
func TestWave11TheaterNoWhiteRoundedCorners(t *testing.T) {
	t.Run("douyin", func(t *testing.T) {
		p := stub("推荐", 1)
		p.list[0].v.Duration = 60 * time.Second
		a := withRoots(&app{pages: []*page{p}})
		a.theme = "light"
		tt := newTester(a)

		tt.Frame()
		nonTheater := tt.Image().RGBAAt(0, 0)
		if nonTheater.R < 200 || nonTheater.G < 200 || nonTheater.B < 200 {
			t.Fatalf("expected light theme background at (0,0) outside theater, got %+v", nonTheater)
		}

		a.theater = true
		tt.Frame()
		img := tt.Image()
		w, h := img.Rect.Dx(), img.Rect.Dy()
		corners := [][2]int{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}}
		for _, pt := range corners {
			px := img.RGBAAt(pt[0], pt[1])
			if !isDarkCorner(px) {
				t.Fatalf("douyin theater corner (%d,%d) exposed non-black pixel %+v", pt[0], pt[1], px)
			}
		}
	})

	t.Run("hongguo-drawer-open", func(t *testing.T) {
		svc := &playerStubHGService{
			resolveFn: func(_ context.Context, epID string) (hg.Playback, error) {
				return hg.Playback{
					EpisodeID: epID,
					Duration:  2 * time.Minute,
					Streams:   []hg.Stream{{Definition: "720p", Codec: "h264", URL: "https://cdn.example/" + epID + ".mp4"}},
				}, nil
			},
		}
		a, tt, _, _ := newHGPlayerTestEnv(t, svc, 2*time.Minute)
		a.theme = "light"
		a.switchMode(modeHongguo)
		a.hgOpenPlayer(hg.Series{ID: "s1", Title: "测试短剧", EpisodeCount: 1}, []hg.Episode{{ID: "ep1", Index: 1}}, 0)
		waitUntil(t, a, tt, "hg player", func() bool { return a.hg != nil && a.hg.player != nil && a.hg.player.pl.vp != nil })

		a.theater = true
		a.hg.player.drawerOpen = true
		tt.Frame()
		img := tt.Image()
		h := img.Rect.Dy()
		for _, pt := range [][2]int{{0, 0}, {0, h - 1}} {
			px := img.RGBAAt(pt[0], pt[1])
			if !isDarkCorner(px) {
				t.Fatalf("hongguo theater corner (%d,%d) with drawer open exposed non-black pixel %+v", pt[0], pt[1], px)
			}
		}
	})

	t.Run("bilibili-drawer-open", func(t *testing.T) {
		svc := &stubBiliService{}
		a, tt := newBiliPlayingApp(t, svc)
		a.theme = "light"
		waitUntil(t, a, tt, "bili stream", func() bool { return a.bili != nil && a.bili.player != nil && a.bili.player.pl.vp != nil })

		a.theater = true
		a.clear = true
		a.bili.player.drawerOpen = true
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		img := tt.Image()
		h := img.Rect.Dy()
		for _, pt := range [][2]int{{0, 0}, {0, h - 1}} {
			px := img.RGBAAt(pt[0], pt[1])
			if !isDarkCorner(px) {
				t.Fatalf("bilibili theater corner (%d,%d) with drawer open exposed non-black pixel %+v", pt[0], pt[1], px)
			}
		}
	})
}

// #426: Clear-screen mode on VOD renders a subtle pass-through bottom progress
// bar while full controls are faded out, cross-fades cleanly when controls
// reveal, and stays hidden for non-clear, live, album, or zero-duration videos.
func TestWave11ClearScreenMiniProgressBar(t *testing.T) {
	p := stub("推荐", 1)
	s := p.list[0]
	s.v.Duration = 60 * time.Second
	s.resume = 30 * time.Second
	ready(t, s)
	a := withRoots(&app{pages: []*page{p}, autoHideHUD: true})
	tt := newTester(a)

	settle := func(d time.Duration) {
		tt.Advance(d)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
	}

	// Non-clear mode with auto-hide HUD: hiding controls does NOT show the clear-screen mini progress bar.
	tt.Frame()
	bar, ok := tt.Find("进度")
	if !ok {
		t.Fatal("initial controls bar missing")
	}
	videoX, videoY := bar.X+bar.W/2, bar.Y-200
	tt.Move(videoX, videoY)
	settle(controlsHideAfter + 300*time.Millisecond)
	if _, ok := tt.Find("进度"); ok {
		t.Fatal("controls did not hide in non-clear auto-hide mode")
	}
	if _, ok := tt.Find("迷你进度条"); ok {
		t.Fatal("clear-screen mini progress bar should not show when a.clear is false")
	}

	// Enable clear-screen mode: with controls hidden, subtle 2.5 DIP mini progress bar renders at bottom edge.
	a.setClear(true)
	settle(300 * time.Millisecond)
	if _, ok := tt.Find("进度"); ok {
		t.Fatal("full controls should stay hidden in clear-screen idle")
	}
	mini, ok := tt.Find("迷你进度条")
	if !ok {
		t.Fatal("expected clear-screen mini progress bar when controls are faded")
	}
	if mini.H < 2 || mini.H > 3 {
		t.Fatalf("unexpected mini progress bar height: %v (want ~2.5)", mini.H)
	}

	img := tt.Image()
	scaleX := float32(img.Rect.Dx()) / 1100
	scaleY := float32(img.Rect.Dy()) / 760
	sampleY := min(img.Rect.Dy()-1, int((mini.Y+mini.H/2)*scaleY))
	leftPx := img.RGBAAt(int((mini.X+mini.W*0.25)*scaleX), sampleY)
	rightPx := img.RGBAAt(int((mini.X+mini.W*0.75)*scaleX), sampleY)
	if leftPx.R <= rightPx.R+40 {
		t.Fatalf("expected played fill to be brighter than unplayed track: left=%+v right=%+v", leftPx, rightPx)
	}

	// PassThrough check: clicking on the mini progress bar passes through to picture.
	if a.paused {
		t.Fatal("expected playing before click")
	}
	tt.ClickAt(mini.X+mini.W*0.5, mini.Y+mini.H*0.5)
	tt.Advance(pictureDoubleClickDelay + 20*time.Millisecond)
	tt.Frame()
	if !a.paused {
		t.Fatal("click on mini progress bar was intercepted instead of passing through to pause video")
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("进度"); !ok {
		t.Fatal("full controls should appear when paused")
	}
	if _, ok := tt.Find("迷你进度条"); ok {
		t.Fatal("mini progress bar should hide once full controls are visible")
	}

	// Negative cases in clear-screen with controls hidden: live, album, zero duration.
	a.paused = false
	tt.Move(10, 10)
	settle(300 * time.Millisecond)
	if _, ok := tt.Find("迷你进度条"); !ok {
		t.Fatal("mini progress bar did not return after unpausing")
	}

	s.v.Live = &dy.Live{RoomID: "live1", Viewers: "100"}
	tt.Frame()
	if _, ok := tt.Find("迷你进度条"); ok {
		t.Fatal("mini progress bar must not show for live videos")
	}
	s.v.Live = nil

	s.v.Album = &dy.PhotoAlbum{Photos: []dy.Photo{{URL: "https://example.com/1.jpg"}}}
	tt.Frame()
	if _, ok := tt.Find("迷你进度条"); ok {
		t.Fatal("mini progress bar must not show for album posts")
	}
	s.v.Album = nil

	s.v.Duration = 0
	tt.Frame()
	if _, ok := tt.Find("迷你进度条"); ok {
		t.Fatal("mini progress bar must not show when duration is 0")
	}
}
