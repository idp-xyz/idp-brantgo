package rfq

import (
	"slices"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func code(err error) string {
	if r, ok := kernel.AsRejection(err); ok {
		return r.Code + " " + r.Fields[0].Path
	}
	return "OK"
}

var facts = Facts{
	Parties:  map[string]Party{"customer.1": {Customer: true, Confirmed: true, RowVersion: 2}, "supplier.1": {Confirmed: true}},
	Contacts: map[string]Contact{"contact.1": {PartyID: "customer.1", Confirmed: true, RowVersion: 2}},
	Skus:     map[string]Sku{"sku.1": {Confirmed: true, SpecRevision: 1}, "sku.draft": {}},
	Sources:  map[string]bool{"src.1": true, "src.2": true},
}

func ready() *Rfq {
	r := New("rfq.1", "alice", "")
	r.ReplaceDraft(Content{CustomerID: "customer.1", ContactID: "contact.1", SourceIDs: []string{"src.1"},
		Lines: []Line{{ID: "L1", SkuID: "sku.1", Quantity: "120", UOM: "PCS", SourceID: "src.1", Locator: "第1段"}}},
		kernel.ActorRef{Kind: kernel.ActorHuman, ID: "alice"})
	return r
}

// confirm confirms r without line verifications and returns only the error.
func confirm(r *Rfq, evidence []string, by kernel.ActorRef, epoch int64) error {
	_, err := r.Confirm(evidence, nil, nil, facts, by, epoch)
	return err
}

// The confirming human settles the draft's open questions by their exact texts (Q01LIVE): one left out
// keeps the refusal, one the draft does not have is refused, and the ready RFQ has none open and keeps
// what was settled.
func TestAConfirmationSettlesTheOpenQuestions(t *testing.T) {
	open := func() *Rfq {
		r := ready()
		r.Unresolved = []string{"交期未给出", "Which port?"}
		return r
	}
	for _, c := range []struct {
		settled []string
		want    string
	}{
		{nil, "DRAFT_NOT_READY /args/unresolved_fields"},
		{[]string{"交期未给出"}, "DRAFT_NOT_READY /args/unresolved_fields"},
		{[]string{"交期未给出", "which port?"}, "REFERENCE_INVALID /args/settled_questions/1"},
		{[]string{"Which port?", "交期未给出", "Payment?"}, "REFERENCE_INVALID /args/settled_questions/2"},
	} {
		r := open()
		_, err := r.Confirm([]string{"src.1"}, nil, c.settled, facts, clerk, 1)
		rej, ok := kernel.AsRejection(err)
		if !ok || rej.Code+" "+rej.Fields[0].Path != c.want || r.Status != Draft || len(r.Unresolved) != 2 {
			t.Errorf("settled %q: %v, want %s", c.settled, err, c.want)
		}
	}
	r := open()
	settled := []string{"Which port?", "交期未给出"}
	if _, err := r.Confirm([]string{"src.1"}, nil, settled, facts, clerk, 1); err != nil {
		t.Fatal(err)
	}
	if r.Status != Ready || len(r.Unresolved) != 0 || !slices.Equal(r.Confirmation.Settled, settled) || r.Confirmation.By != clerk {
		t.Fatalf("%+v %+v", r, r.Confirmation)
	}
	none := ready()
	if _, err := none.Confirm([]string{"src.1"}, nil, []string{"Which port?"}, facts, clerk, 1); err == nil {
		t.Fatal("a question of a draft without questions was settled")
	}
}

// Python test_duplicate_line_and_zero_quantity_have_exact_codes and
// test_unknown_source_points_to_actual_request_field.
func TestDraftChecksHaveExactCodesAndPaths(t *testing.T) {
	for _, c := range []struct {
		d    Content
		want string
	}{
		{Content{Lines: []Line{{ID: "L1"}, {ID: "L1"}}}, "DUPLICATE_LINE_ID /args/lines"},
		{Content{Lines: []Line{{ID: "L1", Quantity: "0.000"}}}, "INVALID_KNOWN_VALUE /args/lines/0/quantity"},
		{Content{CustomerID: "sku.1"}, "REFERENCE_INVALID /args/customer_id"},
		{Content{CustomerID: "supplier.1"}, "REFERENCE_INVALID /args/customer_id"},
		{Content{CustomerID: "customer.1", ContactID: "contact.x"}, "REFERENCE_INVALID /args/contact_id"},
		{Content{SourceIDs: []string{"src.1", "missing"}}, "REFERENCE_INVALID /args/source_ids/1"},
		{Content{Lines: []Line{{ID: "L1", SourceID: "missing"}}}, "REFERENCE_INVALID /args/lines/0/source_id"},
		{Content{Lines: []Line{{ID: "L1", SkuID: "sku.unknown"}}}, "REFERENCE_INVALID /args/lines/0/sku_id"},
		{Content{Lines: []Line{{ID: "L1", SkuID: "sku.draft", Quantity: "0.5"}}}, "OK"},
	} {
		if got := code(CheckDraft(c.d, facts)); got != c.want {
			t.Errorf("%+v: %s, want %s", c.d, got, c.want)
		}
	}
}

// Python test_confirmation_requires_all_sources_and_no_unresolved_fields and
// test_supplemental_confirmation_evidence_is_retained.
func TestConfirmationNeedsCompleteCurrentContentAndCoveringEvidence(t *testing.T) {
	r := ready()
	r.Sources = append(r.Sources, "src.2")
	if got := code(confirm(r, []string{"src.1"}, kernel.ActorRef{}, 1)); got != "DRAFT_NOT_READY /args/evidence_ids" {
		t.Fatal(got)
	}
	r = ready()
	r.Unresolved = []string{"交期尚未澄清"}
	if got := code(confirm(r, []string{"src.1"}, kernel.ActorRef{}, 1)); got != "DRAFT_NOT_READY /args/unresolved_fields" {
		t.Fatal(got)
	}
	r = ready()
	r.Lines[0].Locator = ""
	if got := code(confirm(r, []string{"src.1"}, kernel.ActorRef{}, 1)); got != "DRAFT_NOT_READY /args/lines/0/locator" {
		t.Fatal(got)
	}
	r = ready()
	r.Lines[0].SkuID = "sku.draft"
	if got := code(confirm(r, []string{"src.1"}, kernel.ActorRef{}, 1)); got != "REFERENCE_INVALID /args/lines/0/sku_id" {
		t.Fatal(got)
	}
	r = ready()
	if got := code(confirm(r, []string{"src.1", "src.9"}, kernel.ActorRef{}, 1)); got != "REFERENCE_INVALID /args/evidence_ids/1" {
		t.Fatal(got)
	}
	r = ready()
	human := kernel.ActorRef{Kind: kernel.ActorHuman, ID: "alice"}
	if err := confirm(r, []string{"src.2", "src.1"}, human, 7); err != nil {
		t.Fatal(err)
	}
	if r.Status != Ready || r.RowVersion != 2 || r.Lines[0].SkuSpecRevision != 1 || len(r.Sources) != 2 ||
		r.Confirmation.CustomerVersion != 2 || r.Confirmation.Epoch != 7 {
		t.Fatalf("%+v %+v", r, r.Confirmation)
	}
}

func TestChecksRunInContractOrder(t *testing.T) {
	r := ready()
	r.Cancel()
	for _, c := range []struct {
		err  error
		want string
	}{
		{CheckSave(nil, false, 1), "NOT_FOUND /args/id"},
		{CheckSave(r, true, 1), "VERSION_CONFLICT /args/expected_version"},
		{CheckSave(r, true, 2), "INVALID_STATE /args/id"},
		{Check(r, false, 2, Draft), "NOT_FOUND /args/id"},
	} {
		if got := code(c.err); got != c.want {
			t.Errorf("%s, want %s", got, c.want)
		}
	}
}

// An RFQ takes its formal number once, as its scope is confirmed (S7-12): not as a draft, not a
// second time, and only a document number as POL issues them.
func TestAnRfqTakesItsNumberOnceWhenConfirmed(t *testing.T) {
	r := ready()
	if err := r.TakeNumber("INQ-2026-00001"); err == nil || r.Number != "" {
		t.Fatal("a draft took a number")
	}
	if err := confirm(r, []string{"src.1"}, kernel.ActorRef{Kind: kernel.ActorHuman, ID: "alice"}, 1); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "inq-2026-1", "-INQ1", "INQ 1"} {
		if err := r.TakeNumber(bad); err == nil || r.Number != "" {
			t.Fatalf("%q was taken as a number", bad)
		}
	}
	if err := r.TakeNumber("INQ-2026-00001"); err != nil || r.Number != "INQ-2026-00001" {
		t.Fatalf("%q, %v", r.Number, err)
	}
	if err := r.TakeNumber("INQ-2026-00002"); err == nil || r.Number != "INQ-2026-00001" {
		t.Fatalf("a second number: %q, %v", r.Number, err)
	}
}
