package tikchat

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/panoti/tikchat-go/internal/pb"
)

// Kind is what a message is.
type Kind string

const (
	KindText    Kind = "text"
	KindPhoto   Kind = "photo" // somebody's own
	KindVideo   Kind = "video" // somebody's own
	KindVoice   Kind = "voice"
	KindSticker Kind = "sticker" // also GIFs
	KindPost    Kind = "post"    // something from TikTok that was shared; with Text if it is a comment
	KindNotice  Kind = "notice"  // a line of TikTok itself, such as one about a streak
	KindUnknown Kind = "unknown" // Type says which
)

// Message is one message.
type Message struct {
	ID     string
	ChatID string
	// ClientID was made by the program that sent it. It is the same in all copies.
	ClientID string
	SenderID string
	Time     time.Time
	// Index is the place in the chat; later messages have a higher one.
	Index uint64
	Kind  Kind
	// Type is TikTok's own number for the kind.
	Type int
	Text string
	File *File
	Post *Post
	// ReplyTo is the message this one answers.
	ReplyTo   *Quote
	Reactions []Reaction

	// What a reply to this message needs.
	Cursor       uint64
	SenderSecUID string
	Content      string
}

// File is a photo, video, voice message or sticker. Get it with [Client.Download] soon: the addresses expire.
type File struct {
	ID string
	// URL is empty if TikTok sent no address. That is so for a photo that came over the live connection: read the newest page of
	// [Client.History], which has the message with its address. A voice message never has one: TikTok plays them only in its app.
	URL        string
	PreviewURL string
	// Key decrypts a photo.
	Key           string
	Width, Height int
	Duration      time.Duration
	// Waveform of a voice message: how loud it is, from the start to the end.
	Waveform []float32
}

// Post is a shared video or photo post.
type Post struct {
	ID       string
	URL      string
	Title    string
	CoverURL string
	Photos   bool // pictures instead of a video
}

// Quote is a message that was answered.
type Quote struct {
	ID       string
	SenderID string
	Text     string
}

// Reaction is an emoji under a message and who put it there.
type Reaction struct {
	Emoji   string
	UserIDs []string
}

// content is the JSON in a message. Only what is used is here.
type content struct {
	AweType        *int     `json:"aweType"`
	Text           string   `json:"text"`
	Tips           string   `json:"tips"`
	ItemID         text     `json:"itemId"`
	Title          string   `json:"content_title"`
	PhotosTitle    string   `json:"content_name"`
	DisplayName    string   `json:"display_name"`
	URL            pictures `json:"url"`
	Cover          pictures `json:"cover_url"`
	Thumb          pictures `json:"content_thumb"`
	PostID         text     `json:"aweme_id"`
	Comment        string   `json:"comment"`
	Author         string   `json:"author_name"`
	CommandType    int      `json:"command_type"`
	ConversationID string   `json:"conversation_id"`
	MessageID      text     `json:"message_id"`
	Template       []struct {
		Key  text   `json:"key"`
		Name string `json:"name"`
	} `json:"template"`
}

// text is a string, or a number written as one. Numbers can be too large for a float64.
type text string

func (t *text) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		return json.Unmarshal(data, (*string)(t))
	}
	if string(data) != "null" {
		*t = text(data)
	}
	return nil
}

// readContent never fails: a field of another type than expected is left empty.
func readContent(data []byte) content {
	var c content
	var wrapped string
	// Sometimes the JSON is a string with the JSON in it.
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte(`"`)) && json.Unmarshal(data, &wrapped) == nil {
		data = []byte(wrapped)
	}
	var wrongType *json.UnmarshalTypeError
	if err := json.Unmarshal(data, &c); err != nil && !errors.As(err, &wrongType) {
		return content{}
	}
	return c
}

func tag(tags []*pb.Tag, key string) string {
	for _, t := range tags {
		if t.GetKey() == key {
			return strings.TrimSpace(string(t.GetValue()))
		}
	}
	return ""
}

// hiddenFrom reports whether a message is not for this account. The tags hold lists of user IDs; other values mean nobody.
func hiddenFrom(tags []*pb.Tag, self string) bool {
	hasID := func(s string) bool { return self != "" && strings.Contains(s, self) }
	visible, invisible := tag(tags, "s:visible"), tag(tags, "s:invisible")
	return visible != "" && !hasID(visible) || invisible != "" && (hasID(invisible) || len(invisible) < 15)
}

// firstNotice is the first type that is meant for the program and not for people.
const firstNotice = 50000

// messageFrom is nil for everything that is not a message people see.
func messageFrom(b *pb.MessageBody, self string) *Message {
	if b.GetType() >= firstNotice || b.GetServerId() == 0 || tag(b.GetTags(), "s:is_recalled") == "1" || hiddenFrom(b.GetTags(), self) {
		return nil
	}
	c := readContent(b.GetContent())
	if c.CommandType != 0 {
		return nil
	}
	m := &Message{
		ID: number(b.GetServerId()), ChatID: b.GetConversationId(), ClientID: tag(b.GetTags(), "s:client_message_id"),
		SenderID: number(b.GetSender()), Index: b.GetIndex(), Cursor: b.GetCursor(), SenderSecUID: b.GetSenderSecUid(),
		Content: string(b.GetContent()), Type: int(b.GetType()), Reactions: reactionsFrom(b.GetReactions()),
	}
	switch {
	case b.GetCreatedAt() != 0:
		m.Time = time.UnixMilli(int64(b.GetCreatedAt()))
	default:
		m.Time = time.UnixMicro(int64(b.GetIndex()))
	}
	if c.AweType != nil {
		m.Type = *c.AweType
	}
	if ref := b.GetReference(); ref.GetServerId() != 0 {
		m.ReplyTo = quoteFrom(ref)
	}
	file, scene := b.GetFile(), strings.ToLower(b.GetScene())
	sticker := b.GetCard().GetSticker()
	switch {
	case sticker != nil:
		m.Kind = KindSticker
		size := sticker.GetPicture().GetSize()
		m.File = &File{URL: sticker.GetPicture().GetUrl(), Width: int(size.GetWidth()), Height: int(size.GetHeight())}
		m.Text = sticker.GetTexts().GetShort().GetText()
	case m.Type == 1813:
		m.Kind = KindVoice
		m.File = fileFrom(file, "", "")
		sound := b.GetCard().GetVoice().GetWaveform()
		m.File.Waveform = sound.GetLevels()
		if rate := sound.GetSampleRate(); m.File.Duration == 0 && rate > 0 {
			m.File.Duration = time.Duration(float64(len(m.File.Waveform)) / float64(rate) * float64(time.Second))
		}
	case scene == "private_video" || m.Type == 1803:
		m.Kind = KindVideo
		m.File = fileFrom(file, "play", "cover")
		m.File.Key = ""
	case scene == "private_image" || m.Type == 1802:
		m.Kind = KindPhoto
		m.File = fileFrom(file, "full", "view")
	case c.Tips != "":
		m.Kind, m.Text = KindNotice, c.Tips
		for _, t := range c.Template {
			m.Text = strings.ReplaceAll(m.Text, "{{"+string(t.Key)+"}}", t.Name)
		}
	case m.Type == 502 && c.URL.first() != "":
		m.Kind, m.Text = KindSticker, c.DisplayName
		m.File = &File{URL: c.URL.first()}
	case (m.Type == 800 || m.Type == 810) && c.ItemID != "":
		m.Kind = KindPost
		m.Post = &Post{ID: string(c.ItemID), Title: cmp.Or(c.Title, c.PhotosTitle), CoverURL: c.Cover.first(), Photos: m.Type == 810}
		if m.Post.CoverURL == "" {
			m.Post.CoverURL = c.Thumb.first()
		}
		part := "video"
		if m.Post.Photos {
			part = "photo"
		}
		// TikTok finds the post without the name of its author.
		m.Post.URL = "https://www.tiktok.com/@/" + part + "/" + m.Post.ID
	case m.Type == 40 && c.PostID != "":
		m.Kind, m.Text = KindPost, c.Author+": "+c.Comment
		m.Post = &Post{ID: string(c.PostID), URL: "https://www.tiktok.com/@/video/" + string(c.PostID), CoverURL: c.Cover.first()}
	case c.AweType != nil && (m.Type == 0 || m.Type == 700 || m.Type == 703), c.AweType == nil && m.Type == 7 && c.Text != "":
		m.Kind, m.Text = KindText, c.Text
	default:
		m.Kind, m.Text = KindUnknown, c.Text
	}
	return m
}

func quoteFrom(ref *pb.Reference) *Quote {
	q := &Quote{ID: number(ref.GetServerId())}
	var outer struct {
		Content string `json:"content"`
		Ref     string `json:"refmsg_content"`
		UID     text   `json:"refmsg_uid"`
	}
	if json.Unmarshal(ref.GetQuoted(), &outer) == nil {
		q.SenderID = string(outer.UID)
		if outer.Ref == "" {
			outer.Ref = outer.Content
		}
		q.Text = readContent([]byte(outer.Ref)).Text
	}
	if q.SenderID == "" && ref.GetSender() != 0 {
		q.SenderID = number(ref.GetSender())
	}
	return q
}

// fileFrom picks the version with the label main, or else the first one, and preview for the small picture.
func fileFrom(f *pb.PrivateFile, main, preview string) *File {
	file := &File{ID: f.GetId(), Key: f.GetKey()}
	var best, small *pb.FileVersion
	for _, v := range f.GetVersions() {
		label := bytes.ToLower(v.GetLabel())
		switch {
		case firstOf(v.GetUrls()) == "":
		case preview != "" && bytes.Contains(label, []byte(preview)):
			if small == nil {
				small = v
			}
		case best == nil || main != "" && bytes.Contains(label, []byte(main)) && !bytes.Contains(bytes.ToLower(best.GetLabel()), []byte(main)):
			best = v
		}
	}
	// A photo that only came small is better than none. The picture of a video is no video.
	if best == nil && main == "full" {
		best = small
	}
	if best != nil {
		file.URL = firstOf(best.GetUrls())
		file.Width, file.Height = int(best.GetWidth()), int(best.GetHeight())
		file.Duration = time.Duration(best.GetDurationMs()) * time.Millisecond
	}
	if small != nil {
		file.PreviewURL = firstOf(small.GetUrls())
		if file.Width == 0 {
			file.Width, file.Height = int(small.GetWidth()), int(small.GetHeight())
		}
	}
	return file
}

func firstOf(urls []string) string { return pictures{urls}.first() }

func reactionsFrom(list []*pb.Reaction) []Reaction {
	var all []Reaction
	for _, r := range list {
		var users []string
		for _, u := range r.GetUsers().GetEntries() {
			if id := u.GetUserIdText(); id != "" {
				users = append(users, id)
			} else if u.GetUserId() != 0 {
				users = append(users, number(u.GetUserId()))
			}
		}
		if emoji := strings.TrimPrefix(r.GetKey(), "e:"); emoji != "" && len(users) > 0 {
			all = append(all, Reaction{emoji, users})
		}
	}
	// TikTok writes every reaction twice, as an emoji and as its name. A name stays only if it stands alone.
	return slices.DeleteFunc(slices.Clone(all), func(r Reaction) bool {
		return !isEmoji(r.Emoji) && slices.ContainsFunc(all, func(o Reaction) bool { return isEmoji(o.Emoji) && slices.Equal(o.UserIDs, r.UserIDs) })
	})
}

func isEmoji(s string) bool {
	for _, r := range s {
		if r > 127 {
			return true
		}
	}
	return false
}

func parseID(s string) uint64 {
	n, _ := strconv.ParseUint(s, 10, 64)
	return n
}
