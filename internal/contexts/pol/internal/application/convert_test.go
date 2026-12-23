package application

import (
	"reflect"
	"slices"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/config"
)

// Every kind's contract data survives the trip into domain content and back unchanged, so a stored
// revision reads back as it was saved and hashes as it was saved.
func TestEveryKindConvertsBothWays(t *testing.T) {
	calendar := &api.ConfigRef{Kind: api.KindCalendar, ConfigID: "cal", Revision: 2}
	tax := api.ConfigRef{Kind: api.KindTaxProfile, ConfigID: "tax", Revision: 1}
	for kind, d := range map[string]api.ConfigData{
		api.KindCompanyProfile: {CompanyProfile: &api.CompanyProfile{LegalName: "合成企业", RegistrationNo: "S", Country: "CN", Address: "a",
			BaseCurrency: "CNY", TimeZone: "Asia/Shanghai", PolicyScope: "p"}},
		api.KindCurrency: {Currency: &api.Currency{Code: "USD", Name: "USD", MinorUnits: 2, Rounding: "HALF_UP"}},
		api.KindUnit:     {Unit: &api.Unit{Code: "PCS", Name: "件", Dimension: "count"}},
		api.KindGLPostingProfile: {GLPostingProfile: &api.GLPostingProfile{Name: "n", TargetSystem: "yonyou", BookCurrency: "CNY", TimeZone: "UTC",
			VoucherWord: "记", Accounts: []api.PostingAccount{{Role: "payable", Code: "2202", Dimensions: []string{"supplier"}}},
			ChargeExpenses: []api.ChargeExpenseAccount{{FeeCategoryID: "freight", Code: "660105", Dimensions: []string{"order"}}},
			BankAccounts:   []api.LedgerBankAccount{{BankAccountID: "bank", Code: "100202"}}}},
		api.KindBankStatementLayout: {BankStatementLayout: &api.BankStatementLayout{Name: "n", Encoding: "utf-8", SkipRows: 2, SkipLastRows: 1,
			Columns: api.StatementColumns{BookingDate: "a", ValueDate: "b", Amount: "c", Balance: "d", Reference: "e", CounterpartyName: "f",
				CounterpartyAccount: "g", Text: "h", Account: "i", Currency: "j"}, DateFormat: "DD.MM.YYYY", ThousandsMark: "point",
			DecimalMark: "comma", Sign: "debit_positive"}},
		api.KindPurchaseOrderDocumentTemplate: {PurchaseOrderDocumentTemplate: &api.PurchaseOrderDocumentTemplate{Name: "n", Language: "en",
			RendererVersion: "purchase-text/0.1.0", Title: "Purchase order", Sections: []string{"buyer", "lines"}, Clauses: []string{"c"},
			FooterNote: "f"}},
		api.KindUnitConversion: {UnitConversion: &api.UnitConversion{SkuID: "sku", SpecRevision: 3, FromUnit: "DOZEN", ToUnit: "PCS",
			Factor: "12", Basis: "b"}},
		api.KindFXRate: {FXRate: &api.FXRate{FromCurrency: "USD", ToCurrency: "CNY", Rate: "7.123456", Purpose: "cost_estimate",
			SourceName: "s", ObservedAt: "2026-10-22T00:00:00.000000Z"}},
		api.KindCalendar: {Calendar: &api.Calendar{TimeZone: "Asia/Shanghai", WorkingWeekdays: []int{1, 2, 3, 4, 5}, Holidays: []string{},
			WorkingDates: []string{"2026-10-10"}}},
		api.KindTradeTerms: {TradeTerms: &api.TradeTerms{Incoterm: "FCA", Edition: "2020", NamedPlace: "n", ResponsibilityNote: "r",
			Delivery: api.Delivery{Kind: "lead_time", AnchorEvent: "technical_approved", Days: 30, DayBasis: "working", Calendar: calendar}}},
		api.KindPaymentTerms: {PaymentTerms: &api.PaymentTerms{Name: "n", Stages: []api.PaymentStage{{StageID: "s", Percent: "100",
			Trigger: "before_shipment"}}, DayBasis: "working", Calendar: calendar}},
		"payment_terms paid against the documents": {PaymentTerms: &api.PaymentTerms{Name: "n", Stages: []api.PaymentStage{
			{StageID: "d", Percent: "30", Trigger: "order_confirmed"}, {StageID: "b", Percent: "70", Trigger: "after_shipment", Days: 30,
				ReleaseControl: api.ReleaseControlDocuments}}}},
		"payment_terms by letter of credit": {PaymentTerms: &api.PaymentTerms{Name: "n", Stages: []api.PaymentStage{
			{StageID: "lc", Percent: "100", Trigger: "after_shipment", ReleaseControl: api.ReleaseControlDocuments,
				Instrument: api.InstrumentLetterOfCredit}}}},
		api.KindTaxProfile: {TaxProfile: &api.TaxProfile{Name: "n", Rate: "0.13", PriceBasis: "inclusive", RecoveryTreatment: "unknown",
			PolicyBasis: "p"}},
		api.KindTaxApplication: {TaxApplication: &api.TaxApplication{Name: "n", Side: "sales", SubjectKind: "fee_category", SubjectID: "freight",
			PartyID: "customer", TaxProfile: tax, Jurisdiction: "CN", BasisNote: "b"}},
		api.KindFeeCategory: {FeeCategory: &api.FeeCategory{Name: "n", Category: "freight", Side: "sales_charge", Inclusion: "separate",
			AllocationBasis: "value", PolicyBasis: "p"}},
		api.KindPricingPolicy: {PricingPolicy: &api.PricingPolicy{Name: "n", CalculationCurrency: "CNY", MinimumMargin: "0.25", QuoteValidDays: 7,
			MaxFXAgeSeconds: 86400, TaxProfile: tax}},
		api.KindBankAccount: {BankAccount: &api.BankAccount{OwnerKind: "party", OwnerID: "customer", BankName: "b", AccountNumber: "SECRET12345678",
			Currency: "CNY", Purpose: "receipt"}},
		api.KindNumberSequence: {NumberSequence: &api.NumberSequence{DocumentType: "quote", Prefix: "QT-", Width: 5, Reset: "annual", TimeZone: "UTC"}},
		api.KindDocumentTemplate: {DocumentTemplate: &api.DocumentTemplate{Name: "n", DocumentType: "quote", TemplateText: "{document.number}",
			FieldNames: []string{"document.number"}}},
		api.KindQuoteDocumentTemplate: {QuoteDocumentTemplate: &api.QuoteDocumentTemplate{Name: "n", Language: "en",
			RendererVersion: "quote-text/0.1.0", Title: "Quotation", Sections: api.QuoteSections(), FooterNote: "f"}},
		api.KindOrderDocumentTemplate: {OrderDocumentTemplate: &api.OrderDocumentTemplate{Name: "n", DocumentKind: "proforma_invoice",
			Language: "en", RendererVersion: "order-text/0.1.0", Title: "Proforma invoice",
			Sections: []string{"seller", "buyer", "identity", "lines", "totals", "terms", "delivery", "payments", "clauses", "notes"},
			Clauses:  []string{"Bank charges outside China are the buyer's."}, FooterNote: "f"}},
		api.KindCreditPolicy: {CreditPolicy: &api.CreditPolicy{Name: "n", Currency: "CNY", DefaultLimit: "0", LimitSources: []string{"internal_assessment"},
			ApprovalTiers: []api.CreditApprovalTier{{Level: "officer", MaxAmount: "1000"}}, OverdueToleranceDays: 30}},
		"credit_policy of S5": {CreditPolicy: &api.CreditPolicy{Name: "n", Currency: "USD", DefaultLimit: "0", LimitSources: []string{"internal_assessment"},
			ApprovalTiers:        []api.CreditApprovalTier{{Level: "credit_officer", MaxAmount: "1000"}, {Level: "credit_manager", MaxAmount: "5000"}},
			OverdueToleranceDays: 30, DocumentsSecured: true, ReservationValidityDays: 30, DecisionValidityDays: 7, TwoApproversAboveTop: true}},
		api.KindShipmentDocumentTemplate: {ShipmentDocumentTemplate: &api.ShipmentDocumentTemplate{Name: "n", DocumentKind: "packing_list",
			Language: "zh-CN", RendererVersion: "shipment-text/0.1.0", Title: "装箱单",
			Sections: []string{"seller", "buyer", "identity", "shipment", "packages", "totals", "marks", "clauses", "notes"},
			Clauses:  []string{"唛头见各箱。"}, FooterNote: "f"}},
		api.KindExportTaxPolicy: {ExportTaxPolicy: &api.ExportTaxPolicy{Name: "n", RefundMethod: "exempt_refund", PolicyBasis: "b",
			ProfessionalReviewEvidenceID: "review"}},
		api.KindLegalTerms: {LegalTerms: &api.LegalTerms{Name: "n", GoverningLaw: "DE", CISG: "applies", FormationRule: "arrival",
			DisputeResolution: api.DisputeResolution{Method: "arbitration", Institution: "i", Seat: "Hamburg", Language: "de"}}},
		"company_profile with its default legal terms": {CompanyProfile: &api.CompanyProfile{LegalName: "合成企业", RegistrationNo: "S",
			Country: "CN", Address: "a", BaseCurrency: "CNY", TimeZone: "Asia/Shanghai", PolicyScope: "p",
			DefaultLegalTerms: &api.ConfigRef{Kind: api.KindLegalTerms, ConfigID: "legal.default", Revision: 3}}},
	} {
		switch {
		case d.CompanyProfile != nil:
			kind = api.KindCompanyProfile
		case d.PaymentTerms != nil:
			kind = api.KindPaymentTerms
		case d.CreditPolicy != nil:
			kind = api.KindCreditPolicy
		}
		c := content(api.SaveDraft{Kind: kind, ValidFrom: "2026-10-22T00:00:00Z", ValidUntil: "2026-10-23T00:00:00Z", Data: d})
		raw, err := c.DataJSON()
		if err != nil {
			t.Fatal(kind, err)
		}
		stored := config.Content{Kind: c.Kind, ValidFrom: c.ValidFrom, ValidUntil: c.ValidUntil}
		if err = stored.DecodeData(raw); err != nil {
			t.Fatal(kind, err)
		}
		if back := data(stored); !reflect.DeepEqual(back, d) {
			t.Errorf("%s: %+v came back as %+v", kind, d, back)
		}
	}
}

func TestCalendarIsStoredInAscendingOrder(t *testing.T) {
	c := content(api.SaveDraft{Kind: api.KindCalendar, ValidFrom: "2026-10-22T00:00:00Z", Data: api.ConfigData{Calendar: &api.Calendar{
		TimeZone: "Asia/Shanghai", WorkingWeekdays: []int{5, 1, 3}, Holidays: []string{"2026-10-02", "2026-10-01"},
		WorkingDates: []string{"2026-10-10", "2026-09-27"}}}})
	if raw, _ := c.DataJSON(); string(raw) != `{"time_zone":"Asia/Shanghai","working_weekdays":[1,3,5],"holidays":["2026-10-01","2026-10-02"],`+
		`"working_dates":["2026-09-27","2026-10-10"]}` {
		t.Fatalf("%s", raw)
	}
	empty := content(api.SaveDraft{Kind: api.KindCalendar, ValidFrom: "2026-10-22T00:00:00Z", Data: api.ConfigData{Calendar: &api.Calendar{
		TimeZone: "UTC", WorkingWeekdays: []int{1}, WorkingDates: []string{}}}})
	if raw, _ := empty.DataJSON(); string(raw) != `{"time_zone":"UTC","working_weekdays":[1],"holidays":[]}` {
		t.Fatalf("%s", raw)
	}
}

// The domain judges templates by the same fixed fields the contract admits.
func TestTemplateFieldsAreTheContractsFields(t *testing.T) {
	if !slices.Equal(api.TemplateFields(), config.TemplateFields) {
		t.Fatalf("api %v, domain %v", api.TemplateFields(), config.TemplateFields)
	}
}

// Python test_foundation.py test_sensitive_account_field_requires_separate_grant: readers without
// the separate grant see the last four characters only.
func TestMaskKeepsTheLastFourCharacters(t *testing.T) {
	for in, want := range map[string]string{"1234567890": "******7890", "SECRET12345678": "**********5678", "1234": "1234", "账户号码1234": "****1234"} {
		if got := mask(in); got != want {
			t.Errorf("mask(%q) = %q, want %q", in, got, want)
		}
	}
}
