package api

import (
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

type contractCase struct {
	cmd  interface{ Validate() error }
	path string // "" for a command the contract takes
}

// change returns c as change leaves it.
func change[C any](c C, change func(*C)) C {
	change(&c)
	return c
}

// judgeContract requires of each command the refusal SCHEMA_INVALID at its path, or none.
func judgeContract(t *testing.T, cases map[string]contractCase) {
	t.Helper()
	for name, c := range cases {
		err := c.cmd.Validate()
		r, refused := kernel.AsRejection(err)
		switch {
		case c.path == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case c.path != "" && (!refused || r.Code != kernel.CodeSchemaInvalid || r.Fields[0].Path != c.path):
			t.Errorf("%s: %v, want SCHEMA_INVALID at %s", name, err, c.path)
		}
	}
}

func creditTerms() LetterTerms {
	return LetterTerms{Number: "LC-2026-7788", Form: "irrevocable", IssuingBank: Bank{Name: "Synthetic Issuing Bank AG", BIC: "SYNTDEFFXXX"},
		AdvisingBank: Bank{Name: "合成通知行", BIC: "SYNTCNBJ"}, ApplicantID: "customer.1", Currency: "USD", AmountMinor: "70000", TolerancePlusPercent: 10,
		AvailableBy: "acceptance", TenorDays: 60, TenorFrom: "sight", IssuedOn: "2026-12-01", LatestShipmentOn: "2027-02-10", ExpiresOn: "2027-03-10",
		ExpiryPlace: "NINGBO, CHINA", PresentationDays: 15, PartialShipments: "prohibited", Transhipment: "allowed", PortOfLoading: "ANY CHINESE PORT",
		PortOfDischarge: "DEHAM", Incoterm: "CFR", GoodsDescription: "100 PCS COTTON KNITTED T-SHIRTS\nAS PER SALES CONTRACT SC-1",
		Documents:            []LetterDocument{{Kind: "commercial_invoice", Originals: 3}, {Kind: "inspection_certificate", Copies: 2, Wording: "ISSUED BY THE APPLICANT"}},
		AdditionalConditions: []string{"ALL DOCUMENTS IN ENGLISH"}, Orders: []LetterOrder{{OrderID: "order.1", AmountMinor: "40000"}, {OrderID: "order.2", AmountMinor: "30000"}}}
}

// The closed contract of the commands on a letter of credit: each member is refused at its own path.
func TestLetterOfCreditContract(t *testing.T) {
	terms := func(at func(*LetterTerms)) RecordLetterOfCredit {
		c := RecordLetterOfCredit{IdempotencyKey: "k", LetterOfCreditID: "lc.1", ReceivedOn: "2026-12-02", Terms: creditTerms(), EvidenceIDs: []string{"mt700"}}
		at(&c.Terms)
		return c
	}
	record := terms(func(*LetterTerms) {})
	review := ReviewLetterOfCredit{IdempotencyKey: "k", LetterOfCreditID: "lc.1", ExpectedVersion: 1,
		Findings: []LetterFindingInput{{OrderID: "order.1", Severity: SeverityMustAmend, Text: "货描有误"}, {Severity: SeverityNote, Text: "费用条款"}},
		Cleared:  []LetterFindingReason{{Finding: 3, Reason: "已核对"}}}
	request := RequestLetterAmendment{IdempotencyKey: "k", LetterOfCreditID: "lc.1", ExpectedVersion: 2, Findings: []int{1, 2}, Text: "PLEASE AMEND"}
	amend := RecordLetterAmendment{IdempotencyKey: "k", LetterOfCreditID: "lc.1", ExpectedVersion: 3, AmendmentNo: 1, ReceivedOn: "2026-12-05",
		Terms: creditTerms(), EvidenceIDs: []string{"mt707"}}
	accept := AcceptLetterOfCredit{IdempotencyKey: "k", LetterOfCreditID: "lc.1", ExpectedVersion: 4, Waivers: []LetterFindingReason{{Finding: 1, Reason: "客户确认"}}}
	reject := RejectLetterAmendment{IdempotencyKey: "k", LetterOfCreditID: "lc.1", ExpectedVersion: 5, Reason: "效期过短"}
	closing := CloseLetterOfCredit{IdempotencyKey: "k", LetterOfCreditID: "lc.1", ExpectedVersion: 5, Outcome: "used_up", Reason: "全额支用"}
	const at = "/args/terms"
	judgeContract(t, map[string]contractCase{
		"record":             {record, ""},
		"record key":         {change(record, func(c *RecordLetterOfCredit) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"record ID":          {change(record, func(c *RecordLetterOfCredit) { c.LetterOfCreditID = "l c" }), "/args/letter_of_credit_id"},
		"record version":     {change(record, func(c *RecordLetterOfCredit) { c.ExpectedVersion = -1 }), "/args/expected_version"},
		"record received on": {change(record, func(c *RecordLetterOfCredit) { c.ReceivedOn = "2026-02-30" }), "/args/received_on"},
		"record no evidence": {change(record, func(c *RecordLetterOfCredit) { c.EvidenceIDs = nil }), "/args/evidence_ids"},
		"silent terms": {terms(func(c *LetterTerms) {
			c.PresentationDays, c.LatestShipmentOn, c.Incoterm, c.PortOfLoading = 0, "", "", ""
		}), ""},
		"at sight":                {terms(func(c *LetterTerms) { c.AvailableBy, c.TenorDays, c.TenorFrom = "sight_payment", 0, "" }), ""},
		"number":                  {terms(func(c *LetterTerms) { c.Number = strings.Repeat("9", 36) }), at + "/number"},
		"number of two lines":     {terms(func(c *LetterTerms) { c.Number = "LC\n1" }), at + "/number"},
		"revocable":               {terms(func(c *LetterTerms) { c.Form = "revocable" }), at + "/form"},
		"issuing bank's name":     {terms(func(c *LetterTerms) { c.IssuingBank.Name = " " }), at + "/issuing_bank/name"},
		"issuing bank's BIC":      {terms(func(c *LetterTerms) { c.IssuingBank.BIC = "SYNTDEFFX" }), at + "/issuing_bank/bic"},
		"advising bank's BIC":     {terms(func(c *LetterTerms) { c.AdvisingBank.BIC = "" }), at + "/advising_bank/bic"},
		"applicant":               {terms(func(c *LetterTerms) { c.ApplicantID = "" }), at + "/applicant_id"},
		"currency":                {terms(func(c *LetterTerms) { c.Currency = "usd" }), at + "/currency"},
		"amount of nothing":       {terms(func(c *LetterTerms) { c.AmountMinor = "0" }), at + "/amount_minor"},
		"amount with cents":       {terms(func(c *LetterTerms) { c.AmountMinor = "700.00" }), at + "/amount_minor"},
		"amount beyond 15 digits": {terms(func(c *LetterTerms) { c.AmountMinor = "1000000000000000" }), at + "/amount_minor"},
		"plus tolerance":          {terms(func(c *LetterTerms) { c.TolerancePlusPercent = 11 }), at + "/tolerance_plus_percent"},
		"minus tolerance":         {terms(func(c *LetterTerms) { c.ToleranceMinusPercent = -1 }), at + "/tolerance_minus_percent"},
		"available by":            {terms(func(c *LetterTerms) { c.AvailableBy = "transfer" }), at + "/available_by"},
		"tenor without its start": {terms(func(c *LetterTerms) { c.TenorFrom = "" }), at + "/tenor_days"},
		"a tenor's start alone":   {terms(func(c *LetterTerms) { c.TenorDays = 0 }), at + "/tenor_from"},
		"issued on":               {terms(func(c *LetterTerms) { c.IssuedOn = "" }), at + "/issued_on"},
		"latest shipment on":      {terms(func(c *LetterTerms) { c.LatestShipmentOn = "10.02.2027" }), at + "/latest_shipment_on"},
		"expires on":              {terms(func(c *LetterTerms) { c.ExpiresOn = "" }), at + "/expires_on"},
		"expiry place":            {terms(func(c *LetterTerms) { c.ExpiryPlace = "" }), at + "/expiry_place"},
		"presentation days":       {terms(func(c *LetterTerms) { c.PresentationDays = 366 }), at + "/presentation_days"},
		"partial shipments":       {terms(func(c *LetterTerms) { c.PartialShipments = "" }), at + "/partial_shipments"},
		"transhipment":            {terms(func(c *LetterTerms) { c.Transhipment = "yes" }), at + "/transhipment"},
		"port of loading":         {terms(func(c *LetterTerms) { c.PortOfLoading = " " }), at + "/port_of_loading"},
		"port of discharge":       {terms(func(c *LetterTerms) { c.PortOfDischarge = strings.Repeat("P", 141) }), at + "/port_of_discharge"},
		"Incoterm":                {terms(func(c *LetterTerms) { c.Incoterm = "C&F" }), at + "/incoterm"},
		"goods":                   {terms(func(c *LetterTerms) { c.GoodsDescription = "" }), at + "/goods_description"},
		"no documents":            {terms(func(c *LetterTerms) { c.Documents = nil }), at + "/documents"},
		"a document twice":        {terms(func(c *LetterTerms) { c.Documents[1].Kind = "commercial_invoice" }), at + "/documents/1/kind"},
		"a document's kind":       {terms(func(c *LetterTerms) { c.Documents[1].Kind = "Certificate" }), at + "/documents/1/kind"},
		"no copy of a document":   {terms(func(c *LetterTerms) { c.Documents[0].Originals = 0 }), at + "/documents/0/originals"},
		"copies":                  {terms(func(c *LetterTerms) { c.Documents[1].Copies = 100 }), at + "/documents/1/copies"},
		"wording":                 {terms(func(c *LetterTerms) { c.Documents[1].Wording = strings.Repeat("W", 1001) }), at + "/documents/1/wording"},
		"a condition":             {terms(func(c *LetterTerms) { c.AdditionalConditions = []string{"A", ""} }), at + "/additional_conditions/1"},
		"no order":                {terms(func(c *LetterTerms) { c.Orders = nil }), at + "/orders"},
		"21 orders":               {terms(func(c *LetterTerms) { c.Orders = make([]LetterOrder, MaxLetterOrders+1) }), at + "/orders"},
		"an order twice":          {terms(func(c *LetterTerms) { c.Orders[1].OrderID = "order.1" }), at + "/orders/1/order_id"},
		"an order for nothing":    {terms(func(c *LetterTerms) { c.Orders[1].AmountMinor = "" }), at + "/orders/1/amount_minor"},
		"review":                  {review, ""},
		"review before a record":  {change(review, func(c *ReviewLetterOfCredit) { c.ExpectedVersion = 0 }), "/args/expected_version"},
		"a finding's order": {change(review, func(c *ReviewLetterOfCredit) {
			c.Findings = []LetterFindingInput{{OrderID: "a b", Severity: "note", Text: "x"}}
		}), "/args/findings/0/order_id"},
		"a finding's severity":       {change(review, func(c *ReviewLetterOfCredit) { c.Findings = []LetterFindingInput{{Severity: "minor", Text: "x"}} }), "/args/findings/0/severity"},
		"a finding's text":           {change(review, func(c *ReviewLetterOfCredit) { c.Findings = []LetterFindingInput{{Severity: "note"}} }), "/args/findings/0/text"},
		"cleared without a reason":   {change(review, func(c *ReviewLetterOfCredit) { c.Cleared = []LetterFindingReason{{Finding: 3}} }), "/args/cleared/0/reason"},
		"request":                    {request, ""},
		"request for no finding":     {change(request, func(c *RequestLetterAmendment) { c.Findings = nil }), "/args/findings"},
		"request a finding twice":    {change(request, func(c *RequestLetterAmendment) { c.Findings = []int{1, 1} }), "/args/findings/1"},
		"request without its text":   {change(request, func(c *RequestLetterAmendment) { c.Text = "" }), "/args/text"},
		"amendment":                  {amend, ""},
		"amendment 0":                {change(amend, func(c *RecordLetterAmendment) { c.AmendmentNo = 0 }), "/args/amendment_no"},
		"amendment's terms":          {change(amend, func(c *RecordLetterAmendment) { c.Terms.Form = "" }), at + "/form"},
		"amendment without evidence": {change(amend, func(c *RecordLetterAmendment) { c.EvidenceIDs = nil }), "/args/evidence_ids"},
		"accept":                     {accept, ""},
		"accept without a waiver":    {change(accept, func(c *AcceptLetterOfCredit) { c.Waivers = nil }), ""},
		"waive a finding twice":      {change(accept, func(c *AcceptLetterOfCredit) { c.Waivers = append(slices.Clone(c.Waivers), c.Waivers...) }), "/args/waivers/1/finding"},
		"reject":                     {reject, ""},
		"reject without a reason":    {change(reject, func(c *RejectLetterAmendment) { c.Reason = "" }), "/args/reason"},
		"close":                      {closing, ""},
		"close with an outcome":      {change(closing, func(c *CloseLetterOfCredit) { c.Outcome = "paid" }), "/args/outcome"},
		"close without a reason":     {change(closing, func(c *CloseLetterOfCredit) { c.Reason = "" }), "/args/reason"},
		"list": {LetterListQuery{Status: LetterAccepted, CustomerID: "customer.1", OrderID: "order.1", ExpiresBefore: "2027-01-01",
			LatestShipmentBefore: "2027-01-01", Search: "7788", Limit: 20}, ""},
		"list by status":            {LetterListQuery{Status: "open"}, "/status"},
		"list by an expiry":         {LetterListQuery{ExpiresBefore: "2027-01"}, "/expires_before"},
		"list by a latest shipment": {LetterListQuery{LatestShipmentBefore: "soon"}, "/latest_shipment_before"},
	})
}

// The closed contract of the commands on a presentation: each member is refused at its own path.
func TestPresentationContract(t *testing.T) {
	bank := Bank{Name: "Synthetic Remitting Bank", BIC: "SYNTCNBJ"}
	prepare := PreparePresentation{IdempotencyKey: "k", PresentationID: "pres.1", Under: PresentedUnder{LetterOfCreditID: "lc.1"}, ShipmentID: "shipment.1",
		Documents:   []PresentedDocument{{Kind: "commercial_invoice", DocumentVersion: 1, Originals: 3}, {Kind: "inspection_certificate", SourceID: "evd.1", Copies: 1}},
		AmountMinor: "70000", Discrepancies: []string{"提单未注明 FREIGHT PREPAID"}}
	collected := change(prepare, func(c *PreparePresentation) {
		c.Under = PresentedUnder{Collection: &Collection{Instrument: InstrumentDocumentsAgainstPayment, RemittingBank: bank, CollectingBank: bank}}
	})
	collection := func(at func(*Collection)) PreparePresentation {
		c := *collected.Under.Collection
		at(&c)
		return change(prepare, func(p *PreparePresentation) { p.Under = PresentedUnder{Collection: &c} })
	}
	document := func(i int, at func(*PresentedDocument)) PreparePresentation {
		return change(prepare, func(c *PreparePresentation) { c.Documents = slices.Clone(c.Documents); at(&c.Documents[i]) })
	}
	present := Present{IdempotencyKey: "k", PresentationID: "pres.1", ExpectedVersion: 1, PresentedOn: "2026-12-22", BankReference: "NEGO-1", EvidenceIDs: []string{"schedule"}}
	response := RecordResponse{IdempotencyKey: "k", PresentationID: "pres.1", ExpectedVersion: 2, ReceivedOn: "2026-12-28", Outcome: ResponseDiscrepant,
		Discrepancies: []string{"LATE SHIPMENT"}, EvidenceIDs: []string{"mt734"}}
	waived := ResolveDiscrepancy{IdempotencyKey: "k", PresentationID: "pres.1", ExpectedVersion: 3, Discrepancy: 1, Resolution: ResolutionAcceptedByApplicant,
		Reason: "申请人接受", EvidenceIDs: []string{"waiver"}}
	corrected := change(waived, func(c *ResolveDiscrepancy) {
		c.Resolution, c.EvidenceIDs, c.CorrectedOn = ResolutionCorrected, nil, "2026-12-29"
		c.Document = &PresentedDocument{Kind: "commercial_invoice", DocumentVersion: 2, Originals: 3}
	})
	honoured := RecordUndertaking{IdempotencyKey: "k", PresentationID: "pres.1", ExpectedVersion: 4, Outcome: PresentationHonoured, AnsweredOn: "2027-01-04",
		EvidenceIDs: []string{"mt754"}}
	accepted := change(honoured, func(c *RecordUndertaking) { c.Outcome, c.MaturesOn = PresentationAccepted, "2027-03-05" })
	refused := change(honoured, func(c *RecordUndertaking) { c.Outcome, c.Reason = PresentationRefused, "单据不符" })
	cancel := CancelPresentation{IdempotencyKey: "k", PresentationID: "pres.1", ExpectedVersion: 1, Reason: "金额有误，重新制单"}
	const under = "/args/under"
	judgeContract(t, map[string]contractCase{
		"prepare":                    {prepare, ""},
		"prepare key":                {change(prepare, func(c *PreparePresentation) { c.IdempotencyKey = "" }), "/idempotency_key"},
		"prepare ID":                 {change(prepare, func(c *PreparePresentation) { c.PresentationID = "" }), "/args/presentation_id"},
		"under nothing":              {change(prepare, func(c *PreparePresentation) { c.Under = PresentedUnder{} }), under + "/letter_of_credit_id"},
		"under both":                 {change(collected, func(c *PreparePresentation) { c.Under.LetterOfCreditID = "lc.1" }), under + "/letter_of_credit_id"},
		"a collection":               {collected, ""},
		"by letter of credit":        {collection(func(c *Collection) { c.Instrument = InstrumentLetterOfCredit }), under + "/collection/instrument"},
		"D/A without a tenor":        {collection(func(c *Collection) { c.Instrument = InstrumentDocumentsAgainstAcceptance }), under + "/collection/tenor_days"},
		"remitting bank":             {collection(func(c *Collection) { c.RemittingBank.BIC = "SYNT" }), under + "/collection/remitting_bank/bic"},
		"collecting bank":            {collection(func(c *Collection) { c.CollectingBank.Name = "" }), under + "/collection/collecting_bank/name"},
		"a collection's tenor":       {collection(func(c *Collection) { c.TenorDays, c.TenorFrom = 30, "maturity" }), under + "/collection/tenor_from"},
		"shipment":                   {change(prepare, func(c *PreparePresentation) { c.ShipmentID = "" }), "/args/shipment_id"},
		"no documents":               {change(prepare, func(c *PreparePresentation) { c.Documents = nil }), "/args/documents"},
		"amount":                     {change(prepare, func(c *PreparePresentation) { c.AmountMinor = "-1" }), "/args/amount_minor"},
		"no version":                 {document(0, func(d *PresentedDocument) { d.DocumentVersion = 0 }), "/args/documents/0/document_version"},
		"a source for a version":     {document(0, func(d *PresentedDocument) { d.SourceID = "evd.1" }), "/args/documents/0/source_id"},
		"a version for a source":     {document(1, func(d *PresentedDocument) { d.DocumentVersion = 1 }), "/args/documents/1/document_version"},
		"no source":                  {document(1, func(d *PresentedDocument) { d.SourceID = "" }), "/args/documents/1/source_id"},
		"no copy presented":          {document(1, func(d *PresentedDocument) { d.Copies = 0 }), "/args/documents/1/originals"},
		"a kind twice":               {document(1, func(d *PresentedDocument) { *d = prepare.Documents[0] }), "/args/documents/1/kind"},
		"a discrepancy of no text":   {change(prepare, func(c *PreparePresentation) { c.Discrepancies = []string{" "} }), "/args/discrepancies/0"},
		"present":                    {present, ""},
		"present version":            {change(present, func(c *Present) { c.ExpectedVersion = 0 }), "/args/expected_version"},
		"presented on":               {change(present, func(c *Present) { c.PresentedOn = "" }), "/args/presented_on"},
		"bank reference":             {change(present, func(c *Present) { c.BankReference = "" }), "/args/bank_reference"},
		"present without evidence":   {change(present, func(c *Present) { c.EvidenceIDs = nil }), "/args/evidence_ids"},
		"response":                   {response, ""},
		"response outcome":           {change(response, func(c *RecordResponse) { c.Outcome = "paid" }), "/args/outcome"},
		"response received on":       {change(response, func(c *RecordResponse) { c.ReceivedOn = "28.12.2026" }), "/args/received_on"},
		"discrepant without any":     {change(response, func(c *RecordResponse) { c.Discrepancies = nil }), "/args/discrepancies"},
		"complying with one":         {change(response, func(c *RecordResponse) { c.Outcome = ResponseComplying }), "/args/discrepancies"},
		"waived":                     {waived, ""},
		"waived without evidence":    {change(waived, func(c *ResolveDiscrepancy) { c.EvidenceIDs = nil }), "/args/evidence_ids"},
		"waived with a document":     {change(waived, func(c *ResolveDiscrepancy) { c.Document = corrected.Document }), "/args/document"},
		"waived on a day":            {change(waived, func(c *ResolveDiscrepancy) { c.CorrectedOn = "2026-12-29" }), "/args/corrected_on"},
		"discrepancy 0":              {change(waived, func(c *ResolveDiscrepancy) { c.Discrepancy = 0 }), "/args/discrepancy"},
		"resolution":                 {change(waived, func(c *ResolveDiscrepancy) { c.Resolution = "ignored" }), "/args/resolution"},
		"resolved without a reason":  {change(waived, func(c *ResolveDiscrepancy) { c.Reason = "" }), "/args/reason"},
		"corrected":                  {corrected, ""},
		"corrected without a day":    {change(corrected, func(c *ResolveDiscrepancy) { c.CorrectedOn = "" }), "/args/corrected_on"},
		"corrected without document": {change(corrected, func(c *ResolveDiscrepancy) { c.Document = nil }), "/args/document"},
		"not one, without evidence":  {change(waived, func(c *ResolveDiscrepancy) { c.Resolution, c.EvidenceIDs = ResolutionNotADiscrepancy, nil }), ""},
		"honoured":                   {honoured, ""},
		"honoured with a maturity":   {change(honoured, func(c *RecordUndertaking) { c.MaturesOn = "2027-03-05" }), "/args/matures_on"},
		"honoured with a reason":     {change(honoured, func(c *RecordUndertaking) { c.Reason = "x" }), "/args/reason"},
		"undertaking outcome":        {change(honoured, func(c *RecordUndertaking) { c.Outcome = PresentationCancelled }), "/args/outcome"},
		"answered on":                {change(honoured, func(c *RecordUndertaking) { c.AnsweredOn = "" }), "/args/answered_on"},
		"answered without evidence":  {change(honoured, func(c *RecordUndertaking) { c.EvidenceIDs = nil }), "/args/evidence_ids"},
		"accepted":                   {accepted, ""},
		"accepted without maturity":  {change(accepted, func(c *RecordUndertaking) { c.MaturesOn = "" }), "/args/matures_on"},
		"refused":                    {refused, ""},
		"refused without a reason":   {change(refused, func(c *RecordUndertaking) { c.Reason = "" }), "/args/reason"},
		"cancel":                     {cancel, ""},
		"cancel without a reason":    {change(cancel, func(c *CancelPresentation) { c.Reason = "" }), "/args/reason"},
		"list": {PresentationListQuery{Status: PresentationPrepared, OrderID: "order.1", ShipmentID: "shipment.1", LetterOfCreditID: "lc.1",
			LastDayBefore: "2027-01-12", Discrepancy: DiscrepancyFilterOpen, Search: "NEGO"}, ""},
		"list by status":        {PresentationListQuery{Status: "open"}, "/status"},
		"list by a last day":    {PresentationListQuery{LastDayBefore: "tomorrow"}, "/last_day_before"},
		"list by a discrepancy": {PresentationListQuery{Discrepancy: "closed"}, "/discrepancy"},
	})
}
