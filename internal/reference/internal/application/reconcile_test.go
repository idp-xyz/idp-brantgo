package application

import (
	"testing"

	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/reference/api"
)

// Both imports have a ledger identity: the key is not in the hash, a screening list hashes as it was
// sent and a programme list in its canonical form, as TestS5RProgrammeImportKeepsItsRequestHash
// pinned it.
func TestRequestIsTheLedgerIdentityOfEveryImport(t *testing.T) {
	list := api.ImportScreeningList{IdempotencyKey: "k1", ListCode: "un.consolidated", Jurisdiction: "UN", Version: "2026.1", SourceName: "SYNTHETIC",
		PublishedOn: "2026-11-01", EntryCount: 1, Entries: []api.ScreeningEntry{{EntryID: "E1", PrimaryName: "Synthetic"}}}
	name, key, args := request(list)
	sent := list
	sent.IdempotencyKey = ""
	got, err := action.RequestHash(args)
	want, _ := action.RequestHash(sent)
	if err != nil || name != "screening_list.import" || key != "k1" || got != want {
		t.Fatalf("%s %s %s %v, want %s", name, key, got, err, want)
	}
	programmes := api.ImportCountryProgrammes{IdempotencyKey: "k1", ListCode: "cn.country_programmes", Jurisdiction: "CN", Version: "2026.1", SourceName: "SYNTHETIC",
		SourceURL: "https://example.invalid/programmes", PublishedOn: "2026-11-01", FileSHA256: "0000000000000000000000000000000000000000000000000000000000000000",
		ProgrammeCount: 2, CountryCount: 2, Programmes: []api.CountryProgramme{
			{ProgrammeID: "SYN-A", Name: "Synthetic A", Measure: "embargo", Countries: []string{"AQ"}},
			{ProgrammeID: "SYN-B", Name: "Synthetic B", Measure: "sanctions", Countries: []string{"AQ", "BV"}, Scope: "goods"}}}
	name, key, args = request(programmes)
	got, err = action.RequestHash(args)
	if err != nil || name != "country_programme.import" || key != "k1" || got != "5444ee0bb7f11b836a88c31d87effba906bf7a6a49bc748f72d79795569c9549" {
		t.Fatalf("%s %s %s %v", name, key, got, err)
	}
	if programmes.Programmes[0].ProgrammeID != "SYN-A" || programmes.IdempotencyKey != "k1" {
		t.Fatalf("the caller's command changed: %+v", programmes)
	}
	if name, _, _ := request(nil); name != "" {
		t.Fatalf("no command is %q", name)
	}
}
