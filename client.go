// Package tikchat uses TikTok's chat as its website does, with one personal account: it reads the chats, receives what happens
// in them, and sends.
//
// It is unofficial. TikTok can change its website, or restrict an account that uses programs like this.
package tikchat

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/panoti/tikchat-go/internal/pb"
	"github.com/panoti/tikchat-go/internal/web"
	"github.com/panoti/tikchat-go/internal/wire"
)

// Options are all optional.
type Options struct {
	// OnSession is called with the new session whenever TikTok renews the cookies, which is often. Calls come one at a time.
	// It must not use the client, which waits for it.
	OnSession func(Session)
	// TimeZone is the one of the browser, such as "Europe/Paris".
	TimeZone string
	// Logger gets no cookies, names or messages. IDs only at debug level.
	Logger *slog.Logger
	// Transport is for a proxy. With it, addresses of files are not checked for being public.
	Transport http.RoundTripper
}

// Client is one logged-in account. Its methods can be used at the same time.
type Client struct {
	opts Options
	log  *slog.Logger
	web  *web.Client

	headers   map[string]string
	sessionMu sync.Mutex

	pageMu   sync.Mutex
	lastPage *page
	pageTime time.Time

	sequence atomic.Uint64

	sendMu   sync.Mutex
	lastSend time.Time

	// Shorter in tests.
	pageRetry, pageGap, sendGap, redial time.Duration
}

// Login checks a session and makes a client for it. It is the only request it makes.
func Login(ctx context.Context, session Session, opts Options) (*Client, error) {
	c, err := newClient(session, opts)
	if err != nil {
		return nil, err
	}
	if _, err := c.page(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

func newClient(session Session, opts Options) (*Client, error) {
	if err := session.check(); err != nil {
		return nil, err
	}
	c := &Client{
		opts: opts, log: opts.Logger, headers: session.Headers,
		pageRetry: 600 * time.Millisecond, pageGap: 300 * time.Millisecond, sendGap: time.Second, redial: 5 * time.Second,
	}
	if c.log == nil {
		c.log = slog.New(slog.DiscardHandler)
	}
	c.sequence.Store(10000)
	header := http.Header{}
	for name, value := range session.Headers {
		header.Set(name, value)
	}
	c.web = web.New(web.NewJar(session.Cookies, c.renewed), header, opts.Transport)
	return c, nil
}

func (c *Client) renewed() {
	if c.opts.OnSession == nil {
		return
	}
	c.sessionMu.Lock()
	defer c.sessionMu.Unlock()
	c.opts.OnSession(c.Session())
}

// Session is the login as it is now.
func (c *Client) Session() Session {
	return Session{Cookies: c.web.Jar.Header(), Headers: c.headers}
}

// Self is the account that is logged in.
func (c *Client) Self(ctx context.Context) (User, error) {
	p, err := c.page(ctx)
	if err != nil {
		return User{}, err
	}
	return p.self, nil
}

func (c *Client) language() string {
	tag, _, _ := strings.Cut(c.headers["Accept-Language"], ",")
	tag, _, _ = strings.Cut(tag, "-")
	if tag == "" {
		return "en"
	}
	return tag
}

// call is one request to the chat server. With proof it also gets what TikTok wants to see before it sends something.
func (c *Client) call(ctx context.Context, name, path string, kind, inbox uint64, body *pb.Body, proof bool) (*pb.ResponseBody, error) {
	p, err := c.page(ctx)
	if err != nil {
		return nil, err
	}
	address := p.api + path
	header := map[string]string{
		"Accept":         "application/x-protobuf",
		"Content-Type":   "application/x-protobuf",
		"Cache-Control":  "no-cache",
		"Origin":         "https://www.tiktok.com",
		"Referer":        "https://www.tiktok.com/",
		"Sec-Fetch-Site": "same-site",
		"Sec-Fetch-Mode": "cors",
		"Sec-Fetch-Dest": "empty",
	}
	r := wire.Request{Type: kind, Sequence: c.sequence.Add(1), Inbox: inbox, Body: body}
	query := ""
	if proof {
		if r.Proof, err = wire.NewProof(http.MethodPost, address); err != nil {
			return nil, err
		}
		header["tt-ticket-guard-public-key"] = r.Proof.PublicKey
		header["tt-ticket-guard-version"] = "2"
		header["tt-ticket-guard-iteration-version"] = "0"
		header["tt-ticket-guard-web-version"] = "1"
		query = "?" + url.Values{
			"aid": {wire.AppID}, "version_code": {"1.0.0"}, "app_name": {"tiktok_web"}, "device_platform": {"web_pc"},
			"ztca-version": {"1"}, "ztca-dpop": {r.Proof.Token}, "msToken": {c.web.Jar.Get("msToken")},
		}.Encode()
	}
	data, err := r.Encode(wire.Browser{
		DeviceID: p.deviceID, Region: p.region, Language: c.language(), TimeZone: c.opts.TimeZone,
		UserAgent: c.headers["User-Agent"], VerifyFP: c.web.Jar.Get("s_v_web_id"), MsToken: c.web.Jar.Get("msToken"),
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	c.log.Debug("request", "call", name, "bytes", len(data))
	answer, err := c.web.Do(ctx, name, http.MethodPost, address+query, header, data)
	if err != nil {
		if errors.Is(err, ErrSessionRefused) {
			c.forgetPage()
		}
		return nil, err
	}
	return wire.Decode(name, answer.Body)
}

// newID makes a random UUID (version 4).
func newID() string {
	var b [16]byte
	rand.Read(b[:]) // never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
