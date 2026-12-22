package api

import (
	"encoding/json"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The closed contracts of charges and order results (C9): what charge.record needs for a new charge and for the
// bill of an estimate, charge.allocate's lines, the order result commands' versions.
func TestChargeAndOrderResultContracts(t *testing.T) {
	fee, cur := ConfigRef{Kind: KindFeeCategory, ConfigID: "freight", Revision: 2}, ConfigRef{Kind: KindCurrency, ConfigID: "CNY", Revision: 2}
	record := func() RecordCharge {
		return RecordCharge{IdempotencyKey: "k", ChargeID: "freight.sa", Status: ChargeEstimated,
			Source:        ChargeSource{Kind: ChargeSourceLogistics, PartyID: "forwarder.1", Reference: "OFFER-1"},
			Beneficiaries: []ChargeTarget{{Kind: ChargeTargetShipment, OrderID: "order.sa", ShipmentID: "shipment.60"}},
			FeeCategory:   &fee, Currency: &cur, Conversion: &ChargeConversion{Kind: ConversionSameCurrency}, CostComponent: ComponentPreCarriage, Amount: "500.00",
			OccurredOn: "2026-11-12", AnalysisOn: "2026-11-30", Basis: "预计运费"}
	}
	if err := record().Validate(); err != nil {
		t.Fatalf("a new estimate: %v", err)
	}
	bill := RecordCharge{IdempotencyKey: "k", ChargeID: "freight.sa", ExpectedVersion: 1, Status: ChargePending,
		Source: ChargeSource{Kind: ChargeSourceSupplierBill, PartyID: "forwarder.1", Reference: "BILL-1"}, Amount: "-12.50",
		OccurredOn: "2026-12-03", AnalysisOn: "2026-12-03", Basis: "账单", EvidenceIDs: []string{"bill.1"}}
	if err := bill.Validate(); err != nil {
		t.Fatalf("a bill: %v", err)
	}
	for name, x := range map[string]struct {
		mutate func(c *RecordCharge)
		path   string
	}{
		"status":                {func(c *RecordCharge) { c.Status = ChargeConfirmed }, "/args/status"},
		"no beneficiary":        {func(c *RecordCharge) { c.Beneficiaries = nil }, "/args/beneficiaries"},
		"shipment without id":   {func(c *RecordCharge) { c.Beneficiaries[0].ShipmentID = "" }, "/args/beneficiaries/0/shipment_id"},
		"order with a shipment": {func(c *RecordCharge) { c.Beneficiaries[0].Kind = ChargeTargetOrder }, "/args/beneficiaries/0/shipment_id"},
		"no fee category":       {func(c *RecordCharge) { c.FeeCategory = nil }, "/args/fee_category"},
		"fee category kind":     {func(c *RecordCharge) { c.FeeCategory = &cur }, "/args/fee_category/kind"},
		"fx_rate without rate":  {func(c *RecordCharge) { c.Conversion = &ChargeConversion{Kind: ConversionFXRate} }, "/args/conversion/fx_rate"},
		"a rate for same":       {func(c *RecordCharge) { c.Conversion.FXRate = &ConfigRef{Kind: KindFXRate, ConfigID: "x", Revision: 1} }, "/args/conversion/fx_rate"},
		"amount":                {func(c *RecordCharge) { c.Amount = "5.0.0" }, "/args/amount"},
		"date":                  {func(c *RecordCharge) { c.OccurredOn = "2026-11-31" }, "/args/occurred_on"},
		"bill party":            {func(c *RecordCharge) { c.Source.PartyID = "" }, "/args/source/party_id"},
		"bill reference":        {func(c *RecordCharge) { c.Source.Reference = "" }, "/args/source/reference"},
		"internal with party":   {func(c *RecordCharge) { c.Source = ChargeSource{Kind: ChargeSourceInternal, PartyID: "p"} }, "/args/source/party_id"},
		"pending, no evidence":  {func(c *RecordCharge) { c.Status = ChargePending }, "/args/evidence_ids"},
	} {
		c := record()
		x.mutate(&c)
		want(t, name, c.Validate(), x.path)
	}
	for name, x := range map[string]struct {
		mutate func(c *RecordCharge)
		path   string
	}{
		"a bill names beneficiaries": {func(c *RecordCharge) { c.Beneficiaries = []ChargeTarget{{Kind: ChargeTargetOrder, OrderID: "o"}} }, "/args/beneficiaries"},
		"a bill names a currency":    {func(c *RecordCharge) { c.Currency = &cur }, "/args/currency"},
		"a bill is pending":          {func(c *RecordCharge) { c.Status = ChargeEstimated }, "/args/status"},
	} {
		c := bill
		x.mutate(&c)
		want(t, name, c.Validate(), x.path)
	}
	alloc := AllocateCharge{IdempotencyKey: "k", ChargeID: "freight.sa", ExpectedVersion: 3, Basis: AllocationByQuantity, DataBasis: "FUL 60 / 40",
		Lines: []AllocationLine{{LineID: "A", Target: ChargeTarget{Kind: ChargeTargetShipment, OrderID: "o", ShipmentID: "s"}, Weight: "-1"}}}
	if err := alloc.Validate(); err != nil {
		t.Fatalf("a negative weight is the rules' refusal, not the contract's: %v", err)
	}
	alloc.Basis = AllocationByVolume
	want(t, "basis", alloc.Validate(), "/args/basis")
	if err := (ReviewOrderResult{IdempotencyKey: "k", OrderID: "order.1"}).Validate(); err != nil {
		t.Fatalf("a first review: %v", err)
	}
	want(t, "close at 0", CloseOrderResult{IdempotencyKey: "k", OrderID: "order.1"}.Validate(), "/args/expected_version")
	want(t, "reopen without reason", ReopenOrderResult{IdempotencyKey: "k", OrderID: "order.1", ExpectedVersion: 3}.Validate(), "/args/reason")
}

func want(t *testing.T, name string, err error, path string) {
	t.Helper()
	rej, ok := kernel.AsRejection(err)
	if !ok || rej.Code != kernel.CodeSchemaInvalid || rej.Fields[0].Path != path {
		t.Fatalf("%s: want SCHEMA_INVALID at %s, got %v", name, path, err)
	}
}

// charge.allocate by a consolidation (S7-05): it names the consolidation and one of the four measures; the basis, the
// data basis and the lines follow from them and are refused beside it, even as an empty list. A stated allocation
// is asked, and hashed, as it was before there were consolidations.
func TestAllocateByAConsolidationContract(t *testing.T) {
	measured := func(measure string) AllocateCharge {
		return AllocateCharge{IdempotencyKey: "k", ChargeID: "freight.sa", ExpectedVersion: 3, EvidenceIDs: []string{"bill.1"},
			Consolidation: &AllocationConsolidation{ConsolidationID: "ccn.1", Measure: measure}}
	}
	for _, m := range []string{"volume_cbm", "gross_weight_kg", "cartons", "pieces"} {
		if err := measured(m).Validate(); err != nil {
			t.Errorf("by %s: %v", m, err)
		}
	}
	for name, x := range map[string]struct {
		mutate func(c *AllocateCharge)
		path   string
	}{
		"key":              {func(c *AllocateCharge) { c.IdempotencyKey = "" }, "/idempotency_key"},
		"charge":           {func(c *AllocateCharge) { c.ChargeID = "" }, "/args/charge_id"},
		"version":          {func(c *AllocateCharge) { c.ExpectedVersion = 0 }, "/args/expected_version"},
		"no consolidation": {func(c *AllocateCharge) { c.Consolidation.ConsolidationID = "" }, "/args/consolidation/consolidation_id"},
		"no measure":       {func(c *AllocateCharge) { c.Consolidation.Measure = "" }, "/args/consolidation/measure"},
		"net weight":       {func(c *AllocateCharge) { c.Consolidation.Measure = "net_weight_kg" }, "/args/consolidation/measure"},
		"a basis too":      {func(c *AllocateCharge) { c.Basis = AllocationByWeight }, "/args/basis"},
		"a data basis too": {func(c *AllocateCharge) { c.DataBasis = "B/L" }, "/args/data_basis"},
		"lines too":        {func(c *AllocateCharge) { c.Lines = []AllocationLine{} }, "/args/lines"},
		"evidence twice":   {func(c *AllocateCharge) { c.EvidenceIDs = []string{"bill.1", "bill.1"} }, "/args/evidence_ids/1"},
	} {
		c := measured(MeasureVolume)
		x.mutate(&c)
		want(t, name, c.Validate(), x.path)
	}
	stated, err := json.Marshal(AllocateCharge{ChargeID: "freight.sa", Basis: AllocationByQuantity, DataBasis: "FUL 60 / 40",
		Lines: []AllocationLine{{LineID: "A", Target: ChargeTarget{Kind: ChargeTargetOrder, OrderID: "o"}, Weight: "1"}}})
	if err != nil || string(stated) != `{"IdempotencyKey":"","ChargeID":"freight.sa","ExpectedVersion":0,"Basis":"quantity","DataBasis":"FUL 60 / 40",`+
		`"EvidenceIDs":null,"Lines":[{"LineID":"A","Target":{"Kind":"order","OrderID":"o","ShipmentID":""},"Weight":"1"}]}` {
		t.Errorf("the request a stated allocation is hashed by: %s %v", stated, err)
	}
}
