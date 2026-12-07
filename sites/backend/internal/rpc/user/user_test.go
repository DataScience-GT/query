// ports: packages/api/src/.internal-tests/routers.test.ts (14. User Profile & Image Validation: me, and me returning the stored gtEmail)
package user_test

import (
	"net/http"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/user"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// me calls UserService.Me as caller, or anonymously when caller is empty.
func me(t *testing.T, caller string) (*queryv1.UserServiceMeResponse, error) {
	t.Helper()
	pool, _ := testdb.New(t)
	srv := rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewUserServiceHandler(user.New(pool), opts...)
	})
	exec := func(sql string) {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO "user" (id, email, name, image) VALUES ('user_100', 'user@example.com', 'Sample User', 'https://example.com/avatar.jpg')`)
	exec(`INSERT INTO user_profile (user_id, bio, website, location, gt_email) VALUES ('user_100', 'Student', 'https://example.com', 'Atlanta', 'gburdell3@gatech.edu')`)
	exec(`INSERT INTO "user" (id, email) VALUES ('bare', 'bare@example.com')`)

	var opts []connect.ClientOption
	if caller != "" {
		opts = append(opts, rpctest.As(caller))
	}
	res, err := queryv1connect.NewUserServiceClient(http.DefaultClient, srv.URL, opts...).
		Me(t.Context(), connect.NewRequest(&queryv1.UserServiceMeRequest{}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestMeReturnsTheUserAndTheirProfile(t *testing.T) {
	got, err := me(t, "user_100")
	if err != nil {
		t.Fatal(err)
	}
	if got.Id != "user_100" || got.Email != "user@example.com" || got.GetName() != "Sample User" || got.GetImage() != "https://example.com/avatar.jpg" ||
		got.GetBio() != "Student" || got.GetWebsite() != "https://example.com" || got.GetLocation() != "Atlanta" || got.GetGtEmail() != "gburdell3@gatech.edu" {
		t.Errorf("got %v", got)
	}
}

// A user with no profile row, and no name or image, has those fields absent,
// which a client reads as undefined, as it read the tRPC result's missing keys.
func TestMeLeavesAbsentWhatIsNull(t *testing.T) {
	got, err := me(t, "bare")
	if err != nil {
		t.Fatal(err)
	}
	if got.Id != "bare" || got.Email != "bare@example.com" || got.Name != nil || got.Image != nil || got.Bio != nil || got.Website != nil || got.Location != nil || got.GtEmail != nil {
		t.Errorf("got %v", got)
	}
}

func TestMeRefusesAnonymousAndUnknownUsers(t *testing.T) {
	_, err := me(t, "")
	rpctest.Refused(t, "anonymous", err, connect.CodeUnauthenticated, "Not authenticated")
	_, err = me(t, "deleted_user")
	rpctest.Refused(t, "a session whose user is gone", err, connect.CodeNotFound, "User not found")
}
