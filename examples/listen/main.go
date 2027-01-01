// Listen prints the chats and then what arrives, with the session.json of the login example.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"

	"github.com/panoti/tikchat-go"
)

func main() {
	log.SetFlags(0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	data, err := os.ReadFile("session.json")
	if err != nil {
		log.Fatal(err)
	}
	var session tikchat.Session
	if err := json.Unmarshal(data, &session); err != nil {
		log.Fatal(err)
	}
	client, err := tikchat.Login(ctx, session, tikchat.Options{OnSession: save})
	if err != nil {
		log.Fatal(err)
	}
	chats, err := client.Chats(ctx, 0)
	if err != nil {
		log.Fatal(err)
	}
	for _, chat := range chats {
		fmt.Println(chat.ID, chat.Name, "unread:", chat.Unread)
	}
	log.Println(client.Listen(ctx, func(event tikchat.Event) {
		switch e := event.(type) {
		case tikchat.NewMessage:
			fmt.Println(e.Time.Format("15:04"), e.SenderID, "in", e.ChatID, "wrote", e.Kind, e.Text)
		case tikchat.Disconnected:
			fmt.Println("disconnected, again in", e.Retry)
		default:
			fmt.Printf("%T %+v\n", e, e)
		}
	}))
}

// save keeps the cookies that TikTok renews. An old session stops working after a while.
func save(session tikchat.Session) {
	data, err := json.Marshal(session)
	if err == nil {
		err = os.WriteFile("session.json", data, 0o600)
	}
	if err != nil {
		log.Println("cannot save the session:", err)
	}
}
