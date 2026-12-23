package api

import (
	"context"
	"strconv"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Presentations (交单): the documents of one shipment presented for the customer's payment, under a letter of credit or as a
// collection (托收: documents against payment, D/P; documents against acceptance, D/A) (WBS S8-01; tactical model
// STL-AGG-Presentation, SM-STL-PRESENTATION, STL-INV-021, STL-INV-022; Context Map R30, R45, R75; humanOnlyCommands; role
// templates documentation, treasury and credit_manager). NOT VERIFIED: no bank and no expert on UCP 600 or URC 522 has
// checked these rules.
//
//	presentation.prepare              human only (documentation): the documents of a prepared or confirmed shipment, to draw
//	                                  AmountMinor. Under names an accepted letter of credit that covers the shipment's order, or
//	                                  a collection the order's payment stages name. A document FUL makes is the version its
//	                                  document set has issued, any other an EVD source. One presentation of a shipment stands
//	                                  under a letter of credit or a collection (INVALID_STATE): cancel it to prepare it anew.
//	                                  The reads state LastDay, the last day to present: the earlier of the bill of lading's
//	                                  on-board date plus the presentation days, and the expiry; a collection has none. What
//	                                  data prove to differ opens a discrepancy (不符点); Discrepancies adds what a person sees.
//	presentation.present              human only (documentation): the bank took the documents on PresentedOn. Refused while a
//	                                  discrepancy is open (DISCREPANCY_OPEN): the documents have not left us. After the last day
//	                                  it opens presented_late.
//	presentation.record_response      human only (documentation, treasury): the bank's answer, complying or discrepant with its
//	                                  discrepancies as it wrote them, as often as it answers. complying settles what is open as
//	                                  accepted by the bank.
//	presentation.resolve_discrepancy  human only (documentation, credit manager): corrected by Document, a version not presented
//	                                  yet, on CorrectedOn, at latest the last day and not before the bank took the documents — what
//	                                  data prove is judged again; accepted_by_bank (the issuing or confirming bank) or
//	                                  accepted_by_applicant, on evidence; or not_a_discrepancy, for Reason, by someone who did not
//	                                  prepare the presentation (INDEPENDENT_REVIEW_REQUIRED) and never for one the bank raised.
//	presentation.record_undertaking   human only (documentation, treasury): what the bank, or in a collection the customer
//	                                  through it, answered for good on AnsweredOn. honoured: paid (sight payment or negotiation;
//	                                  D/P). accepted: a draft falls due on MaturesOn (acceptance or negotiation; D/A). deferred:
//	                                  payment falls due on MaturesOn (deferred payment). refused, for Reason: what was drawn is
//	                                  free again. All but refused need every discrepancy settled (DISCREPANCY_OPEN).
//	presentation.cancel               human only (documentation): withdrawn before the bank answered for good.
//
// The states are prepared, presented, then honoured, accepted, deferred or refused; or cancelled. A presentation moves no
// money: what the bank pays is a fund record applied to the order's stage or receivable, and what it keeps is a bank charge.
//
// The codes of what data prove: document_missing, originals_short, copies_short (originals count as copies, UCP 600 article
// 17 d), currency, invoice_amount (what of the invoice the other payment stages of the order cannot carry is more than the
// letter of credit is for), drawing_exceeds_invoice, drawing_exceeds_credit (the presentations that stand draw more than its
// amount and plus tolerance), partial_shipment (a second drawing where they are prohibited), shipped_late, port_of_loading,
// port_of_discharge and presented_late. A person's is other, a bank's bank. What data cannot prove is listed in Checks, for a
// person to judge, and is never said to comply. Checks also names a drawing below what the invoice asks beyond the order's
// other payment stages (drawing_below_invoice, for a collection too): no bank objects to it, and the rest stays unpaid; and one
// beyond both that and what the order's stages paid by the instrument leave after its presentations before this one
// (drawing_beyond_stages): a letter of credit may have room for more than the customer owes under it.
//
// PaymentConditionGuard v2 (payment.go) blocks the release of a shipment's documents while a discrepancy of its presentation
// is open, and once the last day has passed while the documents are still with us, unless presenting late was accepted. The
// documents therefore leave in this order: prepare the presentation, evaluate the commercial release for the documents and
// record it (FUL), present. They leave as they were judged: an amendment of the letter of credit is not accepted while a
// presentation is only prepared, and FUL releases the bill of lading in the version presented. What has changed since is
// presented by another presentation: cancel this one and prepare it anew.
//
// A presentation is seen by who prepared it and their team, and by whoever sees its order's account. Reads (stl.read):
// presentation.list and presentation.get.
//
// Request members: presentation.prepare {presentation_id, under {letter_of_credit_id} or {collection {instrument,
// remitting_bank {name, bic}, collecting_bank {name, bic}, tenor_days, tenor_from}}, shipment_id, documents [{kind,
// document_version or source_id, originals, copies}], amount_minor, discrepancies}; presentation.present {presentation_id,
// expected_version, presented_on, bank_reference, evidence_ids}; presentation.record_response {presentation_id,
// expected_version, received_on, outcome, discrepancies, evidence_ids}; presentation.resolve_discrepancy {presentation_id,
// expected_version, discrepancy, resolution, document {kind, document_version or source_id, originals, copies}, corrected_on,
// reason, evidence_ids}; presentation.record_undertaking {presentation_id, expected_version, outcome, answered_on, matures_on,
// reason, evidence_ids}; presentation.cancel {presentation_id, expected_version, reason}. Events (source idp-brant.stl,
// aggregate Presentation), each with {presentation_id, letter_of_credit_id, instrument, shipment_id, order_id, status,
// open_discrepancies}: presentation_prepared.v1 {currency, amount_minor, last_day}, presentation_presented.v1 {presented_on},
// presentation_response_recorded.v1 {outcome}, presentation_discrepancy_resolved.v1 {discrepancy, resolution},
// presentation_undertaking_recorded.v1 {matures_on} and presentation_cancelled.v1.
const (
	CommandPreparePresentation = "presentation.prepare"
	CommandPresent             = "presentation.present"
	CommandRecordResponse      = "presentation.record_response"
	CommandResolveDiscrepancy  = "presentation.resolve_discrepancy"
	CommandRecordUndertaking   = "presentation.record_undertaking"
	CommandCancelPresentation  = "presentation.cancel"
	CommandListPresentations   = "presentation.list"
	CommandGetPresentation     = "presentation.get"

	EventPresentationPrepared  = "idp-brant.stl.presentation_prepared.v1"
	EventPresentationPresented = "idp-brant.stl.presentation_presented.v1"
	EventPresentationAnswered  = "idp-brant.stl.presentation_response_recorded.v1"
	EventDiscrepancyResolved   = "idp-brant.stl.presentation_discrepancy_resolved.v1"
	EventUndertakingRecorded   = "idp-brant.stl.presentation_undertaking_recorded.v1"
	EventPresentationCancelled = "idp-brant.stl.presentation_cancelled.v1"

	// States of a presentation (SM-STL-PRESENTATION).
	PresentationPrepared  = "prepared"
	PresentationPresented = "presented"
	PresentationHonoured  = "honoured"
	PresentationAccepted  = "accepted"
	PresentationDeferred  = "deferred"
	PresentationRefused   = "refused"
	PresentationCancelled = "cancelled"

	// The bank's answers to a presentation.
	ResponseComplying  = "complying"
	ResponseDiscrepant = "discrepant"

	// How a discrepancy was settled.
	ResolutionCorrected           = "corrected"
	ResolutionAcceptedByBank      = "accepted_by_bank"
	ResolutionAcceptedByApplicant = "accepted_by_applicant"
	ResolutionNotADiscrepancy     = "not_a_discrepancy"

	// CodeDiscrepancyOpen: a discrepancy of the presentation is not settled.
	CodeDiscrepancyOpen = "DISCREPANCY_OPEN" // 409

	maxPresentedDocuments = 40
	maxDiscrepancies      = 50
)

// The closed values of a presentation's members and filters.
var (
	PresentationStatuses = []string{PresentationPrepared, PresentationPresented, PresentationHonoured, PresentationAccepted, PresentationDeferred,
		PresentationRefused, PresentationCancelled}
	collections  = []string{InstrumentDocumentsAgainstPayment, InstrumentDocumentsAgainstAcceptance}
	responses    = []string{ResponseComplying, ResponseDiscrepant}
	resolutions  = []string{ResolutionCorrected, ResolutionAcceptedByBank, ResolutionAcceptedByApplicant, ResolutionNotADiscrepancy}
	undertakings = []string{PresentationHonoured, PresentationAccepted, PresentationDeferred, PresentationRefused}
	// shipmentDocuments are the kinds FUL's document set makes.
	shipmentDocuments = []string{"commercial_invoice", "packing_list", "bill_of_lading", "certificate_of_origin", "insurance_policy"}
)

// Collection is a documentary collection: RemittingBank is our bank, CollectingBank the one that presents the documents to the
// customer. The tenor of the draft is stated for documents against acceptance, and may be for documents against payment.
type Collection struct {
	Instrument     string `enum:"documents_against_payment,documents_against_acceptance"`
	RemittingBank  Bank
	CollectingBank Bank
	TenorDays      int
	TenorFrom      string `enum:"sight,shipment_date,invoice_date"`
}

// PresentedUnder is what documents are presented under: a letter of credit or a collection, one of the two.
type PresentedUnder struct {
	LetterOfCreditID string
	Collection       *Collection
}

// PresentedDocument is a document of the presentation: DocumentVersion is the version FUL's document set has issued of a kind
// it makes, SourceID the EVD source of any other kind. Originals and Copies are how many are presented, at least one together.
type PresentedDocument struct {
	Kind            string
	DocumentVersion int64
	SourceID        string
	Originals       int
	Copies          int
}

// PreparePresentation prepares presentation PresentationID of the documents of shipment ShipmentID, drawing AmountMinor in the
// letter of credit's currency, or in the order's for a collection. Discrepancies are those a person sees. Human only.
type PreparePresentation struct {
	IdempotencyKey string
	PresentationID string
	Under          PresentedUnder
	ShipmentID     string
	Documents      []PresentedDocument
	AmountMinor    string
	Discrepancies  []string
}

// Present records that the bank took the documents on PresentedOn; BankReference is its own number, up to 128 characters.
// Human only.
type Present struct {
	IdempotencyKey  string
	PresentationID  string
	ExpectedVersion int64
	PresentedOn     string
	BankReference   string
	EvidenceIDs     []string
}

// RecordResponse records what the bank answered on ReceivedOn; Discrepancies are those it names when Outcome is discrepant.
// Human only.
type RecordResponse struct {
	IdempotencyKey  string
	PresentationID  string
	ExpectedVersion int64
	ReceivedOn      string
	Outcome         string `enum:"complying,discrepant"`
	Discrepancies   []string
	EvidenceIDs     []string
}

// ResolveDiscrepancy settles discrepancy Discrepancy. Document and CorrectedOn are for corrected, EvidenceIDs for what the
// bank or the applicant accepted; Reason says why. Human only.
type ResolveDiscrepancy struct {
	IdempotencyKey  string
	PresentationID  string
	ExpectedVersion int64
	Discrepancy     int
	Resolution      string `enum:"corrected,accepted_by_bank,accepted_by_applicant,not_a_discrepancy"`
	Document        *PresentedDocument
	CorrectedOn     string
	Reason          string
	EvidenceIDs     []string
}

// RecordUndertaking records what the bank or the customer answered for good on AnsweredOn; MaturesOn is for accepted and
// deferred, Reason for refused. Human only.
type RecordUndertaking struct {
	IdempotencyKey  string
	PresentationID  string
	ExpectedVersion int64
	Outcome         string `enum:"honoured,accepted,deferred,refused"`
	AnsweredOn      string
	MaturesOn       string
	Reason          string
	EvidenceIDs     []string
}

// CancelPresentation withdraws the presentation for Reason. Human only.
type CancelPresentation struct {
	IdempotencyKey  string
	PresentationID  string
	ExpectedVersion int64
	Reason          string
}

func (PreparePresentation) stlCommand() {}
func (Present) stlCommand()             {}
func (RecordResponse) stlCommand()      {}
func (ResolveDiscrepancy) stlCommand()  {}
func (RecordUndertaking) stlCommand()   {}
func (CancelPresentation) stlCommand()  {}

func (d PresentedDocument) validate(path string) error {
	made := oneOf(shipmentDocuments)(d.Kind)
	switch {
	case !documentKind.MatchString(d.Kind):
		return schema(path + "/kind")
	case made != versionOK(d.DocumentVersion) || (!made && d.DocumentVersion != 0):
		return schema(path + "/document_version")
	case made != (d.SourceID == "") || (!made && !kernel.ValidIdentifier(d.SourceID)):
		return schema(path + "/source_id")
	case d.Originals < 0 || d.Originals > maxCopies || d.Originals+d.Copies == 0:
		return schema(path + "/originals")
	case d.Copies < 0 || d.Copies > maxCopies:
		return schema(path + "/copies")
	}
	return nil
}

// seen checks discrepancies as a person or a bank wrote them, at least min.
func seen(list []string, min int) error {
	if len(list) < min || len(list) > maxDiscrepancies {
		return schema("/args/discrepancies")
	}
	for i, d := range list {
		if !text(d, maxWording) {
			return schema("/args/discrepancies/" + strconv.Itoa(i))
		}
	}
	return nil
}

func (u PresentedUnder) validate() error {
	const p = "/args/under"
	c := u.Collection
	if c == nil {
		if !kernel.ValidIdentifier(u.LetterOfCreditID) {
			return schema(p + "/letter_of_credit_id")
		}
		return nil
	}
	switch {
	case u.LetterOfCreditID != "":
		return schema(p + "/letter_of_credit_id")
	case !oneOf(collections)(c.Instrument):
		return schema(p + "/collection/instrument")
	case c.Instrument == InstrumentDocumentsAgainstAcceptance && c.TenorDays == 0:
		return schema(p + "/collection/tenor_days")
	}
	if err := c.RemittingBank.validate(p + "/collection/remitting_bank"); err != nil {
		return err
	}
	if err := c.CollectingBank.validate(p + "/collection/collecting_bank"); err != nil {
		return err
	}
	return tenor(c.TenorDays, c.TenorFrom, p+"/collection")
}

// Validate checks the closed contract.
func (c PreparePresentation) Validate() error {
	switch {
	case !kernel.ValidIdentifier(c.IdempotencyKey):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(c.PresentationID):
		return schema("/args/presentation_id")
	}
	if err := c.Under.validate(); err != nil {
		return err
	}
	switch {
	case !kernel.ValidIdentifier(c.ShipmentID):
		return schema("/args/shipment_id")
	case len(c.Documents) < 1 || len(c.Documents) > maxPresentedDocuments:
		return schema("/args/documents")
	case !minor(c.AmountMinor):
		return schema("/args/amount_minor")
	}
	kinds := map[string]bool{}
	for i, d := range c.Documents {
		at := "/args/documents/" + strconv.Itoa(i)
		if err := d.validate(at); err != nil {
			return err
		}
		if kinds[d.Kind] {
			return schema(at + "/kind")
		}
		kinds[d.Kind] = true
	}
	return seen(c.Discrepancies, 0)
}

// presentationRef checks what every command on a presentation names.
func presentationRef(key, id string, version int64) error {
	switch {
	case !kernel.ValidIdentifier(key):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(id):
		return schema("/args/presentation_id")
	case !versionOK(version):
		return schema("/args/expected_version")
	}
	return nil
}

func calendarDate(s, path string) error {
	if _, ok := Date(s); !ok {
		return schema(path)
	}
	return nil
}

// Validate checks the closed contract.
func (c Present) Validate() error {
	if err := presentationRef(c.IdempotencyKey, c.PresentationID, c.ExpectedVersion); err != nil {
		return err
	}
	if err := calendarDate(c.PresentedOn, "/args/presented_on"); err != nil {
		return err
	}
	if !reference(c.BankReference) {
		return schema("/args/bank_reference")
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids", 1)
}

// Validate checks the closed contract.
func (c RecordResponse) Validate() error {
	if err := presentationRef(c.IdempotencyKey, c.PresentationID, c.ExpectedVersion); err != nil {
		return err
	}
	if err := calendarDate(c.ReceivedOn, "/args/received_on"); err != nil {
		return err
	}
	switch {
	case !oneOf(responses)(c.Outcome):
		return schema("/args/outcome")
	case c.Outcome == ResponseComplying && len(c.Discrepancies) > 0:
		return schema("/args/discrepancies")
	case c.Outcome == ResponseDiscrepant:
		if err := seen(c.Discrepancies, 1); err != nil {
			return err
		}
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids", 1)
}

// Validate checks the closed contract.
func (c ResolveDiscrepancy) Validate() error {
	if err := presentationRef(c.IdempotencyKey, c.PresentationID, c.ExpectedVersion); err != nil {
		return err
	}
	corrected := c.Resolution == ResolutionCorrected
	switch {
	case c.Discrepancy < 1:
		return schema("/args/discrepancy")
	case !oneOf(resolutions)(c.Resolution):
		return schema("/args/resolution")
	case corrected != (c.Document != nil):
		return schema("/args/document")
	case !corrected && c.CorrectedOn != "":
		return schema("/args/corrected_on")
	case !Reason(c.Reason):
		return schema("/args/reason")
	}
	if corrected {
		if err := calendarDate(c.CorrectedOn, "/args/corrected_on"); err != nil {
			return err
		}
		if err := c.Document.validate("/args/document"); err != nil {
			return err
		}
	}
	least := 0
	if c.Resolution == ResolutionAcceptedByBank || c.Resolution == ResolutionAcceptedByApplicant {
		least = 1
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids", least)
}

// Validate checks the closed contract.
func (c RecordUndertaking) Validate() error {
	if err := presentationRef(c.IdempotencyKey, c.PresentationID, c.ExpectedVersion); err != nil {
		return err
	}
	matures := c.Outcome == PresentationAccepted || c.Outcome == PresentationDeferred
	if !oneOf(undertakings)(c.Outcome) {
		return schema("/args/outcome")
	}
	if err := calendarDate(c.AnsweredOn, "/args/answered_on"); err != nil {
		return err
	}
	_, day := Date(c.MaturesOn)
	switch {
	case matures != day || (!matures && c.MaturesOn != ""):
		return schema("/args/matures_on")
	case (c.Outcome == PresentationRefused) != (c.Reason != "") || (c.Reason != "" && !Reason(c.Reason)):
		return schema("/args/reason")
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids", 1)
}

// Validate checks the closed contract.
func (c CancelPresentation) Validate() error {
	if err := presentationRef(c.IdempotencyKey, c.PresentationID, c.ExpectedVersion); err != nil {
		return err
	}
	if !Reason(c.Reason) {
		return schema("/args/reason")
	}
	return nil
}

// PresentationListQuery asks for a page of the presentations the caller sees, the last changed first. Status is a state;
// OrderID, ShipmentID and LetterOfCreditID narrow to those of one order, shipment or letter of credit. LastDayBefore
// (YYYY-MM-DD, excluded) keeps those that have to be presented before the day and are only prepared. Discrepancy is open for
// those that stand, neither refused nor cancelled, with one that is not settled. Search keeps those whose ID or bank reference contains the text, whatever its case.
// After and Limit page as on every list.
type PresentationListQuery struct {
	Status           string
	OrderID          string
	ShipmentID       string
	LetterOfCreditID string
	LastDayBefore    string
	Discrepancy      string
	Search           string
	After            string
	Limit            int
}

// DiscrepancyFilterOpen is the one value of PresentationListQuery.Discrepancy.
const DiscrepancyFilterOpen = "open"

// Validate checks the closed contract.
func (q PresentationListQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.Status, "/status", kernel.OneOf(PresentationStatuses...)),
		kernel.Filter(q.OrderID, "/order_id", kernel.ValidIdentifier), kernel.Filter(q.ShipmentID, "/shipment_id", kernel.ValidIdentifier),
		kernel.Filter(q.LetterOfCreditID, "/letter_of_credit_id", kernel.ValidIdentifier),
		kernel.Filter(q.LastDayBefore, "/last_day_before", func(s string) bool { _, ok := Date(s); return ok }),
		kernel.Filter(q.Discrepancy, "/discrepancy", kernel.OneOf(DiscrepancyFilterOpen)), kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// PresentationRef is a presentation as an order's settlement and a letter of credit name it. LastDay is the last day to
// present, absent for a collection; MaturesOn when an accepted draft or a deferred payment falls due.
type PresentationRef struct {
	PresentationID    string
	Instrument        string `enum:"letter_of_credit,documents_against_payment,documents_against_acceptance"`
	LetterOfCreditID  string
	OrderID           string
	ShipmentID        string
	Status            string `enum:"prepared,presented,honoured,accepted,deferred,refused,cancelled"`
	Currency          string
	MinorUnits        int
	AmountMinor       string
	LastDay           string
	PresentedOn       string
	MaturesOn         string
	OpenDiscrepancies int
}

// PresentationSummary is a presentation in a list.
type PresentationSummary struct {
	PresentationRef
	Version       int64
	BankReference string
	PreparedBy    kernel.ActorRef
	PreparedAt    time.Time
	UpdatedAt     time.Time
}

// PresentationPage is a page of a PresentationListQuery. Next is the After of the following page, empty on the last.
type PresentationPage struct {
	Presentations []PresentationSummary
	Next          string
}

// PresentedDocumentView is a document of the presentation: a version of FUL's document set with its number and SHA-256, or an
// EVD source. Replaced says that a correction took its place. IssuedVersion is the version FUL has issued now, when the caller
// sees the shipment: another than DocumentVersion has been issued since.
type PresentedDocumentView struct {
	PresentedDocument
	DocumentNumber string
	DocumentSHA256 string
	AddedBy        kernel.ActorRef
	AddedAt        time.Time
	Replaced       bool
	IssuedVersion  int64
}

// DiscrepancyView is a discrepancy: who raised it, what the letter of credit states and what the documents show, and how it
// was settled.
type DiscrepancyView struct {
	Discrepancy int
	Code        string `enum:"document_missing,originals_short,copies_short,currency,invoice_amount,drawing_exceeds_invoice,drawing_exceeds_credit,partial_shipment,shipped_late,port_of_loading,port_of_discharge,presented_late,other,bank"`
	Source      string `enum:"server,person,bank"`
	Stated      string
	Found       string
	Text        string
	Status      string `enum:"open,resolved"`
	Resolution  string `enum:"corrected,accepted_by_bank,accepted_by_applicant,not_a_discrepancy"`
	RaisedBy    kernel.ActorRef
	RaisedAt    time.Time
	ResolvedBy  *kernel.ActorRef
	ResolvedAt  time.Time
	CorrectedOn string
	Reason      string
	EvidenceIDs []string
}

// PresentationCheck is something data do not prove, for a person to compare: Code says what, Text what the letter of credit
// or the invoice states.
type PresentationCheck struct {
	Code string `enum:"drawing_below_invoice,drawing_beyond_stages,document_wording,goods,condition,transhipment,port_of_loading,port_of_discharge,on_board_date,drawing_short"`
	Text string
}

// ResponseView is an answer of the bank.
type ResponseView struct {
	Response    int
	Outcome     string `enum:"complying,discrepant"`
	ReceivedOn  string
	EvidenceIDs []string
	RecordedBy  kernel.ActorRef
	RecordedAt  time.Time
}

// UndertakingView is what the bank or the customer answered for good.
type UndertakingView struct {
	Outcome     string `enum:"honoured,accepted,deferred,refused"`
	AnsweredOn  string
	MaturesOn   string
	Reason      string
	EvidenceIDs []string
	RecordedBy  kernel.ActorRef
	RecordedAt  time.Time
}

// PresentationView is a presentation as of CheckedAt. LetterRevision is the revision of the letter of credit's terms it was
// prepared under. ShippedOn is the bill of lading's on-board date, PresentationDays the days it counts from. Stages are the
// payment stages of the order it is to be paid under, with what is applied to them.
type PresentationView struct {
	PresentationSummary
	LetterRevision       int
	Collection           *Collection
	OrderRevision        int64
	ShippedOn            string
	PresentationDays     int
	PresentedBy          *kernel.ActorRef
	PresentedAt          time.Time
	PresentedEvidenceIDs []string
	Documents            []PresentedDocumentView
	Discrepancies        []DiscrepancyView
	Checks               []PresentationCheck
	Responses            []ResponseView
	Undertaking          *UndertakingView
	CancelledBy          *kernel.ActorRef
	CancelledAt          time.Time
	CancelReason         string
	Stages               []StageView
	Notices              []string `enum:"bank_holidays_not_applied"`
	CheckedAt            time.Time
}

// PresentationCommands is STL's command entry point for presentations; errors as for Commands.
type PresentationCommands interface {
	PreparePresentation(ctx context.Context, cmd PreparePresentation) (Receipt, error)
	Present(ctx context.Context, cmd Present) (Receipt, error)
	RecordResponse(ctx context.Context, cmd RecordResponse) (Receipt, error)
	ResolveDiscrepancy(ctx context.Context, cmd ResolveDiscrepancy) (Receipt, error)
	RecordUndertaking(ctx context.Context, cmd RecordUndertaking) (Receipt, error)
	CancelPresentation(ctx context.Context, cmd CancelPresentation) (Receipt, error)
}

// PresentationQueries are the audited reads of the presentations (stl.read).
type PresentationQueries interface {
	ListPresentations(ctx context.Context, q PresentationListQuery) (PresentationPage, error)
	GetPresentation(ctx context.Context, presentationID string) (PresentationView, error)
}
