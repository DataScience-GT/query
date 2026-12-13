// ports: packages/api/src/services/judging/room-link.test.ts
package judging_test

import (
	"encoding/base64"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

const (
	link      = "3f1c2b8e-9d4a-4c1e-8f2a-5b6c7d8e9f01"
	otherLink = "7a2d4e6f-1b3c-4d5e-9f8a-0b1c2d3e4f56"
)

// signer is the world's signer under the secret its tests share.
func (w *world) signer() *judging.Signer {
	s, err := judging.NewSigner("test-secret-for-room-links")
	if err != nil {
		w.t.Fatal(err)
	}
	return s
}

func signer(t *testing.T, secret string) *judging.Signer {
	t.Helper()
	s, err := judging.NewSigner(secret)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRoomLinks(t *testing.T) {
	t.Parallel()
	s := signer(t, "test-secret-for-room-links")

	if !s.Verify(link, s.Sign(link)) {
		t.Error("verifies a signature it made")
	}
	if first, second := s.Sign(link), s.Sign(link); first != second {
		t.Error("signs the same link the same way every time")
	}
	if s.Verify(link, s.Sign(otherLink)) {
		t.Error("rejects a signature made for another link")
	}

	sig := s.Sign(link)
	flipped := "B" + sig[1:]
	if sig[0] == 'B' {
		flipped = "A" + sig[1:]
	}
	if s.Verify(link, flipped) || s.Verify(link, sig[1:]) || s.Verify(link, "") {
		t.Error("rejects a tampered signature")
	}

	if signer(t, "a-rotated-secret").Verify(link, sig) {
		t.Error("rejects a signature made with a different secret")
	}

	if _, err := judging.NewSigner(""); err == nil || !strings.Contains(err.Error(), "AUTH_SECRET is not set") {
		t.Errorf("a clear error when AUTH_SECRET is unset: %v", err)
	}

	if got, want := s.Path(link), "/judge/activate/"+link+"?sig="+sig; got != want {
		t.Errorf("the activation path with the signature: got %s, want %s", got, want)
	}
}

func TestGuestTokens(t *testing.T) {
	t.Parallel()
	token := judging.NewGuestToken()
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(token) {
		t.Errorf("URL-safe, 43 characters: %s", token)
	}
	if raw, err := base64.RawURLEncoding.DecodeString(token); err != nil || len(raw) != 32 {
		t.Errorf("32 random bytes: %d, %v", len(raw), err)
	}
	if judging.NewGuestToken() == token {
		t.Error("tokens differ")
	}

	hash := judging.HashGuestToken(token)
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(hash) || hash != judging.HashGuestToken(token) || hash == judging.HashGuestToken(judging.NewGuestToken()) {
		t.Errorf("sha256 hex, stable for the same token: %s", hash)
	}

	if judging.GuestCookie != "query_judging_guest" || judging.GuestSession != 8*time.Hour {
		t.Error("names the cookie and an eight-hour session")
	}
	// Eight hours of session, then four in which a scan keeps the same judge.
	if judging.GuestCookieMaxAge != 12*time.Hour {
		t.Errorf("the cookie outlives the session by the carry-over: %v", judging.GuestCookieMaxAge)
	}
}
