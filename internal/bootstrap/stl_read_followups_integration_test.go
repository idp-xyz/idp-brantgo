//go:build integration

package bootstrap_test

import (
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/stl"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
)

// The follow-ups of the settlement reads the workbench's pages found (unit stl-read-followups, owner 2026-12-16).

// srfShippedFrom has FUL show line S1 of confirmed shipment id of order o as shipped does, its goods from purchase
// commitment commitment of supplier: a direct shipment, whose sales statement line records the commitment.
func srfShippedFrom(f *shipmentLines, o stl.Order, id, quantity, payableMinor, commitment, supplier string, at time.Time) {
	f.shipped(o, id, quantity, payableMinor, at)
	f.mu.Lock()
	defer f.mu.Unlock()
	k := stlapi.SettlementSourceRef{ShipmentID: id, LineID: "S1"}
	s := f.lines[k]
	s.Line.CommitmentID, s.Line.SupplierID = commitment, supplier
	f.lines[k] = s
}

// GET /stl/settlement_statements?commitment_id= keeps the purchase statements with a line of the commitment, as its
// contract says and as /stl/payables?commitment_id= does: a sales statement whose line records the commitment its
// goods came from is not kept, with or without a kind, and with kind sales the page is empty. Before the fix the list
// kept st.direct (found on the workbench's copy: a customer statement for uia.pc.1).
func TestTheStatementListFindsOnlyPurchaseStatementsByCommitment(t *testing.T) {
	w := newStlListFixture(t)
	w.orders.mu.Lock()
	sb, ok := w.orders.orders["order.sb"]
	w.orders.mu.Unlock()
	if !ok {
		t.Fatal("the fixture has no order.sb")
	}
	srfShippedFrom(w.ful, sb, "shipment.direct", "1", "1000", "commitment.sb", "supplier.sb", time.Now().Add(-3*time.Hour))
	_, err := w.stl.ConfirmSettlement(w.lead, salesCmd(w.key(), "st.direct", "shipment.direct"))
	w.must(err)
	direct, err := w.stl.GetStatement(w.lead, "st.direct")
	w.must(err)
	if direct.Kind != stlapi.StatementSales || len(direct.Lines) != 1 || direct.Lines[0].CommitmentID != "commitment.sb" {
		t.Fatalf("st.direct is not a sales statement whose line names commitment.sb: %+v", direct)
	}

	statements := func(q stlapi.StatementListQuery) []string {
		return scListedIDs(t, w.lead, w.stl.ListStatements, q, stlStatementIDs)
	}
	for _, x := range []struct {
		q    stlapi.StatementListQuery
		want []string
	}{
		{stlapi.StatementListQuery{CommitmentID: "commitment.sb"}, []string{"st.p.eve"}},
		{stlapi.StatementListQuery{Kind: stlapi.StatementPurchase, CommitmentID: "commitment.sb"}, []string{"st.p.eve"}},
		{stlapi.StatementListQuery{Kind: stlapi.StatementSales, CommitmentID: "commitment.sb"}, []string{}},
		{stlapi.StatementListQuery{CommitmentID: "commitment.sa"}, []string{"st.p.lead"}},
		// The order and the counterparty still find the sales statement.
		{stlapi.StatementListQuery{Kind: stlapi.StatementSales, OrderID: "order.sb"}, []string{"st.direct", "st.eve", "st.rev"}},
		{stlapi.StatementListQuery{Search: "st.direct"}, []string{"st.direct"}},
	} {
		if got := statements(x.q); !slices.Equal(got, x.want) {
			t.Errorf("%+v lists %v, want %v", x.q, got, x.want)
		}
	}
	if got := scListedIDs(t, w.lead, w.stl.ListPayables, stlapi.BalanceListQuery{CommitmentID: "commitment.sb"}, stlPayableIDs); !slices.Equal(got,
		[]string{"st.p.eve"}) {
		t.Errorf("the payables of commitment.sb are %v", got)
	}
	// The entry of the sales statement names no commitment: commitment_ids are a purchase statement's.
	page, err := w.stl.ListStatements(w.lead, stlapi.StatementListQuery{Search: "st.direct"})
	w.must(err)
	if len(page.Statements) != 1 || len(page.Statements[0].CommitmentIDs) != 0 || len(page.Statements[0].OrderIDs) != 0 ||
		page.Statements[0].OrderID != "order.sb" {
		t.Errorf("the entry of st.direct %+v", page.Statements)
	}
}
