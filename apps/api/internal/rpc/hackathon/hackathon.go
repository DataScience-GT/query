// Package hackathon serves query.v1.HackathonService.
package hackathon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/fanout"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// volatileTTL is how long what an edition write can change is kept: short
// enough that a seat count or a deadline that passes is never long out of date.
const volatileTTL = 5 * time.Second

// Service is query.v1.HackathonService.
type Service struct {
	pool  *pgxpool.Pool
	q     *dbq.Queries
	d     *discord.Discord
	mail  mail.Sender
	audit *audit.Recorder
	// emailConcurrency is how many sends of the registration-open notice run at once.
	emailConcurrency int
	// Now is the clock. A test sets it; New leaves time.Now.
	Now func() time.Time
}

// New serves editions and registrations from pool. d gets the Discord roles an
// edition ending or a withdrawal can take back, and sender the registration-open
// notices. getenv reads the mail concurrency.
func New(pool *pgxpool.Pool, d *discord.Discord, sender mail.Sender, getenv func(string) string) *Service {
	return &Service{
		pool: pool, q: dbq.New(pool), d: d, mail: sender, audit: audit.New(pool),
		emailConcurrency: fanout.EmailConcurrency(getenv), Now: time.Now,
	}
}

// now is the clock in whole milliseconds, as a JavaScript Date held it.
func (s *Service) now() time.Time { return jstime.Millis(s.Now()) }

// prize is one entry of the prizes column, as the TypeScript stored it.
type prize struct {
	Place       string  `json:"place"`
	Amount      float64 `json:"amount"`
	Description *string `json:"description,omitempty"`
}

func prizesOf(raw []byte) []*queryv1.HackathonServicePrize {
	var stored []prize
	if json.Unmarshal(raw, &stored) != nil {
		return nil
	}
	out := make([]*queryv1.HackathonServicePrize, len(stored))
	for i, p := range stored {
		out[i] = &queryv1.HackathonServicePrize{Place: p.Place, Amount: p.Amount, Description: p.Description}
	}
	return out
}

func prizesJSON(p *queryv1.HackathonServicePrizes) ([]byte, error) {
	if p == nil {
		return nil, nil
	}
	stored := make([]prize, len(p.Items))
	for i, item := range p.Items {
		stored[i] = prize{Place: item.Place, Amount: item.Amount, Description: item.Description}
	}
	return json.Marshal(stored)
}

// hackathonMsg is an edition with its seats taken.
func hackathonMsg(h dbq.Hackathon, seated int32) *queryv1.HackathonServiceHackathon {
	return &queryv1.HackathonServiceHackathon{
		Id: h.ID, Name: h.Name, Description: h.Description, Location: h.Location,
		StartDate: rpc.TS(h.StartDate), EndDate: rpc.TS(h.EndDate),
		RegistrationDeadline: rpc.TSPtr(h.RegistrationDeadline), HackingStartTime: rpc.TSPtr(h.HackingStartTime),
		MaxParticipants: h.MaxParticipants, Status: h.Status, Prizes: prizesOf(h.Prizes),
		Rules: h.Rules, Theme: h.Theme, Tracks: h.Tracks, Challenges: h.Challenges, WebsiteUrl: h.WebsiteUrl,
		IsPublic: h.IsPublic, JudgingActive: h.JudgingActive,
		StoreCatalogVisible: h.StoreCatalogVisible, StoreOpen: h.StoreOpen, StoreLocation: h.StoreLocation,
		JudgeApplicationsClosed: h.JudgeApplicationsClosed,
		CreatedAt:               rpc.TS(h.CreatedAt), UpdatedAt: rpc.TS(h.UpdatedAt), CurrentParticipants: seated,
	}
}

// into reads src into dst, a message that carries the same fields under the same
// numbers: the edition's fields direct in a response, and the application form
// without its consents. TestSharedFieldsKeepTheirNumbers holds the messages to
// that.
func into(dst, src proto.Message) error {
	b, err := proto.Marshal(src)
	if err != nil {
		return err
	}
	return proto.Unmarshal(b, dst)
}

// List is the editions the caller may see. The public read starts beside the
// staff check, so nearly every caller, who is not staff, costs one round trip: a
// staff caller discards it and reads the staff listing. Staff-only statuses stay
// listable by staff (the setup and judging pages pick an edition off this), so
// both the rows and the cache entry depend on who asks.
func (s *Service) List(ctx context.Context, req *connect.Request[queryv1.HackathonServiceListRequest]) (*connect.Response[queryv1.HackathonServiceListResponse], error) {
	in := req.Msg
	status := in.GetStatus()
	limit, offset := int32(20), in.GetOffset()
	if in.Limit != nil {
		limit = *in.Limit
	}
	read := func(staff bool) ([]*queryv1.HackathonServiceHackathon, error) {
		viewer := "public"
		if staff {
			viewer = "admin"
		}
		upcoming := "all"
		if in.GetUpcoming() {
			upcoming = "upcoming"
		}
		key := fmt.Sprintf("hackathons:list:%s:%s:%s:%d:%d", viewer, cmp.Or(status, "all"), upcoming, limit, offset)
		return cache.GetOrSet(ctx, rpc.CacheFrom(ctx), key, volatileTTL, func(ctx context.Context) ([]*queryv1.HackathonServiceHackathon, error) {
			arg := dbq.ListSeatedHackathonsParams{PublicOnly: !staff, PageLimit: limit, PageOffset: offset}
			if in.Status != nil {
				arg.Status = in.Status
			}
			if in.GetUpcoming() {
				now := s.now()
				arg.StartsAfter = &now
			}
			rows, err := s.q.ListSeatedHackathons(ctx, arg)
			if err != nil {
				return nil, err
			}
			items := make([]*queryv1.HackathonServiceHackathon, len(rows))
			for i, r := range rows {
				items[i] = hackathonMsg(r.Hackathon, r.CurrentParticipants)
			}
			return items, nil
		})
	}

	type listing struct {
		items []*queryv1.HackathonServiceHackathon
		err   error
	}
	var public chan listing
	if status != "draft" {
		public = make(chan listing, 1)
		go func() {
			items, err := read(false)
			public <- listing{items, err}
		}()
	}
	staff, err := rpc.IsStaff(ctx)
	if err != nil {
		return nil, err
	}
	var items []*queryv1.HackathonServiceHackathon
	switch {
	case staff:
		items, err = read(true)
	case public != nil:
		l := <-public
		items, err = l.items, l.err
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonServiceListResponse{Items: items}), nil
}

// ListAll is every edition with its seats, for staff.
func (s *Service) ListAll(ctx context.Context, _ *connect.Request[queryv1.HackathonServiceListAllRequest]) (*connect.Response[queryv1.HackathonServiceListAllResponse], error) {
	items, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), "hackathons:list:all", volatileTTL, func(ctx context.Context) ([]*queryv1.HackathonServiceHackathon, error) {
		rows, err := s.q.ListAllSeatedHackathons(ctx)
		if err != nil {
			return nil, err
		}
		items := make([]*queryv1.HackathonServiceHackathon, len(rows))
		for i, r := range rows {
			items[i] = hackathonMsg(r.Hackathon, r.CurrentParticipants)
		}
		return items, nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonServiceListAllResponse{Items: items}), nil
}

var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// toSlug must match hackathonSlug in apps/web/lib/hackathon-slug.ts. The
// special case is JavaScript's full lowercase mapping of the dotted capital I,
// which is an i and a combining dot, where Go's is the i alone: the dot is a
// separator here, and the two disagree on whether one follows.
func toSlug(value string) string {
	value = strings.ToLower(strings.ReplaceAll(value, "İ", "i̇"))
	return strings.Trim(slugRuns.ReplaceAllString(value, "-"), "-")
}

var slugRuns = regexp.MustCompile(`[^a-z0-9]+`)

// decodeParam must match decodeHackathonParam in the same file: decodeURIComponent
// up to twice, stopping at a string that does not decode. It throws on a
// malformed escape and on bytes that are not UTF-8, and url.PathUnescape only on
// the first.
func decodeParam(value string) string {
	current := value
	for range 2 {
		next, err := url.PathUnescape(current)
		if err != nil || !utf8.ValidString(next) || next == current {
			break
		}
		current = next
	}
	return current
}

// uniqueNonEmpty is values without the empty and the repeated, in order.
func uniqueNonEmpty(values ...string) []string {
	var out []string
	for _, v := range values {
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// findByNameOrSlug is the exact name first (including a percent-encoded name
// from old admin links), then the slug the portal links with. The name is unique
// and indexed, so a link carrying it exactly stops at one key lookup and never
// scans; anything else is answered from the one read of every name.
func (s *Service) findByNameOrSlug(ctx context.Context, value string) (dbq.SeatedHackathonByNameRow, error) {
	candidates := uniqueNonEmpty(value, decodeParam(value))
	if len(candidates) == 0 {
		return dbq.SeatedHackathonByNameRow{}, pgx.ErrNoRows
	}
	exact, err := s.q.SeatedHackathonByName(ctx, candidates[0])
	if !errors.Is(err, pgx.ErrNoRows) {
		return exact, err
	}
	names, err := s.q.HackathonNames(ctx)
	if err != nil {
		return exact, err
	}
	slugs := make([]string, len(candidates))
	for i, c := range candidates {
		slugs[i] = toSlug(c)
	}
	found := -1
	for i, n := range names {
		if slices.Contains(candidates, n.Name) {
			found = i
			break
		}
	}
	for i, n := range names {
		if found >= 0 {
			break
		}
		if slices.Contains(slugs, toSlug(n.Name)) {
			found = i
		}
	}
	if found < 0 {
		return exact, pgx.ErrNoRows
	}
	return s.q.SeatedHackathonByName(ctx, names[found].Name)
}

// visible refuses an edition only staff may see, as an edition that does not
// exist: saying a hidden one exists is most of the leak.
func visible(ctx context.Context, status string) error {
	if status != "draft" {
		return nil
	}
	staff, err := rpc.IsStaff(ctx)
	if err != nil {
		return err
	}
	if !staff {
		return rpc.NotFound("Hackathon not found")
	}
	return nil
}

// GetById is an edition by id, name or slug. A draft stays fetchable by anyone
// who guesses either, so visibility is enforced on the way out of the cache too:
// otherwise one staff lookup would warm it and serve the unannounced edition to
// everybody. Only a draft is held back: an edition that is not public is
// invite-only, and its participants still need to open the link.
//
// An edition is cached under its id and nothing else. A name lookup always reads
// the database and only refreshes the id's entry: a second copy under the name
// would outlive the eviction by id and keep serving a stale seat count.
func (s *Service) GetById(ctx context.Context, req *connect.Request[queryv1.HackathonServiceGetByIdRequest]) (*connect.Response[queryv1.HackathonServiceGetByIdResponse], error) {
	id := req.Msg.Id
	isUUID := uuidPattern.MatchString(id)
	c := rpc.CacheFrom(ctx)
	if isUUID {
		if cached, ok := cache.Get[*queryv1.HackathonServiceGetByIdResponse](c, "hackathon:"+id); ok {
			if err := visible(ctx, cached.Status); err != nil {
				return nil, err
			}
			return connect.NewResponse(cached), nil
		}
	}
	var h dbq.Hackathon
	var seated int32
	var err error
	if isUUID {
		var row dbq.SeatedHackathonByIDRow
		row, err = s.q.SeatedHackathonByID(ctx, id)
		h, seated = row.Hackathon, row.CurrentParticipants
	} else {
		var row dbq.SeatedHackathonByNameRow
		row, err = s.findByNameOrSlug(ctx, id)
		h, seated = row.Hackathon, row.CurrentParticipants
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Hackathon not found")
	}
	if err != nil {
		return nil, err
	}
	res := &queryv1.HackathonServiceGetByIdResponse{}
	if err := into(res, hackathonMsg(h, seated)); err != nil {
		return nil, err
	}
	c.Set("hackathon:"+h.ID, res, volatileTTL)
	if err := visible(ctx, h.Status); err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// websiteURL refuses a string new URL() does not parse, as z.string().url() did,
// and one that is not a web link. The TypeScript took any scheme, and the page
// renders this as a link for everyone, so a stored data: or javascript: URL was a
// script waiting for a click.
func websiteURL(v *string) []rpc.Violation {
	if v == nil {
		return nil
	}
	protocol, ok := jstext.URLProtocol(*v)
	switch {
	case !ok:
		return []rpc.Violation{{Field: "website_url", Message: "Invalid URL"}}
	case protocol != "http:" && protocol != "https:":
		return []rpc.Violation{{Field: "website_url", Message: "Must start with http:// or https://"}}
	}
	return nil
}

// Create is a new edition. Admin links are built from the name, so a duplicate
// makes one of the two unreachable, which is worth saying plainly.
func (s *Service) Create(ctx context.Context, req *connect.Request[queryv1.HackathonServiceCreateRequest]) (*connect.Response[queryv1.HackathonServiceCreateResponse], error) {
	in := req.Msg
	if v := websiteURL(in.WebsiteUrl); v != nil {
		return nil, rpc.Invalid(v...)
	}
	prizes, err := prizesJSON(in.Prizes)
	if err != nil {
		return nil, err
	}
	h, err := s.q.InsertHackathon(ctx, dbq.InsertHackathonParams{
		Name: in.Name, Description: in.Description, Location: in.Location,
		StartDate: *rpc.TimePtr(in.StartDate), EndDate: *rpc.TimePtr(in.EndDate),
		RegistrationDeadline: rpc.TimePtr(in.RegistrationDeadline), HackingStartTime: rpc.TimePtr(in.HackingStartTime),
		MaxParticipants: in.MaxParticipants, Prizes: prizes, Rules: in.Rules, Theme: in.Theme,
		Tracks: listOf(in.Tracks), Challenges: listOf(in.Challenges), WebsiteUrl: in.WebsiteUrl,
		Status: cmp.Or(in.GetStatus(), "draft"),
	})
	if db.IsUniqueViolation(err) {
		return nil, rpc.Conflict(fmt.Sprintf("A hackathon named \"%s\" already exists. Names are used in admin links, so they have to be distinct.", in.Name))
	}
	if err != nil {
		return nil, err
	}
	rpc.CacheFrom(ctx).DeletePattern("hackathons:*")
	res := &queryv1.HackathonServiceCreateResponse{}
	if err := into(res, hackathonMsg(h, 0)); err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// Update changes the fields the request names. The dates are checked against the
// stored ones, so a partial update cannot end an edition before it starts. The
// registration deadline is deliberately not held to the start date here, as it is
// when creating: organisers reopen registration mid-event to admit walk-ins.
func (s *Service) Update(ctx context.Context, req *connect.Request[queryv1.HackathonServiceUpdateRequest]) (*connect.Response[queryv1.HackathonServiceUpdateResponse], error) {
	in := req.Msg
	if v := websiteURL(in.WebsiteUrl); v != nil {
		return nil, rpc.Invalid(v...)
	}
	existing, err := s.q.GetHackathon(ctx, in.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Hackathon not found")
	}
	if err != nil {
		return nil, err
	}

	start, end := existing.StartDate, existing.EndDate
	if in.StartDate != nil {
		start = *rpc.TimePtr(in.StartDate)
	}
	if in.EndDate != nil {
		end = *rpc.TimePtr(in.EndDate)
	}
	if !end.After(start) {
		return nil, rpc.BadRequest("End date must be after start date")
	}
	hacking := existing.HackingStartTime
	switch {
	case in.ClearHackingStartTime:
		hacking = nil
	case in.HackingStartTime != nil:
		hacking = rpc.TimePtr(in.HackingStartTime)
	}
	if hacking != nil && (hacking.Before(start) || hacking.After(end)) {
		return nil, rpc.BadRequest("Hacking start time must be within the event window (between start date and end date)")
	}

	prizes, err := prizesJSON(in.Prizes)
	if err != nil {
		return nil, err
	}
	arg := dbq.UpdateHackathonParams{
		ID: in.Id, Name: in.Name, Description: in.Description, Location: in.Location,
		StartDate: rpc.TimePtr(in.StartDate), EndDate: rpc.TimePtr(in.EndDate),
		ClearRegistrationDeadline: in.ClearRegistrationDeadline, RegistrationDeadline: rpc.TimePtr(in.RegistrationDeadline),
		ClearHackingStartTime: in.ClearHackingStartTime, HackingStartTime: rpc.TimePtr(in.HackingStartTime),
		ClearMaxParticipants: in.ClearMaxParticipants, MaxParticipants: in.MaxParticipants,
		Status:      in.Status,
		ClearPrizes: in.ClearPrizes, Prizes: prizes,
		ClearRules: in.ClearRules, Rules: in.Rules, Theme: in.Theme,
		ClearTracks: in.ClearTracks, Tracks: listOf(in.Tracks),
		ClearChallenges: in.ClearChallenges, Challenges: listOf(in.Challenges),
		ClearWebsiteUrl: in.ClearWebsiteUrl, WebsiteUrl: in.WebsiteUrl,
		IsPublic: in.IsPublic, JudgeApplicationsClosed: in.JudgeApplicationsClosed, UpdatedAt: s.now(),
	}

	// A status change can move Discord roles: an edition that ends takes them with
	// it and one reopened gives them back, and opening registration starts the
	// volunteer staff tier's role. Whoever it can move a role for is marked
	// pending in the same transaction as the status, and nobody else: each mark is
	// a sync owed, and the daily job pays only so many a day.
	var updated dbq.Hackathon
	var owed []string
	var from string
	moves := false
	if in.Status != nil {
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
			q := dbq.New(tx)
			// Decided on the status locked here, not the one read above: an edition
			// another organiser ended meanwhile must be decided as ended.
			if from, err = q.HackathonStatusForUpdate(ctx, in.Id); err != nil {
				return err
			}
			if updated, err = q.UpdateHackathon(ctx, arg); err != nil {
				return err
			}
			if moves = discord.StatusMovesRoles(from, *in.Status); moves {
				owed, err = discord.MarkStatusChangePending(ctx, tx, in.Id, from, *in.Status)
			}
			return err
		})
		if err == nil && moves {
			// Marked again once the status is in: somebody given a role for this
			// edition while the change was in flight (a judge added) was not there to
			// mark, and their own sync may have read the old status. Not tied to the
			// request: the status is in, so its marks must be too.
			markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			again, markErr := discord.MarkStatusChangePending(markCtx, s.pool, in.Id, from, *in.Status)
			cancel()
			if markErr == nil {
				owed = again
			} else {
				slog.ErrorContext(ctx, "discord: marking after a status change failed", "hackathon", in.Id, "err", markErr)
			}
		}
	} else {
		updated, err = s.q.UpdateHackathon(ctx, arg)
	}
	switch {
	case db.IsUniqueViolation(err):
		return nil, rpc.Conflict(fmt.Sprintf("Another hackathon is already named \"%s\". Names are used in admin links, so they have to be distinct.", in.GetName()))
	case errors.Is(err, pgx.ErrNoRows):
		return nil, rpc.NotFound("Hackathon not found")
	case err != nil:
		return nil, err
	}

	// As many as one request has time for are cleared now; the daily job takes the rest.
	s.d.SyncRolesFor(ctx, owed, 0)

	c := rpc.CacheFrom(ctx)
	c.Delete("hackathon:" + in.Id)
	c.DeletePattern("hackathons:*")
	res := &queryv1.HackathonServiceUpdateResponse{}
	if err := into(res, hackathonMsg(updated, 0)); err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// listOf is the items of a list the request names, empty when it names an empty
// one and nil when it names none: the difference between setting a list to
// nothing and leaving it alone.
func listOf(l *queryv1.HackathonServiceTextList) []string {
	if l == nil {
		return nil
	}
	return append([]string{}, l.Items...)
}

// Delete removes an edition and, by cascade, everything that hangs off it.
func (s *Service) Delete(ctx context.Context, req *connect.Request[queryv1.HackathonServiceDeleteRequest]) (*connect.Response[queryv1.HackathonServiceDeleteResponse], error) {
	in := req.Msg
	existing, err := s.q.GetHackathon(ctx, in.HackathonId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Hackathon not found")
	}
	if err != nil {
		return nil, err
	}
	// Eleven tables cascade off this row. A click-through confirm is one stray
	// Enter key; the name has to be typed and has to match.
	if jstext.Trim(in.ConfirmName) != jstext.Trim(existing.Name) {
		return nil, rpc.BadRequest(fmt.Sprintf("Type the hackathon's exact name to confirm. Expected \"%s\".", existing.Name))
	}
	// Every child table cascades off this row, so reporting success for an id that
	// matched nothing hides a delete that never happened.
	// Everyone linked who held a role for it is marked pending in the delete's
	// own transaction, so Discord loses the roles even if this request cannot reach it.
	var n int64
	var owed []string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if owed, err = discord.MarkEditionRolesPending(ctx, tx, in.HackathonId); err != nil {
			return err
		}
		n, err = dbq.New(tx).DeleteHackathon(ctx, in.HackathonId)
		return err
	})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, rpc.NotFound("Hackathon not found")
	}
	s.audit.Record(ctx, audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: "hackathon.delete", ResourceID: in.HackathonId,
		Severity: dbq.SecuritySeverityCritical,
		// The name is recorded because the row it came from no longer exists.
		Metadata: map[string]any{"name": existing.Name},
	})
	s.d.SyncRolesFor(ctx, owed, 0)
	c := rpc.CacheFrom(ctx)
	c.Delete("hackathon:" + in.HackathonId)
	c.DeletePattern("hackathons:*")
	return connect.NewResponse(&queryv1.HackathonServiceDeleteResponse{Success: true}), nil
}
