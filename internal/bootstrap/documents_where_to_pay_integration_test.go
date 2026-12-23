//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The documents that ask for money say where to pay it (order-text/0.2.0, shipment-text/0.2.0; POL
// ReceivingAccount v1), on PostgreSQL 16.

// receivingAccount publishes the next revision of the company's receiving account id: number at the
// synthetic bank, in currency.
func (w *world) receivingAccount(editor, reviewer context.Context, id, currency, number string, edit ...func(*polapi.BankAccount)) polapi.ConfigRef {
	w.t.Helper()
	b := &polapi.BankAccount{OwnerKind: polapi.OwnerCompany, OwnerID: "company.A", BankName: "SYNTHETIC BANK, SHANGHAI BRANCH", AccountNumber: number,
		Currency: currency, Purpose: polapi.AccountReceipt, HolderName: "SYNTHETIC EXPORTER CO., LTD.", BIC: "SYNTCNSHXXX"}
	for _, e := range edit {
		e(b)
	}
	var version int64
	if v, err := w.c.POL.GetConfig(editor, polapi.KindBankAccount, id); err == nil {
		version = v.RootVersion
	}
	return w.configure(editor, reviewer, polapi.KindBankAccount, id, version, time.Now().UTC().Add(-time.Hour).Truncate(time.Second), time.Time{},
		polapi.ConfigData{BankAccount: b}, true)
}

// member provisions a person of the company with the permissions of role template code alone.
func (w *world) member(id, code string) context.Context {
	w.t.Helper()
	tpl, ok := authorization.TemplateByCode(code)
	if !ok {
		w.t.Fatal("no role template " + code)
	}
	return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", id), DataScope: "company", Permissions: slices.Clone(tpl.Permissions)})
}

// payingInvoice publishes PI template id of order-text/0.2.0 that names accounts.
func (d *docWorld) payingInvoice(id string, accounts ...string) polapi.ConfigRef {
	d.t.Helper()
	return d.configure(d.author, d.reviewer, polapi.KindOrderDocumentTemplate, id, 0, d.win.from, time.Time{}, polapi.ConfigData{
		OrderDocumentTemplate: &polapi.OrderDocumentTemplate{Name: id, DocumentKind: polapi.OrderDocumentProformaInvoice, Language: polapi.LanguageEn,
			RendererVersion: polapi.OrderRendererVersion020, Title: "PROFORMA INVOICE", Sections: []string{"seller", "buyer", "identity", "lines", "totals",
				"terms", "delivery", "payments", "bank", "notes"}, FooterNote: "合成测试，非真实合同", BankAccounts: accounts}}, true)
}

// A sales clerk, who sees the account masked, prepares a proforma invoice that states it whole: the
// number leaves POL only for the account a published template names. The document keeps the account it
// was prepared with when the account changes, and the next one prints the new revision. Without an
// account in force in the order's currency the document is refused and no number is spent.
func TestAProformaInvoiceSaysWhereToPay(t *testing.T) {
	d := newDocWorld(t, false)
	d.currency(d.author, d.reviewer, "EUR", d.win)
	d.receivingAccount(d.author, d.reviewer, "bank.receipts", "USD", "USD-0001-1111")
	d.receivingAccount(d.author, d.reviewer, "bank.eur", "EUR", "EUR-0001-1111")
	tpl, eurOnly := d.payingInvoice("order.pi.pay", "bank.eur", "bank.receipts"), d.payingInvoice("order.pi.eur", "bank.eur")
	clerk := d.member("clerk.1", "sales_clerk")
	v, err := d.c.POL.GetConfig(clerk, polapi.KindBankAccount, "bank.receipts")
	d.must(err)
	if b := v.Revisions[0].Data.BankAccount; b.AccountNumber != "*********1111" || b.BIC != "SYNTCNSHXXX" || b.HolderName != "SYNTHETIC EXPORTER CO., LTD." {
		t.Fatalf("the account as the clerk reads it: %+v", b)
	}

	first := d.getOrder(d.activeOrder("quote.1").ObjectID)
	issued := d.count("company.A", "brant_pol.issued_number")
	_, err = d.c.TRD.GenerateOrderDocument(clerk, d.generateCmd(first.OrderID, 1, first.OrderHash, trdapi.DocumentProformaInvoice, eurOnly, d.piSeq))
	if code(err) != kernel.CodeReferenceInvalid || path(err) != "/args/template_ref" || reasonOf(err) != "The template names no bank account in force in "+
		"USD; name one in a template revision, or publish the account: bank.eur is in EUR" {
		t.Fatalf("a template without an account in USD: %v", err)
	}
	if n := d.count("company.A", "brant_pol.issued_number"); n != issued {
		t.Fatalf("the refusal spent a number: %d, before %d", n, issued)
	}
	_, err = d.c.TRD.GenerateOrderDocument(clerk, d.generateCmd(first.OrderID, 1, first.OrderHash, trdapi.DocumentProformaInvoice, tpl, d.piSeq))
	d.must(err)
	doc := d.document(first.OrderID, 1, trdapi.DocumentProformaInvoice)
	const section = "\n\nBank details for payment by bank transfer:\nBeneficiary: SYNTHETIC EXPORTER CO., LTD.\nBank: SYNTHETIC BANK, SHANGHAI BRANCH\n" +
		"SWIFT/BIC: SYNTCNSHXXX\nAccount number: USD-0001-1111\nCurrency: USD\nBank account record: bank.receipts r1\n\n"
	if !strings.Contains(string(doc.Content), section) || doc.Document.RendererVersion != polapi.OrderRendererVersion020 {
		t.Fatalf("the PI (%s):\n%s", doc.Document.RendererVersion, doc.Content)
	}
	if e := doc.Document.Entries["pol:bank_account:bank.receipts@1"]; !strings.HasPrefix(e, "in_force/") {
		t.Errorf("the commit evidence of the account: %q", e)
	}

	// The account changes: the document does not, and the next order's prints the revision in force.
	d.receivingAccount(d.author, d.reviewer, "bank.receipts", "USD", "USD-0002-2222")
	if again := d.document(first.OrderID, 1, trdapi.DocumentProformaInvoice); string(again.Content) != string(doc.Content) {
		t.Fatalf("the PI after the account changed:\n%s", again.Content)
	}
	second := d.getOrder(d.activeOrder("quote.2").ObjectID)
	cmd := d.generateCmd(second.OrderID, 1, second.OrderHash, trdapi.DocumentProformaInvoice, tpl, d.piSeq)

	// The account changes once more while the document waits for its order: the document prepared with
	// the former account is refused.
	done := make(chan error, 1)
	held := false
	d.must(d.world.query("company.A", `SELECT quote_id FROM brant_trd.quote_root WHERE quote_id = 'quote.2' FOR UPDATE`, func(pgx.Rows) error {
		go func() {
			_, err := d.c.TRD.GenerateOrderDocument(clerk, cmd)
			done <- err
		}()
		if held = awaitInHold(t, "the generation waits for the quote root", func() bool { return lockWaiter(t, "brant_trd.quote_root") }, done); held {
			d.receivingAccount(d.author, d.reviewer, "bank.receipts", "USD", "USD-0003-3333")
		}
		return nil
	}))
	if !held {
		return
	}
	if err = <-done; code(err) != polapi.CodeConfigNotActive || path(err) != "/args/template_ref/bank_account" {
		t.Fatalf("a PI prepared with the account before the last change: %v", err)
	}
	_, err = d.c.TRD.GenerateOrderDocument(clerk, d.generateCmd(second.OrderID, 1, second.OrderHash, trdapi.DocumentProformaInvoice, tpl, d.piSeq))
	d.must(err)
	if text := string(d.document(second.OrderID, 1, trdapi.DocumentProformaInvoice).Content); !strings.Contains(text,
		"\nAccount number: USD-0003-3333\nCurrency: USD\nBank account record: bank.receipts r3\n") {
		t.Fatalf("the PI after the change:\n%s", text)
	}
}

// Paid by a letter of credit and a collection, an order asks for no transfer: its PI says so and
// prints no account, and needs none in the order's currency.
func TestAnOrderPaidThroughTheBanksPrintsNoAccount(t *testing.T) {
	paymentPlans.Store(t, &polapi.PaymentTerms{Name: "30% by L/C, 70% D/P", Stages: []polapi.PaymentStage{
		{StageID: "P1", Percent: "30", Trigger: polapi.TriggerAfterShipment, Instrument: polapi.InstrumentLetterOfCredit, ReleaseControl: polapi.ReleaseControlDocuments},
		{StageID: "P2", Percent: "70", Trigger: polapi.TriggerAfterShipment, Days: 30, Instrument: polapi.InstrumentDocumentsAgainstPayment,
			ReleaseControl: polapi.ReleaseControlDocuments}}})
	defer paymentPlans.Delete(t)
	d := newDocWorld(t, false)
	d.currency(d.author, d.reviewer, "EUR", d.win)
	d.receivingAccount(d.author, d.reviewer, "bank.eur", "EUR", "EUR-0001-1111")
	_, o := d.prepared("quote.1")
	v := d.getOrder(o.ObjectID)
	_, err := d.c.TRD.GenerateOrderDocument(d.author, d.generateCmd(v.OrderID, 1, v.OrderHash, trdapi.DocumentProformaInvoice,
		d.payingInvoice("order.pi.pay", "bank.eur"), d.piSeq))
	d.must(err)
	if text := string(d.document(v.OrderID, 1, trdapi.DocumentProformaInvoice).Content); strings.Contains(text, "SWIFT") || !strings.Contains(text,
		"\n\nBank details: this document asks for no bank transfer.\nPaid through the banks: P1 (30%, letter of credit); P2 (70%, documents against payment)\n\n") {
		t.Fatalf("the PI:\n%s", text)
	}
}

// The commercial invoice in both languages, prepared by documentation, who sees the account masked. A
// draft whose account changed is not issued; prepared again it prints the revision in force; the issued
// version keeps its account through the next change.
func TestACommercialInvoiceSaysWhereToPay(t *testing.T) {
	w := newFulDocWorld(t)
	ed, rv := w.author, w.reviewer
	w.receivingAccount(ed, rv, "bank.receipts", "USD", "USD-0001-1111")
	paying := func(id, language, title string, accounts ...string) polapi.ConfigRef {
		return w.configure(ed, rv, polapi.KindShipmentDocumentTemplate, id, 0, w.win.from, time.Time{}, polapi.ConfigData{
			ShipmentDocumentTemplate: &polapi.ShipmentDocumentTemplate{Name: id, DocumentKind: polapi.ShipmentDocumentCommercialInvoice, Language: language,
				RendererVersion: polapi.ShipmentRendererVersion020, Title: title, Sections: []string{"seller", "buyer", "consignee", "notify", "identity",
					"shipment", "lines", "totals", "terms", "bank", "marks", "signatures", "notes"}, FooterNote: "合成测试单证，非真实贸易", BankAccounts: accounts}}, true)
	}
	oldEn := w.ciEn
	w.ciEn, w.ciZh = paying("ship.ci.pay.en", polapi.LanguageEn, "COMMERCIAL INVOICE", "bank.receipts"), paying("ship.ci.pay.zh", polapi.LanguageZhCN, "商业发票", "bank.receipts")
	w.shipment("shipment.1", "commitment.1", "50")
	_, err := w.ful.RecordBooking(w.merch, w.bookingCmd("shipment.1", 0, w.forwarder, "DEHAM"))
	w.must(err)

	mixed := w.ciCmd("docs.1", "shipment.1", 0)
	mixed.Templates[0] = ref(oldEn)
	if _, err = w.ful.PrepareShipmentDocument(w.docs, mixed); code(err) != kernel.CodeReferenceInvalid || path(err) != "/args/templates/1" {
		t.Fatalf("one language that says where to pay and one that does not: %v", err)
	}
	ci, err := w.ful.PrepareShipmentDocument(w.docs, w.ciCmd("docs.1", "shipment.1", 0))
	w.must(err)
	_, err = w.ful.PrepareShipmentDocument(w.docs, w.plCmd("docs.1", "shipment.1", ci.RowVersion))
	w.must(err)
	says := func(version int64, number, revision string) {
		t.Helper()
		for language, want := range map[string]string{
			fulapi.LanguageEn: "\n\nBank details for payment by bank transfer:\nBeneficiary: SYNTHETIC EXPORTER CO., LTD.\nBank: SYNTHETIC BANK, SHANGHAI BRANCH\n" +
				"SWIFT/BIC: SYNTCNSHXXX\nAccount number: " + number + "\nCurrency: USD\nBank account record: bank.receipts " + revision + "\n\n",
			fulapi.LanguageZhCN: "\n\n汇款收款账户：\n收款人：SYNTHETIC EXPORTER CO., LTD.\n开户行：SYNTHETIC BANK, SHANGHAI BRANCH\n" +
				"SWIFT/BIC：SYNTCNSHXXX\n账号：" + number + "\n币种：USD\n账户档案：bank.receipts " + revision + "\n\n",
		} {
			if text := w.rendition("docs.1", fulapi.DocumentCommercialInvoice, version, language); !strings.Contains(text, want) {
				t.Errorf("version %d in %s:\n%s", version, language, text)
			}
		}
	}
	says(1, "USD-0001-1111", "r1")

	w.receivingAccount(ed, rv, "bank.receipts", "USD", "USD-0002-2222")
	issue := func(expected int64) error {
		_, err := w.ful.IssueShipmentDocuments(w.docs, fulapi.IssueShipmentDocuments{IdempotencyKey: w.key(), DocumentSetID: "docs.1", ExpectedVersion: expected})
		return err
	}
	if err = issue(2); code(err) != polapi.CodeConfigNotActive || path(err) != "/commercial_invoice/1/bank_account" {
		t.Fatalf("an invoice that names the former account: %v", err)
	}
	_, err = w.ful.PrepareShipmentDocument(w.docs, w.ciCmd("docs.1", "shipment.1", 2))
	w.must(err)
	w.must(issue(3))
	w.receivingAccount(ed, rv, "bank.receipts", "USD", "USD-0003-3333")
	says(1, "USD-0001-1111", "r1")
	says(2, "USD-0002-2222", "r2")
}

// Who approves a bank account reads its whole number: a publisher without pol.read_sensitive, who would
// approve a masked one, is refused, with every other permission. A template names accounts a customer
// can pay to, when it is saved.
func TestABankAccountIsPublishedByWhoReadsItsNumber(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	w.currency(editor, reviewer, "USD", newWindow())
	without := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "publisher"), DataScope: "company", Team: "trade",
		Permissions: slices.DeleteFunc(slices.Clone(allPermissions), func(p string) bool { return p == "pol.read_sensitive" })})
	saved, err := w.saveConfig(editor, polapi.KindBankAccount, "bank.receipts", 0, time.Now().UTC().Add(-time.Hour).Truncate(time.Second), time.Time{},
		polapi.ConfigData{BankAccount: &polapi.BankAccount{OwnerKind: polapi.OwnerCompany, OwnerID: "company.A", BankName: "synthetic bank",
			AccountNumber: "USD-0001-1111", Currency: "USD", Purpose: polapi.AccountReceipt}})
	w.must(err)
	if _, err = w.publish(without, polapi.KindBankAccount, "bank.receipts", saved.RowVersion, 1); code(err) != kernel.CodePermissionDenied || path(err) != "/args/kind" {
		t.Fatalf("a publisher who reads the number masked: %v", err)
	}
	if _, err = w.publish(editor, polapi.KindBankAccount, "bank.receipts", saved.RowVersion, 1); err == nil {
		t.Fatal("the last editor publishes the account")
	}
	_, err = w.publish(reviewer, polapi.KindBankAccount, "bank.receipts", saved.RowVersion, 1)
	w.must(err)
	need, _ := polapi.OrderDocumentSectionsFor(polapi.OrderRendererVersion020, polapi.OrderDocumentProformaInvoice)
	_, err = w.saveConfig(editor, polapi.KindOrderDocumentTemplate, "pi", 0, newWindow().from, time.Time{}, polapi.ConfigData{
		OrderDocumentTemplate: &polapi.OrderDocumentTemplate{Name: "pi", DocumentKind: polapi.OrderDocumentProformaInvoice, Language: polapi.LanguageEn,
			RendererVersion: polapi.OrderRendererVersion020, Title: "PROFORMA INVOICE", Sections: need, FooterNote: "n", BankAccounts: []string{"bank.receipts"}}})
	if code(err) != kernel.CodeReferenceInvalid || path(err) != "/args/data/bank_accounts/0" {
		t.Fatalf("a template with an account without a BIC: %v", err)
	}
}
