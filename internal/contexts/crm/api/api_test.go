package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func code(err error) string {
	if r, ok := kernel.AsRejection(err); ok {
		return r.Code + " " + r.Fields[0].Path
	}
	if err == nil {
		return "OK"
	}
	return err.Error()
}

func TestCaptureLeadContract(t *testing.T) {
	ok := CaptureLead{IdempotencyKey: "k1", LeadID: "lead.1", SourceChannel: "fair", CompanyName: "Northwind",
		ContactName: "Ada", Summary: "asked about shirts"}
	if code(ok.Validate()) != "OK" {
		t.Fatal(code(ok.Validate()))
	}
	bad := ok
	bad.ExpectedVersion = 1
	if code(bad.Validate()) != "SCHEMA_INVALID /args/expected_version" {
		t.Fatal(code(bad.Validate()))
	}
	bad = ok
	bad.Summary = ""
	if code(bad.Validate()) != "SCHEMA_INVALID /args/summary" {
		t.Fatal(code(bad.Validate()))
	}
	bad = ok
	bad.CompanyName = strings.Repeat("名", 201)
	if code(bad.Validate()) != "SCHEMA_INVALID /args/company_name" {
		t.Fatal(code(bad.Validate()))
	}
}

func TestAdvanceOpportunityContract(t *testing.T) {
	create := AdvanceOpportunity{IdempotencyKey: "k1", OpportunityID: "opp.1", Title: "Spring", Currency: "USD",
		ExpectedAmountMinor: 96000, CustomerID: "customer.1"}
	if code(create.Validate()) != "OK" {
		t.Fatal(code(create.Validate()))
	}
	create.Stage = StageProposal
	if code(create.Validate()) != "SCHEMA_INVALID /args/stage" {
		t.Fatal(code(create.Validate()))
	}
	create.Stage = ""
	create.Currency = "usd"
	if code(create.Validate()) != "SCHEMA_INVALID /args/expected_amount_minor" {
		t.Fatal(code(create.Validate()))
	}
	advance := AdvanceOpportunity{IdempotencyKey: "k1", OpportunityID: "opp.1", ExpectedVersion: 1, Stage: StageProposal}
	if code(advance.Validate()) != "OK" {
		t.Fatal(code(advance.Validate()))
	}
	advance.Title = "renamed"
	if code(advance.Validate()) != "SCHEMA_INVALID /args/title" {
		t.Fatal(code(advance.Validate()))
	}
	advance.Title = ""
	advance.Stage = "nurture"
	if code(advance.Validate()) != "SCHEMA_INVALID /args/stage" {
		t.Fatal(code(advance.Validate()))
	}
}

func TestRecordFollowUpContract(t *testing.T) {
	ok := RecordFollowUp{IdempotencyKey: "k1", OpportunityID: "opp.1", ExpectedVersion: 1, FollowUpID: "fu.1",
		Summary: "sent the line sheet"}
	if code(ok.Validate()) != "OK" {
		t.Fatal(code(ok.Validate()))
	}
	ok.ExpectedVersion = 0
	if code(ok.Validate()) != "SCHEMA_INVALID /args/expected_version" {
		t.Fatal(code(ok.Validate()))
	}
}

// The day a next step is due and the reason of a lost or abandoned opportunity: what each member takes, and that a
// request without them is, to the byte its hash covers, the request it was before they existed.
func TestDueDayAndReasonContract(t *testing.T) {
	step := RecordFollowUp{IdempotencyKey: "k1", OpportunityID: "opp.1", ExpectedVersion: 1, FollowUpID: "fu.1", Summary: "called", NextStep: "call again"}
	for due, want := range map[string]string{"2027-01-08": "OK", "2000-01-01": "OK", "2027-02-29": "SCHEMA_INVALID /args/due_on",
		"2027-1-8": "SCHEMA_INVALID /args/due_on", "1999-12-31": "SCHEMA_INVALID /args/due_on", "2027-01-08T00:00:00Z": "SCHEMA_INVALID /args/due_on"} {
		c := step
		c.DueOn = due
		if got := code(c.Validate()); got != want {
			t.Errorf("due on %s: %s, want %s", due, got, want)
		}
	}
	bare := step
	bare.NextStep, bare.DueOn = "", "2027-01-08"
	if got := code(bare.Validate()); got != "SCHEMA_INVALID /args/due_on" {
		t.Errorf("a day without a next step: %s", got)
	}
	for stage, want := range map[string]string{StageLost: "OK", StageAbandoned: "OK", StageWon: "SCHEMA_INVALID /args/reason", StageProposal: "SCHEMA_INVALID /args/reason"} {
		if got := code(AdvanceOpportunity{IdempotencyKey: "k1", OpportunityID: "opp.1", ExpectedVersion: 1, Stage: stage, Reason: "bought elsewhere"}.Validate()); got != want {
			t.Errorf("a reason with %s: %s, want %s", stage, got, want)
		}
	}
	if got := code(AdvanceOpportunity{IdempotencyKey: "k1", OpportunityID: "opp.1", ExpectedVersion: 1, Stage: StageLost, Reason: strings.Repeat("因", 1001)}.Validate()); got != "SCHEMA_INVALID /args/reason" {
		t.Errorf("a reason of 1001 characters: %s", got)
	}
	if got := code(AdvanceOpportunity{IdempotencyKey: "k1", OpportunityID: "opp.1", Title: "Spring", Reason: "new"}.Validate()); got != "SCHEMA_INVALID /args/reason" {
		t.Errorf("a reason on a create: %s", got)
	}
	for _, c := range []struct {
		cmd  any
		want string
	}{
		{RecordFollowUp{OpportunityID: "opp.1", FollowUpID: "fu.1", Summary: "called"},
			`{"IdempotencyKey":"","OpportunityID":"opp.1","ExpectedVersion":0,"FollowUpID":"fu.1","Summary":"called"}`},
		{AdvanceOpportunity{OpportunityID: "opp.1", Stage: StageLost},
			`{"IdempotencyKey":"","OpportunityID":"opp.1","ExpectedVersion":0,"Stage":"lost"}`},
	} {
		if raw, err := json.Marshal(c.cmd); err != nil || string(raw) != c.want {
			t.Errorf("%T: %s %v, want %s", c.cmd, raw, err, c.want)
		}
	}
}

// The closed set a client is told of the request's stage is the one the contract accepts.
func TestTheRequestStatesItsStages(t *testing.T) {
	f, _ := reflect.TypeFor[AdvanceOpportunity]().FieldByName("Stage")
	if want := "enum=" + strings.Join(Stages, "|"); f.Tag.Get("contract") != want {
		t.Fatalf("the stage states %q, want %q", f.Tag.Get("contract"), want)
	}
}

func TestActiveStagesMatchTheMachine(t *testing.T) {
	for _, stage := range []string{StageQualified, StageProposal, StageNegotiation, StageWon} {
		if !ActiveStage(stage) {
			t.Errorf("%s should be active", stage)
		}
	}
	for _, stage := range []string{StageLost, StageAbandoned, ""} {
		if ActiveStage(stage) {
			t.Errorf("%s should be inactive", stage)
		}
	}
}
