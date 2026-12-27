package rpc

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

// The messages of the TypeScript gates, word for word.
const (
	msgNoDatabase  = "Service unavailable. Try again later."
	msgNoSession   = "Not authenticated"
	msgNoRule      = "No access rule for this method."
	msgScanner     = "Event staff access required"
	msgAdmin       = "Admin access required"
	msgSuperAdmin  = "Super admin access required"
	msgLeader      = "Project leader access required"
	msgReadOnly    = "Bug testers have read-only access. Ask an admin to make this change."
	msgBannedEvent = "You can't take part in Hacklytics events. If you think this is a mistake, email hello@hacklytics.io."
)

// accessOf reads the access option of a method.
func accessOf(md protoreflect.MethodDescriptor) queryv1.Access {
	a, _ := proto.GetExtension(md.Options(), queryv1.E_Access).(queryv1.Access)
	return a
}

// isRead reports whether a method is marked NO_SIDE_EFFECTS, which is what a
// tRPC query was. A bug tester may call reads only, and an unmarked method is a
// write.
func isRead(md protoreflect.MethodDescriptor) bool {
	opts, _ := md.Options().(*descriptorpb.MethodOptions)
	return opts.GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS
}

// callOf is the call that failures started.
func callOf(ctx context.Context) (*call, error) {
	if c, ok := ctx.Value(callKey{}).(*call); ok {
		return c, nil
	}
	return nil, connect.NewError(connect.CodeInternal, errors.New("rpc: no call in context"))
}

// methodOf is the method a request calls.
func methodOf(req connect.AnyRequest) (protoreflect.MethodDescriptor, bool) {
	md, ok := req.Spec().Schema.(protoreflect.MethodDescriptor)
	return md, ok
}

// authenticate denies by default: a call runs only when its method names an
// access level, a database is configured (requiresDb) and, above ACCESS_PUBLIC,
// a session names the caller (isAuthed). It does not check roles, which
// authorize does after the guards have run, as the tRPC middleware order had it.
// An ACCESS_INTERNAL method has no caller: only the Next server reaches /internal.
func authenticate(store *auth.Store, resolve Authenticate) connect.UnaryInterceptorFunc {
	if resolve == nil && store != nil {
		resolve = func(ctx context.Context, h http.Header) (*auth.User, error) {
			return store.Session(ctx, h.Get(auth.SessionHeader))
		}
	}
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			md, ok := methodOf(req)
			if !ok || accessOf(md) == queryv1.Access_ACCESS_UNSPECIFIED {
				return nil, Refuse(connect.CodePermissionDenied, msgNoRule)
			}
			if store == nil {
				return nil, Refuse(connect.CodeFailedPrecondition, msgNoDatabase)
			}
			c, err := callOf(ctx)
			if err != nil {
				return nil, err
			}
			c.roles = store
			level := accessOf(md)
			if level == queryv1.Access_ACCESS_INTERNAL {
				return next(ctx, req)
			}
			user, err := resolve(ctx, req.Header())
			if err != nil {
				return nil, err
			}
			if user != nil {
				c.caller = &Caller{User: *user}
			} else if level != queryv1.Access_ACCESS_PUBLIC {
				return nil, Refuse(connect.CodeUnauthenticated, msgNoSession)
			}
			return next(ctx, req)
		}
	}
}

// authorize checks the caller's role against the method's access level. The
// Store reads roles from the database on every call unless the Mux was given a
// cache, and then a demotion shows when the entry lapses (the admin row in 5 s,
// the rest in a minute) or is forgotten. A bug tester passes the staff levels for
// reads only.
func authorize() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			md, ok := methodOf(req)
			if !ok {
				return nil, Refuse(connect.CodePermissionDenied, msgNoRule)
			}
			c, err := callOf(ctx)
			if err != nil {
				return nil, err
			}
			if err := c.require(ctx, accessOf(md), isRead(md)); err != nil {
				return nil, err
			}
			return next(ctx, req)
		}
	}
}

// require is nil when the caller reaches level, and else the refusal a method of
// that level answers with. read says whether the method only reads.
func (c *call) require(ctx context.Context, level queryv1.Access, read bool) error {
	switch level {
	case queryv1.Access_ACCESS_SCANNER:
		// Anyone staffing the event, volunteers included.
		admin, err := c.admin(ctx)
		if err != nil {
			return err
		}
		if admin == nil {
			return Refuse(connect.CodePermissionDenied, msgScanner)
		}
		if auth.IsBugTester(admin.Role) && !read {
			return Refuse(connect.CodePermissionDenied, msgReadOnly)
		}
		c.caller.Admin = admin
	case queryv1.Access_ACCESS_ADMIN, queryv1.Access_ACCESS_SUPER_ADMIN:
		// Full staff. A volunteer holds an admin row too, and is refused here.
		admin, err := c.admin(ctx)
		if err != nil {
			return err
		}
		readOnly := admin != nil && auth.IsBugTester(admin.Role)
		if admin == nil || (!auth.IsStaff(admin.Role) && !readOnly) {
			return Refuse(connect.CodePermissionDenied, msgAdmin)
		}
		if readOnly && !read {
			return Refuse(connect.CodePermissionDenied, msgReadOnly)
		}
		if level == queryv1.Access_ACCESS_SUPER_ADMIN && admin.Role != "super_admin" {
			return Refuse(connect.CodePermissionDenied, msgSuperAdmin)
		}
		c.caller.Admin = admin
	case queryv1.Access_ACCESS_PROJECT_LEADER:
		// Leading is a standing appointment, not scoped to a hackathon. Staff pass
		// without a project leader row, to cover for a leader who has gone quiet.
		leader, err := c.roles.ProjectLeader(ctx, c.caller.ID)
		if err != nil {
			return err
		}
		staff, err := c.isStaff(ctx)
		if err != nil {
			return err
		}
		if !leader && !staff {
			return Refuse(connect.CodePermissionDenied, msgLeader)
		}
		c.caller.Leader, c.caller.PlatformAdmin = leader, staff
	case queryv1.Access_ACCESS_PUBLIC, queryv1.Access_ACCESS_SIGNED_IN, queryv1.Access_ACCESS_INTERNAL:
	default:
		return Refuse(connect.CodePermissionDenied, msgNoRule)
	}
	return nil
}

// admin is the caller's active admin row, or nil when there is none or its term
// has run out.
func (c *call) admin(ctx context.Context) (*dbq.Admin, error) {
	admin, err := c.roles.Admin(ctx, c.caller.ID)
	if err != nil || admin == nil || auth.Expired(admin, time.Now()) {
		return nil, err
	}
	return admin, nil
}

// isStaff reports whether the caller holds a full staff role. A bug tester does
// not, because this widens answers and lets the caller act on other leaders'
// initiatives.
func (c *call) isStaff(ctx context.Context) (bool, error) {
	return c.roles.Staff(ctx, c.caller.ID)
}

// IsStaff reports whether the caller holds a full staff role, for an
// ACCESS_PUBLIC method that widens its answer for staff. An anonymous caller is
// not staff.
func IsStaff(ctx context.Context) (bool, error) {
	c, err := callOf(ctx)
	if err != nil || c.caller == nil {
		return false, err
	}
	return c.isStaff(ctx)
}

// RefuseBugTester turns a bug tester away. ACCESS_ADMIN and ACCESS_SCANNER let
// one run reads, but not the reads that hand over judging results or people's
// personal data.
func RefuseBugTester(ctx context.Context) error {
	if IsBugTester(ctx) {
		return Refuse(connect.CodePermissionDenied, msgAdmin)
	}
	return nil
}

// IsBugTester reports whether the caller of a staff method is a bug tester, for
// one that answers them with personal fields left out.
func IsBugTester(ctx context.Context) bool {
	c := CallerFrom(ctx)
	return c != nil && c.Admin != nil && auth.IsBugTester(c.Admin.Role)
}

// HideAddress is name, or "" when it is an email address: a stored name can be
// one where the person had no other.
func HideAddress(name string) string {
	if strings.Contains(name, "@") {
		return ""
	}
	return name
}

// HideAddressPtr is HideAddress for a name that may be missing.
func HideAddressPtr(name *string) *string {
	if name == nil || HideAddress(*name) == "" {
		return nil
	}
	return name
}

// RequireNotBanned refuses a caller whose email is banned from hackathons. A
// handler calls it first, on the methods where someone takes part: registering,
// the interest list, teams, submitting, applying to judge and event-code
// check-in. It is not for reads or for the ways out (withdraw, leave), so a
// banned person can still see and undo what they already did.
func RequireNotBanned(ctx context.Context) error {
	c, err := callOf(ctx)
	if err != nil {
		return err
	}
	if c.caller == nil {
		return Refuse(connect.CodeUnauthenticated, msgNoSession)
	}
	banned, err := c.roles.HackathonBanned(ctx, c.caller.Email)
	if err != nil {
		return err
	}
	if banned {
		return Refuse(connect.CodePermissionDenied, msgBannedEvent)
	}
	return nil
}
