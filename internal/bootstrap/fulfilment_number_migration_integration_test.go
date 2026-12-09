//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The migrations of S7-12 batch 3 as brant-migrate applies them (newOldSchema: the context's schema of
// its earlier files holding rows of two tenants that the context's commands wrote, copied without the
// new column with every constraint checked as they arrive; then the file as the migrator, in one
// transaction, with no scope set): the rows stay, none is numbered. And the writes of the binary
// before each file, run as the application role in a company's scope on the schema after it.

// qlt/000005 on the inspections of two tenants: recorded, disposed and superseded by QLT's commands.
func TestTheInspectionNumberMigrationAsItIsApplied(t *testing.T) {
	var tenants []string
	for range 2 {
		x := newQltWorld(t)
		x.subjects.put(commitmentLine("commitment.1", "120"))
		_, err := x.inspect(x.qc, "insp.1", subjectOf("commitment.1"), "100", "90", internal)
		x.must(err)
		_, err = x.q.DecideDisposition(x.qc, qltapi.DecideDisposition{IdempotencyKey: x.key(), InspectionID: "insp.1", ExpectedVersion: 1,
			Items: []qltapi.DispositionItem{{Action: qltapi.DispositionRework, Quantity: "10"}}, Reason: "返工"})
		x.must(err)
		_, err = x.inspect(x.qc, "insp.2", subjectOf("commitment.1"), "100", "100", internal, func(c *qltapi.RecordInspection) {
			c.SupersedesInspectionID, c.Reason = "insp.1", "返工后复检"
		})
		x.must(err)
		tenants = append(tenants, x.tenant)
	}
	newOldSchema(t, "qlt", "000005_qlt_inspection_number.sql").applied(tenants, "inspection")
}

// ful/000015 on the shipments of two tenants: prepared, confirmed and cancelled by FUL's commands,
// with their lines, parties, prices and releases.
func TestTheShipmentNumberMigrationAsItIsApplied(t *testing.T) {
	var tenants []string
	for range 2 {
		w := newFulWorld(t)
		d, rel := w.shipmentReady()
		for _, id := range []string{"shipment.prepared", "shipment.confirmed", "shipment.cancelled"} {
			_, err := w.prepare(w.merch, id, "20", d, rel)
			w.must(err)
		}
		w.granted("shipment.confirmed")
		_, err := w.confirm(w.merch, "shipment.confirmed", 1)
		w.must(err)
		_, err = w.ful.CancelShipment(w.merch, fulapi.CancelShipment{IdempotencyKey: w.key(), ShipmentID: "shipment.cancelled", ExpectedVersion: 1,
			Reason: "取消"})
		w.must(err)
		tenants = append(tenants, w.tenant)
	}
	newOldSchema(t, "ful", "000015_ful_shipment_number.sql").applied(tenants, "shipment")
}

// The binary before ful/000015 inserts a shipment without a number: refused. Its packing and its
// cancellation of a shipment write no number and go through.
func TestTheEarlierBinarysShipmentIsRefused(t *testing.T) {
	w := newFulWorld(t)
	d, rel := w.shipmentReady()
	drop := stripOnInsert(w.world, "brant_ful.shipment")
	_, err := w.prepare(w.merch, "shipment.old", "20", d, rel)
	if err == nil || !strings.Contains(err.Error(), "a shipment is prepared with its number") {
		t.Fatalf("the earlier binary's insert of a shipment: %v", err)
	}
	drop()
	_, err = w.prepare(w.merch, "shipment.1", "20", d, rel)
	w.must(err)
	renumber := `UPDATE brant_ful.shipment SET number = 'SH-X-1' WHERE shipment_id = 'shipment.1'`
	if err = w.appTx(renumber); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("a shipment renumbered by the application: %v", err)
	}
	if err = migratorTx(w.world, renumber); err == nil || !strings.Contains(err.Error(), "brant_ful.shipment") {
		t.Fatalf("a shipment renumbered: %v", err)
	}
	if err = w.appTx(`UPDATE brant_ful.shipment SET status = 'cancelled', row_version = 2, cancelled_by_kind = 'human', cancelled_by_id = 'merch.1',
		cancel_epoch = 1, cancelled_at = now(), cancel_reason = '取消' WHERE shipment_id = 'shipment.1'`); err != nil {
		t.Fatalf("the earlier binary's cancellation: %v", err)
	}
	if v := w.shipment("shipment.1"); v.Status != fulapi.StatusCancelled || v.Number != numberOf("SH-", 2) {
		t.Fatalf("after the earlier binary's cancellation: %s %q", v.Status, v.Number)
	}
}

// cnx/000011 on the declaration cases of two tenants: drafts, and cases confirmed, submitted and
// accepted by CNX's commands, with their lots' licences, versions, confirmations and receipts.
func TestTheDeclarationNumberMigrationAsItIsApplied(t *testing.T) {
	var tenants []string
	for range 2 {
		w := newDeclWorld(t)
		c, err := w.confirmCase(w.d.doc, w.lotDraft("1"))
		w.must(err)
		s, err := w.cnx.RecordSubmission(w.d.doc, cnxapi.RecordSubmission{IdempotencyKey: w.key(), DeclarationID: c.DeclarationID,
			ExpectedVersion: c.RowVersion, OperationReference: "op.lot.1", Submitter: cnxapi.Submitter{Kind: cnxapi.SubmitterOwnClerk, Name: "合成报关员（测试）"},
			SubmittedAt: kernel.FormatTimestamp(time.Now().Add(-time.Minute)), EvidenceIDs: []string{w.d.evidence}})
		w.must(err)
		_, err = w.cnx.RecordReceipt(w.d.doc, w.d.receipt(s, cnxapi.DeclarationAccepted, 1))
		w.must(err)
		w.lotDraft("2")
		tenants = append(tenants, w.tenant)
	}
	// CNX's trade compliance tables reference each other both ways, so the copy takes the declaration
	// tables only: they reference no table outside them.
	o := newOldSchema(t, "cnx", "000011_cnx_declaration_number.sql")
	o.only = []string{"declaration_case", "declaration_version", "declaration_confirmation", "declaration_submission", "declaration_receipt"}
	o.applied(tenants, "declaration_case")
}

// The binary before cnx/000011 confirms a draft without a number: refused (its statement names no
// number, which the trigger below stands in for, as for a PO change in batch 2). Its submission of a
// case names no number either, and keeps the number the case has. Nothing takes a case's number off,
// changes it, or numbers a draft but its confirmation.
func TestTheEarlierBinarysDeclarationConfirmationIsRefused(t *testing.T) {
	w := newDeclWorld(t)
	p := w.lotDraft("1")
	drop := stripNumber(w.world, "brant_cnx.declaration_case")
	_, err := w.confirmCase(w.d.doc, p)
	if err == nil || !strings.Contains(err.Error(), "a declaration is confirmed with its number") {
		t.Fatalf("the earlier binary's confirmation: %v", err)
	}
	drop()
	c, err := w.confirmCase(w.d.doc, p)
	w.must(err)
	// The earlier binary's SaveDeclaration of a submission, as written at main d3ab79f: no number.
	if err = w.appTx(`UPDATE brant_cnx.declaration_case SET status = 'submitted', current_version = current_version, mapping = mapping,
		declaration_number = NULL, exported_at = NULL, last_sequence = NULL, submissions = submissions + 1, receipts = receipts,
		row_version = row_version + 1, updated_at = now() WHERE declaration_id = '` + c.DeclarationID + `'`); err != nil {
		t.Fatalf("the earlier binary's submission: %v", err)
	}
	q := w.lotDraft("2")
	for _, x := range []struct{ what, sql, want string }{
		// Each a step SM-CNX-DECLARATION admits (a receipt of an unknown result), so the case guard lets it
		// through and the number guard is what refuses it.
		{"a number taken off", `UPDATE brant_cnx.declaration_case SET status = 'unknown', receipts = receipts + 1, number = NULL,
			row_version = row_version + 1 WHERE declaration_id = '` + c.DeclarationID + `'`, "keeps its number"},
		{"a case renumbered", `UPDATE brant_cnx.declaration_case SET status = 'unknown', receipts = receipts + 1, number = 'DEC-X-1',
			row_version = row_version + 1 WHERE declaration_id = '` + c.DeclarationID + `'`, "keeps its number"},
		{"a draft numbered without its confirmation", `UPDATE brant_cnx.declaration_case SET number = 'DEC-X-2', row_version = row_version + 1
			WHERE declaration_id = '` + q.DeclarationID + `'`, "takes its number as it is confirmed"},
	} {
		if err = migratorTx(w.world, x.sql); err == nil || !strings.Contains(err.Error(), x.want) {
			t.Fatalf("%s: %v", x.what, err)
		}
	}
	if v := w.declaration(c.DeclarationID); v.Number != numberOf("DEC-", 1) || v.Status != cnxapi.DeclarationSubmitted {
		t.Fatalf("the case: %q %s", v.Number, v.Status)
	}
}

// stripOnInsert makes every insert into table in w's tenant write no number until the returned
// function drops the trigger: the row as the binary before the file that added the column writes it.
// Its name puts it before the table's guards (the triggers of one event fire in the order of their
// names).
func stripOnInsert(w *world, table string) func() {
	w.t.Helper()
	migrator := pgtest.MigratorPool(w.t)
	trigger := "a_" + strings.ReplaceAll(pgtest.UniqueID(w.t, "strip_"), ".", "_")
	pgtest.Schema(w.t, migrator, pgtest.AppPool(w.t), "brant_t_strip_", fmt.Sprintf(`
CREATE FUNCTION {{schema}}.strip() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN NEW.number := NULL; RETURN NEW; END $$;
CREATE TRIGGER %s BEFORE INSERT ON %s FOR EACH ROW WHEN (NEW.tenant_id = '%s') EXECUTE FUNCTION {{schema}}.strip();`, trigger, table, w.tenant))
	return func() {
		if _, err := migrator.Exec(context.Background(), "DROP TRIGGER "+trigger+" ON "+table); err != nil {
			w.t.Fatal(err)
		}
	}
}

// The binary before qlt/000005 inserts an inspection without a number: refused. Its disposition and
// supersession of an inspection write no number and go through.
func TestTheEarlierBinarysInspectionIsRefused(t *testing.T) {
	x := newQltWorld(t)
	x.subjects.put(commitmentLine("commitment.1", "120"))
	drop := stripOnInsert(x.world, "brant_qlt.inspection")
	_, err := x.inspect(x.qc, "insp.old", subjectOf("commitment.1"), "100", "90", internal)
	if err == nil || !strings.Contains(err.Error(), "an inspection is recorded with its number") {
		t.Fatalf("the earlier binary's insert of an inspection: %v", err)
	}
	drop()
	_, err = x.inspect(x.qc, "insp.1", subjectOf("commitment.1"), "100", "90", internal)
	x.must(err)
	// The number never changes: the application role may not write the column, and the guard
	// refuses even the migrator.
	renumber := `UPDATE brant_qlt.inspection SET number = 'QC-X-1' WHERE inspection_id = 'insp.1'`
	if err = x.appTx(renumber); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("an inspection renumbered by the application: %v", err)
	}
	if err = migratorTx(x.world, renumber); err == nil || !strings.Contains(err.Error(), "is never modified") {
		t.Fatalf("an inspection renumbered: %v", err)
	}
	if err = x.appTx(`UPDATE brant_qlt.inspection SET status = 'disposed', row_version = 2, disposed_by_kind = 'human', disposed_by_id = 'qc.1',
		dispose_epoch = 1, disposed_at = now(), disposition_reason = '返工', disposition_evidence_ids = '{}' WHERE inspection_id = 'insp.1'`,
		`INSERT INTO brant_qlt.disposition_item (tenant_id, company_id, inspection_id, action, quantity)
		VALUES ('`+x.tenant+`', 'company.A', 'insp.1', 'rework', 10)`); err != nil {
		t.Fatalf("the earlier binary's disposition: %v", err)
	}
	if n := x.inspectionNumber("insp.1"); n != numberOf("QC-", 2) || x.issuedOf(polapi.DocumentTypeInspection) != 2 {
		t.Fatalf("after the earlier binary's disposition: %q", n)
	}
}

// migratorTx runs statements in one transaction of the migrator in w's company.A, every guard in
// place.
func migratorTx(w *world, statements ...string) error {
	ctx := context.Background()
	tx, err := pgtest.MigratorPool(w.t).Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, sql := range append([]string{"SELECT set_config('app.tenant_id', '" + w.tenant + "', true), set_config('app.company_id', 'company.A', true)"},
		statements...) {
		if _, err = tx.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
