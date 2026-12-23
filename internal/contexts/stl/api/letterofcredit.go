package api

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Letters of credit (信用证) from the exporter's side (WBS S8-01; tactical model STL-AGG-LetterOfCredit,
// SM-STL-LETTER-OF-CREDIT, STL-INV-019, STL-INV-020; Context Map R30, R32, R43, R45, R75; humanOnlyCommands; role
// templates documentation and credit_manager). The customer has its bank issue the letter of credit and our bank advises it;
// we compare it with the orders it is to pay for (审证), ask for amendments (改证), accept it, and present documents under it
// (presentation.go). NOT VERIFIED: no bank, no SWIFT message and no expert on UCP 600 has checked these rules.
//
//	letter_of_credit.record             human only (documentation): the letter of credit as our bank advised it, new with
//	                                    ExpectedVersion 0, or recorded again at its version until it is accepted. A bank's
//	                                    letter of credit stands once (BUSINESS_KEY_CONFLICT: the number of the issuing bank).
//	letter_of_credit.review             human only (documentation, credit manager): compares the terms that wait for our
//	                                    acceptance — or, when none do, the accepted ones — with each covered order as TRD
//	                                    states it now, with its payment stages by letter of credit and with its shipments. Each
//	                                    difference is a finding with a code, what the letter of credit states and what the
//	                                    order needs; severity must_amend keeps the terms from being accepted, note does not. A
//	                                    finding the comparison no longer makes is cleared. Findings adds those of a person
//	                                    (code other), Cleared clears those a person made, each with a reason.
//	letter_of_credit.request_amendment  human only (documentation): the open findings an amendment is to settle and the text
//	                                    sent to the customer.
//	letter_of_credit.record_amendment   human only (documentation): the whole terms as amendment AmendmentNo leaves them; the
//	                                    number, the issuing bank and the currency stay. They count once we accept them, whole
//	                                    or not at all (UCP 600 article 10 c); until then the terms before them stay in force.
//	letter_of_credit.accept             human only (credit manager), never who recorded the terms (INDEPENDENT_REVIEW_REQUIRED):
//	                                    the terms that wait become the ones we ship and present under. They have been
//	                                    reviewed, and the comparison is made again: what it finds that the review did not is
//	                                    REFERENCE_STALE (review again). Every open must_amend finding is waived with a reason
//	                                    or refuses the acceptance (LETTER_OF_CREDIT_FINDINGS_OPEN); another currency than the
//	                                    order's is never waived. A waiver holds for the terms accepted with it, not for an
//	                                    amendment of them. A presentation that is prepared and not presented was judged by the
//	                                    terms before: present it or cancel it first (INVALID_STATE).
//	letter_of_credit.reject_amendment   human only (credit manager): the amendment that waits is refused, the terms before it
//	                                    count.
//	letter_of_credit.close              human only (credit manager): used_up (something was drawn), expired (its expiry has
//	                                    passed) or cancelled (by agreement, on evidence), with what was not drawn. A
//	                                    presentation under it that the bank has not answered for good keeps it open
//	                                    (INVALID_STATE).
//
// The comparison's codes, must_amend unless said otherwise: order_ended; applicant (not the order's customer); currency;
// no_stage (no payment stage of the order is paid by letter of credit); amount_short (what the order's letters of credit give
// does not reach what its stages need; a note when the plus tolerance reaches it, which nobody owes us); amount_over (note);
// latest_shipment and expiry (the goods are promised later, or the expiry is before the latest shipment date);
// presentation_days (the days from the last shipment day to the expiry: must_amend when there is none, a note when they are
// fewer than the period); delivery_date (note: the order promises no day the goods are handed over); incoterm;
// port_of_loading under FCA, FAS or FOB and port_of_discharge under CPT, CIP, CFR, CIF, DAP, DPU or DDP (against the order's
// named place; a note when they are not both UN/LOCODEs); insurance_document (an insurance policy is required and the customer
// insures); partial_shipments (prohibited, and the order has several shipments or the letter of credit several orders). The
// goods description, the wording of documents and conditions and transhipment are for a person.
//
// The states are received, accepted and closed. Dates are calendar dates YYYY-MM-DD. There is no calendar of bank holidays:
// UCP 600 article 29 — a last day on which the bank is closed moves to the next banking day — is not applied, and the reads
// of one letter of credit and of one presentation under it say so (Notices: bank_holidays_not_applied).
//
// A letter of credit is seen by who recorded it and their team, and by whoever sees the account of every order any of its
// revisions covers.
// Reads (stl.read): letter_of_credit.list and letter_of_credit.get.
//
// Request members: letter_of_credit.record {letter_of_credit_id, expected_version, received_on, terms, evidence_ids}; terms
// {number, form, issuing_bank {name, bic}, advising_bank {name, bic}, applicant_id, currency, amount_minor,
// tolerance_plus_percent, tolerance_minus_percent, available_by, tenor_days, tenor_from, issued_on, latest_shipment_on,
// expires_on, expiry_place, presentation_days, partial_shipments, transhipment, port_of_loading, port_of_discharge, incoterm,
// goods_description, documents [{kind, originals, copies, wording}], additional_conditions, orders [{order_id,
// amount_minor}]}; letter_of_credit.review {letter_of_credit_id, expected_version, findings [{order_id, severity, text}],
// cleared [{finding, reason}]}; letter_of_credit.request_amendment {letter_of_credit_id, expected_version, findings, text};
// letter_of_credit.record_amendment {letter_of_credit_id, expected_version, amendment_no, received_on, terms, evidence_ids};
// letter_of_credit.accept {letter_of_credit_id, expected_version, waivers [{finding, reason}]};
// letter_of_credit.reject_amendment {letter_of_credit_id, expected_version, reason}; letter_of_credit.close
// {letter_of_credit_id, expected_version, outcome, reason, evidence_ids}. Events (source idp-brant.stl, aggregate
// LetterOfCredit), each with {letter_of_credit_id, revision, order_ids}: letter_of_credit_recorded.v1,
// letter_of_credit_reviewed.v1 {must_amend: how many open}, letter_of_credit_amendment_requested.v1 {request},
// letter_of_credit_amendment_recorded.v1 {amendment_no}, letter_of_credit_accepted.v1, letter_of_credit_amendment_rejected.v1
// {amendment_no} and letter_of_credit_closed.v1 {outcome}.
const (
	CommandRecordLetterOfCredit          = "letter_of_credit.record"
	CommandReviewLetterOfCredit          = "letter_of_credit.review"
	CommandRequestLetterAmendment        = "letter_of_credit.request_amendment"
	CommandRecordLetterAmendment         = "letter_of_credit.record_amendment"
	CommandAcceptLetterOfCredit          = "letter_of_credit.accept"
	CommandRejectLetterAmendment         = "letter_of_credit.reject_amendment"
	CommandCloseLetterOfCredit           = "letter_of_credit.close"
	CommandListLettersOfCredit           = "letter_of_credit.list"
	CommandGetLetterOfCredit             = "letter_of_credit.get"
	EventLetterOfCreditRecorded          = "idp-brant.stl.letter_of_credit_recorded.v1"
	EventLetterOfCreditReviewed          = "idp-brant.stl.letter_of_credit_reviewed.v1"
	EventLetterOfCreditRequested         = "idp-brant.stl.letter_of_credit_amendment_requested.v1"
	EventLetterOfCreditAmended           = "idp-brant.stl.letter_of_credit_amendment_recorded.v1"
	EventLetterOfCreditAccepted          = "idp-brant.stl.letter_of_credit_accepted.v1"
	EventLetterOfCreditAmendmentRejected = "idp-brant.stl.letter_of_credit_amendment_rejected.v1"
	EventLetterOfCreditClosed            = "idp-brant.stl.letter_of_credit_closed.v1"

	// What a customer pays a stage by besides a remittance (POL's payment terms).
	InstrumentLetterOfCredit             = "letter_of_credit"
	InstrumentDocumentsAgainstPayment    = "documents_against_payment"
	InstrumentDocumentsAgainstAcceptance = "documents_against_acceptance"

	// States of a letter of credit (SM-STL-LETTER-OF-CREDIT).
	LetterReceived = "received"
	LetterAccepted = "accepted"
	LetterClosed   = "closed"

	// Severities of a finding.
	SeverityMustAmend = "must_amend"
	SeverityNote      = "note"

	// NoticeBankHolidays: a last day is a calendar day; UCP 600 article 29 is not applied to a day the bank is closed.
	NoticeBankHolidays = "bank_holidays_not_applied"

	// CodeLetterFindingsOpen: a finding that has to be amended is neither settled nor waived.
	CodeLetterFindingsOpen = "LETTER_OF_CREDIT_FINDINGS_OPEN" // 409

	// MaxLetterOrders is how many orders a letter of credit covers at most.
	MaxLetterOrders = 20

	maxTolerance     = 10
	maxDays          = 3650
	maxLetterNumber  = 35
	maxLine          = 140 // the name of a bank, a place or a port
	maxGoodsText     = 6500
	maxWording       = 1000
	maxRequestText   = 4000
	maxLetterDocs    = 30
	maxConditions    = 50
	maxCopies        = 99
	maxFindings      = 50
	maxAmendmentNo   = 999
	maxPresentedDays = 365
	maxAmountDigits  = 15 // as a SWIFT message holds them
)

// The closed values of a letter of credit's members and filters.
var (
	LetterStatuses     = []string{LetterReceived, LetterAccepted, LetterClosed}
	LetterAmendments   = []string{"requested", "received"}
	letterForms        = []string{"irrevocable", "irrevocable_confirmed"}
	letterAvailability = []string{"sight_payment", "negotiation", "acceptance", "deferred_payment"}
	tenorBases         = []string{"sight", "shipment_date", "invoice_date"}
	shipmentTerms      = []string{"allowed", "prohibited"}
	severities         = []string{SeverityMustAmend, SeverityNote}
	letterOutcomes     = []string{"used_up", "expired", "cancelled"}
	letterIncoterms    = []string{"EXW", "FCA", "CPT", "CIP", "DAP", "DPU", "DDP", "FAS", "FOB", "CFR", "CIF"}
	bankIdentifier     = regexp.MustCompile(`^[A-Z0-9]{4}[A-Z]{2}[A-Z0-9]{2}([A-Z0-9]{3})?$`)
	documentKind       = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	anyCurrency        = kernel.MustCurrency("USD", 2) // whole minor units have one form in every currency
)

// Bank is a bank as a document names it: its name and its BIC of 8 or 11 characters.
type Bank struct {
	Name string
	BIC  string
}

// LetterDocument is a document the letter of credit requires. Kind is a kind FUL makes (commercial_invoice, packing_list,
// bill_of_lading, certificate_of_origin, insurance_policy) or, for one it does not, a name of its own such as
// inspection_certificate; each kind once. Originals and Copies are how many it asks for, at least one together, and Wording,
// up to 1,000 characters, what it says of the document.
type LetterDocument struct {
	Kind      string
	Originals int
	Copies    int
	Wording   string
}

// LetterOrder is a covered order and how much of the letter of credit's amount pays for it.
type LetterOrder struct {
	OrderID     string
	AmountMinor string
}

// LetterTerms are what a letter of credit states. Amounts are whole minor units of Currency, up to 15 digits; dates YYYY-MM-DD.
// ApplicantID is the customer (PTY party) who had it issued. TenorDays count from TenorFrom, for a usance credit.
// LatestShipmentOn is absent when it states none. PresentationDays are the days it gives for presenting documents after the
// shipment, 0 or absent when it is silent: then 21 calendar days count (UCP 600 article 14 c). Ports are text or a UN/LOCODE.
// AdditionalConditions are its other conditions as they stand. Orders are the 1 to 20 orders it pays for; what they are
// covered for is at most its amount.
type LetterTerms struct {
	Number                string
	Form                  string `enum:"irrevocable,irrevocable_confirmed"`
	IssuingBank           Bank
	AdvisingBank          Bank
	ApplicantID           string
	Currency              string
	AmountMinor           string
	TolerancePlusPercent  int
	ToleranceMinusPercent int
	AvailableBy           string `enum:"sight_payment,negotiation,acceptance,deferred_payment"`
	TenorDays             int
	TenorFrom             string `enum:"sight,shipment_date,invoice_date"`
	IssuedOn              string
	LatestShipmentOn      string
	ExpiresOn             string
	ExpiryPlace           string
	PresentationDays      int
	PartialShipments      string `enum:"allowed,prohibited"`
	Transhipment          string `enum:"allowed,prohibited"`
	PortOfLoading         string
	PortOfDischarge       string
	Incoterm              string `enum:"EXW,FCA,CPT,CIP,DAP,DPU,DDP,FAS,FOB,CFR,CIF"`
	GoodsDescription      string
	Documents             []LetterDocument
	AdditionalConditions  []string
	Orders                []LetterOrder
}

// RecordLetterOfCredit records letter of credit LetterOfCreditID as our bank advised it on ReceivedOn: new with
// ExpectedVersion 0, or again before it is accepted. EvidenceIDs are the advice and the SWIFT text (EVD sources, at least
// one). Human only.
type RecordLetterOfCredit struct {
	IdempotencyKey   string
	LetterOfCreditID string
	ExpectedVersion  int64
	ReceivedOn       string
	Terms            LetterTerms
	EvidenceIDs      []string
}

// LetterFindingInput is a difference a person found; without OrderID it is about the terms themselves.
type LetterFindingInput struct {
	OrderID  string
	Severity string `enum:"must_amend,note"`
	Text     string
}

// LetterFindingReason names a finding and why it no longer stands or is waived.
type LetterFindingReason struct {
	Finding int
	Reason  string
}

// ReviewLetterOfCredit compares the letter of credit with the orders it covers. Human only.
type ReviewLetterOfCredit struct {
	IdempotencyKey   string
	LetterOfCreditID string
	ExpectedVersion  int64
	Findings         []LetterFindingInput
	Cleared          []LetterFindingReason
}

// RequestLetterAmendment records the amendment asked of the customer: the findings it is to settle, and Text as it was sent.
// Human only.
type RequestLetterAmendment struct {
	IdempotencyKey   string
	LetterOfCreditID string
	ExpectedVersion  int64
	Findings         []int
	Text             string
}

// RecordLetterAmendment records the terms as amendment AmendmentNo, received on ReceivedOn, leaves them. Human only.
type RecordLetterAmendment struct {
	IdempotencyKey   string
	LetterOfCreditID string
	ExpectedVersion  int64
	AmendmentNo      int
	ReceivedOn       string
	Terms            LetterTerms
	EvidenceIDs      []string
}

// AcceptLetterOfCredit accepts the terms that wait. Human only, not who recorded them.
type AcceptLetterOfCredit struct {
	IdempotencyKey   string
	LetterOfCreditID string
	ExpectedVersion  int64
	Waivers          []LetterFindingReason
}

// RejectLetterAmendment refuses the amendment that waits for Reason. Human only.
type RejectLetterAmendment struct {
	IdempotencyKey   string
	LetterOfCreditID string
	ExpectedVersion  int64
	Reason           string
}

// CloseLetterOfCredit ends the letter of credit for Reason. Human only.
type CloseLetterOfCredit struct {
	IdempotencyKey   string
	LetterOfCreditID string
	ExpectedVersion  int64
	Outcome          string `enum:"used_up,expired,cancelled"`
	Reason           string
	EvidenceIDs      []string
}

func (RecordLetterOfCredit) stlCommand()   {}
func (ReviewLetterOfCredit) stlCommand()   {}
func (RequestLetterAmendment) stlCommand() {}
func (RecordLetterAmendment) stlCommand()  {}
func (AcceptLetterOfCredit) stlCommand()   {}
func (RejectLetterAmendment) stlCommand()  {}
func (CloseLetterOfCredit) stlCommand()    {}

// text reports whether s is 1 to most characters of a document's text: line feeds are allowed, other control characters are
// not, and it is not only white space.
func text(s string, most int) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= most && utf8.ValidString(s) && strings.TrimSpace(s) != "" &&
		strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }) < 0
}

// oneLine is text without line feeds.
func oneLine(s string, most int) bool { return text(s, most) && !strings.Contains(s, "\n") }

func (b Bank) validate(path string) error {
	switch {
	case !oneLine(b.Name, maxLine):
		return schema(path + "/name")
	case !bankIdentifier.MatchString(b.BIC):
		return schema(path + "/bic")
	}
	return nil
}

// minor reports whether s is an amount above zero in whole minor units, of at most maxAmountDigits digits.
func minor(s string) bool {
	m, err := kernel.ParseMinor(anyCurrency, s)
	return err == nil && m.Sign() > 0 && len(s) <= maxAmountDigits
}

// tenor checks a tenor: both members or none.
func tenor(days int, from, path string) error {
	switch {
	case days < 0 || days > maxDays || (days > 0 && from == ""):
		return schema(path + "/tenor_days")
	case from != "" && (days == 0 || !oneOf(tenorBases)(from)):
		return schema(path + "/tenor_from")
	}
	return nil
}

// validate checks the form of the terms at /args/terms; what they say of each other is the domain's to judge.
func (t LetterTerms) validate() error {
	const p = "/args/terms"
	date := func(s string) bool { _, ok := Date(s); return ok }
	_, currencyErr := kernel.NewCurrency(t.Currency, 0)
	for _, f := range []struct {
		ok   bool
		path string
	}{
		{oneLine(t.Number, maxLetterNumber), "/number"},
		{oneOf(letterForms)(t.Form), "/form"},
		{kernel.ValidIdentifier(t.ApplicantID), "/applicant_id"},
		{currencyErr == nil, "/currency"},
		{minor(t.AmountMinor), "/amount_minor"},
		{t.TolerancePlusPercent >= 0 && t.TolerancePlusPercent <= maxTolerance, "/tolerance_plus_percent"},
		{t.ToleranceMinusPercent >= 0 && t.ToleranceMinusPercent <= maxTolerance, "/tolerance_minus_percent"},
		{oneOf(letterAvailability)(t.AvailableBy), "/available_by"},
		{date(t.IssuedOn), "/issued_on"},
		{t.LatestShipmentOn == "" || date(t.LatestShipmentOn), "/latest_shipment_on"},
		{date(t.ExpiresOn), "/expires_on"},
		{oneLine(t.ExpiryPlace, maxLine), "/expiry_place"},
		{t.PresentationDays >= 0 && t.PresentationDays <= maxPresentedDays, "/presentation_days"},
		{oneOf(shipmentTerms)(t.PartialShipments), "/partial_shipments"},
		{oneOf(shipmentTerms)(t.Transhipment), "/transhipment"},
		{t.PortOfLoading == "" || oneLine(t.PortOfLoading, maxLine), "/port_of_loading"},
		{t.PortOfDischarge == "" || oneLine(t.PortOfDischarge, maxLine), "/port_of_discharge"},
		{t.Incoterm == "" || oneOf(letterIncoterms)(t.Incoterm), "/incoterm"},
		{text(t.GoodsDescription, maxGoodsText), "/goods_description"},
		{len(t.Documents) >= 1 && len(t.Documents) <= maxLetterDocs, "/documents"},
		{len(t.AdditionalConditions) <= maxConditions, "/additional_conditions"},
		{len(t.Orders) >= 1 && len(t.Orders) <= MaxLetterOrders, "/orders"},
	} {
		if !f.ok {
			return schema(p + f.path)
		}
	}
	if err := t.IssuingBank.validate(p + "/issuing_bank"); err != nil {
		return err
	}
	if err := t.AdvisingBank.validate(p + "/advising_bank"); err != nil {
		return err
	}
	if err := tenor(t.TenorDays, t.TenorFrom, p); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i, d := range t.Documents {
		at := p + "/documents/" + strconv.Itoa(i)
		switch {
		case !documentKind.MatchString(d.Kind) || seen[d.Kind]:
			return schema(at + "/kind")
		case d.Originals < 0 || d.Originals > maxCopies || d.Originals+d.Copies == 0:
			return schema(at + "/originals")
		case d.Copies < 0 || d.Copies > maxCopies:
			return schema(at + "/copies")
		case d.Wording != "" && !text(d.Wording, maxWording):
			return schema(at + "/wording")
		}
		seen[d.Kind] = true
	}
	for i, c := range t.AdditionalConditions {
		if !text(c, maxWording) {
			return schema(p + "/additional_conditions/" + strconv.Itoa(i))
		}
	}
	covered := map[string]bool{}
	for i, o := range t.Orders {
		at := p + "/orders/" + strconv.Itoa(i)
		switch {
		case !kernel.ValidIdentifier(o.OrderID) || covered[o.OrderID]:
			return schema(at + "/order_id")
		case !minor(o.AmountMinor):
			return schema(at + "/amount_minor")
		}
		covered[o.OrderID] = true
	}
	return nil
}

// letterRef checks what every command on a letter of credit names.
func letterRef(key, id string, version int64, min int64) error {
	switch {
	case !kernel.ValidIdentifier(key):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(id):
		return schema("/args/letter_of_credit_id")
	case version < min || version > maxVersion:
		return schema("/args/expected_version")
	}
	return nil
}

func receivedOn(s string) error {
	if _, ok := Date(s); !ok {
		return schema("/args/received_on")
	}
	return nil
}

// Validate checks the closed contract.
func (c RecordLetterOfCredit) Validate() error {
	if err := letterRef(c.IdempotencyKey, c.LetterOfCreditID, c.ExpectedVersion, 0); err != nil {
		return err
	}
	if err := receivedOn(c.ReceivedOn); err != nil {
		return err
	}
	if err := c.Terms.validate(); err != nil {
		return err
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids", 1)
}

func findingReasons(list []LetterFindingReason, path string) error {
	if len(list) > maxFindings {
		return schema(path)
	}
	seen := map[int]bool{}
	for i, f := range list {
		at := path + "/" + strconv.Itoa(i)
		switch {
		case f.Finding < 1 || seen[f.Finding]:
			return schema(at + "/finding")
		case !Reason(f.Reason):
			return schema(at + "/reason")
		}
		seen[f.Finding] = true
	}
	return nil
}

// Validate checks the closed contract.
func (c ReviewLetterOfCredit) Validate() error {
	if err := letterRef(c.IdempotencyKey, c.LetterOfCreditID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	if len(c.Findings) > maxFindings {
		return schema("/args/findings")
	}
	for i, f := range c.Findings {
		at := "/args/findings/" + strconv.Itoa(i)
		switch {
		case f.OrderID != "" && !kernel.ValidIdentifier(f.OrderID):
			return schema(at + "/order_id")
		case !oneOf(severities)(f.Severity):
			return schema(at + "/severity")
		case !text(f.Text, maxWording):
			return schema(at + "/text")
		}
	}
	return findingReasons(c.Cleared, "/args/cleared")
}

// Validate checks the closed contract.
func (c RequestLetterAmendment) Validate() error {
	if err := letterRef(c.IdempotencyKey, c.LetterOfCreditID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	if len(c.Findings) < 1 || len(c.Findings) > maxFindings {
		return schema("/args/findings")
	}
	seen := map[int]bool{}
	for i, f := range c.Findings {
		if f < 1 || seen[f] {
			return schema("/args/findings/" + strconv.Itoa(i))
		}
		seen[f] = true
	}
	if !text(c.Text, maxRequestText) {
		return schema("/args/text")
	}
	return nil
}

// Validate checks the closed contract.
func (c RecordLetterAmendment) Validate() error {
	if err := letterRef(c.IdempotencyKey, c.LetterOfCreditID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	if c.AmendmentNo < 1 || c.AmendmentNo > maxAmendmentNo {
		return schema("/args/amendment_no")
	}
	if err := receivedOn(c.ReceivedOn); err != nil {
		return err
	}
	if err := c.Terms.validate(); err != nil {
		return err
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids", 1)
}

// Validate checks the closed contract.
func (c AcceptLetterOfCredit) Validate() error {
	if err := letterRef(c.IdempotencyKey, c.LetterOfCreditID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	return findingReasons(c.Waivers, "/args/waivers")
}

// Validate checks the closed contract.
func (c RejectLetterAmendment) Validate() error {
	if err := letterRef(c.IdempotencyKey, c.LetterOfCreditID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	if !Reason(c.Reason) {
		return schema("/args/reason")
	}
	return nil
}

// Validate checks the closed contract.
func (c CloseLetterOfCredit) Validate() error {
	if err := letterRef(c.IdempotencyKey, c.LetterOfCreditID, c.ExpectedVersion, 1); err != nil {
		return err
	}
	switch {
	case !oneOf(letterOutcomes)(c.Outcome):
		return schema("/args/outcome")
	case !Reason(c.Reason):
		return schema("/args/reason")
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids", 0)
}

// LetterListQuery asks for a page of the letters of credit the caller sees, the last changed first. Status is a state;
// CustomerID narrows to those of an applicant, OrderID to those that cover an order. ExpiresBefore and LatestShipmentBefore
// (YYYY-MM-DD, excluded) keep those whose terms — the accepted ones, or as received while none are — expire, or have their
// latest shipment, before the day; terms that state no latest shipment date count by their expiry. Amendment keeps those that
// are not closed whose Amendment it is. Waiting keeps those that wait for us: an amendment that came to be accepted or refused,
// or the terms as received to be reviewed and accepted while no amendment of them is asked for. Search keeps those whose ID or
// number contains the text, whatever its case. After and Limit page as on every list.
type LetterListQuery struct {
	Status               string
	CustomerID           string
	OrderID              string
	ExpiresBefore        string
	LatestShipmentBefore string
	Amendment            string
	Waiting              bool
	Search               string
	After                string
	Limit                int
}

// Validate checks the closed contract.
func (q LetterListQuery) Validate() error {
	date := func(s string) bool { _, ok := Date(s); return ok }
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.Status, "/status", kernel.OneOf(LetterStatuses...)),
		kernel.Filter(q.CustomerID, "/customer_id", kernel.ValidIdentifier), kernel.Filter(q.OrderID, "/order_id", kernel.ValidIdentifier),
		kernel.Filter(q.ExpiresBefore, "/expires_before", date), kernel.Filter(q.LatestShipmentBefore, "/latest_shipment_before", date),
		kernel.Filter(q.Amendment, "/amendment", kernel.OneOf(LetterAmendments...)), kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// LetterSummary is a letter of credit in a list. Revision is the revision of its terms that count: the accepted one, or the
// one that waits while none is accepted; Number to PresentationDays are that revision's. PresentationDays are the days in
// force, PresentationDaysStated whether the letter of credit states them. Amendment is requested while an amendment we asked
// for has not come and received while one waits for our decision. WaitingRevision is the revision we neither accepted nor
// refused, the terms as received or an amendment, absent while there is none, and WaitingReviewed whether a review compared it
// with the orders. DrawnMinor is what the presentations that stand under it draw, RemainingMinor what that leaves of its amount
// and DrawableMinor what may still be drawn with the plus tolerance: never less than 0, and absent once it is closed.
// OpenMustAmend counts the open findings that have to be amended. OrderChanged says that an order it covers has moved to another
// revision since the last review: review it again.
type LetterSummary struct {
	LetterOfCreditID       string
	Status                 string `enum:"received,accepted,closed"`
	Version                int64
	Revision               int
	Number                 string
	ApplicantID            string
	IssuingBank            Bank
	Currency               string
	MinorUnits             int
	AmountMinor            string
	DrawnMinor             string
	RemainingMinor         string
	DrawableMinor          string
	LatestShipmentOn       string
	ExpiresOn              string
	PresentationDays       int
	PresentationDaysStated bool
	OrderIDs               []string
	Amendment              string `enum:"requested,received"`
	WaitingRevision        int
	WaitingReviewed        bool
	OpenMustAmend          int
	OrderChanged           bool
	Outcome                string `enum:"used_up,expired,cancelled"`
	RecordedBy             kernel.ActorRef
	RecordedAt             time.Time
	UpdatedAt              time.Time
}

// LetterPage is a page of a LetterListQuery. Next is the After of the following page, empty on the last.
type LetterPage struct {
	LettersOfCredit []LetterSummary
	Next            string
}

// LetterDifference is a difference between terms and an order: what the letter of credit states and what the order needs.
type LetterDifference struct {
	Code     string `enum:"order_ended,applicant,currency,no_stage,amount_short,amount_over,latest_shipment,expiry,presentation_days,delivery_date,incoterm,port_of_loading,port_of_discharge,insurance_document,partial_shipments,other"`
	OrderID  string
	Severity string `enum:"must_amend,note"`
	Stated   string
	Expected string
	Text     string
}

// LetterRevisionView is a revision of the terms: as issued, or as amendment AmendmentNo leaves them. Terms are as recorded;
// its own PresentationDays are the days in force. Of the revisions that stand — accepted, or received and waiting, of a letter
// of credit that is not closed — Differences are what the comparison finds with the orders as they are now, a waived one
// included; an order TRD does not show the caller is left out of it.
type LetterRevisionView struct {
	Revision               int
	Kind                   string `enum:"issue,amendment"`
	AmendmentNo            int
	Status                 string `enum:"received,accepted,rejected,superseded"`
	ReceivedOn             string
	Terms                  LetterTerms
	TermsSHA256            string
	PresentationDays       int
	PresentationDaysStated bool
	EvidenceIDs            []string
	RecordedBy             kernel.ActorRef
	RecordedAt             time.Time
	DecidedBy              *kernel.ActorRef
	DecidedAt              time.Time
	DecisionReason         string
	Differences            []LetterDifference
}

// LetterFindingView is a finding: in which revision it was found, by the comparison or a person, and what became of it.
type LetterFindingView struct {
	Finding  int
	Revision int
	Source   string `enum:"server,person"`
	LetterDifference
	Status        string `enum:"open,cleared,waived"`
	FoundBy       kernel.ActorRef
	FoundAt       time.Time
	SettledBy     *kernel.ActorRef
	SettledAt     time.Time
	SettledReason string
}

// LetterReviewView is a review: the revision it compared, and each order's revision with what its stages by letter of credit
// needed.
type LetterReviewView struct {
	Review     int
	Revision   int
	Orders     []LetterReviewedOrder
	ReviewedBy kernel.ActorRef
	ReviewedAt time.Time
}

// LetterReviewedOrder is an order revision a review compared.
type LetterReviewedOrder struct {
	OrderID       string
	OrderRevision int64
	OrderHash     string
	NeededMinor   string
}

// LetterRequestView is an amendment asked for; AnsweredBy is the revision received next, 0 while none was.
type LetterRequestView struct {
	Request     int
	Revision    int
	Findings    []int
	Text        string
	RequestedBy kernel.ActorRef
	RequestedAt time.Time
	AnsweredBy  int
}

// LetterOrderView is a covered order: what the terms that count cover it for, what presentations of its shipments drew, and,
// when TRD shows the caller the order, its revision now and what its stages by letter of credit need.
type LetterOrderView struct {
	OrderID       string
	CoveredMinor  string
	DrawnMinor    string
	OrderRevision int64
	NeededMinor   string
}

// LetterView is a letter of credit as of CheckedAt with its history. Presentations are those under it the caller sees.
// UnusedMinor, CloseReason, CloseEvidenceIDs, ClosedBy and ClosedAt are those of a closed one.
type LetterView struct {
	LetterSummary
	Orders           []LetterOrderView
	Revisions        []LetterRevisionView
	Findings         []LetterFindingView
	Reviews          []LetterReviewView
	Requests         []LetterRequestView
	Presentations    []PresentationRef
	UnusedMinor      string
	CloseReason      string
	CloseEvidenceIDs []string
	ClosedBy         *kernel.ActorRef
	ClosedAt         time.Time
	Notices          []string `enum:"bank_holidays_not_applied"`
	CheckedAt        time.Time
}

// LetterRef is a letter of credit as an order's settlement names it: what it covers the order for and what was drawn for it.
type LetterRef struct {
	LetterOfCreditID string
	Number           string
	Status           string `enum:"received,accepted,closed"`
	Currency         string
	CoveredMinor     string
	DrawnMinor       string
	LatestShipmentOn string
	ExpiresOn        string
}

// LetterCommands is STL's command entry point for letters of credit; errors as for Commands.
type LetterCommands interface {
	RecordLetterOfCredit(ctx context.Context, cmd RecordLetterOfCredit) (Receipt, error)
	ReviewLetterOfCredit(ctx context.Context, cmd ReviewLetterOfCredit) (Receipt, error)
	RequestLetterAmendment(ctx context.Context, cmd RequestLetterAmendment) (Receipt, error)
	RecordLetterAmendment(ctx context.Context, cmd RecordLetterAmendment) (Receipt, error)
	AcceptLetterOfCredit(ctx context.Context, cmd AcceptLetterOfCredit) (Receipt, error)
	RejectLetterAmendment(ctx context.Context, cmd RejectLetterAmendment) (Receipt, error)
	CloseLetterOfCredit(ctx context.Context, cmd CloseLetterOfCredit) (Receipt, error)
}

// LetterQueries are the audited reads of the letters of credit (stl.read).
type LetterQueries interface {
	ListLettersOfCredit(ctx context.Context, q LetterListQuery) (LetterPage, error)
	GetLetterOfCredit(ctx context.Context, letterOfCreditID string) (LetterView, error)
}
