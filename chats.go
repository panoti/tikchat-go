package tikchat

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/panoti/tikchat-go/internal/pb"
	"github.com/panoti/tikchat-go/internal/wire"
)

// Chat is a chat with one person, or a group.
type Chat struct {
	ID string
	// ShortID is a second number that TikTok wants for everything that is done in the chat.
	ShortID uint64
	Group   bool
	// Name, Description and AvatarURL are those of a group, empty if it has none.
	Name, Description, AvatarURL string
	// Members are user IDs, with the own one. Large groups come with a part of them, MemberCount is the real number.
	Members     []string
	MemberCount int
	Muted       bool
	Pinned      bool
	Unread      int
	// Request is true for somebody who is not allowed to write to the owner yet.
	Request bool
	// Last is the newest message, if the list brought one.
	Last *Message
}

func (c Chat) kind() uint64 {
	if c.Group {
		return 2
	}
	return 1
}

func (c Chat) inbox() uint64 {
	if c.Group {
		return wire.InboxGroups
	}
	return wire.InboxPeople
}

// Peer is the other person of a chat with one person. It is the own ID in the chat with oneself, and empty for groups.
func (c Chat) Peer(self string) string {
	if c.Group || len(c.Members) == 0 {
		return ""
	}
	for _, id := range c.Members {
		if id != self {
			return id
		}
	}
	return self
}

// Chats lists the chats, the one with the newest message first. They come in pages of about ten; with max over 0 it stops when it
// has that many, which can also bring a few more.
func (c *Client) Chats(ctx context.Context, max int) ([]Chat, error) {
	p, err := c.page(ctx)
	if err != nil {
		return nil, err
	}
	var all []Chat
	for _, inbox := range []uint64{wire.InboxGroups, wire.InboxPeople} {
		var found []Chat
		r := &pb.ChatListRequest{Offset: new(uint64(0))}
		for {
			answer, err := c.call(ctx, "chats", "/v2/message/get_by_user_init", wire.ChatList, inbox, &pb.Body{ChatList: r}, false)
			if err != nil {
				return nil, err
			}
			list, before := answer.GetChatList(), len(found)
			found = mergeChats(found, list, p.self.ID)
			// A page with nothing new would never end.
			if list.GetHasMore() == 0 || list.GetNextOffset() <= r.GetOffset() || len(found) == before || max > 0 && len(found) >= max {
				break
			}
			r.Offset = new(list.GetNextOffset())
			if err := sleep(ctx, c.pageGap); err != nil {
				return nil, err
			}
		}
		all = append(all, found...)
	}
	slices.SortStableFunc(all, func(a, b Chat) int { return b.lastTime().Compare(a.lastTime()) })
	return all, nil
}

func (c Chat) lastTime() time.Time {
	if c.Last == nil {
		return time.Time{}
	}
	return c.Last.Time
}

func mergeChats(all []Chat, list *pb.ChatList, self string) []Chat {
	at := map[string]int{}
	for i, chat := range all {
		at[chat.ID] = i
	}
	for _, conv := range list.GetConversations() {
		chat := chatFrom(conv)
		if chat.ID == "" {
			continue
		}
		if i, known := at[chat.ID]; known {
			chat.Last = all[i].Last
			all[i] = chat
			continue
		}
		at[chat.ID] = len(all)
		all = append(all, chat)
	}
	for _, body := range list.GetLastMessages() {
		id := body.GetConversationId()
		// Some rows are only there to say that a chat has nothing.
		if id == "" || body.GetServerId() == 0 && body.GetConversationShortId() == 0 {
			continue
		}
		i, known := at[id]
		if !known {
			i = len(all)
			at[id] = i
			all = append(all, Chat{ID: id, ShortID: body.GetConversationShortId(), Group: body.GetConversationType() == 2, Members: peopleIn(id)})
		}
		if m := messageFrom(body, self); m != nil && (all[i].Last == nil || m.Index > all[i].Last.Index) {
			all[i].Last = m
		}
	}
	return all
}

func chatFrom(conv *pb.Conversation) Chat {
	core, settings := conv.GetCore(), conv.GetSettings()
	chat := Chat{
		ID: conv.GetId(), ShortID: conv.GetShortId(),
		Group: conv.GetType() == 2 || conv.Type == nil && core.GetType() == 2,
		Name:  core.GetName(), Description: core.GetDescription(), AvatarURL: core.GetAvatarUrl(),
		MemberCount: int(conv.GetMemberCount()),
		// Three ways of saying it have been seen.
		Muted: settings.GetMuted() == 1 || value(settings.GetAttributes(), "a:mute_notification") == "1" ||
			value(settings.GetAttributes(), "a:conv_set_notification") == "2",
		Pinned:  settings.GetPinned() != 0,
		Request: core.GetRequestState() == 3 || settings.GetRequestState() == 3,
	}
	if chat.ShortID == 0 {
		chat.ShortID = core.GetShortId()
	}
	if badge, read := conv.GetBadge(), settings.GetReadBadge(); badge > read {
		chat.Unread = int(badge - read)
	}
	for _, m := range conv.GetMembers().GetEntries() {
		if m.GetUserId() != 0 {
			chat.Members = append(chat.Members, number(m.GetUserId()))
		}
	}
	if len(chat.Members) == 0 {
		chat.Members = peopleIn(chat.ID)
	}
	return chat
}

// peopleIn reads the two people from the ID of a chat, 0:1:<one>:<other>. Groups have a plain number.
func peopleIn(chatID string) []string {
	parts := strings.Split(chatID, ":")
	if len(parts) != 4 {
		return nil
	}
	if parts[2] == parts[3] {
		return parts[2:3]
	}
	return parts[2:]
}

func value(pairs []*pb.KV, key string) string {
	for _, p := range pairs {
		if p.GetKey() == key {
			return strings.TrimSpace(p.GetValue())
		}
	}
	return ""
}

func number(n uint64) string { return strconv.FormatUint(n, 10) }

// SetMuted switches the notifications of a chat off or on, on all devices of the account.
func (c *Client) SetMuted(ctx context.Context, chat Chat, muted bool) error {
	return c.set(ctx, chat, "mute", &pb.SettingsRequest{Muted: new(flag(muted))}, func(s *pb.Settings) bool { return s.GetMuted() == flag(muted) })
}

// SetPinned puts a chat at the top of the list, or takes it away from there.
func (c *Client) SetPinned(ctx context.Context, chat Chat, pinned bool) error {
	return c.set(ctx, chat, "pin", &pb.SettingsRequest{Pinned: new(flag(pinned))}, func(s *pb.Settings) bool { return (s.GetPinned() != 0) == pinned })
}

func (c *Client) set(ctx context.Context, chat Chat, name string, r *pb.SettingsRequest, done func(*pb.Settings) bool) error {
	r.ConversationId, r.ShortId, r.Type = &chat.ID, &chat.ShortID, new(chat.kind())
	answer, err := c.call(ctx, name, "/v1/conversation/set_setting_info", wire.Settings, chat.inbox(), &pb.Body{Settings: r}, false)
	if err != nil {
		return err
	}
	if s := answer.GetSettings().GetSettings(); s != nil && !done(s) {
		return &APIError{Call: name, Message: "TikTok did not apply the change"}
	}
	return nil
}

func flag(on bool) uint64 {
	if on {
		return 1
	}
	return 0
}

// OpenChat returns the chat with a person, and makes it if there is none yet. Nothing is sent.
func (c *Client) OpenChat(ctx context.Context, userID string) (Chat, error) {
	p, err := c.page(ctx)
	if err != nil {
		return Chat{}, err
	}
	self, err1 := strconv.ParseUint(p.self.ID, 10, 64)
	other, err2 := strconv.ParseUint(userID, 10, 64)
	if err := errors.Join(err1, err2); err != nil {
		return Chat{}, errors.New("a user ID is a number")
	}
	body := &pb.Body{CreateChat: &pb.CreateChatRequest{Type: new(uint64(1)), UserIds: []uint64{self, other}, ClientId: new(newID())}}
	answer, err := c.call(ctx, "open chat", "/v2/conversation/create", wire.CreateChat, wire.InboxPeople, body, false)
	if err != nil {
		return Chat{}, err
	}
	result := answer.GetCreateChat()
	if err := refused("open chat", result.GetStatus(), result.GetCheckCode(), result.GetCheckMessage()); err != nil {
		return Chat{}, err
	}
	chat := chatFrom(result.GetConversation())
	if !slices.Contains(chat.Members, userID) {
		return Chat{}, errors.New("open chat: TikTok answered with another chat")
	}
	return chat, nil
}
