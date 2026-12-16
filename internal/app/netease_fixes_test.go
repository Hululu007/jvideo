package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/media"
	"douyin/internal/netease"
)

type raceNeteaseService struct {
	stubNeteaseService
	mu              sync.Mutex
	playlistsByUID  map[int64][]netease.Playlist
	likesByUID      map[int64]map[int64]bool
	uid1Started     chan struct{}
	uid1Release     chan struct{}
	uid1StartedOnce sync.Once
	qrResult        netease.QRPollResult
}

func (s *raceNeteaseService) UserPlaylists(_ context.Context, uid int64) ([]netease.Playlist, error) {
	if uid == 1 {
		s.uid1StartedOnce.Do(func() {
			if s.uid1Started != nil {
				close(s.uid1Started)
			}
		})
		if s.uid1Release != nil {
			<-s.uid1Release
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]netease.Playlist(nil), s.playlistsByUID[uid]...), nil
}

func (s *raceNeteaseService) LikeList(_ context.Context, uid int64) (map[int64]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[int64]bool{}
	for k, v := range s.likesByUID[uid] {
		out[k] = v
	}
	return out, nil
}

func (s *raceNeteaseService) QRPoll(context.Context, string) (netease.QRPollResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.qrResult, nil
}

func (s *raceNeteaseService) SongURL(_ context.Context, id int64, _ netease.Quality) (netease.SongURL, error) {
	return netease.SongURL{ID: id, URL: "https://music.test/song.mp3"}, nil
}

type trackTestAudio struct {
	playing atomic.Bool
	plays   atomic.Int32
	closed  atomic.Bool
}

func (f *trackTestAudio) Play()                   { f.playing.Store(true); f.plays.Add(1) }
func (f *trackTestAudio) Pause()                  { f.playing.Store(false) }
func (f *trackTestAudio) Playing() bool           { return f.playing.Load() }
func (f *trackTestAudio) Position() time.Duration { return 0 }
func (f *trackTestAudio) Duration() time.Duration { return 3 * time.Minute }
func (f *trackTestAudio) Seek(time.Duration)      {}
func (f *trackTestAudio) SetMuted(bool)           {}
func (f *trackTestAudio) SetVolume(float64)       {}
func (f *trackTestAudio) SetLoudnessNorm(bool)    {}
func (f *trackTestAudio) SetLoop(bool)            {}
func (f *trackTestAudio) OnEnd(func())            {}
func (f *trackTestAudio) Ended() bool             { return false }
func (f *trackTestAudio) Err() error              { return nil }
func (f *trackTestAudio) Close()                  { f.closed.Store(true) }

func TestNeteaseSwitchAccountDropsStaleMineAndResetsLoading(t *testing.T) {
	svc := &raceNeteaseService{
		playlistsByUID: map[int64][]netease.Playlist{
			1: {{ID: 101, Name: "AccountA-Playlist"}},
			2: {{ID: 202, Name: "AccountB-Playlist"}},
		},
		likesByUID: map[int64]map[int64]bool{
			1: {111: true},
			2: {222: true},
		},
		uid1Started: make(chan struct{}),
		uid1Release: make(chan struct{}),
		qrResult: netease.QRPollResult{
			Status:  netease.QRConfirmed,
			Account: netease.Account{UserID: 2, Nickname: "UserB"},
		},
	}

	a := &app{
		mode:   modeNetease,
		posted: make(chan func(), 64),
	}
	n := newNeteaseApp(netease.Config{}, netease.QualityExHigh)
	n.svc = svc
	n.signedIn = true
	n.account = netease.Account{UserID: 1, Nickname: "UserA"}
	n.qrPollInterval = time.Millisecond
	a.netease = n

	// Account A starts fetching its playlists and blocks in flight.
	a.neteaseFetchMine(true)
	select {
	case <-svc.uid1Started:
	case <-time.After(2 * time.Second):
		t.Fatal("Account A fetch did not start")
	}

	// Logout while Account A fetch is still in flight; mineLoading must reset so next login can fetch.
	a.neteaseLogout()
	waitPostedUntil(t, a, func() bool { return !n.logoutBusy && !n.signedIn })
	if n.mineLoading {
		t.Fatal("logout left mineLoading=true")
	}

	// Account B logs in via QR poll; must immediately fetch Account B's playlists.
	n.loginOpen = true
	n.qrKey = "key-b"
	n.qrGen = 1
	a.neteasePollQR(context.Background(), 1, "key-b")
	waitPostedUntil(t, a, func() bool { return n.signedIn && n.account.UserID == 2 && n.mineLoaded })

	if len(n.minePlaylists) != 1 || n.minePlaylists[0].ID != 202 || !n.likedIDs[222] {
		t.Fatalf("Account B playlists/likes wrong: pls=%+v likes=%v", n.minePlaylists, n.likedIDs)
	}

	// Now release stale Account A request; it must NOT overwrite Account B's playlists or likes.
	close(svc.uid1Release)
	wait := time.After(150 * time.Millisecond)
	for {
		select {
		case fn := <-a.posted:
			fn()
		case <-wait:
			goto checked
		}
	}
checked:
	if len(n.minePlaylists) != 1 || n.minePlaylists[0].ID != 202 {
		t.Fatalf("stale Account A overwrote Account B playlists: %+v", n.minePlaylists)
	}
	if n.likedIDs[111] || !n.likedIDs[222] {
		t.Fatalf("stale Account A overwrote Account B likes: %v", n.likedIDs)
	}
}

func TestNeteaseRemoveCurrentTrackRespectsPausedState(t *testing.T) {
	for _, tc := range []struct {
		name      string
		paused    bool
		wantPlay  bool
		wantPlays int32
	}{
		{name: "paused_stays_paused", paused: true, wantPlay: false, wantPlays: 0},
		{name: "playing_keeps_playing", paused: false, wantPlay: true, wantPlays: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &raceNeteaseService{}
			var created []*trackTestAudio
			var mu sync.Mutex

			a := &app{
				mode:   modeNetease,
				posted: make(chan func(), 64),
				openNeteaseTrack: func(context.Context, string, media.StreamOptions) (neteaseAudioPlayer, error) {
					fa := &trackTestAudio{}
					mu.Lock()
					created = append(created, fa)
					mu.Unlock()
					return fa, nil
				},
			}
			n := newNeteaseApp(netease.Config{}, netease.QualityExHigh)
			n.svc = svc
			a.netease = n

			songs := []netease.Song{
				{ID: 1, Name: "Song1"},
				{ID: 2, Name: "Song2"},
			}
			initialAudio := &trackTestAudio{}
			initialAudio.playing.Store(!tc.paused)
			n.player.queue = songs
			n.player.queueIdx = 0
			n.player.current = &songs[0]
			n.player.audio = initialAudio
			n.player.paused = tc.paused

			a.neteaseRemoveFromQueue(0)
			waitPostedUntil(t, a, func() bool { return !n.player.loading && n.player.audio != nil && n.player.audio != initialAudio })

			if n.player.current == nil || n.player.current.ID != 2 {
				t.Fatalf("expected next track Song2, got %+v", n.player.current)
			}
			if n.player.paused != !tc.wantPlay {
				t.Fatalf("paused=%v, want %v", n.player.paused, !tc.wantPlay)
			}
			mu.Lock()
			nextAudio := created[len(created)-1]
			mu.Unlock()
			if nextAudio.plays.Load() != tc.wantPlays {
				t.Fatalf("nextAudio.plays=%d, want %d", nextAudio.plays.Load(), tc.wantPlays)
			}
		})
	}
}

type polishNeteaseService struct {
	*stubNeteaseService
	songDetailFn func(ctx context.Context, ids []int64) ([]netease.Song, error)
	songURLFn    func(ctx context.Context, id int64, level netease.Quality) (netease.SongURL, error)
}

func (s *polishNeteaseService) SongDetail(ctx context.Context, ids []int64) ([]netease.Song, error) {
	if s.songDetailFn != nil {
		return s.songDetailFn(ctx, ids)
	}
	return s.stubNeteaseService.SongDetail(ctx, ids)
}

func (s *polishNeteaseService) SongURL(ctx context.Context, id int64, level netease.Quality) (netease.SongURL, error) {
	if s.songURLFn != nil {
		return s.songURLFn(ctx, id, level)
	}
	return s.stubNeteaseService.SongURL(ctx, id, level)
}

func TestNeteaseLargePlaylistPaginationAndRealTrackCount(t *testing.T) {
	const total = 250
	initial := make([]netease.Song, 200)
	allIDs := make([]int64, total)
	for i := range total {
		id := int64(i + 1)
		allIDs[i] = id
		if i < 200 {
			initial[i] = netease.Song{ID: id, Name: fmt.Sprintf("曲目 %d", id), Artists: []string{"歌手"}, Duration: 3 * time.Minute}
		}
	}
	pl := netease.Playlist{
		ID:         7701,
		Name:       "我喜欢的音乐",
		Creator:    "云村听友",
		TrackCount: total,
		Tracks:     initial,
		TrackIDs:   allIDs,
	}

	var failOnce atomic.Bool
	failOnce.Store(true)
	var detailCalls atomic.Int32
	base := defaultStubNetease()
	base.detail[pl.ID] = pl
	svc := &polishNeteaseService{
		stubNeteaseService: base,
		songDetailFn: func(_ context.Context, ids []int64) ([]netease.Song, error) {
			detailCalls.Add(1)
			if failOnce.Swap(false) {
				return nil, errors.New("temporary timeout")
			}
			out := make([]netease.Song, 0, len(ids))
			for _, id := range ids {
				out = append(out, netease.Song{ID: id, Name: fmt.Sprintf("曲目 %d", id), Artists: []string{"歌手"}, Duration: 3 * time.Minute})
			}
			return out, nil
		},
	}

	a := withRoots(&app{
		pages:  []*page{stub("推荐", 1)},
		posted: make(chan func(), 128),
		volume: 0.8,
		newNeteaseService: func(netease.Config) netease.Service {
			return svc
		},
	})
	tt := newTester(a)
	a.switchMode(modeNetease)
	a.neteaseOpenPlaylist(pl)
	tt.Frame()

	waitUntil(t, a, tt, "large playlist initial load", func() bool {
		return a.netease.top() != nil && a.netease.top().loaded
	})
	top := a.netease.top()
	if top.totalTrackCount() != total {
		t.Fatalf("totalTrackCount = %d, want %d", top.totalTrackCount(), total)
	}
	if top.remainingTrackCount() != 50 {
		t.Fatalf("remainingTrackCount = %d, want 50", top.remainingTrackCount())
	}
	tt.Frame()
	if !tt.HasText("250 首歌曲") {
		t.Fatalf("header must show real TrackCount 250 首歌曲, got texts: %q", tt.Texts())
	}

	// First load-more fails transiently; pendingOffset must not advance so retry works.
	a.neteaseLoadMorePlaylistTracks(top)
	waitUntil(t, a, tt, "load more error recorded", func() bool {
		return !top.moreLoading && top.moreErr != ""
	})
	if top.remainingTrackCount() != 50 || len(top.playlist.Tracks) != 200 {
		t.Fatalf("failed batch advanced state: tracks=%d remaining=%d", len(top.playlist.Tracks), top.remainingTrackCount())
	}

	// Retry succeeds and loads remaining 50 tracks (201..250).
	a.neteaseLoadMorePlaylistTracks(top)
	waitUntil(t, a, tt, "load more succeeded", func() bool {
		return !top.moreLoading && top.remainingTrackCount() == 0
	})
	if len(top.playlist.Tracks) != total || top.playlist.Tracks[249].ID != 250 {
		t.Fatalf("after load more: len=%d last=%+v", len(top.playlist.Tracks), top.playlist.Tracks[len(top.playlist.Tracks)-1])
	}
	if detailCalls.Load() != 2 {
		t.Fatalf("detailCalls = %d, want 2", detailCalls.Load())
	}
}

func TestNeteaseLyricsHeaderWindowsInsetAndNarrowBarLayout(t *testing.T) {
	// Windows non-split: must clear native caption buttons (138 DIPs + 20 margin).
	if got := neteaseLyricsHeaderRightPad(false, 138); got != 158 {
		t.Fatalf("windows lyrics header right pad = %v, want 158", got)
	}
	// Horizontal split: side pane owns top-right corner, main pane only needs base 20px margin.
	if got := neteaseLyricsHeaderRightPad(true, 138); got != 20 {
		t.Fatalf("horiz split lyrics header right pad = %v, want 20", got)
	}
	// macOS: titleBarRight is 0.
	if got := neteaseLyricsHeaderRightPad(false, 0); got != 20 {
		t.Fatalf("macOS lyrics header right pad = %v, want 20", got)
	}

	// Player bar layout must always reserve enough room for transport + progress bar across widths.
	for _, w := range []float32{1280, 960, 820, 640, 560, 480} {
		lay := neteasePlayerBarLayout(w)
		used := lay.padX*2 + lay.gap*2 + lay.leftW + lay.rightW
		center := w - used
		if center < 200 {
			t.Fatalf("width=%v left insufficient center room: center=%v (lay=%+v)", w, center, lay)
		}
	}

	// Narrow window full UI render (player bar + lyrics overlay) succeeds without clipping panic.
	svc := defaultStubNetease()
	a, _, _ := newNeteaseTestApp(t, svc)
	tt := ui.NewTester(a.view, 560, 720)
	a.switchMode(modeNetease)
	a.neteasePlayQueue(svc.newSongs, 0)
	waitUntil(t, a, tt, "track playing in narrow window", func() bool {
		return a.neteasePlaying() && len(a.netease.player.lyrics) == 2
	})
	a.netease.lyricsOpen = true
	tt.Frame()
	if !tt.HasText("故事的小黄花") || !tt.HasText("译") {
		t.Fatalf("narrow lyrics overlay missing expected text: %q", tt.Texts())
	}
}

func TestNeteaseSuspendClearsImageCache(t *testing.T) {
	svc := defaultStubNetease()
	a, tt, _ := newNeteaseTestApp(t, svc)
	a.switchMode(modeNetease)
	tt.Frame()

	// Seed NetEase cover bitmap cache and verify neteaseSuspend clears it.
	genBefore := a.netease.img.gen
	a.netease.img.m["cover:1"] = &picture{bytes: 4096}
	a.netease.img.bytes = 4096
	if len(a.netease.img.m) != 1 {
		t.Fatalf("expected seeded image cache")
	}
	a.switchMode(modeDouyin)
	if len(a.netease.img.m) != 0 || a.netease.img.bytes != 0 || a.netease.img.gen <= genBefore {
		t.Fatalf("neteaseSuspend did not clear image cache: len=%d bytes=%d gen=%d->%d", len(a.netease.img.m), a.netease.img.bytes, genBefore, a.netease.img.gen)
	}
}

func TestNeteaseGlobalPlayFromOtherModeConsistentWithPauseControls(t *testing.T) {
	svc := defaultStubNetease()
	a, tt, opened := newNeteaseTestApp(t, svc)
	a.switchMode(modeNetease)
	a.neteasePlayQueue(svc.newSongs, 0)
	waitUntil(t, a, tt, "track playing", a.neteasePlaying)

	// Switch to Fanqie Novel mode (no video playing); NetEase pauses.
	a.switchMode(modeFanqie)
	if a.neteasePlaying() {
		t.Fatal("expected NetEase paused after switching to Fanqie")
	}

	// Pressing global play/pause while in another mode wakes NetEase audio;
	// neteasePlaying() and playToggle() must agree so boss key / lock screen can pause it.
	a.globalPlayPause()
	if !a.neteasePlaying() {
		t.Fatal("expected neteasePlaying()==true after globalPlayPause woke music in another mode")
	}
	if a.playToggle() == nil {
		t.Fatal("expected playToggle() non-nil so boss key / screen lock / stealth can pause music")
	}
	a.pauseOnScreenLock()
	if a.neteasePlaying() || (*opened)[0].Playing() {
		t.Fatal("pauseOnScreenLock failed to pause NetEase audio woken from another mode")
	}

	// After tray hibernation releases p.audio, globalPlayPause in another mode must reload cleanly
	// instead of closing the newly opened audio and stranding p.loading=true.
	a.neteaseHibernate()
	a.inTray = false
	a.trayHibernated = false
	a.globalPlayPause()
	waitUntil(t, a, tt, "reloaded after hibernate via global play", func() bool {
		return a.netease.player.audio != nil && !a.netease.player.loading && a.neteasePlaying()
	})
	if len(*opened) != 2 {
		t.Fatalf("expected second audio opened after hibernate, got %d", len(*opened))
	}
	a.fqClose()
}

func TestNeteaseVIPFailureAutoSkipsWithStreakCap(t *testing.T) {
	t.Run("skips_unplayable_to_playable", func(t *testing.T) {
		base := defaultStubNetease()
		svc := &polishNeteaseService{
			stubNeteaseService: base,
			songURLFn: func(_ context.Context, id int64, _ netease.Quality) (netease.SongURL, error) {
				if id == 1 || id == 2 {
					return netease.SongURL{}, errors.New("该歌曲暂无可用音源（可能需要网易云会员或版权受限）")
				}
				return netease.SongURL{ID: id, URL: "https://cdn.example/ok.mp3", Duration: 3 * time.Minute}, nil
			},
		}
		a := withRoots(&app{
			pages:             []*page{stub("推荐", 1)},
			posted:            make(chan func(), 128),
			volume:            0.8,
			newNeteaseService: func(netease.Config) netease.Service { return svc },
			openNeteaseTrack: func(context.Context, string, media.StreamOptions) (neteaseAudioPlayer, error) {
				return &fakeNeteaseAudio{dur: 3 * time.Minute}, nil
			},
		})
		tt := newTester(a)
		a.switchMode(modeNetease)
		queue := []netease.Song{
			{ID: 1, Name: "VIP曲1", Fee: 1},
			{ID: 2, Name: "VIP曲2", Fee: 1},
			{ID: 3, Name: "可播曲3"},
		}
		a.neteasePlayQueue(queue, 0)
		waitUntil(t, a, tt, "auto-skipped to playable track 3", func() bool {
			return a.netease.player.current != nil && a.netease.player.current.ID == 3 && a.neteasePlaying()
		})
		if a.netease.player.skipStreak != 0 {
			t.Fatalf("skipStreak = %d after success, want 0", a.netease.player.skipStreak)
		}
	})

	t.Run("caps_consecutive_skips_no_loop", func(t *testing.T) {
		var attempts atomic.Int32
		base := defaultStubNetease()
		svc := &polishNeteaseService{
			stubNeteaseService: base,
			songURLFn: func(_ context.Context, _ int64, _ netease.Quality) (netease.SongURL, error) {
				attempts.Add(1)
				return netease.SongURL{}, errors.New("无版权")
			},
		}
		a := withRoots(&app{
			pages:             []*page{stub("推荐", 1)},
			posted:            make(chan func(), 128),
			volume:            0.8,
			newNeteaseService: func(netease.Config) netease.Service { return svc },
		})
		a.switchMode(modeNetease)
		queue := make([]netease.Song, 8)
		for i := range queue {
			queue[i] = netease.Song{ID: int64(i + 1), Name: fmt.Sprintf("无版权%d", i+1)}
		}
		a.neteasePlayQueue(queue, 0)
		waitPostedUntil(t, a, func() bool {
			return !a.netease.player.loading && a.netease.player.skipStreak == 0 && attempts.Load() == int32(neteaseMaxAutoSkip+1)
		})
		if !strings.Contains(a.toast, fmt.Sprintf("连续 %d 首歌曲无法播放", neteaseMaxAutoSkip+1)) {
			t.Fatalf("unexpected stop toast: %q", a.toast)
		}
	})

	t.Run("single_loop_does_not_skip", func(t *testing.T) {
		var attempts atomic.Int32
		base := defaultStubNetease()
		svc := &polishNeteaseService{
			stubNeteaseService: base,
			songURLFn: func(_ context.Context, _ int64, _ netease.Quality) (netease.SongURL, error) {
				attempts.Add(1)
				return netease.SongURL{}, errors.New("无版权")
			},
		}
		a := withRoots(&app{
			pages:             []*page{stub("推荐", 1)},
			posted:            make(chan func(), 128),
			volume:            0.8,
			newNeteaseService: func(netease.Config) netease.Service { return svc },
		})
		a.switchMode(modeNetease)
		a.neteaseSetPlayMode(neteaseModeSingleLoop)
		a.neteasePlayQueue([]netease.Song{{ID: 1, Name: "A"}, {ID: 2, Name: "B"}}, 0)
		waitPostedUntil(t, a, func() bool {
			return !a.netease.player.loading && a.netease.player.err != ""
		})
		if attempts.Load() != 1 || a.netease.player.queueIdx != 0 {
			t.Fatalf("single loop skipped unexpectedly: attempts=%d idx=%d", attempts.Load(), a.netease.player.queueIdx)
		}
	})

	t.Run("paused_while_loading_does_not_auto_skip", func(t *testing.T) {
		var attempts atomic.Int32
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		base := defaultStubNetease()
		svc := &polishNeteaseService{
			stubNeteaseService: base,
			songURLFn: func(_ context.Context, _ int64, _ netease.Quality) (netease.SongURL, error) {
				if attempts.Add(1) == 1 {
					started <- struct{}{}
					<-release
				}
				return netease.SongURL{}, errors.New("无版权")
			},
		}
		a := withRoots(&app{
			pages:             []*page{stub("推荐", 1)},
			posted:            make(chan func(), 128),
			volume:            0.8,
			newNeteaseService: func(netease.Config) netease.Service { return svc },
		})
		a.switchMode(modeNetease)
		a.neteasePlayQueue([]netease.Song{{ID: 1, Name: "A"}, {ID: 2, Name: "B"}}, 0)
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("SongURL did not start")
		}
		// User pauses while track 1 is still loading.
		a.neteaseTogglePlay()
		close(release)
		waitPostedUntil(t, a, func() bool {
			return !a.netease.player.loading && a.netease.player.err != ""
		})
		if attempts.Load() != 1 || a.netease.player.queueIdx != 0 || a.neteasePlaying() {
			t.Fatalf("paused load failure auto-skipped unexpectedly: attempts=%d idx=%d playing=%v",
				attempts.Load(), a.netease.player.queueIdx, a.neteasePlaying())
		}
	})
}

func TestNeteaseShortcutsBlockVideoOnlyActionsAndBoost(t *testing.T) {
	svc := defaultStubNetease()
	a, tt, opened := newNeteaseTestApp(t, svc)
	a.switchMode(modeNetease)
	a.neteasePlayQueue(svc.newSongs, 0)
	waitUntil(t, a, tt, "track playing", a.neteasePlaying)
	tt.Frame()

	// Video-only keys must be ignored in NetEase mode: J (clear), Y (theater), V (portrait),
	// [ / ] / \ (playback speed).
	for _, k := range []ui.Key{ui.KeyJ, ui.KeyY, ui.KeyV, ui.KeyBracketLeft, ui.KeyBracketRight, ui.KeyBackslash} {
		tt.Key(0, k)
		tt.Frame()
	}
	if a.clear || a.theater || a.portrait {
		t.Fatalf("video-only toggles fired in NetEase mode: clear=%v theater=%v portrait=%v", a.clear, a.theater, a.portrait)
	}
	if a.playSpeed() != 1 {
		t.Fatalf("speed changed in NetEase mode: %v", a.playSpeed())
	}
	if a.indicator.label == "倍速" {
		t.Fatalf("bogus speed indicator shown in NetEase mode: %+v", a.indicator)
	}

	// Holding Right arrow must seek forward immediately without entering 2x boost playback.
	beforePos := (*opened)[0].Position()
	tt.KeyDown(ui.KeyRight)
	tt.Frame()
	tt.Advance(boostHoldDelay + 100*time.Millisecond)
	tt.Frame()
	if a.fwd.held || a.fwd.boosted {
		t.Fatalf("Right arrow entered boost mode in NetEase: held=%v boosted=%v", a.fwd.held, a.fwd.boosted)
	}
	if got := (*opened)[0].Position(); got != beforePos+5*time.Second {
		t.Fatalf("Right arrow position = %v, want %v", got, beforePos+5*time.Second)
	}
	tt.KeyUp(ui.KeyRight)
	tt.Frame()

	// Volume shortcuts (Shift+= / Shift+-) still work in NetEase mode.
	volBefore := a.loudness()
	tt.Key(ui.Shift, ui.KeyMinus)
	tt.Frame()
	if a.loudness() >= volBefore {
		t.Fatalf("Shift+- did not lower volume in NetEase mode: before=%v after=%v", volBefore, a.loudness())
	}

	// Space still toggles play/pause.
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if a.neteasePlaying() {
		t.Fatal("Space did not pause NetEase playback")
	}
}
