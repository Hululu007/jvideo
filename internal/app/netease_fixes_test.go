package app

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
