package fq

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/beilunyang/openhongguo/sdk"
	"github.com/beilunyang/openhongguo/sdk/model"
)

const (
	// DefaultNativeToneID is Fanqie's flagship AI multi-character emotional voice ("多角色 · 升级版").
	DefaultNativeToneID = "80"

	appToneInfoPath  = "/reading/bookapi/audio/toneinfo/"
	appAudioPlayPath = "/reading/reader/audio/playinfo/"
)

// NativeTone describes one official Fanqie AI read-aloud voice ("tone_id").
type NativeTone struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Badge       string `json:"badge,omitempty"`
	MultiRole   bool   `json:"is_multi_tone,omitempty"`
	Gender      int    `json:"tone_gender,omitempty"`
}

// DisplayName formats the human-readable voice title, prepending the multi-role
// badge when applicable (e.g. "多角色 · 升级版").
func (t NativeTone) DisplayName() string {
	title := strings.TrimSpace(t.Title)
	badge := strings.TrimSpace(t.Badge)
	if badge == "" && t.MultiRole {
		badge = "多角色"
	}
	if title == "" {
		if badge != "" {
			return badge
		}
		return "音色 #" + strings.TrimSpace(t.ID)
	}
	if badge != "" && !strings.Contains(title, badge) {
		return badge + " · " + title
	}
	return title
}

// FullLabel appends the short style/emotion descriptor in parentheses when present.
func (t NativeTone) FullLabel() string {
	name := t.DisplayName()
	desc := strings.TrimSpace(t.Description)
	if desc == "" {
		return name
	}
	return name + "（" + desc + "）"
}

var defaultNativeTones = []NativeTone{
	{ID: "80", Title: "升级版", Description: "自然流畅", Badge: "多角色", MultiRole: true},
	{ID: "51", Title: "经典版", Description: "很多人听", Badge: "多角色", MultiRole: true},
	{ID: "74", Title: "成熟大叔音升级版", Description: "超自然", Gender: 1},
	{ID: "64", Title: "成熟大叔音", Description: "经典", Gender: 1},
	{ID: "1", Title: "甜美少女音", Description: "感染力", Gender: 2},
	{ID: "100", Title: "俏皮御姐音", Description: "灵慧之声", Gender: 2},
	{ID: "5", Title: "开朗青年音", Description: "轻快", Gender: 1},
	{ID: "2", Title: "清亮青叔音", Description: "活力", Gender: 1},
	{ID: "6", Title: "温柔淑女音", Description: "温暖", Gender: 2},
	{ID: "29", Title: "儒雅大叔音", Description: "自然", Gender: 1},
}

// DefaultNativeTones returns a copy of the built-in official Fanqie AI voice list.
func DefaultNativeTones() []NativeTone {
	out := make([]NativeTone, len(defaultNativeTones))
	copy(out, defaultNativeTones)
	return out
}

// NormalizeNativeToneID trims toneID and defaults empty values to DefaultNativeToneID ("80").
func NormalizeNativeToneID(toneID string) string {
	t := strings.TrimSpace(toneID)
	if t == "" {
		return DefaultNativeToneID
	}
	return t
}

// ChapterAudioStream holds a resolved Fanqie chapter audio stream and its
// derived 16-byte CENC AES-128-CTR decryption key (when encrypted).
type ChapterAudioStream struct {
	BookID      string
	ItemID      string
	ToneID      string
	MainURL     string
	BackupURL   string
	DecryptKey  []byte
	Duration    time.Duration
	QualityKbps int
}

func (c *appClient) getWithDeviceRetry(ctx context.Context, path string, extraPairs [][2]string) (json.RawMessage, error) {
	raw, err := c.get(ctx, path, extraPairs)
	if errors.Is(err, errEmptyResponse) || isAppDeviceRejected(err) {
		c.resetDevice()
		raw, err = c.get(ctx, path, extraPairs)
	}
	return raw, err
}

// BookTones queries Fanqie's official AI read-aloud tone catalog for bookID.
// When the server omits tts_tones, DefaultNativeTones is returned.
func (s *Service) BookTones(ctx context.Context, bookID string) ([]NativeTone, error) {
	bookID = strings.TrimSpace(bookID)
	if bookID == "" {
		return nil, fmt.Errorf("fq: book_id is empty")
	}
	if s == nil || s.app == nil {
		return nil, fmt.Errorf("fq: app channel is disabled")
	}
	raw, err := s.app.getWithDeviceRetry(ctx, appToneInfoPath, [][2]string{
		{"book_id", bookID},
		{"is_exempt", "false"},
		{"is_local_book", "false"},
	})
	if err != nil {
		return nil, err
	}
	tones, err := parseNativeTones(raw)
	if err != nil {
		return nil, err
	}
	if len(tones) == 0 {
		return DefaultNativeTones(), nil
	}
	return tones, nil
}

func parseNativeTones(raw json.RawMessage) ([]NativeTone, error) {
	var payload struct {
		TTSTones []struct {
			ID          flexString `json:"id"`
			Title       string     `json:"title"`
			Description string     `json:"description"`
			Badge       string     `json:"badge"`
			MultiRole   flexBool   `json:"is_multi_tone"`
			Gender      flexInt    `json:"tone_gender"`
		} `json:"tts_tones"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("fq: parse audio toneinfo: %w", err)
	}
	seen := make(map[string]bool, len(payload.TTSTones))
	out := make([]NativeTone, 0, len(payload.TTSTones))
	for _, item := range payload.TTSTones {
		id := strings.TrimSpace(item.ID.String())
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, NativeTone{
			ID:          id,
			Title:       strings.TrimSpace(item.Title),
			Description: strings.TrimSpace(item.Description),
			Badge:       strings.TrimSpace(item.Badge),
			MultiRole:   item.MultiRole.Bool(),
			Gender:      item.Gender.Int(),
		})
	}
	return out, nil
}

// ChapterAudio resolves the official Fanqie chapter audio stream for (bookID, itemID, toneID),
// deriving the 16-byte CENC AES-128-CTR decryption key from spade_a when encrypted.
func (s *Service) ChapterAudio(ctx context.Context, bookID, itemID, toneID string) (*ChapterAudioStream, error) {
	bookID = strings.TrimSpace(bookID)
	itemID = strings.TrimSpace(itemID)
	toneID = NormalizeNativeToneID(toneID)
	if bookID == "" || itemID == "" {
		return nil, fmt.Errorf("fq: book_id and item_id are required")
	}
	if s == nil || s.app == nil {
		return nil, fmt.Errorf("fq: app channel is disabled")
	}
	raw, err := s.app.getWithDeviceRetry(ctx, appAudioPlayPath, [][2]string{
		{"book_id", bookID},
		{"item_ids", itemID},
		{"tone_id", toneID},
		{"req_type", "0"},
		{"is_local_book", "false"},
	})
	if err != nil {
		return nil, err
	}
	stream, err := parseChapterAudioPlayinfo(raw, bookID, itemID, toneID)
	if err != nil {
		return nil, err
	}
	return stream, nil
}

type rawAudioPlayRow struct {
	ItemID        flexString `json:"item_id"`
	Code          *int64     `json:"code,omitempty"`
	Success       *bool      `json:"success,omitempty"`
	Message       string     `json:"message,omitempty"`
	MainURL       string     `json:"main_url"`
	BackupURL     string     `json:"backup_url"`
	IsEncrypt     flexBool   `json:"is_encrypt"`
	EncryptionKey string     `json:"encryption_key"`
	Quality       flexInt    `json:"quality"`
	VideoModel    string     `json:"video_model"`
}

type rawAudioModelStream struct {
	MainURL     string `json:"main_url"`
	BackupURL   string `json:"backup_url"`
	BackupURL1  string `json:"backup_url_1"`
	Bitrate     int64  `json:"bitrate"`
	SpadeA      string `json:"spade_a"`
	EncryptInfo struct {
		Encrypt bool   `json:"encrypt"`
		SpadeA  string `json:"spade_a"`
		Method  string `json:"encryption_method"`
	} `json:"encrypt_info"`
}

func parseChapterAudioPlayinfo(raw json.RawMessage, bookID, itemID, toneID string) (*ChapterAudioStream, error) {
	var rows []rawAudioPlayRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("fq: parse audio playinfo: %w", err)
	}
	for _, row := range rows {
		if rid := strings.TrimSpace(row.ItemID.String()); rid != "" && rid != itemID {
			continue
		}
		if (row.Code != nil && *row.Code != 0 && *row.Code != 200) || (row.Success != nil && !*row.Success) {
			msg := strings.TrimSpace(row.Message)
			if msg == "" {
				msg = "audio stream unavailable"
			}
			return nil, fmt.Errorf("fq: %s", msg)
		}

		var (
			dur        time.Duration
			modelCands []audioCandidate
		)
		if vmStr := strings.TrimSpace(row.VideoModel); vmStr != "" {
			var vm struct {
				Status        int             `json:"status"`
				Message       string          `json:"message"`
				MediaType     string          `json:"media_type"`
				VideoDuration float64         `json:"video_duration"`
				VideoList     json.RawMessage `json:"video_list"`
			}
			if err := json.Unmarshal([]byte(vmStr), &vm); err != nil {
				return nil, fmt.Errorf("fq: invalid audio video_model: %w", err)
			}
			if vm.MediaType != "" && !strings.EqualFold(vm.MediaType, "audio") {
				continue
			}
			if vm.Status != 0 && vm.Status != 10 {
				msg := strings.TrimSpace(vm.Message)
				if msg == "" {
					msg = fmt.Sprintf("audio status %d", vm.Status)
				}
				return nil, fmt.Errorf("fq: %s", msg)
			}
			if vm.VideoDuration > 0 {
				dur = time.Duration(vm.VideoDuration * float64(time.Second))
			}
			modelCands = parseModelAudioCandidates(vm.VideoList)
		}

		mainURL := decodeAudioHTTPURL(row.MainURL)
		backupURL := decodeAudioHTTPURL(row.BackupURL)
		encrypted := row.IsEncrypt.Bool() || strings.TrimSpace(row.EncryptionKey) != ""
		spadeA := strings.TrimSpace(row.EncryptionKey)

		// Match or fall back to video_model's video_list streams so URL and key
		// always stay paired even when top-level fields are omitted.
		if len(modelCands) > 0 {
			var matched *audioCandidate
			for i := range modelCands {
				if mainURL != "" && (modelCands[i].mainURL == mainURL || modelCands[i].backupURL == mainURL) {
					matched = &modelCands[i]
					break
				}
			}
			if matched == nil && mainURL == "" {
				matched = &modelCands[0]
			}
			if matched != nil {
				if mainURL == "" {
					mainURL = matched.mainURL
				}
				if backupURL == "" {
					backupURL = matched.backupURL
				}
				if matched.encrypted {
					encrypted = true
				}
				if spadeA == "" {
					spadeA = matched.spadeA
				}
			}
		}

		if mainURL == "" {
			mainURL, backupURL = backupURL, ""
		}
		if mainURL == "" {
			continue
		}
		if backupURL == mainURL {
			backupURL = ""
		}

		var keyBytes []byte
		if encrypted {
			if spadeA == "" {
				return nil, fmt.Errorf("fq: encrypted chapter audio missing spade_a key")
			}
			derived, err := deriveSpadeKeyBytes(spadeA)
			if err != nil {
				return nil, err
			}
			keyBytes = derived
		}

		return &ChapterAudioStream{
			BookID:      bookID,
			ItemID:      itemID,
			ToneID:      toneID,
			MainURL:     mainURL,
			BackupURL:   backupURL,
			DecryptKey:  keyBytes,
			Duration:    dur,
			QualityKbps: row.Quality.Int(),
		}, nil
	}
	return nil, fmt.Errorf("fq: no playable chapter audio stream")
}

type audioCandidate struct {
	mainURL   string
	backupURL string
	bitrate   int64
	encrypted bool
	spadeA    string
}

func parseModelAudioCandidates(raw json.RawMessage) []audioCandidate {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	var streams []rawAudioModelStream
	switch b[0] {
	case '[':
		_ = json.Unmarshal(b, &streams)
	case '{':
		var m map[string]rawAudioModelStream
		if json.Unmarshal(b, &m) == nil && len(m) > 0 {
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			streams = make([]rawAudioModelStream, 0, len(keys))
			for _, k := range keys {
				streams = append(streams, m[k])
			}
		}
	}
	if len(streams) == 0 {
		return nil
	}
	// Prefer higher bitrate streams when multiple qualities are listed.
	sort.SliceStable(streams, func(i, j int) bool {
		return streams[i].Bitrate > streams[j].Bitrate
	})
	out := make([]audioCandidate, 0, len(streams))
	for _, st := range streams {
		u1 := decodeAudioHTTPURL(st.MainURL)
		u2 := decodeAudioHTTPURL(st.BackupURL)
		if u2 == "" {
			u2 = decodeAudioHTTPURL(st.BackupURL1)
		}
		if u1 == "" {
			u1, u2 = u2, ""
		}
		if u1 == "" {
			continue
		}
		spade := strings.TrimSpace(st.EncryptInfo.SpadeA)
		if spade == "" {
			spade = strings.TrimSpace(st.SpadeA)
		}
		enc := st.EncryptInfo.Encrypt || spade != "" || strings.TrimSpace(st.EncryptInfo.Method) != ""
		out = append(out, audioCandidate{
			mainURL:   u1,
			backupURL: u2,
			bitrate:   st.Bitrate,
			encrypted: enc,
			spadeA:    spade,
		})
	}
	return out
}

func decodeAudioHTTPURL(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if isValidHTTPURL(s) {
		return s
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if dec, err := enc.DecodeString(s); err == nil {
			cand := strings.TrimSpace(string(dec))
			if isValidHTTPURL(cand) {
				return cand
			}
		}
	}
	return ""
}

func isValidHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, "https") || strings.EqualFold(u.Scheme, "http")
}

func deriveSpadeKeyBytes(spadeA string) ([]byte, error) {
	key, err := sdk.ContentKey(&model.Playback{
		Protected:   true,
		KeyMaterial: strings.TrimSpace(spadeA),
	})
	if err != nil {
		return nil, fmt.Errorf("fq: unwrap audio CENC key: %w", err)
	}
	raw, err := hex.DecodeString(strings.TrimSpace(key.Hex))
	if err != nil || len(raw) != 16 {
		return nil, fmt.Errorf("fq: invalid derived CENC key length (%d)", len(raw))
	}
	return raw, nil
}
