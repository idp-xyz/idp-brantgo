package identity_test

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Whoever works in Brant works in one company: a transaction is bound to one scope (bento.ScopeTransactor, whose nested
// switch to another scope is refused), row level security shows it that scope's rows, and a context gets its transactions in
// the scope of the Principal of its caller. So the code that could work in two companies is the code that names a Principal
// or a transaction's scope, and that is all listed here with the one scope it names. Only ICO's channel names two, one
// after the other (ICO-INV-001, WBS S8-02); CN-M01 holds because nothing else does. The exit of a tenant (WBS S8-04) goes
// through the tenant's companies one by one, on an operator's word and never on a caller's. Add a line only with its one scope.
func TestOnlyTheChannelOfICOWorksInTwoCompanies(t *testing.T) {
	const root = "../../.."
	for call, want := range map[string]map[string]string{
		"WithPrincipal(": {
			"internal/transport/httpapi/server.go":                       "the scope of the request's token",
			"internal/transport/mailworker/mailworker.go":                "the scope the worker was started for",
			"internal/transport/taskclerk/taskclerk.go":                  "the scope of the pass, for the tasks of that company",
			"internal/ai/execution/runner.go":                            "the scope of the run",
			"internal/foundation/messaging/inbox.go":                     "the scope of the event",
			"internal/bootstrap/counter.go":                              "the scope the administrator's command names",
			"internal/bootstrap/foundation_demo.go":                      "the scope of the demonstration",
			"internal/contexts/ico/internal/adapters/channel/channel.go": "the company that sealed a message, then the one it is for",
		},
		"ScopeTransactor{": {
			"internal/foundation/action/ledger.go":        "the Principal's",
			"internal/foundation/authorization/own.go":    "the Principal's",
			"internal/foundation/messaging/replay.go":     "the Principal's",
			"internal/foundation/messaging/inbox.go":      "the scope of the event",
			"internal/foundation/messaging/deadletter.go": "the scope of the event",
			"internal/ai/policy/service.go":               "the scope of the run",
			"internal/bootstrap/bootstrap.go":             "the scope the administrator's command names",
		},
		"set_config('app.": {
			"internal/foundation/bento/bento.go":     "the ScopeTransactor's",
			"internal/foundation/tenantexit/exit.go": "the company of the leaving tenant that enter names",
		},
	} {
		var got []string
		for _, dir := range []string{"internal", "cmd", "tools"} {
			err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
					return err
				}
				source, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				for line := range strings.Lines(string(source)) {
					text := strings.TrimSpace(line)
					if strings.Contains(text, call) && !strings.HasPrefix(text, "//") && !strings.HasPrefix(text, "func ") && !strings.HasPrefix(text, "_ ") {
						rel, err := filepath.Rel(root, path)
						got = append(got, filepath.ToSlash(rel))
						return err
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		slices.Sort(got)
		if listed := slices.Sorted(maps.Keys(want)); !slices.Equal(got, listed) {
			t.Errorf("%s is in\n%s\nlisted with their one scope are\n%s", call, strings.Join(got, "\n"), strings.Join(listed, "\n"))
		}
	}
}
