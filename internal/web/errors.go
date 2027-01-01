// Package web makes the HTTP requests: it decides who gets the cookies, keeps them up to date, limits time and size, and
// turns refusals into errors the caller can tell apart.
package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ErrSessionRefused means that the login is over. Trying again with the same session does not help.
var ErrSessionRefused = errors.New("TikTok no longer accepts this login")

// SlowDownError means that TikTok asked for a pause. It counts for the whole account: until it is over, every call returns
// this error without a request.
type SlowDownError struct {
	Wait time.Duration
}

func (e *SlowDownError) Error() string {
	return fmt.Sprintf("TikTok asks to slow down, wait %s", e.Wait.Round(time.Second))
}

// APIError is one call that TikTok refused.
type APIError struct {
	// Call is the name of the call, such as "send".
	Call string
	// Code is TikTok's own code, or the HTTP status if there is none.
	Code int
	// Message is what TikTok says about it; often empty.
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("TikTok refused %q (code %d)", e.Call, e.Code)
	}
	return fmt.Sprintf("TikTok refused %q (code %d): %s", e.Call, e.Code, e.Message)
}

const (
	defaultPause = 30 * time.Second
	// A wrong header must not stop an account for a day.
	maxPause = 15 * time.Minute
)

// pauseFor is the pause an answer asks for, 0 for none.
func pauseFor(resp *http.Response) time.Duration {
	asked := retryAfter(resp.Header.Get("Retry-After"))
	switch {
	case resp.StatusCode == http.StatusTooManyRequests && asked == 0:
		return defaultPause
	case resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode == http.StatusServiceUnavailable:
		return min(asked, maxPause)
	}
	return 0
}

func retryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.Atoi(value); err == nil {
		// Large numbers would overflow a Duration.
		return time.Duration(min(max(seconds, 0), 1<<30)) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(time.Until(at), 0)
	}
	return 0
}
