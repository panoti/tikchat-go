package tikchat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/panoti/tikchat-go/internal/pb"
	"github.com/panoti/tikchat-go/internal/upload"
	"github.com/panoti/tikchat-go/internal/wire"
)

// Sent is a message TikTok took.
type Sent struct {
	ID string
	// ClientID is in the copy of the message that comes back over the live connection.
	ClientID string
}

// Media is a photo or video to send.
type Media struct {
	Data []byte
	// Name with its extension, such as photo.jpg.
	Name string
}

// SendText sends a text, as an answer to reply if that is not nil.
//
// If the error is [ErrSendUnknown], the message may have arrived.
func (c *Client) SendText(ctx context.Context, chat Chat, text string, reply *Message) (Sent, error) {
	r := &pb.SendRequest{MessageType: new(uint64(7))}
	kind := 0
	if reply != nil {
		kind = 703
		quoted, err := json.Marshal(map[string]any{
			"content": reply.Content, "refmsg_content": reply.Content, "refmsg_uid": reply.SenderID, "refmsg_sec_uid": reply.SenderSecUID,
			"refmsg_type": 7, "refmsg_sub_type": "", "refmsg_template_quote": "",
		})
		if err != nil {
			return Sent{}, err
		}
		id := parseID(reply.ID)
		r.Reference = &pb.SendReference{ServerId: &id, RootServerId: &id, Quoted: quoted, Cursor: &reply.Cursor}
	}
	var err error
	if r.Content, err = json.Marshal(map[string]any{"aweType": kind, "text": text}); err != nil {
		return Sent{}, err
	}
	return c.send(ctx, chat, r)
}

// SendPhoto uploads and sends a photo. TikTok has no text under photos.
func (c *Client) SendPhoto(ctx context.Context, chat Chat, photo Media) (Sent, error) {
	permit, err := c.uploadPermit(ctx, chat, 1)
	if err != nil {
		return Sent{}, err
	}
	up, err := upload.Photo(ctx, c.web.Upload, permit, photo.Data, photo.Name)
	if err != nil {
		return Sent{}, err
	}
	width, height := strconv.Itoa(up.Width), strconv.Itoa(up.Height)
	return c.send(ctx, chat, &pb.SendRequest{
		MessageType: new(uint64(1802)), Scene: new("private_image"), Content: []byte{},
		Card: &pb.SendCard{Photo: &pb.SendPhoto{
			Pictures: []*pb.SendPhotoPicture{{Path: &up.ID, Size: size(up), Key: &up.Key, Unknown_7: new(uint64(0))}},
			Texts: &pb.StickerTexts{
				First: &pb.Text{Text: new("You sent a 📷")}, Sent: &pb.Text{Text: new("sent a 📷")}, Short: &pb.Text{Text: new("[Photo]")},
			},
			Extra: &pb.SendPhotoExtra{Entries: []*pb.SendPhotoExtraEntry{{Path: &up.ID, Properties: wire.KVs(
				[2]string{"image_width", width}, [2]string{"image_height", height}, [2]string{"decrypt_key", up.Key},
				[2]string{"quote_preview", "dm_cam_preview_photo"}, [2]string{"sender_preview", "sender_preview"},
			)}}},
		}},
		File: &pb.SendFile{Kind: new(uint64(1)), Id: &up.ID, Key: &up.Key, Info: &pb.FileInfo{
			Width: new(uint64(up.Width)), Height: new(uint64(up.Height)), Size: new(uint64(up.Size)), Name: &photo.Name,
		}},
	})
}

// SendVideo uploads and sends a video. TikTok has no text under videos.
func (c *Client) SendVideo(ctx context.Context, chat Chat, video Media) (Sent, error) {
	permit, err := c.uploadPermit(ctx, chat, 2)
	if err != nil {
		return Sent{}, err
	}
	up, err := upload.Video(ctx, c.web.Upload, permit, video.Data)
	if err != nil {
		return Sent{}, err
	}
	return c.send(ctx, chat, &pb.SendRequest{
		MessageType: new(uint64(1803)), Scene: new("private_video"), Content: []byte{},
		Card: &pb.SendCard{Video: &pb.SendVideo{
			File:  &pb.SendVideoFile{Id: &up.ID, Unknown_2: new(uint64(0)), Poster: &pb.VideoPoster{Path: &up.Poster}, Size: size(up)},
			Extra: &pb.SendVideoExtra{Entries: []*pb.SendVideoExtraEntry{{Video: &pb.VideoPoster{Path: &up.ID}}}},
		}},
		File: &pb.SendFile{Kind: new(uint64(2)), Id: &up.ID, Key: new(""), Info: &pb.FileInfo{
			Width: new(uint64(up.Width)), Height: new(uint64(up.Height)), DurationMs: new(uint64(up.Duration.Milliseconds())),
			Size: new(uint64(up.Size)), Name: &video.Name, Codec: &up.Codec,
		}},
	})
}

func size(up *upload.File) *pb.Size {
	return &pb.Size{Width: new(uint64(up.Width)), Height: new(uint64(up.Height))}
}

// uploadPermit gets a permission to upload photos (1) or videos (2).
func (c *Client) uploadPermit(ctx context.Context, chat Chat, kind uint64) (upload.Permit, error) {
	answer, err := c.call(ctx, "upload", "/v1/media/upload_config", wire.UploadConfig, chat.inbox(), &pb.Body{UploadConfig: new("")}, false)
	if err != nil {
		return upload.Permit{}, err
	}
	for _, e := range answer.GetUploadConfig().GetEntries() {
		if e.GetKind() == kind && e.GetHost() != "" && e.GetSecretAccessKey() != "" {
			return upload.Permit{
				Host: e.GetHost(), Service: e.GetServiceId(),
				KeyID: e.GetAccessKeyId(), Secret: e.GetSecretAccessKey(), Token: e.GetSecurityToken(),
			}, nil
		}
	}
	return upload.Permit{}, &APIError{Call: "upload", Message: "TikTok gave no permission to upload this kind of file"}
}

func (c *Client) send(ctx context.Context, chat Chat, r *pb.SendRequest) (Sent, error) {
	if err := c.waitToSend(ctx); err != nil {
		return Sent{}, err
	}
	id := newID()
	r.ConversationId, r.Type, r.ShortId = &chat.ID, new(chat.kind()), &chat.ShortID
	r.Ticket, r.ClientId = new("deprecated"), &id
	r.Tags = []*pb.Tag{{Key: new("s:mentioned_users")}, {Key: new("s:client_message_id"), Value: []byte(id)}}

	answer, err := c.call(ctx, "send", "/v1/message/send", wire.Send, chat.inbox(), &pb.Body{Send: r}, true)
	if err != nil {
		return Sent{}, sendError(err)
	}
	result := answer.GetSend()
	if err := refused("send", result.GetStatus(), result.GetCheckCode(), result.GetCheckMessage()); err != nil {
		return Sent{}, err
	}
	sent := Sent{ID: serverID(result), ClientID: id}
	if sent.ID == "" {
		return Sent{}, fmt.Errorf("send: no message ID in the answer: %w", ErrSendUnknown)
	}
	return sent, nil
}

// waitToSend keeps messages of one account apart, as they are when a person sends them. Each one takes the next free moment.
func (c *Client) waitToSend(ctx context.Context) error {
	c.sendMu.Lock()
	at := time.Now()
	if next := c.lastSend.Add(c.sendGap); next.After(at) {
		at = next
	}
	c.lastSend = at
	c.sendMu.Unlock()
	return sleep(ctx, time.Until(at))
}

// sendError marks errors after which the message may have arrived all the same.
func sendError(err error) error {
	var slow *SlowDownError
	var api *APIError
	switch {
	case errors.As(err, &slow), errors.Is(err, ErrSessionRefused), errors.As(err, &api) && (api.Code < 500 || api.Code > 599):
		return err
	}
	return fmt.Errorf("%w: %w", ErrSendUnknown, err)
}

// refused reads the second refusal, inside an answer that says it is fine. Without it a message that nobody gets looks sent.
func refused(call string, status, check uint64, message []byte) error {
	if status == 0 && check == 0 {
		return nil
	}
	e := &APIError{Call: call, Code: int(check), Message: string(message)}
	if check == 0 {
		e.Code = int(status)
	}
	if bytes.HasPrefix(message, []byte("{")) {
		var why struct {
			Code    int    `json:"status_code"`
			Message string `json:"status_msg"`
		}
		if json.Unmarshal(message, &why) == nil {
			e.Message = why.Message
			if why.Code != 0 {
				e.Code = why.Code
			}
		}
	}
	return e
}

// serverID is the new message's ID, which TikTok writes as a number or as text.
func serverID(r *pb.SendResult) string {
	if r.GetServerId() != 0 {
		return number(r.GetServerId())
	}
	for rest := []byte(r.ProtoReflect().GetUnknown()); len(rest) > 0; {
		field, kind, n := protowire.ConsumeTag(rest)
		if n < 0 {
			return ""
		}
		if field == 1 && kind == protowire.BytesType {
			if id, m := protowire.ConsumeString(rest[n:]); m > 0 && parseID(id) != 0 {
				return id
			}
		}
		m := protowire.ConsumeFieldValue(field, kind, rest[n:])
		if m < 0 {
			return ""
		}
		rest = rest[n+m:]
	}
	return ""
}
