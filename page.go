package tikchat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/panoti/tikchat-go/internal/web"
)

const (
	pageURL = "https://www.tiktok.com/messages"
	// What is taken from the page belongs to the browser and the account, so it is good for long.
	pageLife = 6 * time.Hour
	// Servers used if the page names none.
	defaultAPI  = "https://im-api-sg.tiktok.com"
	defaultLive = "wss://im-ws-sg.tiktok.com/ws/v2"
)

// page is what TikTok's page for messages says: who is logged in, and which servers this account has. Asking the servers of
// another region brings an empty list and no error.
type page struct {
	self      User
	deviceID  string
	region    string
	api, live string
}

// page loads the page, or returns the one from before.
func (c *Client) page(ctx context.Context) (*page, error) {
	c.pageMu.Lock()
	defer c.pageMu.Unlock()
	if c.lastPage != nil && time.Since(c.pageTime) < pageLife {
		return c.lastPage, nil
	}
	var p *page
	var err error
	// Every third time or so TikTok sends the page without its data. More tries make that worse, so they are few and slow.
	for try := range 4 {
		if try > 0 {
			if err := sleep(ctx, c.pageRetry<<try+rand.N(c.pageRetry)); err != nil {
				return nil, err
			}
		}
		p, err = c.loadPage(ctx)
		if !errors.Is(err, errNoData) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	c.lastPage, c.pageTime = p, time.Now()
	return p, nil
}

// forgetPage makes the next call look again who is logged in.
func (c *Client) forgetPage() {
	c.pageMu.Lock()
	defer c.pageMu.Unlock()
	c.lastPage = nil
}

var errNoData = errors.New("TikTok's page for messages came without its data")

func (c *Client) loadPage(ctx context.Context) (*page, error) {
	answer, err := c.web.Do(ctx, "page", http.MethodGet, pageURL, map[string]string{
		"Accept":                    "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Sec-Fetch-Site":            "none",
		"Sec-Fetch-Mode":            "navigate",
		"Sec-Fetch-User":            "?1",
		"Sec-Fetch-Dest":            "document",
		"Upgrade-Insecure-Requests": "1",
	}, nil)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(answer.URL.Path, "/login") {
		return nil, fmt.Errorf("page: %w", ErrSessionRefused)
	}
	return parsePage(answer.Body)
}

func parsePage(html []byte) (*page, error) {
	_, rest, ok := bytes.Cut(html, []byte(`id="__UNIVERSAL_DATA_FOR_REHYDRATION__"`))
	if !ok {
		return nil, errNoData
	}
	_, rest, ok = bytes.Cut(rest, []byte(">"))
	data, _, closed := bytes.Cut(rest, []byte("</script>"))
	if !ok || !closed {
		return nil, errNoData
	}
	var scope struct {
		Default struct {
			App struct {
				WID    string `json:"wid"`
				Region string `json:"region"`
				User   *struct {
					UID      string   `json:"uid"`
					UniqueID string   `json:"uniqueId"`
					NickName string   `json:"nickName"`
					Avatar   []string `json:"avatarUri"`
				} `json:"user"`
			} `json:"webapp.app-context"`
			Biz struct {
				Domains struct {
					API  string `json:"imApi"`
					Live string `json:"imFrontier"`
				} `json:"domains"`
			} `json:"webapp.biz-context"`
		} `json:"__DEFAULT_SCOPE__"`
	}
	if err := json.Unmarshal(data, &scope); err != nil {
		return nil, fmt.Errorf("unreadable data in TikTok's page for messages: %w", err)
	}
	app := scope.Default.App
	if app.User == nil || app.User.UID == "" {
		return nil, fmt.Errorf("page: nobody is logged in: %w", ErrSessionRefused)
	}
	if app.WID == "" {
		return nil, errors.New("TikTok's page for messages has no device ID")
	}
	p := &page{
		self:     User{ID: app.User.UID, Username: app.User.UniqueID, Name: app.User.NickName},
		deviceID: app.WID, region: app.Region, api: defaultAPI, live: defaultLive,
	}
	if len(app.User.Avatar) > 0 {
		p.self.AvatarURL = app.User.Avatar[0]
	}
	if u := tiktokURL(scope.Default.Biz.Domains.API, "https"); u != nil {
		p.api = "https://" + u.Host
	}
	if u := tiktokURL(scope.Default.Biz.Domains.Live, "wss"); u != nil {
		if u.Path == "" || u.Path == "/" {
			u.Path = "/ws/v2"
		}
		p.live = "wss://" + u.Host + u.Path
	}
	return p, nil
}

// tiktokURL is nil unless the address is one of TikTok's.
func tiktokURL(address, scheme string) *url.URL {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != scheme || u.User != nil || u.Port() != "" || !web.IsTikTok(u.Hostname()) {
		return nil
	}
	return u
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
