package tikchat

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestParseCURL(t *testing.T) {
	for name, command := range map[string]string{
		"Chrome": `curl 'https://www.tiktok.com/messages' \
  -H 'accept: text/html' \
  -H 'accept-language: fr-FR,fr;q=0.9' \
  -b 'sessionid=abc; ttwid=1%7Cx; odd=it'\''s' \
  -H 'sec-ch-ua: "Chromium";v="149"' \
  -H 'user-agent: Mozilla/5.0 (X11)' --compressed`,
		"Firefox":       `curl 'https://www.tiktok.com/messages' --compressed -H 'User-Agent: Mozilla/5.0 (X11)' -H 'Accept-Language: fr-FR,fr;q=0.9' -H 'Sec-Ch-Ua: "Chromium";v="149"' -H $'Cookie: sessionid=abc; ttwid=1%7Cx; odd=it\u0027s'`,
		"Windows lines": "curl 'https://www.tiktok.com/messages' \\\r\n -H 'accept-language: fr-FR,fr;q=0.9' \\\r\n --cookie \"sessionid=abc; ttwid=1%7Cx; odd=it's\" -H 'sec-ch-ua: \"Chromium\";v=\"149\"' \\\r\n -A 'Mozilla/5.0 (X11)'",
	} {
		t.Run(name, func(t *testing.T) {
			s, err := ParseCURL(command)
			if err != nil {
				t.Fatal(err)
			}
			equal(t, "session", s, Session{Cookies: "sessionid=abc; ttwid=1%7Cx; odd=it's", Headers: map[string]string{
				"User-Agent": "Mozilla/5.0 (X11)", "Accept-Language": "fr-FR,fr;q=0.9", "Sec-Ch-Ua": `"Chromium";v="149"`,
			}})
		})
	}
	for command, want := range map[string]string{
		"hello":                             "does not start with curl",
		"":                                  "does not start with curl",
		"curl 'https://www.tiktok.com/":     "cut off",
		"curl https://x -H 'User-Agent: x'": "no cookies",
		"curl https://x -b 'ttwid=1' -A x":  "sessionid is missing",
		"curl https://x -b 'sessionid=verysecret' -A x":    "ttwid is missing",
		"curl https://x -b 'sessionid=verysecret;ttwid=1'": "no User-Agent",
	} {
		_, err := ParseCURL(command)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", command, err, want)
		}
		if err != nil && strings.Contains(err.Error(), "verysecret") {
			t.Error("the cookie is in the error")
		}
	}
}

func TestLogin(t *testing.T) {
	f := newFake(t)
	c, err := Login(t.Context(), testSession(), Options{Transport: f})
	if err != nil {
		t.Fatal(err)
	}
	self, err := c.Self(t.Context())
	equal(t, "self", self, User{ID: me, Username: "me.test", Name: "Me", AvatarURL: "https://p16.example.com/me.webp"})
	if err != nil {
		t.Fatal(err)
	}
	r := f.only("/messages") // once for both
	equal(t, "host", r.Host, "www.tiktok.com")
	equal(t, "cookies", r.Header.Get("Cookie"), testSession().Cookies)
	equal(t, "browser", r.Header.Get("User-Agent"), testSession().Headers["User-Agent"])
}

func TestPageRefusals(t *testing.T) {
	login := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://www.tiktok.com/login?x=1", http.StatusFound)
	}
	nobody := strings.Replace(pageHTML(""), `"uid":"`+me+`"`, `"uid":""`, 1)
	for name, test := range map[string]struct {
		handler  http.HandlerFunc
		requests int
		check    func(error) bool
	}{
		"redirect to the login": {login, 1, func(err error) bool { return errors.Is(err, ErrSessionRefused) }},
		"nobody logged in":      {text200(nobody), 1, func(err error) bool { return errors.Is(err, ErrSessionRefused) }},
		"401":                   {status(401), 1, func(err error) bool { return errors.Is(err, ErrSessionRefused) }},
		"403": {status(403), 1, func(err error) bool {
			_, ok := errors.AsType[*APIError](err)
			return ok && !errors.Is(err, ErrSessionRefused)
		}},
		"429":            {status(429), 1, func(err error) bool { _, ok := errors.AsType[*SlowDownError](err); return ok }},
		"never any data": {text200("<html>please wait</html>"), 4, func(err error) bool { return errors.Is(err, errNoData) }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.on("/login", text200("<html>log in</html>"))
			f.on("/messages", test.handler)
			_, err := f.client().Self(t.Context())
			if err == nil || !test.check(err) {
				t.Errorf("error: %v", err)
			}
			equal(t, "requests", len(f.to("/messages")), test.requests)
		})
	}
}

func TestPageWithoutDataIsTriedAgain(t *testing.T) {
	f := newFake(t)
	f.on("/messages", func(w http.ResponseWriter, r *http.Request) {
		if len(f.to("/messages")) < 3 {
			text200("<html></html>")(w, r)
			return
		}
		text200(pageHTML(""))(w, r)
	})
	if _, err := f.client().Self(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestServersOfThePage(t *testing.T) {
	for domains, want := range map[string][2]string{
		`"imApi":"https://im-api-va.tiktok.com","imFrontier":"wss://im-ws-va.tiktok.com/ws/v2"`: {"https://im-api-va.tiktok.com", "wss://im-ws-va.tiktok.com/ws/v2"},
		`"imApi":"https://im-api-va.tiktok.com/","imFrontier":"wss://im-ws-va.tiktok.com"`:      {"https://im-api-va.tiktok.com", "wss://im-ws-va.tiktok.com/ws/v2"},
		`"other":""`: {defaultAPI, defaultLive},
		// The cookies go to these servers, so they must be TikTok's.
		`"imApi":"https://tiktok.com.example.com","imFrontier":"wss://example.com/ws"`:              {defaultAPI, defaultLive},
		`"imApi":"http://im-api-va.tiktok.com","imFrontier":"ws://im-ws-va.tiktok.com/ws/v2"`:       {defaultAPI, defaultLive},
		`"imApi":"https://a@im-api-va.tiktok.com","imFrontier":"wss://im-ws-va.tiktok.com:1/ws/v2"`: {defaultAPI, defaultLive},
	} {
		p, err := parsePage([]byte(pageHTML(domains)))
		if err != nil {
			t.Fatal(err)
		}
		equal(t, domains, [2]string{p.api, p.live}, want)
	}
}

func TestBrokenPagesAreErrors(t *testing.T) {
	good := pageHTML("")
	for _, html := range []string{"", good[:60], good[:200], strings.Replace(good, `"region"`, `region`, 1), strings.Replace(good, `"wid":"9990000000000000042"`, `"wid":""`, 1)} {
		if _, err := parsePage([]byte(html)); err == nil {
			t.Errorf("no error for %.80q", html)
		}
	}
}

func TestRenewedCookies(t *testing.T) {
	f := newFake(t)
	f.on("/messages", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "msToken", Value: "token-2"})
		http.SetCookie(w, &http.Cookie{Name: "sessionid", Value: "", MaxAge: -1})
		text200(pageHTML(""))(w, nil)
	})
	c := f.client()
	var saved []Session
	c.opts.OnSession = func(s Session) { saved = append(saved, s) }
	if _, err := c.Self(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || !strings.Contains(saved[0].Cookies, "msToken=token-2") || !strings.Contains(saved[0].Cookies, "sessionid=secret-session") {
		t.Errorf("saved: %v", saved)
	}
	equal(t, "session", c.Session(), saved[0])
}

func TestWaitingEndsWithTheContext(t *testing.T) {
	f := newFake(t)
	f.on("/messages", text200("no data"))
	c := f.client()
	c.pageRetry = time.Hour
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, err := c.Self(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error: %v", err)
	}
}
