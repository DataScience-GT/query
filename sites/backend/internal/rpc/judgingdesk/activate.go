package judgingdesk

import (
	"context"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// ActivateRoomLink is what scanning a room's QR code does, for the Next route
// /judge/activate/<link>. A signed-in member judge is seated in the room and goes to
// their desk; anyone else signed in gets a guest session bound to their account, so
// the own-team rule can see who they are, unless the browser already holds a live
// one from the same link, and the route sets the cookie. There are no signed-out
// judges: with no session the route sends the visitor to sign in first.
func (s *Service) ActivateRoomLink(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceActivateRoomLinkRequest]) (*connect.Response[queryv1.JudgingDeskServiceActivateRoomLinkResponse], error) {
	caller := rpc.CallerFrom(ctx)
	if caller == nil {
		return nil, rpc.Refuse(connect.CodeUnauthenticated, "Sign in to judge.")
	}
	signer, err := judging.NewSigner(s.secret)
	if err != nil {
		return nil, err
	}
	in := judging.ActivateInput{LinkID: req.Msg.LinkId, Sig: req.Msg.Sig, GuestToken: req.Header().Get(auth.JudgeGuestHeader)}
	in.UserID = caller.ID
	if caller.Name != nil {
		in.UserName = *caller.Name
	}
	activation, err := judging.ActivateRoomLink(ctx, s.db, signer, in, now())
	if err != nil {
		return nil, err
	}

	res := &queryv1.JudgingDeskServiceActivateRoomLinkResponse{
		Kind: activation.Kind, CookieMaxAgeSeconds: int32(judging.GuestCookieMaxAge.Seconds()),
	}
	if activation.Kind != judging.ActivationInvalid {
		res.HackathonId = &activation.HackathonID
	}
	if activation.Token != "" {
		res.Token = &activation.Token
	}
	return connect.NewResponse(res), nil
}
