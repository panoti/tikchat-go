package tikchat

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/panoti/tikchat-go/internal/pb"
)

const sendPath = "/v1/message/send"

func sent(id uint64) *pb.ResponseBody { return &pb.ResponseBody{Send: &pb.SendResult{ServerId: &id}} }

func TestSendText(t *testing.T) {
	f := newFake(t)
	f.on(sendPath, answers(t, sent(9990000000000000001)))
	c := f.client()
	got, err := c.SendText(t.Context(), dm, `hi "you" <3`, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := f.only(sendPath)
	m := r.message(t)
	s := m.GetBody().GetSend()
	equal(t, "result", got, Sent{"9990000000000000001", s.GetClientId()})
	equal(t, "chat", []any{m.GetType(), m.GetInbox(), s.GetConversationId(), s.GetShortId(), s.GetType()}, []any{100, 0, people, uint64(shortID), 1})
	equal(t, "kind", []any{s.GetMessageType(), s.GetTicket(), s.GetReference() == nil, s.GetCard() == nil, s.GetFile() == nil}, []any{7, "deprecated", true, true, true})
	equal(t, "content", contentOf(t, s), map[string]any{"aweType": 0, "text": `hi "you" <3`})
	equal(t, "client ID", tag(s.GetTags(), "s:client_message_id"), got.ClientID)
	if s.GetTags()[0].GetKey() != "s:mentioned_users" {
		t.Error("the list of mentioned people is missing")
	}
	// The proof is in the address, in a header and in the message.
	key := r.Header.Get("tt-ticket-guard-public-key")
	if key == "" || key != value(m.GetMetadata(), "tt-ticket-guard-public-key") || strings.Count(r.Query.Get("ztca-dpop"), ".") != 2 {
		t.Error("the proof is not complete")
	}
	equal(t, "token", r.Query.Get("msToken"), "token-1")

	if _, err := c.SendText(t.Context(), groupChat, "hi", nil); err != nil {
		t.Fatal(err)
	}
	m = f.to(sendPath)[1].message(t)
	equal(t, "group", []any{m.GetInbox(), m.GetBody().GetSend().GetType()}, []any{1, 2})
	if m.GetBody().GetSend().GetClientId() == got.ClientID {
		t.Error("two messages with one ID")
	}
}

func contentOf(t *testing.T, s *pb.SendRequest) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(s.GetContent(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestReply(t *testing.T) {
	f := newFake(t)
	f.on(sendPath, answers(t, sent(1)))
	question := messageFrom(body(9990000000000000998, `{"aweType":0,"text":"a question"}`), me)
	if _, err := f.client().SendText(t.Context(), dm, "an answer", question); err != nil {
		t.Fatal(err)
	}
	s := f.only(sendPath).message(t).GetBody().GetSend()
	equal(t, "content", contentOf(t, s), map[string]any{"aweType": 703, "text": "an answer"})
	ref := s.GetReference()
	equal(t, "reference", []any{ref.GetServerId(), ref.GetRootServerId(), ref.GetCursor()}, []any{uint64(9990000000000000998), uint64(9990000000000000998), 1600000000000998})
	// What we send must be read again in the same way.
	equal(t, "quote", *quoteFrom(&pb.Reference{ServerId: ref.ServerId, Quoted: ref.Quoted}), Quote{"9990000000000000998", friend, "a question"})
	if !strings.Contains(string(ref.Quoted), `"refmsg_sec_uid":"sec-friend"`) {
		t.Errorf("quoted: %s", ref.Quoted)
	}
}

func TestSendAnswers(t *testing.T) {
	// The ID as text.
	asText := append([]byte{0x0a, 19}, "9990000000000000005"...)
	textID := marshal(t, &pb.Response{Type: new(uint64(100))})
	textID = append(textID, 0x32, byte(len(asText)+3), 0xa2, 0x06, byte(len(asText)))
	textID = append(textID, asText...)

	isAPI := func(code int, message string) func(error) bool {
		return func(err error) bool {
			e, ok := errors.AsType[*APIError](err)
			return ok && e.Code == code && e.Message == message && !errors.Is(err, ErrSendUnknown)
		}
	}
	unknown := func(err error) bool { return errors.Is(err, ErrSendUnknown) }
	for name, test := range map[string]struct {
		handler http.HandlerFunc
		id      string
		check   func(error) bool
	}{
		"ID as text": {func(w http.ResponseWriter, _ *http.Request) { w.Write(textID) }, "9990000000000000005", nil},
		"refused inside": {answers(t, &pb.ResponseBody{Send: &pb.SendResult{ServerId: new(uint64(5)), CheckCode: new(uint64(7)),
			CheckMessage: []byte(`{"status_code":7193,"status_msg":"only friends"}`)}}), "", isAPI(7193, "only friends")},
		"refused with text": {answers(t, &pb.ResponseBody{Send: &pb.SendResult{ServerId: new(uint64(5)), Status: new(uint64(3)), CheckMessage: []byte("no")}}), "", isAPI(3, "no")},
		"refused outside":   {protobuf(t, &pb.Response{Type: new(uint64(100)), Status: new(uint64(9)), Message: new("no")}), "", isAPI(9, "no")},
		"403":               {status(403), "", isAPI(403, "Forbidden")},
		"429":               {status(429), "", func(err error) bool { _, ok := errors.AsType[*SlowDownError](err); return ok && !unknown(err) }},
		"401":               {status(401), "", func(err error) bool { return errors.Is(err, ErrSessionRefused) && !unknown(err) }},
		"no ID":             {answers(t, sent(0)), "", unknown},
		"nothing in it":     {answers(t, nil), "", unknown},
		"500":               {status(500), "", unknown},
		"not readable":      {text200("<html>"), "", unknown},
		"empty":             {text200(""), "", unknown},
		"lost": {func(w http.ResponseWriter, _ *http.Request) {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
		}, "", unknown},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.on(sendPath, test.handler)
			got, err := f.client().SendText(t.Context(), dm, "hi", nil)
			if test.check == nil && err != nil || test.check != nil && (err == nil || !test.check(err)) {
				t.Errorf("error: %v", err)
			}
			equal(t, "ID", got.ID, test.id)
			f.only(sendPath) // never again by itself
		})
	}
}

func TestMessagesAreNotSentTooFast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &Client{sendGap: time.Second}
		start := time.Now()
		done := make(chan time.Duration)
		for range 4 {
			go func() {
				if c.waitToSend(t.Context()) != nil {
					t.Error("no permission to send")
				}
				done <- time.Since(start)
			}()
		}
		for i := range 4 {
			equal(t, "sent after", <-done, time.Duration(i)*time.Second)
		}
	})
}

func TestRefusedLoginIsLookedUpAgain(t *testing.T) {
	f := newFake(t)
	f.on(sendPath, status(401))
	c := f.client()
	for range 2 {
		if _, err := c.SendText(t.Context(), dm, "hi", nil); !errors.Is(err, ErrSessionRefused) {
			t.Errorf("error: %v", err)
		}
	}
	equal(t, "page loads", len(f.to("/messages")), 2)
}

func permits(t *testing.T) http.HandlerFunc {
	one := func(kind uint64, host string) *pb.UploadConfig {
		return &pb.UploadConfig{Kind: &kind, ServiceId: new("svc"), Host: &host, AccessKeyId: new("AKTEST"), SecurityToken: new("sts"), SecretAccessKey: new("secret")}
	}
	return answers(t, &pb.ResponseBody{UploadConfig: &pb.UploadConfigs{Entries: []*pb.UploadConfig{one(2, "vod-test.tiktok.com"), one(1, "imagex-test.tiktok.com")}}})
}

func TestSendPhotoAndVideo(t *testing.T) {
	f := newFake(t)
	f.on(sendPath, answers(t, sent(1)))
	f.on("/v1/media/upload_config", permits(t))
	f.on("/", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, map[string]string{
			"ApplyImageUpload":  `{"Result":{"UploadAddress":{"StoreInfos":[{"StoreUri":"tos/p","Auth":"Space/p"}],"UploadHosts":["up.example.com"],"SessionKey":"s-p"}}}`,
			"CommitImageUpload": `{"Result":{"Results":[{"Encryption":{"Uri":"enc/p","SecretKey":"aabb","Extra":{"img_width":"800","img_height":"600","img_size":"5"}}}]}}`,
			"ApplyUploadInner":  `{"Result":{"UploadAddress":null,"InnerUploadAddress":{"UploadNodes":[{"StoreInfos":[{"StoreUri":"tos/v","Auth":"Space/v"}],"UploadHost":"up.example.com","SessionKey":"s-v"}]}}}`,
			"CommitUploadInner": `{"Result":{"Results":[{"Vid":"vid1","PosterUri":"poster1","VideoMeta":{"Width":1360,"Height":1200,"Duration":14.1,"Size":99,"Codec":"h264"}}]}}`,
		}[r.URL.Query().Get("Action")])
	})
	f.on("/upload/v1/tos/p", text200(`{"code":2000}`))
	f.on("/upload/v1/tos/v", text200(`{"code":2000}`))
	c := f.client()
	if _, err := c.SendPhoto(t.Context(), dm, Media{[]byte("photo"), "a.PNG"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SendVideo(t.Context(), dm, Media{[]byte("video"), "b.mp4"}); err != nil {
		t.Fatal(err)
	}
	photo, video := f.to(sendPath)[0].message(t).GetBody().GetSend(), f.to(sendPath)[1].message(t).GetBody().GetSend()
	equal(t, "photo", []any{photo.GetMessageType(), photo.GetScene(), photo.GetContent() != nil, photo.GetFile().GetId(), photo.GetFile().GetKey(), photo.GetFile().GetKind()},
		[]any{1802, "private_image", true, "enc/p", "aabb", 1})
	p := photo.GetCard().GetPhoto()
	equal(t, "picture", []any{p.GetPictures()[0].GetPath(), p.GetPictures()[0].GetKey(), p.GetPictures()[0].GetSize().GetWidth(), value(p.GetExtra().GetEntries()[0].GetProperties(), "decrypt_key")},
		[]any{"enc/p", "aabb", 800, "aabb"})
	info := video.GetFile().GetInfo()
	equal(t, "video", []any{video.GetMessageType(), video.GetScene(), video.GetFile().GetId(), info.GetDurationMs(), info.GetCodec(), info.GetName(), info.GetSize()},
		[]any{1803, "private_video", "vid1", 14100, "h264", "b.mp4", 99})
	v := video.GetCard().GetVideo()
	equal(t, "video card", []any{v.GetFile().GetId(), v.GetFile().GetPoster().GetPath(), v.GetExtra().GetEntries()[0].GetVideo().GetPath()}, []any{"vid1", "poster1", "vid1"})

	for _, path := range []string{"/", "/upload/v1/tos/p", "/upload/v1/tos/v"} {
		for _, r := range f.to(path) {
			if r.Header.Get("Cookie") != "" {
				t.Errorf("the cookies went to %s%s", r.Host, path)
			}
		}
	}
	if got := f.only("/upload/v1/tos/p"); !bytes.Equal(got.Body, []byte("photo")) || got.Header.Get("Authorization") != "Space/p" {
		t.Error("the photo was not uploaded as it is")
	}
	// A refused upload says nothing about the login.
	f.on("/", status(401))
	if _, err := c.SendPhoto(t.Context(), dm, Media{[]byte("photo"), ""}); err == nil || errors.Is(err, ErrSessionRefused) || errors.Is(err, ErrSendUnknown) {
		t.Errorf("error: %v", err)
	}
	equal(t, "messages", len(f.to(sendPath)), 2)
}

func TestActions(t *testing.T) {
	f := newFake(t)
	c := f.client()
	for name, test := range map[string]struct {
		path string
		do   func() error
		want *pb.Body
		kind uint64
	}{
		"react": {"/v1/message/set_property", func() error { return c.React(t.Context(), dm, "999", "❤️", true) }, &pb.Body{Reaction: &pb.ReactionRequest{
			Ticket: new("deprecated"), Change: &pb.ReactionChange{ConversationId: new(people), Type: new(uint64(1)), ShortId: new(uint64(shortID)), ServerId: new(uint64(999)),
				Edits: []*pb.ReactionEdit{{Operation: new(uint64(1)), Key: new("e:❤️"), UserId: new(me)}}}}}, 705},
		"recall": {"/v1/message/recall", func() error { return c.Recall(t.Context(), dm, "999") }, &pb.Body{Recall: &pb.MessageTarget{ConversationId: new(people), Type: new(uint64(1)), ShortId: new(uint64(shortID)), ServerId: new(uint64(999))}}, 702},
		"hide":   {"/v1/message/delete", func() error { return c.Hide(t.Context(), dm, "999") }, &pb.Body{Hide: &pb.MessageTarget{ConversationId: new(people), Type: new(uint64(1)), ShortId: new(uint64(shortID)), ServerId: new(uint64(999))}}, 701},
		"seen": {"/v3/conversation/mark_read", func() error { return c.MarkSeen(t.Context(), dm, 55) }, &pb.Body{MarkRead: &pb.MarkReadRequest{ConversationId: new(people), ShortId: new(uint64(shortID)), Type: new(uint64(1)),
			Index: new(uint64(55)), Unread: new(uint64(0)), TotalUnread: new(uint64(0))}}, 604},
		"typing": {"/v1/client/input_status", func() error { return c.Typing(t.Context(), dm) }, &pb.Body{Typing: &pb.TypingRequest{ConversationId: new(people), ShortId: new(uint64(shortID)), Status: new(uint64(1)), Unknown_4: new(uint64(3))}}, 411},
		"mute":   {"/v1/conversation/set_setting_info", func() error { return c.SetMuted(t.Context(), dm, true) }, &pb.Body{Settings: &pb.SettingsRequest{ConversationId: new(people), ShortId: new(uint64(shortID)), Type: new(uint64(1)), Muted: new(uint64(1))}}, 921},
	} {
		f.on(test.path, answers(t, nil))
		if err := test.do(); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		m := f.only(test.path).message(t)
		if r := m.GetBody().GetReaction(); r != nil {
			r.Change.ClientId = nil // random
		}
		equal(t, name, string(marshal(t, m.GetBody())), string(marshal(t, test.want)))
		equal(t, name, m.GetType(), test.kind)
		f.on(test.path, status(403))
		if _, ok := errors.AsType[*APIError](test.do()); !ok {
			t.Errorf("%s: a refusal is no error", name)
		}
	}
	const settings = "/v1/conversation/set_setting_info"
	f.on(settings, answers(t, &pb.ResponseBody{Settings: &pb.SettingsResult{Settings: &pb.Settings{Pinned: new(uint64(1700000000))}}}))
	if err := c.SetPinned(t.Context(), dm, true); err != nil {
		t.Error(err)
	}
	if err := c.SetPinned(t.Context(), dm, false); err == nil {
		t.Error("TikTok kept the chat pinned, and there is no error")
	}
}

func TestOpenChat(t *testing.T) {
	const path = "/v2/conversation/create"
	f := newFake(t)
	f.on(path, answers(t, &pb.ResponseBody{CreateChat: &pb.CreateChatResult{Conversation: &pb.Conversation{Id: new(people), ShortId: new(uint64(shortID)), Type: new(uint64(1))}}}))
	c := f.client()
	chat, err := c.OpenChat(t.Context(), friend)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "chat", chat, Chat{ID: people, ShortID: shortID, Members: []string{me, friend}})
	equal(t, "people", f.only(path).message(t).GetBody().GetCreateChat().GetUserIds(), []uint64{parseID(me), parseID(friend)})
	if _, err := c.OpenChat(t.Context(), third); err == nil {
		t.Error("a chat with somebody else was accepted")
	}
	f.on(path, answers(t, &pb.ResponseBody{CreateChat: &pb.CreateChatResult{CheckCode: new(uint64(4)), CheckMessage: []byte("blocked")}}))
	if _, err := c.OpenChat(t.Context(), friend); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Errorf("error: %v", err)
	}
	if _, err := c.OpenChat(t.Context(), "@friend"); err == nil {
		t.Error("a name was taken for an ID")
	}
}
