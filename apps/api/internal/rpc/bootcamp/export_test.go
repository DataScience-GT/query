package bootcamp

import (
	"io"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
)

// The file rules, for the tests in package bootcamp_test.
const MaxZipBytes = maxZipBytes

var UploadedFileName = uploadedFileName

// ZipBody is what an upload streams through on its way to storage.
func ZipBody(r io.Reader) io.Reader { return &zipBody{r: r} }

// CanDownload is canDownload, asked at now, for a week of term.
func CanDownload(staff bool, memberTerm *string, term string, week int32, published, hasMetadata bool, now time.Time) bool {
	return canDownload(staff, memberTerm, dbq.BootcampWorkshop{Term: term, Week: week, IsPublished: published}, hasMetadata, now)
}
