package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	requestTimeout = 90 * time.Second
	fileTimeout    = 5 * time.Minute
	headerTimeout  = 30 * time.Second
	connsPerHost   = 6
	// MaxAnswer is the limit for everything but files.
	MaxAnswer = 32 << 20
)

// Client makes requests with the cookies of one login.
type Client struct {
	Jar *Jar
	// header goes to TikTok with every request: what the owner's own browser says about itself.
	header http.Header
	// own is for addresses we chose, files for those that came in a message, live for the live connection.
	own, files, live *http.Client
	// bare never has the cookies: TikTok's servers for uploads have a permission of their own.
	bare *http.Client

	mu    sync.Mutex
	until time.Time // no requests before this
}

// New makes a client. transport is for proxies and tests; nil is the normal way.
func New(jar *Jar, header http.Header, transport http.RoundTripper) *Client {
	c := &Client{Jar: jar, header: header}
	own, files := transport, transport
	if transport == nil {
		own, files = newTransport(nil), newTransport(publicOnly)
	}
	c.own = &http.Client{Transport: &session{c, own, true}, Timeout: requestTimeout}
	c.files = &http.Client{Transport: &session{c, files, true}, Timeout: fileTimeout, CheckRedirect: httpsOnly}
	c.live = &http.Client{Transport: &session{c, own, true}}
	c.bare = &http.Client{Transport: &session{c, own, false}, Timeout: fileTimeout}
	return c
}

func newTransport(control func(network, address string, _ syscall.RawConn) error) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second, Control: control}
	t.DialContext = dialer.DialContext
	t.MaxConnsPerHost, t.MaxIdleConnsPerHost = connsPerHost, connsPerHost
	t.ResponseHeaderTimeout = headerTimeout
	if control != nil {
		// Through a proxy the check would see only the proxy's address.
		t.Proxy = nil
	}
	return t
}

// publicOnly refuses addresses inside our own network. Whoever writes a message chooses the addresses in it.
func publicOnly(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	ip := ap.Addr().Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || sharedRange.Contains(ip) {
		return fmt.Errorf("%s is not a public address", ip)
	}
	return nil
}

var sharedRange = netip.MustParsePrefix("100.64.0.0/10")

func httpsOnly(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return errors.New("the file is not behind https")
	}
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	return nil
}

// IsTikTok reports whether a host belongs to tiktok.com. Only these get the cookies, as in a browser: TikTok's servers for
// files have other names, and their addresses are signed.
func IsTikTok(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "tiktok.com" || strings.HasSuffix(host, ".tiktok.com")
}

// session puts the cookies on a request, and takes back renewed ones. It sits below redirects, so every hop is checked.
type session struct {
	c       *Client
	next    http.RoundTripper
	cookies bool
}

func (s *session) RoundTrip(req *http.Request) (*http.Response, error) {
	trusted := s.cookies && IsTikTok(req.URL.Hostname()) && (req.URL.Scheme == "https" || req.URL.Scheme == "wss")
	req = req.Clone(req.Context())
	req.Header.Del("Cookie")
	if trusted {
		if cookies := s.c.Jar.Header(); cookies != "" {
			req.Header.Set("Cookie", cookies)
		}
	}
	for name, values := range s.c.header {
		if _, set := req.Header[name]; !set {
			req.Header[name] = values
		}
	}
	resp, err := s.next.RoundTrip(req)
	if err == nil && trusted {
		s.c.Jar.renew(resp.Cookies())
	}
	return resp, err
}

// Answer is what came back.
type Answer struct {
	Body []byte
	// Type is the Content-Type without its parameters.
	Type string
	// URL is where it came from after redirects.
	URL *url.URL
}

// Do makes a request to an address we chose. call names it in errors.
func (c *Client) Do(ctx context.Context, call, method, address string, header map[string]string, body []byte) (*Answer, error) {
	return c.do(ctx, c.own, call, method, address, header, body, MaxAnswer)
}

// Upload makes a request to one of TikTok's servers for uploads, without the cookies.
func (c *Client) Upload(ctx context.Context, call, method, address string, header map[string]string, body []byte) (*Answer, error) {
	return c.do(ctx, c.bare, call, method, address, header, body, MaxAnswer)
}

// File downloads a file whose address came in a message: https, public addresses, at most max bytes.
func (c *Client) File(ctx context.Context, address string, max int64) (*Answer, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("the address of the file is not https")
	}
	header := map[string]string{"Accept": "*/*", "Referer": "https://www.tiktok.com/"}
	return c.do(ctx, c.files, "file", http.MethodGet, address, header, nil, max)
}

func (c *Client) do(ctx context.Context, client *http.Client, call, method, address string, header map[string]string, body []byte, max int64) (*Answer, error) {
	if wait := c.Pause(); wait > 0 {
		return nil, &SlowDownError{wait}
	}
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", call, withoutAddress(err))
	}
	for name, value := range header {
		req.Header.Set(name, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", call, withoutAddress(err))
	}
	defer resp.Body.Close()
	if err := c.Check(call, resp); err != nil {
		// A server for files speaks about its address, which may have expired, and not about the login.
		if client != c.own && errors.Is(err, ErrSessionRefused) {
			err = &APIError{Call: call, Code: resp.StatusCode, Message: http.StatusText(resp.StatusCode)}
		}
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", call, withoutAddress(err))
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("%s: larger than %d MB", call, max>>20)
	}
	kind, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	return &Answer{Body: data, Type: strings.TrimSpace(kind), URL: resp.Request.URL}, nil
}

// withoutAddress removes the address from an error: it can hold signatures, and errors end up in logs.
func withoutAddress(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// Check turns the status of an answer into an error.
func (c *Client) Check(call string, resp *http.Response) error {
	if wait := pauseFor(resp); wait > 0 {
		c.mu.Lock()
		if until := time.Now().Add(wait); until.After(c.until) {
			c.until = until
		}
		c.mu.Unlock()
		return &SlowDownError{wait}
	}
	if resp.StatusCode == http.StatusUnauthorized && IsTikTok(resp.Request.URL.Hostname()) {
		return fmt.Errorf("%s: %w", call, ErrSessionRefused)
	}
	if resp.StatusCode >= 400 {
		return &APIError{Call: call, Code: resp.StatusCode, Message: http.StatusText(resp.StatusCode)}
	}
	return nil
}

// Pause is how long TikTok still wants no requests.
func (c *Client) Pause() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return max(time.Until(c.until), 0)
}

// Live is the HTTP client for the live connection: no time limit, same rules for cookies.
func (c *Client) Live() *http.Client { return c.live }
