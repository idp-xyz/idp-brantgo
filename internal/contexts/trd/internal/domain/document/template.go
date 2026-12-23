package document

import (
	"fmt"
	"slices"

	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
)

// The renderers this package implements and the one language they have a layout for (Python
// document.py and t03_config.py require both of a template they render): quote-text/0.1.0, Python's,
// quote-text/0.2.0, the same with the legal_terms section (WBS S3-17), quote-text/0.3.0 and
// 0.4.0, those two with the amounts in the currency's units, and quote-text/0.5.0 and 0.6.0, those two in
// the words a customer reads.
const (
	RendererVersion    = quote.QuoteRendererV010
	RendererVersion020 = quote.QuoteRendererV020
	RendererVersion030 = quote.QuoteRendererV030
	RendererVersion040 = quote.QuoteRendererV040
	RendererVersion050 = quote.QuoteRendererV050
	RendererVersion060 = quote.QuoteRendererV060
	LanguageEn         = "en"
	SectionLegalTerms  = "legal_terms"
)

// Sections are the ten sections of a quote document template of quote-text/0.1.0, 0.3.0 and 0.5.0 (POL
// QuoteSections); a template lists each once, in the order the document prints them.
func Sections() []string { return slices.Clone(sections) }

// SectionsFor returns the sections of a template of renderer version (POL QuoteSectionsFor): the
// ten, and legal_terms for a renderer that prints them; nil for another version.
func SectionsFor(version string) []string {
	switch prints, known := quote.PrintsLegalTerms(version); {
	case !known:
		return nil
	case prints:
		return append(Sections(), SectionLegalTerms)
	}
	return Sections()
}

var sections = []string{"issuer", "recipient", "identity", "lines", "totals", "terms", "delivery", "payments", "validity", "notes"}

// Template is a POL quote_document_template revision as the formalization read it: its reference
// and content hash, which must be the revision and hash the frozen document's dependency manifest
// pins, and its data (POL api QuoteDocumentTemplate).
type Template struct {
	Ref             quote.Ref
	ContentHash     string
	Language        string
	RendererVersion string
	Title           string
	Sections        []string
	FooterNote      string
}

// inUnits reports whether the template's renderer prints amounts in the currency's units.
func (t Template) inUnits() bool {
	return t.RendererVersion == RendererVersion030 || t.RendererVersion == RendererVersion040
}

// inWords reports whether the template's renderer prints the words a customer reads (words.go).
func (t Template) inWords() bool {
	return t.RendererVersion == RendererVersion050 || t.RendererVersion == RendererVersion060
}

// Supported refuses a template no renderer can render, in Python's order: another renderer
// version (DEPENDENCY_NOT_SUPPORTED), sections that are not its version's each once
// (REFERENCE_INVALID, at the first unknown or repeated one), another language than en
// (DEPENDENCY_NOT_SUPPORTED).
func (t Template) Supported() error {
	want := SectionsFor(t.RendererVersion)
	if want == nil {
		return fail(CodeDependencyNotSupported, "/template/renderer_version", "Only the quote-text renderers 0.1.0 to 0.6.0 are supported")
	}
	if len(t.Sections) != len(want) {
		return fail(refInvalid, "/template/sections", "A quote template lists its renderer's sections once each")
	}
	seen := map[string]bool{}
	for i, s := range t.Sections {
		if !slices.Contains(want, s) || seen[s] {
			return fail(refInvalid, fmt.Sprintf("/template/sections/%d", i), "A quote template lists its renderer's sections once each")
		}
		seen[s] = true
	}
	if t.Language != LanguageEn {
		return fail(CodeDependencyNotSupported, "/template/language", t.RendererVersion+" has a layout for en only")
	}
	return nil
}
