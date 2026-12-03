package bootstrap_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
)

// The catalogue of document types (S7-11) against the rest of the code.

// Every job that holds a command at which a document takes its number, by the design or today,
// holds number.issue: POL issues the number as the actor of that command, so a job without it
// would run the command and be refused the number. (The numbering design's column of the jobs that
// lack it is empty from this unit on.)
func TestEveryJobThatRunsANumberedCommandIssuesNumbers(t *testing.T) {
	for _, d := range polapi.DocumentTypes() {
		for _, command := range slices.Concat(d.Commands, d.NumberedBy) {
			held := false
			for _, tpl := range authorization.Templates() {
				if !slices.Contains(tpl.Permissions, command) {
					continue
				}
				if held = true; !slices.Contains(tpl.Permissions, "number.issue") {
					t.Errorf("%s runs %s, which numbers a %s, without number.issue", tpl.Code, command, d.Code)
				}
			}
			if !held {
				t.Errorf("%s: no job holds %s", d.Code, command)
			}
		}
	}
}

// Which document types take a number today is read from the code, not from the design: the
// contexts whose code forms a request of NumberIssue v1 (polapi.IssueNumber) are the contexts of the
// document types the catalogue marks as numbered (INQ among them from S7-12 batch 1). A context that starts to take numbers without its row saying so, or
// a row that says so of a context that takes none, fails here.
func TestTheNumberedDocumentTypesAreThoseOfTheContextsThatTakeNumbers(t *testing.T) {
	var calling []string
	err := filepath.WalkDir("../contexts", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		context := strings.Split(filepath.ToSlash(path), "/")[2]
		if context == "pol" || slices.Contains(calling, context) {
			return nil
		}
		src, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(src), "polapi.IssueNumber{") {
			calling = append(calling, context)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var numbered []string
	for _, d := range polapi.DocumentTypes() {
		if len(d.NumberedBy) > 0 && !slices.Contains(numbered, d.Context) {
			numbered = append(numbered, d.Context)
		}
	}
	slices.Sort(calling)
	slices.Sort(numbered)
	if !slices.Equal(calling, numbered) || !slices.Equal(calling, []string{"ful", "inq", "pur", "trd"}) {
		t.Fatalf("the code of %v takes numbers; the catalogue says %v", calling, numbered)
	}
}
