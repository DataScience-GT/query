package hackathon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/ratelimit"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// maxDraftBytes is the most a saved draft may weigh as JSON. Each field has its
// own length cap, so this only bites on text that is many bytes a character; it
// keeps one row small whatever the form sends.
const maxDraftBytes = 32 * 1024

// draftLimit is the form's autosave, a save a moment after each pause in typing,
// so a long sitting is dozens of them. Per person, since the row is keyed that
// way and an address is shared by a whole campus.
var draftLimit = ratelimit.Limit{Max: 120, Refill: 120.0 / 3600}

// draftJSON is a draft as it is stored: compact JSON under the form's own key
// names, with the fields it holds and no others. The TypeScript wrote the same
// shape, so a draft saved by either is read by the other.
func draftJSON(d *queryv1.HackathonServiceDraftData) ([]byte, error) {
	raw, err := protojson.Marshal(d)
	if err != nil {
		return nil, err
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, err
	}
	return compact.Bytes(), nil
}

// GetMyDraft is the application somebody started and has not submitted, for the
// form to reopen on, here or on another device.
func (s *Service) GetMyDraft(ctx context.Context, req *connect.Request[queryv1.HackathonServiceGetMyDraftRequest]) (*connect.Response[queryv1.HackathonServiceGetMyDraftResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	row, err := s.q.DraftOf(ctx, dbq.DraftOfParams{UserID: rpc.CallerFrom(ctx).ID, HackathonID: req.Msg.HackathonId})
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.HackathonServiceGetMyDraftResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	data := &queryv1.HackathonServiceDraftData{}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(row.Data, data); err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonServiceGetMyDraftResponse{
		Value: &queryv1.HackathonServiceDraft{Data: data, UpdatedAt: ts(row.UpdatedAt)},
	}), nil
}

// SaveMyDraft is the autosave of the application form: one row per person per
// edition, replaced whole on every save. Refused once registration is closed or
// the person has already applied, since there is then nothing to finish. A key
// the draft does not name is not in the request message, so it is dropped before
// it can be stored.
func (s *Service) SaveMyDraft(ctx context.Context, req *connect.Request[queryv1.HackathonServiceSaveMyDraftRequest]) (*connect.Response[queryv1.HackathonServiceSaveMyDraftResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	data, err := draftJSON(req.Msg.Data)
	if err != nil {
		return nil, err
	}
	if len(data) > maxDraftBytes {
		return nil, rpc.Invalid(rpc.Violation{Field: "data", Message: "That draft is too large to save."})
	}
	userID, hackathonID := rpc.CallerFrom(ctx).ID, req.Msg.HackathonId
	if shared := rpc.SharedFrom(ctx); shared != nil && !shared.Consume(ctx, "application-draft:"+userID, draftLimit, 1).Allowed {
		return nil, rpc.Refuse(connect.CodeResourceExhausted, "Too many saves in a short time. Your answers are still kept on this device.")
	}

	h, err := s.q.GetHackathon(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("Hackathon not found")
	}
	if err != nil {
		return nil, err
	}
	now := s.now()
	if !open(h, now) {
		return nil, badRequest(msgNotOpen)
	}
	switch _, err := s.q.ParticipantOf(ctx, dbq.ParticipantOfParams{HackathonID: hackathonID, UserID: userID}); {
	case err == nil:
		return nil, badRequest(msgAlreadyRegistered)
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	if err := s.q.UpsertDraft(ctx, dbq.UpsertDraftParams{UserID: userID, HackathonID: hackathonID, Data: data, UpdatedAt: now}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonServiceSaveMyDraftResponse{SavedAt: ts(now)}), nil
}
