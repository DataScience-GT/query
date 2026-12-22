// ports: apps/web/lib/bootcamp-routes.test.ts
// ports: apps/web/lib/bootcamp-file.test.ts
// ports: apps/web/lib/bootcamp-route-rules.test.ts
package bootcamp_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/ratelimit"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/bootcamp"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

// bucket is a Cloud Storage bucket held in memory. An object becomes visible when
// its upload succeeds whole, as in Cloud Storage.
type bucket struct {
	mu      sync.Mutex
	objects map[string][]byte
	// Faults, and a hook that runs once an upload has read its body.
	putErr, deleteErr, getErr, readErr error
	afterRead                          func()
}

func newBucket() *bucket { return &bucket{objects: map[string][]byte{}} }

func (b *bucket) Put(_ context.Context, key string, body io.Reader) error {
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if b.afterRead != nil {
		b.afterRead()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.putErr != nil {
		return b.putErr
	}
	b.objects[key] = data
	return nil
}

type failingReader struct{ err error }

func (f failingReader) Read([]byte) (int, error) { return 0, f.err }

func (b *bucket) Get(_ context.Context, key string) (io.ReadCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.getErr != nil {
		return nil, b.getErr
	}
	data, ok := b.objects[key]
	if !ok {
		return nil, bootcamp.ErrNotFound
	}
	if b.readErr != nil {
		return io.NopCloser(failingReader{b.readErr}), nil
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (b *bucket) Delete(_ context.Context, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.deleteErr != nil {
		return b.deleteErr
	}
	delete(b.objects, key)
	return nil
}

func (b *bucket) has(key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.objects[key]
	return ok
}

// filesRig is the file routes over a fresh database and an in-memory bucket.
type filesRig struct {
	*rig
	files  *bootcamp.Files
	bucket *bucket
}

func newFilesRig(t *testing.T) *filesRig {
	t.Helper()
	pool, _ := testdb.New(t)
	r := &rig{pool: pool}
	b := newBucket()
	f := &filesRig{rig: r, bucket: b, files: &bootcamp.Files{
		Q: dbq.New(pool), Auth: auth.NewStore(pool), Store: b,
		Limit: ratelimit.NewShared(nil, ratelimit.NewBucket(nil)),
	}}
	r.admin(t, "staff", "admin")
	r.admin(t, "volunteer", "volunteer")
	r.member(t, "member", "Mia", "Member", &thisTerm)
	rpctest.User(t, pool, "other")
	for _, u := range []string{"staff", "volunteer", "member", "other"} {
		r.exec(t, `INSERT INTO session ("sessionToken", "userId", expires) VALUES ($1, $2, now() + interval '1 hour')`, "token-"+u, u)
	}
	return f
}

// result is what a route answered.
type result struct {
	status int
	body   string
	header http.Header
}

// send runs the route serve as the user (anonymous when empty) with body.
func (f *filesRig) send(t *testing.T, as string, body io.Reader, headers map[string]string, serve func(http.ResponseWriter, *http.Request)) result {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/files/bootcamp", body)
	if as != "" {
		req.Header.Set(auth.SessionHeader, "token-"+as)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	serve(rec, req)
	return result{rec.Code, rec.Body.String(), rec.Header()}
}

func (f *filesRig) upload(t *testing.T, as, id, kind string, body io.Reader, headers map[string]string) result {
	t.Helper()
	return f.send(t, as, body, headers, func(w http.ResponseWriter, r *http.Request) { f.files.Upload(w, r, id, kind) })
}

func (f *filesRig) clear(t *testing.T, as, id, kind string) result {
	t.Helper()
	return f.send(t, as, nil, nil, func(w http.ResponseWriter, r *http.Request) { f.files.Clear(w, r, id, kind) })
}

func (f *filesRig) download(t *testing.T, as, id, kind string) result {
	t.Helper()
	return f.send(t, as, nil, nil, func(w http.ResponseWriter, r *http.Request) { f.files.Download(w, r, id, kind) })
}

func (f *filesRig) deleteWorkshop(t *testing.T, as, id string) result {
	t.Helper()
	return f.send(t, as, nil, nil, func(w http.ResponseWriter, r *http.Request) { f.files.DeleteWorkshop(w, r, id) })
}

func is(t *testing.T, what string, got result, status int, body string) {
	t.Helper()
	if got.status != status || !strings.Contains(got.body, body) {
		t.Errorf("%s: %d %s, want %d containing %q", what, got.status, strings.TrimSpace(got.body), status, body)
	}
}

const zipHead = "PK\x03\x04"

func key(id, kind string) string { return "bootcamp/" + id + "/" + kind + ".zip" }

func (f *filesRig) stored(t *testing.T, id string) (name *string, size *int32, k *string) {
	t.Helper()
	err := f.pool.QueryRow(t.Context(), `SELECT materials_file_name, materials_size_bytes, materials_key FROM bootcamp_workshop WHERE id = $1`, id).Scan(&name, &size, &k)
	if err != nil {
		t.Fatal(err)
	}
	return name, size, k
}

func TestFilesAreUnavailableWithoutABucket(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	f.files.Store = nil
	id := f.workshop(t, thisTerm, 1, "Python", true)
	const staff = "Bootcamp storage is not configured. Tell an officer."

	is(t, "upload", f.upload(t, "staff", id, "materials", strings.NewReader(zipHead), nil), 503, staff)
	is(t, "clear", f.clear(t, "staff", id, "materials"), 503, staff)
	is(t, "staff download", f.download(t, "staff", id, "materials"), 503, staff)
	is(t, "workshop delete", f.deleteWorkshop(t, "staff", id), 503, staff)
	// Staff get the cause; members only learn that files are unavailable.
	is(t, "member download", f.download(t, "member", id, "materials"), 503, "Files are unavailable right now. Try again later.")
}

func TestUploadClearAndWorkshopDeletionAreRefusedToAnyoneButFullStaff(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	id := f.workshop(t, thisTerm, 1, "Python", true)

	for _, as := range []string{"volunteer", "member", "other"} {
		is(t, as+" upload", f.upload(t, as, id, "materials", strings.NewReader(zipHead), nil), 403, "Admin access required")
		is(t, as+" clear", f.clear(t, as, id, "materials"), 403, "Admin access required")
		is(t, as+" workshop delete", f.deleteWorkshop(t, as, id), 403, "Admin access required")
	}
	is(t, "anonymous upload", f.upload(t, "", id, "materials", strings.NewReader(zipHead), nil), 401, "Not signed in")
	is(t, "anonymous download", f.download(t, "", id, "materials"), 401, "Not signed in")
	is(t, "anonymous delete", f.deleteWorkshop(t, "", id), 401, "Not signed in")
	var n int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM bootcamp_workshop`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d workshops left, %v", n, err)
	}
}

func TestAnExpiredSessionIsNobody(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	f.exec(t, `INSERT INTO session ("sessionToken", "userId", expires) VALUES ('token-old', 'staff', now() - interval '1 hour')`)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	req.Header.Set(auth.SessionHeader, "token-old")
	rec := httptest.NewRecorder()
	f.files.Download(rec, req, "00000000-0000-4000-8000-000000000001", "materials")
	if rec.Code != 401 {
		t.Errorf("status %d, want 401", rec.Code)
	}
}

func TestADraftIsHiddenFromAMemberAndServedToStaff(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	id := f.workshop(t, thisTerm, 1, "Python", false)
	f.exec(t, `UPDATE bootcamp_workshop SET materials_key = $2 WHERE id = $1`, id, key(id, "materials"))
	f.bucket.objects[key(id, "materials")] = []byte(zipHead + "contents")

	is(t, "member", f.download(t, "member", id, "materials"), 404, "Not found")
	got := f.download(t, "staff", id, "materials")
	is(t, "staff", got, 200, zipHead+"contents")
	for header, want := range map[string]string{
		"Content-Type":           "application/zip",
		"Content-Disposition":    `attachment; filename="bootcamp-week-1-materials.zip"`,
		"Cache-Control":          "private, no-store",
		"X-Content-Type-Options": "nosniff",
	} {
		if got.header.Get(header) != want {
			t.Errorf("%s = %q, want %q", header, got.header.Get(header), want)
		}
	}
	// Published, it reaches the member.
	f.exec(t, `UPDATE bootcamp_workshop SET is_published = true WHERE id = $1`, id)
	is(t, "published", f.download(t, "member", id, "materials"), 200, zipHead+"contents")
	// A visitor who is no member, and a volunteer, are no cohort.
	is(t, "other", f.download(t, "other", id, "materials"), 404, "Not found")
	is(t, "volunteer", f.download(t, "volunteer", id, "materials"), 404, "Not found")
}

func TestAMemberDoesNotGetAnotherCohortsFileOrOneWithNoMetadata(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	id := f.workshop(t, "2026-spring", 1, "Python", true)
	other := f.workshop(t, thisTerm, 1, "Python", true)
	f.exec(t, `UPDATE bootcamp_workshop SET materials_key = $2 WHERE id = $1`, id, key(id, "materials"))
	f.bucket.objects[key(id, "materials")] = []byte(zipHead)

	is(t, "wrong term", f.download(t, "member", id, "materials"), 404, "Not found")
	is(t, "no metadata", f.download(t, "member", other, "materials"), 404, "Not found")
	is(t, "no solution", f.download(t, "staff", id, "solution"), 404, "Not found")
	is(t, "staff sees another cohort's", f.download(t, "staff", id, "materials"), 200, zipHead)
}

func TestDownloadTellsAMissingObjectFromAStorageOutage(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	id := f.workshop(t, thisTerm, 1, "Python", true)
	f.exec(t, `UPDATE bootcamp_workshop SET materials_key = $2 WHERE id = $1`, id, key(id, "materials"))

	is(t, "object is gone", f.download(t, "staff", id, "materials"), 404, "Not found")
	f.bucket.objects[key(id, "materials")] = nil
	is(t, "object is empty", f.download(t, "staff", id, "materials"), 404, "Not found")
	f.bucket.objects[key(id, "materials")] = []byte(zipHead)
	f.bucket.getErr = errors.New("offline")
	is(t, "open fails", f.download(t, "staff", id, "materials"), 502, "Bootcamp storage is unavailable right now.")
	f.bucket.getErr, f.bucket.readErr = nil, errors.New("reset")
	is(t, "first read fails", f.download(t, "staff", id, "materials"), 502, "Bootcamp storage is unavailable right now.")
}

func TestUploadStoresTheZipAndRecordsItsMetadata(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	id := f.workshop(t, thisTerm, 1, "Python", false)
	body := zipHead + strings.Repeat("x", 100)

	// The label is decoded, and CR and LF never reach what is stored.
	got := f.upload(t, "staff", id, "materials", strings.NewReader(body), map[string]string{"x-bootcamp-filename": "week%201.zip%0d%0aX-Evil:yes"})
	is(t, "upload", got, 200, `"fileName":"week 1.zip"`)
	if !strings.Contains(got.body, `"sizeBytes":104`) || got.header.Get("Content-Type") != "application/json" {
		t.Errorf("body %s, type %q", got.body, got.header.Get("Content-Type"))
	}
	name, size, k := f.stored(t, id)
	if name == nil || *name != "week 1.zip" || size == nil || *size != 104 || k == nil || *k != key(id, "materials") {
		t.Errorf("stored %v %v %v", name, size, k)
	}
	if string(f.bucket.objects[key(id, "materials")]) != body {
		t.Error("the stored object is not the body")
	}
	// The solution is its own key and leaves the materials alone.
	is(t, "solution", f.upload(t, "staff", id, "solution", strings.NewReader(zipHead+"sol"), nil), 200, `"fileName":"workshop.zip"`)
	if name, _, _ := f.stored(t, id); name == nil || *name != "week 1.zip" || !f.bucket.has(key(id, "solution")) {
		t.Errorf("materials after the solution: %v", name)
	}
}

func TestUploadRefusesWhatIsNotAnAcceptableZip(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	id := f.workshop(t, thisTerm, 1, "Python", false)
	f.bucket.objects[key(id, "materials")] = []byte(zipHead + "previous")
	f.exec(t, `UPDATE bootcamp_workshop SET materials_key = $2, materials_file_name = 'previous.zip', materials_size_bytes = 12 WHERE id = $1`, id, key(id, "materials"))

	over := zipHead + strings.Repeat("x", bootcamp.MaxZipBytes-3) // one byte over the cap
	for _, tc := range []struct {
		name   string
		body   io.Reader
		length int64
		status int
		want   string
	}{
		{"a PDF", strings.NewReader("%PDF-1.4 not a zip"), -1, 400, "That file is not a ZIP."},
		{"too short to be one", strings.NewReader("PK"), -1, 400, "That file is not a ZIP."},
		{"empty", strings.NewReader(""), -1, 400, "No file received."},
		{"declared empty", strings.NewReader(""), 0, 400, "No file received."},
		// The cap is counted from the bytes that arrive, not trusted from a header.
		{"over the cap, undeclared", strings.NewReader(over), -1, 413, "Workshop ZIP must be 20MB or smaller."},
		{"over the cap, declared", strings.NewReader(zipHead), bootcamp.MaxZipBytes + 1, 413, "Workshop ZIP must be 20MB or smaller."},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", tc.body)
		req.ContentLength = tc.length
		req.Header.Set(auth.SessionHeader, "token-staff")
		rec := httptest.NewRecorder()
		f.files.Upload(rec, req, id, "materials")
		is(t, tc.name, result{rec.Code, rec.Body.String(), rec.Header()}, tc.status, tc.want)
	}

	// A rejected replacement leaves the previous valid ZIP and its row intact.
	if string(f.bucket.objects[key(id, "materials")]) != zipHead+"previous" {
		t.Error("the previous object was disturbed")
	}
	if name, size, _ := f.stored(t, id); name == nil || *name != "previous.zip" || *size != 12 {
		t.Errorf("stored %v %v", name, size)
	}
	// Exactly the cap is fine.
	exact := zipHead + strings.Repeat("x", bootcamp.MaxZipBytes-4)
	is(t, "at the cap", f.upload(t, "staff", id, "materials", strings.NewReader(exact), nil), 200, fmt.Sprintf(`"sizeBytes":%d`, bootcamp.MaxZipBytes))
}

func TestUploadAnswersNotFoundForAnUnknownWorkshopKindOrId(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	id := f.workshop(t, thisTerm, 1, "Python", false)
	body := func() io.Reader { return strings.NewReader(zipHead) }

	is(t, "no such workshop", f.upload(t, "staff", "00000000-0000-4000-8000-000000000001", "materials", body(), nil), 404, "Not found")
	is(t, "no such kind", f.upload(t, "staff", id, "slides", body(), nil), 404, "Not found")
	is(t, "not an id", f.upload(t, "staff", "not-a-uuid", "materials", body(), nil), 404, "Not found")
	is(t, "download kind", f.download(t, "staff", id, "slides"), 404, "Not found")
	is(t, "clear kind", f.clear(t, "staff", id, "slides"), 404, "Not found")
	if len(f.bucket.objects) != 0 {
		t.Errorf("objects %v", f.bucket.objects)
	}
}

func TestUploadOfAWorkshopDeletedWhileItStreamedLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	id := f.workshop(t, thisTerm, 1, "Python", false)
	f.bucket.afterRead = func() { f.exec(t, `DELETE FROM bootcamp_workshop WHERE id = $1`, id) }

	is(t, "upload", f.upload(t, "staff", id, "materials", strings.NewReader(zipHead), nil), 404, "Not found")
	if len(f.bucket.objects) != 0 {
		t.Errorf("an orphan was left: %v", f.bucket.objects)
	}
}

func TestUploadReportsAStorageFailureAs502(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	id := f.workshop(t, thisTerm, 1, "Python", false)
	f.bucket.putErr = errors.New("offline")

	is(t, "upload", f.upload(t, "staff", id, "materials", strings.NewReader(zipHead), nil), 502, "Bootcamp storage is unavailable right now.")
	if name, _, _ := f.stored(t, id); name != nil {
		t.Errorf("metadata %v was recorded for a file that is not there", *name)
	}
}

// The metadata goes first, so a failed object delete leaves an inert orphan, never
// a row that offers a file the caller removed.
func TestClearRemovesTheMetadataFirstAndThenTheObject(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	id := f.workshop(t, thisTerm, 1, "Python", true)
	is(t, "upload", f.upload(t, "staff", id, "materials", strings.NewReader(zipHead+"x"), nil), 200, "sizeBytes")

	f.bucket.deleteErr = errors.New("offline")
	is(t, "cleanup fails", f.clear(t, "staff", id, "materials"), 502, "The file was cleared, but storage cleanup failed.")
	if name, size, k := f.stored(t, id); name != nil || size != nil || k != nil {
		t.Errorf("the row still offers the file: %v %v %v", name, size, k)
	}
	f.bucket.deleteErr = nil
	is(t, "again", f.clear(t, "staff", id, "materials"), 200, `"removed":true`)
	if f.bucket.has(key(id, "materials")) {
		t.Error("the object is still there")
	}
	is(t, "missing workshop", f.clear(t, "staff", "00000000-0000-4000-8000-000000000001", "materials"), 404, "Not found")
}

// The row goes first: a cleanup outage may leave cheap private objects, but never a
// live record serving files an officer asked to erase.
func TestDeleteWorkshopRemovesTheRowAndBothObjects(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	id := f.workshop(t, thisTerm, 1, "Python", true)
	is(t, "materials", f.upload(t, "staff", id, "materials", strings.NewReader(zipHead), nil), 200, "sizeBytes")
	is(t, "solution", f.upload(t, "staff", id, "solution", strings.NewReader(zipHead), nil), 200, "sizeBytes")

	f.bucket.deleteErr = errors.New("offline")
	is(t, "cleanup fails", f.deleteWorkshop(t, "staff", id), 502, "The workshop was deleted, but storage cleanup failed.")
	var n int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM bootcamp_workshop`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d workshops left, %v", n, err)
	}
	f.bucket.deleteErr = nil

	id = f.workshop(t, thisTerm, 2, "Next", true)
	is(t, "materials", f.upload(t, "staff", id, "materials", strings.NewReader(zipHead), nil), 200, "sizeBytes")
	is(t, "solution", f.upload(t, "staff", id, "solution", strings.NewReader(zipHead), nil), 200, "sizeBytes")
	is(t, "delete", f.deleteWorkshop(t, "staff", id), 200, `"removed":true`)
	if f.bucket.has(key(id, "materials")) || f.bucket.has(key(id, "solution")) {
		t.Errorf("objects left: %v", f.bucket.objects)
	}
	is(t, "again", f.deleteWorkshop(t, "staff", id), 404, "Not found")
	// A non-uuid id makes Postgres throw; answer 400 instead of a 500.
	is(t, "not an id", f.deleteWorkshop(t, "staff", "not-a-uuid"), 400, "Invalid workshop id")
}

func TestFileRoutesAreLimitedPerUser(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	id := f.workshop(t, thisTerm, 1, "Python", true)

	// Thirty file requests an hour, shared by every method and kind.
	for range 30 {
		if got := f.download(t, "member", id, "materials"); got.status != 404 {
			t.Fatalf("within the limit: %d %s", got.status, got.body)
		}
	}
	is(t, "the 31st", f.download(t, "member", id, "materials"), 429, "Too many file requests.")
	// Another user has their own.
	is(t, "another user", f.download(t, "staff", id, "materials"), 404, "Not found")
	got := f.upload(t, "staff", id, "materials", strings.NewReader(zipHead), nil)
	if got.status != 200 {
		t.Fatalf("upload: %d %s", got.status, got.body)
	}
}

func TestUploadsTellTheCallerHowLongToWait(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	id := f.workshop(t, thisTerm, 1, "Python", true)
	for range 30 {
		f.upload(t, "staff", id, "materials", strings.NewReader(zipHead), nil)
	}
	got := f.upload(t, "staff", id, "materials", strings.NewReader(zipHead), nil)
	if got.status != 429 || !strings.Contains(got.body, "Too many file requests. Try again in ") || !strings.Contains(got.body, " seconds.") {
		t.Errorf("got %d %s", got.status, got.body)
	}
}

func TestWorkshopDeletionIsLimitedToTenAnHour(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	for i := range 10 {
		is(t, "within the limit", f.deleteWorkshop(t, "staff", f.workshop(t, thisTerm, i+1, "w", true)), 200, "removed")
	}
	is(t, "the 11th", f.deleteWorkshop(t, "staff", f.workshop(t, thisTerm, 11, "w", true)), 429, "Too many deletes.")
}

// What the browser sends as the original label is decoded, stripped of line
// breaks, trimmed and cut, and never trusted as a download name.
func TestUploadedFileName(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ header, want string }{
		{"week%201.zip%0d%0aX-Evil:yes", "week 1.zip"},
		{"plain.zip", "plain.zip"},
		{"", "workshop.zip"},
		{"   ", "workshop.zip"},
		{"%0d%0a", "workshop.zip"},
		{"line one\r\nX-Evil: yes", "line one"},
		// A truncated %xx must not fail.
		{"half%2", "half%2"},
		// Bytes that are not text stay as they were sent.
		{"%FF.zip", "%FF.zip"},
		{"na%C3%AFve.zip", "naïve.zip"},
		{strings.Repeat("a", 300), strings.Repeat("a", 255)},
		// Never half of a surrogate pair: this one is cut at 254 units.
		{strings.Repeat("a", 254) + "😀", strings.Repeat("a", 254)},
	} {
		if got := bootcamp.UploadedFileName(tc.header); got != tc.want {
			t.Errorf("UploadedFileName(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}
}

func TestZipBody(t *testing.T) {
	t.Parallel()
	read := func(body io.Reader) (int, error) {
		data, err := io.ReadAll(bootcamp.ZipBody(body))
		return len(data), err
	}

	if n, err := read(strings.NewReader(zipHead + "rest")); err != nil || n != 8 {
		t.Errorf("a ZIP: %d, %v", n, err)
	}
	// A PDF, and an empty body, are refused before a byte of them is written.
	if n, err := read(strings.NewReader("%PDF-1.4")); err == nil || n != 0 || err.Error() != "That file is not a ZIP." {
		t.Errorf("a PDF: %d, %v", n, err)
	}
	if n, err := read(strings.NewReader("")); err == nil || n != 0 || err.Error() != "No file received." {
		t.Errorf("empty: %d, %v", n, err)
	}
	// The signature may arrive in pieces.
	if n, err := read(io.MultiReader(strings.NewReader("P"), strings.NewReader("K"), strings.NewReader("\x03\x04ok"))); err != nil || n != 6 {
		t.Errorf("a ZIP in pieces: %d, %v", n, err)
	}
	// The cap is counted from the bytes that arrive.
	first := []byte(zipHead + strings.Repeat("x", bootcamp.MaxZipBytes-4))
	if _, err := read(io.MultiReader(bytes.NewReader(first), strings.NewReader("\x00"))); err == nil || err.Error() != "Workshop ZIP must be 20MB or smaller." {
		t.Errorf("one byte over: %v", err)
	}
	if _, err := read(bytes.NewReader(first)); err != nil {
		t.Errorf("at the cap: %v", err)
	}
}

func TestCanDownload(t *testing.T) {
	t.Parallel()
	fall, spring := new("2026-fall"), new("2027-spring")
	start := instant(t, "2027-01-05T00:00:00-05:00")
	for _, tc := range []struct {
		name        string
		staff       bool
		memberTerm  *string
		term        string
		week        int32
		published   bool
		hasMetadata bool
		now         time.Time
		want        bool
	}{
		{"a draft is hidden from a member", false, fall, "2026-fall", 1, false, true, start, false},
		{"staff can inspect a draft", true, nil, "2026-fall", 1, false, true, start, true},
		{"another cohort's material is hidden", false, fall, "2026-spring", 1, true, true, start, false},
		// A cohort's own weeks never wait for the clock.
		{"a member's own cohort stays reachable", false, fall, "2026-fall", 9, true, true, start, true},
		{"a member who added no bootcamp never matches", false, nil, "2026-fall", 1, true, true, start, false},
		{"metadata is required even for staff", true, nil, "2026-fall", 1, true, false, start, false},
		{"spring has week 1 as it starts", false, spring, "2026-fall", 1, true, true, start, true},
		{"and not a moment before", false, spring, "2026-fall", 1, true, true, start.Add(-time.Second), false},
		{"week 2 is still closed", false, spring, "2026-fall", 2, true, true, start, false},
		{"a draft stays hidden once its week opens", false, spring, "2026-fall", 1, false, true, start, false},
		{"spring gets only the fall just before", false, spring, "2025-fall", 1, true, true, start, false},
		{"and not the spring before", false, spring, "2026-spring", 1, true, true, start, false},
	} {
		if got := bootcamp.CanDownload(tc.staff, tc.memberTerm, tc.term, tc.week, tc.published, tc.hasMetadata, tc.now); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
