package tikchat

import (
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/panoti/tikchat-go/internal/pb"
)

const (
	listPath    = "/v2/message/get_by_user_init"
	historyPath = "/v1/message/get_by_conversation"
)

func TestChats(t *testing.T) {
	f := newFake(t)
	inGroup := body(9990000000000000101, `{"aweType":0,"text":"in the group"}`)
	inGroup.ConversationId, inGroup.ConversationType = new(group), new(uint64(2))
	older := proto.CloneOf(inGroup)
	older.ServerId, older.Index, older.Content = new(uint64(9990000000000000100)), new(uint64(1)), []byte(`{"aweType":0,"text":"older"}`)
	groups := &pb.ChatList{
		LastMessages: []*pb.MessageBody{inGroup, older, {ConversationId: new("nothing")}, {}},
		Conversations: []*pb.Conversation{{
			Id: new(group), ShortId: new(uint64(shortID)), Type: new(uint64(2)), MemberCount: new(uint64(30)), Badge: new(uint64(9)),
			Members:  &pb.Members{Entries: []*pb.Member{{UserId: new(parseID(me))}, {UserId: new(parseID(friend))}, {UserId: new(parseID(third))}, {}}},
			Core:     &pb.Core{Name: new("A group"), Description: new("about it"), AvatarUrl: new("https://p16.example.com/g.webp")},
			Settings: &pb.Settings{Pinned: new(uint64(1700000000)), ReadBadge: new(uint64(4)), Attributes: []*pb.KV{{Key: new("a:conv_set_notification"), Value: new("2")}}},
		}, {}},
	}
	// This chat is only in the list of messages.
	late := body(9990000000000000102, `{"aweType":0,"text":"hi"}`)
	late.CreatedAt = new(uint64(1700000009999))
	f.on(listPath, func(w http.ResponseWriter, r *http.Request) {
		list := groups
		if f.to(listPath)[len(f.to(listPath))-1].message(t).GetInbox() == 0 {
			list = &pb.ChatList{LastMessages: []*pb.MessageBody{late}}
		}
		answers(t, &pb.ResponseBody{ChatList: list})(w, r)
	})
	chats, err := f.client().Chats(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 2 {
		t.Fatalf("%d chats, want 2: %+v", len(chats), chats)
	}
	one, many := chats[0], chats[1]
	equal(t, "texts", [2]string{one.Last.Text, many.Last.Text}, [2]string{"hi", "in the group"})
	one.Last, many.Last = nil, nil
	equal(t, "chat with one person", one, Chat{ID: people, ShortID: shortID, Members: []string{me, friend}})
	equal(t, "group", many, Chat{
		ID: group, ShortID: shortID, Group: true, Name: "A group", Description: "about it", AvatarURL: "https://p16.example.com/g.webp",
		Members: []string{me, friend, third}, MemberCount: 30, Muted: true, Pinned: true, Unread: 5,
	})
	equal(t, "peers", []string{one.Peer(me), many.Peer(me), Chat{Members: []string{me}}.Peer(me)}, []string{friend, "", me})

	r := f.to(listPath)[0]
	equal(t, "host", r.Host, "im-api-test.tiktok.com")
	m := r.message(t)
	equal(t, "envelope", []any{m.GetType(), m.GetInbox(), m.GetPlatform(), m.GetDeviceId(), m.GetClient(), m.GetFinalFlag()}, []any{203, 1, 3, "9990000000000000042", "web", 1})
	for key, want := range map[string]string{
		"region": "FR", "browser_language": "fr", "tz_name": "Europe/Paris", "os": "windows", "verifyFp": "verify_1", "Web-Sdk-Ms-Token": "token-1",
		"user_agent": testSession().Headers["User-Agent"],
	} {
		equal(t, key, value(m.GetMetadata(), key), want)
	}
	if f.to(listPath)[1].message(t).GetSequence() <= m.GetSequence() {
		t.Error("the sequence does not count up")
	}
}

func TestPagesOfChats(t *testing.T) {
	f := newFake(t)
	f.on(listPath, func(w http.ResponseWriter, r *http.Request) {
		all := f.to(listPath)
		m := all[len(all)-1].message(t)
		list := &pb.ChatList{HasMore: new(uint64(1))}
		if m.GetInbox() == 1 {
			list.HasMore = nil
		} else if at := m.GetBody().GetChatList().GetOffset(); at < 30 {
			list.NextOffset = new(at + 10)
			for i := range uint64(10) {
				list.Conversations = append(list.Conversations, &pb.Conversation{Id: new(fmt.Sprintf("0:1:%d:999", 9990000+at+i))})
			}
		} else {
			list.NextOffset = new(at + 10) // says there is more, and brings nothing
		}
		answers(t, &pb.ResponseBody{ChatList: list})(w, r)
	})
	for max, want := range map[int][2]int{0: {30, 5}, 10: {10, 2}, 15: {20, 3}} {
		before := len(f.to(listPath))
		chats, err := f.client().Chats(t.Context(), max)
		if err != nil {
			t.Fatal(err)
		}
		equal(t, fmt.Sprintf("max %d: chats and requests", max), [2]int{len(chats), len(f.to(listPath)) - before}, want)
	}
}

func TestWaysOfSayingMuted(t *testing.T) {
	kv := func(k, v string) *pb.Settings { return &pb.Settings{Attributes: []*pb.KV{{Key: &k, Value: &v}}} }
	for _, test := range []struct {
		s    *pb.Settings
		want bool
	}{
		{nil, false}, {&pb.Settings{}, false}, {&pb.Settings{Muted: new(uint64(1))}, true}, {&pb.Settings{Muted: new(uint64(0))}, false},
		{kv("a:mute_notification", "1"), true}, {kv("a:mute_notification", "0"), false}, {kv("a:conv_set_notification", "1"), false},
	} {
		equal(t, test.s.String(), chatFrom(&pb.Conversation{Id: new(people), Settings: test.s}).Muted, test.want)
	}
}

func TestMessages(t *testing.T) {
	scene := func(name string, f *pb.PrivateFile) *pb.MessageBody {
		b := body(999, `{"hack":"1"}`)
		b.Scene, b.File = &name, f
		return b
	}
	version := func(label, url string, ms uint64) *pb.FileVersion {
		return &pb.FileVersion{Label: []byte(label), Urls: []string{"", url}, Width: new(uint64(576)), Height: new(uint64(1024)), DurationMs: &ms}
	}
	sticker := body(999, `{"hack":"1"}`)
	sticker.Card = &pb.Card{Sticker: &pb.Sticker{
		Picture: &pb.StickerPicture{Url: new("https://s/1"), Size: &pb.Size{Width: new(uint64(10)), Height: new(uint64(20))}},
		Texts:   &pb.StickerTexts{Short: &pb.Text{Text: new("[sticker]")}},
	}}
	voice := body(999, `{"aweType":1813}`)
	voice.File = &pb.PrivateFile{Id: new("v1"), Versions: []*pb.FileVersion{version("", "https://s/voice", 3500)}}
	voice.Card = &pb.Card{Voice: &pb.Voice{Waveform: &pb.Waveform{Levels: []float32{0.5, 1}}}}
	spoken := body(999, `{"aweType":1813}`)
	spoken.File = &pb.PrivateFile{Id: new("v1")}
	spoken.Card = &pb.Card{Voice: &pb.Voice{Waveform: &pb.Waveform{Levels: []float32{0.5, 1}, SampleRate: new(float32(5))}}}

	for name, test := range map[string]struct {
		b    *pb.MessageBody
		want string
	}{
		"text":         {body(999, `{"aweType":0,"text":"hello"}`), "text 0 hello"},
		"text 700":     {body(999, `{"aweType":700,"text":"hello"}`), "text 700 hello"},
		"reply":        {body(999, `{"aweType":703,"text":"hello"}`), "text 703 hello"},
		"JSON in JSON": {body(999, `"{\"aweType\":0,\"text\":\"hello\"}"`), "text 0 hello"},
		"only text":    {body(999, `{"text":"hello"}`), "text 7 hello"},
		"video post":   {body(999, `{"aweType":800,"itemId":"9991","content_title":"clip","cover_url":{"url_list":["https://s/c"]}}`), "post 800  | {ID:9991 URL:https://www.tiktok.com/@/video/9991 Title:clip CoverURL:https://s/c Photos:false}"},
		"photo post":   {body(999, `{"aweType":810,"itemId":9991,"content_name":"song","content_thumb":{"url_list":["https://s/t"]}}`), "post 810  | {ID:9991 URL:https://www.tiktok.com/@/photo/9991 Title:song CoverURL:https://s/t Photos:true}"},
		"comment": {func() *pb.MessageBody {
			b := body(999, `{"aweme_id":"9991","comment":"nice","author_name":"Ann","cover_url":{"url_list":["https://s/c"]}}`)
			b.Type = new(uint64(40))
			return b
		}(), "post 40 Ann: nice | {ID:9991 URL:https://www.tiktok.com/@/video/9991 Title: CoverURL:https://s/c Photos:false}"},
		"GIF":                 {body(999, `{"aweType":502,"display_name":"GIF","url":{"url_list":["https://s/g"]}}`), "sticker 502 GIF | {URL:https://s/g}"},
		"GIF, no URL":         {body(999, `{"aweType":502,"display_name":"GIF"}`), "unknown 502 "},
		"sticker":             {sticker, "sticker 7 [sticker] | {URL:https://s/1 Width:10 Height:20}"},
		"voice":               {spoken, "voice 1813  | {ID:v1 Duration:400ms Waveform:[0.5 1]}"},
		"voice, with a file":  {voice, "voice 1813  | {ID:v1 URL:https://s/voice Width:576 Height:1024 Duration:3.5s Waveform:[0.5 1]}"},
		"notice":              {body(999, `{"tips":"{{a}} and {{b}} have a streak","template":[{"key":"a","name":"Ann"},{"key":"b","name":"Bo"}]}`), "notice 7 Ann and Bo have a streak"},
		"placeholder":         {body(999, `{"hack":"1"}`), "unknown 7 "},
		"new kind":            {body(999, `{"aweType":4242,"text":"look"}`), "unknown 4242 look"},
		"not JSON":            {body(999, `{"aweType":`), "unknown 7 "},
		"odd types":           {body(999, `{"aweType":0,"text":"hello","itemId":{"a":1},"command_type":"x"}`), "text 0 hello"},
		"photo":               {scene("private_image", &pb.PrivateFile{Id: new("p"), Key: new("aa"), Versions: []*pb.FileVersion{version("view", "https://s/v", 0), version("full", "https://s/f", 0)}}), "photo 7  | {ID:p URL:https://s/f PreviewURL:https://s/v Key:aa Width:576 Height:1024}"},
		"small photo":         {scene("private_image", &pb.PrivateFile{Versions: []*pb.FileVersion{version("view", "https://s/v", 0)}}), "photo 7  | {URL:https://s/v PreviewURL:https://s/v Width:576 Height:1024}"},
		"photo, no URL":       {scene("private_image", nil), "photo 7  | {}"},
		"video":               {scene("private_video", &pb.PrivateFile{Key: new("aa"), Versions: []*pb.FileVersion{version("cover", "https://s/c", 0), version("play", "https://s/p", 16835)}}), "video 7  | {URL:https://s/p PreviewURL:https://s/c Width:576 Height:1024 Duration:16.835s}"},
		"cover only":          {scene("private_video", &pb.PrivateFile{Versions: []*pb.FileVersion{version("cover", "https://s/c", 0)}}), "video 7  | {PreviewURL:https://s/c Width:576 Height:1024}"},
		"invisible to nobody": {body(999, `{"aweType":0,"text":"hello"}`, "s:invisible", "  "), "text 0 hello"},
		"invisible to others": {body(999, `{"aweType":0,"text":"hello"}`, "s:invisible", `["`+friend+`"]`), "text 0 hello"},
		"visible to me":       {body(999, `{"aweType":0,"text":"hello"}`, "s:visible", `["`+me+`"]`), "text 0 hello"},

		"recalled":        {body(999, `{"aweType":0,"text":"x"}`, "s:is_recalled", "1"), "nothing"},
		"invisible":       {body(999, `{"aweType":0,"text":"x"}`, "s:invisible", "1"), "nothing"},
		"invisible to me": {body(999, `{"aweType":0,"text":"x"}`, "s:invisible", `["`+me+`"]`), "nothing"},
		"for others":      {body(999, `{"aweType":0,"text":"x"}`, "s:visible", friend), "nothing"},
		"command":         {body(999, `{"command_type":1}`), "nothing"},
		"no ID":           {body(0, `{"aweType":0,"text":"x"}`), "nothing"},
		"empty":           {&pb.MessageBody{}, "nothing"},
	} {
		got := "nothing"
		if m := messageFrom(test.b, me); m != nil {
			got = fmt.Sprintf("%s %d %s", m.Kind, m.Type, m.Text)
			if m.Post != nil {
				got += fmt.Sprintf(" | %+v", *m.Post)
			}
			if m.File != nil {
				got += " | " + show(*m.File)
			}
		}
		equal(t, name, got, test.want)
	}
	program := body(999, `{"aweType":0,"text":"x"}`)
	program.Type = new(uint64(50001))
	if messageFrom(program, me) != nil {
		t.Error("a notice for the program became a message")
	}
}

// show is a File without its empty fields.
func show(f File) string {
	var parts []string
	add := func(name string, value any) {
		if s := fmt.Sprint(value); s != "" && s != "0" && s != "0s" {
			parts = append(parts, name+":"+s)
		}
	}
	add("ID", f.ID)
	add("URL", f.URL)
	add("PreviewURL", f.PreviewURL)
	add("Key", f.Key)
	add("Width", f.Width)
	add("Height", f.Height)
	add("Duration", f.Duration)
	if f.Waveform != nil {
		add("Waveform", fmt.Sprint(f.Waveform))
	}
	return "{" + strings.Join(parts, " ") + "}"
}

func TestMessageDetails(t *testing.T) {
	b := body(9990000000000000999, `{"aweType":703,"text":"an answer"}`, "s:client_message_id", "c-1")
	b.Reference = &pb.Reference{ServerId: new(uint64(9990000000000000998)), Quoted: []byte(`{"content":"{\"text\":\"a question\"}","refmsg_uid":"` + me + `"}`)}
	users := func(ids ...string) *pb.ReactionUsers {
		u := &pb.ReactionUsers{}
		for _, id := range ids {
			u.Entries = append(u.Entries, &pb.ReactionUser{UserId: new(parseID(id))})
		}
		return u
	}
	b.Reactions = []*pb.Reaction{
		{Key: new("e:❤️"), Users: users(friend, me)}, {Key: new("e:heart"), Users: users(friend, me)}, {Key: new("e:rare"), Users: users(third)}, {Key: new("e:😀")}, {},
	}
	m := messageFrom(b, me)
	equal(t, "message", []any{m.ID, m.ChatID, m.ClientID, m.SenderID, m.Time.UnixMilli(), m.Index, m.Cursor, m.SenderSecUID},
		[]any{"9990000000000000999", people, "c-1", friend, 1700000000123, 1700000000000999, 1600000000000999, "sec-friend"})
	equal(t, "quote", *m.ReplyTo, Quote{"9990000000000000998", me, "a question"})
	equal(t, "reactions", m.Reactions, []Reaction{{"❤️", []string{friend, me}}, {"rare", []string{third}}})
	b.CreatedAt = nil
	equal(t, "time without a time", messageFrom(b, me).Time.UnixMicro(), 1700000000000999)
}

func TestHistory(t *testing.T) {
	f := newFake(t)
	recalled := body(9990000000000000001, `{}`, "s:is_recalled", "1")
	list := &pb.MessageList{HasMore: new(uint64(1)), Messages: []*pb.MessageBody{
		body(9990000000000000003, `{"aweType":0,"text":"three"}`), body(9990000000000000002, `{"aweType":0,"text":"two"}`), recalled,
	}}
	f.on(historyPath, func(w http.ResponseWriter, r *http.Request) { answers(t, &pb.ResponseBody{History: list})(w, r) })
	c := f.client()
	page, err := c.History(t.Context(), dm, 77)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 2 || page.Messages[0].Text != "two" || page.Messages[1].Text != "three" {
		t.Errorf("messages: %+v", page.Messages)
	}
	// The recalled one counts: behind it the history goes on.
	equal(t, "next", page.Next, uint64(1700000000000001))
	list.NextCursor = new(uint64(1690000000000000)) // TikTok's own word is better
	if page, err := c.History(t.Context(), dm, 77); err != nil || page.Next != 1690000000000000 {
		t.Errorf("next %d, error %v", page.Next, err)
	}
	list.NextCursor = nil
	h := f.to(historyPath)[0].message(t)
	equal(t, "request", h.GetBody().GetHistory().String(), (&pb.HistoryRequest{
		ConversationId: new(people), Type: new(uint64(1)), ShortId: new(uint64(shortID)), Direction: new(uint64(1)), Cursor: new(uint64(77)), Count: new(uint64(20)),
	}).String())

	for name, change := range map[string]func(){
		"no more":    func() { list.HasMore = new(uint64(0)) },
		"empty page": func() { list.HasMore, list.Messages = new(uint64(1)), nil },
	} {
		change()
		if page, err := c.History(t.Context(), groupChat, page.Next); err != nil || page.Next != 0 {
			t.Errorf("%s: next %d, error %v", name, page.Next, err)
		}
	}
	if m := f.to(historyPath)[2].message(t); m.GetInbox() != 1 || m.GetBody().GetHistory().GetType() != 2 {
		t.Error("a group was asked for as a chat with one person")
	}
	// The same cursor again would be an endless loop.
	same := pageFrom(&pb.MessageList{HasMore: new(uint64(1)), Messages: []*pb.MessageBody{recalled}}, 1700000000000001, me)
	equal(t, "same cursor", same.Next, 0)
}

func TestReload(t *testing.T) {
	const path = "/v1/message/get"
	f := newFake(t)
	photo := body(9990000000000000003, `{}`)
	photo.Type, photo.File = new(uint64(1802)), &pb.PrivateFile{Id: new("p"), Versions: []*pb.FileVersion{{Label: []byte("full"), Urls: []string{"https://p16.example.com/new"}}}}
	list := []*pb.MessageBody{body(9990000000000000002, `{}`), photo}
	f.on(path, func(w http.ResponseWriter, r *http.Request) {
		answers(t, &pb.ResponseBody{Reload: &pb.MessageList{Messages: list}})(w, r)
	})
	c := f.client()
	old := Message{ID: "9990000000000000003", Index: 1700000000000003}
	m, err := c.Reload(t.Context(), groupChat, old)
	if err != nil || m.ID != old.ID || m.File == nil || m.File.URL != "https://p16.example.com/new" {
		t.Errorf("%+v, error %v", m, err)
	}
	r := f.only(path).message(t)
	equal(t, "envelope", []uint64{r.GetType(), r.GetInbox()}, []uint64{2200, 1})
	equal(t, "request", r.GetBody().GetReload().String(), (&pb.ReloadRequest{
		ConversationId: new(group), Type: new(uint64(2)), ShortId: new(uint64(shortID)),
		Messages: []*pb.MessagePlace{{ServerId: new(uint64(9990000000000000003)), Index: new(uint64(1700000000000003))}},
	}).String())

	list = list[:1]
	if _, err := c.Reload(t.Context(), groupChat, old); !errors.Is(err, ErrNoMessage) {
		t.Error("another message was taken for the one asked for")
	}
	if _, err := c.Reload(t.Context(), groupChat, Message{ID: old.ID}); err == nil || len(f.to(path)) != 2 {
		t.Errorf("a message without an index was asked for, error %v", err)
	}
}

func TestUsers(t *testing.T) {
	const path = "/tiktok/v1/im/user/profile/"
	f := newFake(t)
	f.on(path, text200(`{"status_code":0,"users":[{"im_user_profile":{"user_id_str":"`+friend+`","unique_id":"friend.test","nick_name":"Friend","avatars":{"avatar_medium":{"url_list":["","https://p16.example.com/f.webp"]}}}},{}]}`))
	c := f.client()
	users, err := c.Users(t.Context(), friend, third)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "users", users, map[string]User{friend: {friend, "friend.test", "Friend", "https://p16.example.com/f.webp"}})
	equal(t, "asked for", f.only(path).Query.Get("user_ids"), `["`+friend+`","`+third+`"]`)

	ids := make([]string, 45)
	for i := range ids {
		ids[i] = fmt.Sprint(999000000 + i)
	}
	if _, err := c.Users(t.Context(), ids...); err != nil || len(f.to(path)) != 4 {
		t.Errorf("%d requests, error %v", len(f.to(path))-1, err)
	}
	f.on(path, text200(`{"status_code":8,"status_msg":"login expired"}`))
	if e, ok := errors.AsType[*APIError](func() error { _, err := c.Users(t.Context(), friend); return err }()); !ok || e.Code != 8 {
		t.Errorf("error: %v", e)
	}
}

// Whatever comes, it must not panic.
func TestGarbage(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	good := marshal(t, pushed(people, body(999, `{"aweType":0,"text":"hello","cover_url":{"url_list":["x"]},"itemId":"1"}`, "s:property_modify", `{"UserId":1}`)))
	list := marshal(t, &pb.ChatList{Conversations: []*pb.Conversation{{Id: new(people), Members: &pb.Members{Entries: []*pb.Member{{UserId: new(uint64(1))}}}}}, LastMessages: []*pb.MessageBody{body(999, `{}`)}})
	for range 20000 {
		broken := append([]byte(nil), good...)
		for range 1 + r.Intn(6) {
			broken[r.Intn(len(broken))] = byte(r.Intn(256))
		}
		var m pb.Response
		if proto.Unmarshal(broken, &m) == nil {
			eventsFrom(&m, me)
		}
		broken = append(broken[:0], list...)
		broken[r.Intn(len(broken))] = byte(r.Intn(256))
		var l pb.ChatList
		if proto.Unmarshal(broken, &l) == nil {
			mergeChats(nil, &l, me)
		}
		readContent(good[r.Intn(len(good)):])
	}
}
