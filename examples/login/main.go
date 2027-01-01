// Login makes a session file from a browser where you are logged in to TikTok.
//
//  1. Open https://www.tiktok.com/messages in a private window, log in, and open the developer tools (F12), tab "Network".
//  2. Reload the page. Right-click the first request ("messages"), then Copy, Copy as cURL (on Windows: bash).
//  3. Run this, paste, and press Ctrl+D. Then close the private window without logging out.
//
// Whoever has the file session.json has your account.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/panoti/tikchat-go"
)

func main() {
	log.SetFlags(0)
	fmt.Fprintln(os.Stderr, "Paste the cURL text, then press Ctrl+D:")
	command, err := io.ReadAll(os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
	session, err := tikchat.ParseCURL(string(command))
	if err != nil {
		log.Fatal(err)
	}
	client, err := tikchat.Login(context.Background(), session, tikchat.Options{})
	if err != nil {
		log.Fatal(err)
	}
	self, err := client.Self(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	data, err := json.Marshal(client.Session())
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("session.json", data, 0o600); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Logged in as %s (@%s), saved in session.json\n", self.Name, self.Username)
}
