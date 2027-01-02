package tikchat

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/panoti/tikchat-go/internal/pb"
	"github.com/panoti/tikchat-go/internal/wire"
)

// Page is a part of a chat's history.
type Page struct {
	// Messages, the oldest first.
	Messages []Message
	// Next is the cursor of the page before this one, 0 if there is none.
	Next uint64
}

// History reads up to 20 messages of a chat. Cursor 0 is the newest page; go on with Next.
func (c *Client) History(ctx context.Context, chat Chat, cursor uint64) (Page, error) {
	p, err := c.page(ctx)
	if err != nil {
		return Page{}, err
	}
	answer, err := c.call(ctx, "history", "/v1/message/get_by_conversation", wire.History, chat.inbox(), &pb.Body{History: &pb.HistoryRequest{
		ConversationId: &chat.ID, Type: new(chat.kind()), ShortId: &chat.ShortID,
		Direction: new(uint64(1)), Cursor: &cursor, Count: new(uint64(20)),
	}}, false)
	if err != nil {
		return Page{}, err
	}
	return pageFrom(answer.GetHistory(), cursor, p.self.ID), nil
}

// Reload reads one message again, for a new address of its file: [Client.Listen] brings photos without one, and addresses expire.
// It needs the ID and the Index of the message, and returns [ErrNoMessage] if TikTok doesn't have it.
func (c *Client) Reload(ctx context.Context, chat Chat, message Message) (Message, error) {
	p, err := c.page(ctx)
	if err != nil {
		return Message{}, err
	}
	id := parseID(message.ID)
	if id == 0 || message.Index == 0 {
		return Message{}, errors.New("reload: the message has no ID or no index")
	}
	answer, err := c.call(ctx, "reload", "/v1/message/get", wire.Reload, chat.inbox(), &pb.Body{Reload: &pb.ReloadRequest{
		ConversationId: &chat.ID, Type: new(chat.kind()), ShortId: &chat.ShortID,
		Messages: []*pb.MessagePlace{{ServerId: &id, Index: &message.Index}},
	}}, false)
	if err != nil {
		return Message{}, err
	}
	for _, b := range answer.GetReload().GetMessages() {
		if b.GetServerId() != id {
			continue
		}
		if m := messageFrom(b, p.self.ID); m != nil {
			return *m, nil
		}
	}
	return Message{}, ErrNoMessage
}

func pageFrom(list *pb.MessageList, cursor uint64, self string) Page {
	var page Page
	var oldest uint64
	for _, b := range list.GetMessages() {
		if at := b.GetIndex(); at != 0 && (oldest == 0 || at < oldest) {
			oldest = at
		}
		if m := messageFrom(b, self); m != nil {
			page.Messages = append(page.Messages, *m)
		}
	}
	slices.SortStableFunc(page.Messages, func(a, b Message) int { return cmp.Compare(a.Index, b.Index) })
	next := cmp.Or(list.GetNextCursor(), oldest)
	// The same cursor again would never end.
	if oldest != 0 && next != cursor && (list.HasMore == nil || list.GetHasMore() != 0) {
		page.Next = next
	}
	return page
}
