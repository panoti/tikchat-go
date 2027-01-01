package wire

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/pierrec/lz4/v4"
	"google.golang.org/protobuf/proto"

	"github.com/panoti/tikchat-go/internal/pb"
	"github.com/panoti/tikchat-go/internal/web"
)

func TestProof(t *testing.T) {
	const address = "https://im-api.tiktok.com/v1/message/send"
	p, err := NewProof("POST", address)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(p.Token, ".")
	if len(parts) != 3 {
		t.Fatalf("%d parts", len(parts))
	}
	read := func(s string) []byte {
		data, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var header struct {
		Alg, Typ string
		JWK      struct{ X, Y string }
	}
	var claims struct{ HTM, HTU, JTI string }
	if err := errors.Join(json.Unmarshal(read(parts[0]), &header), json.Unmarshal(read(parts[1]), &claims)); err != nil {
		t.Fatal(err)
	}
	if header.Alg != "ES256" || header.Typ != "dpop+jwt" || claims.HTM != "POST" || claims.HTU != address || claims.JTI == "" {
		t.Errorf("header %+v, claims %+v", header, claims)
	}
	public, _ := base64.StdEncoding.DecodeString(p.PublicKey)
	if !bytes.Equal(public, append(append([]byte{4}, read(header.JWK.X)...), read(header.JWK.Y)...)) {
		t.Error("two different keys")
	}
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), public)
	if err != nil {
		t.Fatal(err)
	}
	hash, signature := sha256.Sum256([]byte(parts[0]+"."+parts[1])), read(parts[2])
	if !ecdsa.Verify(key, hash[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
		t.Error("the signature is wrong")
	}
	if other, _ := NewProof("POST", address); other.PublicKey == p.PublicKey {
		t.Error("the same key twice")
	}
}

func TestSystem(t *testing.T) {
	for agent, want := range map[string]string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64)": "windows Win32", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)": "mac MacIntel", "Mozilla/5.0 (X11; Linux x86_64)": "linux Linux x86_64",
	} {
		if system, platform := (Browser{UserAgent: agent}).system(); system+" "+platform != want {
			t.Errorf("%s: %s %s", agent, system, platform)
		}
	}
}

func encode(t *testing.T, m proto.Message) []byte {
	data, err := proto.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDecode(t *testing.T) {
	_, err := Decode("send", encode(t, &pb.Response{Type: new(uint64(100)), Status: new(uint64(5)), Message: new("no")}))
	if e, ok := errors.AsType[*web.APIError](err); !ok || *e != (web.APIError{Call: "send", Code: 5, Message: "no"}) {
		t.Errorf("error: %v", err)
	}
	for name, data := range map[string][]byte{"nothing": nil, "a page": []byte("<html>"), "only a number": encode(t, &pb.Response{Sequence: new(uint64(1))})} {
		if _, err := Decode("send", data); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if b, err := Decode("send", encode(t, &pb.Response{Type: new(uint64(604))})); err != nil || b.GetSend() != nil {
		t.Errorf("without a body: %v", err)
	}
}

func TestDecodeFrame(t *testing.T) {
	pack := func(data []byte) []byte {
		out := make([]byte, lz4.CompressBlockBound(len(data)))
		n, err := lz4.CompressBlock(data, out, nil)
		if err != nil {
			t.Fatal(err)
		}
		return out[:n]
	}
	frame := func(payload []byte, encoding string) []byte {
		return encode(t, &pb.Frame{Encoding: []byte(encoding), Payload: payload})
	}
	for _, size := range []int{1000, 100_000, 8 << 20} {
		want := strings.Repeat("a", size)
		r, err := DecodeFrame(frame(pack(encode(t, &pb.Response{Message: &want})), "__lz4"))
		if err != nil || r.GetMessage() != want {
			t.Errorf("%d bytes: %v", size, err)
		}
	}
	if r, err := DecodeFrame(frame(nil, "")); r != nil || err != nil {
		t.Errorf("empty frame: %v, %v", r, err)
	}
	for name, data := range map[string][]byte{
		"no frame": []byte("\xff\xff"), "no message": frame([]byte("\xff\xff"), ""), "not packed": frame([]byte("\xf0"), "__lz4"),
		// A small frame must not fill the memory.
		"bomb": frame(pack(make([]byte, maxFrame+1)), "__lz4"),
	} {
		if _, err := DecodeFrame(data); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
