//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// cnxListFixture is the declaration cases, document bundles and certificate results of the customs list tests and
// of their schema test, in the invoice world (a stand-in for FUL's export lots of order.1; the documentation clerk
// doc.c3a, the tax specialist tax.1). In the order they were last changed, oldest first:
//
//	declaration cases  the case of lot.c (a draft), of lot.b (confirmed, numbered), of lot.a (released: customs'
//	                   number SYN-DECL-lot.a and the export date)
//	document bundles   the bundle of lot.b (one check, incomplete), of lot.a (two checks and a reconciliation, complete)
//	certificates       de (certificate of origin SYN-CO-DE for DE, of SKU specifications), expired (SYN-CO-OLD for DE,
//	                   expired), pref (a preferential certificate of origin under RCEP for JP), us (SYN-CO-US of export
//	                   lot lot.a, registered for US before the last two and corrected to FR after them: revision 2)
//
// Readers of company.A: own (own scope), ann (team scope), neither of whom wrote any of it; outside (company.B) and
// none (no cnx.read).
type cnxListFixture struct {
	*invoiceWorld
	doc, own, ann, outside, none, auditor context.Context
	decl, bundle, cert                    map[string]string // the name of the fixture's object → its ID
	opened                                map[string]time.Time
}

var cnxReaders = []string{cnxapi.PermissionRead, cnxapi.PermissionAudit}

func newCnxListFixture(t *testing.T) *cnxListFixture {
	t.Helper()
	w := &cnxListFixture{invoiceWorld: newInvoiceWorld(t), decl: map[string]string{}, bundle: map[string]string{}, cert: map[string]string{},
		opened: map[string]time.Time{}}
	d := w.declare
	w.doc = d.doc
	human := func(company, id string, ds authorization.DataScope, team string, permissions []string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: permissions, DataScope: ds, Team: team})
	}
	w.own = human("company.A", "cnx.own", "own", "west", cnxReaders)
	w.ann = human("company.A", "cnx.ann", authorization.DataScopeTeam, "east", cnxReaders)
	w.outside = human("company.B", "cnx.outside", authorization.DataScopeCompany, "", cnxReaders)
	w.none = human("company.A", "cnx.none", authorization.DataScopeCompany, "", []string{"evd.read"})
	w.auditor = w.actor("cnx.auditor", cnxapi.PermissionAudit)

	// Declaration cases: a draft, a confirmed one, a released one.
	w.dlot("lot.c", "c1", "10", "PCS")
	p, err := w.cnx.PrepareDeclaration(w.doc, cnxapi.PrepareDeclaration{IdempotencyKey: w.key(), ExportLotID: "lot.c", CodeTableVersion: codeTable,
		Items: items("c1")})
	w.must(err)
	w.decl["c"] = p.DeclarationID
	w.dlot("lot.b", "b1", "20", "PCS")
	pb, err := w.cnx.PrepareDeclaration(w.doc, cnxapi.PrepareDeclaration{IdempotencyKey: w.key(), ExportLotID: "lot.b", CodeTableVersion: codeTable,
		Items: items("b1")})
	w.must(err)
	_, err = w.cnx.ConfirmDeclaration(w.doc, cnxapi.ConfirmDeclaration{IdempotencyKey: w.key(), DeclarationID: pb.DeclarationID,
		ExpectedVersion: pb.RowVersion, Version: pb.Version, EvidenceIDs: []string{d.evidence}, Reason: "单证复核（合成）"})
	w.must(err)
	w.decl["b"] = pb.DeclarationID
	w.dlot("lot.a", "a1", "120", "PCS")
	ca := d.confirmed("lot.a", items("a1"))
	sa, err := w.cnx.RecordSubmission(w.doc, cnxapi.RecordSubmission{IdempotencyKey: w.key(), DeclarationID: ca.DeclarationID,
		ExpectedVersion: ca.RowVersion, OperationReference: "op.lot.a.list", Submitter: cnxapi.Submitter{Kind: cnxapi.SubmitterOwnClerk, Name: "合成报关员（测试）"},
		SubmittedAt: kernel.FormatTimestamp(time.Now().Add(-time.Minute)), EvidenceIDs: []string{d.evidence}, Note: "单一窗口人工申报（合成）"})
	w.must(err)
	release := d.receipt(sa, cnxapi.DeclarationReleased, 1)
	release.ExportedAt, release.Reason = kernel.FormatTimestamp(time.Now().Add(-time.Hour)), "海关放行回执（合成）"
	released, err := w.cnx.RecordReceipt(w.doc, release)
	w.must(err)
	w.decl["a"] = released.DeclarationID

	// Document bundles: lot.b's incomplete; lot.a's checked twice, complete, and reconciled.
	scan := w.source(w.doc, "ci.scan.list", "合成商业发票扫描件（测试数据）")
	b, err := w.cnx.CheckBundle(w.doc, cnxapi.CheckBundle{IdempotencyKey: w.key(), ExportLotID: "lot.b", Requirements: []cnxapi.Requirement{
		bundleRequirement("ci", cnxapi.RequirementCommercialInvoice, cnxapi.RequirementPresent, scan),
		bundleRequirement("pl", cnxapi.RequirementPackingList, cnxapi.RequirementMissing)}})
	w.must(err)
	w.bundle["b"] = b.BundleID
	a, err := w.cnx.CheckBundle(w.doc, cnxapi.CheckBundle{IdempotencyKey: w.key(), ExportLotID: "lot.a", Requirements: []cnxapi.Requirement{
		bundleRequirement("decl", cnxapi.RequirementCustomsDeclaration, cnxapi.RequirementMissing)}})
	w.must(err)
	w.bundle["a"] = a.BundleID
	verified := bundleRequirement("decl", cnxapi.RequirementCustomsDeclaration, cnxapi.RequirementVerified, d.evidence)
	verified.DeclarationID, verified.Note = released.DeclarationID, "报关单已放行（合成）"
	fx := bundleRequirement("fx", cnxapi.RequirementFundRecord, cnxapi.RequirementVerified, w.source(w.doc, "bank.list", "合成银行回单（测试数据）"))
	fx.FundRecordIDs = []string{w.fund("fr.list", "1000.00", w.cny, w.bankCNY)}
	_, err = w.cnx.CheckBundle(w.doc, cnxapi.CheckBundle{IdempotencyKey: w.key(), ExportLotID: "lot.a", ExpectedVersion: 1,
		Requirements: []cnxapi.Requirement{verified, fx}, ExpectComplete: true})
	w.must(err)
	_, err = w.cnx.ResolveReconciliation(w.tax, cnxapi.ResolveReconciliation{IdempotencyKey: w.key(), BundleID: a.BundleID, ExpectedVersion: 2,
		ReconciliationID: "rec.list", Subject: cnxapi.ReconciliationSubject{Kind: cnxapi.SubjectDeclaration, ID: released.DeclarationID},
		Measure: cnxapi.MeasureAmount, Currency: &cnxapi.CurrencyRef{ID: w.cny.ConfigID, Revision: w.cny.Revision},
		External:       cnxapi.ReconciledValue{Value: "960.00", Source: "报关单申报总价（FOB）", EvidenceIDs: []string{d.evidence}},
		Internal:       cnxapi.ReconciledValue{Value: "958.50", Source: "商业发票金额"},
		Responsibility: cnxapi.Responsibility{Kind: "internal", Note: "成交价与申报价口径不同"},
		Adjustment:     cnxapi.Adjustment{Kind: cnxapi.AdjustmentApproved, Note: "按报关口径桥接，不调整收入"}, Reason: "申报价与商业发票价差异"})
	w.must(err)

	// Certificates: two of SKU specifications for DE (one expired), one of the export lot, corrected.
	_, err = w.file(w.doc, "co.file.list", "co.txt", evdapi.MimeText, "合成原产地证扫描件（测试数据）", "")
	w.must(err)
	page := w.source(w.doc, "co.verify.list", "合成签发机构证书核验页（测试数据）")
	now := time.Now().UTC()
	certificate := func(number, market string, object cnxapi.CertificateObject, from, until time.Time) cnxapi.RegisterCertificate {
		return cnxapi.RegisterCertificate{IdempotencyKey: w.key(), CertificateKind: cnxapi.CertificateOfOrigin, Number: number,
			Issuer: "合成贸促会（测试）", IssuedOn: from.Format(time.DateOnly), Object: object, Market: market,
			ValidFrom: kernel.FormatTimestamp(from), ValidUntil: kernel.FormatTimestamp(until), FileID: "co.file.list",
			Basis: "原件与签发机构核验页逐项核对一致（合成）", EvidenceIDs: []string{page}}
	}
	register := func(name string, cmd cnxapi.RegisterCertificate) cnxapi.CertificateReceipt {
		t.Helper()
		r, err := w.cnx.RegisterCertificate(w.doc, cmd)
		w.must(err)
		w.cert[name] = r.CertificateID
		return r
	}
	register("de", certificate("SYN-CO-DE", "DE", specs("sku.1", w.spec), now.Add(-time.Hour), now.Add(30*24*time.Hour)))
	us := register("us", certificate("SYN-CO-US", "US", cnxapi.CertificateObject{Kind: cnxapi.ObjectExportLot, ID: "lot.a"}, now.Add(-time.Hour),
		now.Add(30*24*time.Hour)))
	register("expired", certificate("SYN-CO-OLD", "DE", specs("sku.1", w.spec), now.Add(-60*24*time.Hour), now.Add(-30*24*time.Hour)))
	pref := certificate("SYN-PCO-1", "JP", specs("sku.1", w.spec), now.Add(-time.Hour), now.Add(30*24*time.Hour))
	pref.CertificateKind, pref.AgreementCode, pref.OriginForm, pref.IssuingBody = cnxapi.CertificatePreferentialOrigin, "RCEP",
		cnxapi.OriginFormCertificate, cnxapi.IssuingBodyCustoms
	register("pref", pref)
	correction := certificate("SYN-CO-US", "FR", cnxapi.CertificateObject{Kind: cnxapi.ObjectExportLot, ID: "lot.a"}, now.Add(-time.Hour),
		now.Add(30*24*time.Hour))
	correction.CertificateID, correction.ExpectedVersion, correction.Reason = us.CertificateID, 1, "更正适用市场（合成）"
	register("us", correction)
	return w
}

// tamperCertificates runs statements on the certificate revisions as the migrator, in the world's company and with
// the table's guards lifted for those statements only: what no command does — a revision that no longer matches its
// hash, a certificate left without its revision.
func (w *cnxListFixture) tamperCertificates(statements ...string) {
	w.t.Helper()
	ctx := context.Background()
	tx, err := migratorOf(w.t).Begin(ctx)
	w.must(err)
	defer func() { _ = tx.Rollback(ctx) }()
	all := append([]string{"SELECT set_config('app.tenant_id', '" + w.tenant + "', true), set_config('app.company_id', 'company.A', true)",
		"ALTER TABLE brant_cnx.certificate_revision DISABLE TRIGGER USER"}, statements...)
	for _, sql := range append(all, "ALTER TABLE brant_cnx.certificate_revision ENABLE TRIGGER USER") {
		_, err = tx.Exec(ctx, sql)
		w.must(err)
	}
	w.must(tx.Commit(ctx))
}

// callers are the callers the customs lists are checked for: the clerk and the tax specialist who wrote, two readers
// of company.A who wrote nothing and whose data scope is their own or their team's, another company, and the AI,
// system and other-tenant callers.
func (w *cnxListFixture) callers() []listCaller {
	return append([]listCaller{{"the documentation clerk", w.doc}, {"the tax specialist", w.tax}, {"an own-scope reader", w.own},
		{"a team-scope reader", w.ann}, {"another company", w.outside}}, otherCallers(w.world, "cnx", cnxReaders)...)
}

// companyWide fails unless list answers every caller of company.A the whole list, in order, and the callers of
// another company and another tenant nothing: the objects are the company's, whatever the caller's data scope.
func (w *cnxListFixture) companyWide(what string, list func(context.Context) []string, whole []string) {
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

// refusedAndAudited fails unless each of n refused queries of command and at least one answered one are in CNX's
// audit trail.
func (w *cnxListFixture) refusedAndAudited(command string, n int) {
	w.t.Helper()
	trail, err := w.cnx.Audit(w.auditor)
	w.must(err)
	refused, read := 0, 0
	for _, e := range trail {
		switch {
		case e.Command == command && e.Code == kernel.CodeSchemaInvalid:
			refused++
		case e.Command == command && e.Outcome == "read":
			read++
		}
	}
	if refused != n || read == 0 {
		w.t.Errorf("%s: %d refused and %d answered entries in the audit trail, want %d refused", command, refused, read, n)
	}
}

func cnxDeclarationIDs(p cnxapi.DeclarationPage) []string {
	out := []string{}
	for _, e := range p.DeclarationCases {
		out = append(out, e.DeclarationID)
	}
	return out
}

func cnxBundleIDs(p cnxapi.BundlePage) []string {
	out := []string{}
	for _, e := range p.DocumentBundles {
		out = append(out, e.BundleID)
	}
	return out
}

func cnxCertificateIDs(p cnxapi.CertificatePage) []string {
	out := []string{}
	for _, e := range p.Certificates {
		out = append(out, e.CertificateID)
	}
	return out
}

// declaration_case.list and document_bundle.list (GET /cnx/declaration_cases, GET /cnx/document_bundles), brought
// into the pattern of the list reads: a page of the company's cases or bundles, most recently changed first. Both are
// company-wide, as their reads by ID are: every reader of the company is listed exactly what the read by ID shows it
// — all of them, whatever its data scope — and another company or tenant nothing. An entry states what the read by
// ID shows of the stored row; each filter narrows, the cursor pages while a case changes, a refused query is
// audited, and a caller without cnx.read is refused.
func TestDeclarationAndBundleListsFollowTheReadsByID(t *testing.T) {
	w := newCnxListFixture(t)
	a, b, c := w.decl["a"], w.decl["b"], w.decl["c"]
	declarations := func(ctx context.Context, q cnxapi.DeclarationListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.cnx.ListDeclarations, q, cnxDeclarationIDs)
	}
	bundles := func(ctx context.Context, q cnxapi.BundleListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.cnx.ListBundles, q, cnxBundleIDs)
	}
	allDeclarations := func(ctx context.Context) []string { return declarations(ctx, cnxapi.DeclarationListQuery{}) }
	allBundles := func(ctx context.Context) []string { return bundles(ctx, cnxapi.BundleListQuery{}) }
	sameSight(t, "declaration case", w.callers(), []string{a, b, c}, allDeclarations, func(ctx context.Context, id string) error {
		_, err := w.cnx.GetDeclaration(ctx, id)
		return err
	})
	sameSight(t, "document bundle", w.callers(), []string{w.bundle["a"], w.bundle["b"]}, allBundles, func(ctx context.Context, id string) error {
		_, err := w.cnx.GetBundle(ctx, id)
		return err
	})
	w.companyWide("declaration cases", allDeclarations, []string{a, b, c})
	w.companyWide("document bundles", allBundles, []string{w.bundle["a"], w.bundle["b"]})

	// Every entry states what the read by ID shows of the row.
	dp, err := w.cnx.ListDeclarations(w.own, cnxapi.DeclarationListQuery{})
	w.must(err)
	for _, e := range dp.DeclarationCases {
		v, err := w.cnx.GetDeclaration(w.own, e.DeclarationID)
		w.must(err)
		if e.Number != v.Number || e.ExportLotID != v.ExportLotID || e.Attempt != v.Attempt || e.ShipmentID != v.ShipmentID || e.OrderID != v.OrderID ||
			e.Status != v.Status || e.RowVersion != v.RowVersion || e.CurrentVersion != v.CurrentVersion || e.Mapping != v.Mapping ||
			e.DeclarationNumber != v.DeclarationNumber || !e.ExportedAt.Equal(v.ExportedAt) || e.OpenedBy != v.OpenedBy ||
			!e.OpenedAt.Equal(v.OpenedAt) || e.UpdatedAt.Before(e.OpenedAt) {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}
	if e := dp.DeclarationCases[0]; e.DeclarationID != a || e.Status != cnxapi.DeclarationReleased || !strings.HasPrefix(e.Number, "DEC-") ||
		e.DeclarationNumber != "SYN-DECL-lot.a" || e.ExportedAt.IsZero() || e.ExportLotID != "lot.a" || e.ShipmentID != "ship.lot.a" ||
		e.OrderID != "order.1" || e.Attempt != 1 || e.RowVersion != 4 || e.OpenedBy.ID != "doc.c3a" || !e.UpdatedAt.After(e.OpenedAt) {
		t.Errorf("the released case is listed %+v", e)
	}
	if e := dp.DeclarationCases[1]; e.DeclarationID != b || e.Status != cnxapi.DeclarationConfirmed || e.Number == "" || e.DeclarationNumber != "" ||
		!e.ExportedAt.IsZero() {
		t.Errorf("the confirmed case is listed %+v", e)
	}
	if e := dp.DeclarationCases[2]; e.DeclarationID != c || e.Status != cnxapi.DeclarationDraft || e.Number != "" || e.RowVersion != 1 ||
		!e.UpdatedAt.Equal(e.OpenedAt) {
		t.Errorf("the draft is listed %+v", e)
	}
	bp, err := w.cnx.ListBundles(w.own, cnxapi.BundleListQuery{})
	w.must(err)
	for _, e := range bp.DocumentBundles {
		v, err := w.cnx.GetBundle(w.own, e.BundleID)
		w.must(err)
		if e.ExportLotID != v.ExportLotID || e.OrderID != v.OrderID || e.Status != v.Status || e.RowVersion != v.RowVersion ||
			e.Checks != len(v.Checks) || e.Reconciliations != len(v.Reconciliations) || e.OpenedBy != v.OpenedBy || !e.OpenedAt.Equal(v.OpenedAt) ||
			e.UpdatedAt.Before(e.OpenedAt) {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}
	if e := bp.DocumentBundles[0]; e.BundleID != w.bundle["a"] || e.Status != cnxapi.BundleComplete || e.Checks != 2 || e.Reconciliations != 1 ||
		e.RowVersion != 3 || e.ExportLotID != "lot.a" || e.OrderID != "order.1" || !e.UpdatedAt.After(e.OpenedAt) {
		t.Errorf("lot.a's bundle is listed %+v", e)
	}
	if e := bp.DocumentBundles[1]; e.Status != cnxapi.BundleIncomplete || e.Checks != 1 || e.Reconciliations != 0 || !e.UpdatedAt.Equal(e.OpenedAt) {
		t.Errorf("lot.b's bundle is listed %+v", e)
	}

	// Each filter narrows.
	number := dp.DeclarationCases[1].Number
	openedB := kernel.FormatTimestamp(dp.DeclarationCases[1].OpenedAt)
	for _, x := range []struct {
		q    cnxapi.DeclarationListQuery
		want []string
	}{
		{cnxapi.DeclarationListQuery{Status: cnxapi.DeclarationReleased}, []string{a}},
		{cnxapi.DeclarationListQuery{Status: cnxapi.DeclarationDraft}, []string{c}},
		{cnxapi.DeclarationListQuery{Status: cnxapi.DeclarationWithdrawn}, []string{}},
		{cnxapi.DeclarationListQuery{ShipmentID: "ship.lot.b"}, []string{b}},
		{cnxapi.DeclarationListQuery{ShipmentID: "ship.none"}, []string{}},
		{cnxapi.DeclarationListQuery{ExportLotID: "lot.c"}, []string{c}},
		{cnxapi.DeclarationListQuery{OrderID: "order.1"}, []string{a, b, c}},
		{cnxapi.DeclarationListQuery{OrderID: "order.none"}, []string{}},
		{cnxapi.DeclarationListQuery{Number: number}, []string{b}},
		{cnxapi.DeclarationListQuery{Number: "DEC-1999-999999"}, []string{}},
		{cnxapi.DeclarationListQuery{From: openedB}, []string{a, b}},
		{cnxapi.DeclarationListQuery{Until: openedB}, []string{c}},
		{cnxapi.DeclarationListQuery{From: openedB, Until: kernel.FormatTimestamp(dp.DeclarationCases[0].OpenedAt)}, []string{b}},
		{cnxapi.DeclarationListQuery{Until: "0001-01-01T00:00:00Z"}, []string{}},
		{cnxapi.DeclarationListQuery{Search: "syn-decl-LOT.A"}, []string{a}},
		{cnxapi.DeclarationListQuery{Search: strings.ToLower(number)}, []string{b}},
		{cnxapi.DeclarationListQuery{Search: strings.ToUpper(c)}, []string{c}},
		{cnxapi.DeclarationListQuery{Search: "dcl_"}, []string{}},
		{cnxapi.DeclarationListQuery{Status: cnxapi.DeclarationConfirmed, ShipmentID: "ship.lot.b", ExportLotID: "lot.b", OrderID: "order.1",
			Number: number, From: openedB, Search: b}, []string{b}},
	} {
		if got := declarations(w.doc, x.q); !slices.Equal(got, x.want) {
			t.Errorf("declaration cases %+v lists %v, want %v", x.q, got, x.want)
		}
	}
	openedA := kernel.FormatTimestamp(bp.DocumentBundles[0].OpenedAt)
	for _, x := range []struct {
		q    cnxapi.BundleListQuery
		want []string
	}{
		{cnxapi.BundleListQuery{Status: cnxapi.BundleComplete}, []string{w.bundle["a"]}},
		{cnxapi.BundleListQuery{Status: cnxapi.BundleIncomplete}, []string{w.bundle["b"]}},
		{cnxapi.BundleListQuery{ExportLotID: "lot.b"}, []string{w.bundle["b"]}},
		{cnxapi.BundleListQuery{ExportLotID: "lot.c"}, []string{}},
		{cnxapi.BundleListQuery{OrderID: "order.1"}, []string{w.bundle["a"], w.bundle["b"]}},
		{cnxapi.BundleListQuery{OrderID: "order.none"}, []string{}},
		{cnxapi.BundleListQuery{From: openedA}, []string{w.bundle["a"]}},
		{cnxapi.BundleListQuery{Until: openedA}, []string{w.bundle["b"]}},
		{cnxapi.BundleListQuery{Search: "LOT.A"}, []string{w.bundle["a"]}},
		{cnxapi.BundleListQuery{Search: w.bundle["b"]}, []string{w.bundle["b"]}},
		{cnxapi.BundleListQuery{Status: cnxapi.BundleComplete, ExportLotID: "lot.a", OrderID: "order.1", From: openedA, Search: "lot"},
			[]string{w.bundle["a"]}},
	} {
		if got := bundles(w.doc, x.q); !slices.Equal(got, x.want) {
			t.Errorf("document bundles %+v lists %v, want %v", x.q, got, x.want)
		}
	}

	// Paging: one at a time to the end, while a case not yet met changes (it moves to the front and is not met in
	// this pass) and a new one is opened: no case twice, none of the others missed.
	first, err := w.cnx.ListDeclarations(w.doc, cnxapi.DeclarationListQuery{Limit: 1})
	w.must(err)
	if got := cnxDeclarationIDs(first); !slices.Equal(got, []string{a}) || first.Next == "" {
		t.Fatalf("the first page %v, next %q", got, first.Next)
	}
	_, err = w.cnx.ConfirmDeclaration(w.doc, cnxapi.ConfirmDeclaration{IdempotencyKey: w.key(), DeclarationID: c, ExpectedVersion: 1, Version: 1})
	w.must(err)
	w.dlot("lot.d", "d1", "5", "PCS")
	fresh, err := w.cnx.PrepareDeclaration(w.doc, cnxapi.PrepareDeclaration{IdempotencyKey: w.key(), ExportLotID: "lot.d", CodeTableVersion: codeTable,
		Items: items("d1")})
	w.must(err)
	met, next := cnxDeclarationIDs(first), first.Next
	for next != "" {
		p, err := w.cnx.ListDeclarations(w.doc, cnxapi.DeclarationListQuery{Limit: 1, After: next})
		w.must(err)
		if len(p.DeclarationCases) != 1 {
			t.Fatalf("a page of %d after %q", len(p.DeclarationCases), next)
		}
		met, next = append(met, cnxDeclarationIDs(p)...), p.Next
	}
	if !slices.Equal(met, []string{a, b}) {
		t.Errorf("paging met %v, want %v (lot.c's case changed, lot.d's is new: both are before the first page now)", met, []string{a, b})
	}
	if got := allDeclarations(w.own); !slices.Equal(got, []string{fresh.DeclarationID, c, a, b}) {
		t.Errorf("after the changes the list is %v", got)
	}
	one, err := w.cnx.ListBundles(w.doc, cnxapi.BundleListQuery{Limit: 1})
	w.must(err)
	two, err := w.cnx.ListBundles(w.doc, cnxapi.BundleListQuery{Limit: 1, After: one.Next})
	w.must(err)
	if len(one.DocumentBundles) != 1 || one.Next == "" || len(two.DocumentBundles) != 1 || two.DocumentBundles[0].BundleID != w.bundle["b"] || two.Next != "" {
		t.Errorf("the pages of bundles %+v then %+v", one, two)
	}

	// Refusals, each audited; a caller without cnx.read.
	badDeclarations := []cnxapi.DeclarationListQuery{{Status: "open"}, {ShipmentID: "a b"}, {ExportLotID: "-l"}, {OrderID: "o/1"}, {Number: "dec-1"},
		{From: "2026-12-01"}, {Until: "x"}, {From: openedB, Until: openedB}, {Search: "\t"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range badDeclarations {
		if _, err = w.cnx.ListDeclarations(w.doc, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("declaration cases %+v: %s", q, code(err))
		}
	}
	_, err = w.cnx.ListDeclarations(w.doc, cnxapi.DeclarationListQuery{From: openedB, Until: openedB})
	wantRefused(t, "an empty period", err, kernel.CodeSchemaInvalid, "/until")
	badBundles := []cnxapi.BundleListQuery{{Status: "open"}, {ExportLotID: "a b"}, {OrderID: "-o"}, {From: "today"}, {Until: "2026-12-01"},
		{From: openedA, Until: openedA}, {Search: " "}, {After: "x"}, {Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range badBundles {
		if _, err = w.cnx.ListBundles(w.doc, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("document bundles %+v: %s", q, code(err))
		}
	}
	_, err = w.cnx.ListDeclarations(w.none, cnxapi.DeclarationListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	_, err = w.cnx.ListBundles(w.none, cnxapi.BundleListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	w.refusedAndAudited(cnxapi.CommandDeclarations, len(badDeclarations)+1)
	w.refusedAndAudited(cnxapi.CommandBundles, len(badBundles))
}

// certificate.list (GET /cnx/certificates), brought into the pattern of the list reads: a page of the company's
// certificate results, most recently changed first, each as its current revision states it with its state now, as
// certificate.get shows it. Certificates are company-wide: every reader of the company is listed all of them, another
// company or tenant none. Each filter narrows by the current revision, the cursor pages, a refused query is audited,
// and a caller without cnx.read is refused.
func TestCertificateListFollowsTheReadByID(t *testing.T) {
	w := newCnxListFixture(t)
	de, us, expired, pref := w.cert["de"], w.cert["us"], w.cert["expired"], w.cert["pref"]
	list := func(ctx context.Context, q cnxapi.CertificateListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.cnx.ListCertificates, q, cnxCertificateIDs)
	}
	all := func(ctx context.Context) []string { return list(ctx, cnxapi.CertificateListQuery{}) }
	sameSight(t, "certificate", w.callers(), []string{de, us, expired, pref}, all, func(ctx context.Context, id string) error {
		_, err := w.cnx.GetCertificate(ctx, id)
		return err
	})
	whole := []string{us, pref, expired, de}
	w.companyWide("certificates", all, whole)

	// Every entry states what the read by ID shows of the certificate and of its current revision.
	page, err := w.cnx.ListCertificates(w.ann, cnxapi.CertificateListQuery{})
	w.must(err)
	for _, e := range page.Certificates {
		v, err := w.cnx.GetCertificate(w.ann, e.CertificateID)
		w.must(err)
		r := v.Revisions[len(v.Revisions)-1]
		if e.Kind != v.Kind || e.CurrentRevision != v.CurrentRevision || e.RowVersion != v.RowVersion || e.State != v.State ||
			!e.RegisteredAt.Equal(v.RegisteredAt) || !e.UpdatedAt.Equal(v.UpdatedAt) || e.CheckedAt.IsZero() || r.Revision != v.CurrentRevision ||
			e.Number != r.Number || e.Issuer != r.Issuer || e.Market != r.Market || e.ObjectKind != r.Object.Kind || e.ObjectID != r.Object.ID ||
			!e.ValidFrom.Equal(r.ValidFrom) || !e.ValidUntil.Equal(r.ValidUntil) || e.AgreementCode != r.AgreementCode || !e.Intact ||
			e.NotIntactReason != "" {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}
	if e := page.Certificates[0]; e.CertificateID != us || e.Kind != cnxapi.CertificateOfOrigin || e.Number != "SYN-CO-US" || e.Market != "FR" ||
		e.ObjectKind != cnxapi.ObjectExportLot || e.ObjectID != "lot.a" || e.CurrentRevision != 2 || e.RowVersion != 2 ||
		e.State != cnxapi.LicenseValid || !e.UpdatedAt.After(e.RegisteredAt) {
		t.Errorf("the corrected certificate is listed %+v", e)
	}
	if e := page.Certificates[1]; e.CertificateID != pref || e.Kind != cnxapi.CertificatePreferentialOrigin || e.AgreementCode != "RCEP" || e.Market != "JP" {
		t.Errorf("the preferential certificate is listed %+v", e)
	}
	if e := page.Certificates[2]; e.CertificateID != expired || e.State != cnxapi.LicenseExpired || e.ObjectKind != cnxapi.ObjectSkuSpec ||
		e.ObjectID != "" || e.Market != "DE" || !e.UpdatedAt.Equal(e.RegisteredAt) {
		t.Errorf("the expired certificate is listed %+v", e)
	}

	// Each filter narrows by what the current revision states: the corrected certificate is found by FR, not by US.
	for _, x := range []struct {
		q    cnxapi.CertificateListQuery
		want []string
	}{
		{cnxapi.CertificateListQuery{Kind: cnxapi.CertificateOfOrigin}, []string{us, expired, de}},
		{cnxapi.CertificateListQuery{Kind: cnxapi.CertificatePreferentialOrigin}, []string{pref}},
		{cnxapi.CertificateListQuery{Kind: cnxapi.CertificateInspection}, []string{}},
		{cnxapi.CertificateListQuery{Market: "DE"}, []string{expired, de}},
		{cnxapi.CertificateListQuery{Market: "FR"}, []string{us}},
		{cnxapi.CertificateListQuery{Market: "US"}, []string{}},
		{cnxapi.CertificateListQuery{ObjectKind: cnxapi.ObjectSkuSpec}, []string{pref, expired, de}},
		{cnxapi.CertificateListQuery{ObjectKind: cnxapi.ObjectExportLot, ObjectID: "lot.a"}, []string{us}},
		{cnxapi.CertificateListQuery{ObjectID: "lot.b"}, []string{}},
		{cnxapi.CertificateListQuery{Number: "SYN-CO-OLD"}, []string{expired}},
		{cnxapi.CertificateListQuery{Number: "SYN-CO"}, []string{}},
		{cnxapi.CertificateListQuery{Search: "co-d"}, []string{de}},
		{cnxapi.CertificateListQuery{Search: "贸促会"}, whole},
		{cnxapi.CertificateListQuery{Search: strings.ToUpper(us)}, []string{us}},
		{cnxapi.CertificateListQuery{Search: "SYN_CO"}, []string{}},
		{cnxapi.CertificateListQuery{Kind: cnxapi.CertificateOfOrigin, Market: "FR", ObjectKind: cnxapi.ObjectExportLot, ObjectID: "lot.a",
			Number: "SYN-CO-US", Search: "syn"}, []string{us}},
	} {
		if got := list(w.doc, x.q); !slices.Equal(got, x.want) {
			t.Errorf("%+v lists %v, want %v", x.q, got, x.want)
		}
	}

	// Paging: two at a time, in the order of the whole list, the last page without a cursor.
	first, err := w.cnx.ListCertificates(w.doc, cnxapi.CertificateListQuery{Limit: 2})
	w.must(err)
	second, err := w.cnx.ListCertificates(w.doc, cnxapi.CertificateListQuery{Limit: 2, After: first.Next})
	w.must(err)
	if !slices.Equal(cnxCertificateIDs(first), whole[:2]) || first.Next == "" || !slices.Equal(cnxCertificateIDs(second), whole[2:]) || second.Next != "" {
		t.Errorf("pages %+v then %+v", first, second)
	}

	// Refusals, each audited; a caller without cnx.read.
	bad := []cnxapi.CertificateListQuery{{Kind: "permit"}, {Market: "de"}, {Market: "DEU"}, {ObjectKind: "order"}, {ObjectID: "a b"}, {Number: "\t"},
		{Search: " "}, {After: "x"}, {Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range bad {
		if _, err = w.cnx.ListCertificates(w.doc, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = w.cnx.ListCertificates(w.none, cnxapi.CertificateListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	w.refusedAndAudited(cnxapi.CommandCertificates, len(bad))
}

// One certificate that cannot be verified never makes the certificate list unusable (the lead's decision in the
// review round). A certificate whose current revision no longer matches its hash, one left without its revision and
// one whose stored document matches its hash and cannot be read are listed as entries that say they are not intact
// and which case it is, with what their own rows hold and nothing a revision states; the page they are on, and the
// page whose lookahead row they are, are answered; the filters on the certificate's own row keep them and the filters
// on what a revision states do not. The read by ID refuses the one whose revision does not match and the unreadable
// one, and answers the one without a revision with no revision and no state.
func TestACertificateThatIsNotIntactIsListedAsSuch(t *testing.T) {
	w := newCnxListFixture(t)
	de, us, expired, pref := w.cert["de"], w.cert["us"], w.cert["expired"], w.cert["pref"]
	w.tamperCertificates("UPDATE brant_cnx.certificate_revision SET document_sha256 = repeat('0', 64) WHERE certificate_id = '"+expired+"'",
		"DELETE FROM brant_cnx.certificate_revision WHERE certificate_id = '"+de+"'",
		"UPDATE brant_cnx.certificate_revision SET document = '{}', document_sha256 = encode(sha256('{}'::bytea), 'hex') WHERE certificate_id = '"+pref+"'")
	whole := []string{us, pref, expired, de}
	page, err := w.cnx.ListCertificates(w.doc, cnxapi.CertificateListQuery{})
	w.must(err)
	if got := cnxCertificateIDs(page); !slices.Equal(got, whole) {
		t.Fatalf("the list is %v, want %v", got, whole)
	}
	for i, want := range []struct {
		kind, reason, number string
	}{{"", "", "SYN-CO-US"}, {cnxapi.CertificateUnreadable, "", "SYN-PCO-1"},
		{cnxapi.CertificateRevisionMismatch, "A certificate revision is not intact", "SYN-CO-OLD"},
		{cnxapi.CertificateNoRevision, "A certificate stands on no revision", "SYN-CO-DE"}} {
		e := page.Certificates[i]
		if e.Intact != (want.kind == "") || e.NotIntactKind != want.kind || e.NotIntactReason != want.reason || e.Number != want.number ||
			e.Issuer == "" || e.Kind == "" || e.CurrentRevision < 1 || e.RowVersion < 1 || e.RegisteredAt.IsZero() || e.UpdatedAt.IsZero() ||
			e.CheckedAt.IsZero() {
			t.Errorf("entry %d is %+v, want kind %q (%s)", i, e, want.kind, want.reason)
		}
		ofRevision := e.Market != "" || e.ObjectKind != "" || e.ObjectID != "" || !e.ValidFrom.IsZero() || !e.ValidUntil.IsZero() || e.State != "" ||
			e.AgreementCode != ""
		if !e.Intact && ofRevision {
			t.Errorf("an entry that is not intact states what a revision states: %+v", e)
		}
		if e.Intact && (e.Market == "" || e.ObjectKind == "" || e.ValidFrom.IsZero() || e.ValidUntil.IsZero() || e.State == "") {
			t.Errorf("an intact entry does not state its revision: %+v", e)
		}
	}
	// Every page is answered, whichever row of it — the lookahead row included — is not intact.
	for _, size := range []int{1, 2, 3} {
		met, next := []string{}, ""
		for {
			p, err := w.cnx.ListCertificates(w.doc, cnxapi.CertificateListQuery{Limit: size, After: next})
			if err != nil {
				t.Fatalf("pages of %d after %q: %v", size, next, err)
			}
			met, next = append(met, cnxCertificateIDs(p)...), p.Next
			if next == "" {
				break
			}
		}
		if !slices.Equal(met, whole) {
			t.Errorf("pages of %d met %v, want %v", size, met, whole)
		}
	}
	// The certificate's own row answers kind, number and q; only a revision answers market and object.
	for _, x := range []struct {
		q    cnxapi.CertificateListQuery
		want []string
	}{
		{cnxapi.CertificateListQuery{Kind: cnxapi.CertificateOfOrigin}, []string{us, expired, de}},
		{cnxapi.CertificateListQuery{Kind: cnxapi.CertificatePreferentialOrigin}, []string{pref}},
		{cnxapi.CertificateListQuery{Number: "SYN-CO-OLD"}, []string{expired}},
		{cnxapi.CertificateListQuery{Number: "SYN-CO-DE"}, []string{de}},
		{cnxapi.CertificateListQuery{Search: "co-d"}, []string{de}},
		{cnxapi.CertificateListQuery{Search: "syn"}, whole},
		{cnxapi.CertificateListQuery{Market: "DE"}, []string{}},
		{cnxapi.CertificateListQuery{Market: "JP"}, []string{}},
		{cnxapi.CertificateListQuery{ObjectKind: cnxapi.ObjectSkuSpec}, []string{}},
		{cnxapi.CertificateListQuery{ObjectKind: cnxapi.ObjectExportLot, ObjectID: "lot.a"}, []string{us}},
		{cnxapi.CertificateListQuery{Kind: cnxapi.CertificateOfOrigin, Market: "DE"}, []string{}},
		{cnxapi.CertificateListQuery{Number: "SYN-CO-OLD", ObjectKind: cnxapi.ObjectSkuSpec}, []string{}},
		{cnxapi.CertificateListQuery{ObjectKind: cnxapi.ObjectSkuSpec, Limit: 1}, []string{}},
	} {
		p, err := w.cnx.ListCertificates(w.doc, x.q)
		if err != nil || !slices.Equal(cnxCertificateIDs(p), x.want) || p.Next != "" {
			t.Errorf("%+v lists %v next %q (%v), want %v", x.q, cnxCertificateIDs(p), p.Next, err, x.want)
		}
	}
	// The reads by ID: every revision is verified there. A revision that does not match is REFERENCE_INVALID; a
	// certificate without its revision is answered with none. The unreadable one is refused too — today with the
	// error of reading it, not with a rejection (an open item that predates the list; this test does not hold it).
	_, err = w.cnx.GetCertificate(w.doc, expired)
	wantRefused(t, "the read by ID of a certificate whose revision does not match", err, kernel.CodeReferenceInvalid, "/id")
	bare, err := w.cnx.GetCertificate(w.doc, de)
	if err != nil || len(bare.Revisions) != 0 || bare.State != "" || bare.CurrentRevision != 1 {
		t.Errorf("the read by ID of a certificate without its revision: %+v %v", bare, err)
	}
	if _, err = w.cnx.GetCertificate(w.doc, pref); err == nil {
		t.Error("the read by ID of a certificate whose revision cannot be read answers it")
	}
}

// With a filter on what a revision states, a certificate the filter leaves out because it is not intact does not
// end the list early: the rows after it are read on and fill the page. Only the expired certificate is tampered
// with; of the three certificates of SKU specifications (pref, expired, de, in the list's order) pages of one meet
// pref, then de — with a single read per page de, behind the broken one, would be lost.
func TestTheCertificateListReadsOnPastACertificateItLeavesOut(t *testing.T) {
	w := newCnxListFixture(t)
	de, expired, pref := w.cert["de"], w.cert["expired"], w.cert["pref"]
	w.tamperCertificates("UPDATE brant_cnx.certificate_revision SET document_sha256 = repeat('0', 64) WHERE certificate_id = '" + expired + "'")
	for _, q := range []cnxapi.CertificateListQuery{{ObjectKind: cnxapi.ObjectSkuSpec}, {Market: "DE"}} {
		want := []string{pref, de}
		if q.Market != "" {
			want = []string{de}
		}
		for _, size := range []int{1, 2, 3} {
			met, next, pages := []string{}, "", 0
			for {
				q.Limit, q.After = size, next
				p, err := w.cnx.ListCertificates(w.doc, q)
				w.must(err)
				if len(p.Certificates) == 0 && p.Next != "" {
					t.Errorf("%+v: an empty page with a next", q)
				}
				met, next, pages = append(met, cnxCertificateIDs(p)...), p.Next, pages+1
				if next == "" || pages > 5 {
					break
				}
			}
			if !slices.Equal(met, want) {
				t.Errorf("%+v in pages of %d met %v, want %v", q, size, met, want)
			}
		}
	}
	// Without such a filter the broken certificate is an entry of the page it falls on.
	p, err := w.cnx.ListCertificates(w.doc, cnxapi.CertificateListQuery{Kind: cnxapi.CertificateOfOrigin, Limit: 2})
	w.must(err)
	if len(p.Certificates) != 2 || p.Certificates[1].CertificateID != expired || p.Certificates[1].NotIntactKind != cnxapi.CertificateRevisionMismatch ||
		p.Next == "" {
		t.Errorf("the page with the broken certificate: %+v", p)
	}
}
