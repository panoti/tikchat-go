package tikchat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
)

// User is a person on TikTok.
type User struct {
	ID string
	// Username is the one with the @, without it. People can change it.
	Username  string
	Name      string
	AvatarURL string
}

// Users looks up people by their IDs. Those TikTok does not know are missing in the result.
func (c *Client) Users(ctx context.Context, ids ...string) (map[string]User, error) {
	users := map[string]User{}
	for some := range slices.Chunk(ids, 20) {
		list, err := json.Marshal(some)
		if err != nil {
			return nil, err
		}
		address := "https://www.tiktok.com/tiktok/v1/im/user/profile/?" + url.Values{"aid": {"1988"}, "user_ids": {string(list)}}.Encode()
		answer, err := c.web.Do(ctx, "users", http.MethodGet, address, map[string]string{
			"Accept": "application/json", "Referer": pageURL,
			"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty",
		}, nil)
		if err != nil {
			return nil, err
		}
		var result struct {
			Code    int    `json:"status_code"`
			Message string `json:"status_msg"`
			Users   []struct {
				Profile struct {
					ID       string `json:"user_id_str"`
					UniqueID string `json:"unique_id"`
					NickName string `json:"nick_name"`
					Avatars  struct {
						Medium pictures `json:"avatar_medium"`
					} `json:"avatars"`
				} `json:"im_user_profile"`
			} `json:"users"`
		}
		if err := json.Unmarshal(answer.Body, &result); err != nil {
			return nil, fmt.Errorf("users: unreadable answer: %w", err)
		}
		if result.Code != 0 {
			return nil, &APIError{Call: "users", Code: result.Code, Message: result.Message}
		}
		for _, u := range result.Users {
			if p := u.Profile; p.ID != "" {
				users[p.ID] = User{ID: p.ID, Username: p.UniqueID, Name: p.NickName, AvatarURL: p.Avatars.Medium.first()}
			}
		}
	}
	return users, nil
}

// pictures is how TikTok's JSON holds a picture: the same one on several servers.
type pictures struct {
	URLs []string `json:"url_list"`
}

func (p pictures) first() string {
	for _, u := range p.URLs {
		if u != "" {
			return u
		}
	}
	return ""
}
