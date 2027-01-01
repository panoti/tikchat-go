package tikchat

import "time"

// Event is one of the types below.
type Event any

type (
	// Connected comes after every (re)connect. What happened before is not sent again: look for it with [Client.Chats] and
	// [Client.History].
	Connected struct{}
	// Disconnected comes when the live connection is lost. It is tried again after Retry.
	Disconnected struct {
		Err   error
		Retry time.Duration
	}
	// NewMessage is a message, also the own ones from every device.
	NewMessage struct{ Message }
	// Recalled is a message that was deleted for everybody.
	Recalled struct{ ChatID, MessageID, UserID string }
	// Hidden is a message the owner deleted for themselves on another device.
	Hidden struct{ ChatID, MessageID string }
	// Reacted is an emoji that was put under a message, or taken back.
	Reacted struct {
		ChatID, MessageID, UserID string
		Emoji                     string
		Removed                   bool
	}
	// SeenBy says how far somebody has read. It can be the owner, on another device.
	SeenBy struct {
		ChatID, UserID string
		// MessageID can be empty.
		MessageID string
		Index     uint64
	}
	// IsTyping comes every few seconds while somebody types.
	IsTyping struct{ ChatID, UserID string }
	// ChatChanged means that something about a group is different, such as its name or its people.
	ChatChanged struct{ ChatID string }
)
