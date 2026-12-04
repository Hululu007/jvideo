package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"douyin/internal/dy"
)

func TestLogoutDuringStartLoginDoesNotRestoreLogin(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)

	c, err := dy.New()
	if err != nil {
		t.Fatal(err)
	}
	oldCookies := []dy.Cookie{{Name: "sessionid", Value: "startup_old"}}
	if err := c.SaveCookies(oldCookies); err != nil {
		t.Fatal(err)
	}

	checkStarted := make(chan struct{})
	releaseCheck := make(chan struct{})
	logoutCleared := make(chan struct{})

	a := &app{
		c:      c,
		posted: make(chan func(), 16),
		pages:  []*page{{title: "推荐"}},
		picks:  &page{title: "精选"},
	}
	a.web.a = a
	a.web.cookiesFn = func() ([]dy.Cookie, error) {
		return oldCookies, nil
	}
	a.web.httpCheckFn = func([]dy.Cookie) (bool, error) {
		close(checkStarted)
		<-releaseCheck
		return true, nil
	}
	a.web.clearCookiesFn = func() {
		close(logoutCleared)
	}

	a.startLogin()
	select {
	case <-checkStarted:
	case <-time.After(time.Second):
		t.Fatal("startLogin did not reach http check")
	}

	// User logs out while startLogin is still in flight.
	a.logout()
	select {
	case <-logoutCleared:
	case <-time.After(time.Second):
		t.Fatal("logout goroutine did not run")
	}

	// Release startLogin so it attempts to finish with the stale cookies.
	close(releaseCheck)

	// Drain any posted callbacks briefly.
	deadline := time.After(50 * time.Millisecond)
	for {
		select {
		case fn := <-a.posted:
			fn()
		case <-deadline:
			goto done
		}
	}
done:
	if a.signedIn {
		t.Fatal("startLogin set signedIn=true after logout")
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	cookiePath := filepath.Join(cfgDir, "Jvideo", "cookies.json")
	if _, err := os.Stat(cookiePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("startLogin wrote cookies.json back after logout: stat err=%v", err)
	}
}
