// Package resumefiles serves the resume PDFs: upload, download, removal and the
// resume book ZIP. The bytes move here, outside the Connect services, so they are
// never base64 encoded; the metadata is read through query.v1.ResumeService.
package resumefiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/ratelimit"
)

// Files serves the resume routes. The Next server has already checked that a
// browser write came from the site's own pages.
type Files struct {
	Q *dbq.Queries
	// Auth finds who a session names and whether they are staff.
	Auth *auth.Store
	// Store is the bucket. Nil means none is configured.
	Store Store
	// Limit holds the per-user limits across instances.
	Limit *ratelimit.Shared
	// Cache holds the resume metadata the RPC service reads; an upload or removal forgets it.
	Cache *cache.Cache
}

var uploadLimit = ratelimit.Limit{Max: 6, Refill: 6.0 / 3600}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func refuse(w http.ResponseWriter, status int, message string) {
	reply(w, status, map[string]string{"error": message})
}

// caller is who the session of r names, and whether they are staff. A request with
// no session, or a session that has ended, is nobody. When ok is false it has
// already answered.
func (f *Files) caller(w http.ResponseWriter, r *http.Request) (userID string, staff, ok bool) {
	user, err := f.Auth.Session(r.Context(), r.Header.Get(auth.SessionHeader))
	if err == nil && user != nil {
		staff, err = f.Auth.Staff(r.Context(), user.ID)
	}
	switch {
	case err != nil:
		slog.Error("resume caller", "err", err)
		refuse(w, http.StatusBadGateway, "Resume storage is unavailable right now.")
		return "", false, false
	case user == nil:
		refuse(w, http.StatusUnauthorized, "Not signed in")
		return "", false, false
	}
	return user.ID, staff, true
}

// allow spends one token of a limit, and answers 429 when there is none.
// tooMany is the message; %d is the seconds to wait.
func (f *Files) allow(w http.ResponseWriter, r *http.Request, id string, limit ratelimit.Limit, tooMany string) bool {
	res := f.Limit.Consume(r.Context(), id, limit, 1)
	if !res.Allowed {
		refuse(w, http.StatusTooManyRequests, strings.ReplaceAll(tooMany, "%d", fmt.Sprint(res.RetryAfter)))
	}
	return res.Allowed
}

func (f *Files) forget() { f.Cache.DeletePattern("resume:*") }

// Upload stores the caller's own resume, replacing the one on file.
func (f *Files) Upload(w http.ResponseWriter, r *http.Request) {
	userID, _, ok := f.caller(w, r)
	if !ok {
		return
	}
	if f.Store == nil {
		refuse(w, http.StatusServiceUnavailable, "Resume uploads are unavailable right now. Try again later.")
		return
	}
	// A claim, so it only saves reading an oversized body; required, so a missing
	// length cannot turn into an unbounded read.
	switch declared := r.ContentLength; {
	case declared < 1:
		refuse(w, http.StatusBadRequest, "No file received.")
		return
	case declared > MaxResumeBytes:
		refuse(w, http.StatusRequestEntityTooLarge, "Resume must be 2MB or smaller.")
		return
	}
	// After the length checks, so a request refused for its size spends no token.
	if !f.allow(w, r, "resume-upload-"+userID, uploadLimit, "Too many uploads. Try again in %d seconds.") {
		return
	}
	pdf, err := io.ReadAll(io.LimitReader(r.Body, MaxResumeBytes+1))
	switch {
	case err != nil || len(pdf) == 0:
		refuse(w, http.StatusBadRequest, "No file received.")
		return
	case len(pdf) > MaxResumeBytes:
		refuse(w, http.StatusRequestEntityTooLarge, "Resume must be 2MB or smaller.")
		return
	case !looksLikePdf(pdf):
		refuse(w, http.StatusBadRequest, "That file is not a PDF.")
		return
	case !readable(r.Context(), pdf):
		refuse(w, http.StatusBadRequest, "That PDF could not be read. Try exporting it again, or print it to a new PDF.")
		return
	}

	// Object first. A write that fails leaves the old row pointing at the old
	// object, which is a stale resume; a row pointing at nothing is a 404 on a
	// resume the member believes they uploaded.
	key := storageKey(userID)
	if err := f.Store.Put(r.Context(), key, pdf); err != nil {
		slog.Error("resume upload failed", "err", err)
		refuse(w, http.StatusBadGateway, "Resume uploads are unavailable right now. Try again later.")
		return
	}
	name := uploadedFileName(r.Header.Get("x-resume-filename"))
	size := int32(len(pdf)) //nolint:gosec // At most MaxResumeBytes, which fits.
	if err := f.Q.ResumeUpsert(r.Context(), dbq.ResumeUpsertParams{
		UserID: userID, StorageKey: key, FileName: name, SizeBytes: size, Now: jstime.Millis(time.Now()),
	}); err != nil {
		slog.Error("resume upload metadata failed", "err", err)
		refuse(w, http.StatusBadGateway, "Resume uploads are unavailable right now. Try again later.")
		return
	}
	f.forget()
	reply(w, http.StatusOK, map[string]any{"fileName": name, "sizeBytes": size, "originalBytes": size})
}

// Delete removes the caller's own resume. Row first, object after: an orphaned
// object costs pennies, an orphaned row serves a resume the member asked to remove.
func (f *Files) Delete(w http.ResponseWriter, r *http.Request) {
	userID, _, ok := f.caller(w, r)
	if !ok {
		return
	}
	key, err := f.Q.ResumeDelete(r.Context(), userID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	} else if err == nil && f.Store != nil {
		if derr := f.Store.Delete(r.Context(), key); derr != nil {
			slog.Error("resume object delete failed", "err", derr)
		}
	}
	if err != nil {
		slog.Error("resume delete failed", "err", err)
		refuse(w, http.StatusBadGateway, "Resume storage is unavailable right now.")
		return
	}
	f.forget()
	reply(w, http.StatusOK, map[string]bool{"removed": true})
}

// Download streams one stored PDF: yours, or anyone's if you are staff. "me" is
// the caller's own id, which keeps it out of the settings markup. Proxied, not
// redirected: a signed URL to storage.googleapis.com would leave the origin.
func (f *Files) Download(w http.ResponseWriter, r *http.Request, requested string) {
	userID, staff, ok := f.caller(w, r)
	if !ok {
		return
	}
	if requested == "me" {
		requested = userID
	}
	if requested != userID && !staff {
		refuse(w, http.StatusNotFound, "Not found")
		return
	}
	row, err := f.Q.ResumeFile(r.Context(), requested)
	if errors.Is(err, pgx.ErrNoRows) {
		refuse(w, http.StatusNotFound, "Not found")
		return
	}
	var pdf []byte
	if err == nil {
		if f.Store == nil {
			err = errors.New("no resume bucket")
		} else {
			pdf, err = f.Store.Get(r.Context(), row.StorageKey)
		}
	}
	if errors.Is(err, ErrNotFound) {
		// A row whose object is gone really is missing.
		refuse(w, http.StatusNotFound, "Not found")
		return
	}
	if err != nil {
		slog.Error("resume read failed", "err", err)
		refuse(w, http.StatusBadGateway, "Resume storage is unavailable right now.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/pdf")
	h.Set("Content-Length", fmt.Sprint(len(pdf)))
	h.Set("Content-Disposition", contentDisposition(displayName(row.FirstName, row.LastName, row.Name, "resume")))
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(pdf)
}

// displayName is the first and last name when there are both, else the account's
// name, else fallback.
func displayName(first, last, name *string, fallback string) string {
	switch {
	case first != nil && last != nil && *first != "" && *last != "":
		return *first + " " + *last
	case name != nil:
		return *name
	}
	return fallback
}
