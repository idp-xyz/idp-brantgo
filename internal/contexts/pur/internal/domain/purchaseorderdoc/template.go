package purchaseorderdoc

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/domain/draft"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The renderer, its languages and the POL configuration kinds a document names.
const (
	RendererVersion = "purchase-text/0.1.0"
	LanguageEn      = "en"
	LanguageZhCN    = "zh-CN"

	KindTemplate       = "purchase_order_document_template"
	KindCompanyProfile = "company_profile"
	KindPaymentTerms   = "payment_terms"
	KindTradeTerms     = "trade_terms"
	KindNumberSequence = "number_sequence"

	maxClauses      = 50
	maxClauseLength = 2000
)

// Sections of a template (POL PurchaseOrderDocumentSectionsFor): each required one once, an optional one at most
// once.
const (
	SectionBuyer      = "buyer"
	SectionSupplier   = "supplier"
	SectionIdentity   = "identity"
	SectionLines      = "lines"
	SectionTotals     = "totals"
	SectionTerms      = "terms"
	SectionDelivery   = "delivery"
	SectionPayments   = "payments"
	SectionSignatures = "signatures"
	SectionClauses    = "clauses"
	SectionNotes      = "notes"
)

var (
	required = []string{SectionBuyer, SectionSupplier, SectionIdentity, SectionLines, SectionTotals, SectionTerms, SectionDelivery,
		SectionPayments, SectionSignatures}
	optional = []string{SectionClauses, SectionNotes}
)

// Sections returns the sections a template lists once each and those it may list at most once.
func Sections() (need, may []string) { return slices.Clone(required), slices.Clone(optional) }

// Languages are the languages a document is rendered in, the first the one offered first.
func Languages() []string { return []string{LanguageZhCN, LanguageEn} }

// Template is a POL purchase_order_document_template revision as the command read it: its reference and content
// hash, and its data.
type Template struct {
	Ref             draft.DocRef
	ContentHash     string
	Language        string
	RendererVersion string
	Title           string
	Sections        []string
	Clauses         []string
	FooterNote      string
}

// Supported refuses a template this package cannot render: another kind of configuration (REFERENCE_INVALID),
// another renderer or language (DEPENDENCY_NOT_SUPPORTED), a blank title, sections that are not the required
// ones once each plus optional ones at most once, clauses that do not match the section (REFERENCE_INVALID). POL
// refuses such a template when it is saved; PUR checks again what it renders.
func (t Template) Supported() error {
	invalid := func(path, reason string) error { return fail(kernel.CodeReferenceInvalid, "/template/"+path, reason) }
	switch {
	case t.Ref.Kind != KindTemplate || !kernel.ValidIdentifier(t.Ref.ID) || t.Ref.Revision < 1 || len(t.ContentHash) != 64:
		return invalid("ref", "The template is not a purchase order document template revision")
	case t.RendererVersion != RendererVersion:
		return fail(CodeDependencyNotSupported, "/template/renderer_version", "Only the renderer "+RendererVersion+" is supported")
	case !slices.Contains(Languages(), t.Language):
		return fail(CodeDependencyNotSupported, "/template/language", "A purchase order is rendered in zh-CN or en")
	case blank(t.Title):
		return invalid("title", "A template has a title")
	}
	seen := map[string]bool{}
	for i, s := range t.Sections {
		if seen[s] || !slices.Contains(required, s) && !slices.Contains(optional, s) {
			return invalid("sections/"+strconv.Itoa(i), "A template lists each section once, and no other")
		}
		seen[s] = true
	}
	for _, s := range required {
		if !seen[s] {
			return invalid("sections", "A template lists the section "+s)
		}
	}
	if seen[SectionClauses] != (len(t.Clauses) > 0) || len(t.Clauses) > maxClauses {
		return invalid("clauses", "A template has 1 to 50 clauses exactly when it lists the section clauses")
	}
	for i, c := range t.Clauses {
		if blank(c) || utf8.RuneCountInString(c) > maxClauseLength {
			return invalid("clauses/"+strconv.Itoa(i), "A clause has 1 to 2000 characters")
		}
	}
	return nil
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }
