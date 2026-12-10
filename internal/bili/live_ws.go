package bili

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/coder/websocket"
)

const (
	liveHeaderLen = 16

	liveProtoJSON   uint16 = 0
	liveProtoInt    uint16 = 1
	liveProtoZlib   uint16 = 2
	liveProtoBrotli uint16 = 3

	liveOpHeartbeat      uint32 = 2
	liveOpHeartbeatReply uint32 = 3
	liveOpCommand        uint32 = 5
	liveOpAuth           uint32 = 7
	liveOpAuthReply      uint32 = 8

	liveMaxDecompressBytes = 4 << 20
	liveMaxReconnects      = 20
	liveHeartbeatInterval  = 30 * time.Second
	liveReconnectInitial   = time.Second
	liveReconnectMax       = 30 * time.Second
	liveStableThreshold    = 15 * time.Second
)

var errLiveDecompressLimit = errors.New("bili live: decompressed payload exceeds 4 MiB limit")

var (
	liveWSMu               sync.RWMutex
	liveHeartbeatPeriodFn  = func() time.Duration { return liveHeartbeatInterval }
	liveReconnectBackoffFn = defaultLiveReconnectBackoff
	liveStableAfterFn      = func() time.Duration { return liveStableThreshold }
)

func defaultLiveReconnectBackoff(attempt int) time.Duration {
	d := liveReconnectInitial
	for i := 1; i < attempt && d < liveReconnectMax; i++ {
		d *= 2
		if d > liveReconnectMax {
			d = liveReconnectMax
		}
	}
	span := int64(d / 5)
	if span > 0 {
		d += time.Duration(rand.Int64N(span*2+1) - span)
	}
	if d < 100*time.Millisecond {
		d = 100 * time.Millisecond
	}
	return d
}

type liveFrame struct {
	protoVer uint16
	op       uint32
	body     []byte
}

// encodeLivePacket builds one 16-byte-header Bilibili live WebSocket binary frame.
func encodeLivePacket(protoVer uint16, op uint32, body []byte) []byte {
	pkt := make([]byte, liveHeaderLen+len(body))
	binary.BigEndian.PutUint32(pkt[0:4], uint32(len(pkt)))
	binary.BigEndian.PutUint16(pkt[4:6], liveHeaderLen)
	binary.BigEndian.PutUint16(pkt[6:8], protoVer)
	binary.BigEndian.PutUint32(pkt[8:12], op)
	binary.BigEndian.PutUint32(pkt[12:16], 1)
	copy(pkt[liveHeaderLen:], body)
	return pkt
}

// decodeLiveFrames unpacks one or more concatenated Bilibili live packets,
// transparently decompressing ProtoVer 2 (zlib) and ProtoVer 3 (brotli) batches
// under a shared 4 MiB total decompression cap across nested frames.
func decodeLiveFrames(raw []byte) ([]liveFrame, error) {
	budget := liveMaxDecompressBytes
	return decodeLiveFramesDepth(raw, 0, &budget)
}

func readLiveBounded(r io.Reader, budget *int) ([]byte, error) {
	if *budget <= 0 {
		return nil, errLiveDecompressLimit
	}
	limit := *budget
	inflated, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if len(inflated) > limit {
		*budget = 0
		return nil, errLiveDecompressLimit
	}
	if err != nil {
		return nil, err
	}
	*budget -= len(inflated)
	return inflated, nil
}

func decodeLiveFramesDepth(raw []byte, depth int, budget *int) ([]liveFrame, error) {
	if depth > 4 {
		return nil, errors.New("bili live: packet nesting too deep")
	}
	var out []liveFrame
	pos := 0
	for pos+liveHeaderLen <= len(raw) {
		pktLen := int(binary.BigEndian.Uint32(raw[pos : pos+4]))
		hdrLen := int(binary.BigEndian.Uint16(raw[pos+4 : pos+6]))
		protoVer := binary.BigEndian.Uint16(raw[pos+6 : pos+8])
		op := binary.BigEndian.Uint32(raw[pos+8 : pos+12])
		if pktLen < liveHeaderLen || hdrLen < liveHeaderLen || hdrLen > pktLen || pos+pktLen > len(raw) {
			break
		}
		body := raw[pos+hdrLen : pos+pktLen]
		pos += pktLen

		switch protoVer {
		case liveProtoZlib:
			zr, err := zlib.NewReader(bytes.NewReader(body))
			if err != nil {
				continue
			}
			inflated, rerr := readLiveBounded(zr, budget)
			_ = zr.Close()
			if errors.Is(rerr, errLiveDecompressLimit) {
				return nil, rerr
			}
			if rerr != nil {
				continue
			}
			nested, nerr := decodeLiveFramesDepth(inflated, depth+1, budget)
			if errors.Is(nerr, errLiveDecompressLimit) {
				return nil, nerr
			}
			out = append(out, nested...)
		case liveProtoBrotli:
			br := brotli.NewReader(bytes.NewReader(body))
			inflated, rerr := readLiveBounded(br, budget)
			if errors.Is(rerr, errLiveDecompressLimit) {
				return nil, rerr
			}
			if rerr != nil {
				continue
			}
			nested, nerr := decodeLiveFramesDepth(inflated, depth+1, budget)
			if errors.Is(nerr, errLiveDecompressLimit) {
				return nil, nerr
			}
			out = append(out, nested...)
		default:
			out = append(out, liveFrame{protoVer: protoVer, op: op, body: body})
		}
	}
	return out, nil
}

// parseLiveCommand decodes a Bilibili live JSON command payload into a LiveEvent.
func parseLiveCommand(body []byte) (LiveEvent, bool) {
	var head struct {
		Cmd  string            `json:"cmd"`
		Info []json.RawMessage `json:"info"`
		Data json.RawMessage   `json:"data"`
	}
	if err := json.Unmarshal(body, &head); err != nil || head.Cmd == "" {
		return LiveEvent{}, false
	}
	// Some DANMU_MSG commands carry suffixes such as "DANMU_MSG:4:0:2:2:2:0".
	cmd := head.Cmd
	if idx := strings.IndexByte(cmd, ':'); idx > 0 {
		cmd = cmd[:idx]
	}

	switch cmd {
	case "DANMU_MSG":
		if len(head.Info) < 3 {
			return LiveEvent{}, false
		}
		var text string
		if json.Unmarshal(head.Info[1], &text) != nil {
			return LiveEvent{}, false
		}
		text = strings.TrimSpace(text)
		if text == "" {
			return LiveEvent{}, false
		}
		var user string
		var uArr []json.RawMessage
		if json.Unmarshal(head.Info[2], &uArr) == nil && len(uArr) >= 2 {
			_ = json.Unmarshal(uArr[1], &user)
		}
		var color uint32 = 0xFFFFFF
		var metaArr []json.RawMessage
		if json.Unmarshal(head.Info[0], &metaArr) == nil && len(metaArr) >= 4 {
			var c uint32
			if json.Unmarshal(metaArr[3], &c) == nil && c > 0 {
				color = c & 0xFFFFFF
			}
		}
		return LiveEvent{
			Kind:  LiveEventDanmaku,
			User:  strings.TrimSpace(user),
			Text:  text,
			Color: color,
		}, true

	case "SEND_GIFT":
		var d struct {
			UName    string `json:"uname"`
			GiftName string `json:"giftName"`
			Num      int    `json:"num"`
		}
		if json.Unmarshal(head.Data, &d) != nil || d.GiftName == "" {
			return LiveEvent{}, false
		}
		return LiveEvent{
			Kind:     LiveEventGift,
			User:     strings.TrimSpace(d.UName),
			GiftName: strings.TrimSpace(d.GiftName),
			GiftNum:  max(1, d.Num),
		}, true

	case "SUPER_CHAT_MESSAGE":
		var d struct {
			Message  string  `json:"message"`
			Price    float64 `json:"price"`
			UserInfo struct {
				UName string `json:"uname"`
			} `json:"user_info"`
		}
		if json.Unmarshal(head.Data, &d) != nil || strings.TrimSpace(d.Message) == "" {
			return LiveEvent{}, false
		}
		return LiveEvent{
			Kind:     LiveEventSuperChat,
			User:     strings.TrimSpace(d.UserInfo.UName),
			Text:     strings.TrimSpace(d.Message),
			PriceCNY: d.Price,
		}, true

	case "INTERACT_WORD":
		var d struct {
			UName   string `json:"uname"`
			MsgType int    `json:"msg_type"` // 1=enter, 2=follow, 3=share
		}
		if json.Unmarshal(head.Data, &d) != nil || d.UName == "" {
			return LiveEvent{}, false
		}
		if d.MsgType != 2 && d.MsgType != 3 {
			return LiveEvent{}, false // skip noisy enter spam
		}
		txt := "关注了主播"
		if d.MsgType == 3 {
			txt = "分享了直播间"
		}
		return LiveEvent{Kind: LiveEventInteract, User: strings.TrimSpace(d.UName), Text: txt}, true

	case "PREPARING":
		return LiveEvent{Kind: LiveEventStatus, Text: "主播已下播"}, true
	case "LIVE":
		return LiveEvent{Kind: LiveEventStatus, Text: "直播已开始"}, true
	}
	return LiveEvent{}, false
}

func liveReconnectDelay(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	d := float64(3*time.Second) * math.Pow(1.6, float64(attempt))
	if d >= float64(30*time.Second) || math.IsNaN(d) || math.IsInf(d, 0) {
		return 30 * time.Second
	}
	return time.Duration(math.Round(d))
}

func liveAuthReplyOK(body []byte) bool {
	if len(body) == 0 {
		return true
	}
	var ack struct {
		Code int `json:"code"`
	}
	return json.Unmarshal(body, &ack) == nil && ack.Code == 0
}

func (c *Client) dialLiveWS(ctx context.Context, roomID int64) (*websocket.Conn, error) {
	info, err := c.LiveDanmuInfo(ctx, roomID)
	if err != nil {
		return nil, err
	}
	buvid3, _ := c.ensureBuvid(ctx)
	uid := c.CurrentAccount().MID

	hc := c.mediaHTTP
	if hc == nil {
		hc = c.http
	}
	if hc != nil && hc.Timeout != 0 {
		wsHC := *hc
		wsHC.Timeout = 0
		hc = &wsHC
	}
	var (
		conn    *websocket.Conn
		dialErr = errors.New("bili: no live danmaku hosts")
	)
	dialOpts := &websocket.DialOptions{
		HTTPClient: hc,
		HTTPHeader: http.Header{
			"User-Agent": {DefaultUA},
			"Origin":     {"https://live.bilibili.com"},
		},
	}
	for _, h := range info.Hosts {
		wsURL := fmt.Sprintf("wss://%s:%d/sub", h.Host, h.WSSPort)
		dctx, dcancel := context.WithTimeout(ctx, 10*time.Second)
		conn, _, dialErr = websocket.Dial(dctx, wsURL, dialOpts)
		dcancel()
		if dialErr == nil {
			break
		}
	}
	if dialErr != nil {
		return nil, dialErr
	}
	conn.SetReadLimit(liveMaxDecompressBytes)

	authBody, _ := json.Marshal(map[string]any{
		"uid":      uid,
		"roomid":   roomID,
		"protover": 3,
		"buvid":    buvid3,
		"platform": "web",
		"type":     2,
		"key":      info.Token,
	})
	wctx, wcancel := context.WithTimeout(ctx, 8*time.Second)
	err = conn.Write(wctx, websocket.MessageBinary, encodeLivePacket(liveProtoInt, liveOpAuth, authBody))
	wcancel()
	if err != nil {
		_ = conn.Close(websocket.StatusNormalClosure, "")
		return nil, err
	}
	return conn, nil
}

func (c *Client) runLiveSession(wsCtx context.Context, conn *websocket.Conn, emit func(LiveEvent)) (authed bool) {
	sessCtx, sessCancel := context.WithCancel(wsCtx)
	var hbWG sync.WaitGroup
	hbWG.Add(1)
	go func() {
		defer hbWG.Done()
		liveWSMu.RLock()
		period := liveHeartbeatPeriodFn()
		liveWSMu.RUnlock()
		if period <= 0 {
			period = liveHeartbeatInterval
		}
		tk := time.NewTicker(period)
		defer tk.Stop()
		for {
			select {
			case <-sessCtx.Done():
				return
			case <-tk.C:
				wctx, wcancel := context.WithTimeout(sessCtx, 8*time.Second)
				err := conn.Write(wctx, websocket.MessageBinary, encodeLivePacket(liveProtoInt, liveOpHeartbeat, []byte("[object Object]")))
				wcancel()
				if err != nil {
					sessCancel()
					_ = conn.CloseNow()
					return
				}
			}
		}
	}()
	defer func() {
		sessCancel()
		_ = conn.Close(websocket.StatusNormalClosure, "")
		hbWG.Wait()
	}()

	for {
		_, data, err := conn.Read(sessCtx)
		if err != nil {
			return authed
		}
		frames, err := decodeLiveFrames(data)
		if err != nil {
			continue
		}
		for _, f := range frames {
			switch f.op {
			case liveOpAuthReply:
				if liveAuthReplyOK(f.body) {
					authed = true
				}
			case liveOpHeartbeatReply:
				if len(f.body) >= 4 {
					pop := binary.BigEndian.Uint32(f.body[:4])
					emit(LiveEvent{Kind: LiveEventPopularity, Popularity: pop})
				}
			case liveOpCommand:
				if ev, ok := parseLiveCommand(f.body); ok {
					emit(ev)
				}
			}
		}
	}
}

// LiveConnect establishes a real-time Bilibili live danmaku WebSocket
// connection (op=7 auth with buvid3+token, 30s op=2 heartbeat, zlib+brotli
// decoding) and invokes onEvent for each received event until closed.
// After the initial connection succeeds, drops automatically reconnect with
// exponential backoff and fresh tokens until the returned stop func is called.
func (c *Client) LiveConnect(ctx context.Context, roomID int64, onEvent func(LiveEvent)) (func(), error) {
	if roomID <= 0 {
		return nil, errors.New("bili: invalid live room id")
	}
	conn, err := c.dialLiveWS(ctx, roomID)
	if err != nil {
		return nil, err
	}

	wsCtx, cancel := context.WithCancel(context.Background())
	var (
		stopped   atomic.Bool
		closeOnce sync.Once
	)
	stop := func() {
		closeOnce.Do(func() {
			stopped.Store(true)
			cancel()
		})
	}
	emit := func(ev LiveEvent) {
		if onEvent == nil || stopped.Load() || wsCtx.Err() != nil {
			return
		}
		onEvent(ev)
	}

	go func() {
		defer cancel()
		attempt := 0
		curConn := conn
		for {
			connectedAt := time.Now()
			emit(LiveEvent{Kind: LiveEventConnState, Online: true})
			authed := c.runLiveSession(wsCtx, curConn, emit)
			curConn = nil

			if stopped.Load() || wsCtx.Err() != nil {
				return
			}
			emit(LiveEvent{Kind: LiveEventConnState, Online: false})

			liveWSMu.RLock()
			stableAfter := liveStableAfterFn()
			liveWSMu.RUnlock()
			if authed || time.Since(connectedAt) >= stableAfter {
				attempt = 0
			}

			for {
				if attempt >= liveMaxReconnects || stopped.Load() || wsCtx.Err() != nil {
					return
				}
				if c.backoffFn != nil {
					if err := c.backoffFn(wsCtx, attempt); err != nil {
						return
					}
					attempt++
				} else {
					attempt++
					liveWSMu.RLock()
					wait := liveReconnectBackoffFn(attempt)
					liveWSMu.RUnlock()
					if wait > 0 {
						timer := time.NewTimer(wait)
						select {
						case <-wsCtx.Done():
							timer.Stop()
							return
						case <-timer.C:
						}
					}
				}
				if stopped.Load() || wsCtx.Err() != nil {
					return
				}
				rctx, rcancel := context.WithTimeout(wsCtx, 15*time.Second)
				nextConn, rerr := c.dialLiveWS(rctx, roomID)
				rcancel()
				if rerr == nil {
					curConn = nextConn
					break
				}
			}
		}
	}()

	return stop, nil
}
