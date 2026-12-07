package judging

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"
)

// The QR code on a judging room's door opens /judge/activate/<linkId>?sig=...
// The signature proves the link came from an organiser's "generate link" and was
// not guessed from a room id. Revoking the link row is what ends it; the
// signature itself never expires.

// GuestCookie holds a guest judge's raw session token. Only its sha256 is stored.
// The Next server reads the cookie and sends its value in x-query-judge-guest.
const GuestCookie = "query_judging_guest"

// GuestSession is how long a guest judge's session lasts: one judging day.
const GuestSession = 8 * time.Hour

// GuestCarryOver is how long after a guest session ends a scan of another room's
// code still recognises the judge who held it.
const GuestCarryOver = 4 * time.Hour

// GuestCookieMaxAge is how long the guest cookie lives: it outlives the session by
// GuestCarryOver, so a lapsed session opens nothing, but scanning a code again in
// that time keeps the same judge. The route that sets the cookie reads it.
const GuestCookieMaxAge = GuestSession + GuestCarryOver

// signatureDomain is mixed into every signature so one minted here can never be
// replayed as some other value keyed from AUTH_SECRET.
const signatureDomain = "query/judging/room-link/v1:"

// Signer signs and checks room links with AUTH_SECRET.
type Signer struct{ secret []byte }

// NewSigner keys a Signer. An empty secret is an error, as it was when a link was
// first signed.
func NewSigner(secret string) (*Signer, error) {
	if secret == "" {
		//nolint:staticcheck // an organiser reads this, worded as the TypeScript worded it
		return nil, errors.New("AUTH_SECRET is not set. Judging room links are signed with it: set AUTH_SECRET in the environment, then generate the link again.")
	}
	return &Signer{[]byte(secret)}, nil
}

// Sign is the signature of a link: base64url of HMAC-SHA256, without padding.
func (s *Signer) Sign(linkID string) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(signatureDomain + linkID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Verify is a constant-time check of a signature from a scanned link.
func (s *Signer) Verify(linkID, sig string) bool {
	return hmac.Equal([]byte(sig), []byte(s.Sign(linkID)))
}

// Path is where a room's QR code points, relative to the portal origin.
func (s *Signer) Path(linkID string) string {
	return "/judge/activate/" + linkID + "?sig=" + s.Sign(linkID)
}

// NewGuestToken is a fresh guest session token: 32 random bytes, URL-safe.
func NewGuestToken() string { return randomToken() }

// HashGuestToken is what the database stores for a guest token.
func HashGuestToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// randomToken is 32 random bytes, URL-safe: a guest token or a claim token.
func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on a working system
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
