package application

import (
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
)

// A bank account without the members a payer abroad needs, and the document templates that print no
// account, hash as they did before either existed: the request (a save retried with its key across the
// deployment replays) and the content (a document rendered from a stored template names its hash, and
// ConfigGuard compares it). The hashes are those of the code of 80f00f07 for these requests, computed
// there. Each new member is part of both hashes when it is stated.
func TestAccountsAndTemplatesHashAsBeforeReceivingAccounts(t *testing.T) {
	order, _ := api.OrderDocumentSections(api.OrderDocumentProformaInvoice)
	ci, _ := api.ShipmentDocumentSections(api.ShipmentDocumentCommercialInvoice)
	draft := func(kind, id string, d api.ConfigData) api.SaveDraft {
		return api.SaveDraft{IdempotencyKey: "k1", Kind: kind, ConfigID: id, ValidFrom: "2026-12-02T00:00:00.000000Z", Data: d}
	}
	account := func() *api.BankAccount {
		return &api.BankAccount{OwnerKind: api.OwnerCompany, OwnerID: "company.A", BankName: "synthetic bank", AccountNumber: "TEST1234567890",
			Currency: "USD", Purpose: api.AccountReceipt}
	}
	pi := api.OrderDocumentTemplate{Name: "pi", DocumentKind: api.OrderDocumentProformaInvoice, Language: api.LanguageEn,
		RendererVersion: api.OrderRendererVersion, Title: "PROFORMA INVOICE", Sections: order, FooterNote: "n"}
	hashes := func(cmd api.SaveDraft) [2]string {
		t.Helper()
		request, err := action.RequestHash(draftArgs(cmd))
		if err != nil {
			t.Fatal(err)
		}
		stored, err := content(cmd).Hash()
		if err != nil {
			t.Fatal(err)
		}
		return [2]string{request, stored}
	}
	plain := [2]string{"f0f8ef239fa05708e5084c140f47f95389092bd6821caa9d24a47845aa69344b", "aa65a44c38ba5847dd6352ddf0e21b2cc2ef63d1decf5342919294657a555417"}
	for want, cmd := range map[[2]string]api.SaveDraft{
		plain: draft(api.KindBankAccount, "bank.usd", api.ConfigData{BankAccount: account()}),
		{"3a518d790b06811ee577e50702ca695062671945d733929dfe2dd3320eb0e4f1", "5f6c4b2f1420799b18f54aba2415c977fe8e0a9730361218b3bcb20f82b25e31"}: draft(
			api.KindOrderDocumentTemplate, "pi.en", api.ConfigData{OrderDocumentTemplate: &pi}),
		{"b522f64d8339a58b658ea32aad5617f1babb67bf0263b3699d3258bd9eb997bd", "510eb0b28b53c2122e25a0c1ca1914799233a7a9942af039a1187ceb595be318"}: draft(
			api.KindShipmentDocumentTemplate, "ci.zh", api.ConfigData{ShipmentDocumentTemplate: &api.ShipmentDocumentTemplate{Name: "ci",
				DocumentKind: api.ShipmentDocumentCommercialInvoice, Language: api.LanguageZhCN, RendererVersion: api.ShipmentRendererVersion,
				Title: "商业发票", Sections: ci, FooterNote: "n"}}),
	} {
		if got := hashes(cmd); got != want {
			t.Errorf("%s hashes to %q, before to %q", cmd.ConfigID, got, want)
		}
	}
	for name, edit := range map[string]func(*api.BankAccount){
		"holder_name":            func(b *api.BankAccount) { b.HolderName = "x" },
		"bank_address":           func(b *api.BankAccount) { b.BankAddress = "x" },
		"bic":                    func(b *api.BankAccount) { b.BIC = "SYNTCNSH" },
		"intermediary_bank_name": func(b *api.BankAccount) { b.IntermediaryBankName = "x" },
		"intermediary_bic":       func(b *api.BankAccount) { b.IntermediaryBIC = "SYNTUS33" },
	} {
		b := account()
		edit(b)
		if got := hashes(draft(api.KindBankAccount, "bank.usd", api.ConfigData{BankAccount: b})); got[0] == plain[0] || got[1] == plain[1] {
			t.Errorf("%s is not in the hashes", name)
		}
	}
}
