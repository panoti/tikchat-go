# tikchat-go

[![CI](https://github.com/panoti/tikchat-go/actions/workflows/ci.yml/badge.svg)](https://github.com/panoti/tikchat-go/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/panoti/tikchat-go.svg)](https://pkg.go.dev/github.com/panoti/tikchat-go)

Unofficial TikTok chat API for Go: read your chats, receive messages live, and send. It works with personal accounts by acting as
the messages page of tiktok.com.

> [!WARNING]
> This is not made or approved by TikTok, and TikTok's terms may forbid it. **Your account can be restricted or closed.**
> Don't use it for mass messages, advertising or messages to strangers.

> [!NOTE]
> **Early version, the API can still change.** Tried with the real TikTok (January 2027): login, chats, history, profiles, the
> live connection and sending text. Everything else is so far only tested against a pretend TikTok.

## Installation

Needs Go 1.26 or newer.

```sh
go get github.com/panoti/tikchat-go
```

## Documentation

- [API reference](https://pkg.go.dev/github.com/panoti/tikchat-go) on pkg.go.dev.
- [`docs/PROTOCOL.md`](docs/PROTOCOL.md): how TikTok's chat works underneath, and how sure we are of each part.

## Basic Usages

### Log in

There is no login with a password or a QR code. Log in with a browser, then give the library what the browser sends:

1. Open <https://www.tiktok.com/messages> in a **private window**, log in, and open the developer tools (F12), tab *Network*.
2. Reload the page. Right-click the first request (`messages`) → *Copy* → *Copy as cURL* (on Windows: *bash*).
3. Close the private window, but don't log out: that would end the session.

```go
session, err := tikchat.ParseCURL(text)
client, err := tikchat.Login(ctx, session, tikchat.Options{
	// TikTok renews the cookies often. Save the session every time, and treat it like a password.
	OnSession: func(s tikchat.Session) { save(s) },
})
```

### Receive

```go
// Blocks until ctx is cancelled or the login is over.
err := client.Listen(ctx, func(event tikchat.Event) {
	switch e := event.(type) {
	case tikchat.NewMessage:
		fmt.Println(e.SenderID, "in", e.ChatID, "wrote", e.Text)
	case tikchat.Reacted, tikchat.Recalled, tikchat.SeenBy, tikchat.IsTyping:
		// ...
	}
})
```

- Events come one at a time, in order. Your own messages arrive too, from every device.
- `Listen` reconnects by itself. `Connected` comes after every reconnect: ask for what was missed with `Chats` and `History`.

### Read chats and old messages

```go
chats, err := client.Chats(ctx, 30) // about 30, newest first; 0 for all
page, err := client.History(ctx, chats[0], 0)
older, err := client.History(ctx, chats[0], page.Next) // as long as Next is not 0
users, err := client.Users(ctx, chats[0].Members...)
```

### Send

```go
sent, err := client.SendText(ctx, chat, "Hello", nil)
sent, err = client.SendText(ctx, chat, "An answer", &message)
sent, err = client.SendPhoto(ctx, chat, tikchat.Media{Data: data, Name: "photo.jpg"})
```

There is at least one second between two messages.

### React, recall, mark as read

```go
err := client.React(ctx, chat, message.ID, "❤️", false)
err = client.MarkSeen(ctx, chat, message.Index)
err = client.Recall(ctx, chat, sent.ID) // only your own messages
```

### Download

```go
if message.File != nil {
	data, mimeType, err := client.Download(ctx, *message.File, 50<<20) // at most 50 MB
}
```

### Handle errors

| Error (`errors.Is`, `errors.As`) | Meaning | What to do |
|---|---|---|
| `tikchat.ErrSessionRefused` | The login is over | Log in with the browser again |
| `tikchat.ErrSendUnknown` | The answer to a sent message got lost | Look whether it arrived; don't just send it again |
| `*tikchat.SlowDownError` | TikTok wants a pause | Wait as long as it says |
| `*tikchat.APIError` | TikTok refused a call; it has the code | Don't repeat it |
| anything else | Network, or TikTok is down | Try again later, slower each time |

## Example

- [`examples/login`](examples/login/main.go): make a session file from a browser.
- [`examples/listen`](examples/listen/main.go): print the chats and what arrives.

## Thanks

To the authors of [matrix-tiktok](https://github.com/httpjamesm/matrix-tiktok) and
[its copy by Dazaike](https://github.com/Dazaike/matrix-tiktok), who found out how TikTok's chat works.

## License

[MIT](LICENSE). The licences of the projects this is based on are in [`THIRD_PARTY.md`](THIRD_PARTY.md).
