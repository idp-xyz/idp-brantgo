package application

import (
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
)

// A config.save_draft of a number sequence of a prefix and a width hashes as it did before a
// sequence could state a template (S7-10): the two hashes are those of the code of main 3361089 for
// these two requests, computed there with action.RequestHash. A save retried with its key across
// the deployment replays, and an approval grant bound to the request hash before it still matches.
// A request that states a template hashes otherwise.
func TestPrefixSequenceDraftsHashAsBeforeTemplates(t *testing.T) {
	quote := api.SaveDraft{IdempotencyKey: "k1", Kind: api.KindNumberSequence, ConfigID: "quote.seq", ValidFrom: "2026-12-02T00:00:00.000000Z",
		Data: api.ConfigData{NumberSequence: &api.NumberSequence{DocumentType: api.DocumentTypeQuote, Prefix: "QT-", Width: 5,
			Reset: api.ResetAnnual, TimeZone: "Asia/Shanghai"}}}
	invoice := api.SaveDraft{IdempotencyKey: "k2", Kind: api.KindNumberSequence, ConfigID: "invoice.seq", ExpectedVersion: 3,
		ValidFrom: "2026-01-01T00:00:00.000000Z", ValidUntil: "2027-01-01T00:00:00.000000Z",
		Data: api.ConfigData{NumberSequence: &api.NumberSequence{DocumentType: api.DocumentTypeInvoice, Prefix: "CI-", Width: 12,
			Reset: api.ResetAnnual, TimeZone: "UTC"}}}
	for want, cmd := range map[string]api.SaveDraft{
		"3143daa163fa37f5abac9a360647df748b3690f1e3f19cdbbf4cbd4504b791ae": quote,
		"f3aa66b63f9b26be4c3207763edac1974d2d4e85107b69f3d5b8be4547b3d410": invoice,
	} {
		if got, err := action.RequestHash(draftArgs(cmd)); err != nil || got != want {
			t.Errorf("%s hashes to %s (%v), on main to %s", cmd.ConfigID, got, err, want)
		}
	}
	templated := quote
	templated.Data = api.ConfigData{NumberSequence: &api.NumberSequence{DocumentType: api.DocumentTypeQuote, Reset: api.ResetMonthly,
		TimeZone: "Asia/Shanghai", Template: "QT-{yyyy}{mm}-{seq:5}"}}
	a, _ := action.RequestHash(draftArgs(templated))
	templated.Data.NumberSequence.CheckAlgorithm = api.CheckLuhn
	b, _ := action.RequestHash(draftArgs(templated))
	if a == b || a == "3143daa163fa37f5abac9a360647df748b3690f1e3f19cdbbf4cbd4504b791ae" {
		t.Fatal("a template and a check algorithm are part of the request")
	}
}
