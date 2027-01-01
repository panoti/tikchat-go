// Package upload puts photos and videos on TikTok's servers, before a message with them is sent.
//
// It takes three requests: ask for a place, upload, and say that it is done. The first and the last are signed like requests
// to Amazon's S3 (signature version 4).
package upload

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/panoti/tikchat-go/internal/web"
)

// Permit is a short-lived permission for one kind of file.
type Permit struct {
	Host, Service        string
	KeyID, Secret, Token string
}

// File is an uploaded file.
type File struct {
	ID string
	// Key is for photos: TikTok encrypts them and the message holds the key.
	Key string
	// Poster and Codec are for videos.
	Poster, Codec string
	Width, Height int
	Size          int
	Duration      time.Duration
}

// Do is web.Client.Upload.
type Do func(ctx context.Context, call, method, address string, header map[string]string, body []byte) (*web.Answer, error)

const (
	photoVersion = "2018-08-01"
	videoVersion = "2020-11-19"
	videoSpace   = "tiktok-dm"
)

// Photo uploads a photo.
func Photo(ctx context.Context, do Do, permit Permit, data []byte, name string) (*File, error) {
	extension := strings.ToLower(path.Ext(name))
	if extension == "" {
		extension = ".jpg"
	}
	j := job{do, permit, "imagex"}
	session, err := j.put(ctx, data, [][2]string{
		{"Action", "ApplyImageUpload"}, {"FileExtension", extension}, {"FileSize", strconv.Itoa(len(data))},
		{"ServiceId", permit.Service}, {"Version", photoVersion}, {"s", random()},
	})
	if err != nil {
		return nil, err
	}
	var done struct {
		Results []struct {
			Encryption struct {
				URI       string            `json:"Uri"`
				SecretKey string            `json:"SecretKey"`
				Extra     map[string]string `json:"Extra"`
			} `json:"Encryption"`
		} `json:"Results"`
		Plugin []struct {
			URI    string `json:"ImageUri"`
			Width  int    `json:"ImageWidth"`
			Height int    `json:"ImageHeight"`
			Size   int    `json:"ImageSize"`
		} `json:"PluginResult"`
	}
	err = j.signed(ctx, http.MethodPost, [][2]string{{"Action", "CommitImageUpload"}, {"ServiceId", permit.Service}, {"Version", photoVersion}},
		map[string]any{"SessionKey": session, "Functions": []any{map[string]any{
			"name": "Encryption", "input": map[string]any{"Config": map[string]string{"copies": "cipher_v2"}},
		}}}, &done)
	if err != nil {
		return nil, err
	}
	if len(done.Results) == 0 || done.Results[0].Encryption.URI == "" || done.Results[0].Encryption.SecretKey == "" {
		return nil, errors.New("upload: TikTok did not encrypt the photo")
	}
	e := done.Results[0].Encryption
	f := &File{ID: e.URI, Key: e.SecretKey, Width: atoi(e.Extra["img_width"]), Height: atoi(e.Extra["img_height"]), Size: atoi(e.Extra["img_size"])}
	if len(done.Plugin) > 0 {
		p := done.Plugin[0]
		if p.URI != "" {
			f.ID = p.URI
		}
		if p.Width > 0 && p.Height > 0 {
			f.Width, f.Height = p.Width, p.Height
		}
		if p.Size > 0 {
			f.Size = p.Size
		}
	}
	return f, nil
}

// Video uploads a video.
func Video(ctx context.Context, do Do, permit Permit, data []byte) (*File, error) {
	j := job{do, permit, "vod"}
	session, err := j.put(ctx, data, [][2]string{
		{"Action", "ApplyUploadInner"}, {"FileSize", strconv.Itoa(len(data))}, {"FileType", "video"}, {"IsInner", "1"},
		{"SpaceName", videoSpace}, {"Version", videoVersion}, {"s", random()},
	})
	if err != nil {
		return nil, err
	}
	var done struct {
		Results []struct {
			ID     string `json:"Vid"`
			Poster string `json:"PosterUri"`
			Meta   struct {
				Width    int     `json:"Width"`
				Height   int     `json:"Height"`
				Duration float64 `json:"Duration"`
				Size     int     `json:"Size"`
				Codec    string  `json:"Codec"`
			} `json:"VideoMeta"`
		} `json:"Results"`
	}
	err = j.signed(ctx, http.MethodPost, [][2]string{{"Action", "CommitUploadInner"}, {"SpaceName", videoSpace}, {"Version", videoVersion}},
		map[string]any{"SessionKey": session, "Functions": []any{map[string]any{
			"name": "Snapshot", "input": map[string]any{"SnapshotTime": 0, "SkipBlackDetect": true},
		}}}, &done)
	if err != nil {
		return nil, err
	}
	if len(done.Results) == 0 || done.Results[0].ID == "" {
		return nil, errors.New("upload: TikTok gave the video no ID")
	}
	r := done.Results[0]
	return &File{
		ID: r.ID, Poster: r.Poster, Codec: r.Meta.Codec, Width: r.Meta.Width, Height: r.Meta.Height, Size: r.Meta.Size,
		Duration: time.Duration(r.Meta.Duration * float64(time.Second)),
	}, nil
}

type job struct {
	do      Do
	permit  Permit
	service string // the one in the signature
}

type place struct {
	URI  string `json:"StoreUri"`
	Auth string `json:"Auth"`
}

// put asks for a place, uploads data there, and returns the key to finish with.
func (j job) put(ctx context.Context, data []byte, query [][2]string) (session string, err error) {
	if len(data) == 0 {
		return "", errors.New("upload: the file is empty")
	}
	var apply struct {
		Photo *struct {
			Places  []place  `json:"StoreInfos"`
			Hosts   []string `json:"UploadHosts"`
			Session string   `json:"SessionKey"`
		} `json:"UploadAddress"`
		Video *struct {
			Nodes []struct {
				Places  []place `json:"StoreInfos"`
				Host    string  `json:"UploadHost"`
				Session string  `json:"SessionKey"`
			} `json:"UploadNodes"`
		} `json:"InnerUploadAddress"`
	}
	if err := j.signed(ctx, http.MethodGet, query, nil, &apply); err != nil {
		return "", err
	}
	var to place
	var host string
	if p := apply.Photo; p != nil && len(p.Places) > 0 && len(p.Hosts) > 0 {
		to, host, session = p.Places[0], p.Hosts[0], p.Session
	}
	if v := apply.Video; v != nil && host == "" {
		for _, n := range v.Nodes {
			if len(n.Places) > 0 {
				to, host, session = n.Places[0], n.Host, n.Session
				break
			}
		}
	}
	if to.URI == "" || to.Auth == "" || host == "" || session == "" {
		return "", errors.New("upload: TikTok gave no place for the file")
	}
	answer, err := j.do(ctx, "upload", http.MethodPost, "https://"+host+"/upload/v1/"+to.URI, map[string]string{
		"Authorization":       to.Auth,
		"Content-CRC32":       fmt.Sprintf("%08x", crc32.ChecksumIEEE(data)),
		"Content-Type":        "application/octet-stream",
		"Content-Disposition": `attachment; filename="undefined"`,
	}, data)
	if err != nil {
		return "", err
	}
	var result struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(answer.Body, &result); err != nil {
		return "", fmt.Errorf("upload: unreadable answer: %w", err)
	}
	if result.Code != 2000 {
		return "", &web.APIError{Call: "upload", Code: result.Code, Message: result.Message}
	}
	return session, nil
}

// signed makes a signed request and reads Result of the answer. query must be in the order of its names.
func (j job) signed(ctx context.Context, method string, query [][2]string, body, result any) error {
	var data []byte
	if body != nil {
		var err error
		if data, err = json.Marshal(body); err != nil {
			return err
		}
	}
	parts := make([]string, len(query))
	for i, q := range query {
		parts[i] = q[0] + "=" + escape(q[1])
	}
	raw := strings.Join(parts, "&")
	answer, err := j.do(ctx, "upload", method, "https://"+j.permit.Host+"/?"+raw, j.sign(method, raw, data, time.Now().UTC()), data)
	if err != nil {
		return err
	}
	var envelope struct {
		Meta struct {
			Error *struct {
				Code    string `json:"Code"`
				Message string `json:"Message"`
			} `json:"Error"`
		} `json:"ResponseMetadata"`
		Result json.RawMessage `json:"Result"`
	}
	if err := json.Unmarshal(answer.Body, &envelope); err != nil {
		return fmt.Errorf("upload: unreadable answer: %w", err)
	}
	if e := envelope.Meta.Error; e != nil {
		return &web.APIError{Call: "upload", Message: e.Code + ": " + e.Message}
	}
	if err := json.Unmarshal(envelope.Result, result); err != nil {
		return fmt.Errorf("upload: unreadable answer: %w", err)
	}
	return nil
}

// region is what the website signs with, wherever the servers are.
const region = "cn-north-1"

// sign makes the headers of a signed request. Unlike at Amazon, the host is not part of the signature.
func (j job) sign(method, query string, body []byte, now time.Time) map[string]string {
	stamp, day, hash := now.Format("20060102T150405Z"), now.Format("20060102"), hexSum(body)
	header := map[string]string{"Accept": "application/json", "x-amz-date": stamp, "x-amz-security-token": j.permit.Token}
	names := []string{"x-amz-date", "x-amz-security-token"}
	if method == http.MethodPost {
		header["Content-Type"] = "application/json"
		header["x-amz-content-sha256"] = hash
		names = append(names, "x-amz-content-sha256")
	}
	slices.Sort(names)
	var canonical strings.Builder
	for _, name := range names {
		canonical.WriteString(name + ":" + header[name] + "\n")
	}
	signed := strings.Join(names, ";")
	request := strings.Join([]string{method, "/", query, canonical.String(), signed, hash}, "\n")
	scope := day + "/" + region + "/" + j.service + "/aws4_request"
	key := []byte("AWS4" + j.permit.Secret)
	for _, part := range []string{day, region, j.service, "aws4_request"} {
		key = mac(key, part)
	}
	signature := mac(key, "AWS4-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+hexSum([]byte(request)))
	header["Authorization"] = fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%x", j.permit.KeyID, scope, signed, signature)
	return header
}

func mac(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

func hexSum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// escape is stricter than Go's own functions, as the signature wants it.
func escape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("-_.~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func random() string { return strings.ToLower(rand.Text()[:11]) }

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
