package application

import (
	"encoding/json"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The document each command is hashed as. A stored command replays, and is reconciled, only while
// this document stays as it was when it ran: the key and the expected version are not in it, a list
// whose order means nothing is sorted, and a member added later appears only when it is stated.
func TestRequestIsTheLedgerIdentityOfEveryCommand(t *testing.T) {
	for _, c := range []struct {
		cmd      api.Command
		name     string
		document string
	}{
		{api.SaveParty{IdempotencyKey: "k1", PartyID: "customer.1", ExpectedVersion: 4, Name: "Acme", Roles: []string{"customer"}}, "party.save_draft",
			`{"ID":"customer.1","Name":"Acme","Roles":["customer"]}`},
		{api.SaveParty{IdempotencyKey: "k1", PartyID: "customer.1", ExpectedVersion: 4, Name: "Acme", Roles: []string{"customer"},
			Addresses: []api.Address{{AddressID: "hq", Role: "buyer", Address: "1 Synthetic Road"}, {AddressID: "dock", Role: "consignee", Address: "Pier 9", Country: "NL"}}},
			"party.save_draft",
			`{"ID":"customer.1","Name":"Acme","Roles":["customer"],"Addresses":[{"ID":"dock","Role":"consignee","Text":"Pier 9","Country":"NL"},{"ID":"hq","Role":"buyer","Text":"1 Synthetic Road"}]}`},
		{api.ConfirmParty{IdempotencyKey: "k1", PartyID: "customer.1", ExpectedVersion: 4, EvidenceIDs: []string{"src.1"}}, "party.confirm",
			`{"ID":"customer.1","Evidence":["src.1"]}`},
		{api.ReviseParty{IdempotencyKey: "k1", PartyID: "customer.1", ExpectedVersion: 4, Reason: "moved"}, "party.revise", `{"ID":"customer.1","Reason":"moved"}`},
		{api.DeactivateParty{IdempotencyKey: "k1", PartyID: "customer.1", ExpectedVersion: 4, Reason: "closed"}, "party.deactivate",
			`{"ID":"customer.1","Reason":"closed"}`},
		{api.SaveContact{IdempotencyKey: "k1", ContactID: "contact.1", ExpectedVersion: 4, Name: "Ann", PartyID: "customer.1"}, "contact.save_draft",
			`{"ID":"contact.1","Name":"Ann","Party":"customer.1"}`},
		{api.SaveContact{IdempotencyKey: "k1", ContactID: "contact.1", ExpectedVersion: 4, Name: "Ann", PartyID: "customer.1", Emails: []string{"ann@example.invalid"}},
			"contact.save_draft", `{"ID":"contact.1","Name":"Ann","Party":"customer.1","Emails":["ann@example.invalid"]}`},
		{api.ConfirmContact{IdempotencyKey: "k1", ContactID: "contact.1", ExpectedVersion: 4, EvidenceIDs: []string{"src.1"}}, "contact.confirm",
			`{"ID":"contact.1","Evidence":["src.1"]}`},
		{api.ReviseContact{IdempotencyKey: "k1", ContactID: "contact.1", ExpectedVersion: 4, Reason: "left"}, "contact.revise", `{"ID":"contact.1","Reason":"left"}`},
		{api.VerifyServiceRole{IdempotencyKey: "k1", PartyID: "carrier.1", ExpectedVersion: 4, ServiceRoleID: "role.1", Role: "carrier", ServiceCode: "SEA",
			Origin: "CNSHA", Destination: "DEHAM", ValidFrom: "2026-01-01T00:00:00Z", ValidUntil: "2027-01-01T00:00:00Z", EvidenceIDs: []string{"src.1"}},
			"service_role.verify",
			`{"IdempotencyKey":"","PartyID":"carrier.1","ExpectedVersion":0,"ServiceRoleID":"role.1","Role":"carrier","ServiceCode":"SEA","Origin":"CNSHA",` +
				`"Destination":"DEHAM","ValidFrom":"2026-01-01T00:00:00Z","ValidUntil":"2027-01-01T00:00:00Z","EvidenceIDs":["src.1"]}`},
		{api.PublishTradingProfile{IdempotencyKey: "k1", PartyID: "customer.1", ExpectedVersion: 4, Revision: 2, EvidenceIDs: []string{"src.1"}, Reason: "checked"},
			"trading_profile.publish", `{"ID":"customer.1","Revision":2,"Evidence":["src.1"],"Reason":"checked"}`},
		{api.RecordScreening{IdempotencyKey: "k1", PartyID: "customer.1", ExpectedVersion: 4, RegulationID: "screening", RegulationRevision: 3}, "party_screening.record",
			`{"ID":"customer.1","Regulation":"screening","Revision":3}`},
		{api.DecideScreening{IdempotencyKey: "k1", PartyID: "customer.1", ExpectedVersion: 4, ScreeningID: "scr.1", Decision: "clear", Reason: "another person",
			RegisterPositive: true}, "party_screening.decide",
			`{"ID":"customer.1","Screening":"scr.1","Decision":"clear","Reason":"another person","Register":true}`},
		{api.BlockParty{IdempotencyKey: "k1", PartyID: "customer.1", ExpectedVersion: 4, Reason: "fraud"}, "party_screening.block",
			`{"ID":"customer.1","Reason":"fraud"}`},
	} {
		name, key, args := request(c.cmd)
		document, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		if name != c.name || key != "k1" || string(document) != c.document {
			t.Errorf("%T: %s %q\n got %s\nwant %s", c.cmd, name, key, document, c.document)
		}
		if hash, err := action.RequestHash(args); err != nil || !kernel.ValidRequestHash(hash) {
			t.Errorf("%T: hash %q %v", c.cmd, hash, err)
		}
	}
	if name, _, _ := request(nil); name != "" {
		t.Fatalf("no command is %q", name)
	}
}

// The trading profile command itself hashes as the content did when TestS5RTradingProfileSaveKeepsItsRequestHash
// pinned it, whatever the order of its contacts.
func TestTradingProfileCommandHashesAsItsCanonicalContent(t *testing.T) {
	cmd := api.SaveTradingProfile{IdempotencyKey: "k1", PartyID: "customer.1", ExpectedVersion: 4, PartyRevision: 3,
		PaymentTerms: api.TermsRef{Kind: "payment_terms", ConfigID: "payment.cad", Revision: 2}, TradeTerms: api.TermsRef{Kind: "trade_terms", ConfigID: "trade.cif", Revision: 1},
		Owner:       api.OwnerRef{ActorID: "sales.1", TeamID: "trade"},
		ContactRefs: []api.PinnedContact{{ContactID: "contact.a", RowVersion: 1}, {ContactID: "contact.b", RowVersion: 2}}}
	name, key, args := request(cmd)
	hash, err := action.RequestHash(args)
	if err != nil || name != "trading_profile.save_draft" || key != "k1" || hash != "f329cbc45d83e137abce670d4f8ee3670c11900b01b5bbc6594f63119bd49900" {
		t.Fatalf("%s %s %s %v", name, key, hash, err)
	}
}
