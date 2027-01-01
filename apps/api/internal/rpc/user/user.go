// Package user serves query.v1.UserService.
package user

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/photos"
	"github.com/DataScience-GT/query/apps/api/internal/portalctx"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// Service is query.v1.UserService.
type Service struct {
	q      *dbq.Queries
	photos photos.Store // nil keeps uploaded photos in the database
}

// New reads through db and puts uploaded photos in store.
func New(db dbq.DBTX, store photos.Store) *Service { return &Service{q: dbq.New(db), photos: store} }

// Me is the signed-in user with their profile, kept for two minutes. A column
// that is NULL, or a user with no profile row, is an absent field.
func (s *Service) Me(ctx context.Context, _ *connect.Request[queryv1.UserServiceMeRequest]) (*connect.Response[queryv1.UserServiceMeResponse], error) {
	row, err := auth.Me(ctx, rpc.CacheFrom(ctx), s.q, rpc.CallerFrom(ctx).ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.Refuse(connect.CodeNotFound, "User not found")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.UserServiceMeResponse{
		Id:       row.ID,
		Email:    row.Email,
		Name:     row.Name,
		Image:    row.Image,
		Bio:      row.Bio,
		Website:  row.Website,
		Location: row.Location,
		GtEmail:  row.GtEmail,
	}), nil
}

// GetPortalContext is the caller's staff, judge, project leader and membership
// state, kept for five minutes.
func (s *Service) GetPortalContext(ctx context.Context, _ *connect.Request[queryv1.UserServiceGetPortalContextRequest]) (*connect.Response[queryv1.UserServiceGetPortalContextResponse], error) {
	c, err := portalctx.Get(ctx, rpc.CacheFrom(ctx), s.q, rpc.CallerFrom(ctx).ID)
	if err != nil {
		return nil, err
	}
	m := c.Member
	member := &queryv1.UserServiceMemberContext{
		IsMember:      m.IsMember,
		IsActive:      m.IsActive,
		HasLapsed:     m.HasLapsed,
		DaysRemaining: m.DaysRemaining,
		MemberType:    m.MemberType,
		RenewalCount:  m.RenewalCount,
	}
	if m.ExpiresAt != nil {
		member.ExpiresAt = timestamppb.New(*m.ExpiresAt)
	}
	return connect.NewResponse(&queryv1.UserServiceGetPortalContextResponse{
		IsAdmin:         c.IsAdmin,
		IsScanner:       c.IsScanner,
		IsBugTester:     c.IsBugTester,
		Role:            c.Role,
		Permissions:     c.Permissions,
		IsJudge:         c.IsJudge,
		JudgeId:         c.JudgeID,
		JudgeName:       c.JudgeName,
		IsProjectLeader: c.IsProjectLeader,
		Member:          member,
	}), nil
}

// UpdateProfile changes the fields the request names. The user row and the
// profile row are written one after the other, not in one transaction, as they
// were in TypeScript.
func (s *Service) UpdateProfile(ctx context.Context, req *connect.Request[queryv1.UserServiceUpdateProfileRequest]) (*connect.Response[queryv1.UserServiceUpdateProfileResponse], error) {
	p, err := checkProfile(req.Msg)
	if err != nil {
		return nil, err
	}
	id := rpc.CallerFrom(ctx).ID

	if p.name != nil || p.image != nil {
		before, err := s.q.UpdateUserNameImage(ctx, dbq.UpdateUserNameImageParams{ID: id, Name: p.name, Image: p.image})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if p.image != nil {
			photos.Release(ctx, s.photos, id, before, *p.image)
		}
	}
	if p.bio != nil || p.website != nil || p.location != nil || p.setGtEmail {
		err := s.q.UpsertProfile(ctx, dbq.UpsertProfileParams{
			UserID: id, Bio: p.bio, Website: p.website, Location: p.location, GtEmail: p.gtEmail,
			SetGtEmail: p.setGtEmail, Now: rpc.Now(),
		})
		// The address is on somebody else's account. Saying so is safe: whoever typed
		// it either owns it or is claiming it, and both need to know the save did not
		// happen.
		if db.IsUniqueViolation(err) {
			return nil, rpc.Refuse(connect.CodeAlreadyExists, "That Georgia Tech email is already on another account.")
		}
		if err != nil {
			return nil, err
		}
	}
	return connect.NewResponse(&queryv1.UserServiceUpdateProfileResponse{Success: true}), nil
}

// maxImageSide is the most pixels an avatar may be wide or tall.
const maxImageSide = 2000

const msgCorrupt = "Invalid image dimensions. File may be corrupt."

// UpdateProfileImage stores a JPEG, PNG or WebP data URI as the caller's image,
// after reading its header: the request's pattern admits only those three, and a
// header that says otherwise, or is cut short, is refused. With a photo bucket
// the bytes go there and the image is a link to them.
func (s *Service) UpdateProfileImage(ctx context.Context, req *connect.Request[queryv1.UserServiceUpdateProfileImageRequest]) (*connect.Response[queryv1.UserServiceUpdateProfileImageResponse], error) {
	dataURI := req.Msg.Base64Image
	_, payload, _ := strings.Cut(dataURI, ",")
	data := decodeBase64(payload)
	size, ok := readImageSize(data)
	if !ok {
		return nil, rpc.Refuse(connect.CodeInvalidArgument, msgCorrupt)
	}
	if size.width > maxImageSide || size.height > maxImageSide {
		return nil, rpc.Refuse(connect.CodeInvalidArgument, "Image dimensions exceed the maximum allowed size of 2000x2000 pixels.")
	}
	id := rpc.CallerFrom(ctx).ID
	image := dataURI
	if s.photos != nil {
		link, err := photos.Save(ctx, s.photos, id, data)
		if errors.Is(err, photos.ErrNotImage) {
			return nil, rpc.Refuse(connect.CodeInvalidArgument, msgCorrupt)
		}
		if err != nil {
			return nil, err
		}
		image = link
	}
	before, err := s.q.UpdateUserNameImage(ctx, dbq.UpdateUserNameImageParams{ID: id, Image: &image})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		// The new object stays: the write may have landed and only its answer got lost.
		return nil, err
	}
	photos.Release(ctx, s.photos, id, before, image)
	return connect.NewResponse(&queryv1.UserServiceUpdateProfileImageResponse{Success: true}), nil
}
