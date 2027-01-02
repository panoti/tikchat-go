// Package wire puts requests into TikTok's envelope and takes answers out of it.
package wire

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/pierrec/lz4/v4"
	"google.golang.org/protobuf/proto"

	"github.com/panoti/tikchat-go/internal/pb"
	"github.com/panoti/tikchat-go/internal/web"
)

// Kinds of requests and answers; also the numbers of their fields in Body and ResponseBody.
const (
	Send         = 100
	ChatList     = 203
	History      = 301
	Typing       = 411
	NewMessage   = 500
	Seen         = 501
	TypingNotice = 510
	MarkRead     = 604
	CreateChat   = 609
	Hide         = 701
	Recall       = 702
	Reaction     = 705
	Settings     = 921
	UploadConfig = 2059
	Reload       = 2200
)

// Inboxes.
const (
	InboxPeople = 0
	InboxGroups = 1
)

// Browser is what a request says about the browser the login comes from.
type Browser struct {
	DeviceID  string
	Region    string
	Language  string // "en"
	TimeZone  string // "Europe/Paris"
	UserAgent string
	// From the cookies.
	VerifyFP, MsToken string
}

// Request is one request without its envelope.
type Request struct {
	Type     uint64
	Sequence uint64
	Inbox    uint64
	Body     *pb.Body
	// Proof is set for calls that need one.
	Proof *Proof
}

// Encode puts a request into its envelope.
func (r Request) Encode(b Browser) ([]byte, error) {
	return proto.Marshal(&pb.Request{
		Type:          &r.Type,
		Sequence:      &r.Sequence,
		ClientVersion: new("1.6.0"),
		Token:         new(""),
		Platform:      new(uint64(3)),
		Inbox:         &r.Inbox,
		Build:         new(""),
		Body:          r.Body,
		DeviceId:      &b.DeviceID,
		Client:        new("web"),
		Metadata:      b.metadata(r.Proof),
		FinalFlag:     new(uint64(1)),
	})
}

func (b Browser) metadata(proof *Proof) []*pb.KV {
	system, platform := b.system()
	pairs := [][2]string{
		{"aid", AppID},
		{"app_name", "tiktok_web"},
		{"channel", "web"},
		{"device_platform", "web_pc"},
		{"device_id", b.DeviceID},
		{"region", b.Region},
		{"priority_region", b.Region},
		{"os", system},
		{"referer", "https://www.tiktok.com/messages"},
		{"root_referer", ""},
		{"cookie_enabled", "true"},
		{"browser_language", b.Language},
		{"browser_platform", platform},
		{"browser_name", "Mozilla"},
		{"browser_version", b.UserAgent},
		{"browser_online", "true"},
		{"verifyFp", b.VerifyFP},
		{"app_language", b.Language},
		{"webcast_language", b.Language},
		{"tz_name", b.TimeZone},
		{"user_is_login", "true"},
		{"from_appID", AppID},
		{"locale", b.Language},
		{"user_agent", b.UserAgent},
		{"Web-Sdk-Ms-Token", b.MsToken},
	}
	if proof != nil {
		pairs = append(pairs, [][2]string{
			{"tt-ticket-guard-public-key", proof.PublicKey},
			{"tt-ticket-guard-client-data", ""},
			{"tt-ticket-guard-version", "2"},
			{"tt-ticket-guard-iteration-version", "0"},
			{"tt-ticket-guard-web-version", "1"},
		}...)
	}
	return KVs(pairs...)
}

// AppID is the number of TikTok's website.
const AppID = "1988"

func (b Browser) system() (system, platform string) {
	ua := []byte(b.UserAgent)
	switch {
	case bytes.Contains(ua, []byte("Windows")):
		return "windows", "Win32"
	case bytes.Contains(ua, []byte("Mac OS")):
		return "mac", "MacIntel"
	}
	return "linux", "Linux x86_64"
}

// KVs makes the list of pairs that several messages have.
func KVs(pairs ...[2]string) []*pb.KV {
	out := make([]*pb.KV, len(pairs))
	for i, p := range pairs {
		out[i] = &pb.KV{Key: &p[0], Value: &p[1]}
	}
	return out
}

// Decode takes an answer out of its envelope. A refusal becomes a [web.APIError].
func Decode(call string, data []byte) (*pb.ResponseBody, error) {
	var r pb.Response
	if err := proto.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("%s: unreadable answer: %w", call, err)
	}
	if status := r.GetStatus(); status != 0 {
		return nil, &web.APIError{Call: call, Code: int(status), Message: r.GetMessage()}
	}
	if r.Type == nil && r.Body == nil {
		return nil, fmt.Errorf("%s: empty answer", call)
	}
	return r.GetBody(), nil
}

// maxFrame is the limit for one unpacked message of the live connection.
const maxFrame = 16 << 20

// DecodeFrame reads one message of the live connection; nil if there is nothing in it.
func DecodeFrame(data []byte) (*pb.Response, error) {
	var f pb.Frame
	if err := proto.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("unreadable frame: %w", err)
	}
	payload := f.GetPayload()
	if len(payload) == 0 {
		return nil, nil
	}
	if string(f.GetEncoding()) == "__lz4" {
		var err error
		if payload, err = unpack(payload); err != nil {
			return nil, err
		}
	}
	var r pb.Response
	if err := proto.Unmarshal(payload, &r); err != nil {
		return nil, fmt.Errorf("unreadable frame: %w", err)
	}
	return &r, nil
}

// unpack tries larger and larger sizes, because the frame does not say how large the content is.
func unpack(packed []byte) ([]byte, error) {
	for size := max(len(packed)*4, 4096); ; size *= 4 {
		size = min(size, maxFrame)
		out := make([]byte, size)
		n, err := lz4.UncompressBlock(packed, out)
		if err == nil {
			return out[:n], nil
		}
		if size == maxFrame || !errors.Is(err, lz4.ErrInvalidSourceShortBuffer) {
			return nil, fmt.Errorf("frame cannot be unpacked: %w", err)
		}
	}
}
