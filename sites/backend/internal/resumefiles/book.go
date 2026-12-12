package resumefiles

import (
	"archive/zip"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/ratelimit"
)

// prefetch reads run ahead of the writer so the ZIP is not waiting on one round
// trip at a time; the archive is fed serially. Peak held bytes is roughly
// prefetch x the 2MB per-file cap.
const prefetch = 8

// maxBookIDs is the cap on a hand-picked set; a longer list would blow past URL
// limits anyway.
const maxBookIDs = 200

// bookFilters reads the filters of the book from the query string, as the staff
// table does.
func bookFilters(q url.Values) dbq.ResumeBookParams {
	p := dbq.ResumeBookParams{MembersOnly: q.Get("scope") != "all", Now: jstime.Millis(time.Now())}
	// A pasted % or _ is not a wildcard, and is not a search for those characters
	// either: it is dropped, and runs of white space become one space.
	search := q.Get("search")
	if r := []rune(search); len(r) > 200 {
		search = string(r[:200])
	}
	if needle := strings.Join(jstext.Fields(strings.NewReplacer("%", "", "_", "", `\`, "").Replace(search)), " "); needle != "" {
		like := "%" + needle + "%"
		p.Pattern = &like
	}
	if year, err := strconv.ParseInt(q.Get("gradYear"), 10, 32); err == nil && year > 0 {
		y := int32(year)
		p.GradYear = &y
	}
	seen := map[string]bool{}
	for id := range strings.SplitSeq(q.Get("ids"), ",") {
		if id = jstext.Trim(id); id != "" && !seen[id] && len(p.UserIds) < maxBookIDs {
			seen[id] = true
			p.UserIds = append(p.UserIds, id)
		}
	}
	return p
}

type bookRead struct {
	pdf []byte
	err error
}

// Book streams every matching resume as one ZIP, staff only. Not a merged PDF:
// 5000 resumes is ~7500 pages and 1.5 GB, which does not fit in a container and
// nobody opens. A ZIP streams out at whatever rate the client reads.
func (f *Files) Book(w http.ResponseWriter, r *http.Request) {
	userID, staff, ok := f.caller(w, r)
	if !ok {
		return
	}
	if !staff {
		refuse(w, http.StatusNotFound, "Not found")
		return
	}
	if f.Store == nil {
		refuse(w, http.StatusServiceUnavailable, "Resume storage is not configured.")
		return
	}
	// The most expensive endpoint here: thousands of reads, gigabytes of egress.
	if !f.allow(w, r, "resume-book-"+userID, ratelimit.TenPerHour, "Too many downloads. Try again in %d seconds.") {
		return
	}
	rows, err := f.Q.ResumeBook(r.Context(), bookFilters(r.URL.Query()))
	if err != nil {
		slog.Error("resume book list failed", "err", err)
		refuse(w, http.StatusBadGateway, "Resume storage is unavailable right now.")
		return
	}
	if len(rows) == 0 {
		refuse(w, http.StatusBadRequest, "Nothing matches that selection.")
		return
	}

	now := time.Now()
	taken := map[string]bool{}
	names := make([]string, len(rows))
	index := []string{"name,email,school,major,graduation_year,membership,file"}
	for i, row := range rows {
		display := displayName(row.FirstName, row.LastName, row.Name, row.Email)
		names[i] = uniqueZipName(taken, display)
		membership := "non-member"
		if row.IsMemberActive != nil && *row.IsMemberActive && row.MembershipEndDate != nil && jstime.Millis(*row.MembershipEndDate).After(jstime.Millis(now)) {
			membership = "member"
		}
		year := ""
		if row.GraduationYear != nil {
			year = fmt.Sprint(*row.GraduationYear)
		}
		index = append(index, strings.Join([]string{
			csvCell(display), csvCell(row.Email), csvCell(deref(row.School)), csvCell(deref(row.Major)),
			csvCell(year), membership, csvCell(names[i]),
		}, ","))
	}

	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="resume-book-%s.zip"`, now.UTC().Format("2006-01-02")))
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)

	// Reads start in order and finish in any order; their results are consumed in
	// order, and at most prefetch are outstanding. Returning cancels what is left,
	// which is what a reader who hung up costs.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	pending := make(chan chan bookRead, prefetch)
	go func() {
		defer close(pending)
		for _, row := range rows {
			done := make(chan bookRead, 1)
			go func() {
				pdf, err := f.Store.Get(ctx, row.StorageKey)
				done <- bookRead{pdf, err}
			}()
			select {
			case pending <- done:
			case <-ctx.Done():
				return
			}
		}
	}()

	archive := zip.NewWriter(w)
	var skipped []string
	err = putEntry(archive, "index.csv", []byte(strings.Join(index, "\r\n")))
	for i := 0; err == nil && i < len(rows); i++ {
		var read bookRead
		select {
		case done, open := <-pending:
			if !open {
				return
			}
			read = <-done
		case <-ctx.Done():
			return
		}
		if read.err != nil {
			// One unreadable object drops itself, not the book.
			skipped = append(skipped, displayName(rows[i].FirstName, rows[i].LastName, rows[i].Name, rows[i].Email))
			continue
		}
		err = putEntry(archive, names[i], read.pdf)
	}
	if err == nil && len(skipped) > 0 {
		err = putEntry(archive, "skipped.txt", []byte("These resumes could not be read from storage:\r\n"+strings.Join(skipped, "\r\n")+"\r\n"))
	}
	if err == nil {
		err = archive.Close()
	}
	if err != nil {
		// The client sees a truncated ZIP; once the response starts, the log is the
		// only place this is legible.
		slog.Error("resume book failed", "err", err)
	}
}

// putEntry adds one entry, stored not deflated: PDFs are already compressed.
func putEntry(archive *zip.Writer, name string, data []byte) error {
	entry, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: time.Now()})
	if err != nil {
		return err
	}
	_, err = entry.Write(data)
	return err
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
