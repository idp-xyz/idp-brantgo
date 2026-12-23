package api

import (
	"slices"
	"unicode/utf8"
)

// PurchaseRendererVersion is PUR's fixed renderer of the purchase order as its supplier reads it (S8 round 2).
const PurchaseRendererVersion = "purchase-text/0.1.0"

var (
	purchaseRequired = []string{"buyer", "supplier", "identity", "lines", "totals", "terms", "delivery", "payments", "signatures"}
	purchaseOptional = []string{"clauses", "notes"}
)

// PurchaseOrderDocumentTemplate is the kind purchase_order_document_template (采购订单单证模板): the layout of the
// paper we send a supplier with a purchase order, for PUR's fixed purchase-text renderer — its language, the
// title, the order of its sections (each required one once, an optional one at most once), the numbered clauses
// its clauses section prints and a footer note. What our purchase facts do not hold, as the packing, the
// tolerance of a delivered quantity or a warranty, a company says in the clauses.
//
// It is a kind of its own and not a document kind of OrderDocumentTemplate: that one is TRD's layout of what a
// customer is sent, with the receiving accounts we are paid on, and its closed list of document kinds is part of
// order-text's contract. A paper in two languages is two templates.
type PurchaseOrderDocumentTemplate struct {
	Name            string
	Language        string   `enum:"zh-CN,en"`
	RendererVersion string   `enum:"purchase-text/0.1.0"`
	Title           string   // 1–2000 characters
	Sections        []string `enum:"buyer,supplier,identity,lines,totals,terms,delivery,payments,signatures,clauses,notes"` // PurchaseOrderDocumentSectionsFor the version, in rendering order
	Clauses         []string // 1–50 clauses of 1–2000 characters when the template lists clauses; none otherwise
	FooterNote      string   // 0–5000 characters
}

// PurchaseOrderDocumentSectionsFor returns the sections of a purchase order document template of renderer
// version: those it lists once each and those it lists at most once (nil for an unknown version).
func PurchaseOrderDocumentSectionsFor(version string) (required, optional []string) {
	if version != PurchaseRendererVersion {
		return nil, nil
	}
	return slices.Clone(purchaseRequired), slices.Clone(purchaseOptional)
}

func (t *PurchaseOrderDocumentTemplate) validate() error {
	need, may := PurchaseOrderDocumentSectionsFor(t.RendererVersion)
	if err := first(field{"name", name(t.Name)}, field{"language", slices.Contains(languages, t.Language)},
		field{"renderer_version", need != nil}, field{"title", nonBlank(t.Title, maxTitleCharacters)},
		field{"footer_note", utf8.ValidString(t.FooterNote) && utf8.RuneCountInString(t.FooterNote) <= maxNoteCharacters}); err != nil {
		return err
	}
	return layout(need, may, t.Sections, t.Clauses, nil)
}
