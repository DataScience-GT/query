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
// their desk; anyone else gets a guest session for the room, unless the browser
// already holds a live one from the same link, and the route sets the cookie.
func (s *Service) ActivateRoomLink(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceActivateRoomLinkRequest]) (*connect.Response[queryv1.JudgingDeskServiceActivateRoomLinkResponse], error) {
	signer, err := judging.NewSigner(s.secret)
	if err != nil {
		return nil, err
	}
	in := judging.ActivateInput{LinkID: req.Msg.LinkId, Sig: req.Msg.Sig, GuestToken: req.Header().Get(auth.JudgeGuestHeader)}
	if c := rpc.CallerFrom(ctx); c != nil {
		in.UserID = c.ID
		if c.Name != nil {
			in.UserName = *c.Name
		}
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
