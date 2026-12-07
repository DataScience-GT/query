package user

import (
	"encoding/base64"
	"regexp"
	"slices"
	"strings"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// z.string().url() is backed by new URL(), which accepts any scheme, so a stored
// data: or javascript: URI would be handed straight to whoever renders it. This
// is a denylist of executing schemes rather than an http(s) allowlist: the
// settings form resubmits every field on each save, so an allowlist would let one
// legacy mailto: entry block edits to every other field.
var executableSchemes = []string{"javascript:", "data:", "vbscript:", "file:"}

const (
	msgBadURL       = "Invalid URL"
	msgUnsafeScheme = "URL scheme is not allowed"
	msgNotEmail     = "Invalid input"
	msgNotGT        = "Must be a gatech.edu address"
	msgNoFields     = "At least one field must be provided"
)

var (
	// zod's email pattern, which is stricter than the HTML one.
	emailPattern = regexp.MustCompile(`^(?:[A-Za-z0-9_'+\-]+\.)*[A-Za-z0-9_'+\-]*[A-Za-z0-9_+-]@(?:[A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$`)
	// Subdomains count: cc.gatech.edu is as much a GT address as the bare domain.
	// Each label before gatech.edu must be followed by its own dot, which is what
	// stops a lookalike like "notgatech.edu" from matching the tail.
	gtEmailPattern = regexp.MustCompile(`@([a-z0-9-]+\.)*gatech\.edu$`)
)

// profile is an UpdateProfile request that passed its checks. A nil field is left
// as it was, and an empty gtEmail with setGtEmail clears it.
type profile struct {
	name, image, bio, website, location *string
	gtEmail                             *string
	setGtEmail                          bool
}

// checkProfile is what the schema cannot say of an UpdateProfile request:
// the URL and email rules, and that something is named. The length rules are the
// schema's. Each rule reads what the TypeScript zod schema read, and in its order,
// with its messages.
func checkProfile(req *queryv1.UserServiceUpdateProfileRequest) (profile, error) {
	if req.Name == nil && req.Image == nil && req.Bio == nil && req.Website == nil && req.Location == nil && req.GtEmail == nil {
		return profile{}, rpc.Invalid(rpc.Violation{Message: msgNoFields})
	}
	p := profile{name: req.Name, bio: req.Bio, location: req.Location}
	var violations []rpc.Violation

	if req.Image != nil {
		var bad []string
		p.image, bad = safeURL(*req.Image)
		violations = appendAll(violations, "image", bad)
	}
	if req.Website != nil {
		p.website = req.Website
		if *req.Website != "" {
			var bad []string
			p.website, bad = safeURL(*req.Website)
			violations = appendAll(violations, "website", bad)
		}
	}
	if req.GtEmail != nil {
		p.setGtEmail = true
		if email := *req.GtEmail; email != "" {
			switch lower := strings.ToLower(jstext.Trim(email)); {
			case !emailPattern.MatchString(email):
				violations = append(violations, rpc.Violation{Field: "gt_email", Message: msgNotEmail})
			case !gtEmailPattern.MatchString(lower):
				violations = append(violations, rpc.Violation{Field: "gt_email", Message: msgNotGT})
			default:
				// Lowercased so the stored value matches the unique index
				// case-insensitively.
				p.gtEmail = &lower
			}
		}
	}

	if len(violations) > 0 {
		return profile{}, rpc.Invalid(violations...)
	}
	return p, nil
}

func appendAll(violations []rpc.Violation, field string, messages []string) []rpc.Violation {
	for _, m := range messages {
		violations = append(violations, rpc.Violation{Field: field, Message: m})
	}
	return violations
}

// safeURL is the URL as it is stored: trimmed, and without the tabs and newlines
// the URL parser drops, since the parser reads "java\nscript:" as javascript:.
// The messages are what is wrong with it. A URL that does not parse draws both
// "Invalid URL" and the scheme message, as zod ran the scheme check regardless.
func safeURL(value string) (*string, []string) {
	value = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(jstext.Trim(value))
	protocol, ok := jstext.URLProtocol(value)
	switch {
	case !ok:
		return nil, []string{msgBadURL, msgUnsafeScheme}
	case slices.Contains(executableSchemes, protocol):
		return nil, []string{msgUnsafeScheme}
	}
	return &value, nil
}

// decodeBase64 is Buffer.from(s, "base64"): a final partial group is read as far
// as it goes, and padding is optional. s holds only the base64 alphabet and
// trailing "=", which the request's pattern guarantees.
func decodeBase64(s string) []byte {
	s = strings.TrimRight(s, "=")
	if len(s)%4 == 1 {
		s = s[:len(s)-1]
	}
	b, _ := base64.RawStdEncoding.DecodeString(s)
	return b
}
