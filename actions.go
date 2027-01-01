package tikchat

import (
	"context"

	"github.com/panoti/tikchat-go/internal/pb"
	"github.com/panoti/tikchat-go/internal/wire"
)

// React puts an emoji under a message, or takes it back.
func (c *Client) React(ctx context.Context, chat Chat, messageID, emoji string, remove bool) error {
	p, err := c.page(ctx)
	if err != nil {
		return err
	}
	_, err = c.call(ctx, "react", "/v1/message/set_property", wire.Reaction, chat.inbox(), &pb.Body{Reaction: &pb.ReactionRequest{
		Ticket: new("deprecated"),
		Change: &pb.ReactionChange{
			ConversationId: &chat.ID, Type: new(chat.kind()), ShortId: &chat.ShortID, ServerId: new(parseID(messageID)),
			ClientId: new(newID()),
			Edits:    []*pb.ReactionEdit{{Operation: new(flag(remove)), Key: new("e:" + emoji), UserId: &p.self.ID}},
		},
	}}, true)
	return err
}

// Recall deletes an own message for everybody.
func (c *Client) Recall(ctx context.Context, chat Chat, messageID string) error {
	body := &pb.Body{Recall: target(chat, messageID)}
	_, err := c.call(ctx, "recall", "/v1/message/recall", wire.Recall, chat.inbox(), body, false)
	return err
}

// Hide deletes a message for the own account only.
func (c *Client) Hide(ctx context.Context, chat Chat, messageID string) error {
	body := &pb.Body{Hide: target(chat, messageID)}
	_, err := c.call(ctx, "hide", "/v1/message/delete", wire.Hide, chat.inbox(), body, false)
	return err
}

func target(chat Chat, messageID string) *pb.MessageTarget {
	return &pb.MessageTarget{ConversationId: &chat.ID, ShortId: &chat.ShortID, Type: new(chat.kind()), ServerId: new(parseID(messageID))}
}

// MarkSeen tells TikTok that everything up to this message was read. index is [Message.Index].
func (c *Client) MarkSeen(ctx context.Context, chat Chat, index uint64) error {
	_, err := c.call(ctx, "mark seen", "/v3/conversation/mark_read", wire.MarkRead, chat.inbox(), &pb.Body{MarkRead: &pb.MarkReadRequest{
		ConversationId: &chat.ID, ShortId: &chat.ShortID, Type: new(chat.kind()), Index: &index,
		Unread: new(uint64(0)), TotalUnread: new(uint64(0)),
	}}, false)
	return err
}

// Typing shows "typing" for a few seconds. Repeat it while it goes on.
func (c *Client) Typing(ctx context.Context, chat Chat) error {
	_, err := c.call(ctx, "typing", "/v1/client/input_status", wire.Typing, chat.inbox(), &pb.Body{Typing: &pb.TypingRequest{
		ConversationId: &chat.ID, Status: new(uint64(1)), ShortId: &chat.ShortID, Unknown_4: new(uint64(3)),
	}}, false)
	return err
}
