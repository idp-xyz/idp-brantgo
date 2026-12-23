package api

import (
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func openingCommand() RecordOpeningOrder {
	place := BusinessRef{Kind: PlaceKind, ID: "DEHAM", Revision: 1}
	ref := func(kind, id string) ConfigRef { return ConfigRef{Kind: kind, ID: id, Revision: 1} }
	return RecordOpeningOrder{IdempotencyKey: "k1", OrderID: "order.old", ReviewID: "review.old", OldNumber: "SO-2025/117 甲", ContractDate: "2026-09-01",
		CutoffAt: "2026-12-31T16:00:00Z", Evidence: []Evidence{{SourceID: "contract", Locator: "p. 1"}}, IssuerRef: ref("company_profile", "company.A"),
		CustomerRef: PartyRef{PartyID: "customer.1", Revision: 2}, ContactRef: ContactRef{ContactID: "contact.1", RowVersion: 2},
		CustomerAddressRefs: []AddressRoleRef{{PartyID: "customer.1", PartyRevision: 2, AddressID: "hq"}}, CurrencyRef: ref("currency", "USD"),
		Terms: AmendmentTerms{TradeTermsRef: ref("trade_terms", "FCA"), NamedPlaceRef: place, PaymentTermsRef: ref("payment_terms", "30-70"),
			Delivery: Delivery{Kind: DeliveryFixed, Date: "2027-01-31", Milestone: MilestoneHandover, PlaceRef: place, TimeZone: "Asia/Shanghai"}},
		Lines: []OpeningLine{{LineID: "L1", Sku: SkuRef{SkuID: "sku.1", SpecRevision: 1}, ContractQuantity: "100", ShippedQuantity: "0", UnitRef: ref("unit", "PCS"),
			UnitPrice: "8.00", PriceBasisQuantity: "1", DiscountRatio: "0", TaxApplicationRef: ref("tax_application", "sales.sku.1")}}}
}

// TRD-INV-027: the form of order.opening.record is closed, and every member that breaks it is named at once.
func TestRecordOpeningOrderContract(t *testing.T) {
	if err := openingCommand().Validate(); err != nil {
		t.Fatal(err)
	}
	for want, change := range map[string]func(c *RecordOpeningOrder){
		"/args/old_number":                            func(c *RecordOpeningOrder) { c.OldNumber = " SO-1" },
		"/args/contract_date":                         func(c *RecordOpeningOrder) { c.ContractDate = "2026-02-30" },
		"/args/cutoff_at":                             func(c *RecordOpeningOrder) { c.CutoffAt = "2026-12-31" },
		"/args/evidence":                              func(c *RecordOpeningOrder) { c.Evidence = nil },
		"/args/lines":                                 func(c *RecordOpeningOrder) { c.Lines = nil },
		"/args/lines/0/contract_quantity":             func(c *RecordOpeningOrder) { c.Lines[0].ContractQuantity = "0" },
		"/args/lines/0/shipped_quantity":              func(c *RecordOpeningOrder) { c.Lines[0].ShippedQuantity = "" },
		"/args/lines/0/unit_price":                    func(c *RecordOpeningOrder) { c.Lines[0].UnitPrice = "8,00" },
		"/args/payment_plan/0/amount_minor":           func(c *RecordOpeningOrder) { c.PaymentPlan = []OpeningPayment{{StageID: "P1", AmountMinor: "-1"}} },
		"/args/charges/0/included_line_id":            func(c *RecordOpeningOrder) { c.Charges = []OpeningCharge{openingCharge()} },
		"/args/customer_address_refs":                 func(c *RecordOpeningOrder) { c.CustomerAddressRefs = nil },
		"/args/analysis/comparison_currency_ref/kind": func(c *RecordOpeningOrder) { c.Analysis = &OpeningAnalysisRef{} },
	} {
		c := openingCommand()
		change(&c)
		if got := pathOf(c.Validate()); got != kernel.CodeSchemaInvalid+" "+want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	c := openingCommand()
	c.OldNumber, c.ContractDate, c.Lines[0].DiscountRatio = strings.Repeat("9", maxOldNumber+1), "", "1"
	rej, _ := kernel.AsRejection(c.Validate())
	var paths []string
	for _, f := range rej.Fields {
		paths = append(paths, f.Path)
	}
	if !slices.Equal(paths, []string{"/args/old_number", "/args/contract_date", "/args/lines/0/discount_ratio"}) {
		t.Fatalf("problems %v", paths)
	}
}

func openingCharge() OpeningCharge {
	return OpeningCharge{ChargeID: "C1", FeeCategoryRef: ConfigRef{Kind: "fee_category", ID: "freight", Revision: 1}, ObligationKey: "freight", Amount: "50.00",
		Inclusion: InclusionIncludedInLine, TaxApplicationRef: ConfigRef{Kind: "tax_application", ID: "sales.freight", Revision: 1}}
}

func TestDecideOpeningOrderContract(t *testing.T) {
	good := DecideOpeningOrder{IdempotencyKey: "k1", OrderID: "order.old", ExpectedVersion: 1, ReviewID: "review.old", OrderHash: strings.Repeat("a", 64),
		Decision: DecisionApprove}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for want, change := range map[string]func(c *DecideOpeningOrder){
		"/args/decision":   func(c *DecideOpeningOrder) { c.Decision = "later" },
		"/args/order_hash": func(c *DecideOpeningOrder) { c.OrderHash = "x" },
		"/args/reason":     func(c *DecideOpeningOrder) { c.Decision = DecisionReject },
		"/args/risk_acknowledgements": func(c *DecideOpeningOrder) {
			c.Decision, c.Reason, c.RiskAcknowledgements = DecisionReject, "no", []RiskAcknowledgement{{Path: "/contact_ref", Code: "REFERENCE_STALE"}}
		},
	} {
		c := good
		change(&c)
		if got := pathOf(c.Validate()); got != kernel.CodeSchemaInvalid+" "+want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}
