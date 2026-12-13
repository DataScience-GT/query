// ports: packages/api/src/services/judging/room-link.test.ts (golden vectors)
package judging

import "testing"

func TestRoomLinksMatchTheTypeScript(t *testing.T) {
	t.Parallel()
	for _, c := range golden.Links {
		s, err := NewSigner(c.Secret)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Sign(c.LinkID); got != c.Signature {
			t.Errorf("Sign(%q) under %q: got %s, want %s", c.LinkID, c.Secret, got, c.Signature)
		}
		if got := s.Path(c.LinkID); got != c.Path {
			t.Errorf("Path(%q): got %s, want %s", c.LinkID, got, c.Path)
		}
		if !s.Verify(c.LinkID, c.Signature) {
			t.Errorf("a signature the TypeScript made does not verify: %q", c.LinkID)
		}
	}
}

func TestGuestTokenHashesMatchTheTypeScript(t *testing.T) {
	t.Parallel()
	for _, c := range golden.GuestTokens {
		if got := HashGuestToken(c.Token); got != c.Hash {
			t.Errorf("HashGuestToken(%q): got %s, want %s", c.Token, got, c.Hash)
		}
	}
}
