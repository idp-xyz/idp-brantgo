package api

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// What a payer abroad needs is optional on a bank account and closed in form: a BIC of 8 or 11
// characters, texts of one line (a line break would forge a line of the document that prints it), and an
// intermediary bank with its BIC or neither.
func TestBankAccountForAPayerAbroad(t *testing.T) {
	for _, c := range []struct {
		edit func(*BankAccount)
		want string
	}{
		{func(*BankAccount) {}, "OK"},
		{func(b *BankAccount) { b.BankAddress = "1 Synthetic Road, Shanghai" }, "OK"},
		{func(b *BankAccount) {
			b.IntermediaryBankName, b.IntermediaryBIC = "SYNTHETIC BANK NEW YORK", "SYNTUS33"
		}, "OK"},
		{func(b *BankAccount) { b.BIC = "SYNTCNSH" }, "OK"},
		{func(b *BankAccount) { b.BIC = "SYNTCNSHXX" }, "SCHEMA_INVALID /args/data/bic"},
		{func(b *BankAccount) { b.BIC = "syntcnsh" }, "SCHEMA_INVALID /args/data/bic"},
		{func(b *BankAccount) { b.BIC = "SYNT CNSH" }, "SCHEMA_INVALID /args/data/bic"},
		{func(b *BankAccount) { b.BIC = "SYNTCNSH\n" }, "SCHEMA_INVALID /args/data/bic"},
		{func(b *BankAccount) { b.HolderName = "SYNTHETIC EXPORTER\nAccount number: 999" }, "SCHEMA_INVALID /args/data/holder_name"},
		{func(b *BankAccount) { b.HolderName = strings.Repeat("x", 501) }, "SCHEMA_INVALID /args/data/holder_name"},
		{func(b *BankAccount) { b.BankAddress = " " }, "SCHEMA_INVALID /args/data/bank_address"},
		{func(b *BankAccount) { b.IntermediaryBIC = "SYNTUS33" }, "SCHEMA_INVALID /args/data/intermediary_bank_name"},
		{func(b *BankAccount) { b.IntermediaryBankName = "SYNTHETIC BANK NEW YORK" }, "SCHEMA_INVALID /args/data/intermediary_bank_name"},
		{func(b *BankAccount) { b.IntermediaryBankName, b.IntermediaryBIC = "SYNTHETIC BANK NEW YORK", "33" }, "SCHEMA_INVALID /args/data/intermediary_bic"},
	} {
		d := valid()[KindBankAccount]
		d.BankAccount.HolderName, d.BankAccount.BIC = "SYNTHETIC EXPORTER CO., LTD.", "SYNTCNSHXXX"
		c.edit(d.BankAccount)
		if got := code(save(KindBankAccount, d).Validate()); got != c.want {
			t.Errorf("%+v: %s, want %s", *d.BankAccount, got, c.want)
		}
	}
}

// A template prints bank accounts exactly from renderer version 0.2.0 on, in its section bank; a
// packing list never does.
func TestTemplatesThatPrintBankAccounts(t *testing.T) {
	pay := func(version string, sections *[]string, accounts *[]string, renderer *string) {
		*renderer, *sections, *accounts = version, append(*sections, DocumentSectionBank), []string{"bank.usd", "bank.eur"}
	}
	order := func(edit func(*OrderDocumentTemplate)) (string, ConfigData) {
		d := valid()[KindOrderDocumentTemplate]
		x := d.OrderDocumentTemplate
		pay(OrderRendererVersion020, &x.Sections, &x.BankAccounts, &x.RendererVersion)
		edit(x)
		return KindOrderDocumentTemplate, d
	}
	invoice := func(edit func(*ShipmentDocumentTemplate)) (string, ConfigData) {
		d := valid()[KindShipmentDocumentTemplate]
		x := d.ShipmentDocumentTemplate
		pay(ShipmentRendererVersion020, &x.Sections, &x.BankAccounts, &x.RendererVersion)
		edit(x)
		return KindShipmentDocumentTemplate, d
	}
	check := func(want string) func(string, ConfigData) {
		return func(kind string, d ConfigData) {
			t.Helper()
			if got := code(save(kind, d).Validate()); got != want {
				t.Errorf("%s: %s, want %s", kind, got, want)
			}
		}
	}
	check("OK")(order(func(*OrderDocumentTemplate) {}))
	check("OK")(invoice(func(*ShipmentDocumentTemplate) {}))
	check("SCHEMA_INVALID /args/data/sections/11")(order(func(x *OrderDocumentTemplate) { x.RendererVersion = OrderRendererVersion }))
	check("SCHEMA_INVALID /args/data/sections")(order(func(x *OrderDocumentTemplate) { x.Sections = x.Sections[:len(x.Sections)-1] }))
	check("SCHEMA_INVALID /args/data/bank_accounts")(order(func(x *OrderDocumentTemplate) { x.BankAccounts = nil }))
	check("SCHEMA_INVALID /args/data/bank_accounts/1")(order(func(x *OrderDocumentTemplate) { x.BankAccounts[1] = "bank.usd" }))
	check("SCHEMA_INVALID /args/data/bank_accounts/0")(order(func(x *OrderDocumentTemplate) { x.BankAccounts[0] = "a bank" }))
	check("SCHEMA_INVALID /args/data/bank_accounts")(order(func(x *OrderDocumentTemplate) {
		x.BankAccounts = make([]string, MaxDocumentBankAccounts+1)
	}))
	check("SCHEMA_INVALID /args/data/bank_accounts")(order(func(x *OrderDocumentTemplate) { // the accounts of a template that prints none
		x.RendererVersion, x.Sections = OrderRendererVersion, x.Sections[:len(x.Sections)-1]
	}))
	check("SCHEMA_INVALID /args/data/renderer_version")(order(func(x *OrderDocumentTemplate) { x.RendererVersion = "order-text/0.4.0" }))
	check("SCHEMA_INVALID /args/data/renderer_version")(invoice(func(x *ShipmentDocumentTemplate) { x.DocumentKind = ShipmentDocumentPackingList }))
	check("SCHEMA_INVALID /args/data/document_kind")(invoice(func(x *ShipmentDocumentTemplate) { x.DocumentKind = "bill_of_lading" }))

	// From 0.3.0 a packing list has a version of its own, without the bank.
	check("OK")(order(func(x *OrderDocumentTemplate) { x.RendererVersion = OrderRendererVersion030 }))
	check("OK")(invoice(func(x *ShipmentDocumentTemplate) { x.RendererVersion = ShipmentRendererVersion030 }))
	need, may := ShipmentDocumentSectionsFor(ShipmentRendererVersion030, ShipmentDocumentPackingList)
	if old, oldMay := ShipmentDocumentSections(ShipmentDocumentPackingList); !slices.Equal(need, old) || !slices.Equal(may, oldMay) {
		t.Fatal(need, may)
	}

	need, may = ShipmentDocumentSectionsFor(ShipmentRendererVersion020, ShipmentDocumentCommercialInvoice)
	old, oldMay := ShipmentDocumentSections(ShipmentDocumentCommercialInvoice)
	if !slices.Equal(need, append(old, DocumentSectionBank)) || !slices.Equal(may, oldMay) {
		t.Fatal(need, may)
	}
	if need, _ = OrderDocumentSectionsFor("order-text/0.4.0", OrderDocumentSalesContract); need != nil {
		t.Fatal("sections of an unknown renderer")
	}
}

func TestReceivingAccountQuery(t *testing.T) {
	template := ConfigRef{Kind: KindOrderDocumentTemplate, ConfigID: "pi.en", Revision: 2}
	at := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		q    ReceivingAccountQuery
		want string
	}{
		{ReceivingAccountQuery{template, "USD", at}, "OK"},
		{ReceivingAccountQuery{ConfigRef{Kind: KindShipmentDocumentTemplate, ConfigID: "ci.en", Revision: 1}, "USD", at}, "OK"},
		{ReceivingAccountQuery{ConfigRef{Kind: KindBankAccount, ConfigID: "bank.usd", Revision: 1}, "USD", at}, "SCHEMA_INVALID /template/kind"},
		{ReceivingAccountQuery{ConfigRef{Kind: KindOrderDocumentTemplate, ConfigID: "pi.en"}, "USD", at}, "SCHEMA_INVALID /template/revision"},
		{ReceivingAccountQuery{template, "usd", at}, "SCHEMA_INVALID /currency"},
		{ReceivingAccountQuery{template, "USD", time.Time{}}, "SCHEMA_INVALID /at"},
	} {
		if got := code(c.q.Validate()); got != c.want {
			t.Errorf("%+v: %s, want %s", c.q, got, c.want)
		}
	}
}
