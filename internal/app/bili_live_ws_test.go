package app

import (
	"context"
	"testing"
	"time"

	"douyin/internal/bili"
)

type wsStateStubBiliService struct {
	stubBiliService
	connectFn func(ctx context.Context, roomID int64, onEvent func(bili.LiveEvent)) (func(), error)
}

func (s *wsStateStubBiliService) LiveConnect(ctx context.Context, roomID int64, onEvent func(bili.LiveEvent)) (func(), error) {
	if s.connectFn != nil {
		return s.connectFn(ctx, roomID, onEvent)
	}
	return func() {}, nil
}

func TestBiliLiveWSStateToggleAndEarlyDisconnectOrdering(t *testing.T) {
	var emit func(bili.LiveEvent)
	earlyPosted := make(chan struct{})
	releaseReturn := make(chan struct{})

	svc := &wsStateStubBiliService{
		connectFn: func(ctx context.Context, roomID int64, onEvent func(bili.LiveEvent)) (func(), error) {
			emit = onEvent
			// Emit Online:true then Online:false BEFORE LiveConnect even returns!
			onEvent(bili.LiveEvent{Kind: bili.LiveEventConnState, Online: true})
			onEvent(bili.LiveEvent{Kind: bili.LiveEventConnState, Online: false})
			close(earlyPosted)
			<-releaseReturn
			return func() {}, nil
		},
	}

	a := &app{posted: make(chan func(), 32)}
	b := newBiliApp(bili.Config{})
	b.svc = svc
	lp := &biliLivePlayer{room: bili.LiveRoom{RoomID: 777}, startedAt: time.Now()}
	b.live = lp
	a.bili = b

	a.biliConnectLiveWS(lp)
	<-earlyPosted

	// Drain the two early conn-state events BEFORE LiveConnect returns.
	waitPostedUntil(t, a, func() bool { return lp.wsStateSeen && !lp.wsOnline && lp.wsConnecting })

	// Now let LiveConnect return: its post MUST NOT flip wsOnline back to true.
	close(releaseReturn)
	waitPostedUntil(t, a, func() bool { return lp.wsStop != nil })

	if lp.wsOnline {
		t.Fatal("late LiveConnect return overwrote early disconnect back to wsOnline=true")
	}
	if !lp.wsConnecting {
		t.Fatal("expected wsConnecting=true while reconnecting")
	}
	if len(lp.messages) != 0 {
		t.Fatalf("conn state events must not enter message list, got %+v", lp.messages)
	}

	// Reconnect succeeds: Online:true restores wsOnline=true without adding a message.
	emit(bili.LiveEvent{Kind: bili.LiveEventConnState, Online: true})
	waitPostedUntil(t, a, func() bool { return lp.wsOnline && !lp.wsConnecting })
	if len(lp.messages) != 0 {
		t.Fatalf("conn state events must not enter message list, got %+v", lp.messages)
	}

	// Stale wsGen events must be ignored.
	lp.wsGen++
	emit(bili.LiveEvent{Kind: bili.LiveEventConnState, Online: false})
	time.Sleep(20 * time.Millisecond)
	for len(a.posted) > 0 {
		(<-a.posted)()
	}
	if !lp.wsOnline {
		t.Fatal("stale wsGen disconnect event mutated wsOnline")
	}
}

func TestBiliLiveWSStubWithoutConnStateStillShowsOnline(t *testing.T) {
	svc := &wsStateStubBiliService{
		connectFn: func(ctx context.Context, roomID int64, onEvent func(bili.LiveEvent)) (func(), error) {
			return func() {}, nil
		},
	}

	a := &app{posted: make(chan func(), 16)}
	b := newBiliApp(bili.Config{})
	b.svc = svc
	lp := &biliLivePlayer{room: bili.LiveRoom{RoomID: 888}, startedAt: time.Now()}
	b.live = lp
	a.bili = b

	a.biliConnectLiveWS(lp)
	waitPostedUntil(t, a, func() bool { return lp.wsStop != nil })
	if !lp.wsOnline || lp.wsConnecting {
		t.Fatalf("stub without conn-state events should show online: wsOnline=%v wsConnecting=%v", lp.wsOnline, lp.wsConnecting)
	}
}
