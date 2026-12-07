package points

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
)

// ReadBalance is one participant's balance. Inside a purchase, pass that
// transaction. A participant who does not exist has nothing.
func ReadBalance(ctx context.Context, d dbq.DBTX, participantID string) (Balance, error) {
	row, err := dbq.New(d).ParticipantTotals(ctx, participantID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Balance{}, err
	}
	return BalanceOf(Totals{Awarded: row.Awarded, Adjusted: row.Adjusted, Spent: row.Spent}), nil
}

// BalancesFor is the balances for many participants of one edition, by participant
// id, in one read rather than three per person. Someone with no rows at all is
// not in the map, and a lookup gives them the zero Balance. With participantIDs
// nil it is everyone in the edition, and with an empty list it is nobody.
func BalancesFor(ctx context.Context, d dbq.DBTX, hackathonID string, participantIDs []string) (map[string]Balance, error) {
	if participantIDs != nil && len(participantIDs) == 0 {
		return map[string]Balance{}, nil
	}
	rows, err := dbq.New(d).EditionTotals(ctx, dbq.EditionTotalsParams{HackathonID: hackathonID, ParticipantIds: participantIDs})
	if err != nil {
		return nil, err
	}
	balances := make(map[string]Balance, len(rows))
	for _, r := range rows {
		balances[r.ParticipantID] = BalanceOf(Totals{Awarded: r.Awarded, Adjusted: r.Adjusted, Spent: r.Spent})
	}
	return balances, nil
}

// RankedLeaderboard is every checked-in participant of the edition, ranked. Names
// come back whole; each caller decides how much of them to show.
func RankedLeaderboard(ctx context.Context, d dbq.DBTX, hackathonID string) ([]Ranked, error) {
	people, err := dbq.New(d).CheckedInParticipants(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	balances, err := BalancesFor(ctx, d, hackathonID, nil)
	if err != nil {
		return nil, err
	}
	rows := make([]Ranked, len(people))
	for i, p := range people {
		rows[i] = Ranked{ID: p.ID, UserID: p.UserID, Email: p.Email, Name: PersonName(p.FirstName, p.LastName, p.AccountName), Balance: balances[p.ID]}
	}
	return RankLeaderboard(rows), nil
}

// Ledger is every row behind one participant's balance, newest first.
type Ledger struct {
	Attendance  []dbq.LedgerAttendanceRow
	Adjustments []dbq.LedgerAdjustmentsRow
	Purchases   []dbq.LedgerPurchasesRow
	Balance     Balance
}

// ReadLedger is the participant's ledger.
func ReadLedger(ctx context.Context, d dbq.DBTX, participantID string) (*Ledger, error) {
	q := dbq.New(d)
	attendance, err := q.LedgerAttendance(ctx, participantID)
	if err != nil {
		return nil, err
	}
	adjustments, err := q.LedgerAdjustments(ctx, participantID)
	if err != nil {
		return nil, err
	}
	purchases, err := q.LedgerPurchases(ctx, &participantID)
	if err != nil {
		return nil, err
	}
	var t Totals
	for _, r := range attendance {
		// A null award predates points and is 0.
		if r.PointsAwarded != nil {
			t.Awarded += *r.PointsAwarded
		}
	}
	for _, r := range adjustments {
		t.Adjusted += r.Delta
	}
	for _, r := range purchases {
		if r.VoidedAt == nil {
			t.Spent += r.Total
		}
	}
	return &Ledger{Attendance: attendance, Adjustments: adjustments, Purchases: purchases, Balance: BalanceOf(t)}, nil
}

// Match is a participant found at a station.
type Match struct{ ID, Name, Email, RegistrationStatus string }

var likeEscaper = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

// LikeEscape is a term escaped for a LIKE pattern, so a literal %, _ or \ searches
// for itself.
func LikeEscape(term string) string { return likeEscaper.Replace(term) }

// SearchParticipants is the accepted participants whose name or email contains
// the query.
func SearchParticipants(ctx context.Context, d dbq.DBTX, hackathonID, query string, limit int32) ([]Match, error) {
	term := jstext.Trim(query)
	if term == "" {
		return nil, nil
	}
	rows, err := dbq.New(d).SearchAcceptedParticipants(ctx, dbq.SearchAcceptedParticipantsParams{
		HackathonID: hackathonID, Pattern: "%" + LikeEscape(term) + "%", RowLimit: limit,
	})
	if err != nil {
		return nil, err
	}
	matches := make([]Match, len(rows))
	for i, r := range rows {
		matches[i] = Match{ID: r.ID, Name: FullName(PersonName(r.FirstName, r.LastName, r.AccountName), r.Email), Email: r.Email, RegistrationStatus: r.RegistrationStatus}
	}
	return matches, nil
}
