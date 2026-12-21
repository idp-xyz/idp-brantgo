//go:build integration

package bootstrap_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// taxListFixture is the purchase invoices, tax refund cases and opening refund material of the tax list tests and of
// their schema test (unit ui-reads-c, the page 退税与进项发票), in the invoice world (newInvoiceWorld: the purchaser,
// the tax specialists tax.1 and tax.2, the agent, POL's CNY and export tax policies, FUL's export lots in memory).
// Every quantity and amount is synthetic; nothing is a tax conclusion. In the order they were last changed, oldest
// first:
//
//	invoices  imp (SYNL0001, a candidate of supplier.x issued 2026-11-01: imported), rej (SYNL0002 of 2026-11-05,
//	          rejected), blue (SYNL0003 of 2026-11-10, matched to commitment.1) and red (SYNL0004, the red invoice
//	          that reverses all of it: blue is reversed), plain (SYNL0005, a digital special invoice of 2026-11-20,
//	          1,000 PCS, whose candidate misread the date as 2026-11-19), open1 and open2 (SYNL0006, SYNL0007, the opening material's)
//	cases     a (export lot lot.ta, exported 40 minutes ago, 100 PCS of plain: expected 500.00, planned 480.00 for
//	          2026-11, submitted, approved 450.00 with 20.00 offset), b (lot.tb, 20 minutes ago, 50 PCS of plain:
//	          expected, no result), c (the opening case of export 223320260001230001, planned 390.00 for 2026-10)
//	openings  bal (TR-REG/0101: open1's balance at the cutoff, 600 consumed), case (TR-REG/0102: case c)
//
// Readers of company.A besides the people who wrote: own (own scope), ann (team scope), none (no cnx.read);
// outside is a reader of company.B.
type taxListFixture struct {
	*invoiceWorld
	own, ann, none, outside, auditor context.Context
	invoices, cases, openings        map[string]string
	exported                         map[string]time.Time
	cutoff                           time.Time
	cnyRef                           *cnxapi.CurrencyRef
}

func newTaxListFixture(t *testing.T) *taxListFixture {
	t.Helper()
	w := &taxListFixture{invoiceWorld: newInvoiceWorld(t), invoices: map[string]string{}, cases: map[string]string{}, openings: map[string]string{},
		exported: map[string]time.Time{}}
	human := func(company, id string, ds authorization.DataScope, team string, permissions []string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: permissions, DataScope: ds, Team: team})
	}
	w.own = human("company.A", "tax.own", "own", "", cnxReaders)
	w.ann = human("company.A", "tax.ann", authorization.DataScopeTeam, "east", cnxReaders)
	w.none = human("company.A", "tax.none", authorization.DataScopeCompany, "", []string{"evd.read"})
	w.outside = human("company.B", "tax.outside", authorization.DataScopeCompany, "", cnxReaders)
	w.auditor = human("company.A", "tax.auditor", authorization.DataScopeCompany, "", []string{cnxapi.PermissionAudit})
	w.cnyRef = &cnxapi.CurrencyRef{ID: w.cny.ConfigID, Revision: w.cny.Revision}
	w.historicPolicy()
	register := w.openingRegister()

	imp := w.facts("SYNL0001", "10")
	imp.IssuedOn, imp.Supplier = "2026-11-01", cnxapi.InvoiceParty{PartyID: "supplier.x", Name: "合成另一供应商（测试）", TaxID: "SUPPLIERX"}
	w.invoices["imp"] = w.imported(w.purchaser, imp).PurchaseInvoiceID
	rej := w.facts("SYNL0002", "10")
	rej.IssuedOn = "2026-11-05"
	r := w.imported(w.purchaser, rej)
	_, err := w.cnx.VerifyInvoice(w.tax, cnxapi.VerifyInvoice{IdempotencyKey: w.key(), PurchaseInvoiceID: r.PurchaseInvoiceID,
		ExpectedVersion: r.RowVersion, Decision: cnxapi.DecisionReject, Reason: "扫描件与原件不符（合成）"})
	w.must(err)
	w.invoices["rej"] = r.PurchaseInvoiceID
	blue := w.facts("SYNL0003", "120")
	w.invoices["blue"] = w.invoice(blue, l1("120")).PurchaseInvoiceID
	redFacts := w.red("SYNL0004", blue)
	red, err := w.cnx.VerifyInvoice(w.tax, w.verifyCmd(w.imported(w.agent, redFacts), redFacts))
	w.must(err)
	w.invoices["red"] = red.PurchaseInvoiceID
	plain := w.facts("SYNL0005", "1000")
	plain.Kind, plain.IssuedOn = cnxapi.InvoiceDigitalSpecial, "2026-11-20"
	misread := plain
	misread.IssuedOn = "2026-11-19" // the candidate misread the issue date; the tax specialist verifies what is printed
	verified, err := w.cnx.VerifyInvoice(w.tax, w.verifyCmd(w.imported(w.purchaser, misread), plain))
	w.must(err)
	w.invoices["plain"] = verified.PurchaseInvoiceID
	w.invoices["open1"] = w.invoice(w.facts("SYNL0006", "1000")).PurchaseInvoiceID
	w.invoices["open2"] = w.invoice(w.facts("SYNL0007", "1000")).PurchaseInvoiceID

	now := time.Now().UTC()
	w.exported["a"], w.exported["b"] = kernel.Instant(now.Add(-40*time.Minute)), kernel.Instant(now.Add(-20*time.Minute))
	w.lot("lot.ta", w.exported["a"], "x1", "100")
	a, err := w.allocate(w.tax, "lot.ta", alloc("t.a1", "x1", w.invoices["plain"], cnxapi.PurposeExportRefund, "100"))
	w.must(err)
	for _, result := range []cnxapi.RecordTaxResult{
		{Stage: cnxapi.TaxExpected, Currency: w.cnyRef, Amount: "500.00", Reason: "按合成口径估计（非税务结论）"},
		{Stage: cnxapi.TaxPlanned, Currency: w.cnyRef, Amount: "480.00", TaxPeriod: "2026-11",
			Review: &cnxapi.ProfessionalReview{Reviewer: "合成税务师（测试）", EvidenceIDs: []string{w.review}}},
		{Stage: cnxapi.TaxSubmitted, ExternalReference: "SB-L-0001", EvidenceIDs: []string{w.receipt}},
		{Stage: cnxapi.TaxApproved, Currency: w.cnyRef, Amount: "450.00", OffsetAmount: "20.00", ResultText: "合成核准通知（测试数据）",
			EvidenceIDs: []string{w.receipt}},
	} {
		a, err = w.record(w.tax, a, result)
		w.must(err)
	}
	w.cases["a"] = a.CaseID
	w.lot("lot.tb", w.exported["b"], "x1", "50")
	b, err := w.allocate(w.agent, "lot.tb", alloc("t.b1", "x1", w.invoices["plain"], cnxapi.PurposeExportRefund, "50"))
	w.must(err)
	w.cases["b"] = b.CaseID

	w.cutoff = kernel.Instant(now.Add(-10 * 24 * time.Hour).Truncate(time.Second))
	_, err = w.opening(balanceOpening("op.bal", "TR-REG/0101", w.invoices["open1"], w.cutoff, register, cnxapi.PurposeExportRefund, "600",
		cnxapi.PurposeExportExemption, "0"))
	w.must(err)
	w.openings["bal"] = "op.bal"
	planned := cnxapi.OpeningPosition{Stage: cnxapi.TaxPlanned, Currency: w.cnyRef, Amount: "390.00", TaxPeriod: "2026-10",
		Review: &cnxapi.ProfessionalReview{Reviewer: "合成税务师（测试）", EvidenceIDs: []string{w.review}}}
	oc, err := w.opening(caseOpening("op.case", "TR-REG/0102", "223320260001230001", w.cutoff, register, w.invoices["open2"], "300", planned))
	w.must(err)
	w.openings["case"], w.cases["c"], w.exported["c"] = "op.case", oc.CaseID, w.cutoff.AddDate(0, 0, -30)
	return w
}

func (w *taxListFixture) ids(of map[string]string, names ...string) []string {
	out := []string{}
	for _, n := range names {
		out = append(out, of[n])
	}
	return out
}

func (w *taxListFixture) callers() []listCaller {
	return append([]listCaller{{"the tax specialist", w.tax}, {"another tax specialist", w.tax2}, {"the purchaser", w.purchaser},
		{"the agent", w.agent}, {"an own-scope reader", w.own}, {"a team-scope reader", w.ann}, {"another company", w.outside}},
		otherCallers(w.world, "cnx", cnxReaders)...)
}

// companyWide fails unless list answers every caller of company.A whole, in order, and the callers of another company
// and another tenant nothing.
func (w *taxListFixture) companyWide(what string, list func(context.Context) []string, whole []string) {
	w.t.Helper()
	for _, c := range w.callers() {
		want := whole
		if c.name == "another company" || c.name == "another tenant" {
			want = []string{}
		}
		if got := list(c.ctx); !slices.Equal(got, want) {
			w.t.Errorf("%s: %s lists %v, want %v (most recently changed first)", what, c.name, got, want)
		}
	}
}

func cnxInvoiceIDs(p cnxapi.InvoicePage) []string {
	out := []string{}
	for _, e := range p.PurchaseInvoices {
		out = append(out, e.PurchaseInvoiceID)
	}
	return out
}

func cnxTaxCaseIDs(p cnxapi.TaxCasePage) []string {
	out := []string{}
	for _, e := range p.TaxRefundCases {
		out = append(out, e.CaseID)
	}
	return out
}

func cnxOpeningIDs(p cnxapi.TaxOpeningPage) []string {
	out := []string{}
	for _, e := range p.TaxOpenings {
		out = append(out, e.OpeningID)
	}
	return out
}

// purchase_invoice.list (GET /cnx/purchase_invoices), brought into the pattern of the list reads for the page
// 退税与进项发票: a page of the company's purchase invoices, most recently changed first. An invoice is the company's,
// as purchase_invoice.get decides: every reader of the company is listed all of them, another company or tenant none.
// An entry states what the read by ID shows of the invoice's facts — the verified ones once verified, the candidate
// before — with the commitments its matches name and its reversal links. Each filter narrows, the cursor pages while an
// invoice is decided and one is imported, a refused query is audited, and a caller without cnx.read is refused.
func TestTheInvoiceListFollowsTheReadByID(t *testing.T) {
	w := newTaxListFixture(t)
	list := func(ctx context.Context, q cnxapi.InvoiceListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.cnx.ListInvoices, q, cnxInvoiceIDs)
	}
	all := func(ctx context.Context) []string { return list(ctx, cnxapi.InvoiceListQuery{}) }
	whole := w.ids(w.invoices, "open2", "open1", "plain", "red", "blue", "rej", "imp")
	sameSight(t, "purchase invoice", w.callers(), whole, all, func(ctx context.Context, id string) error {
		_, err := w.cnx.GetInvoice(ctx, id)
		return err
	})
	w.companyWide("purchase invoices", all, whole)

	// Every entry states what the read by ID shows.
	page, err := w.cnx.ListInvoices(w.own, cnxapi.InvoiceListQuery{})
	w.must(err)
	for _, e := range page.PurchaseInvoices {
		v, err := w.cnx.GetInvoice(w.own, e.PurchaseInvoiceID)
		w.must(err)
		f := v.Candidate
		if v.Verified != nil {
			f = *v.Verified
		}
		commitments := []string{}
		for _, m := range v.Matches {
			if !slices.Contains(commitments, m.CommitmentID) {
				commitments = append(commitments, m.CommitmentID)
			}
		}
		slices.Sort(commitments)
		if e.Status != v.Status || e.Verified != (v.Verified != nil) || e.Kind != f.Kind || e.Colour != f.Colour || e.Number != f.Number ||
			e.IssuedOn != f.IssuedOn || e.Supplier != f.Supplier || e.CurrencyCode != f.CurrencyCode || e.MinorUnits != f.MinorUnits ||
			e.NetTotal != f.NetTotal || e.TaxTotal != f.TaxTotal || e.GrossTotal != f.GrossTotal || e.Lines != len(f.Lines) ||
			!slices.Equal(e.CommitmentIDs, commitments) || e.ReversesInvoiceID != v.ReversesInvoiceID || e.ReversedByID != v.ReversedByID ||
			e.RowVersion != v.RowVersion || e.ImportedBy != v.ImportedBy || !e.ImportedAt.Equal(v.ImportedAt) || e.Decision != v.Decision ||
			e.DecidedBy != v.DecidedBy || !e.DecidedAt.Equal(v.DecidedAt) || e.UpdatedAt.Before(e.ImportedAt) {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}
	entry := map[string]cnxapi.InvoiceEntry{}
	for _, e := range page.PurchaseInvoices {
		entry[e.PurchaseInvoiceID] = e
	}
	if e := entry[w.invoices["imp"]]; e.Status != cnxapi.InvoiceImported || e.Verified || e.Supplier.PartyID != "supplier.x" || e.Decision != "" ||
		!e.DecidedAt.IsZero() || e.CurrencyCode != "CNY" || e.MinorUnits != 2 || e.GrossTotal != "56.50" || len(e.CommitmentIDs) != 0 {
		t.Errorf("imp, a candidate: %+v", e)
	}
	if e := entry[w.invoices["rej"]]; e.Status != cnxapi.InvoiceRejected || e.Verified || e.Decision != cnxapi.DecisionReject || e.DecidedBy.ID != "tax.1" {
		t.Errorf("rej: %+v", e)
	}
	if e := entry[w.invoices["blue"]]; e.Status != cnxapi.InvoiceReversed || !e.Verified || e.ReversedByID != w.invoices["red"] ||
		!slices.Equal(e.CommitmentIDs, []string{"commitment.1"}) || e.RowVersion != 3 {
		t.Errorf("blue, reversed: %+v", e)
	}
	if e := entry[w.invoices["red"]]; e.Status != cnxapi.InvoiceVerified || e.Colour != cnxapi.ColourRed || e.ReversesInvoiceID != w.invoices["blue"] ||
		e.ImportedBy.Kind != kernel.ActorAI {
		t.Errorf("red: %+v", e)
	}
	if e := entry[w.invoices["plain"]]; e.Kind != cnxapi.InvoiceDigitalSpecial || e.NetTotal != "5000.00" || e.TaxTotal != "650.00" ||
		e.GrossTotal != "5650.00" || e.Lines != 1 {
		t.Errorf("plain: %+v", e)
	}

	// Each filter narrows.
	for _, x := range []struct {
		q    cnxapi.InvoiceListQuery
		want []string
	}{
		{cnxapi.InvoiceListQuery{Status: cnxapi.InvoiceImported}, w.ids(w.invoices, "imp")},
		{cnxapi.InvoiceListQuery{Status: cnxapi.InvoiceRejected}, w.ids(w.invoices, "rej")},
		{cnxapi.InvoiceListQuery{Status: cnxapi.InvoiceReversed}, w.ids(w.invoices, "blue")},
		{cnxapi.InvoiceListQuery{Status: cnxapi.InvoiceVerified}, w.ids(w.invoices, "open2", "open1", "plain", "red")},
		{cnxapi.InvoiceListQuery{Kind: cnxapi.InvoiceDigitalSpecial}, w.ids(w.invoices, "plain")},
		{cnxapi.InvoiceListQuery{Kind: cnxapi.InvoiceOrdinaryVAT}, []string{}},
		{cnxapi.InvoiceListQuery{Colour: cnxapi.ColourRed}, w.ids(w.invoices, "red")},
		{cnxapi.InvoiceListQuery{SupplierID: "supplier.x"}, w.ids(w.invoices, "imp")},
		{cnxapi.InvoiceListQuery{SupplierID: "supplier.1"}, w.ids(w.invoices, "open2", "open1", "plain", "red", "blue", "rej")},
		{cnxapi.InvoiceListQuery{Number: "SYNL0003"}, w.ids(w.invoices, "blue")},
		{cnxapi.InvoiceListQuery{Number: "SYNL"}, []string{}},
		{cnxapi.InvoiceListQuery{CommitmentID: "commitment.1"}, w.ids(w.invoices, "blue")},
		{cnxapi.InvoiceListQuery{CommitmentID: "commitment.9"}, []string{}},
		{cnxapi.InvoiceListQuery{From: "2026-11-10"}, w.ids(w.invoices, "open2", "open1", "plain", "red", "blue")},
		{cnxapi.InvoiceListQuery{Until: "2026-11-10"}, w.ids(w.invoices, "rej", "imp")},
		{cnxapi.InvoiceListQuery{From: "2026-11-20", Until: "2026-11-21"}, w.ids(w.invoices, "plain")},
		// The verified facts, not the candidate's misread date.
		{cnxapi.InvoiceListQuery{From: "2026-11-19", Until: "2026-11-20"}, []string{}},
		{cnxapi.InvoiceListQuery{From: "2026-11-02", Until: "2026-11-05"}, []string{}},
		{cnxapi.InvoiceListQuery{Search: "synl0004"}, w.ids(w.invoices, "red")},
		{cnxapi.InvoiceListQuery{Search: "另一供应商"}, w.ids(w.invoices, "imp")},
		{cnxapi.InvoiceListQuery{Search: strings.ToUpper(w.invoices["rej"])}, w.ids(w.invoices, "rej")},
		{cnxapi.InvoiceListQuery{Search: "SYNL_"}, []string{}},
		{cnxapi.InvoiceListQuery{Status: cnxapi.InvoiceReversed, Kind: cnxapi.InvoiceSpecialVAT, Colour: cnxapi.ColourBlue, SupplierID: "supplier.1",
			Number: "SYNL0003", CommitmentID: "commitment.1", From: "2026-11-10", Until: "2026-11-11", Search: "synl"}, w.ids(w.invoices, "blue")},
	} {
		if got := list(w.tax2, x.q); !slices.Equal(got, x.want) {
			t.Errorf("%+v lists %v, want %v", x.q, got, x.want)
		}
	}

	// Paging: one at a time to the end, while an invoice not yet met is decided and a new one is imported.
	first, err := w.cnx.ListInvoices(w.tax2, cnxapi.InvoiceListQuery{Limit: 1})
	w.must(err)
	if got := cnxInvoiceIDs(first); !slices.Equal(got, w.ids(w.invoices, "open2")) || first.Next == "" {
		t.Fatalf("the first page %v, next %q", got, first.Next)
	}
	imp, err := w.cnx.GetInvoice(w.tax, w.invoices["imp"])
	w.must(err)
	_, err = w.cnx.VerifyInvoice(w.tax, cnxapi.VerifyInvoice{IdempotencyKey: w.key(), PurchaseInvoiceID: imp.PurchaseInvoiceID,
		ExpectedVersion: imp.RowVersion, Decision: cnxapi.DecisionReject, Reason: "供应商不符（合成）"})
	w.must(err)
	w.invoices["new"] = w.imported(w.purchaser, w.facts("SYNL0008", "10")).PurchaseInvoiceID
	met, next := cnxInvoiceIDs(first), first.Next
	for next != "" {
		p, err := w.cnx.ListInvoices(w.tax2, cnxapi.InvoiceListQuery{Limit: 1, After: next})
		w.must(err)
		if len(p.PurchaseInvoices) != 1 {
			t.Fatalf("a page of %d after %q", len(p.PurchaseInvoices), next)
		}
		met, next = append(met, cnxInvoiceIDs(p)...), p.Next
	}
	if want := w.ids(w.invoices, "open2", "open1", "plain", "red", "blue", "rej"); !slices.Equal(met, want) {
		t.Errorf("paging met %v, want %v (imp changed, new is new: both are before the first page now)", met, want)
	}
	if got, want := all(w.own), w.ids(w.invoices, "new", "imp", "open2", "open1", "plain", "red", "blue", "rej"); !slices.Equal(got, want) {
		t.Errorf("after the changes the list is %v, want %v", got, want)
	}

	// Refusals, each audited; a caller without cnx.read.
	bad := []cnxapi.InvoiceListQuery{{Status: "matched"}, {Kind: "vat"}, {Colour: "green"}, {SupplierID: "-s"}, {Number: "SYN 1"}, {CommitmentID: "c/1"},
		{From: "2026-11-01T00:00:00Z"}, {Until: "2026-02-30"}, {From: "2026-11-02", Until: "2026-11-02"}, {Search: " "}, {After: "x"},
		{Limit: kernel.MaxListPage + 1}}
	for _, q := range bad {
		if _, err = w.cnx.ListInvoices(w.tax2, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = w.cnx.ListInvoices(w.none, cnxapi.InvoiceListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	cnxRefusedAndAudited(t, w.cnx, w.auditor, cnxapi.CommandInvoices, len(bad))
}

// tax_refund_case.list (GET /cnx/tax_refund_cases), brought into the pattern of the list reads for the page
// 退税与进项发票: a page of the company's tax refund cases, most recently changed first; company-wide as
// tax_refund_case.get is. An entry states what the read by ID shows of the case and the amounts its results state,
// stage by stage (no difference). Each filter narrows, the cursor pages while a case records a result and one is
// opened, a refused query is audited, and a caller without cnx.read is refused.
func TestTheTaxCaseListFollowsTheReadByID(t *testing.T) {
	w := newTaxListFixture(t)
	list := func(ctx context.Context, q cnxapi.TaxCaseListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.cnx.ListTaxCases, q, cnxTaxCaseIDs)
	}
	all := func(ctx context.Context) []string { return list(ctx, cnxapi.TaxCaseListQuery{}) }
	whole := w.ids(w.cases, "c", "b", "a")
	sameSight(t, "tax refund case", w.callers(), whole, all, func(ctx context.Context, id string) error {
		_, err := w.cnx.GetTaxCase(ctx, id)
		return err
	})
	w.companyWide("tax refund cases", all, whole)

	page, err := w.cnx.ListTaxCases(w.ann, cnxapi.TaxCaseListQuery{})
	w.must(err)
	for _, e := range page.TaxRefundCases {
		v, err := w.cnx.GetTaxCase(w.ann, e.CaseID)
		w.must(err)
		period := ""
		for _, r := range v.Results {
			if r.Stage == cnxapi.TaxPlanned {
				period = r.TaxPeriod
			}
		}
		a := v.Amounts
		if e.ExportLotID != v.ExportLotID || e.Attempt != v.Attempt || e.OrderID != v.OrderID || !e.ExportedAt.Equal(v.ExportedAt) ||
			e.Opening != (v.Opening != nil) || e.PolicyID != v.Policy.PolicyID || e.PolicyRevision != v.Policy.Revision ||
			e.RefundMethod != v.Policy.RefundMethod || e.Status != v.Status || e.RowVersion != v.RowVersion || e.TaxPeriod != period ||
			!reflect.DeepEqual(e.Amounts, cnxapi.TaxCaseStageAmounts{CurrencyCode: a.CurrencyCode, MinorUnits: a.MinorUnits, ExpectedMinor: a.ExpectedMinor, PlannedMinor: a.PlannedMinor,
				ApprovedMinor: a.ApprovedMinor, OffsetMinor: a.OffsetMinor, ReceivedMinor: a.ReceivedMinor}) || e.Allocations != len(v.Allocations) ||
			e.OpenedBy != v.OpenedBy || !e.OpenedAt.Equal(v.OpenedAt) || e.UpdatedAt.Before(e.OpenedAt) {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}
	entry := map[string]cnxapi.TaxCaseEntry{}
	for _, e := range page.TaxRefundCases {
		entry[e.CaseID] = e
	}
	two := 2
	if e := entry[w.cases["a"]]; e.Status != cnxapi.TaxApproved || e.TaxPeriod != "2026-11" || !reflect.DeepEqual(e.Amounts, cnxapi.TaxCaseStageAmounts{
		CurrencyCode: "CNY", MinorUnits: &two, ExpectedMinor: "50000", PlannedMinor: "48000", ApprovedMinor: "45000", OffsetMinor: "2000"}) || e.Allocations != 1 ||
		e.Opening || e.ExportLotID != "lot.ta" || e.OrderID != "order.1" || e.RowVersion != 5 || !e.ExportedAt.Equal(w.exported["a"]) {
		t.Errorf("a, approved: %+v", e)
	}
	if e := entry[w.cases["b"]]; e.Status != cnxapi.TaxExpected || e.TaxPeriod != "" || !reflect.DeepEqual(e.Amounts, cnxapi.TaxCaseStageAmounts{}) ||
		e.OpenedBy.Kind != kernel.ActorAI || !e.UpdatedAt.Equal(e.OpenedAt) {
		t.Errorf("b, expected: %+v", e)
	}
	if e := entry[w.cases["c"]]; e.Status != cnxapi.TaxPlanned || !e.Opening || e.TaxPeriod != "2026-10" || e.Amounts.PlannedMinor != "39000" ||
		e.Amounts.MinorUnits == nil || *e.Amounts.MinorUnits != 2 ||
		e.PolicyID != "export.tax.hist" || e.ExportLotID != "223320260001230001" || e.OrderID != "" {
		t.Errorf("c, the opening case: %+v", e)
	}

	middle := kernel.FormatTimestamp(w.exported["a"].Add(10 * time.Minute))
	for _, x := range []struct {
		q    cnxapi.TaxCaseListQuery
		want []string
	}{
		{cnxapi.TaxCaseListQuery{Status: cnxapi.TaxApproved}, w.ids(w.cases, "a")},
		{cnxapi.TaxCaseListQuery{Status: cnxapi.TaxExpected}, w.ids(w.cases, "b")},
		{cnxapi.TaxCaseListQuery{Status: cnxapi.TaxPlanned}, w.ids(w.cases, "c")},
		{cnxapi.TaxCaseListQuery{Status: cnxapi.TaxRejected}, []string{}},
		{cnxapi.TaxCaseListQuery{ExportLotID: "lot.tb"}, w.ids(w.cases, "b")},
		{cnxapi.TaxCaseListQuery{ExportLotID: "223320260001230001"}, w.ids(w.cases, "c")},
		{cnxapi.TaxCaseListQuery{OrderID: "order.1"}, w.ids(w.cases, "b", "a")},
		{cnxapi.TaxCaseListQuery{OrderID: "order.none"}, []string{}},
		{cnxapi.TaxCaseListQuery{TaxPeriod: "2026-11"}, w.ids(w.cases, "a")},
		{cnxapi.TaxCaseListQuery{TaxPeriod: "2026-10"}, w.ids(w.cases, "c")},
		{cnxapi.TaxCaseListQuery{TaxPeriod: "2026-12"}, []string{}},
		{cnxapi.TaxCaseListQuery{From: middle}, w.ids(w.cases, "b")},
		{cnxapi.TaxCaseListQuery{Until: middle}, w.ids(w.cases, "c", "a")},
		{cnxapi.TaxCaseListQuery{From: kernel.FormatTimestamp(w.exported["a"]), Until: middle}, w.ids(w.cases, "a")},
		{cnxapi.TaxCaseListQuery{Search: "LOT.T"}, w.ids(w.cases, "b", "a")},
		{cnxapi.TaxCaseListQuery{Search: "1230001"}, w.ids(w.cases, "c")},
		{cnxapi.TaxCaseListQuery{Search: "lot_t"}, []string{}},
		{cnxapi.TaxCaseListQuery{Status: cnxapi.TaxApproved, ExportLotID: "lot.ta", OrderID: "order.1", TaxPeriod: "2026-11", Until: middle, Search: "ta"},
			w.ids(w.cases, "a")},
	} {
		if got := list(w.tax2, x.q); !slices.Equal(got, x.want) {
			t.Errorf("%+v lists %v, want %v", x.q, got, x.want)
		}
	}

	// Paging while a case not yet met records a result and a new one is opened.
	first, err := w.cnx.ListTaxCases(w.tax2, cnxapi.TaxCaseListQuery{Limit: 1})
	w.must(err)
	if got := cnxTaxCaseIDs(first); !slices.Equal(got, w.ids(w.cases, "c")) || first.Next == "" {
		t.Fatalf("the first page %v, next %q", got, first.Next)
	}
	bv := w.taxCase(w.cases["b"])
	_, err = w.record(w.tax, cnxapi.TaxCaseReceipt{Receipt: cnxapi.Receipt{RowVersion: bv.RowVersion}, CaseID: bv.CaseID},
		cnxapi.RecordTaxResult{Stage: cnxapi.TaxExpected, Currency: w.cnyRef, Amount: "240.00", Reason: "按合成口径估计（非税务结论）"})
	w.must(err)
	w.lot("lot.tc", time.Now().UTC().Add(-5*time.Minute), "x1", "10")
	n, err := w.allocate(w.tax, "lot.tc", alloc("t.c1", "x1", w.invoices["plain"], cnxapi.PurposeExportRefund, "10"))
	w.must(err)
	w.cases["new"] = n.CaseID
	met, next := cnxTaxCaseIDs(first), first.Next
	for next != "" {
		p, err := w.cnx.ListTaxCases(w.tax2, cnxapi.TaxCaseListQuery{Limit: 1, After: next})
		w.must(err)
		if len(p.TaxRefundCases) != 1 {
			t.Fatalf("a page of %d after %q", len(p.TaxRefundCases), next)
		}
		met, next = append(met, cnxTaxCaseIDs(p)...), p.Next
	}
	if want := w.ids(w.cases, "c", "a"); !slices.Equal(met, want) {
		t.Errorf("paging met %v, want %v", met, want)
	}
	if got, want := all(w.own), w.ids(w.cases, "new", "b", "c", "a"); !slices.Equal(got, want) {
		t.Errorf("after the changes the list is %v, want %v", got, want)
	}

	bad := []cnxapi.TaxCaseListQuery{{Status: cnxapi.TaxEvidenceRolledBack}, {ExportLotID: "a b"}, {OrderID: "-o"}, {TaxPeriod: "2026-13"},
		{From: "2026-12-01"}, {From: middle, Until: middle}, {Search: "\t"}, {After: "x"}, {Limit: -1}}
	for _, q := range bad {
		if _, err = w.cnx.ListTaxCases(w.tax2, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = w.cnx.ListTaxCases(w.none, cnxapi.TaxCaseListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	cnxRefusedAndAudited(t, w.cnx, w.auditor, cnxapi.CommandTaxCases, len(bad))
}

// tax_opening.list (GET /cnx/tax_openings), brought into the pattern of the list reads for the page 退税与进项发票: a
// page of the company's opening items, most recently recorded first (an item never changes); company-wide as
// tax_opening.get is. Each entry is the item as the read by ID shows it now. Each filter narrows, the cursor pages
// while an item is recorded, a refused query is audited, and a caller without cnx.read is refused.
func TestTheOpeningListFollowsTheReadByID(t *testing.T) {
	w := newTaxListFixture(t)
	list := func(ctx context.Context, q cnxapi.TaxOpeningListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.cnx.ListTaxOpenings, q, cnxOpeningIDs)
	}
	all := func(ctx context.Context) []string { return list(ctx, cnxapi.TaxOpeningListQuery{}) }
	whole := w.ids(w.openings, "case", "bal")
	sameSight(t, "opening item", w.callers(), whole, all, func(ctx context.Context, id string) error {
		_, err := w.cnx.GetTaxOpening(ctx, id)
		return err
	})
	w.companyWide("opening items", all, whole)

	page, err := w.cnx.ListTaxOpenings(w.own, cnxapi.TaxOpeningListQuery{})
	w.must(err)
	for _, e := range page.TaxOpenings {
		v, err := w.cnx.GetTaxOpening(w.own, e.OpeningID)
		w.must(err)
		if e.CheckedAt.IsZero() || v.CheckedAt.IsZero() {
			t.Errorf("%s: no instant of the read", e.OpeningID)
		}
		e.CheckedAt, v.CheckedAt = time.Time{}, time.Time{}
		if !reflect.DeepEqual(e, v) {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}
	if e := page.TaxOpenings[0]; e.OpeningKind != cnxapi.OpeningRefundCase || e.CaseID != w.cases["c"] || e.Case == nil ||
		e.Position != cnxapi.TaxPlanned || !e.CutoffAt.Equal(w.cutoff) {
		t.Errorf("the opening case's item: %+v", e)
	}
	if e := page.TaxOpenings[1]; e.OpeningKind != cnxapi.OpeningInvoiceBalance || e.PurchaseInvoiceID != w.invoices["open1"] || len(e.Lines) != 2 {
		t.Errorf("the invoice balance: %+v", e)
	}

	cutoff := kernel.FormatTimestamp(w.cutoff)
	for _, x := range []struct {
		q    cnxapi.TaxOpeningListQuery
		want []string
	}{
		{cnxapi.TaxOpeningListQuery{Kind: cnxapi.OpeningInvoiceBalance}, w.ids(w.openings, "bal")},
		{cnxapi.TaxOpeningListQuery{Kind: cnxapi.OpeningRefundCase}, w.ids(w.openings, "case")},
		{cnxapi.TaxOpeningListQuery{CutoffAt: cutoff}, whole},
		{cnxapi.TaxOpeningListQuery{CutoffAt: kernel.FormatTimestamp(w.cutoff.Add(time.Microsecond))}, []string{}},
		{cnxapi.TaxOpeningListQuery{PurchaseInvoiceID: w.invoices["open1"]}, w.ids(w.openings, "bal")},
		{cnxapi.TaxOpeningListQuery{PurchaseInvoiceID: w.invoices["open2"]}, []string{}},
		{cnxapi.TaxOpeningListQuery{CaseID: w.cases["c"]}, w.ids(w.openings, "case")},
		{cnxapi.TaxOpeningListQuery{SourceDocument: "TR-REG/0101"}, w.ids(w.openings, "bal")},
		{cnxapi.TaxOpeningListQuery{SourceDocument: "TR-REG/01"}, []string{}},
		{cnxapi.TaxOpeningListQuery{Search: "tr-reg/0102"}, w.ids(w.openings, "case")},
		{cnxapi.TaxOpeningListQuery{Search: "2233202600012300"}, w.ids(w.openings, "case")},
		{cnxapi.TaxOpeningListQuery{Search: "OP."}, whole},
		{cnxapi.TaxOpeningListQuery{Search: "op_"}, []string{}},
		{cnxapi.TaxOpeningListQuery{Kind: cnxapi.OpeningRefundCase, CutoffAt: cutoff, CaseID: w.cases["c"], SourceDocument: "TR-REG/0102",
			Search: "case"}, w.ids(w.openings, "case")},
	} {
		if got := list(w.tax2, x.q); !slices.Equal(got, x.want) {
			t.Errorf("%+v lists %v, want %v", x.q, got, x.want)
		}
	}

	// Paging: an item recorded between two pages is before the first page and is not met in this pass.
	first, err := w.cnx.ListTaxOpenings(w.tax2, cnxapi.TaxOpeningListQuery{Limit: 1})
	w.must(err)
	if got := cnxOpeningIDs(first); !slices.Equal(got, w.ids(w.openings, "case")) || first.Next == "" {
		t.Fatalf("the first page %v, next %q", got, first.Next)
	}
	open3 := w.invoice(w.facts("SYNL0009", "100")).PurchaseInvoiceID
	_, err = w.opening(balanceOpening("op.new", "TR-REG/0103", open3, w.cutoff, w.openingRegister(), cnxapi.PurposeExportRefund, "10"))
	w.must(err)
	second, err := w.cnx.ListTaxOpenings(w.tax2, cnxapi.TaxOpeningListQuery{Limit: 1, After: first.Next})
	w.must(err)
	if got := cnxOpeningIDs(second); !slices.Equal(got, w.ids(w.openings, "bal")) || second.Next != "" {
		t.Errorf("the second page %v, next %q", got, second.Next)
	}
	if got := all(w.own); !slices.Equal(got, []string{"op.new", "op.case", "op.bal"}) {
		t.Errorf("after the new item the list is %v", got)
	}

	bad := []cnxapi.TaxOpeningListQuery{{Kind: "balance"}, {CutoffAt: "2026-12-01"}, {PurchaseInvoiceID: "a b"}, {CaseID: "-c"},
		{SourceDocument: "TR REG"}, {Search: " "}, {After: "x"}, {Limit: kernel.MaxListPage + 1}}
	for _, q := range bad {
		if _, err = w.cnx.ListTaxOpenings(w.tax2, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = w.cnx.ListTaxOpenings(w.none, cnxapi.TaxOpeningListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	cnxRefusedAndAudited(t, w.cnx, w.auditor, cnxapi.CommandTaxOpenings, len(bad))
}
