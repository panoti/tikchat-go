//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/panoti/tikchat-go"
)

// client is shared: every login is one more thing for TikTok to look at.
var client *tikchat.Client

func TestMain(m *testing.M) {
	code, err := run(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		code = 1
	}
	os.Exit(code)
}

func run(m *testing.M) (int, error) {
	file := os.Getenv("TIKCHAT_SESSION")
	if file == "" {
		return 0, errors.New("TIKCHAT_SESSION is not set; make a session with examples/login")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return 0, err
	}
	var session tikchat.Session
	if err := json.Unmarshal(data, &session); err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// Saved at once, so that a test that breaks does not lose the new cookies.
	save := func(s tikchat.Session) {
		data, err := json.Marshal(s)
		if err == nil {
			err = os.WriteFile(file, data, 0o600)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "e2e: the session is not saved:", err)
		}
	}
	if client, err = tikchat.Login(ctx, session, tikchat.Options{OnSession: save}); err != nil {
		return 0, err
	}
	return m.Run(), nil
}

// stop ends everything when TikTok wants a pause or a new login: going on would make it worse.
func stop(t *testing.T, err error) {
	t.Helper()
	_, slow := errors.AsType[*tikchat.SlowDownError](err)
	if slow || errors.Is(err, tikchat.ErrSessionRefused) {
		fmt.Fprintln(os.Stderr, "e2e: stopped:", err)
		os.Exit(1)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestReading(t *testing.T) {
	ctx := t.Context()
	self, err := client.Self(ctx)
	stop(t, err)
	chats, err := client.Chats(ctx, 0)
	stop(t, err)
	counts := map[string]int{}
	for _, c := range chats {
		counts["chats"]++
		for name, yes := range map[string]bool{
			"groups": c.Group, "muted": c.Muted, "pinned": c.Pinned, "unread": c.Unread > 0, "requests": c.Request,
			"without a name": c.Group && c.Name == "", "without people": len(c.Members) == 0, "without a short ID": c.ShortID == 0, "without a message": c.Last == nil,
			"with myself": !c.Group && c.Peer(self.ID) == self.ID,
		} {
			if yes {
				counts[name]++
			}
		}
	}
	t.Logf("%v", counts)
	if len(chats) == 0 {
		t.Fatal("no chats: does TikTok keep them on other servers?")
	}

	kinds := map[string]int{}
	for _, chat := range chats[:min(3, len(chats))] {
		var cursor uint64
		for range 2 {
			time.Sleep(time.Second)
			page, err := client.History(ctx, chat, cursor)
			stop(t, err)
			for i, m := range page.Messages {
				kinds[fmt.Sprintf("%s %d", m.Kind, m.Type)]++
				if m.ID == "" || m.SenderID == "" || m.ChatID != chat.ID || m.Time.Year() < 2016 || m.Time.After(time.Now().Add(time.Hour)) {
					t.Errorf("a %s without an ID, a sender or a good time", m.Kind)
				}
				if i > 0 && m.Index <= page.Messages[i-1].Index {
					t.Error("messages are not in order")
				}
			}
			if cursor = page.Next; cursor == 0 {
				break
			}
		}
	}
	t.Logf("%v", kinds)

	if peer := chats[0].Peer(self.ID); peer != "" {
		users, err := client.Users(ctx, peer)
		if _, refused := errors.AsType[*tikchat.APIError](err); refused {
			t.Logf("profiles are refused: %v", err)
		} else {
			stop(t, err)
			t.Logf("profile found: %v", users[peer].Name != "")
		}
	}
}

// TestListening waits for the live connection. With TIKCHAT_CHAT it sends a text and waits for it to come back.
func TestListening(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	events, ended := make(chan tikchat.Event, 1000), make(chan error, 1)
	go func() { ended <- client.Listen(ctx, func(e tikchat.Event) { events <- e }) }()
	wait := func(what string, found func(tikchat.Event) bool) {
		t.Helper()
		for {
			select {
			case e := <-events:
				if d, ok := e.(tikchat.Disconnected); ok {
					stop(t, d.Err)
				}
				if found(e) {
					return
				}
			case err := <-ended:
				t.Fatalf("waiting for %s: %v", what, err)
			}
		}
	}
	wait("the connection", func(e tikchat.Event) bool { _, ok := e.(tikchat.Connected); return ok })

	id := os.Getenv("TIKCHAT_CHAT")
	if id == "" {
		t.Log("TIKCHAT_CHAT is not set, so nothing is sent")
		return
	}
	chats, err := client.Chats(ctx, 0)
	stop(t, err)
	for _, chat := range chats {
		if chat.ID != id {
			continue
		}
		sent, err := client.SendText(ctx, chat, "tikchat-go test, please ignore", nil)
		stop(t, err)
		wait("the sent message", func(e tikchat.Event) bool {
			m, ok := e.(tikchat.NewMessage)
			return ok && m.ID == sent.ID && m.ClientID == sent.ClientID
		})
		return
	}
	t.Fatal("there is no chat with the ID of TIKCHAT_CHAT")
}
