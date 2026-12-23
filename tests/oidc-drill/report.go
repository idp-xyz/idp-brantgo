package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Outcomes of a case. A case that did not run is NOT EXECUTED: neither a pass nor a failure.
const (
	passed      = "PASS"
	failed      = "FAIL"
	notExecuted = "NOT EXECUTED"
)

// notTheCustomers is what every report says about its own reach.
const notTheCustomers = "A rehearsal with Keycloak on one machine, over http on loopback. It is not the customer's identity provider: " +
	"what depends on that one is NOT VERIFIED until the same cases run against it."

type caseResult struct {
	ID       string `json:"id"`
	Case     string `json:"case"`
	Expected string `json:"expected"`
	Outcome  string `json:"outcome"`
	Observed string `json:"observed"`
	Measured string `json:"measured,omitempty"`
}

type report struct {
	mu          sync.Mutex
	Scope       string            `json:"scope"`
	Outcome     string            `json:"outcome"`
	Reason      string            `json:"reason,omitempty"` // why the run as a whole did not happen
	StartedAt   string            `json:"started_at"`
	FinishedAt  string            `json:"finished_at"`
	Environment map[string]string `json:"environment"`
	Cases       []caseResult      `json:"cases"`
}

func newReport(environment map[string]string) *report {
	return &report{Scope: notTheCustomers, StartedAt: time.Now().UTC().Format(time.RFC3339), Environment: environment}
}

func (r *report) add(c caseResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Cases = append(r.Cases, c)
	fmt.Fprintf(os.Stderr, "%-12s %-4s %s: %s %s\n", c.Outcome, c.ID, c.Case, c.Observed, c.Measured)
}

// finish sorts the cases and decides: one failure fails the run, and a run whose cases did not all execute does not
// pass.
func (r *report) finish() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	slices.SortStableFunc(r.Cases, func(a, b caseResult) int { return strings.Compare(a.ID, b.ID) })
	r.Outcome = passed
	for _, c := range r.Cases {
		if c.Outcome == failed {
			r.Outcome = failed
		} else if c.Outcome == notExecuted && r.Outcome == passed {
			r.Outcome = notExecuted
		}
	}
	if len(r.Cases) == 0 {
		r.Outcome = notExecuted
	}
}

func (r *report) files(dir string) []string {
	return []string{filepath.Join(dir, "report.json"), filepath.Join(dir, "summary.md")}
}

func (r *report) write(dir string) error {
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	files := r.files(dir)
	if err = os.WriteFile(files[0], append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.WriteFile(files[1], []byte(r.markdown()), 0o644)
}

func (r *report) markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Identity provider drill: %s\n\n%s\n\n", r.Outcome, r.Scope)
	if r.Reason != "" {
		fmt.Fprintf(&b, "%s\n\n", r.Reason)
	}
	fmt.Fprintf(&b, "Started %s, finished %s.\n\n", r.StartedAt, r.FinishedAt)
	keys := make([]string, 0, len(r.Environment))
	for k := range r.Environment {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "- %s: %s\n", k, r.Environment[k])
	}
	b.WriteString("\n| Case | What | Expected | Observed | Measured | Outcome |\n|---|---|---|---|---|---|\n")
	cell := strings.NewReplacer("|", "\\|", "\n", " ").Replace
	for _, c := range r.Cases {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n", c.ID, cell(c.Case), cell(c.Expected), cell(c.Observed), cell(c.Measured), c.Outcome)
	}
	return b.String()
}
