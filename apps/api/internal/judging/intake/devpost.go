package intake

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	whatwg "github.com/nationallibraryofnorway/whatwg-url/url"

	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

// Reads Devpost's "submissions" export. Pure: the file arrives as text, and what
// comes out is a list of projects ready to insert plus everything that was left out
// and why. Nothing here touches the database.
//
// The export has one row per (project, opt-in prize), so a project entered for
// three prizes appears three times. Rows are grouped by submission URL, and the
// copies must agree on who made the project and what it is, or the project is held
// back rather than guessed at.

// FileError is a file that cannot be used at all: not CSV, a missing column, no
// projects.
type FileError struct{ Message string }

func (e *FileError) Error() string { return e.Message }

// ---------------------------------------------------------------------------
// CSV (RFC 4180)

// parseCSV splits CSV text into rows of cells. It handles a leading byte-order
// mark, quoted cells holding commas, line breaks and doubled quotes, and CRLF, LF or
// bare CR line endings. Rows with nothing in them are dropped. A quote that is never
// closed makes the whole file unreadable, since everything after it would be read
// into one cell, and so does a file of more than maxDataRows rows, which it stops
// reading at.
func parseCSV(text string) ([][]string, error) {
	var rows [][]string
	var row []string
	var cell strings.Builder
	quoted := false
	text = strings.TrimPrefix(text, "\xef\xbb\xbf")

	endRow := func() error {
		row = append(row, cell.String())
		// A blank line, or a line of bare commas a spreadsheet left behind, is not
		// a row.
		if slices.ContainsFunc(row, func(v string) bool { return jstext.Trim(v) != "" }) {
			rows = append(rows, row)
		}
		row = nil
		cell.Reset()
		// The header is the first row.
		if len(rows) > maxDataRows+1 {
			return &FileError{fmt.Sprintf("The file has more than %d rows. Devpost exports one row per project and opt-in prize, so this is not a submissions export. Export it from Devpost again and upload that file unchanged.", maxDataRows)}
		}
		return nil
	}

	for i := 0; i < len(text); i++ {
		ch := text[i]
		if quoted {
			if ch == '"' {
				if i+1 < len(text) && text[i+1] == '"' {
					cell.WriteByte('"')
					i++
					continue
				}
				quoted = false
			} else {
				cell.WriteByte(ch)
			}
			continue
		}

		switch {
		case ch == '"' && cell.Len() == 0:
			quoted = true
		case ch == ',':
			row = append(row, cell.String())
			cell.Reset()
		case ch == '\r' || ch == '\n':
			if err := endRow(); err != nil {
				return nil, err
			}
			if ch == '\r' && i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
		default:
			// A stray quote inside an unquoted cell is kept as text, the way
			// spreadsheet programs read it.
			cell.WriteByte(ch)
		}
	}

	if quoted {
		return nil, &FileError{"The file is not valid CSV: a quoted cell is never closed. Export it from Devpost again and upload that file unchanged."}
	}
	if cell.Len() > 0 || len(row) > 0 {
		if err := endRow(); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

// ---------------------------------------------------------------------------
// Devpost export

const (
	colTitle       = "Project Title"
	colURL         = "Submission Url"
	colStatus      = "Project Status"
	colCreatedAt   = "Project Created At"
	colSubmittedAt = "Project Submitted At"
	colFirstName   = "Submitter First Name"
	colLastName    = "Submitter Last Name"
	colEmail       = "Submitter Email"
	colTeammates   = "Additional Team Member Count"
	colAbout       = "About The Project"
	colPrize       = "Opt-In Prize"
	colTryItOut    = `"Try it out" Links`
	colBuiltWith   = "Built With"
	colVideo       = "Video Demo Link"
	colSchools     = "Team Colleges/Universities"
)

var requiredColumns = []string{colTitle, colURL, colStatus, colCreatedAt, colSubmittedAt, colFirstName, colLastName, colEmail, colTeammates}

var knownColumns = append([]string{colAbout, colPrize, colTryItOut, colBuiltWith, colVideo, colSchools}, requiredColumns...)

const (
	// Older exports name the universities column after the registration question.
	longUniversitiesPrefix = "list all of the universities"
	// Devpost allows teams of four: the submitter and three more.
	maxAdditionalMembers = 3

	// maxDataRows is the most rows under the header a file may have. The export has a
	// row per project and opt-in prize, and the largest file an import takes
	// (DevpostMaxBytes of long descriptions) is about 4,400, so this is well past any
	// real one. It keeps a file of millions of short lines from costing gigabytes.
	maxDataRows = 20_000

	maxTitle       = 255
	maxDescription = 50_000
	maxName        = 255
	maxEmail       = 320
	maxLabel       = 255
)

// Member is a person on a project. Order 0 is the submitter.
type Member struct {
	Name, Email string
	Order       int
}

// Project is a submitted project, ready to insert.
type Project struct {
	SubmissionURL string
	Title         string
	Description   string
	DemoLinks     []string
	VideoURL      *string
	Technologies  []string
	Universities  []string
	// PrizeCategories are the opt-in prize labels across every row of the project,
	// deduplicated.
	PrizeCategories  []string
	ParticipantCount int
	// Members are the submitter first, then the teammates in column order.
	Members          []Member
	ProjectCreatedAt *time.Time
	SubmittedAt      *time.Time
}

// Rejection is a project left out, and why.
type Rejection struct{ Project, Reason string }

// DevpostExport is what a submissions file holds.
type DevpostExport struct {
	Projects []Project
	// Labels is every prize label any accepted project opted into, deduplicated.
	Labels   []string
	Rejected []Rejection
	// Drafts counts projects only ever seen as drafts.
	Drafts int
	// CollapsedRows counts extra rows folded into a project already seen.
	CollapsedRows int
}

// headerKey matches a header loosely: Devpost has changed capitalisation and the
// quoting around "Try it out" between exports.
func headerKey(header string) string {
	return lower(judging.NormalizeLabel(strings.ReplaceAll(header, `"`, "")))
}

// HTTPURL is an http(s) URL in one canonical spelling, or "" and false for anything
// else. Demo and video links become public hrefs, so `javascript:` and friends never
// get through.
func HTTPURL(raw string) (string, bool) {
	u, err := whatwg.Parse(jstext.Trim(raw))
	if err != nil || (u.Protocol() != "http:" && u.Protocol() != "https:") {
		return "", false
	}
	return u.Href(true), true
}

// SubmissionKey is the key a submission is grouped and matched by. A trailing slash
// is the same project, and re-imports must find the rows earlier imports wrote. It
// is "" and false for what is not an http(s) URL.
func SubmissionKey(raw string) (string, bool) {
	canonical, ok := HTTPURL(raw)
	if !ok {
		return "", false
	}
	u, err := whatwg.Parse(canonical)
	if err != nil {
		return "", false
	}
	path := strings.TrimRight(u.Pathname(), "/")
	if path == "" {
		path = "/"
	}
	u.SetPathname(path)
	return u.Href(false), true
}

var listSeparators = regexp.MustCompile(`[;,\r\n]+`)

// splitList splits a list cell on semicolons, commas and line breaks.
func splitList(value string) []string {
	items := []string{}
	seen := map[string]bool{}
	for _, item := range listSeparators.Split(jstext.Trim(value), -1) {
		if item = jstext.Trim(item); item != "" && !seen[item] {
			seen[item] = true
			items = append(items, item)
		}
	}
	return items
}

// jsSpace is what a JavaScript regular expression's \s matches.
const jsSpace = `[\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]`

const zone = `(Z|UTC|GMT|[+-]\d{2}:?\d{2})?$`

var (
	dateYMD = regexp.MustCompile(`(?i)^(\d{4})-(\d{1,2})-(\d{1,2})[ T](\d{1,2}):(\d{2})(?::(\d{2}))?(?:\.\d+)?` + jsSpace + `*` + zone)
	dateMDY = regexp.MustCompile(`(?i)^(\d{1,2})/(\d{1,2})/(\d{4})` + jsSpace + `+(\d{1,2}):(\d{2})(?::(\d{2}))?` + jsSpace + `*(AM|PM)?` + jsSpace + `*` + zone)
	dateISO = regexp.MustCompile(`^(\d{4})(?:-(\d{2})(?:-(\d{2}))?)?$`)
	utcName = regexp.MustCompile(`(?i)^(Z|UTC|GMT)$`)
)

func offsetMinutes(zone string) int {
	if zone == "" || utcName.MatchString(zone) {
		return 0
	}
	digits := strings.Replace(zone, ":", "", 1)
	sign := 1
	if strings.HasPrefix(digits, "-") {
		sign = -1
	}
	hours, _ := strconv.Atoi(digits[1:3])
	minutes, _ := strconv.Atoi(digits[3:5])
	return sign * (hours*60 + minutes)
}

// utc is the instant Date.UTC gives, less the zone's offset, or nil for a date or
// time of day that is not one.
func utc(year, month, day, hour, minute, second int, zone string) *time.Time {
	if month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || minute > 59 || second > 59 {
		return nil
	}
	t := time.Date(year, time.Month(month), day, hour, minute, second, 0, time.UTC).Add(-time.Duration(offsetMinutes(zone)) * time.Minute)
	return &t
}

// atoi reads digits the pattern already checked.
func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// fullYear is the year Date.UTC reads: it takes 0 to 99 for 1900 to 1999.
func fullYear(s string) int {
	if year := atoi(s); year <= 99 {
		return year + 1900
	}
	return atoi(s)
}

// ParseDevpostDate is a Devpost timestamp. A time written without a zone is read as
// UTC, so one file always gives the same instants whatever the server's zone. It is
// nil when blank or unreadable: the dates only order projects, and losing one
// should not keep a project out of judging.
func ParseDevpostDate(value string) *time.Time {
	text := jstext.Trim(value)
	if text == "" {
		return nil
	}

	if m := dateYMD.FindStringSubmatch(text); m != nil {
		return utc(fullYear(m[1]), atoi(m[2]), atoi(m[3]), atoi(m[4]), atoi(m[5]), atoi(m[6]), m[7])
	}

	if m := dateMDY.FindStringSubmatch(text); m != nil {
		hour := atoi(m[4])
		if meridiem := strings.ToUpper(m[7]); meridiem != "" {
			if hour < 1 || hour > 12 {
				return nil
			}
			hour %= 12
			if meridiem == "PM" {
				hour += 12
			}
		}
		return utc(fullYear(m[3]), atoi(m[1]), atoi(m[2]), hour, atoi(m[5]), atoi(m[6]), m[8])
	}

	// An ISO date with no time of day: midnight UTC, as Date.parse reads it.
	if m := dateISO.FindStringSubmatch(text); m != nil {
		month, day := 1, 1
		if m[2] != "" {
			month = atoi(m[2])
		}
		if m[3] != "" {
			day = atoi(m[3])
		}
		return utc(atoi(m[1]), month, day, 0, 0, 0, "")
	}
	return nil
}

// isEmail is /^[^\s@]+@[^\s@]+\.[^\s@]+$/: something, one @, then a dot with
// something on both sides, none of it white space.
func isEmail(s string) bool {
	local, domain, ok := strings.Cut(s, "@")
	if !ok || local == "" || strings.Contains(domain, "@") {
		return false
	}
	if strings.ContainsFunc(s, jstext.IsSpace) {
		return false
	}
	inner := []rune(domain)
	if len(inner) < 3 {
		return false
	}
	return slices.Contains(inner[1:len(inner)-1], '.')
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r <= 0x1f || r == 0x7f })
}

// problem is what is wrong with one project: a sentence for the organiser, who
// reads it beside the project's name.
type problem string

func (p problem) Error() string { return string(p) }

// bounded is value, or a problem saying it is too long. Length is JavaScript's.
func bounded(value string, max int, what string) (string, error) {
	if jstext.UTF16Len(value) > max {
		return "", problem(fmt.Sprintf("%s is longer than %d characters.", what, max))
	}
	return value, nil
}

func addressOf(value, what string) (string, error) {
	if _, err := bounded(value, maxEmail, what); err != nil {
		return "", err
	}
	if !isEmail(value) {
		return "", problem(fmt.Sprintf(`%s "%s" is not an email address.`, what, value))
	}
	return lower(value), nil
}

type row struct {
	cells []string
	line  int
}

// cellAt is the cell at i, or "" when the row is shorter.
func cellAt(cells []string, i int) string {
	if i < 0 || i >= len(cells) {
		return ""
	}
	return cells[i]
}

// reader reads one export's columns by header.
type reader struct {
	// cols is where each known column is, by its name here; a column the file lacks
	// is not in it.
	cols         map[string]int
	teammatesAt  int
	universities int
}

func (r *reader) at(cells []string, column string) string {
	i, ok := r.cols[column]
	if !ok {
		return ""
	}
	return jstext.Trim(cellAt(cells, i))
}

// teamCells are the teammate cells, which come in (first name, last name, email)
// triples straight after the count. It reads as many triples as the row's own count
// says.
func (r *reader) teamCells(cells []string) []string {
	count := jsNumber(jstext.Trim(cellAt(cells, r.teammatesAt)))
	triples := 0
	if isInteger(count) && count >= 0 && count <= 99 {
		triples = int(count)
	}
	out := make([]string, triples*3)
	for k := range out {
		out[k] = jstext.Trim(cellAt(cells, r.teammatesAt+1+k))
	}
	return out
}

// identity is what every row of one project must agree on.
func (r *reader) identity(cells []string) []string {
	parts := []string{
		r.at(cells, colTitle), r.at(cells, colAbout), r.at(cells, colFirstName), r.at(cells, colLastName),
		lower(r.at(cells, colEmail)), jstext.Trim(cellAt(cells, r.teammatesAt)),
	}
	return append(parts, r.teamCells(cells)...)
}

// ReadDevpostExport turns the export's text into projects. It returns a *FileError
// when the file as a whole is unusable; a bad project is skipped and listed in
// Rejected instead.
func ReadDevpostExport(text string) (DevpostExport, error) {
	rows, err := parseCSV(text)
	if err != nil {
		return DevpostExport{}, err
	}
	if len(rows) == 0 {
		return DevpostExport{}, &FileError{"The file is empty. Export the submissions CSV from Devpost and upload it here."}
	}
	header := rows[0]

	index := map[string]int{}
	for i, name := range header {
		if _, ok := index[headerKey(name)]; !ok {
			index[headerKey(name)] = i
		}
	}

	var missing []string
	for _, name := range requiredColumns {
		if _, ok := index[headerKey(name)]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		plural := "s"
		if len(missing) == 1 {
			plural = ""
		}
		return DevpostExport{}, &FileError{fmt.Sprintf("This is not a Devpost submissions export: it has no %s column%s. In Devpost, use Manage hackathon, Metrics, Export submissions.", strings.Join(missing, ", "), plural)}
	}
	if len(rows) == 1 {
		return DevpostExport{}, &FileError{"The file has column headings but no projects under them."}
	}

	universitiesAt, ok := index[headerKey(colSchools)]
	if !ok {
		universitiesAt = slices.IndexFunc(header, func(name string) bool { return strings.HasPrefix(headerKey(name), longUniversitiesPrefix) })
	}
	cols := map[string]int{}
	for _, name := range knownColumns {
		if i, ok := index[headerKey(name)]; ok {
			cols[name] = i
		}
	}
	r := &reader{cols: cols, teammatesAt: cols[colTeammates], universities: universitiesAt}

	groups := map[string][]row{}
	var order []string
	drafts := map[string]bool{}
	var rejected []Rejection
	collapsed := 0

	for offset, cells := range rows[1:] {
		// Line numbers as a spreadsheet shows them: the header is line 1.
		line := offset + 2
		title := r.at(cells, colTitle)
		rawURL := r.at(cells, colURL)
		key, hasKey := "", false
		if rawURL != "" {
			key, hasKey = SubmissionKey(rawURL)
		}

		if !strings.HasPrefix(lower(r.at(cells, colStatus)), "submitted") {
			if hasKey {
				drafts[key] = true
			} else {
				drafts[fmt.Sprintf("line:%d", line)] = true
			}
			continue
		}
		if !hasKey {
			reason := "It is marked submitted but has no submission URL."
			if rawURL != "" {
				reason = fmt.Sprintf(`Its submission URL "%s" is not an http or https link.`, rawURL)
			}
			rejected = append(rejected, Rejection{Project: orElse(title, fmt.Sprintf("Line %d", line)), Reason: reason})
			continue
		}

		if group, seen := groups[key]; seen {
			groups[key] = append(group, row{cells, line})
			collapsed++
		} else {
			groups[key] = []row{{cells, line}}
			order = append(order, key)
		}
	}

	var projects []Project
	for _, submissionURL := range order {
		group := groups[submissionURL]
		project, err := r.readProject(submissionURL, group)
		if err != nil {
			rejected = append(rejected, Rejection{Project: orElse(r.at(group[0].cells, colTitle), submissionURL), Reason: err.Error()})
			continue
		}
		projects = append(projects, project)
	}

	if len(projects) == 0 {
		if len(rejected) > 0 {
			return DevpostExport{}, &FileError{fmt.Sprintf("None of the submitted projects in this file could be read. The first problem: %s: %s", rejected[0].Project, rejected[0].Reason)}
		}
		return DevpostExport{}, &FileError{"This file has no submitted projects, only drafts. Export again after the submission deadline."}
	}

	var labels []string
	seenLabels := map[string]bool{}
	for _, project := range projects {
		for _, label := range project.PrizeCategories {
			if key := labelKey(label); !seenLabels[key] {
				seenLabels[key] = true
				labels = append(labels, label)
			}
		}
	}
	sortLocale(labels)

	draftCount := 0
	for key := range drafts {
		if _, submitted := groups[key]; !submitted {
			draftCount++
		}
	}
	return DevpostExport{Projects: projects, Labels: labels, Rejected: rejected, Drafts: draftCount, CollapsedRows: collapsed}, nil
}

// orElse is a, or b when a is empty: JavaScript's `a || b`.
func orElse(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (r *reader) readProject(submissionURL string, group []row) (Project, error) {
	first := group[0].cells

	title, err := bounded(r.at(first, colTitle), maxTitle, "The title")
	if err != nil {
		return Project{}, err
	}
	if title == "" {
		return Project{}, problem("It has no project title.")
	}

	signature := r.identity(first)
	for _, other := range group {
		if !slices.Equal(r.identity(other.cells), signature) {
			return Project{}, problem(fmt.Sprintf("Its rows disagree (lines %d and %d give a different title, description, submitter or team for the same URL). Fix the export and import again.", group[0].line, other.line))
		}
	}

	description, err := bounded(r.at(first, colAbout), maxDescription, "The description")
	if err != nil {
		return Project{}, err
	}

	countCell := jstext.Trim(cellAt(first, r.teammatesAt))
	additional := jsNumber(orElse(countCell, "0"))
	if !isInteger(additional) || additional < 0 {
		return Project{}, problem(fmt.Sprintf(`Its Additional Team Member Count "%s" is not a whole number.`, countCell))
	}
	if additional > maxAdditionalMembers {
		return Project{}, problem(fmt.Sprintf("It lists %s teammates besides the submitter; teams are at most %d people.", formatNumber(additional), maxAdditionalMembers+1))
	}

	submitterName := strings.Join(nonEmpty(r.at(first, colFirstName), r.at(first, colLastName)), " ")
	submitterEmail := r.at(first, colEmail)
	if submitterName == "" || submitterEmail == "" {
		return Project{}, problem("It is missing the submitter's name or email.")
	}

	name, err := bounded(submitterName, maxName, "The submitter's name")
	if err != nil {
		return Project{}, err
	}
	address, err := addressOf(submitterEmail, "The submitter's email")
	if err != nil {
		return Project{}, err
	}
	members := []Member{{Name: name, Email: address, Order: 0}}
	for k := range int(additional) {
		start := r.teammatesAt + 1 + k*3
		teammate := strings.Join(nonEmpty(jstext.Trim(cellAt(first, start)), jstext.Trim(cellAt(first, start+1))), " ")
		teammateEmail := jstext.Trim(cellAt(first, start+2))
		// Devpost leaves the cells of a teammate who never accepted blank.
		if teammate == "" && teammateEmail == "" {
			continue
		}
		if teammate == "" || teammateEmail == "" {
			what := "an email but no name"
			if teammate != "" {
				what = "a name but no email"
			}
			return Project{}, problem(fmt.Sprintf("Teammate %d has %s.", k+1, what))
		}
		if teammate, err = bounded(teammate, maxName, fmt.Sprintf("Teammate %d's name", k+1)); err != nil {
			return Project{}, err
		}
		if teammateEmail, err = addressOf(teammateEmail, fmt.Sprintf("Teammate %d's email", k+1)); err != nil {
			return Project{}, err
		}
		members = append(members, Member{Name: teammate, Email: teammateEmail, Order: len(members)})
	}

	var prizes []string
	seenPrizes := map[string]bool{}
	for _, row := range group {
		label := judging.NormalizeLabel(r.at(row.cells, colPrize))
		if label == "" {
			continue
		}
		if _, err := bounded(label, maxLabel, "An opt-in prize name"); err != nil {
			return Project{}, err
		}
		if hasControl(label) {
			return Project{}, problem("An opt-in prize name holds control characters.")
		}
		if key := labelKey(label); !seenPrizes[key] {
			seenPrizes[key] = true
			prizes = append(prizes, label)
		}
	}
	sortLocale(prizes)

	demoLinks := []string{}
	seenLinks := map[string]bool{}
	for _, link := range splitList(r.at(first, colTryItOut)) {
		if url, ok := HTTPURL(link); ok && !seenLinks[url] {
			seenLinks[url] = true
			demoLinks = append(demoLinks, url)
		}
	}
	var video *string
	if raw := r.at(first, colVideo); raw != "" {
		if url, ok := HTTPURL(raw); ok {
			video = &url
		}
	}
	universities := []string{}
	if r.universities >= 0 {
		universities = splitList(cellAt(first, r.universities))
	}

	return Project{
		SubmissionURL:    submissionURL,
		Title:            title,
		Description:      description,
		DemoLinks:        demoLinks,
		VideoURL:         video,
		Technologies:     splitList(r.at(first, colBuiltWith)),
		Universities:     universities,
		PrizeCategories:  nonNil(prizes),
		ParticipantCount: int(additional) + 1,
		Members:          members,
		ProjectCreatedAt: ParseDevpostDate(r.at(first, colCreatedAt)),
		SubmittedAt:      ParseDevpostDate(r.at(first, colSubmittedAt)),
	}, nil
}

// nonEmpty is the arguments that are not "": filter(Boolean).
func nonEmpty(values ...string) []string {
	return slices.DeleteFunc(values, func(v string) bool { return v == "" })
}
