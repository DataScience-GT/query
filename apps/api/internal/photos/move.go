package photos

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
)

// Tally is what a run of Move did. It holds counts only, so it is safe to print.
type Tally struct {
	Moved int
	// Changed counts photos replaced while their old one was being uploaded.
	Changed int
	// Unreadable counts values that are not a picture Serve could hand out. They
	// stay as they are.
	Unreadable int
	// TooLarge counts photos bigger than Get will read. They are skipped, since a
	// link to one would not load.
	TooLarge int
}

// Move uploads the photos still held in user.image as data URIs and puts links
// in their place, reading batch rows at a time. A row is only changed while it
// still holds what was uploaded, and a moved row no longer matches, so running it
// again only picks up what is left.
func Move(ctx context.Context, q *dbq.Queries, store Store, batch int32) (Tally, error) {
	var tally Tally
	after := ""
	for {
		rows, err := q.PhotoInlineBatch(ctx, dbq.PhotoInlineBatchParams{After: after, Batch: batch})
		if err != nil || len(rows) == 0 {
			return tally, err
		}
		for _, row := range rows {
			after = row.ID
			_, payload, _ := strings.Cut(*row.Image, ";base64,")
			data, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(payload, "="))
			if err != nil {
				tally.Unreadable++
				continue
			}
			if len(data) > maxStoredBytes {
				tally.TooLarge++
				continue
			}
			link, err := Save(ctx, store, row.ID, data)
			if errors.Is(err, ErrNotImage) {
				tally.Unreadable++
				continue
			}
			if err != nil {
				return tally, err
			}
			changed, err := q.PhotoMove(ctx, dbq.PhotoMoveParams{ID: row.ID, Inline: row.Image, Link: &link})
			if err != nil {
				return tally, err
			}
			if changed == 0 {
				// No row took the link, so nothing will ever point at the new object.
				Release(ctx, store, row.ID, &link, "")
				tally.Changed++
				continue
			}
			tally.Moved++
		}
	}
}
