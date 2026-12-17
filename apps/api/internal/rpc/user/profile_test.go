// ports: packages/api/src/.internal-tests/routers.test.ts (14. User Profile & Image Validation: updateProfile, Georgia Tech email), packages/api/src/.internal-tests/participant-edge.test.ts (11. Profile updates)
package user_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

//go:fix inline
func str(s string) *string { return new(s) }

// stored is the user and profile columns UpdateProfile writes.
type stored struct {
	name, image, bio, website, location, gtEmail *string
}

func (r *rig) stored(t *testing.T, id string) (s stored) {
	t.Helper()
	err := r.pool.QueryRow(t.Context(), `SELECT u.name, u.image, p.bio, p.website, p.location, p.gt_email
		FROM "user" u LEFT JOIN user_profile p ON p.user_id = u.id WHERE u.id = $1`, id).
		Scan(&s.name, &s.image, &s.bio, &s.website, &s.location, &s.gtEmail)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (r *rig) update(t *testing.T, id string, req *queryv1.UserServiceUpdateProfileRequest) error {
	t.Helper()
	_, err := r.as(id).UpdateProfile(t.Context(), connect.NewRequest(req))
	return err
}

func (r *rig) signedUp(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		rpctest.User(t, r.pool, id)
	}
}

func TestUpdateProfileAllowsAUserToUpdateProfileDetails(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "user_100")
	res, err := r.as("user_100").UpdateProfile(t.Context(), connect.NewRequest(&queryv1.UserServiceUpdateProfileRequest{
		Name: new("Updated Name"), Bio: new("New Bio"), Location: new("Atlanta, GA"),
	}))
	if err != nil || !res.Msg.Success {
		t.Fatalf("got %v, %v", res, err)
	}
	if s := r.stored(t, "user_100"); *s.name != "Updated Name" || *s.bio != "New Bio" || *s.location != "Atlanta, GA" || s.website != nil || s.gtEmail != nil {
		t.Errorf("stored %+v", s)
	}
}

// A field the request leaves out is left as it was, and one it names with an
// empty string is cleared to empty (the settings form resubmits every field on
// each save).
func TestUpdateProfileChangesOnlyWhatItNames(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "u1")
	if err := r.update(t, "u1", &queryv1.UserServiceUpdateProfileRequest{
		Name: new("Ada"), Bio: new("Mathematician"), Website: new("https://ada.example"), Location: new("London"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.update(t, "u1", &queryv1.UserServiceUpdateProfileRequest{Bio: new("")}); err != nil {
		t.Fatal(err)
	}
	if s := r.stored(t, "u1"); *s.name != "Ada" || *s.bio != "" || *s.website != "https://ada.example" || *s.location != "London" {
		t.Errorf("after clearing the bio: %+v", s)
	}
	if err := r.update(t, "u1", &queryv1.UserServiceUpdateProfileRequest{Website: new("")}); err != nil {
		t.Fatal(err)
	}
	if s := r.stored(t, "u1"); *s.website != "" || *s.bio != "" {
		t.Errorf("after clearing the website: %+v", s)
	}
	// A name alone does not touch the profile row.
	if err := r.update(t, "u1", &queryv1.UserServiceUpdateProfileRequest{Name: new("Augusta")}); err != nil {
		t.Fatal(err)
	}
	if s := r.stored(t, "u1"); *s.name != "Augusta" || *s.location != "London" {
		t.Errorf("after the name: %+v", s)
	}
}

// The GT address is the one the club actually needs: most people sign in with a
// personal Google account, so the user's email is not it.
func TestUpdateProfileGeorgiaTechEmail(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, in, want string }{
		{"stores a gatech.edu address, lowercased", "GBurdell3@GATECH.EDU", "gburdell3@gatech.edu"},
		{"accepts a gatech.edu subdomain", "burdell@cc.gatech.edu", "burdell@cc.gatech.edu"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t)
			r.signedUp(t, "user_100")
			if err := r.update(t, "user_100", &queryv1.UserServiceUpdateProfileRequest{GtEmail: &c.in}); err != nil {
				t.Fatal(err)
			}
			if s := r.stored(t, "user_100"); s.gtEmail == nil || *s.gtEmail != c.want {
				t.Errorf("stored %v, want %s", s.gtEmail, c.want)
			}
		})
	}

	// The domain test is a suffix match, so a lookalike that merely ends in the same
	// letters must not pass: every label before gatech.edu has to be followed by its
	// own dot.
	for _, c := range []struct{ name, in, message string }{
		{"rejects an address outside gatech.edu", "burdell@gmail.com", "Must be a gatech.edu address"},
		{"rejects a lookalike domain that ends in gatech.edu", "burdell@notgatech.edu", "Must be a gatech.edu address"},
		{"rejects text that is not an address", "burdell", "Invalid input"},
		{"rejects an address with spaces around it", " burdell@gatech.edu ", "Invalid input"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t)
			r.signedUp(t, "user_100")
			invalid(t, c.name, r.update(t, "user_100", &queryv1.UserServiceUpdateProfileRequest{GtEmail: &c.in}), c.message)
			if s := r.stored(t, "user_100"); s.gtEmail != nil {
				t.Errorf("stored %v", *s.gtEmail)
			}
		})
	}
}

// "" is the form saying "remove it". It has to reach the column as NULL: an empty
// string would sit in the unique index and stop the next person who clears theirs
// from saving.
func TestUpdateProfileClearsTheAddressToNullRatherThanAnEmptyString(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "user_100", "user_200")
	for _, id := range []string{"user_100", "user_200"} {
		if err := r.update(t, id, &queryv1.UserServiceUpdateProfileRequest{GtEmail: new(id + "@gatech.edu")}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"user_100", "user_200"} {
		if err := r.update(t, id, &queryv1.UserServiceUpdateProfileRequest{GtEmail: new("")}); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if s := r.stored(t, id); s.gtEmail != nil {
			t.Errorf("%s: stored %q, want NULL", id, *s.gtEmail)
		}
	}
}

func TestUpdateProfileReportsAConflictWhenTheAddressIsOnAnotherAccount(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "user_100", "user_200")
	if err := r.update(t, "user_200", &queryv1.UserServiceUpdateProfileRequest{GtEmail: new("taken@gatech.edu")}); err != nil {
		t.Fatal(err)
	}
	// The same address in another case is the same address.
	err := r.update(t, "user_100", &queryv1.UserServiceUpdateProfileRequest{GtEmail: new("TAKEN@gatech.edu")})
	rpctest.Refused(t, "taken address", err, connect.CodeAlreadyExists, "That Georgia Tech email is already on another account.")
}

// z.string().url() is backed by new URL(), which accepts any scheme, so a data:
// URI would bypass the whole magic-byte pipeline updateProfileImage exists for.
func TestUpdateProfileRefusesAnExecutableURLScheme(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "user_a")
	for _, url := range []string{
		"data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==",
		"vbscript:msgbox(1)",
		"file:///etc/passwd",
	} {
		invalid(t, "image "+url, r.update(t, "user_a", &queryv1.UserServiceUpdateProfileRequest{Image: &url}), "URL scheme is not allowed")
		invalid(t, "website "+url, r.update(t, "user_a", &queryv1.UserServiceUpdateProfileRequest{Website: &url}), "URL scheme is not allowed")
	}
	// javascript: with an embedded tab or newline: the input scrub strips the
	// whitespace and refuses it before the URL check runs.
	for _, url := range []string{"java\nscript:alert(1)", "java\tscript:alert(1)"} {
		invalid(t, "image "+url, r.update(t, "user_a", &queryv1.UserServiceUpdateProfileRequest{Image: &url}))
		invalid(t, "website "+url, r.update(t, "user_a", &queryv1.UserServiceUpdateProfileRequest{Website: &url}))
	}
	if s := r.stored(t, "user_a"); s.image != nil || s.website != nil {
		t.Errorf("stored %+v", s)
	}
}

// A literal javascript: never reaches the scheme check: the input scrub, which
// runs on every string of every call, refuses it first, as it did in TypeScript.
func TestUpdateProfileScrubRefusesALiteralJavascriptURL(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "user_a")
	for _, url := range []string{"javascript:alert(1)", "JavaScript:alert(1)", " javascript:alert(1)"} {
		rpctest.Refused(t, url, r.update(t, "user_a", &queryv1.UserServiceUpdateProfileRequest{Image: &url}), connect.CodeInvalidArgument, "Invalid input: HTML and script content are not allowed")
	}
}

func TestUpdateProfileRefusesAStringThatIsNotAURL(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "user_a")
	for _, url := range []string{"notaurl", "example.com", "//example.com", "http://", "http://exa mple.com"} {
		// The scheme check runs on whatever the URL check left, as zod ran it.
		invalid(t, url, r.update(t, "user_a", &queryv1.UserServiceUpdateProfileRequest{Website: &url}), "Invalid URL", "URL scheme is not allowed")
	}
}

// The settings form resubmits every field on each save, so a scheme that is not
// executable must not block edits to the rest.
func TestUpdateProfileKeepsAnyOtherSchemeAndStoresTheURLTrimmed(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "user_a")
	if err := r.update(t, "user_a", &queryv1.UserServiceUpdateProfileRequest{Website: new("mailto:ada@example.com"), Image: new(" \thttps://example.com/a\nb.png \n")}); err != nil {
		t.Fatal(err)
	}
	if s := r.stored(t, "user_a"); *s.website != "mailto:ada@example.com" || *s.image != "https://example.com/ab.png" {
		t.Errorf("stored website %q, image %q", *s.website, *s.image)
	}
}

func TestUpdateProfileRefusesAnEmptyUpdate(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "user_a")
	invalid(t, "no fields", r.update(t, "user_a", &queryv1.UserServiceUpdateProfileRequest{}), "At least one field must be provided")
}

// ports: none, new in the Go backend (the zod length rules, which protovalidate says now)
func TestUpdateProfileChecksLengths(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "user_a")
	for _, c := range []struct {
		name string
		req  *queryv1.UserServiceUpdateProfileRequest
		ok   bool
	}{
		{"an empty name", &queryv1.UserServiceUpdateProfileRequest{Name: new("")}, false},
		{"a name of 100", &queryv1.UserServiceUpdateProfileRequest{Name: new(strings.Repeat("a", 100))}, true},
		{"a name of 101", &queryv1.UserServiceUpdateProfileRequest{Name: new(strings.Repeat("a", 101))}, false},
		// zod counts code points, not UTF-16 units.
		{"a name of 100 emoji", &queryv1.UserServiceUpdateProfileRequest{Name: new(strings.Repeat("🎉", 100))}, true},
		{"a name of 101 emoji", &queryv1.UserServiceUpdateProfileRequest{Name: new(strings.Repeat("🎉", 101))}, false},
		{"a bio of 500", &queryv1.UserServiceUpdateProfileRequest{Bio: new(strings.Repeat("a", 500))}, true},
		{"a bio of 501", &queryv1.UserServiceUpdateProfileRequest{Bio: new(strings.Repeat("a", 501))}, false},
		{"a location of 201", &queryv1.UserServiceUpdateProfileRequest{Location: new(strings.Repeat("a", 201))}, false},
		{"a website of 501", &queryv1.UserServiceUpdateProfileRequest{Website: new("https://e.co/" + strings.Repeat("a", 488))}, false},
	} {
		err := r.update(t, "user_a", c.req)
		if (err == nil) != c.ok || (!c.ok && connect.CodeOf(err) != connect.CodeInvalidArgument) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestUpdateProfileRefusesAnAnonymousCaller(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	rpctest.Refused(t, "anonymous", r.update(t, "", &queryv1.UserServiceUpdateProfileRequest{Name: new("x")}), connect.CodeUnauthenticated, "Not authenticated")
}
