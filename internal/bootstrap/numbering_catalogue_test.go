package bootstrap_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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
// document types the catalogue marks as numbered (INQ among them from S7-12 batch 1, SUP and MFG
// from batch 2). A context that starts to take numbers without its row saying so, or a row that says
// so of a context that takes none, fails here.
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
	if !slices.Equal(calling, numbered) || !slices.Equal(calling, []string{"ful", "inq", "mfg", "pur", "sup", "trd"}) {
		t.Fatalf("the code of %v takes numbers; the catalogue says %v", calling, numbered)
	}
}

// The document types a context asks POL to number by type — a request of NumberIssue v1 that names
// polapi.DocumentType<X> and no sequence, written as the request's DocumentType or handed to the
// context's issueNumber, the form every command of S7-12 takes its number in — are exactly the types
// the catalogue marks as numbered and not numbered from a sequence the command names (the five of
// before S7-12: quote, purchase_order, invoice, packing_list, proforma_invoice). A command that
// starts to ask for a type without its row saying so, or a row of S7-12 that no code asks for,
// fails here; which command takes it is the integration tests' (each reads the number it took back
// from POL's list of issued numbers, for its document type and business reference).
func TestTheTypesAskedForByTypeAreTheNumberedOnes(t *testing.T) {
	api, err := os.ReadFile("../contexts/pol/api/api.go")
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]string{}
	for _, m := range regexp.MustCompile(`\bDocumentType(\w+)\s*=\s*"(\w+)"`).FindAllStringSubmatch(string(api), -1) {
		codes[m[1]] = m[2]
	}
	if len(codes) != len(polapi.DocumentTypes()) {
		t.Fatalf("%d document type constants, %d types", len(codes), len(polapi.DocumentTypes()))
	}
	asked := map[string]string{} // code -> context
	request := regexp.MustCompile(`DocumentType:\s*polapi\.DocumentType(\w+)\b|issueNumber\([^)]*polapi\.DocumentType(\w+)\b`)
	err = filepath.WalkDir("../contexts", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		context := strings.Split(filepath.ToSlash(path), "/")[2]
		if context == "pol" {
			return nil
		}
		src, err := os.ReadFile(path)
		for _, m := range request.FindAllStringSubmatch(string(src), -1) {
			name := m[1] + m[2]
			code, ok := codes[name]
			if !ok {
				t.Errorf("%s asks for polapi.DocumentType%s, which is no document type", path, name)
			}
			asked[code] = context
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	bySequence := []string{polapi.DocumentTypeQuote, polapi.DocumentTypePurchaseOrder, polapi.DocumentTypeInvoice, polapi.DocumentTypePackingList,
		polapi.DocumentTypeProformaInvoice}
	for _, d := range polapi.DocumentTypes() {
		context, ok := asked[d.Code]
		switch byType := len(d.NumberedBy) > 0 && !slices.Contains(bySequence, d.Code); {
		case byType && !ok:
			t.Errorf("the catalogue says %s is numbered by %v; no code of %s asks POL for it by type", d.Code, d.NumberedBy, d.Context)
		case !byType && ok:
			t.Errorf("%s asks POL for %s by type; the catalogue says it is numbered by %v", context, d.Code, d.NumberedBy)
		case ok && context != d.Context:
			t.Errorf("%s is asked for by %s; the catalogue says it is %s's", d.Code, context, d.Context)
		}
	}
	if len(asked) != 7 {
		t.Errorf("the types asked for by type: %v", asked)
	}
}
