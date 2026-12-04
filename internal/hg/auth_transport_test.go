package hg

import (
	"net/http"
	"sync"
	"testing"
)

type stubRoundTripper struct{}

func (stubRoundTripper) RoundTrip(*http.Request) (*http.Response, error) { return nil, nil }

func TestAccountServiceHTTPClientReusesAndSwapsOnDirectChange(t *testing.T) {
	s := &AccountService{cfg: Config{Direct: false}}

	c1 := s.httpClient()
	if c2 := s.httpClient(); c1 != c2 {
		t.Fatalf("httpClient created a new client on same config: %p != %p", c1, c2)
	}
	tr1, ok := c1.Transport.(*http.Transport)
	if !ok || tr1.Proxy == nil {
		t.Fatalf("expected *http.Transport with Proxy when Direct=false, got %T", c1.Transport)
	}

	// Reconfigure with same Direct must keep reusing the same client.
	s.Reconfigure(Config{Direct: false, SignerURL: "https://example.test"})
	if c3 := s.httpClient(); c3 != c1 {
		t.Fatalf("Reconfigure with unchanged Direct replaced client: %p != %p", c3, c1)
	}

	// Reconfigure with changed Direct must swap to a new client with Proxy == nil.
	s.Reconfigure(Config{Direct: true})
	c4 := s.httpClient()
	if c4 == c1 {
		t.Fatal("Reconfigure with changed Direct did not replace client")
	}
	tr4, ok := c4.Transport.(*http.Transport)
	if !ok || tr4.Proxy != nil {
		t.Fatalf("expected *http.Transport with nil Proxy when Direct=true, got %T", c4.Transport)
	}
	if c5 := s.httpClient(); c5 != c4 {
		t.Fatalf("second call after Direct=true created another client: %p != %p", c5, c4)
	}
}

func TestAccountServiceHTTPClientPrefersInjectedTransport(t *testing.T) {
	injected := stubRoundTripper{}
	s := &AccountService{transport: injected}
	if got := s.httpClient().Transport; got != injected {
		t.Fatalf("injected transport not preferred: got %T", got)
	}
	s.Reconfigure(Config{Direct: true})
	if got := s.httpClient().Transport; got != injected {
		t.Fatalf("injected transport lost after Reconfigure: got %T", got)
	}
}

func TestAccountServiceHTTPClientConcurrentReconfigure(t *testing.T) {
	s := &AccountService{cfg: Config{Direct: false}}
	var wg sync.WaitGroup
	for g := range 6 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 50 {
				if id%2 == 0 {
					s.Reconfigure(Config{Direct: i%2 == 0})
				} else if s.httpClient() == nil {
					t.Error("httpClient returned nil")
					return
				}
			}
		}(g)
	}
	wg.Wait()
}
