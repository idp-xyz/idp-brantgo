//go:build integration

package bootstrap_test

import (
	"strings"
	"testing"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
)

// Apparel plugin design 5.1 rule 1 and ADR-BR-EXT-003 (APP-T04's first clause; the review of unit C,
// point 3) on PostgreSQL 16: a document has one profile and every line inherits it. A line of an
// apparel inquiry whose SKU is no cell of a confirmed apparel style, and a line of a generic inquiry
// whose SKU is a cell of one, is 422 DOCUMENT_PROFILE_MISMATCH at that line with the instruction to
// split; so is a line of a generic quote. Before this unit INQ took any SKU into an inquiry of any
// profile, and a generic document could sell the SKU of an apparel style without its sample
// approval, its cost BOM and its validation.

// inquiry is a draft of profile for customer.1 with one line per SKU, 10 PCS each.
func (q *trdWorld) inquiry(id, profile string, expected int64, skus ...string) inqapi.SaveRfq {
	cmd := inqapi.SaveRfq{IdempotencyKey: q.key(), RfqID: id, ExpectedVersion: expected, CustomerID: "customer.1", ContactID: "contact.1",
		SourceIDs: []string{"src.1"}, UnresolvedFields: []string{}, DocumentProfile: profile}
	for i, sku := range skus {
		cmd.Lines = append(cmd.Lines, inqapi.RfqLine{LineID: "L" + string(rune('1'+i)), SkuID: sku, Quantity: "10", UOM: "PCS", SourceID: "src.1",
			Locator: "第1段"})
	}
	return cmd
}

// mixes requires err to be the refusal of a line that does not belong on the document.
func mixes(t *testing.T, what string, err error, at string) {
	t.Helper()
	if code(err) != plugin.CodeDocumentProfileMismatch || path(err) != at || reason(err) != "Split the documents by document profile" {
		t.Fatalf("%s: %s at %s (%s), want DOCUMENT_PROFILE_MISMATCH at %s", what, code(err), path(err), reason(err), at)
	}
}

// styled confirms a style of profile holding sku as its one cell.
func (q *trdWorld) styled(id, code, profile, sku string) {
	q.t.Helper()
	style := styleTech("RED", "M", sku)
	style.IdempotencyKey, style.ItemID, style.StyleCode, style.DocumentProfile = q.key(), id, code, profile
	saved, err := q.c.CAT.SaveItem(q.author, style)
	q.must(err)
	_, err = q.c.CAT.ConfirmItem(q.reviewer, catapi.ConfirmItem{IdempotencyKey: q.key(), ItemID: id, ExpectedVersion: saved.RowVersion, Revision: 1,
		EvidenceIDs: []string{"src.1"}})
	q.must(err)
}

func TestALineBelongsOnADocumentOfItsStylesProfile(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	q.apparelBasis() // apparelSKU is the red M cell of the apparel style ST01
	for _, sku := range []string{"sku.plain", "sku.gen", "sku.late"} {
		q.sku(q.author, sku, true, "src.1")
	}
	q.styled("item.gen", "GEN", catapi.ProfileGeneric, "sku.gen")

	// An apparel inquiry takes cells of a confirmed apparel style and nothing else.
	_, err := q.c.INQ.SaveRfq(q.author, q.inquiry("rfq.a.mixed", "apparel", 0, apparelSKU, "sku.plain"))
	mixes(t, "an apparel inquiry with a SKU of no style", err, "/args/lines/1/sku_id")
	_, err = q.c.INQ.SaveRfq(q.author, q.inquiry("rfq.a.gen", "apparel", 0, "sku.gen", apparelSKU))
	mixes(t, "an apparel inquiry with a SKU of a generic style", err, "/args/lines/0/sku_id")
	apparel, err := q.c.INQ.SaveRfq(q.author, q.inquiry("rfq.a", "apparel", 0, apparelSKU))
	q.must(err)
	_, err = q.confirm(q.author, "rfq.a", apparel.RowVersion, "src.1")
	q.must(err)

	// A generic inquiry takes no cell of an apparel style; a SKU of no style or of a generic one is its own.
	_, err = q.c.INQ.SaveRfq(q.author, q.inquiry("rfq.g.mixed", "", 0, "sku.plain", apparelSKU))
	mixes(t, "a generic inquiry with a SKU of an apparel style", err, "/args/lines/1/sku_id")
	generic, err := q.c.INQ.SaveRfq(q.author, q.inquiry("rfq.g", "generic", 0, "sku.plain", "sku.gen"))
	q.must(err)
	_, err = q.confirm(q.author, "rfq.g", generic.RowVersion, "src.1")
	q.must(err)
	for _, id := range []string{"rfq.a.mixed", "rfq.a.gen", "rfq.g.mixed"} {
		if _, err = q.c.INQ.GetRfq(q.author, id); code(err) != "NOT_FOUND" {
			t.Fatalf("the refused inquiry %s: %s", id, code(err))
		}
	}

	// At the confirmation: sku.late was of no style when the generic draft was saved, and is a cell of
	// an apparel style when the inquiry is to become ready.
	late, err := q.c.INQ.SaveRfq(q.author, q.inquiry("rfq.late", "", 0, "sku.late"))
	q.must(err)
	q.styled("item.late", "LATE", catapi.ProfileApparel, "sku.late")
	_, err = q.confirm(q.author, "rfq.late", late.RowVersion, "src.1")
	mixes(t, "the confirmation of a generic inquiry whose SKU became a cell of an apparel style", err, "/args/lines/0/sku_id")
	if v, err := q.c.INQ.GetRfq(q.author, "rfq.late"); err != nil || v.Status != inqapi.StatusDraft {
		t.Fatalf("the inquiry after the refused confirmation: %+v %v", v.Status, err)
	}
}

// The quote asks again (TRD, freeze and activation): the SKU of the world's generic inquiry rfq.1
// becomes a cell of an apparel style after the inquiry was confirmed. A generic quote that was
// approved before is not activated, and a draft is not frozen: DOCUMENT_PROFILE_MISMATCH at the
// line's sku_ref. (An apparel quote's lines are judged by quote.validate.v1, APP-VAL-01.)
func TestAGenericQuoteDoesNotSellTheSKUOfAnApparelStyle(t *testing.T) {
	q := newTrdWorld(t)
	_, approved := q.approved("quote.before")
	q.drafted("quote.draft")
	// Until then the generic quote freezes as it always did.
	q.frozenQuote("quote.frozen")
	q.styled("item.one", "ONE", catapi.ProfileApparel, "sku.1")

	_, err := q.freezeQuote(q.author, "quote.draft", 1, 1)
	mixes(t, "the freeze of a generic quote whose SKU is a cell of an apparel style", err, "/args/data/lines/0/sku_ref")
	_, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.before", approved.RowVersion, 1, "approval.quote.before"))
	mixes(t, "the activation of a generic quote whose SKU is a cell of an apparel style", err, "/data/lines/0/sku_ref")
	if v := q.getQuote("quote.before"); v.ActiveRevision != 0 {
		t.Fatalf("quote.before is active at revision %d", v.ActiveRevision)
	}
}

// ADR-BR-EXT-003 (the review of unit s7-04): the profile of an inquiry is set when it is first saved
// and never after. A later rfq.save_draft that states another profile — or none, which is generic,
// on an apparel inquiry — is DOCUMENT_PROFILE_MISMATCH at /args/document_profile and leaves the
// inquiry as it was; before, the save overwrote the profile, and everything downstream of an
// apparel draft an agent saved without a profile ran generic. A save that restates the profile, and
// one that states none on a generic inquiry, goes on as before. The table refuses the change too.
func TestTheProfileOfAnInquiryIsSetAtItsFirstSave(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	draft := func(id, profile string, expected int64) inqapi.SaveRfq {
		return inqapi.SaveRfq{IdempotencyKey: q.key(), RfqID: id, ExpectedVersion: expected, DocumentProfile: profile,
			Lines: []inqapi.RfqLine{{LineID: "L1", RequestedItem: "待核实成衣"}}}
	}
	fixed := func(what string, err error, stored, stated string) {
		t.Helper()
		if code(err) != plugin.CodeDocumentProfileMismatch || path(err) != "/args/document_profile" ||
			!strings.Contains(reason(err), "first saved as "+stored+" and this save states "+stated) ||
			!strings.Contains(reason(err), "does not change; a new inquiry is needed") {
			t.Fatalf("%s: %s at %s (%s)", what, code(err), path(err), reason(err))
		}
	}
	profile := func(id string) string {
		v, err := q.c.INQ.GetRfq(q.author, id)
		q.must(err)
		return v.DocumentProfile
	}

	apparel, err := q.c.INQ.SaveRfq(q.author, draft("rfq.apparel", "apparel", 0))
	q.must(err)
	_, err = q.c.INQ.SaveRfq(q.author, draft("rfq.apparel", "", apparel.RowVersion))
	fixed("a save that states no profile on an apparel inquiry", err, "apparel", "generic")
	_, err = q.c.INQ.SaveRfq(q.author, draft("rfq.apparel", "generic", apparel.RowVersion))
	fixed("a save that states generic on an apparel inquiry", err, "apparel", "generic")
	if v, err := q.c.INQ.GetRfq(q.author, "rfq.apparel"); err != nil || v.DocumentProfile != "apparel" || v.RowVersion != apparel.RowVersion {
		t.Fatalf("the apparel inquiry after the refused saves: %+v %v", v, err)
	}
	again, err := q.c.INQ.SaveRfq(q.author, draft("rfq.apparel", "apparel", apparel.RowVersion))
	if err != nil || profile("rfq.apparel") != "apparel" {
		t.Fatalf("a save that restates apparel: %v", err)
	}

	generic, err := q.c.INQ.SaveRfq(q.author, draft("rfq.generic", "", 0))
	q.must(err)
	_, err = q.c.INQ.SaveRfq(q.author, draft("rfq.generic", "apparel", generic.RowVersion))
	fixed("a save that states apparel on a generic inquiry", err, "generic", "apparel")
	// An existing generic client states no profile, or generic: both go on.
	second, err := q.c.INQ.SaveRfq(q.author, draft("rfq.generic", "", generic.RowVersion))
	q.must(err)
	if _, err = q.c.INQ.SaveRfq(q.author, draft("rfq.generic", "generic", second.RowVersion)); err != nil || profile("rfq.generic") != "generic" {
		t.Fatalf("a generic inquiry saved again without a profile and as generic: %v", err)
	}

	// The table: the application role cannot change the profile of a draft either.
	for id, to := range map[string]string{"rfq.apparel": "generic", "rfq.generic": "apparel"} {
		if err = q.exec("company.A", `UPDATE brant_inq.customer_rfq SET document_profile = '`+to+`' WHERE rfq_id = '`+id+`'`); err == nil ||
			!strings.Contains(err.Error(), "document_profile does not change") {
			t.Fatalf("the table let %s become %s: %v", id, to, err)
		}
	}
	_ = again
}
