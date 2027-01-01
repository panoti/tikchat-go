package tikchat

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/panoti/tikchat-go/internal/pb"
)

// listen starts to listen and returns the events.
func listen(t *testing.T, c *Client) (events chan Event, done chan error) {
	events, done = make(chan Event, 100), make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go func() { done <- c.Listen(ctx, func(e Event) { events <- e }) }()
	return events, done
}

func next(t *testing.T, events chan Event) Event {
	t.Helper()
	select {
	case e := <-events:
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return nil
	}
}

func TestListen(t *testing.T) {
	f := newFake(t)
	events, _ := listen(t, f.client())
	equal(t, "first", next(t, events), Connected{})

	r := f.only("/ws/v2")
	equal(t, "host", r.Host, "im-ws-test.tiktok.com")
	equal(t, "ttwid", r.Query.Get("ttwid"), "1|abc")
	equal(t, "key", r.Query.Get("access_key"), "d9d30da72782bb75fcbe1fc32824808b")
	equal(t, "cookies", r.Header.Get("Cookie"), testSession().Cookies)
	equal(t, "origin", r.Header.Get("Origin"), "https://www.tiktok.com")

	f.live <- []byte("\xff\xffnot a frame") // is skipped
	f.live <- nil
	f.push(pushed(people, body(9990000000000000101, `{"aweType":0,"text":"plain"}`)), false)
	f.push(pushed(people, body(9990000000000000102, `{"aweType":0,"text":"`+strings.Repeat("packed ", 20000)+`"}`)), true)
	if m := next(t, events).(NewMessage); m.Text != "plain" || m.ChatID != people || m.SenderID != friend {
		t.Errorf("message: %+v", m)
	}
	if m := next(t, events).(NewMessage); len(m.Text) != 140000 {
		t.Errorf("%d bytes of text", len(m.Text))
	}
	// Larger than what the WebSocket library takes by default.
	f.push(pushed(people, body(9990000000000000103, `{"aweType":0,"text":"`+strings.Repeat("0123456789", 10000)+`"}`)), false)
	if m := next(t, events).(NewMessage); len(m.Text) != 100000 {
		t.Errorf("%d bytes of text", len(m.Text))
	}
}

func TestListenConnectsAgain(t *testing.T) {
	f := newFake(t)
	events, done := listen(t, f.client())
	next(t, events)
	f.mu.Lock()
	old := f.live
	f.live = make(chan []byte, 10)
	f.mu.Unlock()
	close(old)
	if d, ok := next(t, events).(Disconnected); !ok || d.Err == nil || d.Retry <= 0 {
		t.Errorf("event: %+v", d)
	}
	equal(t, "then", next(t, events), Connected{})

	f.on("/ws/v2", status(500))
	close(f.live)
	for range 3 {
		if d, ok := next(t, events).(Disconnected); !ok || strings.Contains(d.Err.Error(), "access_key") {
			t.Errorf("event: %+v", d)
		}
	}
	f.on("/ws/v2", status(401))
	for {
		select {
		case <-events:
			continue
		case err := <-done:
			if !errors.Is(err, ErrSessionRefused) {
				t.Errorf("error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("it goes on with a refused login")
		}
		break
	}
}

func TestListenEndsWithTheContext(t *testing.T) {
	f := newFake(t)
	ctx, cancel := context.WithCancel(t.Context())
	err := f.client().Listen(ctx, func(Event) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error: %v", err)
	}
}

func TestEvents(t *testing.T) {
	change := func(edits string) string {
		return `{"UserId":` + friend + `,"ServerMessageId":"999","Modifys":[` + edits + `]}`
	}
	heart := change(`{"Op":0,"Key":"e:❤️"},{"Op":0,"Key":"e:heart"}`)
	for name, test := range map[string]struct {
		r    *pb.Response
		want string
	}{
		"reaction":      {pushed(people, body(1, `{}`, "s:property_modify", heart)), "[{ChatID:" + people + " MessageID:999 UserID:" + friend + " Emoji:❤️ Removed:false}]"},
		"reaction gone": {pushed(people, body(1, `{}`, "s:property_modify", change(`{"Op":1,"Key":"e:😀"}`))), "[{ChatID:" + people + " MessageID:999 UserID:" + friend + " Emoji:😀 Removed:true}]"},
		"only a name":   {pushed(people, body(1, `{}`, "s:property_modify", change(`{"Op":0,"Key":"e:rare"}`))), "[{ChatID:" + people + " MessageID:999 UserID:" + friend + " Emoji:rare Removed:false}]"},
		"other change":  {pushed(people, body(1, `{"aweType":0,"text":"x"}`, "s:property_modify", change(`{"Op":0,"Key":"x:1"}`))), "[]"},
		"property": {&pb.Response{Type: new(uint64(705)), Body: &pb.ResponseBody{Property: &pb.PropertyNotice{ConversationId: new(people), Tags: []*pb.Tag{{Key: new("s:property_modify"), Value: []byte(heart)}}}}},
			"[{ChatID:" + people + " MessageID:999 UserID:" + friend + " Emoji:❤️ Removed:false}]"},
		"recall":        {pushed(people, body(1, `{}`, "s:recall_uid", friend, "s:server_message_id", "999")), "[{ChatID:" + people + " MessageID:999 UserID:" + friend + "}]"},
		"recall of 0":   {pushed(people, body(1, `{}`, "s:recall_uid", friend)), "[]"},
		"hidden":        {pushed(people, body(1, `{"command_type":2,"conversation_id":"`+group+`","message_id":9007199254740993}`)), "[{ChatID:" + group + " MessageID:9007199254740993}]"},
		"hidden here":   {pushed(people, body(1, `{"command_type":2,"message_id":42}`)), "[{ChatID:" + people + " MessageID:42}]"},
		"command":       {pushed(people, body(1, `{"command_type":1}`)), "[]"},
		"group event":   {pushed(group, body(0, `{"aweType":100103}`)), "[{ChatID:" + people + "}]"},
		"seen":          {&pb.Response{Type: new(uint64(501)), Body: &pb.ResponseBody{Seen: &pb.SeenNotice{ConversationId: new(people), UserId: new(parseID(friend)), Index: new(uint64(5)), ServerId: new(uint64(999))}}}, "[{ChatID:" + people + " UserID:" + friend + " MessageID:999 Index:5}]"},
		"seen, no one":  {&pb.Response{Type: new(uint64(501)), Body: &pb.ResponseBody{Seen: &pb.SeenNotice{ConversationId: new(people)}}}, "[]"},
		"typing":        {&pb.Response{Type: new(uint64(510)), Body: &pb.ResponseBody{Typing: &pb.TypingNotice{ConversationId: new(people), Sender: new(parseID(friend))}}}, "[{ChatID:" + people + " UserID:" + friend + "}]"},
		"typing, empty": {&pb.Response{Type: new(uint64(510))}, "[]"},
		"another kind":  {&pb.Response{Type: new(uint64(4))}, "[]"},
		"nothing":       {nil, "[]"},
	} {
		equal(t, name, fmt.Sprintf("%+v", eventsFrom(test.r, me)), test.want)
	}
	// A message that does not say its chat is in the one of the frame.
	b := body(1, `{"aweType":0,"text":"x"}`)
	b.ConversationId = nil
	if m, ok := eventsFrom(pushed(group, b), me)[0].(NewMessage); !ok || m.ChatID != group {
		t.Errorf("message: %+v", m)
	}
}

func TestDownload(t *testing.T) {
	key := strings.Repeat("11", 32)
	block, _ := aes.NewCipher([]byte(strings.Repeat("\x11", 32)))
	gcm, _ := cipher.NewGCM(block)
	picture := "\x89PNG\r\n\x1a\n" + strings.Repeat("x", 100)
	nonce := []byte("twelve bytes")
	secret := string(gcm.Seal(nonce, nonce, []byte(picture), nil))

	f := newFake(t)
	f.on("/secret", text200(secret))
	f.on("/broken", text200(secret[:len(secret)-1]+"!"))
	f.on("/short", text200("x"))
	f.on("/plain", text200(picture))
	f.on("/expired", status(401))
	c := f.client()
	get := func(address, key string, max int64) (string, string, error) {
		data, kind, err := c.Download(t.Context(), File{URL: address, Key: key}, max)
		return string(data), kind, err
	}
	for address, key := range map[string]string{"https://p16.example.com/secret": key, "https://www.tiktok.com/plain": ""} {
		if data, kind, err := get(address, key, 1000); err != nil || data != picture || kind != "image/png" {
			t.Errorf("%s: %s, %v", address, kind, err)
		}
	}
	equal(t, "cookies for others", f.only("/secret").Header.Get("Cookie"), "")
	for name, test := range map[string]struct {
		address, key string
		max          int64
	}{
		"changed": {"https://x.example.com/broken", key, 1000}, "short": {"https://x.example.com/short", key, 1000}, "wrong key": {"https://x.example.com/secret", "zz", 1000},
		"too large": {"https://x.example.com/plain", "", 50}, "no address": {"", "", 1000}, "not https": {"http://x.example.com/plain", "", 1000}, "a file here": {"file:///etc/passwd", "", 1000},
	} {
		if _, _, err := get(test.address, test.key, test.max); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// An expired address is not the end of the login.
	if _, _, err := get("https://www.tiktok.com/expired", "", 10); err == nil || errors.Is(err, ErrSessionRefused) {
		t.Errorf("expired: %v", err)
	}
}
