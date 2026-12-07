package bootcamp

import (
	"io"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
)

// The file rules, for the tests in package bootcamp_test.
const MaxZipBytes = maxZipBytes

var UploadedFileName = uploadedFileName

// ZipBody is what an upload streams through on its way to storage.
func ZipBody(r io.Reader) io.Reader { return &zipBody{r: r} }

// CanDownload is canDownload for a workshop of term.
func CanDownload(staff bool, memberTerm *string, term string, published, hasMetadata bool) bool {
	return canDownload(staff, memberTerm, dbq.BootcampWorkshop{Term: term, IsPublished: published}, hasMetadata)
}
