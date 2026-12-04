package hub

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLogOldWriteDoesNotOverwriteNewFlush(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	l, err := OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	l.now = func() time.Time { return time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC) }

	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var writes atomic.Int32
	var mu sync.Mutex
	var lastData []byte

	l.writeFn = func(p string, data []byte) error {
		n := writes.Add(1)
		if n == 1 {
			close(firstStarted)
			<-releaseFirst
		}
		mu.Lock()
		lastData = append([]byte(nil), data...)
		mu.Unlock()
		return writeAtomic(p, data)
	}

	l.Record(Item{Source: Douyin, ID: "old", Title: "old"})
	l.mu.Lock()
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
	l.mu.Unlock()

	err1 := make(chan error, 1)
	go func() { err1 <- l.write() }()

	select {
	case <-firstStarted:
	case <-time.After(time.Second):
		t.Fatal("first write did not start")
	}

	// Recording / clearing while disk I/O is blocked must NOT block on l.mu.
	l.Record(Item{Source: Douyin, ID: "mid", Title: "mid"})
	l.Clear("")

	flushDone := make(chan error, 1)
	go func() { flushDone <- l.Flush() }()

	// Flush must wait for write #1 to complete instead of racing ahead.
	select {
	case err := <-flushDone:
		close(releaseFirst)
		t.Fatalf("Flush returned before in-flight write finished: err=%v", err)
	case <-time.After(40 * time.Millisecond):
	}

	close(releaseFirst)
	if err := <-err1; err != nil {
		t.Fatalf("write #1: %v", err)
	}
	if err := <-flushDone; err != nil {
		t.Fatalf("Flush: %v", err)
	}

	reopened, err := OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Recent(10); len(got) != 0 {
		t.Fatalf("stale write resurrected cleared history: %+v", got)
	}
	mu.Lock()
	var parsed logFile
	_ = json.Unmarshal(lastData, &parsed)
	mu.Unlock()
	if len(parsed.Watched) != 0 {
		t.Fatalf("final written snapshot still had watched items: %+v", parsed.Watched)
	}
}

func TestLogScheduledWriteFailureRetriesWithBackoff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	l, err := OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	l.writeDelay = 10 * time.Millisecond
	l.retryBase = 15 * time.Millisecond
	l.retryMax = 60 * time.Millisecond
	t.Cleanup(func() {
		l.mu.Lock()
		if l.timer != nil {
			l.timer.Stop()
			l.timer = nil
		}
		l.mu.Unlock()
	})

	var attempts atomic.Int32
	var mu sync.Mutex
	var times []time.Time
	succeeded := make(chan struct{})
	l.writeFn = func(p string, data []byte) error {
		n := attempts.Add(1)
		mu.Lock()
		times = append(times, time.Now())
		mu.Unlock()
		if n <= 3 {
			return errors.New("transient disk error")
		}
		if err := writeAtomic(p, data); err != nil {
			return err
		}
		if n == 4 {
			close(succeeded)
		}
		return nil
	}

	// Attempt 1 via Flush: returns error and preserves dirty.
	l.Record(Item{Source: Douyin, ID: "retry1", Title: "retry1"})
	if err := l.Flush(); err == nil {
		t.Fatal("Flush() returned nil on write failure")
	}
	l.mu.Lock()
	dirty := l.dirty
	l.mu.Unlock()
	if !dirty {
		t.Fatal("dirty was cleared after failed Flush")
	}

	// Trigger scheduled timer; attempts 2 & 3 fail with backoff, attempt 4 succeeds.
	l.Record(Item{Source: Douyin, ID: "retry2", Title: "retry2"})
	select {
	case <-succeeded:
	case <-time.After(2 * time.Second):
		t.Fatalf("scheduled write did not retry to success (attempts=%d)", attempts.Load())
	}

	// Wait briefly to ensure no extra writes fire after success.
	time.Sleep(50 * time.Millisecond)
	if got := attempts.Load(); got != 4 {
		t.Fatalf("unexpected retry attempts=%d, want 4", got)
	}
	reopened, err := OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.Recent(10)) != 2 {
		t.Fatalf("persisted items=%+v, want 2", reopened.Recent(10))
	}
}

func TestOpenLogDistinguishesCorruptJSONFromReadError(t *testing.T) {
	dir := t.TempDir()
	corruptPath := filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(corruptPath, []byte(`{bad json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenLog(corruptPath); !errors.Is(err, ErrCorruptLog) {
		t.Fatalf("corrupt json err=%v, want ErrCorruptLog", err)
	}

	dirPath := filepath.Join(dir, "asdir.json")
	if err := os.MkdirAll(dirPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenLog(dirPath); err == nil || errors.Is(err, ErrCorruptLog) {
		t.Fatalf("directory read err=%v, want non-ErrCorruptLog error", err)
	}
}
