package rpc

import (
	"context"
	"net/http"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
)

// Caller is the signed-in user behind a request.
type Caller struct {
	auth.User
	// Admin is the caller's active, unexpired admin row. It is set for a method at
	// ACCESS_SCANNER, ACCESS_ADMIN or ACCESS_SUPER_ADMIN, and is nil otherwise.
	Admin *dbq.Admin
	// Leader says the caller has an active project leader row, and PlatformAdmin
	// that the caller is full staff. They are set for a method at
	// ACCESS_PROJECT_LEADER, where either one is enough to pass.
	Leader, PlatformAdmin bool
}

// Authenticate resolves a request's headers to its user. It returns nil, nil for
// an anonymous request and an error only when it could not tell.
type Authenticate func(ctx context.Context, h http.Header) (*auth.User, error)

// call is what the interceptors share about one request. failures starts it, so
// that it can log the caller the access interceptors admitted.
type call struct {
	caller *Caller
	roles  *auth.Store
}

type callKey struct{}

// CallerFrom is the user behind the request. A handler takes the user from here
// and from nowhere else: a request message never names the user it acts for. It
// is nil only for an anonymous call to an ACCESS_PUBLIC method, because every
// other level refuses an anonymous caller before the handler runs.
func CallerFrom(ctx context.Context) *Caller {
	if c, ok := ctx.Value(callKey{}).(*call); ok {
		return c.caller
	}
	return nil
}
