//go:build integration

package bootstrap_test

import (
	"context"
	"testing"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
)

// Documents from before the release of S7-12 batch 2, carried on by today's commands (review round,
// item 6c). A document from before is stored as a database from before has it: a copy of one today's
// commands wrote, without its number, in one transaction of the migrator that lifts the guards of
// its tables for the writing only (nobody else sees them lifted), so POL never numbered it.

// copyWithoutNumber copies the rows of document from — the root row in table root keyed by column
// key, and its rows in the tables children — under the ID to, the root without a number.
func copyWithoutNumber(w *world, root, key string, children []string, from, to string) {
	w.t.Helper()
	ctx := context.Background()
	tx, err := pgtest.MigratorPool(w.t).Begin(ctx)
	w.must(err)
	defer func() { _ = tx.Rollback(ctx) }()
	statements := []string{"SELECT set_config('app.tenant_id', '" + w.tenant + "', true), set_config('app.company_id', 'company.A', true)"}
	for i, table := range append([]string{root}, children...) {
		temp := "copy_" + string(rune('a'+i))
		set := key + " = '" + to + "'"
		if table == root {
			set += ", number = NULL"
		}
		statements = append(statements, "ALTER TABLE "+table+" DISABLE TRIGGER USER",
			"CREATE TEMP TABLE "+temp+" ON COMMIT DROP AS SELECT * FROM "+table+" WHERE tenant_id = '"+w.tenant+"' AND "+key+" = '"+from+"'",
			"UPDATE "+temp+" SET "+set, "INSERT INTO "+table+" SELECT * FROM "+temp, "ALTER TABLE "+table+" ENABLE TRIGGER USER")
	}
	for _, sql := range statements {
		_, err = tx.Exec(ctx, sql)
		w.must(err)
	}
	w.must(tx.Commit(ctx))
}

// A delivery verified before the release has no number; a correction of it recorded and verified
// after the release gives it one — the next of the rule in force —, and its first version keeps
// being what it was.
func TestADeliveryVerifiedBeforeTakesItsNumberWhenACorrectionIsVerified(t *testing.T) {
	w := newPurWorld(t)
	x := newPurDeliver(w.scenWorld, func() *pur.Module { return w.pur })
	d, err := w.prepare(w.author, "purchase.a46", "120", "offer.1")
	w.must(err)
	x.issued("commitment.1", d)
	_, err = x.record(w.author, "delivery.1", "commitment.1", "50")
	w.must(err)
	_, err = x.verify(w.reviewer, "delivery.1", 1, "50")
	w.must(err)
	copyWithoutNumber(w.world, "brant_pur.supplier_delivery", "delivery_id",
		[]string{"brant_pur.supplier_delivery_version", "brant_pur.supplier_delivery_line"}, "delivery.1", "delivery.old")
	if v := x.view(w.author, "delivery.old"); v.Number != "" || v.VerifiedVersion != 1 {
		t.Fatalf("the delivery from before: %+v", v)
	}
	_, err = x.correct(w.author, "delivery.old", "commitment.1", "40", 2)
	w.must(err)
	_, err = x.verify(w.reviewer, "delivery.old", 3, "40")
	w.must(err)
	v := x.view(w.author, "delivery.old")
	if v.Number != "SDN-"+shanghaiYear()+"-00002" || v.VerifiedVersion != 2 || v.Versions[0].Status != purapi.DeliverySuperseded {
		t.Fatalf("the corrected delivery from before: %+v", v)
	}
}

// A change prepared and approved before the release — when the company had no rule for purchase order
// changes — is applied after it, when the company has one, and takes its number then: neither the
// preparation nor the decision asks for one.
func TestAChangeApprovedBeforeTakesItsNumberWhenApplied(t *testing.T) {
	w := newPurWorld(t)
	c := newPurChange(w.scenWorld, func() *pur.Module { return w.pur })
	w.retireRule(w.reviewer, "po_change.seq", 2)
	approvedChange(w, c, "purchase.a46", "commitment.1", "change.1")
	if v := c.view(w.author, "change.1"); v.Status != purapi.ChangeApproved || v.Number != "" || w.issuedOf(polapi.DocumentTypePurchaseOrderChange) != 0 {
		t.Fatalf("the change approved before: %+v", v)
	}
	w.publishedBeforeTheRule("po_change.new", `{"document_type":"purchase_order_change","prefix":"POB-","width":5,"reset":"annual","time_zone":"Asia/Shanghai"}`)
	_, err := c.apply(w.author, "change.1", 2)
	w.must(err)
	if v := c.view(w.author, "change.1"); v.Status != purapi.ChangeApplied || v.Number != "POB-"+shanghaiYear()+"-00001" {
		t.Fatalf("the change applied after: %+v", v)
	}
}

// A subcontract issued before the release has no number and keeps none: its progress is recorded
// after the release as before, and POL issues nothing for it.
func TestASubcontractIssuedBeforeIsProgressedWithoutANumber(t *testing.T) {
	m := newMfgWorld(t, true)
	_, err := m.issue(m.issuer, m.key(), "sc.1", "10")
	m.must(err)
	copyWithoutNumber(m.world, "brant_mfg.subcontract_order", "subcontract_id", nil, "sc.1", "sc.old")
	if m.number("sc.old") != "" {
		t.Fatal("the subcontract from before has a number")
	}
	moved, err := m.c.MFG.RecordProgress(m.issuer, mfgProgress("sc.old", "pg.1", 1, "in_progress", "4"))
	m.must(err)
	if v, err := m.c.MFG.GetSubcontract(m.issuer, "sc.old"); err != nil || moved.RowVersion != 2 || v.Status != "in_progress" || v.Number != "" ||
		len(m.numbersFor(m.issuer, polapi.DocumentTypeSubcontractOrder, "sc.old")) != 0 {
		t.Fatalf("the subcontract from before, progressed: %+v, %v", v, err)
	}
}
