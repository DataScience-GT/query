// ports: sites/mainweb/lib/resume-file.test.ts (names and PDF magic); the route behaviour of app/(portal)/api/resume*/route.ts was untested
package resumefiles

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/ratelimit"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

type memStore struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (m *memStore) Put(_ context.Context, key string, pdf []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[key] = pdf
	return nil
}

func (m *memStore) Get(_ context.Context, key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if pdf, ok := m.objects[key]; ok {
		return pdf, nil
	}
	return nil, ErrNotFound
}

func (m *memStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, key)
	return nil
}

// minimalPDF builds a one-page PDF with a correct cross-reference table.
func minimalPDF() []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, o := range objects {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

var validPDF = minimalPDF()

// framedGarbage has the header, an object marker, startxref and %%EOF, but no
// cross-reference table, trailer or catalog behind them.
var framedGarbage = []byte("%PDF-1.4\n1 0 obj\n<< /Foo /Bar >>\nendobj\nstartxref\n9\n%%EOF\n")

func TestReadableParsesTheFile(t *testing.T) {
	for name, tc := range map[string]struct {
		pdf  []byte
		want bool
	}{
		"valid":              {validPDF, true},
		"truncated":          {validPDF[:40], false},
		"framed but corrupt": {framedGarbage, false},
		"not a pdf":          {[]byte("PK\x03\x04 not a pdf at all"), false},
	} {
		if got := readable(t.Context(), tc.pdf); got != tc.want {
			t.Errorf("%s: readable = %v", name, got)
		}
	}
}

func setup(t *testing.T, withStore bool) (*Files, *memStore) {
	t.Helper()
	pool, _ := testdb.New(t)
	for _, sql := range []string{
		`INSERT INTO "user" (id, email, name) VALUES ('staff', 's@gatech.edu', 'Sam Staff'), ('ada', 'a@gatech.edu', 'Ada L'), ('bob', 'b@gatech.edu', 'Bob')`,
		`INSERT INTO admin (user_id, role) VALUES ('staff', 'admin')`,
		`INSERT INTO session ("sessionToken", "userId", expires) VALUES ('staff-token', 'staff', now() + interval '1 hour'), ('ada-token', 'ada', now() + interval '1 hour'), ('bob-token', 'bob', now() + interval '1 hour')`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	store := &memStore{objects: map[string][]byte{}}
	f := &Files{Q: dbq.New(pool), Auth: auth.NewStore(pool), Limit: ratelimit.NewShared(nil, ratelimit.NewBucket(nil))}
	if withStore {
		f.Store = store
	}
	return f, store
}

func call(t *testing.T, h func(http.ResponseWriter, *http.Request), method, token string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, "/", bytes.NewReader(body))
	if token != "" {
		req.Header.Set(auth.SessionHeader, token)
	}
	req.Header.Set("x-resume-filename", "My%20Resume.pdf")
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestUploadChecksWhoAndWhat(t *testing.T) {
	f, store := setup(t, true)
	if rec := call(t, f.Upload, http.MethodPost, "", validPDF); rec.Code != 401 {
		t.Fatalf("anonymous: %d", rec.Code)
	}
	for name, tc := range map[string]struct {
		body   []byte
		status int
	}{
		"empty":              {nil, 400},
		"not a pdf":          {[]byte("PK\x03\x04 not a pdf at all"), 400},
		"truncated":          {validPDF[:40], 400},
		"framed but corrupt": {framedGarbage, 400},
		"too large":          {append([]byte("%PDF-"), make([]byte, MaxResumeBytes)...), 413},
	} {
		if rec := call(t, f.Upload, http.MethodPost, "ada-token", tc.body); rec.Code != tc.status {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if len(store.objects) != 0 {
		t.Fatal("a refused upload reached the bucket")
	}
	rec := call(t, f.Upload, http.MethodPost, "bob-token", validPDF)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"fileName":"My Resume.pdf"`) {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	if string(store.objects["resumes/bob.pdf"]) != string(validPDF) {
		t.Fatal("object not stored under the caller's key")
	}
	if rec := call(t, f.Upload, http.MethodPost, "bob-token", validPDF); rec.Code != 200 {
		t.Fatalf("replace: %d", rec.Code)
	}
}

func TestUploadIsRateLimited(t *testing.T) {
	f, _ := setup(t, true)
	var last int
	for range 7 {
		last = call(t, f.Upload, http.MethodPost, "ada-token", validPDF).Code
	}
	if last != 429 {
		t.Fatalf("7th upload: %d", last)
	}
}

func TestWithoutABucketUploadIs503(t *testing.T) {
	f, _ := setup(t, false)
	if rec := call(t, f.Upload, http.MethodPost, "ada-token", validPDF); rec.Code != 503 {
		t.Fatalf("%d", rec.Code)
	}
}

func download(t *testing.T, f *Files, token, id string) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, func(w http.ResponseWriter, r *http.Request) { f.Download(w, r, id) }, http.MethodGet, token, nil)
}

func TestDownloadAuthorization(t *testing.T) {
	f, _ := setup(t, true)
	call(t, f.Upload, http.MethodPost, "ada-token", validPDF)

	if rec := download(t, f, "", "ada"); rec.Code != 401 {
		t.Errorf("anonymous: %d", rec.Code)
	}
	if rec := download(t, f, "bob-token", "ada"); rec.Code != 404 {
		t.Errorf("another member: %d", rec.Code)
	}
	if rec := download(t, f, "bob-token", "me"); rec.Code != 404 {
		t.Errorf("me without a resume: %d", rec.Code)
	}
	for _, c := range []struct{ token, id string }{{"ada-token", "ada"}, {"ada-token", "me"}, {"staff-token", "ada"}} {
		rec := download(t, f, c.token, c.id)
		if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), validPDF) {
			t.Fatalf("%v: %d", c, rec.Code)
		}
		h := rec.Header()
		if h.Get("Content-Type") != "application/pdf" || h.Get("Cache-Control") != "private, no-store" || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Content-Disposition") != `inline; filename="Ada L.pdf"; filename*=UTF-8''Ada%20L.pdf` {
			t.Fatalf("headers: %v", h)
		}
	}
}

func TestDeleteRemovesRowAndObject(t *testing.T) {
	f, store := setup(t, true)
	call(t, f.Upload, http.MethodPost, "ada-token", validPDF)
	if rec := call(t, f.Delete, http.MethodDelete, "", nil); rec.Code != 401 {
		t.Fatalf("anonymous: %d", rec.Code)
	}
	if rec := call(t, f.Delete, http.MethodDelete, "ada-token", nil); rec.Code != 200 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if len(store.objects) != 0 {
		t.Fatal("object left behind")
	}
	if rec := download(t, f, "ada-token", "me"); rec.Code != 404 {
		t.Fatalf("after delete: %d", rec.Code)
	}
}

func TestBookIsStaffOnlyAndCountsPeople(t *testing.T) {
	f, _ := setup(t, true)
	call(t, f.Upload, http.MethodPost, "ada-token", validPDF)
	call(t, f.Upload, http.MethodPost, "bob-token", validPDF)

	if rec := call(t, f.Book, http.MethodGet, "", nil); rec.Code != 401 {
		t.Errorf("anonymous: %d", rec.Code)
	}
	if rec := call(t, f.Book, http.MethodGet, "ada-token", nil); rec.Code != 404 {
		t.Errorf("member: %d", rec.Code)
	}
	// Neither is a current member, so the default scope is empty.
	if rec := call(t, f.Book, http.MethodGet, "staff-token", nil); rec.Code != 400 {
		t.Errorf("members scope: %d", rec.Code)
	}

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/?scope=all&ids=ada", nil)
	req.Header.Set(auth.SessionHeader, "staff-token")
	rec := httptest.NewRecorder()
	f.Book(rec, req)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("book: %d %s", rec.Code, rec.Body)
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range zr.File {
		names = append(names, e.Name)
		if e.Name == "index.csv" {
			r, _ := e.Open()
			csv, _ := io.ReadAll(r)
			if !strings.Contains(string(csv), "Ada L,a@gatech.edu") || strings.Contains(string(csv), "Bob") {
				t.Errorf("index: %s", csv)
			}
		}
	}
	if len(names) != 2 || names[1] != "Ada L.pdf" {
		t.Fatalf("entries: %v", names)
	}
}

func TestBookIsRateLimited(t *testing.T) {
	f, _ := setup(t, true)
	var last int
	for range 11 {
		last = call(t, f.Book, http.MethodGet, "staff-token", nil).Code
	}
	if last != 429 {
		t.Fatalf("11th book: %d", last)
	}
}

func TestNames(t *testing.T) {
	if got := resumeFileName("  Ada/../Lovelace<>  "); got != "Ada..Lovelace.pdf" {
		t.Errorf("sanitised: %q", got)
	}
	if got := resumeFileName(""); got != "resume.pdf" {
		t.Errorf("empty: %q", got)
	}
	taken := map[string]bool{}
	if a, b := uniqueZipName(taken, "Chen"), uniqueZipName(taken, "chen"); a != "Chen.pdf" || b != "chen (2).pdf" {
		t.Errorf("zip names: %q %q", a, b)
	}
	if got := uploadedFileName("a%0d%0ab.pdf"); strings.ContainsAny(got, "\r\n") && !strings.HasPrefix(got, "a") {
		t.Errorf("filename: %q", got)
	}
	if got := uploadedFileName("%E0%A4%A"); got != "%E0%A4%A" {
		t.Errorf("undecodable: %q", got)
	}
	if got := csvCell("=SUM(A1)"); got != "'=SUM(A1)" {
		t.Errorf("formula: %q", got)
	}
	if got := csvCell(`a,"b"`); got != `"a,""b"""` {
		t.Errorf("quoted: %q", got)
	}
	if got := contentDisposition("Zoë"); !strings.Contains(got, `filename="Zo_.pdf"`) || !strings.Contains(got, "Zo%C3%AB.pdf") {
		t.Errorf("disposition: %s", got)
	}
}

// inflatingPDF is a small PDF whose object stream is 40 MiB once inflated. The
// catalog refers to an object inside it, through a cross-reference stream, so a
// parse has to inflate it.
func inflatingPDF(t *testing.T) []byte {
	t.Helper()
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	if _, err := zw.Write([]byte("4 0 << >>")); err != nil {
		t.Fatal(err)
	}
	block := bytes.Repeat([]byte(" "), 1<<20)
	for range 40 {
		if _, err := zw.Write(block); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.5\n")
	off := make([]int, 4)
	off[1] = b.Len()
	b.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R /OpenAction 4 0 R >>\nendobj\n")
	off[2] = b.Len()
	b.WriteString("2 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\n")
	off[3] = b.Len()
	fmt.Fprintf(&b, "3 0 obj\n<< /Type /ObjStm /N 1 /First 4 /Filter /FlateDecode /Length %d >>\nstream\n", z.Len())
	b.Write(z.Bytes())
	b.WriteString("\nendstream\nendobj\n")
	xref := b.Len()
	// One cross-reference row: type (1 byte), field 2 (4 bytes), field 3 (2 bytes).
	var table []byte
	entry := func(kind byte, a, c int) {
		row := []byte{kind, 0, 0, 0, 0, 0, 0}
		for i, v := range []int{a >> 24, a >> 16, a >> 8, a, c >> 8, c} {
			row[1+i] = byte(v & 0xff)
		}
		table = append(table, row...)
	}
	entry(0, 0, 0xffff)
	for i := 1; i <= 3; i++ {
		entry(1, off[i], 0)
	}
	entry(2, 3, 0)
	entry(1, xref, 0)
	fmt.Fprintf(&b, "5 0 obj\n<< /Type /XRef /Size 6 /W [1 4 2] /Root 1 0 R /Length %d >>\nstream\n", len(table))
	b.Write(table)
	fmt.Fprintf(&b, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xref)
	return b.Bytes()
}

func TestReadableBoundsWhatAStreamMayInflateTo(t *testing.T) {
	pdf := inflatingPDF(t)
	if len(pdf) > MaxResumeBytes {
		t.Fatalf("fixture is %d bytes", len(pdf))
	}
	// The peak of the live heap while the parse runs, sampled. Without the limits
	// this PDF inflates to 40 MiB and its parse passes 200 MiB.
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	var peak atomic.Uint64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			peak.Store(max(peak.Load(), m.HeapAlloc))
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	ok := readable(t.Context(), pdf)
	close(stop)
	<-done
	if ok {
		t.Error("an inflating PDF was accepted")
	}
	var grew uint64
	if p := peak.Load(); p > base.HeapAlloc {
		grew = p - base.HeapAlloc
	}
	if grew > 100<<20 {
		t.Errorf("heap grew %d MiB during the parse", grew>>20)
	} else {
		t.Logf("heap grew %d MiB", grew>>20)
	}
}

func TestReadableGivesUpWhileWaitingForASlot(t *testing.T) {
	for range cap(parseSlots) {
		parseSlots <- struct{}{}
	}
	defer func() {
		for range cap(parseSlots) {
			<-parseSlots
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if readable(ctx, validPDF) {
		t.Error("parsed without a slot")
	}
}
