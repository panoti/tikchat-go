package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// routes sends every request to one test server, whatever its host.
type routes struct{ s *httptest.Server }

func (r routes) RoundTrip(req *http.Request) (*http.Response, error) {
	to := req.Clone(req.Context())
	to.Host = req.URL.Host
	to.URL.Scheme, to.URL.Host = "http", strings.TrimPrefix(r.s.URL, "http://")
	resp, err := r.s.Client().Transport.RoundTrip(to)
	if resp != nil {
		resp.Request = req
	}
	return resp, err
}

func client(t *testing.T, h http.HandlerFunc) *Client {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return New(NewJar("sessionid=secret; msToken=1", nil), http.Header{"User-Agent": {"Test"}}, routes{s})
}

func get(t *testing.T, c *Client, address string) (*Answer, error) {
	return c.Do(t.Context(), "test", http.MethodGet, address, nil, nil)
}

func TestWhoGetsTheCookies(t *testing.T) {
	var got []string
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "Test" {
			t.Error("a request without the browser's name")
		}
		if r.Header.Get("Cookie") != "" {
			got = append(got, r.Host+r.URL.Path)
		}
		// Nobody but TikTok may change the cookies.
		http.SetCookie(w, &http.Cookie{Name: "from", Value: strings.ReplaceAll(r.Host, ".", "-")})
		if r.URL.Path == "/away" {
			http.Redirect(w, r, "https://tiktok.com.example.com/landed", http.StatusFound)
		}
	})
	for _, host := range []string{"https://example.com", "https://nottiktok.com", "https://tiktok.com.example.com", "https://p16.tiktokcdn.com", "http://www.tiktok.com"} {
		if _, err := get(t, c, host+"/"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.Upload(t.Context(), "upload", http.MethodPost, "https://vod.tiktok.com/", nil, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 || c.Jar.Get("from") != "" {
		t.Errorf("the cookies went to %v, and were changed by %q", got, c.Jar.Get("from"))
	}
	for _, address := range []string{"https://www.tiktok.com/a", "https://IM-API.TikTok.com/b", "https://www.tiktok.com/away"} {
		if _, err := get(t, c, address); err != nil {
			t.Fatal(err)
		}
	}
	if want := "www.tiktok.com/a IM-API.TikTok.com/b www.tiktok.com/away"; strings.Join(got, " ") != want {
		t.Errorf("the cookies went to %v, want %s", got, want)
	}
	if c.Jar.Get("from") != "www-tiktok-com" {
		t.Errorf("changed by %q", c.Jar.Get("from"))
	}
}

func TestPause(t *testing.T) {
	var requests atomic.Int32
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Retry-After", "20")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	for _, try := range []func() error{
		func() error { _, err := get(t, c, "https://www.tiktok.com/"); return err },
		func() error { _, err := get(t, c, "https://www.tiktok.com/other"); return err },
		func() error { _, err := c.File(t.Context(), "https://p16.example.com/", 10); return err },
	} {
		slow, ok := errors.AsType[*SlowDownError](try())
		if !ok || slow.Wait > 20*time.Second || slow.Wait < 15*time.Second {
			t.Errorf("error: %v", slow)
		}
	}
	if requests.Load() != 1 {
		t.Errorf("%d requests, want 1", requests.Load())
	}
}

func TestPauseFor(t *testing.T) {
	later := time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)
	for _, test := range []struct {
		status   int
		header   string
		min, max time.Duration
	}{
		{429, "", defaultPause, defaultPause}, {429, "5", 5 * time.Second, 5 * time.Second}, {429, "0", defaultPause, defaultPause},
		{429, "-5", defaultPause, defaultPause}, {429, "soon", defaultPause, defaultPause}, {429, "99999999999999", maxPause, maxPause},
		{429, "999999999", maxPause, maxPause}, {429, later, 55 * time.Second, time.Minute},
		{503, "7", 7 * time.Second, 7 * time.Second}, {503, "", 0, 0}, {200, "7", 0, 0}, {500, "7", 0, 0},
	} {
		got := pauseFor(&http.Response{StatusCode: test.status, Header: http.Header{"Retry-After": {test.header}}})
		if got < test.min || got > test.max {
			t.Errorf("%d %q: %s", test.status, test.header, got)
		}
	}
}

func TestLimits(t *testing.T) {
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hang":
			<-r.Context().Done()
		case "/cut":
			w.Header().Set("Content-Length", "100")
			io.WriteString(w, "half")
		default:
			io.WriteString(w, "0123456789")
		}
	})
	if a, err := c.File(t.Context(), "https://x.example.com/", 10); err != nil || len(a.Body) != 10 {
		t.Errorf("just small enough: %v", err)
	}
	if _, err := c.File(t.Context(), "https://x.example.com/", 9); err == nil {
		t.Error("too large, and no error")
	}
	if _, err := get(t, c, "https://www.tiktok.com/cut?secret=1"); err == nil {
		t.Error("cut off, and no error")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := c.Do(ctx, "test", http.MethodGet, "https://www.tiktok.com/hang?secret=1", nil, nil)
	if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "secret") {
		t.Errorf("error: %v", err)
	}
	for _, h := range []*http.Client{c.own, c.files, c.bare} {
		if h.Timeout == 0 {
			t.Error("a client without a time limit")
		}
	}
}

func TestFilesAreNotReadFromOurNetwork(t *testing.T) {
	for address, ok := range map[string]bool{
		"127.0.0.1:80": false, "10.1.2.3:443": false, "192.168.1.1:443": false, "172.16.0.1:443": false, "169.254.169.254:80": false, "100.64.1.1:443": false,
		"0.0.0.0:80": false, "[::1]:80": false, "[fd00::1]:80": false, "[fe80::1]:80": false, "[::ffff:127.0.0.1]:80": false, "224.0.0.1:80": false, "nonsense": false,
		"8.8.8.8:443": true, "[2606:4700::1111]:443": true,
	} {
		if err := publicOnly("tcp", address, nil); (err == nil) != ok {
			t.Errorf("%s: %v", address, err)
		}
	}
	// And the real client uses it.
	reached := false
	s := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer s.Close()
	if _, err := New(NewJar("", nil), nil, nil).File(t.Context(), s.URL, 10); err == nil || !strings.Contains(err.Error(), "not a public address") || reached {
		t.Errorf("error: %v", err)
	}
}

func TestRedirectsOfFiles(t *testing.T) {
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		to := map[string]string{"/plain": "http://x.example.com/", "/loop": "https://x.example.com/loop"}[r.URL.Path]
		http.Redirect(w, r, to, http.StatusFound)
	})
	for _, path := range []string{"/plain", "/loop"} {
		if _, err := c.File(t.Context(), "https://x.example.com"+path, 10); err == nil {
			t.Errorf("%s: no error", path)
		}
	}
}

func TestJar(t *testing.T) {
	changes := 0
	j := NewJar(" a=1; b=x=y;; c ; =d; e=", func() { changes++ })
	if got := j.Header(); got != "a=1; b=x=y; e=" {
		t.Errorf("header: %s", got)
	}
	j.renew([]*http.Cookie{{Name: "a", Value: "1"}, {Name: "b", Value: ""}, {Name: "b", Value: "z", MaxAge: -1}})
	if changes != 0 || j.Get("b") != "x=y" {
		t.Errorf("%d changes, b=%s", changes, j.Get("b"))
	}
	j.renew([]*http.Cookie{{Name: "a", Value: "2"}, {Name: "f", Value: "3"}})
	if changes != 1 || j.Header() != "a=2; b=x=y; e=; f=3" {
		t.Errorf("%d changes: %s", changes, j.Header())
	}
	var all sync.WaitGroup
	for range 20 {
		all.Go(func() { j.renew([]*http.Cookie{{Name: "a", Value: "2"}}); j.Header() })
	}
	all.Wait()
}
