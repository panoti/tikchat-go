package tikchat

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pierrec/lz4/v4"
	"google.golang.org/protobuf/proto"

	"github.com/panoti/tikchat-go/internal/pb"
)

// Everything here is made up. IDs start with 999.
const (
	me      = "9990000000000000001"
	friend  = "9990000000000000002"
	third   = "9990000000000000003"
	people  = "0:1:" + me + ":" + friend
	group   = "9990000000000000777"
	shortID = 9990000000000000555
)

var (
	dm        = Chat{ID: people, ShortID: shortID}
	groupChat = Chat{ID: group, ShortID: shortID, Group: true}
)

// fake is TikTok: all its servers in one. Every address goes here, whatever its host.
type fake struct {
	t *testing.T
	s *httptest.Server

	mu       sync.Mutex
	handlers map[string]http.HandlerFunc // by path
	requests []*recorded
	live     chan []byte // frames for the live connection; closing it ends the connection
}

type recorded struct {
	Method, Host, Path string
	Query              url.Values
	Header             http.Header
	Body               []byte
}

func (r *recorded) message(t *testing.T) *pb.Request {
	t.Helper()
	var m pb.Request
	if err := proto.Unmarshal(r.Body, &m); err != nil {
		t.Fatal(err)
	}
	return &m
}

func newFake(t *testing.T) *fake {
	f := &fake{t: t, handlers: map[string]http.HandlerFunc{}, live: make(chan []byte, 100)}
	f.s = httptest.NewServer(f)
	t.Cleanup(f.s.Close)
	f.on("/messages", text200(pageHTML("")))
	f.on("/ws/v2", f.serveLive)
	return f
}

func (f *fake) on(path string, h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handlers[path] = h
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	f.mu.Lock()
	f.requests = append(f.requests, &recorded{r.Method, r.Host, r.URL.Path, r.URL.Query(), r.Header.Clone(), body})
	h := f.handlers[r.URL.Path]
	f.mu.Unlock()
	if h == nil {
		f.t.Errorf("unexpected request: %s %s%s", r.Method, r.Host, r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
		return
	}
	h(w, r)
}

// RoundTrip sends a request to the fake instead of its host.
func (f *fake) RoundTrip(r *http.Request) (*http.Response, error) {
	to := r.Clone(r.Context())
	to.Host = r.URL.Host
	to.URL.Scheme, to.URL.Host = "http", strings.TrimPrefix(f.s.URL, "http://")
	resp, err := f.s.Client().Transport.RoundTrip(to)
	if resp != nil {
		resp.Request = r
	}
	return resp, err
}

// to are the requests to a path so far.
func (f *fake) to(path string) []*recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	var found []*recorded
	for _, r := range f.requests {
		if r.Path == path {
			found = append(found, r)
		}
	}
	return found
}

// only is the single request to a path.
func (f *fake) only(path string) *recorded {
	f.t.Helper()
	all := f.to(path)
	if len(all) != 1 {
		f.t.Fatalf("%d requests to %s, want 1", len(all), path)
	}
	return all[0]
}

func (f *fake) serveLive(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		f.t.Error(err)
		return
	}
	defer conn.CloseNow()
	ctx := conn.CloseRead(context.Background())
	for {
		f.mu.Lock()
		live := f.live
		f.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case data, ok := <-live:
			if !ok {
				return
			}
			if conn.Write(ctx, websocket.MessageBinary, data) != nil {
				return
			}
		}
	}
}

func (f *fake) client() *Client {
	f.t.Helper()
	c, err := newClient(testSession(), Options{Transport: f, TimeZone: "Europe/Paris"})
	if err != nil {
		f.t.Fatal(err)
	}
	c.pageRetry, c.pageGap, c.sendGap, c.redial = time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond
	return c
}

func testSession() Session {
	return Session{
		Cookies: "sessionid=secret-session; ttwid=1%7Cabc; msToken=token-1; s_v_web_id=verify_1",
		Headers: map[string]string{"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Test", "Accept-Language": "fr-FR,fr;q=0.9"},
	}
}

func pageHTML(domains string) string {
	if domains == "" {
		domains = `"imApi":"https://im-api-test.tiktok.com","imFrontier":"wss://im-ws-test.tiktok.com/ws/v2"`
	}
	return `<html><script id="__UNIVERSAL_DATA_FOR_REHYDRATION__" type="application/json">{"__DEFAULT_SCOPE__":{
		"webapp.app-context":{"wid":"9990000000000000042","region":"FR","user":{"uid":"` + me + `","uniqueId":"me.test","nickName":"Me","avatarUri":["https://p16.example.com/me.webp"]}},
		"webapp.biz-context":{"domains":{` + domains + `}}}}</script></html>`
}

func text200(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) }
}

func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

// answers is a handler for a call of the chat server.
func answers(t *testing.T, body *pb.ResponseBody) http.HandlerFunc {
	return protobuf(t, &pb.Response{Type: new(uint64(1)), Status: new(uint64(0)), Message: new("OK"), Body: body})
}

func protobuf(t *testing.T, m proto.Message) http.HandlerFunc {
	data := marshal(t, m)
	return func(w http.ResponseWriter, _ *http.Request) { w.Write(data) }
}

func marshal(t *testing.T, m proto.Message) []byte {
	t.Helper()
	data, err := proto.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// push sends something over the live connection.
func (f *fake) push(r *pb.Response, packed bool) {
	f.t.Helper()
	frame := &pb.Frame{Sequence: new(uint64(1)), Payload: marshal(f.t, r)}
	if packed {
		out := make([]byte, lz4.CompressBlockBound(len(frame.Payload)))
		n, err := lz4.CompressBlock(frame.Payload, out, nil)
		if err != nil || n == 0 {
			f.t.Fatalf("lz4: %d, %v", n, err)
		}
		frame.Encoding, frame.Payload = []byte("__lz4"), out[:n]
	}
	f.live <- marshal(f.t, frame)
}

func pushed(chat string, b *pb.MessageBody) *pb.Response {
	return &pb.Response{Type: new(uint64(500)), Body: &pb.ResponseBody{NewMessage: &pb.NewMessage{ConversationId: &chat, Message: b}}}
}

func body(id uint64, content string, tags ...string) *pb.MessageBody {
	b := &pb.MessageBody{
		ConversationId: new(people), ConversationType: new(uint64(1)), ConversationShortId: new(uint64(shortID)), ServerId: &id, Type: new(uint64(7)),
		Index: new(uint64(1700000000000000 + id%1000)), CreatedAt: new(uint64(1700000000123)), Cursor: new(uint64(1600000000000000 + id%1000)),
		Sender: new(parseID(friend)), SenderSecUid: new("sec-friend"), Content: []byte(content),
	}
	for i := 0; i < len(tags); i += 2 {
		b.Tags = append(b.Tags, &pb.Tag{Key: &tags[i], Value: []byte(tags[i+1])})
	}
	return b
}

func equal(t *testing.T, what string, got, want any) {
	t.Helper()
	if g, w := fmt.Sprintf("%+v", got), fmt.Sprintf("%+v", want); g != w {
		t.Errorf("%s:\n got %s\nwant %s", what, g, w)
	}
}
