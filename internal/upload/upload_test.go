package upload

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/panoti/tikchat-go/internal/web"
)

var permit = Permit{Host: "up.tiktok.com", Service: "svc", KeyID: "AKTEST", Secret: "secret", Token: "sts"}

func TestSign(t *testing.T) {
	at := time.Date(2027, 1, 1, 10, 11, 12, 0, time.UTC)
	// Computed with another program.
	for _, test := range []struct{ service, method, query, body, want string }{
		{"imagex", "GET", "Action=ApplyImageUpload&FileExtension=.png&s=abc", "",
			"AWS4-HMAC-SHA256 Credential=AKTEST/20270101/cn-north-1/imagex/aws4_request, SignedHeaders=x-amz-date;x-amz-security-token, Signature=e14e54b2cffdea19ebb7ceeee0eee35f3c3832a61b8fd19b52b9d1ad6791f899"},
		{"vod", "POST", "Action=CommitUploadInner&SpaceName=tiktok-dm", `{"a":1}`,
			"AWS4-HMAC-SHA256 Credential=AKTEST/20270101/cn-north-1/vod/aws4_request, SignedHeaders=x-amz-content-sha256;x-amz-date;x-amz-security-token, Signature=c2ea4123dac5af52df2bef1f7e4c9a77e57456d630a530a1fe6e6799117c7cd7"},
	} {
		header := job{permit: permit, service: test.service}.sign(test.method, test.query, []byte(test.body), at)
		if header["Authorization"] != test.want {
			t.Errorf("%s:\n got %s\nwant %s", test.service, header["Authorization"], test.want)
		}
	}
}

func TestEscape(t *testing.T) {
	if got := escape("a b+c/d~e.é=&"); got != "a%20b%2Bc%2Fd~e.%C3%A9%3D%26" {
		t.Error(got)
	}
}

// script answers by Action, and "upload" for the file itself.
type script map[string]string

func (s script) do(t *testing.T, log *[]string) Do {
	return func(_ context.Context, _, method, address string, header map[string]string, body []byte) (*web.Answer, error) {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		action := u.Query().Get("Action")
		if action == "" {
			action = "upload"
			*log = append(*log, fmt.Sprintf("%s %s %s %s %s", method, address, header["Authorization"], header["Content-CRC32"], body))
		} else {
			names := []string{}
			for part := range strings.SplitSeq(u.RawQuery, "&") {
				name, _, _ := strings.Cut(part, "=")
				names = append(names, name)
			}
			*log = append(*log, fmt.Sprintf("%s %s %s %s", method, u.Host, strings.Join(names, ","), body))
		}
		answer, ok := s[action]
		if !ok {
			return nil, errors.New("no connection")
		}
		return &web.Answer{Body: []byte(answer)}, nil
	}
}

var photos = script{
	"ApplyImageUpload":  `{"Result":{"UploadAddress":{"StoreInfos":[{"StoreUri":"tos/p","Auth":"Space/p"}],"UploadHosts":["a.example.com"],"SessionKey":"key"}}}`,
	"upload":            `{"code":2000}`,
	"CommitImageUpload": `{"Result":{"Results":[{"Encryption":{"Uri":"enc","SecretKey":"aabb","Extra":{"img_width":"80","img_height":"60","img_size":"5"}}}],"PluginResult":[{"ImageUri":"plug","ImageWidth":81,"ImageHeight":61,"ImageSize":6}]}}`,
}

func TestPhoto(t *testing.T) {
	var log []string
	f, err := Photo(t.Context(), photos.do(t, &log), permit, []byte("123456789"), "A.PNG")
	if err != nil {
		t.Fatal(err)
	}
	if *f != (File{ID: "plug", Key: "aabb", Width: 81, Height: 61, Size: 6}) {
		t.Errorf("file: %+v", f)
	}
	want := []string{
		"GET up.tiktok.com Action,FileExtension,FileSize,ServiceId,Version,s ",
		"POST https://a.example.com/upload/v1/tos/p Space/p cbf43926 123456789",
		`POST up.tiktok.com Action,ServiceId,Version {"Functions":[{"input":{"Config":{"copies":"cipher_v2"}},"name":"Encryption"}],"SessionKey":"key"}`,
	}
	if strings.Join(log, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests:\n%s\nwant:\n%s", strings.Join(log, "\n"), strings.Join(want, "\n"))
	}
}

func TestRefusedUploads(t *testing.T) {
	for name, change := range map[string]script{
		"no permission":  {"ApplyImageUpload": `{"ResponseMetadata":{"Error":{"Code":"Denied","Message":"no"}}}`},
		"no place":       {"ApplyImageUpload": `{"Result":{}}`},
		"no answer":      {"ApplyImageUpload": ``},
		"not taken":      {"upload": `{"code":4000,"message":"no"}`},
		"not encrypted":  {"CommitImageUpload": `{"Result":{"Results":[{}]}}`},
		"nothing at all": {"CommitImageUpload": `{"Result":{}}`},
	} {
		s := script{}
		for k, v := range photos {
			s[k] = v
		}
		for k, v := range change {
			s[k] = v
		}
		if f, err := Photo(t.Context(), s.do(t, new([]string)), permit, []byte("x"), "a.jpg"); err == nil {
			t.Errorf("%s: %+v", name, f)
		}
	}
	if _, err := Photo(t.Context(), photos.do(t, new([]string)), permit, nil, "a.jpg"); err == nil {
		t.Error("an empty file was uploaded")
	}
	if _, err := Video(t.Context(), photos.do(t, new([]string)), permit, []byte("x")); err == nil {
		t.Error("a lost connection is no error")
	}
}

func TestRandom(t *testing.T) {
	if a, b := random(), random(); len(a) != 11 || a == b {
		t.Error(a, b)
	}
	if !json.Valid([]byte(photos["CommitImageUpload"])) {
		t.Error("broken test data")
	}
}
