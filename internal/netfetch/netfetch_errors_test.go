package netfetch

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchFailures(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/hang":
			<-stop
		case "/short":
			w.Header().Set("Content-Length", "100")
			w.Write([]byte("less"))
		}
	}))
	defer srv.Close()
	defer close(stop)
	f := New(Policy{AllowNetwork: true, AllowedHosts: []string{" ", "127.0.0.1"}})
	for path, want := range map[string]string{"/loop": "redirects", "/short": "EOF"} {
		if _, err := f.Fetch(srv.URL + path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error with %q", path, err, want)
		}
	}
	if _, err := f.Fetch("http://[::1"); err == nil {
		t.Error("a malformed URI must be an error")
	}
	// The server never answers, so the limit ends the request however long
	// anything else takes.
	quick := New(Policy{AllowNetwork: true, Timeout: time.Millisecond})
	if _, err := quick.Fetch(srv.URL + "/hang"); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("/hang: %v", err)
	}
}

// Two requests for one URI at the same time: both get the answer that came
// first (F&O 3.1 §2.1.2, a resource is stable during a run).
func TestConcurrentFetchIsStable(t *testing.T) {
	var hits atomic.Int32
	var both sync.WaitGroup
	both.Add(2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		both.Done()
		both.Wait() // neither is answered before both have asked
		w.Write([]byte{byte('0' + n)})
	}))
	defer srv.Close()
	f := New(Policy{AllowNetwork: true})
	got := make([]string, 2)
	var wg sync.WaitGroup
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r, err := f.Fetch(srv.URL); err == nil {
				got[i] = string(r.Body)
			}
		}()
	}
	wg.Wait()
	if got[0] == "" || got[0] != got[1] {
		t.Errorf("answers %q", got)
	}
}
