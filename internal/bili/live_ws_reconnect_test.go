package bili

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func setLiveWSTestHooks(t *testing.T, backoff func(int) time.Duration, stableAfter func() time.Duration, hbPeriod func() time.Duration) {
	t.Helper()
	liveWSMu.Lock()
	origBackoff := liveReconnectBackoffFn
	origStable := liveStableAfterFn
	origHB := liveHeartbeatPeriodFn
	if backoff != nil {
		liveReconnectBackoffFn = backoff
	}
	if stableAfter != nil {
		liveStableAfterFn = stableAfter
	}
	if hbPeriod != nil {
		liveHeartbeatPeriodFn = hbPeriod
	}
	liveWSMu.Unlock()
	t.Cleanup(func() {
		liveWSMu.Lock()
		liveReconnectBackoffFn = origBackoff
		liveStableAfterFn = origStable
		liveHeartbeatPeriodFn = origHB
		liveWSMu.Unlock()
	})
}

func makeDanmuFrame(user, text string) []byte {
	payload, _ := json.Marshal(map[string]any{
		"cmd":  "DANMU_MSG",
		"info": []any{[]any{0, 1, 25, 0xFFFFFF}, text, []any{1001, user}},
	})
	return encodeLivePacket(liveProtoJSON, liveOpCommand, payload)
}

func TestLiveConnectReconnectsWithFreshToken(t *testing.T) {
	setLiveWSTestHooks(t,
		func(int) time.Duration { return 10 * time.Millisecond },
		func() time.Duration { return time.Hour },
		nil,
	)

	var tokenSeq atomic.Int32
	var mu sync.Mutex
	var authTokens []string
	var wsConns atomic.Int32

	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3","b_4":"B4"}}`))
		case "/x/web-interface/nav":
			_, _ = w.Write([]byte(`{"code":-101,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
		case "/xlive/web-room/v1/index/getDanmuInfo":
			n := tokenSeq.Add(1)
			host, portStr, _ := net.SplitHostPort(srv.Listener.Addr().String())
			port, _ := strconv.Atoi(portStr)
			_, _ = fmt.Fprintf(w, `{"code":0,"data":{"token":"tok-%d","host_list":[{"host":%q,"port":%d,"wss_port":%d,"ws_port":%d}]}}`, n, host, port, port, port)
		case "/sub":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer conn.CloseNow()
			_, authRaw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			frames, err := decodeLiveFrames(authRaw)
			if err == nil && len(frames) > 0 && frames[0].op == liveOpAuth {
				var auth struct {
					Key string `json:"key"`
				}
				if json.Unmarshal(frames[0].body, &auth) == nil {
					mu.Lock()
					authTokens = append(authTokens, auth.Key)
					mu.Unlock()
				}
			}
			seq := wsConns.Add(1)
			if seq == 1 {
				_ = conn.Write(r.Context(), websocket.MessageBinary, makeDanmuFrame("观众1", "断线前弹幕"))
				_ = conn.Close(websocket.StatusGoingAway, "drop")
				return
			}
			_ = conn.Write(r.Context(), websocket.MessageBinary, makeDanmuFrame("观众2", "重连后弹幕"))
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{
		HTTPClient:  srv.Client(),
		BaseURL:     srv.URL,
		LiveBaseURL: srv.URL,
	})

	events := make(chan LiveEvent, 32)
	stop, err := c.LiveConnect(context.Background(), 12345, func(ev LiveEvent) {
		events <- ev
	})
	if err != nil {
		t.Fatalf("LiveConnect: %v", err)
	}
	defer stop()

	var gotFirst, gotSecond bool
	var states []bool
	deadline := time.After(3 * time.Second)
	for !(gotFirst && gotSecond) {
		select {
		case ev := <-events:
			switch ev.Kind {
			case LiveEventConnState:
				states = append(states, ev.Online)
			case LiveEventDanmaku:
				if ev.Text == "断线前弹幕" {
					gotFirst = true
				}
				if ev.Text == "重连后弹幕" {
					gotSecond = true
				}
			}
		case <-deadline:
			t.Fatalf("did not receive post-reconnect danmaku: gotFirst=%v gotSecond=%v states=%v wsConns=%d", gotFirst, gotSecond, states, wsConns.Load())
		}
	}

	if len(states) < 3 || !states[0] || states[1] || !states[2] {
		t.Fatalf("unexpected conn states=%v, want [true false true]", states)
	}
	mu.Lock()
	toks := append([]string(nil), authTokens...)
	mu.Unlock()
	if len(toks) < 2 || toks[0] == toks[1] {
		t.Fatalf("expected refreshed token on reconnect, got %v", toks)
	}
}

func TestLiveConnectBackoffRetriesAndResetsAfterStable(t *testing.T) {
	var attemptsMu sync.Mutex
	var attempts []int
	setLiveWSTestHooks(t,
		func(attempt int) time.Duration {
			attemptsMu.Lock()
			attempts = append(attempts, attempt)
			attemptsMu.Unlock()
			return 10 * time.Millisecond
		},
		func() time.Duration { return 30 * time.Millisecond },
		nil,
	)

	var subHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3","b_4":"B4"}}`))
		case "/x/web-interface/nav":
			_, _ = w.Write([]byte(`{"code":-101,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
		case "/xlive/web-room/v1/index/getDanmuInfo":
			host, portStr, _ := net.SplitHostPort(srv.Listener.Addr().String())
			port, _ := strconv.Atoi(portStr)
			_, _ = fmt.Fprintf(w, `{"code":0,"data":{"token":"tok","host_list":[{"host":%q,"port":%d,"wss_port":%d,"ws_port":%d}]}}`, host, port, port, port)
		case "/sub":
			hit := subHits.Add(1)
			// Fail reconnect attempts 2 & 3 with HTTP 503 to exercise backoff growth.
			if hit == 2 || hit == 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer conn.CloseNow()
			if _, _, err := conn.Read(r.Context()); err != nil {
				return
			}
			if hit == 1 {
				_ = conn.Close(websocket.StatusGoingAway, "drop-1")
				return
			}
			if hit == 4 {
				// Stay connected longer than stableAfter (30ms), then drop so attempt resets to 1.
				time.Sleep(50 * time.Millisecond)
				_ = conn.Close(websocket.StatusGoingAway, "drop-after-stable")
				return
			}
			_ = conn.Write(r.Context(), websocket.MessageBinary, makeDanmuFrame("u", "recovered-final"))
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{
		HTTPClient:  srv.Client(),
		BaseURL:     srv.URL,
		LiveBaseURL: srv.URL,
	})

	recovered := make(chan struct{})
	stop, err := c.LiveConnect(context.Background(), 22222, func(ev LiveEvent) {
		if ev.Kind == LiveEventDanmaku && ev.Text == "recovered-final" {
			select {
			case <-recovered:
			default:
				close(recovered)
			}
		}
	})
	if err != nil {
		t.Fatalf("LiveConnect: %v", err)
	}
	defer stop()

	select {
	case <-recovered:
	case <-time.After(3 * time.Second):
		t.Fatalf("did not reach final recovery; subHits=%d", subHits.Load())
	}

	attemptsMu.Lock()
	got := append([]int(nil), attempts...)
	attemptsMu.Unlock()
	// Expect attempts 1, 2, 3 (from 2 failures + 1 success), then reset back to 1 after stable session.
	if len(got) < 4 || got[0] != 1 || got[1] != 2 || got[2] != 3 || got[3] != 1 {
		t.Fatalf("backoff attempt sequence = %v, want [1 2 3 1 ...]", got)
	}
}

func TestLiveConnectStopInterruptsBackoffAndStopsEvents(t *testing.T) {
	backoffEntered := make(chan struct{})
	setLiveWSTestHooks(t,
		func(int) time.Duration {
			select {
			case <-backoffEntered:
			default:
				close(backoffEntered)
			}
			return 10 * time.Second
		},
		nil,
		nil,
	)

	var subHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3","b_4":"B4"}}`))
		case "/x/web-interface/nav":
			_, _ = w.Write([]byte(`{"code":-101,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
		case "/xlive/web-room/v1/index/getDanmuInfo":
			host, portStr, _ := net.SplitHostPort(srv.Listener.Addr().String())
			port, _ := strconv.Atoi(portStr)
			_, _ = fmt.Fprintf(w, `{"code":0,"data":{"token":"tok","host_list":[{"host":%q,"port":%d,"wss_port":%d,"ws_port":%d}]}}`, host, port, port, port)
		case "/sub":
			subHits.Add(1)
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer conn.CloseNow()
			_, _, _ = conn.Read(r.Context())
			_ = conn.Close(websocket.StatusGoingAway, "drop")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{
		HTTPClient:  srv.Client(),
		BaseURL:     srv.URL,
		LiveBaseURL: srv.URL,
	})

	var eventsAfterStop atomic.Int32
	var stopped atomic.Bool
	stop, err := c.LiveConnect(context.Background(), 33333, func(ev LiveEvent) {
		if stopped.Load() {
			eventsAfterStop.Add(1)
		}
	})
	if err != nil {
		t.Fatalf("LiveConnect: %v", err)
	}

	select {
	case <-backoffEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("did not enter reconnect backoff")
	}

	stopped.Store(true)
	stop()
	time.Sleep(40 * time.Millisecond)

	if got := eventsAfterStop.Load(); got != 0 {
		t.Fatalf("emitted %d events after stop()", got)
	}
	if got := subHits.Load(); got != 1 {
		t.Fatalf("subHits=%d after stop during backoff, want 1", got)
	}
}

func TestLiveConnectInitialFailureReturnsError(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3","b_4":"B4"}}`))
		case "/x/web-interface/nav":
			_, _ = w.Write([]byte(`{"code":-101,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
		case "/xlive/web-room/v1/index/getDanmuInfo":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{
		HTTPClient:  srv.Client(),
		BaseURL:     srv.URL,
		LiveBaseURL: srv.URL,
	})
	c.backoffFn = func(context.Context, int) error { return nil }

	stop, err := c.LiveConnect(context.Background(), 44444, nil)
	if err == nil || stop != nil {
		t.Fatalf("expected initial failure error, got stop!=nil=%t err=%v", stop != nil, err)
	}
}
