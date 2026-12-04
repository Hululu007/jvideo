package netease

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSessionSaveConcurrentLatestValidAndNoTempLeft(t *testing.T) {
	dir := t.TempDir()
	c := New(Config{ProfileDir: dir})

	// Run many concurrent mutations + saves to verify atomic temp files and no corruption.
	var wg sync.WaitGroup
	for g := range 6 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 25 {
				c.mu.Lock()
				c.account = Account{UserID: int64(id*1000 + i), Nickname: fmt.Sprintf("u-%d-%d", id, i)}
				c.cookies["MUSIC_U"] = fmt.Sprintf("tok-%d-%d", id, i)
				c.mu.Unlock()
				c.saveSession()
			}
		}(g)
	}
	wg.Wait()

	// Final deterministic state written last.
	c.mu.Lock()
	c.account = Account{UserID: 999999, Nickname: "final-user"}
	c.cookies["MUSIC_U"] = "final-token"
	c.mu.Unlock()
	c.saveSession()

	data, err := os.ReadFile(filepath.Join(dir, sessionFileName))
	if err != nil {
		t.Fatalf("read session file: %v", err)
	}
	var s persistedSession
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("session file corrupt JSON: %v", err)
	}
	if s.Account.UserID != 999999 || s.Cookies["MUSIC_U"] != "final-token" {
		t.Fatalf("session file not latest: %+v", s)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != sessionFileName {
		t.Fatalf("leftover temp files in profile dir: %v", entries)
	}
}

func TestSessionSaveOldWriteDoesNotOverwriteNewSnapshot(t *testing.T) {
	dir := t.TempDir()
	c := New(Config{ProfileDir: dir})

	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var writes atomic.Int32
	c.writeSessionFn = func(path string, data []byte) error {
		if writes.Add(1) == 1 {
			close(firstStarted)
			<-releaseFirst
		}
		return writeSessionAtomic(path, data)
	}

	c.mu.Lock()
	c.account = Account{UserID: 1, Nickname: "old-user"}
	c.cookies["MUSIC_U"] = "old-token"
	c.mu.Unlock()

	done1 := make(chan struct{})
	go func() {
		c.saveSession()
		close(done1)
	}()

	select {
	case <-firstStarted:
	case <-time.After(time.Second):
		t.Fatal("first saveSession did not start")
	}

	// Mutating c.mu while disk I/O is blocked must not block.
	c.mu.Lock()
	c.account = Account{UserID: 2, Nickname: "new-user"}
	c.cookies["MUSIC_U"] = "new-token"
	c.mu.Unlock()

	done2 := make(chan struct{})
	go func() {
		c.saveSession()
		close(done2)
	}()

	// Second saveSession must wait for the first to finish.
	select {
	case <-done2:
		close(releaseFirst)
		t.Fatal("second saveSession raced ahead of first saveSession")
	case <-time.After(40 * time.Millisecond):
	}

	close(releaseFirst)
	<-done1
	<-done2

	p := filepath.Join(dir, sessionFileName)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var s persistedSession
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	if s.Account.UserID != 2 || s.Cookies["MUSIC_U"] != "new-token" {
		t.Fatalf("old saveSession overwrote new snapshot: %+v", s)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("session file perm=%o, want 0600", perm)
		}
	}
}
