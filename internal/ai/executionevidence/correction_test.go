package executionevidence

import (
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func minorUSD(t *testing.T, minor int64) kernel.Money {
	t.Helper()
	m, err := kernel.NewMoney(kernel.MustCurrency("USD", 2), minor)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func rejection(t *testing.T, err error) (code, path string) {
	t.Helper()
	if err == nil {
		return "OK", ""
	}
	rej, ok := kernel.AsRejection(err)
	if !ok {
		t.Fatal(err)
	}
	return rej.Code, rej.Fields[0].Path
}

func executed(amount string) CorrectCall {
	return CorrectCall{IdempotencyKey: "k.1", CallID: "aic.1", ExpectedVersion: 2, Outcome: OutcomeExecuted,
		Cost: &Charge{Currency: "USD", MinorUnits: 2, Amount: amount}, EvidenceIDs: []string{"src.bill"}, Reason: "账单第 3 行"}
}

func notExecuted() CorrectCall {
	c := executed("0.00")
	c.Outcome, c.Cost = OutcomeNotExecuted, nil
	return c
}

func TestACorrectionIsAClosedStatement(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	for name, x := range map[string]struct {
		cmd  CorrectCall
		edit func(*CorrectCall)
		path string // "" is accepted
	}{
		"what the provider charged":          {executed("0.03"), nil, ""},
		"with its tokens":                    {executed("0.03"), func(c *CorrectCall) { c.InputTokens, c.OutputTokens = n(1200), n(0) }, ""},
		"served and not charged":             {executed("0.00"), nil, ""},
		"not executed":                       {notExecuted(), nil, ""},
		"an executed call without its cost":  {executed("0.03"), func(c *CorrectCall) { c.Cost = nil }, "/args/cost"},
		"a cost of what was not executed":    {notExecuted(), func(c *CorrectCall) { c.Cost = &Charge{Currency: "USD", MinorUnits: 2, Amount: "0.00"} }, "/args/cost"},
		"tokens of what was not executed":    {notExecuted(), func(c *CorrectCall) { c.InputTokens, c.OutputTokens = n(1), n(1) }, "/args/input_tokens"},
		"tokens one way":                     {executed("0.03"), func(c *CorrectCall) { c.InputTokens = n(1) }, "/args/output_tokens"},
		"negative tokens":                    {executed("0.03"), func(c *CorrectCall) { c.InputTokens, c.OutputTokens = n(1), n(-1) }, "/args/output_tokens"},
		"more tokens than a call uses":       {executed("0.03"), func(c *CorrectCall) { c.InputTokens, c.OutputTokens = n(MaxCorrectedTokens+1), n(1) }, "/args/input_tokens"},
		"another outcome":                    {executed("0.03"), func(c *CorrectCall) { c.Outcome = "unknown" }, "/args/outcome"},
		"no evidence":                        {executed("0.03"), func(c *CorrectCall) { c.EvidenceIDs = nil }, "/args/evidence_ids"},
		"the same evidence twice":            {executed("0.03"), func(c *CorrectCall) { c.EvidenceIDs = []string{"src.a", "src.a"} }, "/args/evidence_ids/1"},
		"evidence without an identifier":     {executed("0.03"), func(c *CorrectCall) { c.EvidenceIDs = []string{"src a"} }, "/args/evidence_ids/0"},
		"no reason":                          {executed("0.03"), func(c *CorrectCall) { c.Reason = "" }, "/args/reason"},
		"a negative cost":                    {executed("-0.03"), nil, "/args/cost/amount"},
		"a cost finer than its currency":     {executed("0.031"), nil, "/args/cost/amount"},
		"a currency that is none":            {executed("0.03"), func(c *CorrectCall) { c.Cost.Currency = "usd" }, "/args/cost/currency"},
		"minor units that no currency has":   {executed("0.03"), func(c *CorrectCall) { c.Cost.MinorUnits = 9 }, "/args/cost/minor_units"},
		"no version":                         {executed("0.03"), func(c *CorrectCall) { c.ExpectedVersion = 0 }, "/args/expected_version"},
		"no call":                            {executed("0.03"), func(c *CorrectCall) { c.CallID = "" }, "/args/call_id"},
		"more evidence than a correction is": {executed("0.03"), func(c *CorrectCall) { c.EvidenceIDs = strings.Split(strings.Repeat("s,", MaxEvidence)+"s", ",") }, "/args/evidence_ids"},
	} {
		if x.edit != nil {
			x.edit(&x.cmd)
		}
		code, path := rejection(t, x.cmd.Validate())
		if path != x.path || (path == "") != (code == "OK") || (path != "" && code != kernel.CodeSchemaInvalid) {
			t.Errorf("%s: %s at %q, want %q", name, code, path, x.path)
		}
	}
}

// Only a call of unknown outcome is corrected, once, in the currency it was reserved in; and the owner of
// the call's task never charges it less than was assumed.
func TestWhoCorrectsWhichCall(t *testing.T) {
	const owner, other = "clerk.1", "clerk.2"
	unknown := Call{CallID: "aic.1", State: StateUnknown, Reserved: minorUSD(t, 3), UnknownCause: CauseTimeout,
		ChargeBasis: ChargeAssumedReservation, ChargeRule: RuleUnknownCharge}
	cost := minorUSD(t, 3)
	corrected := unknown
	corrected.Correction = &Correction{Outcome: OutcomeExecuted, Cost: cost}
	at := func(c CorrectCall, version int64) CorrectCall { c.ExpectedVersion = version; return c }
	eur := executed("0.05")
	eur.Cost.Currency = "EUR"
	for name, x := range map[string]struct {
		call Call
		cmd  CorrectCall
		by   string
		code string
		path string
		cost string
	}{
		"another person lowers it":             {unknown, executed("0.01"), other, "OK", "", "1"},
		"another person takes it back":         {unknown, notExecuted(), other, "OK", "", "0"},
		"the owner raises it":                  {unknown, executed("0.05"), owner, "OK", "", "5"},
		"the owner confirms it":                {unknown, executed("0.03"), owner, "OK", "", "3"},
		"the owner lowers it":                  {unknown, executed("0.02"), owner, CodeIndependentReviewRequired, "/args/call_id", ""},
		"the owner takes it back":              {unknown, notExecuted(), owner, CodeIndependentReviewRequired, "/args/call_id", ""},
		"in another currency":                  {unknown, eur, other, kernel.CodeInvalidKnownValue, "/args/cost/currency", ""},
		"at the version of its reservation":    {unknown, at(executed("0.03"), 1), other, kernel.CodeVersionConflict, "/args/expected_version", ""},
		"a second time, at the version before": {corrected, executed("0.03"), other, kernel.CodeVersionConflict, "/args/expected_version", ""},
		"a second time":                        {corrected, at(executed("0.03"), 3), other, kernel.CodeInvalidState, "/args/call_id", ""},
		"a call of a known outcome":            {Call{State: StateSucceeded, Reserved: cost, Cost: &cost}, executed("0.03"), other, kernel.CodeInvalidState, "/args/call_id", ""},
		"a call that still runs":               {Call{State: StateReserved, Reserved: cost}, at(executed("0.03"), 1), other, kernel.CodeInvalidState, "/args/call_id", ""},
	} {
		got, err := x.call.correct(x.cmd, x.by, owner)
		code, path := rejection(t, err)
		if code != x.code || path != x.path {
			t.Errorf("%s: %s at %q, want %s at %q", name, code, path, x.code, x.path)
		}
		if err == nil && (got.Cost.MinorString() != x.cost || got.Outcome != x.cmd.Outcome || got.CorrectedByID != x.by) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// A correction counts in place of the assumption: in the settled part, with the tokens it states. The call
// stays one of the task's model calls whatever it says.
func TestACorrectionTakesTheAssumptionsPlace(t *testing.T) {
	in, out := int64(1000), int64(200)
	unknown := func(seq int, x *Correction) Call {
		return Call{Kind: KindModel, Seq: seq, State: StateUnknown, Reserved: minorUSD(t, 3), Correction: x}
	}
	known := minorUSD(t, 2)
	calls := []Call{
		{Kind: KindModel, Seq: 1, State: StateSucceeded, Reserved: minorUSD(t, 3), Cost: &known, InputTokens: &in, OutputTokens: &out},
		unknown(2, nil),
		unknown(3, &Correction{Outcome: OutcomeExecuted, Cost: minorUSD(t, 7), InputTokens: &in, OutputTokens: &out}),
		unknown(4, &Correction{Outcome: OutcomeExecuted, Cost: minorUSD(t, 1)}),
		unknown(5, &Correction{Outcome: OutcomeNotExecuted, Cost: minorUSD(t, 0)}),
		{Kind: KindModel, Seq: 6, State: StateReserved, Reserved: minorUSD(t, 3)},
	}
	s, seq, err := sumCalls(calls, Limits{Currency: kernel.MustCurrency("USD", 2)})
	if err != nil || seq != 6 || s.ModelCalls != 6 || s.UnknownCalls != 1 || s.CorrectedCalls != 3 || s.Settled.MinorString() != "10" ||
		s.Assumed.MinorString() != "3" || s.Open.MinorString() != "3" || s.Total().MinorString() != "16" || s.Tokens != 2400 {
		t.Fatalf("%+v, seq %d, %v", s, seq, err)
	}
	if v := []int64{calls[5].Version(), calls[1].Version(), calls[2].Version()}; v[0] != 1 || v[1] != 2 || v[2] != 3 {
		t.Fatalf("versions %v", v)
	}
}
