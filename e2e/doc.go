// Package e2e tests against the real TikTok, by hand only. The tests need the build tag e2e and a saved session, so
// "go test ./..." and CI never run them:
//
//	TIKCHAT_SESSION=~/.tikchat/session.json go test -tags e2e -v -count=1 ./e2e
//
// They log in, read the chats and a little history, and listen for a moment. Only with TIKCHAT_CHAT=<id of a chat> they also
// send one text there. They change nothing else, and print counts and kinds, never names, IDs or texts.
package e2e
