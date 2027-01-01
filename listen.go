package tikchat

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/panoti/tikchat-go/internal/pb"
	"github.com/panoti/tikchat-go/internal/wire"
)

const (
	maxRedial = 5 * time.Minute
	// A connection that says nothing for this long is asked whether it is still there.
	heartbeat = 30 * time.Second
	// TikTok's frames are small, but one with a large group is not.
	frameLimit = 8 << 20
)

// Listen receives what happens in the chats and hands it to on, one event at a time. It connects again by itself and returns
// only when ctx ends or TikTok refuses the login. on has to return within seconds, or the connection counts as lost.
func (c *Client) Listen(ctx context.Context, on func(Event)) error {
	wait := c.redial
	for {
		began := time.Now()
		err := c.listenOnce(ctx, on)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrSessionRefused) {
			return err
		}
		// After a while of working, a lost connection is nothing special.
		if time.Since(began) > maxRedial {
			wait = c.redial
		}
		pause := wait + rand.N(wait/4+1)
		var slow *SlowDownError
		if errors.As(err, &slow) {
			pause = max(pause, slow.Wait)
		}
		on(Disconnected{Err: err, Retry: pause})
		if err := sleep(ctx, pause); err != nil {
			return err
		}
		wait = min(wait*2, maxRedial)
	}
}

func (c *Client) listenOnce(ctx context.Context, on func(Event)) error {
	p, err := c.page(ctx)
	if err != nil {
		return err
	}
	conn, resp, err := websocket.Dial(ctx, c.liveURL(p), &websocket.DialOptions{
		HTTPClient: c.web.Live(),
		HTTPHeader: http.Header{"Origin": {"https://www.tiktok.com"}},
	})
	if err != nil {
		if resp != nil && resp.Request != nil {
			if refusal := c.web.Check("listen", resp); refusal != nil {
				if errors.Is(refusal, ErrSessionRefused) {
					c.forgetPage()
				}
				return refusal
			}
		}
		// The address is in the error, and the address is enough to listen.
		return errors.New("listen: no connection to TikTok")
	}
	defer conn.CloseNow()
	conn.SetReadLimit(frameLimit)

	// Ends the reading below when the other side is gone without a word.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		defer cancel()
		for sleep(ctx, heartbeat) == nil {
			ping, done := context.WithTimeout(ctx, heartbeat)
			err := conn.Ping(ping)
			done()
			if err != nil {
				return
			}
		}
	}()

	on(Connected{})
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return errors.New("listen: the connection ended")
		}
		frame, err := wire.DecodeFrame(data)
		if err != nil {
			c.log.Warn("unreadable frame from TikTok", "error", err, "bytes", len(data))
			continue
		}
		events := eventsFrom(frame, p.self.ID)
		c.log.Debug("frame", "type", frame.GetType(), "events", len(events))
		for _, e := range events {
			on(e)
		}
	}
}

// liveURL is the address of the live connection. The website makes the access key in this way.
func (c *Client) liveURL(p *page) string {
	key := md5.Sum([]byte("9e1bd35ec9db7b8d846de66ed140b1ad9" + p.deviceID + "f8a69f1719916z"))
	ttwid := c.web.Jar.Get("ttwid")
	if plain, err := url.QueryUnescape(ttwid); err == nil {
		ttwid = plain
	}
	return p.live + "?" + url.Values{
		"device_platform": {"web"}, "version_code": {"fws_1.0.0"}, "access_key": {hex.EncodeToString(key[:])},
		"fpid": {"9"}, "aid": {"1459"}, "ttwid": {ttwid}, "xsack": {"1"}, "xaack": {"1"}, "xsqos": {"0"},
	}.Encode()
}

func eventsFrom(r *pb.Response, self string) []Event {
	body := r.GetBody()
	switch r.GetType() {
	case wire.NewMessage:
		b := body.GetNewMessage().GetMessage()
		if b == nil {
			return nil
		}
		if b.GetConversationId() == "" {
			b.ConversationId = new(body.GetNewMessage().GetConversationId())
		}
		return eventsFromMessage(b, self)
	case wire.Seen:
		if s := body.GetSeen(); s.GetConversationId() != "" && s.GetUserId() != 0 {
			e := SeenBy{ChatID: s.GetConversationId(), UserID: number(s.GetUserId()), Index: s.GetIndex()}
			if s.GetServerId() != 0 {
				e.MessageID = number(s.GetServerId())
			}
			return []Event{e}
		}
	case wire.TypingNotice:
		if t := body.GetTyping(); t.GetConversationId() != "" && t.GetSender() != 0 {
			return []Event{IsTyping{ChatID: t.GetConversationId(), UserID: number(t.GetSender())}}
		}
	case wire.Reaction:
		return reactedFrom(body.GetProperty().GetConversationId(), body.GetProperty().GetTags())
	}
	return nil
}

// eventsFromMessage reads what comes as a message. Much of it is none: reactions, recalls and commands come the same way.
func eventsFromMessage(b *pb.MessageBody, self string) []Event {
	chat, tags := b.GetConversationId(), b.GetTags()
	if chat == "" {
		return nil
	}
	if tag(tags, "s:property_modify") != "" {
		return reactedFrom(chat, tags)
	}
	if by := tag(tags, "s:recall_uid"); by != "" {
		if id := tag(tags, "s:server_message_id"); parseID(id) != 0 {
			return []Event{Recalled{ChatID: chat, MessageID: id, UserID: by}}
		}
		return nil
	}
	c := readContent(b.GetContent())
	if c.CommandType == 2 {
		if c.ConversationID != "" {
			chat = c.ConversationID
		}
		if parseID(string(c.MessageID)) != 0 {
			return []Event{Hidden{ChatID: chat, MessageID: string(c.MessageID)}}
		}
		return nil
	}
	var events []Event
	// From this number on it is about the group itself.
	if c.AweType != nil && *c.AweType >= 100000 {
		events = append(events, ChatChanged{ChatID: chat})
	}
	if m := messageFrom(b, self); m != nil {
		events = append(events, NewMessage{*m})
	}
	return events
}

func reactedFrom(chat string, tags []*pb.Tag) []Event {
	var change struct {
		User    text `json:"UserId"`
		Message text `json:"ServerMessageId"`
		Edits   []struct {
			Operation int    `json:"Op"`
			Key       string `json:"Key"`
		} `json:"Modifys"`
	}
	if chat == "" || json.Unmarshal([]byte(tag(tags, "s:property_modify")), &change) != nil {
		return nil
	}
	id := string(change.Message)
	if parseID(id) == 0 {
		id = tag(tags, "s:server_message_id")
	}
	if parseID(id) == 0 || parseID(string(change.User)) == 0 {
		return nil
	}
	var all []Reacted
	for _, e := range change.Edits {
		if emoji, ok := strings.CutPrefix(e.Key, "e:"); ok && emoji != "" {
			all = append(all, Reacted{ChatID: chat, MessageID: id, UserID: string(change.User), Emoji: emoji, Removed: e.Operation == 1})
		}
	}
	var events []Event
	for _, r := range all {
		// As in reactionsFrom: the name of an emoji comes beside the emoji.
		if isEmoji(r.Emoji) || !slices.ContainsFunc(all, func(o Reacted) bool { return isEmoji(o.Emoji) && o.Removed == r.Removed }) {
			events = append(events, r)
		}
	}
	return events
}
