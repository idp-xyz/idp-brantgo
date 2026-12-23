package api

import (
	"slices"
	"strings"
	"testing"
)

// S8 round 2: the layout of the paper a supplier is sent with a purchase order. It lists each required section
// once, in any order, may list its clauses and a footer note, and has nothing of a customer's document: no
// document kind and no receiving account.
func TestPurchaseOrderDocumentTemplateContract(t *testing.T) {
	for _, c := range []struct {
		edit func(*PurchaseOrderDocumentTemplate)
		want string
	}{
		{func(*PurchaseOrderDocumentTemplate) {}, "OK"},
		{func(x *PurchaseOrderDocumentTemplate) { slices.Reverse(x.Sections) }, "OK"},
		{func(x *PurchaseOrderDocumentTemplate) { // neither clauses nor a note
			x.Sections, x.Clauses, x.FooterNote = slices.Clone(purchaseRequired), nil, ""
		}, "OK"},
		{func(x *PurchaseOrderDocumentTemplate) { x.Language = LanguageEn }, "OK"},
		{func(x *PurchaseOrderDocumentTemplate) { x.Name = " " }, "SCHEMA_INVALID /args/data/name"},
		{func(x *PurchaseOrderDocumentTemplate) { x.Language = "ar" }, "SCHEMA_INVALID /args/data/language"},
		{func(x *PurchaseOrderDocumentTemplate) { x.RendererVersion = OrderRendererVersion030 }, "SCHEMA_INVALID /args/data/renderer_version"},
		{func(x *PurchaseOrderDocumentTemplate) { x.Title = "" }, "SCHEMA_INVALID /args/data/title"},
		{func(x *PurchaseOrderDocumentTemplate) { x.FooterNote = strings.Repeat("注", 5001) }, "SCHEMA_INVALID /args/data/footer_note"},
		{func(x *PurchaseOrderDocumentTemplate) { x.Sections = x.Sections[1:] }, "SCHEMA_INVALID /args/data/sections"},
		{func(x *PurchaseOrderDocumentTemplate) { x.Sections[1] = "buyer" }, "SCHEMA_INVALID /args/data/sections/1"},
		{func(x *PurchaseOrderDocumentTemplate) { x.Sections[0] = "bank" }, "SCHEMA_INVALID /args/data/sections/0"},
		{func(x *PurchaseOrderDocumentTemplate) { x.Clauses = nil }, "SCHEMA_INVALID /args/data/clauses"},
		{func(x *PurchaseOrderDocumentTemplate) { x.Clauses = []string{" "} }, "SCHEMA_INVALID /args/data/clauses/0"},
		{func(x *PurchaseOrderDocumentTemplate) { x.Sections = slices.Clone(purchaseRequired) }, "SCHEMA_INVALID /args/data/clauses"},
	} {
		d := valid()[KindPurchaseOrderDocumentTemplate]
		c.edit(d.PurchaseOrderDocumentTemplate)
		if got := code(save(KindPurchaseOrderDocumentTemplate, d).Validate()); got != c.want {
			t.Errorf("%+v: %s, want %s", *d.PurchaseOrderDocumentTemplate, got, c.want)
		}
	}
	if need, may := PurchaseOrderDocumentSectionsFor("purchase-text/9"); need != nil || may != nil {
		t.Fatal("an unknown renderer has no sections")
	}
	if !KindImplemented(KindPurchaseOrderDocumentTemplate) || kinds[26] != KindPurchaseOrderDocumentTemplate {
		t.Fatal("purchase_order_document_template is the twenty-seventh kind")
	}
}
