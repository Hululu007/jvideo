package dy

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// #147: logged out, the next run keeps the device the run before registered,
// so the recommend feed leaves out what it already served it.
func TestAnonymousKeepsDevice(t *testing.T) {
	registered := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		registered++
		http.SetCookie(w, &http.Cookie{Name: "ttwid", Value: "device-1", MaxAge: 31536000})
	}))
	defer srv.Close()
	old := ttwidRegister
	ttwidRegister = srv.URL
	defer func() { ttwidRegister = old }()

	dir := t.TempDir()
	var cookies []string
	for range 2 {
		c, err := NewAt(dir, &http.Transport{})
		if err != nil {
			t.Fatal(err)
		}
		c.ensureAnonymous()
		cookies = append(cookies, c.cookies().cookie)
	}
	if registered != 1 || cookies[0] != "ttwid=device-1" || cookies[1] != cookies[0] {
		t.Fatalf("registered %d times, cookies %q: want one device for both runs", registered, cookies)
	}
}
