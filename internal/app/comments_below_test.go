package app

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
	"douyin/internal/dy"
	"douyin/internal/hg"
)

// #207, #325, #299: 互动面板位置 = 下方 opens Douyin comments under the video,
// resizes and persists the divider height, and closing via the side rail's 评论
// button while comments are below does not panic (#299).
func TestDouyinCommentsBelowAndRailCloseNoPanic(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	p := stub("推荐", 1)
	p.list[0].v.ID = "vid-below-1"
	p.list[0].v.Comments = 2
	a := withRoots(&app{pages: []*page{p}})
	a.loadSettings(file)

	tt := newTester(a)
	tt.SetSize(1000, 760)
	tt.Frame()

	// Switch 互动面板位置 to 下方 in 设置 → 观影.
	a.openSettings(settingsWatch)
	tt.Frame()
	tvClickScrolled(t, a, tt, "下方")
	tt.Frame()
	if !a.commentsBelow {
		t.Fatal("clicking 下方 did not enable commentsBelow")
	}
	a.settingsOpen = false
	tt.Frame()

	// Open comments and verify they render below the stage.
	a.sheet = &sheet{
		total: 2,
		done:  true,
		items: []dy.Comment{
			{ID: "c1", Author: "甲", Text: "第一条评论"},
			{ID: "c2", Author: "乙", Text: "第二条评论"},
		},
	}
	tt.Frame()
	if !tt.HasText("第一条评论") {
		t.Fatalf("comments below not rendered: %q", tt.Texts())
	}
	divider, ok := tt.Access("互动面板分隔条")
	if !ok {
		t.Fatalf("horizontal resize divider missing when comments below: %q", tt.Texts())
	}
	// Drag divider upward to grow panel height, then verify persistence.
	cx, cy := divider.Bounds.X+divider.Bounds.W/2, divider.Bounds.Y+divider.Bounds.H/2
	tt.Press(cx, cy)
	tt.Move(cx, cy-60)
	tt.Release(cx, cy-60)
	tt.Frame()
	if a.commentsH <= 0 {
		t.Fatalf("commentsH not updated after dragging divider: %v", a.commentsH)
	}
	a.saveSettings()
	reloaded := &app{}
	reloaded.loadSettings(file)
	if !reloaded.commentsBelow || reloaded.commentsH != a.commentsH {
		t.Fatalf("reloaded below=%v h=%v, want true %v", reloaded.commentsBelow, reloaded.commentsH, a.commentsH)
	}

	// #299: closing via the side rail's 评论 button while comments are below must not panic.
	if err := tt.Click("评论"); err != nil {
		t.Fatalf("click 评论 on rail: %v", err)
	}
	tt.Frame()
	if a.sheet != nil {
		t.Fatal("clicking 评论 on rail did not close comments")
	}
}

// #207 & #325: B 站 VOD comments and Hongguo episodes also open below the video
// when 互动面板位置 = 下方, and Hongguo's keyboard episode picker advances by the
// wider below-panel column count.
func TestLongVideoPanelsBelowAndHGPickCols(t *testing.T) {
	t.Run("bilibili comments below", func(t *testing.T) {
		svc := &stubBiliService{}
		a, tt := newBiliPlayingApp(t, svc)
		a.commentsBelow = true
		tt.SetSize(1000, 760)
		tt.Frame()
		if _, ok := tt.Access("互动面板分隔条"); !ok {
			t.Fatalf("Bili below divider missing: %q", tt.Texts())
		}
	})

	t.Run("hongguo episodes below and dynamic pickCols", func(t *testing.T) {
		svc := &playerStubHGService{
			resolveFn: func(_ context.Context, epID string) (hg.Playback, error) {
				return hg.Playback{
					EpisodeID: epID, Duration: 90 * time.Second, ExpiresAt: time.Now().Add(10 * time.Minute),
					Streams: []hg.Stream{{Definition: "720p", Codec: "h264", URL: "https://cdn.example/" + epID + ".mp4", Height: 720}},
				}, nil
			},
		}
		a, tt, _, _ := newHGPlayerTestEnv(t, svc, 90*time.Second)
		a.commentsBelow = true
		a.switchMode(modeHongguo)
		tt.SetSize(1000, 760)
		tt.Frame()
		eps := make([]hg.Episode, 24)
		for i := range eps {
			eps[i] = hg.Episode{ID: fmt.Sprintf("ep-%d", i+1), Index: i + 1, Duration: 90 * time.Second}
		}
		a.hgOpenPlayer(hg.Series{ID: "ser-below", Title: "下方选集短剧"}, eps, 0)
		waitUntil(t, a, tt, "hg ready", func() bool {
			return a.hg.player != nil && a.hg.player.pl.vp != nil && !a.hg.player.loading
		})
		hp := a.hg.player
		hp.drawerOpen, hp.drawerInit = true, true
		tt.Frame()
		if _, ok := tt.Access("互动面板分隔条"); !ok {
			t.Fatalf("Hongguo below divider missing: %q", tt.Texts())
		}
		if hp.pickCols <= hgPickCols {
			t.Fatalf("expected wider episode grid below video: pickCols=%d <= %d", hp.pickCols, hgPickCols)
		}
		wantCols := hp.pickCols
		tt.Key(0, ui.KeyE)
		tt.Frame()
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if hp.pick != wantCols {
			t.Fatalf("KeyDown under wide below panel moved pick to %d, want %d", hp.pick, wantCols)
		}
	})

	t.Run("bilibili live chat below", func(t *testing.T) {
		room := bili.LiveRoom{RoomID: 888, UID: 77, UName: "UP", Title: "下方聊天室", AreaName: "科技", LiveStatus: 1}
		svc := &stubBiliService{
			liveRoomInfoFn: func(context.Context, int64) (bili.LiveRoom, error) {
				return room, nil
			},
			livePlayURLFn: func(context.Context, int64, int) (bili.LivePlayback, error) {
				return bili.LivePlayback{RoomID: 888, LiveStatus: 1, URLs: []string{"https://live.example/888.flv"}}, nil
			},
		}
		a, tt, _ := newBiliTestApp(t, svc)
		a.commentsBelow = true
		a.switchMode(modeBili)
		tt.SetSize(1000, 760)
		tt.Frame()
		a.biliOpenLive(room)
		waitUntil(t, a, tt, "bili live opened", func() bool {
			return a.bili != nil && a.bili.live != nil && a.bili.live.room.RoomID == 888
		})
		a.bili.live.drawerOpen, a.bili.live.drawerInit = true, true
		tt.Frame()
		if _, ok := tt.Access("互动面板分隔条"); !ok {
			t.Fatalf("Bili live below divider missing: %q", tt.Texts())
		}
	})
}
