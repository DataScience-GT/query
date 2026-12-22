package bootcamp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/ratelimit"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// maxZipBytes is a 20MB policy cap. It leaves headroom below Cloud Run's 32MiB
// HTTP/1 request ceiling and bounds per-request memory and storage use under high
// concurrency.
const maxZipBytes = 20 * 1024 * 1024

// zipMagic begins a ZIP's local-file header. The extension is not evidence; the
// first four bytes are.
var zipMagic = []byte{0x50, 0x4b, 0x03, 0x04}

var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Files serves the workshop ZIPs: bytes stream to and from the bucket, outside the
// Connect services, so they are never base64 encoded.
type Files struct {
	Q *dbq.Queries
	// Auth finds who a session names and whether they are staff.
	Auth *auth.Store
	// Store is the bucket. Nil means none is configured, which every route says.
	Store Store
	// Limit holds the per-user limits across instances.
	Limit *ratelimit.Shared
	// Now is the clock that opens spring's weeks. A test sets it; nil is time.Now.
	Now func() time.Time
}

// fileLimit bounds every file method per signed-in user, not per shared address.
var fileLimit = ratelimit.Limit{Max: 30, Refill: 30.0 / 3600}

// reply writes body as JSON.
func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func refuse(w http.ResponseWriter, status int, message string) {
	reply(w, status, map[string]string{"error": message})
}

// caller is who the session of r names, and whether they are staff. A request with
// no session, or a session that has ended, is nobody.
func (f *Files) caller(r *http.Request) (userID string, staff bool, err error) {
	user, err := f.Auth.Session(r.Context(), r.Header.Get(auth.SessionHeader))
	if err != nil || user == nil {
		return "", false, err
	}
	staff, err = f.Auth.Staff(r.Context(), user.ID)
	return user.ID, staff, err
}

// staffCaller answers the status every route starts with, and reports whether the
// request may go on: signed in and, for a write, staff.
func (f *Files) staffCaller(w http.ResponseWriter, r *http.Request) (userID string, ok bool) {
	userID, staff, err := f.caller(r)
	switch {
	case err != nil:
		slog.Error("bootcamp file caller", "err", err)
		refuse(w, http.StatusBadGateway, "Bootcamp storage is unavailable right now.")
	case userID == "":
		refuse(w, http.StatusUnauthorized, "Not signed in")
	case !staff:
		refuse(w, http.StatusForbidden, "Admin access required")
	default:
		return userID, true
	}
	return "", false
}

func isKind(kind string) bool { return kind == "materials" || kind == "solution" }

// storageKey is keyed by the immutable workshop id, never (term, week): a week can
// be edited, and a deterministic week key lets one row's upload overwrite another's.
// The id is lowercased: Postgres reads a UUID in any case, so a request's casing
// must not pick which object a write, a read or a delete reaches.
func storageKey(workshopID, kind string) string {
	return "bootcamp/" + strings.ToLower(workshopID) + "/" + kind + ".zip"
}

// zipError is a body that is not an acceptable ZIP. These are client errors;
// storage failures stay 502s.
type zipError struct {
	status  int
	message string
}

func (e *zipError) Error() string { return e.message }

// zipBody validates a ZIP as it streams to storage: the cap is counted from the
// bytes that arrive, never from a header, and the first four must be the ZIP
// signature. A rejected body is refused before storage sees more than the chunk
// that broke the rule, and storage discards what it had.
type zipBody struct {
	r    io.Reader
	size int64
	head []byte
}

func (z *zipBody) Read(p []byte) (int, error) {
	n, err := z.r.Read(p)
	z.size += int64(n)
	if z.size > maxZipBytes {
		return 0, &zipError{http.StatusRequestEntityTooLarge, "Workshop ZIP must be 20MB or smaller."}
	}
	if len(z.head) < len(zipMagic) {
		z.head = append(z.head, p[:min(n, len(zipMagic)-len(z.head))]...)
		if len(z.head) == len(zipMagic) && string(z.head) != string(zipMagic) {
			return 0, &zipError{http.StatusBadRequest, "That file is not a ZIP."}
		}
	}
	if err == io.EOF {
		switch {
		case z.size == 0:
			return n, &zipError{http.StatusBadRequest, "No file received."}
		case len(z.head) < len(zipMagic):
			return n, &zipError{http.StatusBadRequest, "That file is not a ZIP."}
		}
	}
	return n, err
}

// decodeStoredFileName is decodeURIComponent, which leaves a name it cannot
// decode as it is.
func decodeStoredFileName(name string) string {
	decoded, err := url.PathUnescape(name)
	if err != nil || !utf8.ValidString(decoded) {
		return name
	}
	return decoded
}

// firstLine is s up to its first CR or LF.
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.NewReplacer("\r", "\n").Replace(s), "\n")
	return line
}

// uploadedFileName is the original label the browser sent in a header. CR and LF
// are dropped before storage so attacker-controlled text can never become a
// response header, and again after decoding, because %0d%0a is just as dangerous
// once it becomes stored text. At most 255 UTF-16 units, as JavaScript counted.
func uploadedFileName(header string) string {
	if header == "" {
		return "workshop.zip"
	}
	name := jstext.Trim(firstLine(decodeStoredFileName(firstLine(header))))
	if units := utf16.Encode([]rune(name)); len(units) > 255 {
		name = string(utf16.Decode(units[:255]))
		// A cut through a surrogate pair leaves half of it, which is no text.
		name = strings.TrimSuffix(name, "�")
	}
	if name == "" {
		return "workshop.zip"
	}
	return name
}

// downloadName is a server-derived ASCII name, never the uploaded client label.
func downloadName(week int32, kind string) string {
	return fmt.Sprintf("bootcamp-week-%d-%s.zip", week, kind)
}

// canDownload says whether a caller may read a workshop's file at now. Staff can
// inspect drafts and archives. Members only receive a published file, from the
// cohort they are in (the workshop's own term, not the current one, so fall
// material stays reachable in January) or, for a spring cohort, from the fall
// before once the week has opened. Callers see only a 404.
func canDownload(staff bool, memberTerm *string, w dbq.BootcampWorkshop, hasMetadata bool, now time.Time) bool {
	if !hasMetadata {
		return false
	}
	if staff {
		return true
	}
	if memberTerm == nil || !w.IsPublished {
		return false
	}
	if *memberTerm == w.Term {
		return true
	}
	return membership.MaterialTerm(*memberTerm) == w.Term && !now.Before(membership.WeekOpens(*memberTerm, w.Week))
}

// storageUnavailable is the 503 of a server with no bucket. Staff get the cause;
// members only learn that files are unavailable.
func storageUnavailable(w http.ResponseWriter, staff bool) {
	message := "Files are unavailable right now. Try again later."
	if staff {
		message = "Bootcamp storage is not configured. Tell an officer."
	}
	refuse(w, http.StatusServiceUnavailable, message)
}

// allow spends one token of the caller's file limit, and answers 429 when there
// is none. tooMany is the message; %d is the seconds to wait.
func (f *Files) allow(w http.ResponseWriter, r *http.Request, id string, limit ratelimit.Limit, tooMany string) bool {
	res := f.Limit.Consume(r.Context(), id, limit, 1)
	if !res.Allowed {
		refuse(w, http.StatusTooManyRequests, strings.ReplaceAll(tooMany, "%d", fmt.Sprint(res.RetryAfter)))
	}
	return res.Allowed
}

// Upload stores the request body as one of a workshop's ZIPs. The Next server has
// already checked the request came from the site's own pages.
func (f *Files) Upload(w http.ResponseWriter, r *http.Request, workshopID, kind string) {
	userID, ok := f.staffCaller(w, r)
	if !ok {
		return
	}
	if !isKind(kind) || !uuidPattern.MatchString(workshopID) {
		refuse(w, http.StatusNotFound, "Not found")
		return
	}
	if f.Store == nil {
		storageUnavailable(w, true)
		return
	}
	if !f.allow(w, r, "bootcamp-file-"+userID, fileLimit, "Too many file requests. Try again in %d seconds.") {
		return
	}

	// A declared length is checked before reading a byte, but only the bytes that
	// arrive decide.
	switch declared := r.ContentLength; {
	case declared == 0:
		refuse(w, http.StatusBadRequest, "No file received.")
		return
	case declared > maxZipBytes:
		refuse(w, http.StatusRequestEntityTooLarge, "Workshop ZIP must be 20MB or smaller.")
		return
	}
	if _, err := f.Q.WorkshopByID(r.Context(), workshopID); errors.Is(err, pgx.ErrNoRows) {
		refuse(w, http.StatusNotFound, "Not found")
		return
	} else if err != nil {
		slog.Error("bootcamp upload lookup failed", "err", err)
		refuse(w, http.StatusBadGateway, "Bootcamp storage is unavailable right now.")
		return
	}

	key := storageKey(workshopID, kind)
	body := &zipBody{r: r.Body}
	if err := f.Store.Put(r.Context(), key, body); err != nil {
		if bad, ok := errors.AsType[*zipError](err); ok {
			refuse(w, bad.status, bad.message)
			return
		}
		slog.Error("bootcamp upload failed", "err", err)
		refuse(w, http.StatusBadGateway, "Bootcamp storage is unavailable right now.")
		return
	}

	name := uploadedFileName(r.Header.Get("x-bootcamp-filename"))
	size := int32(body.size) //nolint:gosec // At most maxZipBytes, which fits.
	_, err := f.Q.SetWorkshopFile(r.Context(), dbq.SetWorkshopFileParams{
		ID: workshopID, Kind: kind, Key: &key, FileName: &name, SizeBytes: &size, Now: rpc.Now(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// The workshop went away while the file streamed.
		_ = f.Store.Delete(context.WithoutCancel(r.Context()), key)
		refuse(w, http.StatusNotFound, "Not found")
		return
	}
	if err != nil {
		slog.Error("bootcamp upload metadata failed", "err", err)
		refuse(w, http.StatusBadGateway, "Bootcamp storage is unavailable right now.")
		return
	}
	reply(w, http.StatusOK, map[string]any{"fileName": name, "sizeBytes": size})
}

// Clear removes one of a workshop's ZIPs. The metadata goes first, so a failed
// object delete leaves an inert orphan, never a row that offers a file the caller
// explicitly removed.
func (f *Files) Clear(w http.ResponseWriter, r *http.Request, workshopID, kind string) {
	userID, ok := f.staffCaller(w, r)
	if !ok {
		return
	}
	if !isKind(kind) || !uuidPattern.MatchString(workshopID) {
		refuse(w, http.StatusNotFound, "Not found")
		return
	}
	if f.Store == nil {
		storageUnavailable(w, true)
		return
	}
	if !f.allow(w, r, "bootcamp-file-"+userID, fileLimit, "Too many file requests.") {
		return
	}
	_, err := f.Q.SetWorkshopFile(r.Context(), dbq.SetWorkshopFileParams{ID: workshopID, Kind: kind, Now: rpc.Now()})
	if errors.Is(err, pgx.ErrNoRows) {
		refuse(w, http.StatusNotFound, "Not found")
		return
	}
	if err == nil {
		err = f.Store.Delete(r.Context(), storageKey(workshopID, kind))
	}
	if err != nil {
		slog.Error("bootcamp file clear failed", "err", err)
		refuse(w, http.StatusBadGateway, "The file was cleared, but storage cleanup failed.")
		return
	}
	reply(w, http.StatusOK, map[string]bool{"removed": true})
}

// Download streams one of a workshop's ZIPs to staff, or to a member of its cohort
// once it is published.
func (f *Files) Download(w http.ResponseWriter, r *http.Request, workshopID, kind string) {
	userID, staff, err := f.caller(r)
	if err != nil {
		slog.Error("bootcamp file caller", "err", err)
		refuse(w, http.StatusBadGateway, "Bootcamp storage is unavailable right now.")
		return
	}
	if userID == "" {
		refuse(w, http.StatusUnauthorized, "Not signed in")
		return
	}
	if !isKind(kind) || !uuidPattern.MatchString(workshopID) {
		refuse(w, http.StatusNotFound, "Not found")
		return
	}
	if f.Store == nil {
		storageUnavailable(w, staff)
		return
	}
	if !f.allow(w, r, "bootcamp-file-"+userID, fileLimit, "Too many file requests.") {
		return
	}

	workshop, err := f.Q.WorkshopByID(r.Context(), workshopID)
	if errors.Is(err, pgx.ErrNoRows) {
		refuse(w, http.StatusNotFound, "Not found")
		return
	}
	var memberTerm *string
	if err == nil && !staff {
		memberTerm, err = f.Q.MemberBootcampTerm(r.Context(), userID)
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil
		}
	}
	if err != nil {
		slog.Error("bootcamp download lookup failed", "err", err)
		refuse(w, http.StatusBadGateway, "Bootcamp storage is unavailable right now.")
		return
	}
	key := workshop.MaterialsKey
	if kind == "solution" {
		key = workshop.SolutionKey
	}
	now := time.Now
	if f.Now != nil {
		now = f.Now
	}
	// Staff may inspect every term and draft. Members get a deliberately opaque 404
	// unless their cohort, publication, opening and metadata all agree.
	if key == nil || !canDownload(staff, memberTerm, workshop, true, now()) {
		refuse(w, http.StatusNotFound, "Not found")
		return
	}

	object, err := f.Store.Get(r.Context(), *key)
	if err != nil {
		f.unreadable(w, err)
		return
	}
	defer func() { _ = object.Close() }()
	// Read one byte before committing headers, so a missing object is a clean 404
	// and a storage outage is a 502 rather than a corrupt successful ZIP.
	body := bufio.NewReader(object)
	if _, err := body.Peek(1); err != nil {
		if errors.Is(err, io.EOF) {
			err = ErrNotFound
		}
		f.unreadable(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, downloadName(workshop.Week, kind)))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, body)
}

func (f *Files) unreadable(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrNotFound) {
		refuse(w, http.StatusNotFound, "Not found")
		return
	}
	slog.Error("bootcamp read failed", "err", err)
	refuse(w, http.StatusBadGateway, "Bootcamp storage is unavailable right now.")
}

// DeleteWorkshop removes a workshop and both its objects. The row goes first: a
// cleanup outage may leave cheap private objects, but never a live record serving
// files an officer asked to erase.
func (f *Files) DeleteWorkshop(w http.ResponseWriter, r *http.Request, workshopID string) {
	userID, ok := f.staffCaller(w, r)
	if !ok {
		return
	}
	// A non-uuid id makes Postgres throw; answer 400 instead of a 500.
	if !uuidPattern.MatchString(workshopID) {
		refuse(w, http.StatusBadRequest, "Invalid workshop id")
		return
	}
	if f.Store == nil {
		storageUnavailable(w, true)
		return
	}
	if !f.allow(w, r, "bootcamp-delete-"+userID, ratelimit.TenPerHour, "Too many deletes.") {
		return
	}
	if _, err := f.Q.DeleteWorkshop(r.Context(), workshopID); errors.Is(err, pgx.ErrNoRows) {
		refuse(w, http.StatusNotFound, "Not found")
		return
	} else if err != nil {
		slog.Error("bootcamp workshop delete failed", "err", err)
		refuse(w, http.StatusBadGateway, "Bootcamp storage is unavailable right now.")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	err := errors.Join(f.Store.Delete(ctx, storageKey(workshopID, "materials")), f.Store.Delete(ctx, storageKey(workshopID, "solution")))
	if err != nil {
		slog.Error("bootcamp workshop object cleanup failed", "err", err)
		refuse(w, http.StatusBadGateway, "The workshop was deleted, but storage cleanup failed.")
		return
	}
	reply(w, http.StatusOK, map[string]bool{"removed": true})
}
