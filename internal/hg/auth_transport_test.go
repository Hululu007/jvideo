package hg

import (
	"net/http"
	"sync"
	"testing"
)

type stubRoundTripper struct{}

func (stubRoundTripper) RoundTrip(*http.Request) (*http.Response, error) { return nil, nil }

func TestAccountServiceRoundTripperReusesAndSwapsOnDirectChange(t *testing.T) {
	s := &AccountService{cfg: Config{Direct: false}}

	rt1 := s.roundTripper()
	rt2 := s.roundTripper()
	if rt1 != rt2 {
		t.Fatalf("roundTripper created new transport on same config: %p != %p", rt1, rt2)
	}
	tr1, ok := rt1.(*http.Transport)
	if !ok || tr1.Proxy == nil {
		t.Fatalf("expected *http.Transport with Proxy when Direct=false, got %T (Proxy=%v)", rt1, tr1 != nil && tr1.Proxy != nil)
	}

	// Reconfigure with same Direct must keep reusing the same transport.
	s.Reconfigure(Config{Direct: false, SignerURL: "https://example.test"})
	if rt3 := s.roundTripper(); rt3 != rt1 {
		t.Fatalf("Reconfigure with unchanged Direct replaced transport: %p != %p", rt3, rt1)
	}

	// Reconfigure with changed Direct must swap to a new transport with Proxy == nil.
	s.Reconfigure(Config{Direct: true})
	rt4 := s.roundTripper()
	if rt4 == rt1 {
		t.Fatal("Reconfigure with changed Direct did not replace transport")
	}
	tr4, ok := rt4.(*http.Transport)
	if !ok || tr4.Proxy != nil {
		t.Fatalf("expected *http.Transport with nil Proxy when Direct=true, got %T", rt4)
	}
	if rt5 := s.roundTripper(); rt5 != rt4 {
		t.Fatalf("second call after Direct=true created another transport: %p != %p", rt5, rt4)
	}
}

func TestAccountServiceRoundTripperPrefersInjectedTransport(t *testing.T) {
	injected := stubRoundTripper{}
	s := &AccountService{transport: injected}
	if got := s.roundTripper(); got != injected {
		t.Fatalf("injected transport not preferred: got %T", got)
	}
	s.Reconfigure(Config{Direct: true})
	if got := s.roundTripper(); got != injected {
		t.Fatalf("injected transport lost after Reconfigure: got %T", got)
	}
}

func TestAccountServiceRoundTripperConcurrentReconfigure(t *testing.T) {
	s := &AccountService{cfg: Config{Direct: false}}
	var wg sync.WaitGroup
	for g := range 6 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 50 {
				if id%2 == 0 {
					s.Reconfigure(Config{Direct: i%2 == 0})
				} else {
					rt := s.roundTripper()
					if rt == nil {
						t.Error("roundTripper returned nil")
						return
					}
				}
			}
		}(g)
	}
	wg.Wait()
}
