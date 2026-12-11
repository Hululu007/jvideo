package fq

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBookTonesAndChapterAudio(t *testing.T) {
	// Known spade_a vector -> 16-byte CENC key 0f7a32fda0f04388ba27cf1d0a95b024.
	const testSpadeA = "nbwTwF23F/5phBHDb4Qjz3KBC/lBtzrJcLI4y2qGEc9dhRWhoQ=="
	const wantKeyHex = "0f7a32fda0f04388ba27cf1d0a95b024"

	var gotToneID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case appRegisterPath:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"device_id_str":"1234567890","install_id_str":"9876543210"}`))
		case appToneInfoPath:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"code": 0,
				"data": {
					"tts_tones": [
						{"id": 80, "title": "升级版", "is_multi_tone": true, "description": "自然流畅", "badge": "多角色"},
						{"id": 74, "title": "成熟大叔音升级版", "is_multi_tone": false, "description": "超自然", "badge": "", "tone_gender": 1}
					]
				}
			}`))
		case appAudioPlayPath:
			gotToneID = r.URL.Query().Get("tone_id")
			b64URL := base64.StdEncoding.EncodeToString([]byte("https://cdn.example.com/audio/ch1.m4a"))
			vm, _ := json.Marshal(map[string]any{
				"status":         10,
				"media_type":     "audio",
				"video_duration": 325.5,
				"video_list": map[string]any{
					"video_1": map[string]any{
						"main_url": b64URL,
						"bitrate":  128000,
						"encrypt_info": map[string]any{
							"encrypt":           true,
							"spade_a":           testSpadeA,
							"encryption_method": "cenc-aes-ctr",
						},
					},
				},
			})
			resp, _ := json.Marshal(map[string]any{
				"code": 0,
				"data": []map[string]any{
					{
						"item_id":        "ch-101",
						"main_url":       "https://cdn.example.com/audio/ch1.m4a",
						"backup_url":     "https://backup.example.com/audio/ch1.m4a",
						"is_encrypt":     true,
						"encryption_key": testSpadeA,
						"quality":        128,
						"video_model":    string(vm),
					},
				},
			})
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(resp)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := DefaultConfig(t.TempDir())
	cfg.DisableOHG = true
	cfg.AppAPIOrigin = srv.URL
	cfg.AppRegisterOrigin = srv.URL
	cfg.HTTPClient = srv.Client()
	cfg.QPS = 100
	cfg.Burst = 100
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tones, err := svc.BookTones(ctx, "book-1")
	if err != nil {
		t.Fatalf("BookTones: %v", err)
	}
	if len(tones) != 2 {
		t.Fatalf("len(tones) = %d, want 2", len(tones))
	}
	if tones[0].ID != "80" || !tones[0].MultiRole || tones[0].DisplayName() != "多角色 · 升级版" || tones[0].FullLabel() != "多角色 · 升级版（自然流畅）" {
		t.Fatalf("unexpected tones[0]: %+v display=%q full=%q", tones[0], tones[0].DisplayName(), tones[0].FullLabel())
	}
	if tones[1].ID != "74" || tones[1].FullLabel() != "成熟大叔音升级版（超自然）" {
		t.Fatalf("unexpected tones[1]: %+v", tones[1])
	}

	// Empty toneID defaults to DefaultNativeToneID ("80").
	st, err := svc.ChapterAudio(ctx, "book-1", "ch-101", "")
	if err != nil {
		t.Fatalf("ChapterAudio: %v", err)
	}
	if gotToneID != DefaultNativeToneID {
		t.Fatalf("requested tone_id = %q, want %q", gotToneID, DefaultNativeToneID)
	}
	if st.MainURL != "https://cdn.example.com/audio/ch1.m4a" || st.BackupURL != "https://backup.example.com/audio/ch1.m4a" {
		t.Fatalf("unexpected stream URLs: %+v", st)
	}
	if gotHex := hex.EncodeToString(st.DecryptKey); gotHex != wantKeyHex {
		t.Fatalf("DecryptKey = %q, want %q", gotHex, wantKeyHex)
	}
	if st.Duration != 325500*time.Millisecond || st.QualityKbps != 128 {
		t.Fatalf("unexpected duration/quality: dur=%v quality=%d", st.Duration, st.QualityKbps)
	}
}

func TestParseChapterAudioModelFallbackAndErrors(t *testing.T) {
	const testSpadeA = "l7wZ+1azG8pUsS7NVIcYzWKCGvlWhCrVV5sa1lWsK+NnqC+2tg=="
	const wantKeyHex = "61826b7eceb342a9ad4fd9d7556be625"

	b64URL := base64.StdEncoding.EncodeToString([]byte("https://cdn.example.com/model-only.m4a"))
	vm, _ := json.Marshal(map[string]any{
		"status":         10,
		"media_type":     "audio",
		"video_duration": 180.0,
		"video_list": []map[string]any{
			{
				"main_url": b64URL,
				"bitrate":  64000,
				"encrypt_info": map[string]any{
					"encrypt": true,
					"spade_a": testSpadeA,
				},
			},
		},
	})
	raw, _ := json.Marshal([]map[string]any{
		{
			"item_id":     "ch-202",
			"video_model": string(vm),
		},
	})
	st, err := parseChapterAudioPlayinfo(raw, "b1", "ch-202", "51")
	if err != nil {
		t.Fatalf("parseChapterAudioPlayinfo array video_list: %v", err)
	}
	if st.MainURL != "https://cdn.example.com/model-only.m4a" || hex.EncodeToString(st.DecryptKey) != wantKeyHex {
		t.Fatalf("unexpected parsed stream: url=%q key=%x", st.MainURL, st.DecryptKey)
	}

	// Encrypted stream missing spade_a must fail rather than return unreadable ciphertext.
	badRaw := json.RawMessage(`[{"item_id":"ch-202","main_url":"https://cdn.example.com/x.m4a","is_encrypt":true}]`)
	if _, err := parseChapterAudioPlayinfo(badRaw, "b1", "ch-202", "80"); err == nil {
		t.Fatal("expected error for encrypted stream missing spade_a")
	}
}
