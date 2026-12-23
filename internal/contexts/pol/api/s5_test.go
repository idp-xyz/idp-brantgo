package api

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// The S5 contract additions (owner decision 2026-11-12; s5-plan A3a): exchange rates for credit
// (STL-INV-004) and settlement (STL-INV-007); release control documents on a payment stage (S5 D-5,
// G0 F-04); the credit policy's secured documents, validities and two approvers above the highest
// tier (S5 D-6, STL-INV-005); shipment document templates (WBS S5-08, D-12); the export tax policy
// (CN-AT12); the packing list's numbers.
func TestS5Contracts(t *testing.T) {
	pl := func(d *ConfigData) {
		d.ShipmentDocumentTemplate.DocumentKind = ShipmentDocumentPackingList
		d.ShipmentDocumentTemplate.Sections = []string{"seller", "buyer", "identity", "shipment", "packages", "totals", "marks", "notes"}
		d.ShipmentDocumentTemplate.Clauses = nil
	}
	documents := func(d *ConfigData) {
		d.PaymentTerms.Stages[1] = PaymentStage{StageID: "balance", Percent: "70", Trigger: TriggerAfterShipment,
			ReleaseControl: ReleaseControlDocuments}
	}
	for _, c := range []struct {
		kind string
		edit func(*ConfigData)
		want string
	}{
		{KindFXRate, func(d *ConfigData) { d.FXRate.Purpose = PurposeCredit }, "OK"},
		{KindFXRate, func(d *ConfigData) { d.FXRate.Purpose = PurposeSettlement }, "OK"},
		{KindFXRate, func(d *ConfigData) { d.FXRate.Purpose = "receivable" }, "SCHEMA_INVALID /args/data/purpose"},
		{KindPaymentTerms, documents, "OK"},
		{KindPaymentTerms, func(d *ConfigData) { documents(d); d.PaymentTerms.Stages[1].ReleaseControl = "telex_release" },
			"SCHEMA_INVALID /args/data/stages/1/release_control"},
		// WBS S8-01: the instruments a stage may name; POL's rules judge where one may stand (config.Validate).
		{KindPaymentTerms, func(d *ConfigData) { documents(d); d.PaymentTerms.Stages[1].Instrument = InstrumentLetterOfCredit }, "OK"},
		{KindPaymentTerms, func(d *ConfigData) {
			documents(d)
			d.PaymentTerms.Stages[1].Instrument = InstrumentDocumentsAgainstPayment
		}, "OK"},
		{KindPaymentTerms, func(d *ConfigData) { d.PaymentTerms.Stages[1].Instrument = InstrumentDocumentsAgainstAcceptance }, "OK"},
		{KindPaymentTerms, func(d *ConfigData) { documents(d); d.PaymentTerms.Stages[1].Instrument = "cheque" },
			"SCHEMA_INVALID /args/data/stages/1/instrument"},
		{KindCreditPolicy, func(d *ConfigData) {
			p := d.CreditPolicy
			p.DocumentsSecured, p.TwoApproversAboveTop, p.ReservationValidityDays, p.DecisionValidityDays = true, true, 3650, 1
		}, "OK"},
		{KindCreditPolicy, func(d *ConfigData) { d.CreditPolicy.ReservationValidityDays = 0 }, "SCHEMA_INVALID /args/data/reservation_validity_days"},
		{KindCreditPolicy, func(d *ConfigData) { d.CreditPolicy.ReservationValidityDays = 3651 },
			"SCHEMA_INVALID /args/data/reservation_validity_days"},
		{KindCreditPolicy, func(d *ConfigData) { d.CreditPolicy.DecisionValidityDays = 0 }, "SCHEMA_INVALID /args/data/decision_validity_days"},
		{KindShipmentDocumentTemplate, func(*ConfigData) {}, "OK"},
		{KindShipmentDocumentTemplate, pl, "OK"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) {
			pl(d)
			d.ShipmentDocumentTemplate.Language = LanguageZhCN
			d.ShipmentDocumentTemplate.Sections = append(d.ShipmentDocumentTemplate.Sections, "consignee", "notify", "signatures")
		}, "OK"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) { slices.Reverse(d.ShipmentDocumentTemplate.Sections) }, "OK"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) {
			pl(d)
			d.ShipmentDocumentTemplate.Sections = slices.DeleteFunc(d.ShipmentDocumentTemplate.Sections, func(s string) bool { return s == "marks" })
		}, "SCHEMA_INVALID /args/data/sections"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) { d.ShipmentDocumentTemplate.Sections[5] = "packages" },
			"SCHEMA_INVALID /args/data/sections/5"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) { pl(d); d.ShipmentDocumentTemplate.Sections[4] = "lines" },
			"SCHEMA_INVALID /args/data/sections/4"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) { d.ShipmentDocumentTemplate.Sections[1] = "seller" },
			"SCHEMA_INVALID /args/data/sections/1"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) { d.ShipmentDocumentTemplate.DocumentKind = OrderDocumentProformaInvoice },
			"SCHEMA_INVALID /args/data/document_kind"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) { d.ShipmentDocumentTemplate.RendererVersion = OrderRendererVersion },
			"SCHEMA_INVALID /args/data/renderer_version"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) { d.ShipmentDocumentTemplate.Language = "fr" }, "SCHEMA_INVALID /args/data/language"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) { d.ShipmentDocumentTemplate.Title = " " }, "SCHEMA_INVALID /args/data/title"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) { d.ShipmentDocumentTemplate.Clauses = nil }, "SCHEMA_INVALID /args/data/clauses"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) { pl(d); d.ShipmentDocumentTemplate.Clauses = []string{"c"} },
			"SCHEMA_INVALID /args/data/clauses"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) { d.ShipmentDocumentTemplate.Clauses = []string{strings.Repeat("条", 2001)} },
			"SCHEMA_INVALID /args/data/clauses/0"},
		{KindShipmentDocumentTemplate, func(d *ConfigData) { d.ShipmentDocumentTemplate.FooterNote = strings.Repeat("注", 5001) },
			"SCHEMA_INVALID /args/data/footer_note"},
		{KindExportTaxPolicy, func(*ConfigData) {}, "OK"},
		{KindExportTaxPolicy, func(d *ConfigData) { d.ExportTaxPolicy.RefundMethod = RefundExemptCreditRefund }, "OK"},
		{KindExportTaxPolicy, func(d *ConfigData) { d.ExportTaxPolicy.RefundMethod = RefundNotApplicable }, "OK"},
		// S5R-D14: exempt and taxable are refund methods; not_applicable passes the contract and POL's
		// rules refuse it on a new revision (POL-INV-006, config.Validate).
		{KindExportTaxPolicy, func(d *ConfigData) { d.ExportTaxPolicy.RefundMethod = RefundExempt }, "OK"},
		{KindExportTaxPolicy, func(d *ConfigData) { d.ExportTaxPolicy.RefundMethod = RefundTaxable }, "OK"},
		{KindExportTaxPolicy, func(d *ConfigData) { d.ExportTaxPolicy.RefundMethod = "exempt-refund" }, "SCHEMA_INVALID /args/data/refund_method"},
		{KindExportTaxPolicy, func(d *ConfigData) { d.ExportTaxPolicy.PolicyBasis = "" }, "SCHEMA_INVALID /args/data/policy_basis"},
		{KindExportTaxPolicy, func(d *ConfigData) { d.ExportTaxPolicy.ProfessionalReviewEvidenceID = "" },
			"SCHEMA_INVALID /args/data/professional_review_evidence_id"},
		{KindExportTaxPolicy, func(d *ConfigData) { d.ExportTaxPolicy.Name = "" }, "SCHEMA_INVALID /args/data/name"},
		{KindNumberSequence, func(d *ConfigData) { d.NumberSequence.DocumentType = DocumentTypePackingList }, "OK"},
		{KindDocumentTemplate, func(d *ConfigData) { d.DocumentTemplate.DocumentType = DocumentTypePackingList }, "OK"},
	} {
		d := valid()[c.kind]
		c.edit(&d)
		if got := code(save(c.kind, d).Validate()); got != c.want {
			t.Errorf("%s: %s, want %s", c.kind, got, c.want)
		}
	}
	// Later kinds follow them (sales_price, the twenty-third: owner decision 2026-11-18, sales_price_test.go).
	if len(kinds) < 22 || kinds[20] != KindShipmentDocumentTemplate || kinds[21] != KindExportTaxPolicy ||
		!KindImplemented(KindShipmentDocumentTemplate) || !KindImplemented(KindExportTaxPolicy) {
		t.Fatal("shipment_document_template and export_tax_policy are the twenty-first and twenty-second kinds")
	}
	need, may := ShipmentDocumentSections(ShipmentDocumentPackingList)
	need[0] = "changed"
	if again, _ := ShipmentDocumentSections(ShipmentDocumentPackingList); again[0] != "seller" || len(again) != 8 || len(may) != 4 {
		t.Fatal("the section lists are copies")
	}
	if need, may = ShipmentDocumentSections("bill_of_lading"); need != nil || may != nil {
		t.Fatal("an unknown kind has no sections")
	}
}

// Credit and settlement rates are looked up like the others; a FoundationSnapshot is captured for
// a calculation only (cost_estimate or quotation), as the database requires.
func TestS5ExchangeRatePurposes(t *testing.T) {
	at := time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)
	for _, purpose := range []string{PurposeCostEstimate, PurposeQuotation, PurposeCredit, PurposeSettlement} {
		if got := code(FXQuery{FromCurrency: "CNY", ToCurrency: "USD", Purpose: purpose, At: at}.Validate()); got != "OK" {
			t.Errorf("%s: %s", purpose, got)
		}
	}
	snapshot := CaptureSnapshot{IdempotencyKey: "k1", SnapshotID: "s1", Purpose: PurposeQuotation,
		Refs: []ConfigRef{{Kind: KindFXRate, ConfigID: "usd.cny", Revision: 1}}}
	if got := code(snapshot.Validate()); got != "OK" {
		t.Fatal(got)
	}
	for _, purpose := range []string{PurposeCredit, PurposeSettlement} {
		snapshot.Purpose = purpose
		if got := code(snapshot.Validate()); got != "SCHEMA_INVALID /args/purpose" {
			t.Errorf("a %s snapshot: %s", purpose, got)
		}
	}
}

// WBS S8-01: a stage paid by remittance is, for the request hash, the stage it was before a stage could name an instrument, so
// a command sent before is still recognised when it is sent again.
func TestARemittedStageIsTheRequestItWas(t *testing.T) {
	for want, stage := range map[string]PaymentStage{
		`{"StageID":"P1","Percent":"30","Trigger":"order_confirmed","Days":0,"ReleaseControl":""}`: {StageID: "P1", Percent: "30",
			Trigger: TriggerOrderConfirmed},
		`{"StageID":"P2","Percent":"70","Trigger":"after_shipment","Days":30,"ReleaseControl":"documents"}`: {StageID: "P2", Percent: "70",
			Trigger: TriggerAfterShipment, Days: 30, ReleaseControl: ReleaseControlDocuments},
		`{"StageID":"P2","Percent":"70","Trigger":"after_shipment","Days":0,"ReleaseControl":"documents","Instrument":"letter_of_credit"}`: {
			StageID: "P2", Percent: "70", Trigger: TriggerAfterShipment, ReleaseControl: ReleaseControlDocuments, Instrument: InstrumentLetterOfCredit},
	} {
		if raw, err := json.Marshal(stage); err != nil || string(raw) != want {
			t.Errorf("%s %v, want %s", raw, err, want)
		}
	}
}

// A calendar without worked weekend days is, for the request hash, the calendar it was before it could name them.
func TestACalendarWithoutWorkingDatesIsTheRequestItWas(t *testing.T) {
	cal := Calendar{TimeZone: "Asia/Shanghai", WorkingWeekdays: []int{1, 2, 3, 4, 5}, Holidays: []string{"2026-10-01"}}
	const before = `{"TimeZone":"Asia/Shanghai","WorkingWeekdays":[1,2,3,4,5],"Holidays":["2026-10-01"]}`
	for _, none := range [][]string{nil, {}} {
		cal.WorkingDates = none
		if raw, err := json.Marshal(cal); err != nil || string(raw) != before {
			t.Errorf("%s %v, want %s", raw, err, before)
		}
	}
	cal.WorkingDates = []string{"2026-10-10"}
	if raw, err := json.Marshal(cal); err != nil || string(raw) == before {
		t.Errorf("a worked weekend day is part of the request: %s %v", raw, err)
	}
}
