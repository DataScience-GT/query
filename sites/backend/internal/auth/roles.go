package auth

import (
	"slices"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
)

// BugTesterRole is the read-only QA role. It sees what staff see, and every
// write is refused.
const BugTesterRole = "bug_tester"

// staffRoles is an allow-list, not "anything but volunteer": a role added later
// must not become full staff by default.
var staffRoles = []string{"super_admin", "admin", "moderator"}

// IsStaff reports whether role is full staff, as opposed to a volunteer or a bug
// tester.
func IsStaff(role string) bool { return slices.Contains(staffRoles, role) }

// IsBugTester reports whether role is the read-only QA role.
func IsBugTester(role string) bool { return role == BugTesterRole }

// Expired reports whether a fixed-term admin row has run out at now. A NULL
// term is a standing appointment. The row still comes back from the database,
// because the staff page has to show an expired term to renew it.
func Expired(admin *dbq.Admin, now time.Time) bool {
	return admin.ExpiresAt != nil && !admin.ExpiresAt.After(now)
}
