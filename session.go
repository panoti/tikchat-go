package tikchat

import (
	"errors"
	"fmt"
	"strings"

	"github.com/panoti/tikchat-go/internal/web"
)

// Session is a login: full access to the account. Keep it secret and save it every time [Options.OnSession] brings a new one.
type Session struct {
	// Cookies is the Cookie header for tiktok.com.
	Cookies string `json:"cookies"`
	// Headers are what the browser of the login says about itself: User-Agent, Accept-Language and the sec-ch-ua ones.
	Headers map[string]string `json:"headers"`
}

// browserHeaders are the ones a Session keeps.
var browserHeaders = []string{"User-Agent", "Accept-Language", "Sec-Ch-Ua", "Sec-Ch-Ua-Mobile", "Sec-Ch-Ua-Platform"}

// NewSession makes a Session from the headers of a request that a logged-in browser made to tiktok.com. Names may be in any
// case, and headers that are not needed are left out.
func NewSession(headers map[string]string) (Session, error) {
	s := Session{Headers: map[string]string{}}
	for name, value := range headers {
		value = strings.TrimSpace(value)
		if strings.EqualFold(name, "Cookie") {
			s.Cookies = value
		}
		for _, keep := range browserHeaders {
			if strings.EqualFold(name, keep) && value != "" {
				s.Headers[keep] = value
			}
		}
	}
	return s, s.check()
}

func (s Session) check() error {
	jar := web.NewJar(s.Cookies, nil)
	switch {
	case s.Cookies == "":
		return errors.New("the request has no cookies: copy one to www.tiktok.com from a browser where you are logged in")
	case jar.Get("sessionid") == "":
		return errors.New("the cookies have no login (sessionid is missing): log in to TikTok in that browser first")
	case jar.Get("ttwid") == "":
		return errors.New("the cookies are not complete (ttwid is missing): copy a request to www.tiktok.com")
	case s.Headers["User-Agent"] == "":
		return errors.New("the request has no User-Agent")
	}
	return nil
}

// ParseCURL makes a Session from what a browser copies with "Copy as cURL" (on Windows: "Copy as cURL (bash)").
func ParseCURL(command string) (Session, error) {
	words, err := shellWords(command)
	if err != nil {
		return Session{}, err
	}
	if len(words) == 0 || words[0] != "curl" {
		return Session{}, errors.New(`this is not a "Copy as cURL" text: it does not start with curl`)
	}
	headers := map[string]string{}
	for i := 1; i < len(words)-1; i++ {
		value := words[i+1]
		switch words[i] {
		case "-H", "--header":
			name, v, ok := strings.Cut(value, ":")
			if ok {
				headers[name] = v
			}
		case "-b", "--cookie":
			headers["Cookie"] = value
		case "-A", "--user-agent":
			headers["User-Agent"] = value
		default:
			continue
		}
		i++
	}
	return NewSession(headers)
}

// shellWords splits a command as a POSIX shell does, with $'...' as browsers write it. It runs nothing.
func shellWords(s string) ([]string, error) {
	var words []string
	var word strings.Builder
	in := false // inside a word
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if in {
				words = append(words, word.String())
				word.Reset()
			}
			in = false
		case c == '\\' && i+1 < len(s):
			i++
			if s[i] == '\n' {
				continue
			}
			if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
				i++
				continue
			}
			in = true
			word.WriteByte(s[i])
		case c == '\'' || c == '"' || c == '$' && i+1 < len(s) && s[i+1] == '\'':
			escapes := c != '\''
			if c == '$' {
				i++
				c = '\''
			}
			dollar := escapes && c == '\''
			in = true
			for i++; ; i++ {
				if i >= len(s) {
					return nil, errors.New("the text is cut off: a quote is not closed")
				}
				if s[i] == c {
					break
				}
				if s[i] == '\\' && escapes && i+1 < len(s) {
					i++
					switch {
					case dollar && s[i] == 'n':
						word.WriteByte('\n')
					case dollar && s[i] == 'u' && i+4 < len(s):
						var r rune
						if _, err := fmt.Sscanf(s[i+1:i+5], "%04x", &r); err != nil {
							return nil, errors.New("the text has a broken \\u")
						}
						word.WriteRune(r)
						i += 4
					default:
						word.WriteByte(s[i])
					}
					continue
				}
				word.WriteByte(s[i])
			}
		default:
			in = true
			word.WriteByte(c)
		}
	}
	if in {
		words = append(words, word.String())
	}
	return words, nil
}
