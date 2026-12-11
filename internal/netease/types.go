package netease

import (
	"context"
	"net/http"
	"strings"
	"time"

	"douyin/internal/media"
)

// Quality selects the requested NetEase Cloud Music audio quality level.
type Quality string

const (
	QualityStandard Quality = "standard" // 标准 128k
	QualityHigher   Quality = "higher"   // 较高 192k
	QualityExHigh   Quality = "exhigh"   // 极高 320k
	QualityLossless Quality = "lossless" // 无损 FLAC
)

// AllQualities lists selectable qualities from lowest to highest.
var AllQualities = []Quality{
	QualityStandard,
	QualityHigher,
	QualityExHigh,
	QualityLossless,
}

func (q Quality) Label() string {
	switch q {
	case QualityHigher:
		return "较高"
	case QualityExHigh:
		return "极高"
	case QualityLossless:
		return "无损"
	default:
		return "标准"
	}
}

func (q Quality) Detail() string {
	switch q {
	case QualityHigher:
		return "较高 · 192 kbps"
	case QualityExHigh:
		return "极高 · 320 kbps"
	case QualityLossless:
		return "无损 · FLAC"
	default:
		return "标准 · 128 kbps"
	}
}

// ParseQuality normalizes a persisted quality string.
func ParseQuality(s string) Quality {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "higher":
		return QualityHigher
	case "exhigh":
		return QualityExHigh
	case "lossless", "hires":
		return QualityLossless
	default:
		return QualityStandard
	}
}

// Config configures the pure-Go NetEase Cloud Music client.
type Config struct {
	ProfileDir  string
	HTTPClient  *http.Client
	Direct      bool
	BaseURL     string // optional test override (default https://music.163.com)
	EAPIBaseURL string // optional test override (default https://interface3.music.163.com)
}

// Song represents a single NetEase Cloud Music track.
type Song struct {
	ID       int64         `json:"id"`
	Name     string        `json:"name"`
	Alias    string        `json:"alias,omitempty"`
	Artists  []string      `json:"artists,omitempty"`
	Album    string        `json:"album,omitempty"`
	AlbumID  int64         `json:"album_id,omitempty"`
	CoverURL string        `json:"cover_url,omitempty"`
	Duration time.Duration `json:"duration,omitempty"`
	Fee      int           `json:"fee,omitempty"` // 0: free, 1: VIP, 4: paid album, 8: low-bitrate free
	MV       int64         `json:"mv,omitempty"`
}

// ArtistText joins artist names for compact display.
func (s Song) ArtistText() string {
	if len(s.Artists) == 0 {
		return "未知歌手"
	}
	return strings.Join(s.Artists, " / ")
}

// IsVIP reports whether NetEase marks this song as VIP-gated (fee == 1).
func (s Song) IsVIP() bool {
	return s.Fee == 1
}

// Playlist represents a recommended, categorized, chart, or user playlist.
type Playlist struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	CoverURL     string   `json:"cover_url,omitempty"`
	Description  string   `json:"description,omitempty"`
	Creator      string   `json:"creator,omitempty"`
	CreatorID    int64    `json:"creator_id,omitempty"`
	PlayCount    int64    `json:"play_count,omitempty"`
	TrackCount   int      `json:"track_count,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	UpdateFreq   string   `json:"update_freq,omitempty"`
	Subscribed   bool     `json:"subscribed,omitempty"`
	SpecialType  int      `json:"special_type,omitempty"`
	Tracks       []Song   `json:"tracks,omitempty"`
	TrackIDs     []int64  `json:"track_ids,omitempty"`
	TrackPreview []string `json:"track_preview,omitempty"`
}

// SongURL holds the resolved audio stream URL and metadata for a track.
type SongURL struct {
	ID         int64         `json:"id"`
	URL        string        `json:"url"`
	Bitrate    int           `json:"bitrate"`
	Type       string        `json:"type"`
	Level      string        `json:"level"`
	Size       int64         `json:"size"`
	FreeTrial  bool          `json:"free_trial"`
	TrialStart time.Duration `json:"trial_start,omitempty"`
	TrialEnd   time.Duration `json:"trial_end,omitempty"`
	Duration   time.Duration `json:"duration,omitempty"`
}

// LyricLine is one timestamped lyric line with optional translation.
type LyricLine struct {
	Time  time.Duration
	Text  string
	Trans string
}

// HotWord is one trending search keyword.
type HotWord struct {
	Keyword  string `json:"keyword"`
	IconType int    `json:"icon_type,omitempty"`
}

// Account describes the logged-in NetEase Cloud Music user.
type Account struct {
	UserID    int64  `json:"user_id"`
	Nickname  string `json:"nickname"`
	AvatarURL string `json:"avatar_url"`
	Signature string `json:"signature,omitempty"`
	VIPType   int    `json:"vip_type,omitempty"`
}

// IsVIP reports whether the account holds an active NetEase VIP subscription.
func (a Account) IsVIP() bool {
	return a.VIPType > 0
}

// QRCode holds a newly generated NetEase login QR challenge.
type QRCode struct {
	Key string
	URL string
}

// QRStatus represents the polling state of a NetEase login QR code.
type QRStatus int

const (
	QRWaiting   QRStatus = 801
	QRScanned   QRStatus = 802
	QRConfirmed QRStatus = 803
	QRExpired   QRStatus = 800
)

// QRPollResult is returned by Service.QRPoll.
type QRPollResult struct {
	Status  QRStatus
	Message string
	Account Account
}

// PlaylistCategories are the browsable categories on the 歌单 page.
var PlaylistCategories = []string{
	"全部", "华语", "流行", "摇滚", "民谣", "电子", "轻音乐", "欧美", "日语", "说唱", "ACG", "治愈",
}

// Service is the NetEase Cloud Music backend contract consumed by internal/app.
type Service interface {
	LoggedIn() bool
	CurrentAccount() Account
	AccountInfo(ctx context.Context) (Account, bool, error)
	QRGenerate(ctx context.Context) (QRCode, error)
	QRPoll(ctx context.Context, key string) (QRPollResult, error)
	Logout(ctx context.Context) error

	PersonalizedPlaylists(ctx context.Context, limit int) ([]Playlist, error)
	PersonalizedNewSongs(ctx context.Context, limit int) ([]Song, error)
	TopPlaylists(ctx context.Context, category string, offset, limit int) ([]Playlist, bool, error)
	Toplists(ctx context.Context) ([]Playlist, error)
	PlaylistDetail(ctx context.Context, id int64) (Playlist, error)
	SongDetail(ctx context.Context, ids []int64) ([]Song, error)
	SongURL(ctx context.Context, id int64, level Quality) (SongURL, error)
	SongLyric(ctx context.Context, id int64) ([]LyricLine, error)

	SearchSongs(ctx context.Context, query string, offset, limit int) ([]Song, bool, error)
	SearchPlaylists(ctx context.Context, query string, offset, limit int) ([]Playlist, bool, error)
	HotSearch(ctx context.Context) ([]HotWord, error)
	SearchSuggest(ctx context.Context, query string) ([]string, error)

	UserPlaylists(ctx context.Context, uid int64) ([]Playlist, error)
	DailyRecommend(ctx context.Context) ([]Song, error)
	LikeList(ctx context.Context, uid int64) (map[int64]bool, error)
	LikeSong(ctx context.Context, id int64, like bool) error

	FetchImage(ctx context.Context, rawURL string) ([]byte, error)
	MediaOptions() media.StreamOptions
}
