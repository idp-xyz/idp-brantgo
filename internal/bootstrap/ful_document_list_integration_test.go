//go:build integration

package bootstrap_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// shipment_document_set.list and the sight of a document set (owner 2026-12-22: whoever sees the
// shipment sees its documents). The sets of the merchandiser's, the buyer's and east's shipments are
// prepared by a documentation clerk of no team. The set, its rendered documents and its insurance are
// read by exactly those who read its shipment and by the clerk, whose own data scope covers no
// shipment; a set is listed to a caller exactly when the read by ID shows it. An entry states what the
// read by ID shows. Each filter narrows, the cursor pages to the end, a refused query is audited, and a
// caller without ful.read is refused. The sight is of the reads alone: a caller who sees the set
// through the shipment only cannot issue it.
func TestDocumentSetsAreSeenWithTheirShipment(t *testing.T) {
	w := newGoodsFlow(t).withQuality().withShipments()
	m := w.c.FUL
	for _, id := range []string{"sh.a", "sh.b"} {
		w.issuedBillOfLading(m, id)
	}
	f := w.docFixture()
	sh, err := m.GetShipment(w.merch, "sh.c")
	w.must(err)
	draft := func(expected int64) {
		t.Helper()
		_, err := m.PrepareShipmentDocument(f.ctx, fulapi.PrepareShipmentDocument{IdempotencyKey: w.key(), DocumentSetID: "docs.sh.c", ShipmentID: "sh.c",
			ExpectedVersion: expected, DocumentKind: fulapi.DocumentCommercialInvoice, Templates: []fulapi.ConfigRef{ref(f.ci)}, SequenceRef: refp(f.ciSeq),
			SellerRef: refp(w.company), Particulars: &fulapi.Particulars{Descriptions: []fulapi.Description{{SkuID: sh.Lines[0].SkuID,
				Language: fulapi.LanguageEn, Text: "Goods"}}}})
		w.must(err)
	}
	draft(0)
	draft(1) // version 2; version 1 is superseded

	// The clerk's grant narrows to its own records: it owns the three sets and no shipment.
	clerk := w.provision(goodsGrant(w.world, "docs.fixture", "own", "", append([]string{fulapi.CommandIssueShipmentDocuments}, goodsReaders...)))
	lead := w.provision(goodsGrant(w.world, "gf.lead", "company", "", goodsReaders))
	east := w.provision(goodsGrant(w.world, "gf.eastdocs", "team", "east", append([]string{fulapi.CommandIssueShipmentDocuments}, goodsReaders...)))
	callers := append([]listCaller{{"the merchandiser", w.merch}, {"a company reader", lead}, {"the buyer's team", w.buyMate}, {"east's team", w.eastMate},
		{"the author's team", w.mate}, {"another own-scope actor", w.solo}, {"another company", w.outside}}, otherCallers(w.world, "gfd", goodsReaders)...)
	universe := []string{"docs.sh.a", "docs.sh.b", "docs.sh.c"}

	page := func(ctx context.Context, q fulapi.DocumentSetListQuery) []string {
		t.Helper()
		p, err := m.ListDocumentSets(ctx, q)
		w.must(err)
		ids := []string{}
		for _, s := range p.DocumentSets {
			ids = append(ids, s.DocumentSetID)
		}
		return ids
	}
	all := func(ctx context.Context) []string { return page(ctx, fulapi.DocumentSetListQuery{}) }
	reads := map[string]func(context.Context, string) error{
		"document set": func(ctx context.Context, id string) error { _, err := m.GetDocumentSet(ctx, id); return err },
		"insurance":    func(ctx context.Context, id string) error { _, err := m.GetInsurance(ctx, id); return err },
		"rendition": func(ctx context.Context, id string) error {
			_, err := m.GetShipmentDocument(ctx, id, fulapi.DocumentCommercialInvoice, 1, fulapi.LanguageEn)
			return err
		},
		"shipment of the set": func(ctx context.Context, id string) error {
			_, err := m.GetShipment(ctx, strings.TrimPrefix(id, "docs."))
			return err
		},
	}
	for what, get := range reads {
		sameSight(t, what, callers, universe, all, get)
		if what != "shipment of the set" {
			sameSight(t, what, []listCaller{{"the clerk who prepared them", clerk}}, universe, all, get)
		} else if err := get(clerk, "docs.sh.a"); code(err) != kernel.CodeNotFound {
			t.Errorf("the clerk's own scope reads the merchandiser's shipment: %v", err)
		}
	}
	everything := []string{"docs.sh.c", "docs.sh.b", "docs.sh.a"}
	for name, want := range map[string][]string{"the merchandiser": everything, "the buyer's team": {"docs.sh.b"}, "east's team": {"docs.sh.c"},
		"the author's team": {}, "another own-scope actor": {}, "another company": {}, "another tenant": {}} {
		for _, c := range callers {
			if c.name == name {
				if got := all(c.ctx); !slices.Equal(got, want) {
					t.Errorf("%s lists %v, want %v (most recently created first)", name, got, want)
				}
			}
		}
	}
	if got := all(clerk); !slices.Equal(got, everything) {
		t.Errorf("the clerk lists %v", got)
	}
	// Reading a set through its shipment is not commanding it.
	_, err = m.IssueShipmentDocuments(east, fulapi.IssueShipmentDocuments{IdempotencyKey: w.key(), DocumentSetID: "docs.sh.c", ExpectedVersion: 2})
	if code(err) != kernel.CodeNotFound {
		t.Errorf("east's team issues a set it sees through its shipment: %v", err)
	}

	// Every entry states what the read by ID shows of the set.
	p, err := m.ListDocumentSets(w.merch, fulapi.DocumentSetListQuery{})
	w.must(err)
	numbers := map[string]string{}
	for _, e := range p.DocumentSets {
		v, err := m.GetDocumentSet(w.merch, e.DocumentSetID)
		w.must(err)
		s, err := m.GetShipment(w.merch, e.ShipmentID)
		w.must(err)
		live := []fulapi.DocumentSummary{}
		for _, d := range v.Documents {
			if d.Status != fulapi.DocumentSuperseded {
				live = append(live, fulapi.DocumentSummary{DocumentKind: d.DocumentKind, Version: d.Version, Status: d.Status, Number: d.Number,
					PreparedAt: d.PreparedAt, IssuedAt: d.IssuedAt})
			}
			numbers[e.DocumentSetID+" "+d.DocumentKind] = d.Number
		}
		if e.Status != v.Status || e.RowVersion != v.RowVersion || e.ShipmentID != v.ShipmentID || e.ShipmentNumber == "" ||
			e.ShipmentNumber != v.ShipmentNumber || v.ShipmentNumber != s.Number || e.ShipmentStatus != v.ShipmentStatus || v.ShipmentStatus != s.Status ||
			e.CustomerID != v.CustomerID || v.CustomerID != s.CustomerID || e.OrderID != v.Order.OrderID || e.OrderRevision != v.Order.OrderRevision ||
			e.IssueCount != int64(len(v.Issues)) || e.OwnerActorID != v.CreatedBy.ID || e.CreatedBy != v.CreatedBy || !e.CreatedAt.Equal(v.CreatedAt) ||
			fmt.Sprint(e.Documents) != fmt.Sprint(live) {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}
	if c := p.DocumentSets[0]; c.Status != fulapi.DocumentDraft || len(c.Documents) != 1 || c.Documents[0].Version != 2 || c.IssueCount != 0 {
		t.Errorf("docs.sh.c is listed %+v", c)
	}
	if a := p.DocumentSets[2]; a.Status != fulapi.DocumentIssued || len(a.Documents) != 3 || a.Documents[2].DocumentKind != fulapi.DocumentBillOfLading ||
		a.Documents[2].IssuedAt.IsZero() || a.IssueCount != 1 || a.ShipmentStatus != fulapi.StatusConfirmed {
		t.Errorf("docs.sh.a is listed %+v", a)
	}
	v, err := m.GetDocumentSet(w.merch, "docs.sh.a")
	w.must(err)
	if b := v.Documents[2].BillOfLading; b == nil || b.Number != "BL-sh.a" || b.FileID != "file.bl.sh.a" || b.Vessel != "SYNTHETIC STAR" ||
		b.ShippedOnBoard != "2026-12-20" || b.Consignee.Name != "customer.1" || b.Packages != 1 {
		t.Errorf("the bill of lading record of docs.sh.a: %+v", b)
	}

	now := time.Now()
	stamp := func(d time.Duration) string { return kernel.FormatTimestamp(now.Add(d)) }
	customer := p.DocumentSets[0].CustomerID
	for _, c := range []struct {
		q    fulapi.DocumentSetListQuery
		want []string
	}{
		{fulapi.DocumentSetListQuery{Status: fulapi.DocumentDraft}, []string{"docs.sh.c"}},
		{fulapi.DocumentSetListQuery{Status: fulapi.DocumentIssued}, []string{"docs.sh.b", "docs.sh.a"}},
		{fulapi.DocumentSetListQuery{ShipmentID: "sh.b"}, []string{"docs.sh.b"}},
		{fulapi.DocumentSetListQuery{ShipmentID: "sh.x"}, []string{}},
		{fulapi.DocumentSetListQuery{OrderID: w.order.ObjectID}, everything},
		{fulapi.DocumentSetListQuery{OrderID: "order.none"}, []string{}},
		{fulapi.DocumentSetListQuery{CustomerID: customer}, everything},
		{fulapi.DocumentSetListQuery{CustomerID: "customer.none"}, []string{}},
		{fulapi.DocumentSetListQuery{Number: numbers["docs.sh.b commercial_invoice"]}, []string{"docs.sh.b"}},
		{fulapi.DocumentSetListQuery{Number: "BL-sh.a"}, []string{"docs.sh.a"}},
		{fulapi.DocumentSetListQuery{Number: "bl-sh.a"}, []string{}}, // exact
		{fulapi.DocumentSetListQuery{Search: "bl-SH."}, []string{"docs.sh.b", "docs.sh.a"}},
		{fulapi.DocumentSetListQuery{Search: "DOCS.sh.c"}, []string{"docs.sh.c"}},
		{fulapi.DocumentSetListQuery{Search: strings.ToLower(p.DocumentSets[1].ShipmentNumber)}, []string{"docs.sh.b"}},
		{fulapi.DocumentSetListQuery{Search: "%"}, []string{}},
		{fulapi.DocumentSetListQuery{From: stamp(-time.Hour), Until: stamp(time.Hour)}, everything},
		{fulapi.DocumentSetListQuery{From: stamp(time.Hour)}, []string{}},
		{fulapi.DocumentSetListQuery{Until: stamp(-time.Hour)}, []string{}},
		{fulapi.DocumentSetListQuery{Status: fulapi.DocumentIssued, ShipmentID: "sh.a", OrderID: w.order.ObjectID, CustomerID: customer, Number: "BL-sh.a",
			Search: "sh.", From: stamp(-time.Hour), Until: stamp(time.Hour)}, []string{"docs.sh.a"}},
	} {
		if got := page(w.merch, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	// A filter does not widen the sight.
	if got := page(w.buyMate, fulapi.DocumentSetListQuery{Number: "BL-sh.a"}); len(got) != 0 {
		t.Errorf("the buyer's team finds the merchandiser's bill of lading: %v", got)
	}

	paged, after := []string{}, ""
	for range 4 {
		p, err := m.ListDocumentSets(w.merch, fulapi.DocumentSetListQuery{Limit: 1, After: after})
		w.must(err)
		for _, s := range p.DocumentSets {
			paged = append(paged, s.DocumentSetID)
		}
		if after = p.Next; after == "" {
			break
		}
	}
	if !slices.Equal(paged, everything) || after != "" {
		t.Errorf("paged %v, last cursor %q", paged, after)
	}

	bad := []fulapi.DocumentSetListQuery{{Status: "superseded"}, {ShipmentID: "a b"}, {OrderID: "has space"}, {CustomerID: "a b"}, {Number: "a\nb"},
		{Search: "a\x01b"}, {From: "2026-01-01"}, {Until: "soon"}, {From: "2026-02-01T00:00:00Z", Until: "2026-02-01T00:00:00Z"}, {After: "x"},
		{Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range bad {
		if _, err = m.ListDocumentSets(w.merch, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = m.ListDocumentSets(w.none, fulapi.DocumentSetListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	trail, err := m.Audit(lead)
	w.must(err)
	if refused, read := auditedList(trail, fulapi.CommandListDocumentSets); refused != len(bad) || read == 0 {
		t.Errorf("%d refused (want %d) and %d answered entries in the audit trail", refused, len(bad), read)
	}
}

// The response schemas of the reads the page 出运单证 is built on (owner 2026-12-22) say what the
// handlers write: the list, the set by ID, a rendered document with its bytes in Base64, the insurance
// and a business file, read over HTTP on a CIF set with every kind of document, a superseded version,
// an issue with an acknowledged difference and a signed copy. What the fixtures do not reach is listed.
func TestDocumentSetReadsAnswerWhatTheirSchemasSay(t *testing.T) {
	const api = "/api/brant/v1"
	w := newFulInsWorld(t)
	o := w.insuredOrder("quote.b2")
	cif := w.tradeTerms("CIF")
	o = w.amended(o, "amendment.b2", "900", "9.20", cif)
	w.documented(o, "shipment.b2", "docs.b2", "commitment.b2", "900", 850)
	prepare := func(cmd fulapi.PrepareShipmentDocument) {
		t.Helper()
		cmd.IdempotencyKey, cmd.DocumentSetID, cmd.ShipmentID = w.key(), "docs.b2", "shipment.b2"
		_, err := w.ful.PrepareShipmentDocument(w.docs, cmd)
		w.must(err)
	}
	_, err := w.file(w.docs, "file.bl", "bl.txt", evdapi.MimeText, "SYNTHETIC B/L COSU0001", "")
	w.must(err)
	_, err = w.file(w.docs, "file.co", "co.txt", evdapi.MimeText, "SYNTHETIC C/O", "")
	w.must(err)
	prepare(fulapi.PrepareShipmentDocument{ExpectedVersion: 2, DocumentKind: fulapi.DocumentBillOfLading, EvidenceIDs: []string{"evidence"},
		BillOfLading: &fulapi.BillOfLading{Number: "COSU0001", FileID: "file.bl", Vessel: "SYNTHETIC STAR", Voyage: "026E", PortOfLoading: "CNSHA",
			PortOfDischarge: "DEHAM", ShippedOnBoard: "2026-12-20", Consignee: fulapi.DocumentParty{Name: "customer.1", Address: "合成买方地址\n上海"},
			Notify: &fulapi.DocumentParty{Name: "notify.1", Address: "合成通知方地址"}, Marks: "BUYER GMBH", Packages: 85, GrossWeightKg: "425",
			VolumeCbm: "4.25", ContainerNumbers: []string{"COSU1234567"}}})
	prepare(fulapi.PrepareShipmentDocument{ExpectedVersion: 3, DocumentKind: fulapi.DocumentCertificateOfOrigin,
		Certificate: &fulapi.CertificateOfOrigin{Number: "CO-1", FileID: "file.co", Issuer: "合成贸促会（测试）", IssuedOn: "2026-12-19"}})
	for i, premium := range []string{"15.00", "12.00"} {
		_, err = w.ful.RecordInsurance(w.docs, w.policyCmd("docs.b2", "shipment.b2", int64(4+i), "8602.00", premium))
		w.must(err)
	}
	p := documentProbe(t, w.platform, w.tenant, "docs.1")
	set := api + "/ful/document_sets/{id}"
	p.get(set, api+"/ful/document_sets/docs.b2") // unreconciled
	var acks []fulapi.Acknowledgement
	for _, d := range w.set("docs.b2").Reconciliation.Differences {
		acks = append(acks, fulapi.Acknowledgement{Path: d.Path, Reason: "合成测试：差异已核对"})
	}
	_, err = w.ful.IssueShipmentDocuments(w.docs, fulapi.IssueShipmentDocuments{IdempotencyKey: w.key(), DocumentSetID: "docs.b2", ExpectedVersion: 6,
		Acknowledgements: acks})
	w.must(err)
	w.scan("file.stamped", "STAMPED COPY")
	_, err = w.ful.RecordSignedShipmentDocument(w.docs, fulapi.RecordSignedShipmentDocument{IdempotencyKey: w.key(), DocumentSetID: "docs.b2",
		DocumentKind: fulapi.DocumentCommercialInvoice, Version: 1, Language: fulapi.LanguageEn, FileID: "file.stamped", EvidenceIDs: []string{"evidence"}})
	w.must(err)
	w.shipment("shipment.1", "commitment.1", "50")
	_, err = w.ful.PrepareShipmentDocument(w.docs, w.ciCmd("docs.1", "shipment.1", 0))
	w.must(err)
	_, err = w.evaluateRelease(w.ful, "shipment.b2", fulapi.ScopeDocuments)
	w.must(err)

	list := api + "/ful/document_sets"
	listsAnswer(t, p, map[string][]string{list: {"", "?limit=1", "?status=draft", "?status=issued&shipment_id=shipment.b2&number=COSU0001&q=cosu",
		"?order_id=" + o.ObjectID, "?customer_id=customer.none"}})
	rendition := set + "/documents/{kind}/versions/{version}/{language}"
	file := p.get(rendition, api+"/ful/document_sets/docs.b2/documents/commercial_invoice/versions/1/zh-CN")
	if b, err := base64.StdEncoding.DecodeString(fmt.Sprint(file["content"])); err != nil || !strings.HasPrefix(string(b), "商业发票") {
		t.Errorf("the rendition's bytes: %v %q", err, b)
	}
	readsAnswerBut(t, p, map[string][]string{
		set:                     {api + "/ful/document_sets/docs.b2", api + "/ful/document_sets/docs.1"},
		set + "/insurance":      {api + "/ful/document_sets/docs.b2/insurance", api + "/ful/document_sets/docs.1/insurance"},
		rendition:               {api + "/ful/document_sets/docs.b2/documents/packing_list/versions/1/en"},
		api + "/evd/files/{id}": {api + "/evd/files/file.bl"},
	}, map[string][]string{
		// A certificate of origin bound to CNX's result: TestCertificateOfOriginRecordOnAShipmentDocumentSet; a line released on a
		// concession: S5R-D18's tests; an owner with a team: TestIssuedShipmentDocumentsAreFiledAndMailed; the account an invoice
		// asks to be paid to: TestShipmentPapersInWordsKeepTheirRecord.
		set:                {"documents[].bank_account_ref*", "documents[].certificate.certificate_ref*", "quality_concessions"},
		set + "/insurance": {"current.costing.reason", "versions[].costing.reason"}, // a premium that could not be compared
		rendition:          {"document.bank_account_ref*", "document.evidence_ids", "document.superseded_at", "owner_team_id"},
		// Of a formal file and of versions of a file: TestEVDLists and TestIssuedShipmentDocumentsAreListedAsFormalFiles.
		api + "/evd/files/{id}": {"formal*", "supersedes_file_id", "superseded_by_file_id"},
	})
	unseenAsMissing(t, documentProbe(t, w.platform, w.tenant, "docs.1").client, [][2]string{
		{list + "/docs.none", list + "/docs.none2"}, {list + "/docs.none/insurance", list + "/docs.none2/insurance"}})
}
