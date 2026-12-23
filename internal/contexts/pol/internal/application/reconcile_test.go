package application

import (
	"encoding/json"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The document each command is hashed as. A stored command replays, and is reconciled, only while
// this document stays as it was when it ran: the key and the expected version are not in it, and a
// member added later appears only when it is stated. The hashes of the data of each kind are pinned
// by the tests beside this one.
func TestRequestIsTheLedgerIdentityOfEveryCommand(t *testing.T) {
	sequence := api.ConfigRef{Kind: "number_sequence", ConfigID: "quote.seq", Revision: 1}
	for _, c := range []struct {
		cmd      api.Command
		name     string
		document string
	}{
		{api.DiscardDraft{IdempotencyKey: "k1", Kind: "currency", ConfigID: "USD", ExpectedVersion: 4, Reason: "typo"}, "config.discard_draft",
			`{"Kind":"currency","ID":"USD","Reason":"typo"}`},
		{api.Publish{IdempotencyKey: "k1", Kind: "currency", ConfigID: "USD", ExpectedVersion: 4, Revision: 2, EvidenceIDs: []string{"src.1"}, Reason: "checked"},
			"config.publish",
			`{"IdempotencyKey":"","Kind":"currency","ConfigID":"USD","ExpectedVersion":0,"Revision":2,"EvidenceIDs":["src.1"],"Reason":"checked"}`},
		{api.Retire{IdempotencyKey: "k1", Kind: "currency", ConfigID: "USD", ExpectedVersion: 4, Reason: "unused"}, "config.retire",
			`{"Kind":"currency","ID":"USD","Reason":"unused"}`},
		{api.IssueNumber{IdempotencyKey: "k1", Sequence: sequence, BusinessRef: "quote.1"}, "number.issue",
			`{"IdempotencyKey":"","Sequence":{"Kind":"number_sequence","ConfigID":"quote.seq","Revision":1},"BusinessRef":"quote.1"}`},
		{api.IssueNumber{IdempotencyKey: "k1", BusinessRef: "quote.1", DocumentType: "quote"}, "number.issue",
			`{"IdempotencyKey":"","Sequence":{"Kind":"","ConfigID":"","Revision":0},"BusinessRef":"quote.1","DocumentType":"quote"}`},
		{api.CaptureSnapshot{IdempotencyKey: "k1", SnapshotID: "snap.1", Purpose: "quotation", Refs: []api.ConfigRef{{Kind: "currency", ConfigID: "USD", Revision: 1}}},
			"foundation.snapshot",
			`{"IdempotencyKey":"","SnapshotID":"snap.1","Purpose":"quotation","Refs":[{"Kind":"currency","ConfigID":"USD","Revision":1}]}`},
	} {
		name, key, args := request(c.cmd)
		document, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		if name != c.name || key != "k1" || string(document) != c.document {
			t.Errorf("%T: %s %q\n got %s\nwant %s", c.cmd, name, key, document, c.document)
		}
	}
	save := api.SaveDraft{IdempotencyKey: "k1", Kind: "currency", ConfigID: "USD", ExpectedVersion: 4, ValidFrom: "2026-01-01T00:00:00Z"}
	name, key, args := request(save)
	got, err := action.RequestHash(args)
	want, _ := action.RequestHash(draftArgs(save))
	if err != nil || name != "config.save_draft" || key != "k1" || got != want || !kernel.ValidRequestHash(got) {
		t.Fatalf("%s %s %s %v", name, key, got, err)
	}
	if name, _, _ := request(nil); name != "" {
		t.Fatalf("no command is %q", name)
	}
}
