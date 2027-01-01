package tikchat

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
)

// Download gets a file of a message, at most max bytes. kind is its MIME type.
func (c *Client) Download(ctx context.Context, file File, max int64) (data []byte, kind string, err error) {
	if file.URL == "" {
		return nil, "", errors.New("TikTok sent no address for this file")
	}
	answer, err := c.web.File(ctx, file.URL, max)
	if err != nil {
		return nil, "", err
	}
	data = answer.Body
	if file.Key != "" {
		if data, err = decrypt(file.Key, data); err != nil {
			return nil, "", err
		}
		return data, http.DetectContentType(data), nil
	}
	kind = answer.Type
	if found := http.DetectContentType(data); kind == "" || kind == "application/octet-stream" || strings.HasPrefix(found, "image/") {
		kind = found
	}
	return data, kind, nil
}

// DownloadPicture gets a picture by its address: a cover, an avatar, a preview.
func (c *Client) DownloadPicture(ctx context.Context, address string, max int64) (data []byte, kind string, err error) {
	return c.Download(ctx, File{URL: address}, max)
}

// decrypt opens a photo: 12 bytes nonce, then AES-256-GCM.
func decrypt(hexKey string, data []byte) ([]byte, error) {
	key, err := hex.DecodeString(hexKey)
	if err != nil || len(key) != 32 {
		return nil, errors.New("the key of the photo is not one of 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(data) < gcm.NonceSize() {
		return nil, errors.New("the photo is too short")
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
	if err != nil {
		return nil, errors.New("the photo cannot be decrypted")
	}
	return plain, nil
}
