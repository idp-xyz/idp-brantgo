package api

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// save is a save of data as kind, bounded like every exchange rate.
func save(kind string, data ConfigData) SaveDraft {
	return SaveDraft{IdempotencyKey: "k1", Kind: kind, ConfigID: "c1", ValidFrom: "2026-10-22T00:00:00Z", ValidUntil: "2026-10-23T00:00:00Z",
		Data: data}
}

var calendarRef = &ConfigRef{Kind: KindCalendar, ConfigID: "cal", Revision: 1}

// valid returns well-formed data of every implemented kind.
func valid() map[string]ConfigData {
	return map[string]ConfigData{
		KindCompanyProfile: {CompanyProfile: &CompanyProfile{LegalName: "合成企业", RegistrationNo: "SYNTHETIC", Country: "CN", Address: "合成地址",
			BaseCurrency: "CNY", TimeZone: "Asia/Shanghai", PolicyScope: "synthetic"}},
		KindCurrency: {Currency: &Currency{Code: "USD", Name: "US dollar", MinorUnits: 2, Rounding: RoundingHalfUp}},
		KindUnit:     {Unit: &Unit{Code: "PCS", Name: "件", Dimension: DimensionCount}},
		KindUnitConversion: {UnitConversion: &UnitConversion{SkuID: "sku", SpecRevision: 1, FromUnit: "DOZEN", ToUnit: "PCS", Factor: "12",
			Basis: "packaging"}},
		KindFXRate: {FXRate: &FXRate{FromCurrency: "USD", ToCurrency: "CNY", Rate: "7.123456", Purpose: PurposeCostEstimate,
			SourceName: "SYNTHETIC RATE", ObservedAt: "2026-10-22T00:00:00Z"}},
		KindCalendar: {Calendar: &Calendar{TimeZone: "Asia/Shanghai", WorkingWeekdays: []int{1, 2, 3, 4, 5}, Holidays: []string{"2026-10-01"}}},
		KindTradeTerms: {TradeTerms: &TradeTerms{Incoterm: "FCA", Edition: IncotermsEdition2020, NamedPlace: "TEST", ResponsibilityNote: "note",
			Delivery: Delivery{Kind: DeliveryLeadTime, AnchorEvent: AnchorTechnicalApproved, Days: 30, DayBasis: DayBasisWorking, Calendar: calendarRef}}},
		KindPaymentTerms: {PaymentTerms: &PaymentTerms{Name: "30/70", Stages: []PaymentStage{{StageID: "deposit", Percent: "30",
			Trigger: TriggerOrderConfirmed}, {StageID: "balance", Percent: "70", Trigger: TriggerBeforeShipment}}}},
		KindTaxProfile: {TaxProfile: &TaxProfile{Name: "SYNTHETIC TAX", Rate: "0.13", PriceBasis: PriceBasisInclusive,
			RecoveryTreatment: RecoveryNonrecoverable, PolicyBasis: "test only"}},
		KindTaxApplication: {TaxApplication: &TaxApplication{Name: "sales", Side: TaxSideSales, SubjectKind: SubjectSKU, SubjectID: "sku",
			TaxProfile: ConfigRef{Kind: KindTaxProfile, ConfigID: "tax", Revision: 1}, Jurisdiction: "CN", BasisNote: "synthetic"}},
		KindFeeCategory: {FeeCategory: &FeeCategory{Name: "包装", Category: "packaging", Side: FeeSidePurchaseCost, Inclusion: InclusionIncludedInLine,
			AllocationBasis: AllocationQuantity, PolicyBasis: "synthetic"}},
		KindPricingPolicy: {PricingPolicy: &PricingPolicy{Name: "test", CalculationCurrency: "CNY", MinimumMargin: "0.25", QuoteValidDays: 7,
			MaxFXAgeSeconds: 86400, TaxProfile: ConfigRef{Kind: KindTaxProfile, ConfigID: "tax", Revision: 1}}},
		KindBankAccount: {BankAccount: &BankAccount{OwnerKind: OwnerCompany, OwnerID: "company.A", BankName: "synthetic bank",
			AccountNumber: "1234567890", Currency: "CNY", Purpose: AccountReceipt}},
		KindNumberSequence: {NumberSequence: &NumberSequence{DocumentType: DocumentTypeQuote, Prefix: "QT-", Width: 5, Reset: ResetAnnual,
			TimeZone: "Asia/Shanghai"}},
		KindDocumentTemplate: {DocumentTemplate: &DocumentTemplate{Name: "quote", DocumentType: DocumentTypeQuote,
			TemplateText: "报价 {document.number}", FieldNames: []string{"document.number"}}},
		KindQuoteDocumentTemplate: {QuoteDocumentTemplate: &QuoteDocumentTemplate{Name: "quote", Language: LanguageZhCN,
			RendererVersion: QuoteRendererVersion, Title: "报价单", Sections: QuoteSections(), FooterNote: ""}},
		KindCreditPolicy: {CreditPolicy: &CreditPolicy{Name: "credit", Currency: "CNY", DefaultLimit: "0",
			LimitSources:         []string{LimitSourceInternalAssessment, LimitSourceSinosureBuyerLimit},
			ApprovalTiers:        []CreditApprovalTier{{Level: "credit_officer", MaxAmount: "1000"}, {Level: "credit_manager", MaxAmount: "10000.00"}},
			OverdueToleranceDays: 30, ReservationValidityDays: 30, DecisionValidityDays: 7}},
		KindShipmentDocumentTemplate: {ShipmentDocumentTemplate: &ShipmentDocumentTemplate{Name: "commercial invoice",
			DocumentKind: ShipmentDocumentCommercialInvoice, Language: LanguageEn, RendererVersion: ShipmentRendererVersion,
			Title: "COMMERCIAL INVOICE", Sections: []string{"seller", "buyer", "consignee", "identity", "shipment", "lines", "totals", "terms",
				"marks", "clauses", "notes"}, Clauses: []string{"We certify that the goods are of Chinese origin."}}},
		KindExportTaxPolicy: {ExportTaxPolicy: &ExportTaxPolicy{Name: "synthetic export refund", RefundMethod: RefundExemptRefund,
			PolicyBasis: "synthetic policy basis, not a tax determination", ProfessionalReviewEvidenceID: "src.tax.review"}},
		KindOrderDocumentTemplate: {OrderDocumentTemplate: &OrderDocumentTemplate{Name: "sales contract", DocumentKind: OrderDocumentSalesContract,
			Language: LanguageEn, RendererVersion: OrderRendererVersion, Title: "SALES CONTRACT",
			Sections: []string{"seller", "buyer", "identity", "lines", "totals", "terms", "delivery", "payments", "clauses", "signatures", "notes"},
			Clauses:  []string{"Packing: export cartons."}}},
		KindScreeningRegulation: {ScreeningRegulation: &ScreeningRegulation{RescreenIntervalDays: 90,
			Lists: []ScreeningList{{ListCode: "cn.export_control", Jurisdiction: JurisdictionCN},
				{ListCode: "eu.consolidated", Jurisdiction: JurisdictionForeign, LegalConfirmationEvidenceID: "src.legal.1"}}}},
		KindLegalTerms: {LegalTerms: &LegalTerms{Name: "CISG with PRC law", GoverningLaw: GoverningLawCN, CISG: CISGApplies,
			FormationRule: FormationArrival, DisputeResolution: DisputeResolution{Method: DisputeArbitration,
				Institution: "China International Economic and Trade Arbitration Commission", Seat: "Shanghai", Language: "en"}}},
		KindSalesPrice: {SalesPrice: &SalesPrice{SkuID: "ST01.red.S", Currency: "USD", Unit: "PCS", UnitPrice: "8.00", PriceBasisQuantity: "1"}},
		KindContainerSpec: {ContainerSpec: &ContainerSpec{Name: "40HQ planning", ContainerType: Container40HQ, NetVolumeCbm: "68",
			PayloadKg: "26000"}},
		KindGLPostingProfile: {GLPostingProfile: &GLPostingProfile{Name: "Kingdee mapping", TargetSystem: LedgerKingdee, BookCurrency: "CNY",
			TimeZone: "Asia/Shanghai", VoucherWord: "记",
			Accounts: []PostingAccount{{Role: PostingReceivable, Code: "1122", Dimensions: []string{AuxiliaryCustomer, AuxiliaryOrder}},
				{Role: PostingRevenue, Code: "6001.01"}, {Role: PostingChargeExpense, Code: "6601.99", Dimensions: []string{AuxiliaryOrder}}},
			ChargeExpenses: []ChargeExpenseAccount{{FeeCategoryID: "fee.freight", Code: "6601.05", Dimensions: []string{AuxiliarySupplier}}},
			BankAccounts:   []LedgerBankAccount{{BankAccountID: "bank.usd", Code: "1002.02"}}}},
		KindBankStatementLayout: {BankStatementLayout: &BankStatementLayout{Name: "synthetic bank export", Encoding: EncodingGB18030, SkipRows: 3,
			SkipLastRows: 1, Columns: StatementColumns{BookingDate: "交易日期", Debit: "借方发生额", Credit: "贷方发生额", Balance: "余额",
				Reference: "流水号", CounterpartyName: "对方户名", Text: "摘要"}, DateFormat: "YYYYMMDD", ThousandsMark: MarkComma, DecimalMark: MarkPoint,
			Sign: SignByColumn}},
		KindPurchaseOrderDocumentTemplate: {PurchaseOrderDocumentTemplate: &PurchaseOrderDocumentTemplate{Name: "purchase order",
			Language: LanguageZhCN, RendererVersion: PurchaseRendererVersion, Title: "采购订单",
			Sections: []string{"buyer", "supplier", "identity", "lines", "totals", "terms", "delivery", "payments", "clauses", "signatures", "notes"},
			Clauses:  []string{"短溢装不超过 1%。"}, FooterNote: "请在三个工作日内确认。"}},
	}
}

// WBS S3-17 (G0 F-02): legal terms name a jurisdiction whose law governs, whether the CISG applies,
// the formation rule and either arbitration (institution, seat, language) or litigation (court); a
// company profile may name its default legal terms by exact revision; a quote template of
// quote-text/0.2.0, 0.4.0 or 0.6.0 lists the legal_terms section besides the ten.
func TestLegalTermsContract(t *testing.T) {
	court := func(d *ConfigData) {
		d.LegalTerms.DisputeResolution = DisputeResolution{Method: DisputeLitigation, Court: "Shanghai International Commercial Court"}
	}
	for _, c := range []struct {
		kind string
		edit func(*ConfigData)
		want string
	}{
		{KindLegalTerms, func(*ConfigData) {}, "OK"},
		{KindLegalTerms, court, "OK"},
		{KindLegalTerms, func(d *ConfigData) { d.LegalTerms.GoverningLaw = "GB-ENG" }, "OK"},
		{KindLegalTerms, func(d *ConfigData) { d.LegalTerms.GoverningLaw = "US-NY" }, "OK"},
		{KindLegalTerms, func(d *ConfigData) { d.LegalTerms.GoverningLaw = "de" }, "SCHEMA_INVALID /args/data/governing_law"},
		{KindLegalTerms, func(d *ConfigData) { d.LegalTerms.GoverningLaw = "German law" }, "SCHEMA_INVALID /args/data/governing_law"},
		{KindLegalTerms, func(d *ConfigData) { d.LegalTerms.GoverningLaw = "GB-ENGL" }, "SCHEMA_INVALID /args/data/governing_law"},
		{KindLegalTerms, func(d *ConfigData) { d.LegalTerms.CISG = "yes" }, "SCHEMA_INVALID /args/data/cisg"},
		{KindLegalTerms, func(d *ConfigData) { d.LegalTerms.FormationRule = "receipt" }, "SCHEMA_INVALID /args/data/formation_rule"},
		{KindLegalTerms, func(d *ConfigData) { d.LegalTerms.Name = " " }, "SCHEMA_INVALID /args/data/name"},
		{KindLegalTerms, func(d *ConfigData) { d.LegalTerms.DisputeResolution.Method = "mediation" },
			"SCHEMA_INVALID /args/data/dispute_resolution/method"},
		{KindLegalTerms, func(d *ConfigData) { d.LegalTerms.DisputeResolution.Seat = "" }, "SCHEMA_INVALID /args/data/dispute_resolution/seat"},
		{KindLegalTerms, func(d *ConfigData) { d.LegalTerms.DisputeResolution.Language = "English" },
			"SCHEMA_INVALID /args/data/dispute_resolution/language"},
		{KindLegalTerms, func(d *ConfigData) { d.LegalTerms.DisputeResolution.Language = "zh-Hans-CN" }, "OK"},
		{KindLegalTerms, func(d *ConfigData) { d.LegalTerms.DisputeResolution.Court = "a court" },
			"SCHEMA_INVALID /args/data/dispute_resolution/court"},
		{KindLegalTerms, func(d *ConfigData) { court(d); d.LegalTerms.DisputeResolution.Seat = "Hamburg" },
			"SCHEMA_INVALID /args/data/dispute_resolution"},
		{KindLegalTerms, func(d *ConfigData) { court(d); d.LegalTerms.DisputeResolution.Court = "" },
			"SCHEMA_INVALID /args/data/dispute_resolution/court"},
		{KindCompanyProfile, func(d *ConfigData) {
			d.CompanyProfile.DefaultLegalTerms = &ConfigRef{Kind: KindLegalTerms, ConfigID: "legal.default", Revision: 1}
		}, "OK"},
		{KindCompanyProfile, func(d *ConfigData) {
			d.CompanyProfile.DefaultLegalTerms = &ConfigRef{Kind: KindTradeTerms, ConfigID: "legal.default", Revision: 1}
		}, "SCHEMA_INVALID /args/data/default_legal_terms/kind"},
		{KindCompanyProfile, func(d *ConfigData) {
			d.CompanyProfile.DefaultLegalTerms = &ConfigRef{Kind: KindLegalTerms, ConfigID: "legal.default"}
		}, "SCHEMA_INVALID /args/data/default_legal_terms/revision"},
		{KindQuoteDocumentTemplate, func(d *ConfigData) {
			d.QuoteDocumentTemplate.RendererVersion = QuoteRendererVersion020
		}, "SCHEMA_INVALID /args/data/sections"},
		{KindQuoteDocumentTemplate, func(d *ConfigData) {
			d.QuoteDocumentTemplate.RendererVersion = QuoteRendererVersion020
			d.QuoteDocumentTemplate.Sections = append([]string{QuoteSectionLegalTerms}, QuoteSections()...)
		}, "OK"},
		{KindQuoteDocumentTemplate, func(d *ConfigData) {
			d.QuoteDocumentTemplate.Sections = append(QuoteSections(), QuoteSectionLegalTerms)
		}, "SCHEMA_INVALID /args/data/sections"},
		{KindQuoteDocumentTemplate, func(d *ConfigData) { d.QuoteDocumentTemplate.RendererVersion = QuoteRendererVersion030 }, "OK"},
		{KindQuoteDocumentTemplate, func(d *ConfigData) { d.QuoteDocumentTemplate.RendererVersion = QuoteRendererVersion040 },
			"SCHEMA_INVALID /args/data/sections"},
		{KindQuoteDocumentTemplate, func(d *ConfigData) {
			d.QuoteDocumentTemplate.RendererVersion = QuoteRendererVersion040
			d.QuoteDocumentTemplate.Sections = QuoteSectionsFor(QuoteRendererVersion040)
		}, "OK"},
		{KindQuoteDocumentTemplate, func(d *ConfigData) { d.QuoteDocumentTemplate.RendererVersion = QuoteRendererVersion050 }, "OK"},
		{KindQuoteDocumentTemplate, func(d *ConfigData) { d.QuoteDocumentTemplate.RendererVersion = QuoteRendererVersion060 },
			"SCHEMA_INVALID /args/data/sections"},
		{KindQuoteDocumentTemplate, func(d *ConfigData) {
			d.QuoteDocumentTemplate.RendererVersion = QuoteRendererVersion060
			d.QuoteDocumentTemplate.Sections = QuoteSectionsFor(QuoteRendererVersion060)
		}, "OK"},
		{KindQuoteDocumentTemplate, func(d *ConfigData) { d.QuoteDocumentTemplate.RendererVersion = "quote-text/0.7.0" },
			"SCHEMA_INVALID /args/data/renderer_version"},
	} {
		d := valid()[c.kind]
		c.edit(&d)
		if got := code(save(c.kind, d).Validate()); got != c.want {
			t.Errorf("%s: %s, want %s", c.kind, got, c.want)
		}
	}
	if s := QuoteSectionsFor(QuoteRendererVersion020); len(s) != 11 || s[10] != QuoteSectionLegalTerms || len(QuoteSections()) != 10 ||
		QuoteSectionsFor("quote-text/9") != nil || !slices.Equal(QuoteSectionsFor(QuoteRendererVersion), QuoteSections()) ||
		!slices.Equal(QuoteSectionsFor(QuoteRendererVersion030), QuoteSections()) || !slices.Equal(QuoteSectionsFor(QuoteRendererVersion040), s) {
		t.Fatal(s)
	}
	if !KindKnown(KindLegalTerms) || !KindImplemented(KindLegalTerms) || !KindKnown(KindOrderDocumentTemplate) || kinds[18] != KindLegalTerms ||
		kinds[19] != KindOrderDocumentTemplate {
		t.Fatal("legal_terms and order_document_template are the nineteenth and twentieth kinds")
	}
}

func TestEveryImplementedKindHasAContract(t *testing.T) {
	data := valid()
	for _, kind := range kinds {
		d, ok := data[kind]
		if !ok || !KindImplemented(kind) {
			t.Fatalf("%s has no example or is not implemented", kind)
		}
		if got := code(save(kind, d).Validate()); got != "OK" {
			t.Errorf("%s: %s", kind, got)
		}
		// The member of another kind is never accepted.
		for other, od := range data {
			if other != kind {
				if got := code(save(kind, od).Validate()); got != "SCHEMA_INVALID /args/data" {
					t.Fatalf("%s with %s data: %s", kind, other, got)
				}
				break
			}
		}
	}
}

// The closed sets the contract document states for configuration data are the ones POL accepts.
func TestConfigDataStatesItsClosedSets(t *testing.T) {
	var roles, dims, order, shipment []string
	for _, r := range PostingRoles() {
		roles, dims = append(roles, r.Role), append(dims, r.Dimensions...)
	}
	for _, kind := range []string{OrderDocumentSalesContract, OrderDocumentProformaInvoice} {
		order = slices.Concat(order, orderRequired[kind], orderOptional[kind])
	}
	for _, kind := range []string{ShipmentDocumentCommercialInvoice, ShipmentDocumentPackingList} {
		shipment = slices.Concat(shipment, shipmentRequired[kind], shipmentOptional[kind])
	}
	verdicts := []string{ApparelBlock, ApparelRequiresApproval}
	for _, c := range []struct {
		data     any
		member   string
		accepted []string
	}{
		{Unit{}, "Dimension", dimensions},
		{FXRate{}, "Purpose", purposes},
		{TradeTerms{}, "Incoterm", incoterms},
		{Delivery{}, "Kind", []string{DeliveryFixedDate, DeliveryLeadTime}},
		{Delivery{}, "AnchorEvent", anchors},
		{Delivery{}, "DayBasis", dayBases},
		{PaymentTerms{}, "DayBasis", dayBases},
		{PaymentStage{}, "Trigger", triggers},
		{PaymentStage{}, "Instrument", instruments[1:]},
		{TaxProfile{}, "PriceBasis", priceBases},
		{TaxProfile{}, "RecoveryTreatment", recoveries},
		{TaxApplication{}, "Side", taxSides},
		{TaxApplication{}, "SubjectKind", subjects},
		{FeeCategory{}, "Category", feeCategories},
		{FeeCategory{}, "Side", feeSides},
		{FeeCategory{}, "Inclusion", inclusions},
		{FeeCategory{}, "AllocationBasis", allocations},
		{ApparelPolicy{}, "RequiredSampleStage", []string{"proto", "fit", "pp_sample", "shipment", ApparelSampleNone}},
		{ApparelPolicy{}, "SampleMissing", verdicts},
		{ApparelPolicy{}, "Unmeasured", verdicts},
		{BankAccount{}, "OwnerKind", owners},
		{BankAccount{}, "Purpose", accountUses},
		{NumberSequence{}, "Reset", resets},
		{NumberSequence{}, "CheckAlgorithm", checks},
		{DocumentTemplate{}, "FieldNames", templateFields},
		{QuoteDocumentTemplate{}, "Language", languages},
		{QuoteDocumentTemplate{}, "RendererVersion", []string{QuoteRendererVersion, QuoteRendererVersion020, QuoteRendererVersion030,
			QuoteRendererVersion040, QuoteRendererVersion050, QuoteRendererVersion060}},
		{QuoteDocumentTemplate{}, "Sections", QuoteSectionsFor(QuoteRendererVersion020)},
		{OrderDocumentTemplate{}, "DocumentKind", []string{OrderDocumentSalesContract, OrderDocumentProformaInvoice}},
		{OrderDocumentTemplate{}, "Language", languages},
		{OrderDocumentTemplate{}, "RendererVersion", []string{OrderRendererVersion, OrderRendererVersion020, OrderRendererVersion030}},
		{OrderDocumentTemplate{}, "Sections", append(order, DocumentSectionBank)},
		{ShipmentDocumentTemplate{}, "DocumentKind", []string{ShipmentDocumentCommercialInvoice, ShipmentDocumentPackingList}},
		{ShipmentDocumentTemplate{}, "Language", languages},
		{ShipmentDocumentTemplate{}, "RendererVersion", []string{ShipmentRendererVersion, ShipmentRendererVersion020, ShipmentRendererVersion030}},
		{ShipmentDocumentTemplate{}, "Sections", append(shipment, DocumentSectionBank)},
		{CreditPolicy{}, "LimitSources", limitSources},
		{ExportTaxPolicy{}, "RefundMethod", refundMethods},
		{ScreeningList{}, "Jurisdiction", jurisdictions},
		{LegalTerms{}, "CISG", cisgChoices},
		{LegalTerms{}, "FormationRule", formationRules},
		{DisputeResolution{}, "Method", []string{DisputeArbitration, DisputeLitigation}},
		{ContainerSpec{}, "ContainerType", containerTypes},
		{GLPostingProfile{}, "TargetSystem", ledgers},
		{PostingAccount{}, "Role", roles},
		{PostingAccount{}, "Dimensions", dims},
		{ChargeExpenseAccount{}, "Dimensions", dims},
		{BankStatementLayout{}, "Encoding", statementEncodings},
		{BankStatementLayout{}, "DateFormat", statementDateFormats},
		{BankStatementLayout{}, "ThousandsMark", thousandsMarks},
		{BankStatementLayout{}, "DecimalMark", decimalMarks},
		{BankStatementLayout{}, "Sign", statementSigns},
		{PurchaseOrderDocumentTemplate{}, "Language", languages},
		{PurchaseOrderDocumentTemplate{}, "RendererVersion", []string{PurchaseRendererVersion}},
		{PurchaseOrderDocumentTemplate{}, "Sections", slices.Concat(purchaseRequired, purchaseOptional)},
	} {
		f, _ := reflect.TypeOf(c.data).FieldByName(c.member)
		stated := slices.Sorted(strings.SplitSeq(f.Tag.Get("enum"), ","))
		if want := slices.Compact(slices.Sorted(slices.Values(c.accepted))); !slices.Equal(stated, want) {
			t.Errorf("%T.%s states %v, want %v", c.data, c.member, stated, want)
		}
	}
}

func TestSecondBatchContracts(t *testing.T) {
	for _, c := range []struct {
		kind string
		edit func(*ConfigData)
		want string
	}{
		{KindCompanyProfile, func(d *ConfigData) { d.CompanyProfile.Country = "cn" }, "SCHEMA_INVALID /args/data/country"},
		{KindUnitConversion, func(d *ConfigData) { d.UnitConversion.SpecRevision = 0 }, "SCHEMA_INVALID /args/data/spec_revision"},
		{KindUnitConversion, func(d *ConfigData) { d.UnitConversion.Factor = "1e1" }, "SCHEMA_INVALID /args/data/factor"},
		{KindCalendar, func(d *ConfigData) { d.Calendar.WorkingWeekdays = []int{1, 1} }, "SCHEMA_INVALID /args/data/working_weekdays/1"},
		{KindCalendar, func(d *ConfigData) { d.Calendar.WorkingWeekdays = []int{8} }, "SCHEMA_INVALID /args/data/working_weekdays/0"},
		{KindCalendar, func(d *ConfigData) { d.Calendar.Holidays = []string{"2026-02-30"} }, "SCHEMA_INVALID /args/data/holidays/0"},
		{KindCalendar, func(d *ConfigData) { d.Calendar.Holidays = nil }, "OK"},
		{KindCalendar, func(d *ConfigData) { d.Calendar.WorkingDates = []string{"2026-10-10", "2026-09-27"} }, "OK"},
		{KindCalendar, func(d *ConfigData) { d.Calendar.WorkingDates = []string{"2026-10-10", "10.10.2026"} }, "SCHEMA_INVALID /args/data/working_dates/1"},
		{KindCalendar, func(d *ConfigData) { d.Calendar.WorkingDates = []string{"2026-10-10", "2026-10-10"} }, "SCHEMA_INVALID /args/data/working_dates/1"},
		{KindCalendar, func(d *ConfigData) { d.Calendar.WorkingDates = []string{"2026-10-10", "2026-10-01"} }, "SCHEMA_INVALID /args/data/working_dates/1"},
		{KindCalendar, func(d *ConfigData) { d.Calendar.WorkingDates = make([]string, MaxHolidays+1) }, "SCHEMA_INVALID /args/data/working_dates"},
		{KindTradeTerms, func(d *ConfigData) { d.TradeTerms.Incoterm = "FOB2020" }, "SCHEMA_INVALID /args/data/incoterm"},
		{KindTradeTerms, func(d *ConfigData) { d.TradeTerms.Delivery.Calendar = nil }, "SCHEMA_INVALID /args/data/delivery/calendar"},
		{KindTradeTerms, func(d *ConfigData) {
			d.TradeTerms.Delivery.Calendar = &ConfigRef{Kind: KindUnit, ConfigID: "PCS", Revision: 1}
		},
			"SCHEMA_INVALID /args/data/delivery/calendar/kind"},
		{KindTradeTerms, func(d *ConfigData) { d.TradeTerms.Delivery = Delivery{Kind: DeliveryFixedDate, Date: "2026-12-01"} }, "OK"},
		{KindTradeTerms, func(d *ConfigData) {
			d.TradeTerms.Delivery = Delivery{Kind: DeliveryFixedDate, Date: "2026-12-01", Days: 3}
		},
			"SCHEMA_INVALID /args/data/delivery"},
		{KindPaymentTerms, func(d *ConfigData) { d.PaymentTerms.DayBasis = DayBasisWorking }, "SCHEMA_INVALID /args/data/calendar"},
		{KindPaymentTerms, func(d *ConfigData) { d.PaymentTerms.Calendar = calendarRef }, "SCHEMA_INVALID /args/data/day_basis"},
		{KindPaymentTerms, func(d *ConfigData) { d.PaymentTerms.DayBasis, d.PaymentTerms.Calendar = DayBasisWorking, calendarRef }, "OK"},
		{KindTaxProfile, func(d *ConfigData) { d.TaxProfile.RecoveryTreatment = "maybe" }, "SCHEMA_INVALID /args/data/recovery_treatment"},
		{KindTaxApplication, func(d *ConfigData) { d.TaxApplication.TaxProfile.Kind = KindCalendar }, "SCHEMA_INVALID /args/data/tax_profile/kind"},
		{KindTaxApplication, func(d *ConfigData) { d.TaxApplication.PartyID = "customer.1" }, "OK"},
		{KindFeeCategory, func(d *ConfigData) { d.FeeCategory.Inclusion = "both" }, "SCHEMA_INVALID /args/data/inclusion"},
		{KindPricingPolicy, func(d *ConfigData) { d.PricingPolicy.MaxFXAgeSeconds = 0 }, "SCHEMA_INVALID /args/data/max_fx_age_seconds"},
		{KindPricingPolicy, func(d *ConfigData) { d.PricingPolicy.TaxProfile.Revision = 0 }, "SCHEMA_INVALID /args/data/tax_profile/revision"},
		{KindBankAccount, func(d *ConfigData) { d.BankAccount.AccountNumber = "123" }, "SCHEMA_INVALID /args/data/account_number"},
		{KindBankAccount, func(d *ConfigData) { d.BankAccount.AccountNumber = "1234\n5678" }, "SCHEMA_INVALID /args/data/account_number"},
		{KindDocumentTemplate, func(d *ConfigData) { d.DocumentTemplate.FieldNames = []string{"customer.secret"} },
			"SCHEMA_INVALID /args/data/field_names/0"},
		{KindQuoteDocumentTemplate, func(d *ConfigData) { d.QuoteDocumentTemplate.Sections = d.QuoteDocumentTemplate.Sections[1:] },
			"SCHEMA_INVALID /args/data/sections"},
		{KindQuoteDocumentTemplate, func(d *ConfigData) { slices.Reverse(d.QuoteDocumentTemplate.Sections) }, "OK"},
		{KindQuoteDocumentTemplate, func(d *ConfigData) { d.QuoteDocumentTemplate.FooterNote = strings.Repeat("注", 5001) },
			"SCHEMA_INVALID /args/data/footer_note"},
		{KindOrderDocumentTemplate, func(d *ConfigData) { slices.Reverse(d.OrderDocumentTemplate.Sections) }, "OK"},
		{KindOrderDocumentTemplate, func(d *ConfigData) {
			d.OrderDocumentTemplate.Sections = append(d.OrderDocumentTemplate.Sections, "law")
		}, "OK"},
		{KindOrderDocumentTemplate, func(d *ConfigData) { d.OrderDocumentTemplate.DocumentKind = "commercial_invoice" },
			"SCHEMA_INVALID /args/data/document_kind"},
		{KindOrderDocumentTemplate, func(d *ConfigData) { d.OrderDocumentTemplate.RendererVersion = QuoteRendererVersion },
			"SCHEMA_INVALID /args/data/renderer_version"},
		{KindOrderDocumentTemplate, func(d *ConfigData) { d.OrderDocumentTemplate.Sections = d.OrderDocumentTemplate.Sections[1:] },
			"SCHEMA_INVALID /args/data/sections"},
		{KindOrderDocumentTemplate, func(d *ConfigData) { d.OrderDocumentTemplate.Sections[1] = "seller" }, "SCHEMA_INVALID /args/data/sections/1"},
		{KindOrderDocumentTemplate, func(d *ConfigData) { d.OrderDocumentTemplate.Sections[0] = "issuer" }, "SCHEMA_INVALID /args/data/sections/0"},
		{KindOrderDocumentTemplate, func(d *ConfigData) { d.OrderDocumentTemplate.Clauses = nil }, "SCHEMA_INVALID /args/data/clauses"},
		{KindOrderDocumentTemplate, func(d *ConfigData) { d.OrderDocumentTemplate.Clauses = make([]string, MaxClauses+1) },
			"SCHEMA_INVALID /args/data/clauses"},
		{KindOrderDocumentTemplate, func(d *ConfigData) { d.OrderDocumentTemplate.Clauses = []string{" "} }, "SCHEMA_INVALID /args/data/clauses/0"},
		{KindOrderDocumentTemplate, func(d *ConfigData) { d.OrderDocumentTemplate.Clauses = []string{strings.Repeat("条", 2001)} },
			"SCHEMA_INVALID /args/data/clauses/0"},
		{KindOrderDocumentTemplate, func(d *ConfigData) { d.OrderDocumentTemplate.Title = "" }, "SCHEMA_INVALID /args/data/title"},
		{KindOrderDocumentTemplate, func(d *ConfigData) {
			t := d.OrderDocumentTemplate
			t.DocumentKind = OrderDocumentProformaInvoice
			t.Sections = []string{"seller", "buyer", "identity", "lines", "totals", "terms", "delivery", "payments", "notes"}
			t.Clauses = nil
		}, "OK"},
		{KindOrderDocumentTemplate, func(d *ConfigData) {
			t := d.OrderDocumentTemplate
			t.DocumentKind = OrderDocumentProformaInvoice
			t.Sections = []string{"seller", "buyer", "identity", "lines", "totals", "terms", "delivery", "payments", "notes", "signatures"}
			t.Clauses = nil
		}, "SCHEMA_INVALID /args/data/sections/9"},
		{KindOrderDocumentTemplate, func(d *ConfigData) {
			t := d.OrderDocumentTemplate
			t.DocumentKind = OrderDocumentProformaInvoice
			t.Sections = []string{"seller", "buyer", "identity", "lines", "totals", "terms", "delivery", "payments", "notes"}
		}, "SCHEMA_INVALID /args/data/clauses"},
		{KindNumberSequence, func(d *ConfigData) { d.NumberSequence.DocumentType = DocumentTypeProformaInvoice }, "OK"},
		{KindCreditPolicy, func(d *ConfigData) { d.CreditPolicy.LimitSources = []string{"guess"} }, "SCHEMA_INVALID /args/data/limit_sources/0"},
		{KindCreditPolicy, func(d *ConfigData) { d.CreditPolicy.ApprovalTiers = nil }, "SCHEMA_INVALID /args/data/approval_tiers"},
		{KindCreditPolicy, func(d *ConfigData) { d.CreditPolicy.DefaultLimit = "-1" }, "SCHEMA_INVALID /args/data/default_limit"},
	} {
		d := valid()[c.kind]
		c.edit(&d)
		if got := code(save(c.kind, d).Validate()); got != c.want {
			t.Errorf("%s: %s, want %s", c.kind, got, c.want)
		}
	}
	required, optional := OrderDocumentSections(OrderDocumentProformaInvoice)
	if !slices.Equal(TemplateFields(), templateFields) || len(QuoteSections()) != 10 || len(required) != 9 ||
		!slices.Equal(optional, []string{"clauses", "law"}) {
		t.Fatal("fixed lists")
	}
}

func TestLookupContracts(t *testing.T) {
	at := time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)
	tax := ConfigRef{Kind: KindTaxProfile, ConfigID: "tax", Revision: 1}
	if got := code(TaxQuery{Profile: tax, Currency: "CNY", At: at}.Validate()); got != "OK" {
		t.Fatal(got)
	}
	if got := code(TaxQuery{Profile: ConfigRef{Kind: KindCurrency, ConfigID: "CNY", Revision: 1}, Currency: "CNY", At: at}.Validate()); got != "SCHEMA_INVALID /profile/kind" {
		t.Fatal(got)
	}
	conversion := ConfigRef{Kind: KindUnitConversion, ConfigID: "dozen.pcs", Revision: 1}
	if got := code(UnitQuery{Conversion: conversion, SkuID: "sku", SpecRevision: 0, At: at}.Validate()); got != "SCHEMA_INVALID /spec_revision" {
		t.Fatal(got)
	}
	policy := ConfigRef{Kind: KindTaxProfile, ConfigID: "tax", Revision: 1}
	q := FXQuery{FromCurrency: "USD", ToCurrency: "CNY", Purpose: PurposeCostEstimate, At: at, Policy: &policy}
	if got := code(q.Validate()); got != "SCHEMA_INVALID /policy/kind" {
		t.Fatal(got)
	}
}

// Python test_foundation.py test_tax_split_is_exact_and_unknown_recovery_blocks (split half):
// 113 inclusive of 13 % is 100.00 + 13.00.
func TestTaxSplitIsExact(t *testing.T) {
	cny := kernel.MustCurrency("CNY", 2)
	inclusive := TaxRate{Currency: cny, Rate: kernel.MustDecimal("0.13"), PriceBasis: PriceBasisInclusive}
	s, err := inclusive.Split(kernel.MustDecimal("113"))
	if err != nil || s.Net.Amount() != "100.00" || s.Tax.Amount() != "13.00" || s.Gross.Amount() != "113.00" {
		t.Fatalf("%+v %v", s, err)
	}
	exclusive := inclusive
	exclusive.PriceBasis = PriceBasisExclusive
	if s, _ = exclusive.Split(kernel.MustDecimal("100")); s.Gross.Amount() != "113.00" {
		t.Fatal(s.Gross)
	}
	none := TaxRate{Currency: cny, Rate: kernel.DecimalFromInt(0), PriceBasis: PriceBasisNotApplicable}
	if s, _ = none.Split(kernel.MustDecimal("10.005")); s.Net.Amount() != "10.01" || !s.Tax.IsZero() {
		t.Fatal(s)
	}
	if _, err = inclusive.Split(kernel.MustDecimal("-1")); code(err) != "INVALID_KNOWN_VALUE /amount" {
		t.Fatal(code(err))
	}
}

// Python test_foundation.py test_unit_conversion_is_sku_scoped_and_exact (conversion half): 2 DOZEN
// are 24 PCS; 0.1 DOZEN would be 1.2 PCS, which a unit of precision 0 cannot hold.
func TestQuantityConversionIsExact(t *testing.T) {
	c := QuantityConversion{From: "DOZEN", To: "PCS", Factor: kernel.DecimalFromInt(12), ToPrecision: 0}
	two, _ := kernel.ParseQuantity("2", "DOZEN")
	got, err := c.Convert(two)
	if err != nil || got.String() != "24 PCS" {
		t.Fatal(got, err)
	}
	tenth, _ := kernel.ParseQuantity("0.1", "DOZEN")
	if _, err = c.Convert(tenth); code(err) != "INVALID_KNOWN_VALUE /quantity" {
		t.Fatal(code(err))
	}
	pcs, _ := kernel.ParseQuantity("2", "PCS")
	if _, err = c.Convert(pcs); code(err) != "UNIT_SCOPE_MISMATCH /unit" {
		t.Fatal(code(err))
	}
	zero, _ := kernel.ParseQuantity("0", "DOZEN")
	if _, err = c.Convert(zero); code(err) != "INVALID_KNOWN_VALUE /quantity" {
		t.Fatal(code(err))
	}
}

func TestConfigGuardVerdict(t *testing.T) {
	ref := ConfigRef{Kind: KindFXRate, ConfigID: "usd.cny", Revision: 1}
	args := ConfigGuardArgs(ref, time.Date(2026, 10, 22, 9, 0, 0, 1500, time.FixedZone("CST", 8*3600)))
	if len(args) != 4 || args[0] != KindFXRate || args[2] != int64(1) || !args[3].(time.Time).Equal(time.Date(2026, 10, 22, 1, 0, 0, 1000, time.UTC)) {
		t.Fatalf("args %v", args)
	}
	row := func(values ...any) func(dest ...any) error {
		return func(dest ...any) error {
			*dest[0].(*bool) = values[0].(bool)
			for i := 1; i < 4; i++ {
				if s, ok := values[i].(string); ok {
					*dest[i].(**string) = &s
				}
			}
			return nil
		}
	}
	for _, c := range []struct {
		scan func(dest ...any) error
		want string
	}{
		{row(true, "active", nil, "hash"), "OK"},
		{row(true, "retired", CodeConfigNotActive, "hash"), "CONFIG_NOT_ACTIVE /args/rate"},
		{row(true, "active", CodeConfigExpired, "hash"), "CONFIG_EXPIRED /args/rate"},
		{row(false, nil, kernel.CodeReferenceInvalid, nil), "REFERENCE_INVALID /args/rate"},
	} {
		v, err := ScanConfigGuard(ref, c.scan)
		if err != nil {
			t.Fatal(err)
		}
		if got := code(v.Check("/args/rate")); got != c.want || v.InForce() != (c.want == "OK") || v.Ref != ref {
			t.Errorf("%+v: %s, want %s", v, got, c.want)
		}
	}
	broken := errors.New("connection lost")
	if _, err := ScanConfigGuard(ref, func(...any) error { return broken }); !errors.Is(err, broken) {
		t.Fatal(err)
	}
}
