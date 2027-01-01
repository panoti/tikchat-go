package wire

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"time"
)

// Proof goes with calls that send something: a token after RFC 9449 (DPoP), signed with a key made for this one request.
type Proof struct {
	// PublicKey is the uncompressed point, in base64.
	PublicKey string
	// Token is bound to the method and the address of the request.
	Token string
}

// NewProof makes the proof for one request.
func NewProof(method, address string) (*Proof, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	point, err := key.PublicKey.Bytes() // 4, x, y
	if err != nil {
		return nil, err
	}
	b64 := base64.RawURLEncoding.EncodeToString
	header, err := json.Marshal(map[string]any{
		"alg": "ES256", "typ": "dpop+jwt",
		"jwk": map[string]string{"crv": "P-256", "kty": "EC", "x": b64(point[1:33]), "y": b64(point[33:])},
	})
	if err != nil {
		return nil, err
	}
	id := make([]byte, 32)
	rand.Read(id) // never fails
	claims, err := json.Marshal(map[string]any{"jti": b64(id), "htm": method, "htu": address, "iat": time.Now().Unix()})
	if err != nil {
		return nil, err
	}
	signed := b64(header) + "." + b64(claims)
	hash := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, key, hash[:])
	if err != nil {
		return nil, err
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return &Proof{
		PublicKey: base64.StdEncoding.EncodeToString(point),
		Token:     signed + "." + b64(signature),
	}, nil
}
