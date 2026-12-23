package api

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

type validated interface{ Validate() error }

// refusals checks that each contract is accepted (path "") or SCHEMA_INVALID at its path.
func refusals(t *testing.T, cases map[string]struct {
	contract validated
	path     string
}) {
	t.Helper()
	for name, c := range cases {
		err := c.contract.Validate()
		r, refused := kernel.AsRejection(err)
		switch {
		case c.path == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case c.path != "" && (!refused || r.Code != kernel.CodeSchemaInvalid || r.Fields[0].Path != c.path):
			t.Errorf("%s: %v, want SCHEMA_INVALID at %s", name, err, c.path)
		}
	}
}

func edited[C any](c C, change func(*C)) C {
	change(&c)
	return c
}

func number(n int) *int { return &n }

// The closed contract of the insurance commands and lists: each member is refused at its own path, days that are absent
// are not taken for 0, and a reason is asked once terms replace others.
func TestCreditInsuranceContract(t *testing.T) {
	policy := RecordInsurancePolicy{IdempotencyKey: "k", PolicyID: "policy.1", PolicyNumber: "SCH012345", Insurer: Insurer{Name: "中国出口信用保险公司"},
		Currency: ConfigRef{Kind: KindCurrency, ConfigID: "USD", Revision: 1}, ValidFrom: "2026-10-31T16:00:00Z", ValidUntil: "2027-10-31T16:00:00Z",
		CommercialPercent: "90", PoliticalPercent: "95.5", MaximumLiability: "500000.00", DeclareWithinDays: number(30),
		ReportWithinDays: number(60), EvidenceIDs: []string{"src.policy"}}
	limit := RecordBuyerLimit{IdempotencyKey: "k", InsuredLimitID: "insured.1", PolicyID: "policy.1", PartyID: "customer.1", Currency: policy.Currency,
		ApprovedAmount: "10000", MaxTermDays: number(60), PaymentModes: []string{ModeOpenAccount, ModeDocumentsAgainstAcceptance},
		ValidFrom: policy.ValidFrom, ValidUntil: policy.ValidUntil, ApprovalNumber: "LB-2026-1", EvidenceIDs: []string{"src.approval"}}
	end := EndBuyerLimit{IdempotencyKey: "k", InsuredLimitID: "insured.1", ExpectedVersion: 1, EndedFrom: "2026-12-01T00:00:00Z",
		Reason: "撤销通知", EvidenceIDs: []string{"src.notice"}}
	endPolicy := EndInsurancePolicy{IdempotencyKey: "k", PolicyID: "policy.1", ExpectedVersion: 1, EndedFrom: end.EndedFrom, Reason: "r",
		EvidenceIDs: end.EvidenceIDs}
	declared := RecordDeclaration{IdempotencyKey: "k", ShipmentID: "shipment.1", ExpectedVersion: 1, DeclaredOn: "2026-12-02",
		DeclarationNumber: "CY-0007", Amount: "672.00", EvidenceIDs: []string{"src.declared"}}
	corrected := CorrectDeclaration{IdempotencyKey: "k", ShipmentID: "shipment.1", ExpectedVersion: 2, DeclaredOn: "2026-12-02",
		DeclarationNumber: "CY-0007", Amount: "673.00", Reason: "The amount was mistyped", EvidenceIDs: []string{"src.declared"}}
	dismissed := DismissDeclaration{IdempotencyKey: "k", ShipmentID: "shipment.1", ExpectedVersion: 1, Reason: "Paid before it was due",
		EvidenceIDs: []string{"src.paid"}}
	refusals(t, map[string]struct {
		contract validated
		path     string
	}{
		"policy":            {policy, ""},
		"policy of a party": {edited(policy, func(c *RecordInsurancePolicy) { c.Insurer = Insurer{PartyID: "sinosure"} }), ""},
		"policy, 0 days": {edited(policy, func(c *RecordInsurancePolicy) {
			c.DeclareWithinDays, c.ReportWithinDays = number(0), number(0)
		}), ""},
		"policy key":         {edited(policy, func(c *RecordInsurancePolicy) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"policy id":          {edited(policy, func(c *RecordInsurancePolicy) { c.PolicyID = "a b" }), "/args/policy_id"},
		"policy version":     {edited(policy, func(c *RecordInsurancePolicy) { c.ExpectedVersion = -1 }), "/args/expected_version"},
		"policy number":      {edited(policy, func(c *RecordInsurancePolicy) { c.PolicyNumber = strings.Repeat("9", 65) }), "/args/policy_number"},
		"policy no insurer":  {edited(policy, func(c *RecordInsurancePolicy) { c.Insurer = Insurer{} }), "/args/insurer"},
		"policy two":         {edited(policy, func(c *RecordInsurancePolicy) { c.Insurer.PartyID = "sinosure" }), "/args/insurer"},
		"policy party":       {edited(policy, func(c *RecordInsurancePolicy) { c.Insurer = Insurer{PartyID: "中"} }), "/args/insurer/party_id"},
		"policy name":        {edited(policy, func(c *RecordInsurancePolicy) { c.Insurer.Name = strings.Repeat("保", 201) }), "/args/insurer/name"},
		"policy currency":    {edited(policy, func(c *RecordInsurancePolicy) { c.Currency.Kind = KindFXRate }), "/args/currency/kind"},
		"policy no start":    {edited(policy, func(c *RecordInsurancePolicy) { c.ValidFrom = "" }), "/args/valid_from"},
		"policy a day":       {edited(policy, func(c *RecordInsurancePolicy) { c.ValidFrom = "2026-11-01" }), "/args/valid_from"},
		"policy no end":      {edited(policy, func(c *RecordInsurancePolicy) { c.ValidUntil = "" }), "/args/valid_until"},
		"policy empty":       {edited(policy, func(c *RecordInsurancePolicy) { c.ValidUntil = c.ValidFrom }), "/args/valid_until"},
		"policy effective":   {edited(policy, func(c *RecordInsurancePolicy) { c.EffectiveFrom = "now" }), "/args/effective_from"},
		"policy commercial":  {edited(policy, func(c *RecordInsurancePolicy) { c.CommercialPercent = "90%" }), "/args/commercial_percent"},
		"policy political":   {edited(policy, func(c *RecordInsurancePolicy) { c.PoliticalPercent = "" }), "/args/political_percent"},
		"policy liability":   {edited(policy, func(c *RecordInsurancePolicy) { c.MaximumLiability = "-1" }), "/args/maximum_liability"},
		"policy no days":     {edited(policy, func(c *RecordInsurancePolicy) { c.DeclareWithinDays = nil }), "/args/declare_within_days"},
		"policy report days": {edited(policy, func(c *RecordInsurancePolicy) { c.ReportWithinDays = number(3651) }), "/args/report_within_days"},
		"policy evidence":    {edited(policy, func(c *RecordInsurancePolicy) { c.EvidenceIDs = nil }), "/args/evidence_ids"},
		"new terms, why":     {edited(policy, func(c *RecordInsurancePolicy) { c.ExpectedVersion = 1 }), "/args/reason"},
		"new terms": {edited(policy, func(c *RecordInsurancePolicy) {
			c.ExpectedVersion, c.Reason, c.EffectiveFrom = 1, "续保", "2026-12-01T00:00:00Z"
		}), ""},

		"end policy":          {endPolicy, ""},
		"end policy id":       {edited(endPolicy, func(c *EndInsurancePolicy) { c.PolicyID = "" }), "/args/policy_id"},
		"end policy version":  {edited(endPolicy, func(c *EndInsurancePolicy) { c.ExpectedVersion = 0 }), "/args/expected_version"},
		"end policy from":     {edited(endPolicy, func(c *EndInsurancePolicy) { c.EndedFrom = "" }), "/args/ended_from"},
		"end policy key":      {edited(endPolicy, func(c *EndInsurancePolicy) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"end policy evidence": {edited(endPolicy, func(c *EndInsurancePolicy) { c.EvidenceIDs = nil }), "/args/evidence_ids"},

		"limit":            {limit, ""},
		"limit key":        {edited(limit, func(c *RecordBuyerLimit) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"limit id":         {edited(limit, func(c *RecordBuyerLimit) { c.InsuredLimitID = "" }), "/args/insured_limit_id"},
		"limit version":    {edited(limit, func(c *RecordBuyerLimit) { c.ExpectedVersion = -1 }), "/args/expected_version"},
		"limit policy":     {edited(limit, func(c *RecordBuyerLimit) { c.PolicyID = "" }), "/args/policy_id"},
		"limit customer":   {edited(limit, func(c *RecordBuyerLimit) { c.PartyID = "" }), "/args/party_id"},
		"limit currency":   {edited(limit, func(c *RecordBuyerLimit) { c.Currency.Revision = 0 }), "/args/currency/revision"},
		"limit amount":     {edited(limit, func(c *RecordBuyerLimit) { c.ApprovedAmount = "1e4" }), "/args/approved_amount"},
		"limit term":       {edited(limit, func(c *RecordBuyerLimit) { c.MaxTermDays = nil }), "/args/max_term_days"},
		"limit no mode":    {edited(limit, func(c *RecordBuyerLimit) { c.PaymentModes = nil }), "/args/payment_modes"},
		"limit a mode":     {edited(limit, func(c *RecordBuyerLimit) { c.PaymentModes = []string{"cash"} }), "/args/payment_modes"},
		"limit mode twice": {edited(limit, func(c *RecordBuyerLimit) { c.PaymentModes = []string{ModeOpenAccount, ModeOpenAccount} }), "/args/payment_modes"},
		"limit approval":   {edited(limit, func(c *RecordBuyerLimit) { c.ApprovalNumber = "" }), "/args/approval_number"},
		"limit conditions": {edited(limit, func(c *RecordBuyerLimit) { c.Conditions = " " }), "/args/conditions"},
		"limit start":      {edited(limit, func(c *RecordBuyerLimit) { c.ValidFrom = "" }), "/args/valid_from"},
		"limit evidence":   {edited(limit, func(c *RecordBuyerLimit) { c.EvidenceIDs = []string{"a", "a"} }), "/args/evidence_ids/1"},

		"end limit":         {end, ""},
		"end limit key":     {edited(end, func(c *EndBuyerLimit) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"end limit id":      {edited(end, func(c *EndBuyerLimit) { c.InsuredLimitID = "" }), "/args/insured_limit_id"},
		"end limit version": {edited(end, func(c *EndBuyerLimit) { c.ExpectedVersion = 0 }), "/args/expected_version"},
		"end limit from":    {edited(end, func(c *EndBuyerLimit) { c.EndedFrom = "2026-12-01" }), "/args/ended_from"},
		"end limit reason":  {edited(end, func(c *EndBuyerLimit) { c.Reason = "" }), "/args/reason"},

		"open":          {OpenDeclaration{IdempotencyKey: "k", ShipmentID: "shipment.1"}, ""},
		"open key":      {OpenDeclaration{ShipmentID: "shipment.1"}, "/idempotency_key"},
		"open shipment": {OpenDeclaration{IdempotencyKey: "k"}, "/args/shipment_id"},

		"declared":          {declared, ""},
		"declared key":      {edited(declared, func(c *RecordDeclaration) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"declared shipment": {edited(declared, func(c *RecordDeclaration) { c.ShipmentID = "" }), "/args/shipment_id"},
		"declared version":  {edited(declared, func(c *RecordDeclaration) { c.ExpectedVersion = 0 }), "/args/expected_version"},
		"declared on":       {edited(declared, func(c *RecordDeclaration) { c.DeclaredOn = "2026-02-30" }), "/args/declared_on"},
		"declared number":   {edited(declared, func(c *RecordDeclaration) { c.DeclarationNumber = "" }), "/args/declaration_number"},
		"declared amount":   {edited(declared, func(c *RecordDeclaration) { c.Amount = "" }), "/args/amount"},
		"declared evidence": {edited(declared, func(c *RecordDeclaration) { c.EvidenceIDs = nil }), "/args/evidence_ids"},
		"corrected":         {corrected, ""},
		"corrected on":      {edited(corrected, func(c *CorrectDeclaration) { c.DeclaredOn = "" }), "/args/declared_on"},
		"corrected, why":    {edited(corrected, func(c *CorrectDeclaration) { c.Reason = "" }), "/args/reason"},

		"dismissed":          {dismissed, ""},
		"dismissed key":      {edited(dismissed, func(c *DismissDeclaration) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"dismissed shipment": {edited(dismissed, func(c *DismissDeclaration) { c.ShipmentID = "" }), "/args/shipment_id"},
		"dismissed version":  {edited(dismissed, func(c *DismissDeclaration) { c.ExpectedVersion = 0 }), "/args/expected_version"},
		"dismissed, why":     {edited(dismissed, func(c *DismissDeclaration) { c.Reason = "" }), "/args/reason"},
		"dismissed evidence": {edited(dismissed, func(c *DismissDeclaration) { c.EvidenceIDs = nil }), "/args/evidence_ids"},

		"policies":                 {InsurancePolicyListQuery{State: InsuranceInForce, EndingBefore: "2027-01-01T00:00:00Z", Search: "SCH", Limit: 10}, ""},
		"policies in no state":     {InsurancePolicyListQuery{State: "open"}, "/state"},
		"policies ending on a day": {InsurancePolicyListQuery{EndingBefore: "2027-01-01"}, "/ending_before"},
		"policies page":            {InsurancePolicyListQuery{Limit: kernel.MaxListPage + 1}, "/limit"},
		"limits":                   {BuyerLimitListQuery{PolicyID: "policy.1", PartyID: "customer.1", State: InsuranceExpired}, ""},
		"limits of a policy":       {BuyerLimitListQuery{PolicyID: "a b"}, "/policy_id"},
		"limits of a customer":     {BuyerLimitListQuery{PartyID: "a b"}, "/party_id"},
		"limits ending":            {BuyerLimitListQuery{EndingBefore: "soon"}, "/ending_before"},
		"limits in no state":       {BuyerLimitListQuery{State: "revoked"}, "/state"},
		"declarations":             {DeclarationListQuery{State: DeclarationOverdue, PartyID: "c", OrderID: "o", DueBefore: "2026-12-31"}, ""},
		"declarations by a time":   {DeclarationListQuery{DueBefore: "2026-12-31T00:00:00Z"}, "/due_before"},
		"declarations in no state": {DeclarationListQuery{State: "late"}, "/state"},
		"declarations of an order": {DeclarationListQuery{OrderID: "a b"}, "/order_id"},
	})
}

// A credit limit's Sinosure source may name the insured buyer limit it rests on, no other source. A request that names
// none is written as before the member was added, so its hash and its replay stay.
func TestCreditLimitSourceNamesTheInsuredLimit(t *testing.T) {
	named := limitRequest()
	named.Sources = []LimitSource{{Source: SourceSinosureBuyerLimit, Amount: "10000", EvidenceIDs: []string{"e"}, InsuredLimitID: "insured.1"}}
	internal, noID := limitRequest(), limitRequest()
	internal.Sources = []LimitSource{{Source: SourceInternalAssessment, Amount: "10000", EvidenceIDs: []string{"e"}, InsuredLimitID: "insured.1"}}
	noID.Sources = []LimitSource{{Source: SourceSinosureBuyerLimit, Amount: "10000", EvidenceIDs: []string{"e"}, InsuredLimitID: "a b"}}
	refusals(t, map[string]struct {
		contract validated
		path     string
	}{
		"the insurer's": {named, ""}, "the company's own": {internal, "/args/sources/0/insured_limit_id"},
		"no identifier": {noID, "/args/sources/0/insured_limit_id"},
	})
	for name, v := range map[string]any{"limit source": LimitSource{Source: SourceSinosureBuyerLimit, Amount: "1", EvidenceIDs: []string{"e"}},
		"conversion": FXSale{SoldAmount: "1", BankRate: "7"}} {
		b, err := json.Marshal(v)
		if err != nil || strings.Contains(string(b), "ForwardID") || strings.Contains(string(b), "InsuredLimitID") {
			t.Errorf("%s: %s %v", name, b, err)
		}
	}
}

// CreditInsuranceGuard's verdict, of v1 and v2: what it answers for an order on no insured limit, and for each reason to
// block with the figures; nothing the guard did not say is taken for satisfied.
func TestCreditInsuranceVerdict(t *testing.T) {
	q := CreditInsuranceQuery{OrderID: "order.1", OrderRevision: 1, ShipmentID: "shipment.1", At: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	if a := CreditInsuranceArgs(q); a[3] != (*string)(nil) || a[4] != (*string)(nil) {
		t.Fatalf("no amounts are NULL: %v", a)
	}
	q.BeforeMinor, q.AmountMinor = "0", "67200"
	if a := CreditInsuranceArgs(q); *a[3].(*string) != "0" || *a[4].(*string) != "67200" {
		t.Fatalf("amounts: %v", a)
	}
	str, big := func(s string) *string { return &s }, func(n int64) *int64 { return &n }
	scan := func(status, state, stage string, days, most *int, open, share, code *string) CreditInsuranceVerdict {
		t.Helper()
		v, err := ScanCreditInsurance(q, func(dest ...any) error {
			for i, x := range []any{status, str("insured.1"), big(2), str("policy.1"), big(1), str(state), str(stage), days, most, str("CNY"), number(2),
				str("478464"), str("USD"), number(2), str("100000"), open, share, code} {
				switch d := dest[i].(type) {
				case *string:
					*d = x.(string)
				case **string:
					*d = x.(*string)
				case **int64:
					*d = x.(*int64)
				case **int:
					*d = x.(*int)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	blocked := str(CodeCommercialReleaseBlocked)
	for _, c := range []struct {
		v                CreditInsuranceVerdict
		satisfied        bool
		evidence, reason string
	}{
		{scan(CreditWithinInsuredLimit, InsuranceInForce, "", nil, nil, str("32800"), str("67200"), nil), true,
			"within_limit/insured.1@2/policy.1@1/open=32800/share=67200/approved=100000/USD", ""},
		{scan(CreditOwnRisk, "", "", nil, nil, nil, nil, nil), true, "own_risk/insured.1", ""},
		{scan(CreditNothingOnCredit, "", "", nil, nil, nil, nil, nil), true, "nothing_on_credit/insured.1", ""},
		{scan(InsuranceLimitUsedUp, InsuranceInForce, "", nil, nil, str("32801"), str("67200"), blocked), false,
			"limit_used_up/insured.1@2/policy.1@1/open=32801/share=67200/approved=100000/USD",
			"Insured buyer limit insured.1 covers 1000.00 USD: 328.01 USD is open under it and this shipment leaves 672.00 USD more on credit"},
		{scan(InsuranceTermTooLong, InsuranceInForce, "P2", number(61), number(60), nil, nil, blocked), false,
			"term_too_long/insured.1@2/P2/days=61/approved=60", "Payment stage P2 gives 61 days; Insured buyer limit insured.1 covers terms up to 60"},
		{scan(InsuranceLimitNotInForce, InsuranceEnded, "", nil, nil, nil, nil, blocked), false, "limit_not_in_force/insured.1/ended",
			"Insured buyer limit insured.1 is ended: record its new terms, or another credit limit for the customer"},
		{scan(InsurancePolicyNotInForce, InsuranceExpired, "", nil, nil, nil, nil, blocked), false, "policy_not_in_force/insured.1/expired",
			"Credit insurance policy policy.1 is expired: record its new terms, or another credit limit for the customer"},
		{scan(InsuranceAmountsRequired, "", "", nil, nil, nil, nil, blocked), false, "amounts_required/insured.1",
			"The shipment is on insured credit and a line of the order has no price in FUL to judge it by"},
		{scan(InsuranceNoAccount, "", "", nil, nil, nil, nil, blocked), false, "no_account/insured.1",
			"Order order.1 has no order account in STL at revision 1"},
		{scan(InsuranceNoRate, InsuranceInForce, "", nil, nil, nil, nil, blocked), false, "no_rate/insured.1",
			"Insured buyer limit insured.1 is in another currency than the order's credit was reserved in: reserve it again"},
		{scan("something_new", "", "", nil, nil, nil, nil, nil), false, "something_new/insured.1", "Insured buyer limit insured.1 is something_new"},
		{scan(CreditWithinInsuredLimit, "", "", nil, nil, str("0"), str("1"), blocked), false,
			"within_limit/insured.1@2/policy.1@1/open=0/share=1/approved=100000/USD", "Insured buyer limit insured.1 is within_limit"},
	} {
		if !c.v.Insured() || c.v.Satisfied() != c.satisfied || c.v.Evidence() != c.evidence || (!c.satisfied && c.v.Reason() != c.reason) {
			t.Errorf("%s: satisfied %v, evidence %q, reason %q", c.v.Status, c.v.Satisfied(), c.v.Evidence(), c.v.Reason())
		}
	}
	// v2 adds the ways of payment: those the credit it answers for is paid by, or the one the insurer did not approve.
	modes := func(status, stage string, mode, code *string, onCredit, approved []string) CreditInsuranceVerdict {
		t.Helper()
		v, err := ScanCreditInsuranceV2(q, func(dest ...any) error {
			row := []any{status, str("insured.1"), big(2), str("policy.1"), big(1), str(InsuranceInForce), str(stage), number(0), number(60), str("USD"), number(2),
				str("67200"), str("USD"), number(2), str("100000"), str("0"), str("67200"), code, mode, onCredit, approved}
			for i := range row {
				reflect.ValueOf(dest[i]).Elem().Set(reflect.ValueOf(row[i]))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	both := []string{ModeDocumentsAgainstAcceptance, ModeOpenAccount}
	if v := modes(CreditWithinInsuredLimit, "", nil, nil, both, both); !v.Satisfied() ||
		v.Evidence() != "within_limit/insured.1@2/policy.1@1/modes=documents_against_acceptance,open_account/open=0/share=67200/approved=100000/USD" {
		t.Errorf("both ways approved: %+v %s", v, v.Evidence())
	}
	v := modes(InsuranceModeNotApproved, "P2", str(ModeDocumentsAgainstAcceptance), blocked, both, []string{ModeOpenAccount, ModeDocumentsAgainstPayment})
	if v.Satisfied() || !v.Insured() || v.Evidence() != "mode_not_approved/insured.1@2/P2/mode=documents_against_acceptance/approved=open_account,documents_against_payment" ||
		v.Reason() != "Payment stage P2 is on documents against acceptance; Insured buyer limit insured.1 covers open account, documents against payment: "+
			"record its new terms, or another credit limit for the customer" {
		t.Errorf("a way not approved: %s, %s", v.Evidence(), v.Reason())
	}
	if v := (CreditInsuranceVerdict{Status: CreditNotInsured}); v.Insured() || !v.Satisfied() {
		t.Fatalf("an order on no insured limit: %+v", v)
	}
	for _, scan := range []func(CreditInsuranceQuery, func(...any) error) (CreditInsuranceVerdict, error){ScanCreditInsurance, ScanCreditInsuranceV2} {
		if _, err := scan(q, func(...any) error { return errors.New("scan") }); err == nil {
			t.Fatal("a row that does not scan")
		}
	}
}
