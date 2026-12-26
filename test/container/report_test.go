package container

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// report runs the steps of a smoke test and records what was tested and
// how each step went. With SMOKE_REPORT set, it writes report.md there
// when the test ends, passed or failed.
type report struct {
	t     *testing.T
	dir   string // "" for no report
	start time.Time
	facts strings.Builder // Markdown list items
	steps strings.Builder // Markdown table rows
}

func newReport(t *testing.T) *report {
	r := &report{t: t, start: time.Now().UTC(), dir: os.Getenv("SMOKE_REPORT")}
	if r.dir == "" {
		return r
	}
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.write)
	return r
}

// fact records something about what is being tested.
func (r *report) fact(name, value string) {
	r.t.Logf("%s: %s", name, value)
	fmt.Fprintf(&r.facts, "- %s: `%s`\n", name, value)
}

// step runs f as a subtest. Each step builds on the ones before, so a
// failed one ends the test.
func (r *report) step(name string, f func(*testing.T)) {
	r.t.Helper()
	start := time.Now()
	ok := r.t.Run(name, f)
	fmt.Fprintf(&r.steps, "| %s | %s | %v |\n", name, result(ok), time.Since(start).Round(time.Millisecond))
	if !ok {
		r.t.FailNow()
	}
}

func (r *report) write() {
	md := fmt.Sprintf("## Container smoke test: %s\n\n- Started: `%s`\n%s\n| Step | Result | Time |\n|---|---|---|\n%s",
		result(!r.t.Failed()), r.start.Format(time.RFC3339), r.facts.String(), r.steps.String())
	if err := os.WriteFile(filepath.Join(r.dir, "report.md"), []byte(md), 0o644); err != nil {
		r.t.Errorf("write report: %v", err)
	}
}

func result(ok bool) string {
	if ok {
		return "pass"
	}
	return "**FAIL**"
}
