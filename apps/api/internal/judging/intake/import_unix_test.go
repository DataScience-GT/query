//go:build unix

package intake

import (
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// largeExport is an export of n projects, three rows each, close to the 10 MB limit.
func largeExport(n int) string {
	var b strings.Builder
	b.WriteString("Project Title,Submission Url,Project Status,Project Created At,Project Submitted At,Submitter First Name,Submitter Last Name,Submitter Email,Additional Team Member Count,Team Member 1 First Name,Team Member 1 Last Name,Team Member 1 Email,Opt-In Prize,About The Project\n")
	about := `"` + strings.Repeat("A long description of the project. ", 57) + `"`
	for i := range n {
		for _, prize := range []string{"Best Overall", "Best Use of Snowflake", "[MLH] Best Use of Gemini API"} {
			b.WriteString(strings.Join([]string{
				"Project " + strconv.Itoa(i), "https://devpost.com/software/project-" + strconv.Itoa(i), "Submitted", "2027-02-07 20:15:00", "2027-02-08 09:41:07",
				"Ada", "Lovelace", "ada" + strconv.Itoa(i) + "@gatech.edu", "1", "Bo", "Abel", "bo" + strconv.Itoa(i) + "@gatech.edu", prize, about,
			}, ",") + "\r\n")
		}
	}
	return b.String()
}

// cpuTime is the CPU this process has used. A wall clock on a shared machine measures
// the machine's load as much as the import's cost.
func cpuTime(t *testing.T) time.Duration {
	t.Helper()
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		t.Fatal(err)
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

// The largest export an import accepts goes in inside the 2 s budget: 2 s of this
// process's CPU, and a wall clock only guarded against a blowup.
func TestImportOfTheLargestExportIsFast(t *testing.T) {
	w := newWorld(t)
	w.user("organiser")
	h := w.hackathon()
	csv := largeExport(1450)
	if len(csv) < 9*1024*1024 || len(csv) > DevpostMaxBytes {
		t.Fatalf("the export is %d bytes", len(csv))
	}

	cpu, start := cpuTime(t), time.Now()
	got, err := ImportDevpost(t.Context(), w.pool, importOf(h, csv, ModeAutomatic, nil), time.Now())
	wall, cpu := time.Since(start), cpuTime(t)-cpu
	if err != nil || got.Imported != 1450 || got.CollapsedRows != 2900 {
		t.Fatalf("result = %+v, %v", got, err)
	}
	t.Logf("imported %d projects of a %.1f MB export in %v wall, %v CPU", got.Imported, float64(len(csv))/1024/1024, wall, cpu)
	// The race detector slows a run several times over; the budget is for a real one.
	if cpu > 2*time.Second && !raceEnabled {
		t.Errorf("the import used %v of CPU, want under 2s", cpu)
	}
	if wall > 30*time.Second {
		t.Errorf("the import took %v", wall)
	}
}
