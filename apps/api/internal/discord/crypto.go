package discord

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
)

// Discord OAuth tokens at rest. AES-256-GCM, with a key derived from AUTH_SECRET
// through HKDF under its own label, so no new secret is needed and the key is
// never the one that signs the OAuth state. Each value carries its own random IV,
// and the person's id is authenticated data, so a ciphertext moved to another
// person's row fails to open. Rotating AUTH_SECRET makes stored tokens
// unreadable. The format is the one the TypeScript wrote, which is what lets
// this read the rows already stored: v1.<iv>.<ciphertext>.<tag>, base64url.

const (
	tokenInfo    = "query/discord/token/v1"
	tokenVersion = "v1"
	gcmTagSize   = 16
)

var b64 = base64.RawURLEncoding

func tokenGCM(secret string) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, tokenInfo, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func tokenAAD(userID string) []byte { return []byte("discord_link:" + userID) }

// SealToken is plain under secret, for userID.
func SealToken(plain, secret, userID string) (string, error) {
	gcm, err := tokenGCM(secret)
	if err != nil {
		return "", err
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, iv, []byte(plain), tokenAAD(userID))
	cut := len(sealed) - gcmTagSize
	return strings.Join([]string{tokenVersion, b64.EncodeToString(iv), b64.EncodeToString(sealed[:cut]), b64.EncodeToString(sealed[cut:])}, "."), nil
}

// OpenToken is the plain token, or "" and false when the value is missing,
// malformed, tampered with, or sealed under another key or person.
func OpenToken(sealed *string, secret, userID string) (string, bool) {
	if sealed == nil || *sealed == "" {
		return "", false
	}
	parts := strings.Split(*sealed, ".")
	if len(parts) != 4 || parts[0] != tokenVersion || parts[1] == "" || parts[2] == "" || parts[3] == "" {
		return "", false
	}
	iv, err1 := b64.DecodeString(parts[1])
	ciphertext, err2 := b64.DecodeString(parts[2])
	tag, err3 := b64.DecodeString(parts[3])
	// A fixed tag length, or a truncated tag would be accepted.
	if err1 != nil || err2 != nil || err3 != nil || len(tag) != gcmTagSize {
		return "", false
	}
	gcm, err := tokenGCM(secret)
	if err != nil || len(iv) != gcm.NonceSize() {
		return "", false
	}
	plain, err := gcm.Open(nil, iv, append(ciphertext, tag...), tokenAAD(userID))
	if err != nil {
		return "", false
	}
	return string(plain), true
}
