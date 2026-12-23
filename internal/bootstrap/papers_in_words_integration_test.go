//go:build integration

package bootstrap_test

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"

	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
)

// The papers in the words a customer reads (order-text/0.3.0, shipment-text/0.3.0), sealed and read back on
// PostgreSQL 16: what left the paper is in the record. Quotations (quote-text/0.6.0) are in
// trd_quote_units_integration_test.go.

// oursOnPaper finds what a paper in words never prints: an ID with its revision, a hash, an instant, a code.
var oursOnPaper = regexp.MustCompile(`\br[0-9]+\b|[0-9a-f]{64}|T[0-9:.]+Z|(order|quote|bank|docs|shipment|amendment)\.[a-z0-9]|[a-z]_[a-z]`)

// shanghaiDay is the day of t where the fixtures' number sequences count it.
func shanghaiDay(t time.Time) string {
	return t.In(time.FixedZone("CST", 8*60*60)).Format(time.DateOnly)
}

// wordedOrderTemplate publishes a template of order-text/0.3.0 of kind that names account.
func (q *trdWorld) wordedOrderTemplate(id, kind, title, account string) polapi.ConfigRef {
	q.t.Helper()
	sections, _ := polapi.OrderDocumentSectionsFor(polapi.OrderRendererVersion030, kind)
	var clauses []string
	if slices.Contains(sections, "clauses") {
		clauses = []string{"Quality as per the approved sample."}
	}
	return q.configure(q.author, q.reviewer, polapi.KindOrderDocumentTemplate, id, 0, q.win.from, time.Time{}, polapi.ConfigData{
		OrderDocumentTemplate: &polapi.OrderDocumentTemplate{Name: id, DocumentKind: kind, Language: polapi.LanguageEn,
			RendererVersion: polapi.OrderRendererVersion030, Title: title, Sections: sections, Clauses: clauses,
			FooterNote: "合成测试，非真实合同", BankAccounts: []string{account}}}, true)
}

func TestOrderPapersInWordsKeepTheirRecord(t *testing.T) {
	d := newDocWorld(t, false)
	d.receivingAccount(d.author, d.reviewer, "bank.receipts", "USD", "USD-0001-1111")
	sc := d.wordedOrderTemplate("order.sc.words", polapi.OrderDocumentSalesContract, "SALES CONTRACT", "bank.receipts")
	pi := d.wordedOrderTemplate("order.pi.words", polapi.OrderDocumentProformaInvoice, "PROFORMA INVOICE", "bank.receipts")

	// The customer accepts with their own order number.
	a := d.activated("quote.1")
	reply := d.full("response.quote.1", "quote.1", 1, a.BusinessHash)
	reply.CustomerPONumber = "PO-7781"
	_, err := d.c.TRD.RecordResponse(d.author, reply)
	d.must(err)
	accepted, err := d.c.TRD.VerifyResponse(d.reviewer, d.verification("response.quote.1", "acceptance.quote.1", 1, a.BusinessHash))
	d.must(err)
	o, err := d.c.TRD.PrepareOrder(d.author, d.prepareCmd("order.quote.1", accepted))
	d.must(err)
	decided := d.reviewed(o, "review.quote.1")
	_, err = d.c.TRD.ActivateOrder(d.author, d.activateOrderCmd(o.ObjectID, decided.RowVersion, "review.quote.1"))
	d.must(err)
	id := o.ObjectID
	v := d.getOrder(id)
	quotation, err := d.c.TRD.GetFormalDocument(d.author, "quote.1", 1)
	d.must(err)

	generate := func(revision int64, hash, kind string, template, sequence polapi.ConfigRef) (trdapi.OrderDocument, []string) {
		t.Helper()
		_, err := d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(id, revision, hash, kind, template, sequence))
		d.must(err)
		doc := d.document(id, revision, kind)
		if found := oursOnPaper.FindAllString(string(doc.Content), -1); len(found) > 0 {
			t.Errorf("the %s prints %q of ours:\n%s", kind, found, doc.Content)
		}
		if doc.Document.RendererVersion != polapi.OrderRendererVersion030 || doc.Document.BankAccountRef == nil ||
			*doc.Document.BankAccountRef != (trdapi.ConfigRef{Kind: polapi.KindBankAccount, ID: "bank.receipts", Revision: 1}) {
			t.Errorf("the record of the %s: %+v", kind, doc.Document)
		}
		return doc, strings.Split(string(doc.Content), "\n")
	}
	says := func(lines []string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !slices.Contains(lines, w) {
				t.Errorf("no line %q in\n%s", w, strings.Join(lines, "\n"))
			}
		}
	}

	// The PI of revision 1, before any contract paper: the contract by its number alone.
	first, lines := generate(1, v.OrderHash, trdapi.DocumentProformaInvoice, pi, d.piSeq)
	says(lines, "Number: "+first.Document.Number, "Date: "+shanghaiDay(first.Document.CommittedAt), "Sales contract: "+v.OrderNumber,
		"Quotation: "+quotation.Formal.Number, "Buyer's order number: PO-7781",
		"Goods (amounts in USD):", "Total: USD 960.00", "Account number: USD-0001-1111")
	if slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, "Amendment: ") || strings.HasPrefix(l, "Version: ") }) {
		t.Errorf("the PI of the first revision:\n%s", first.Content)
	}

	// The customer reduces the order: the contract and PI of revision 2 name the amendment, and the PI the contract's day.
	am := d.approvedAmendment(id, "amendment.1", 1, v.OrderHash, "100")
	r2, err := d.c.TRD.ApplyAmendment(d.reviewer, d.applyCmd(id, "amendment.1", am.RowVersion))
	d.must(err)
	amendment := d.getOrder(id).Amendments[0]
	contract, lines := generate(2, r2.OrderHash, trdapi.DocumentSalesContract, sc, d.scSeq)
	day := shanghaiDay(contract.Document.CommittedAt)
	says(lines, "Number: "+v.OrderNumber, "Date: "+day, "Buyer's order number: PO-7781", "Amendment: "+amendment.Number+" of "+day, "Total: USD 800.00")
	_, lines = generate(2, r2.OrderHash, trdapi.DocumentProformaInvoice, pi, d.piSeq)
	says(lines, "Sales contract: "+v.OrderNumber+" of "+day, "Amendment: "+amendment.Number+" of "+day)

	// What other contexts print of the order.
	key := trdapi.OrderRevisionKey{OrderID: id, OrderRevision: 2}
	facts, err := d.c.TRD.ResolveOrderRevisions(d.author, []trdapi.OrderRevisionKey{key})
	d.must(err)
	if got := facts[key].References; got != (trdapi.OrderReferences{ContractNumber: v.OrderNumber, ContractDate: day, QuotationNumber: quotation.Formal.Number,
		CustomerOrderNumber: "PO-7781"}) {
		t.Errorf("the references of revision 2: %+v", got)
	}

	// A document of 0.2.0 names the account it printed as well, and has no day of its own; one of 0.1.0 names none.
	second := d.getOrder(d.activeOrder("quote.2").ObjectID)
	_, err = d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(second.OrderID, 1, second.OrderHash, trdapi.DocumentProformaInvoice,
		d.payingInvoice("order.pi.pay", "bank.receipts"), d.piSeq))
	d.must(err)
	if ref := d.document(second.OrderID, 1, trdapi.DocumentProformaInvoice).Document.BankAccountRef; ref == nil || ref.ID != "bank.receipts" || ref.Revision != 1 {
		t.Errorf("the account of a PI of 0.2.0: %+v", ref)
	}
	_, err = d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(second.OrderID, 1, second.OrderHash, trdapi.DocumentSalesContract, d.plain, d.scSeq))
	d.must(err)
	if ref := d.document(second.OrderID, 1, trdapi.DocumentSalesContract).Document.BankAccountRef; ref != nil {
		t.Errorf("the account of an S/C of 0.1.0: %+v", ref)
	}
	if n := d.count("company.A", "brant_trd.sales_order_document WHERE (renderer_version = 'order-text/0.3.0') = (document_date IS NOT NULL)"); n != 5 {
		t.Errorf("%d documents of 5 have a day exactly when they are of 0.3.0", n)
	}
	// The database keeps the rule.
	err = d.inTRD(func(ctx context.Context, exec bentopg.Executor) error {
		_, err := exec.Exec(ctx, `INSERT INTO brant_trd.sales_order_document SELECT (jsonb_populate_record(d, '{"document_date": null, "document_kind":
			"proforma_invoice", "idempotency_key": "k.direct"}')).* FROM brant_trd.sales_order_document d
			WHERE order_id = $1 AND order_revision = 2 AND document_kind = 'sales_contract'`, id)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "sales_order_document_document_date_check") {
		t.Errorf("a document of 0.3.0 without its day: %v", err)
	}
}

// An opening order whose deposit was settled before the cutoff: its contract names the old order and says so.
func TestTheContractOfAnOpeningOrderInWords(t *testing.T) {
	q := newCreditOrderWorld(t, "")
	q.receivingAccount(q.author, q.reviewer, "bank.receipts", "USD", "USD-0001-1111")
	cmd := q.openingCmd("o1", "EX-SC-0912")
	cmd.PaymentPlan = []trdapi.OpeningPayment{{StageID: "P1", AmountMinor: "0"}, {StageID: "P2", AmountMinor: "96000"}}
	o, err := q.c.TRD.RecordOpeningOrder(q.author, cmd)
	q.must(err)
	q.readyToActivate(o.ObjectID)
	_, err = q.c.TRD.DecideOpeningOrder(q.reviewer, q.openingDecision(o, trdapi.DecisionApprove))
	q.must(err)
	v := q.getOrder(o.ObjectID)
	_, err = q.c.TRD.GenerateOrderDocument(q.author, trdapi.GenerateOrderDocument{IdempotencyKey: q.key(), OrderID: v.OrderID, ExpectedOrderRevision: 1,
		ExpectedOrderHash: v.OrderHash, DocumentKind: trdapi.DocumentSalesContract, SequenceRef: tref(polapi.ConfigRef{Kind: polapi.KindNumberSequence,
			ConfigID: "order.seq", Revision: 1}), TemplateRef: tref(q.wordedOrderTemplate("order.sc.words", polapi.OrderDocumentSalesContract, "SALES CONTRACT",
			"bank.receipts"))})
	q.must(err)
	doc, err := q.c.TRD.GetOrderDocument(q.author, v.OrderID, 1, trdapi.DocumentSalesContract)
	q.must(err)
	text := string(doc.Content)
	for _, want := range []string{"\nOriginal order: EX-SC-0912 of 2026-08-03\n", "\nQuantities and amounts: ", " of the original order | USD 0.00 | settled\n",
		"\nAccount number: USD-0001-1111\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if found := oursOnPaper.FindAllString(text, -1); len(found) > 0 || strings.Contains(text, "Quotation:") || strings.Contains(text, "Buyer's order number:") {
		t.Errorf("%q in\n%s", found, text)
	}
	key := trdapi.OrderRevisionKey{OrderID: v.OrderID, OrderRevision: 1}
	facts, err := q.c.TRD.ResolveOrderRevisions(q.author, []trdapi.OrderRevisionKey{key})
	q.must(err)
	if got := facts[key].References; got != (trdapi.OrderReferences{ContractNumber: v.OrderNumber, ContractDate: shanghaiDay(doc.Document.CommittedAt),
		OriginalNumber: "EX-SC-0912", OriginalDate: "2026-08-03", OriginalShares: true}) {
		t.Errorf("the references: %+v", got)
	}
}

func TestShipmentPapersInWordsKeepTheirRecord(t *testing.T) {
	w := newFulDocWorld(t)
	w.receivingAccount(w.author, w.reviewer, "bank.receipts", "USD", "USD-0001-1111")
	worded := func(id, kind, language, title string, accounts ...string) polapi.ConfigRef {
		need, may := polapi.ShipmentDocumentSectionsFor(polapi.ShipmentRendererVersion030, kind)
		sections := slices.DeleteFunc(append(slices.Clone(need), may...), func(s string) bool { return s == "clauses" })
		return w.configure(w.author, w.reviewer, polapi.KindShipmentDocumentTemplate, id, 0, w.win.from, time.Time{}, polapi.ConfigData{
			ShipmentDocumentTemplate: &polapi.ShipmentDocumentTemplate{Name: id, DocumentKind: kind, Language: language,
				RendererVersion: polapi.ShipmentRendererVersion030, Title: title, Sections: sections, FooterNote: "合成测试单证，非真实贸易", BankAccounts: accounts}}, true)
	}
	w.ciEn = worded("ship.ci.words.en", polapi.ShipmentDocumentCommercialInvoice, polapi.LanguageEn, "COMMERCIAL INVOICE", "bank.receipts")
	w.ciZh = worded("ship.ci.words.zh", polapi.ShipmentDocumentCommercialInvoice, polapi.LanguageZhCN, "商业发票", "bank.receipts")
	w.plEn = worded("ship.pl.words.en", polapi.ShipmentDocumentPackingList, polapi.LanguageEn, "PACKING LIST")
	w.plZh = worded("ship.pl.words.zh", polapi.ShipmentDocumentPackingList, polapi.LanguageZhCN, "装箱单")

	// The customer has the contract; the invoice names it by its number and day.
	o := w.getOrder(w.order.ObjectID)
	_, err := w.c.TRD.GenerateOrderDocument(w.author, trdapi.GenerateOrderDocument{IdempotencyKey: w.key(), OrderID: o.OrderID, ExpectedOrderRevision: 1,
		ExpectedOrderHash: o.OrderHash, DocumentKind: trdapi.DocumentSalesContract, SequenceRef: tref(polapi.ConfigRef{Kind: polapi.KindNumberSequence,
			ConfigID: "order.seq", Revision: 1}), TemplateRef: tref(w.wordedOrderTemplate("order.sc.words", polapi.OrderDocumentSalesContract, "SALES CONTRACT",
			"bank.receipts"))})
	w.must(err)
	contract, err := w.c.TRD.GetOrderDocument(w.author, o.OrderID, 1, trdapi.DocumentSalesContract)
	w.must(err)
	day := shanghaiDay(contract.Document.CommittedAt)

	w.shipment("shipment.1", "commitment.1", "50")
	_, err = w.ful.RecordBooking(w.merch, w.bookingCmd("shipment.1", 0, w.forwarder, "DEHAM"))
	w.must(err)
	ci, err := w.ful.PrepareShipmentDocument(w.docs, w.ciCmd("docs.1", "shipment.1", 0))
	w.must(err)
	pl, err := w.ful.PrepareShipmentDocument(w.docs, w.plCmd("docs.1", "shipment.1", ci.RowVersion))
	w.must(err)
	_, err = w.ful.IssueShipmentDocuments(w.docs, fulapi.IssueShipmentDocuments{IdempotencyKey: w.key(), DocumentSetID: "docs.1", ExpectedVersion: pl.RowVersion})
	w.must(err)
	terms, err := w.c.POL.GetConfig(w.author, polapi.KindTradeTerms, w.trade.ConfigID)
	w.must(err)
	tt := terms.Revisions[0].Data.TradeTerms
	for _, c := range []struct {
		kind, language string
		want           []string
	}{
		{fulapi.DocumentCommercialInvoice, fulapi.LanguageEn, []string{"Sales contract: " + o.OrderNumber + " of " + day, "Goods (amounts in USD):",
			"1 | " + w.line.Sku.SkuID + " | Cotton shirt | 50 PCS | 8.00 | 400.00", "Total: USD 400.00", "Terms: " + tt.Incoterm + " " + tt.NamedPlace +
				" (Incoterms 2020)", "Account number: USD-0001-1111"}},
		{fulapi.DocumentCommercialInvoice, fulapi.LanguageZhCN, []string{"销售合同：" + o.OrderNumber + "（" + day + "）", "货物（金额币种 USD）：",
			"1 | " + w.line.Sku.SkuID + " | 棉质衬衫 | 50 PCS | 8.00 | 400.00", "合计：USD 400.00", "账号：USD-0001-1111"}},
		{fulapi.DocumentPackingList, fulapi.LanguageEn, []string{"Sales contract: " + o.OrderNumber + " of " + day,
			"1-5 | 5 | " + w.line.Sku.SkuID + " Cotton shirt, 10 PCS | 9.5 | 10.5 | 0.06", "Cartons: 5"}},
		{fulapi.DocumentPackingList, fulapi.LanguageZhCN, []string{"1-5 | 5 | " + w.line.Sku.SkuID + " 棉质衬衫，10 PCS | 9.5 | 10.5 | 0.06", "箱数：5"}},
	} {
		text := w.rendition("docs.1", c.kind, 1, c.language)
		lines := strings.Split(text, "\n")
		for _, want := range c.want {
			if !slices.Contains(lines, want) {
				t.Errorf("%s %s: no line %q in\n%s", c.kind, c.language, want, text)
			}
		}
		if found := oursOnPaper.FindAllString(strings.ReplaceAll(text, w.line.Sku.SkuID, ""), -1); len(found) > 0 {
			t.Errorf("%s %s prints %q of ours:\n%s", c.kind, c.language, found, text)
		}
	}
	// The reads name the account of the invoice, and a packing list has none.
	for _, x := range w.set("docs.1").Documents {
		want := x.DocumentKind == fulapi.DocumentCommercialInvoice
		if (x.BankAccountRef != nil) != want || want && *x.BankAccountRef != (fulapi.ConfigRef{Kind: polapi.KindBankAccount, ID: "bank.receipts", Revision: 1}) {
			t.Errorf("the account of the %s: %+v", x.DocumentKind, x.BankAccountRef)
		}
	}
	// Over HTTP too, as the schemas say it.
	const set = "/api/brant/v1/ful/document_sets/{id}"
	p, account := documentProbe(t, w.platform, w.tenant, "docs.1"), map[string]any{"kind": polapi.KindBankAccount, "id": "bank.receipts", "revision": float64(1)}
	p.get(set, "/api/brant/v1/ful/document_sets/docs.1")
	invoice, _ := p.get(set+"/documents/{kind}/versions/{version}/{language}",
		"/api/brant/v1/ful/document_sets/docs.1/documents/commercial_invoice/versions/1/en")["document"].(map[string]any)
	if ref, _ := invoice["bank_account_ref"].(map[string]any); !maps.Equal(ref, account) {
		t.Errorf("the account over HTTP: %v", invoice["bank_account_ref"])
	}
}
