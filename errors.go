package tikchat

import (
	"errors"

	"github.com/panoti/tikchat-go/internal/web"
)

var (
	// ErrSessionRefused means that the login is over and a new one is needed. Do not try again with the same session.
	ErrSessionRefused = web.ErrSessionRefused
	// ErrSendUnknown means that a message was sent but the answer got lost. It may have arrived: do not send it again
	// without looking.
	ErrSendUnknown = errors.New("it is not known whether TikTok got the message")
	// ErrNoMessage means that TikTok doesn't have the message: it was deleted, or it is so new that it is not there yet.
	ErrNoMessage = errors.New("TikTok doesn't have the message")
)

type (
	// SlowDownError means that TikTok wants a pause. Until it is over, all calls return this error without a request.
	SlowDownError = web.SlowDownError
	// APIError is one call that TikTok refused, such as a message to somebody who takes none. Do not repeat it.
	APIError = web.APIError
)
