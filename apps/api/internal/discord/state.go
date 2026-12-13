package discord

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"time"
)

// State is what the signed OAuth state carries. The signature is the one the
// TypeScript made: base64url(JSON) "." base64url(HMAC-SHA256(secret, body)).
type State struct {
	// U is the user id.
	U string `json:"u"`
	// H is the hackathon id.
	H string `json:"h"`
	// R is the Ramadan opt-in, 1 or 0, or nil to keep what is stored.
	R *int `json:"r"`
	// T is where to land after success: invite, or portal.
	T string `json:"t"`
	// N is a nonce.
	N string `json:"n"`
	// E is the expiry, in ms since the epoch.
	E int64 `json:"e"`
}

// StateTTL is how long a signed state is good for.
const StateTTL = 10 * time.Minute

func mac(body, secret string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(body))
	return b64.EncodeToString(h.Sum(nil))
}

// SignState is s with a fresh nonce and an expiry StateTTL after now.
func SignState(s State, secret string, now time.Time) (string, error) {
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return signWith(s, nonce, secret, now)
}

func signWith(s State, nonce []byte, secret string, now time.Time) (string, error) {
	s.N = b64.EncodeToString(nonce)
	s.E = now.Add(StateTTL).UnixMilli()
	payload, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	body := b64.EncodeToString(payload)
	return body + "." + mac(body, secret), nil
}

// VerifyState is the payload if the signature, expiry and (when userID is not
// empty) user all hold; else nil.
func VerifyState(token, secret, userID string, now time.Time) *State {
	dot := strings.IndexByte(token, '.')
	if dot <= 0 {
		return nil
	}
	body := token[:dot]
	if !hmac.Equal([]byte(token[dot+1:]), []byte(mac(body, secret))) {
		return nil
	}
	raw, err := b64.DecodeString(body)
	if err != nil {
		return nil
	}
	// The pointers tell a missing key from an empty one, as typeof does.
	var payload struct {
		U *string  `json:"u"`
		H *string  `json:"h"`
		R *int     `json:"r"`
		T string   `json:"t"`
		N string   `json:"n"`
		E *float64 `json:"e"`
	}
	if json.Unmarshal(raw, &payload) != nil || payload.E == nil || *payload.E < float64(now.UnixMilli()) {
		return nil
	}
	if payload.H == nil || payload.U == nil || (userID != "" && *payload.U != userID) {
		return nil
	}
	return &State{U: *payload.U, H: *payload.H, R: payload.R, T: payload.T, N: payload.N, E: int64(*payload.E)}
}
