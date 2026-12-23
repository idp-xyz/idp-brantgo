// Package presentation holds the rules of STL's presentation (交单; tactical model STL-AGG-Presentation,
// SM-STL-PRESENTATION, STL-INV-021, STL-INV-022; WBS S8-01): the documents of one shipment presented for the customer's
// payment, under a letter of credit (package lettercredit) or as a documentary collection. NOT VERIFIED: no bank and no expert
// on UCP 600 or URC 522 has checked these rules.
//
// A presentation is prepared, then presented, then honoured, accepted, deferred or refused; or cancelled before. While it
// stands — neither refused nor cancelled — its amount is drawn under the letter of credit. What data prove to differ from the
// terms is a discrepancy (不符点), and so is what a person or the bank finds (STL-INV-022): while one is open the documents are
// neither presented nor honoured, and PaymentConditionGuard v2 keeps the shipment's documents with us. It is settled by a
// corrected document (by the last day, and not before the bank took the others), by the bank's or the applicant's acceptance,
// or, unless the bank raised it, by somebody other than the preparer who judges that it is none. What data cannot prove is
// listed for a person (Checks).
package presentation

import (
	"slices"
	"strconv"
	"strings"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/lettercredit"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/orderaccount"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// States of a presentation (SM-STL-PRESENTATION).
const (
	StatusPrepared  = "prepared"
	StatusPresented = "presented"
	StatusHonoured  = "honoured"
	StatusAccepted  = "accepted"
	StatusDeferred  = "deferred"
	StatusRefused   = "refused"
	StatusCancelled = "cancelled"
)

// Who raised a discrepancy and what became of it.
const (
	SourceServer = "server"
	SourcePerson = "person"
	SourceBank   = "bank"

	DiscrepancyOpen     = "open"
	DiscrepancyResolved = "resolved"

	ResolutionCorrected           = "corrected"
	ResolutionAcceptedByBank      = "accepted_by_bank"
	ResolutionAcceptedByApplicant = "accepted_by_applicant"
	ResolutionNotADiscrepancy     = "not_a_discrepancy"
)

// What data prove to differ. DiscrepancyOther is a person's, DiscrepancyBank the bank's.
const (
	DiscrepancyMissing         = "document_missing"
	DiscrepancyOriginals       = "originals_short"
	DiscrepancyCopies          = "copies_short"
	DiscrepancyCurrency        = "currency"
	DiscrepancyInvoice         = "invoice_amount"
	DiscrepancyBeyondInvoice   = "drawing_exceeds_invoice"
	DiscrepancyBeyondCredit    = "drawing_exceeds_credit"
	DiscrepancyPartialShipment = "partial_shipment"
	DiscrepancyShippedLate     = "shipped_late"
	DiscrepancyPortOfLoading   = "port_of_loading"
	DiscrepancyPortOfDischarge = "port_of_discharge"
	DiscrepancyPresentedLate   = "presented_late"
	DiscrepancyOther           = "other"
	DiscrepancyBank            = "bank"
)

// What a person has to compare.
const (
	CheckWording         = "document_wording"
	CheckGoods           = "goods"
	CheckCondition       = "condition"
	CheckTranshipment    = "transhipment"
	CheckPortOfLoading   = "port_of_loading"
	CheckPortOfDischarge = "port_of_discharge"
	CheckOnBoardDate     = "on_board_date"
	CheckDrawingShort    = "drawing_short"
	CheckBelowInvoice    = "drawing_below_invoice"
	CheckBeyondStages    = "drawing_beyond_stages"
)

// The bank's answers.
const (
	Complying  = "complying"
	Discrepant = "discrepant"
)

// Codes of the rules.
const (
	CodeIndependentReviewRequired = "INDEPENDENT_REVIEW_REQUIRED"
	CodeDiscrepancyOpen           = "DISCREPANCY_OPEN"
)

// Codes maps each code to its category.
var Codes = map[string]kernel.Category{CodeIndependentReviewRequired: kernel.CategoryInvalid, CodeDiscrepancyOpen: kernel.CategoryConflict}

// The documents whose content data compare.
const (
	kindInvoice = "commercial_invoice"
	kindLading  = "bill_of_lading"
)

// Act is who did something, under which authority epoch, when, and why.
type Act = fundrecord.Act

// Collection is a documentary collection: our bank, the bank that presents the documents to the customer, and the tenor of
// the draft when there is one.
type Collection struct {
	RemittingBank  lettercredit.Bank `json:"remitting_bank"`
	CollectingBank lettercredit.Bank `json:"collecting_bank"`
	TenorDays      int               `json:"tenor_days,omitempty"`
	TenorFrom      string            `json:"tenor_from,omitempty"`
}

// States is what a document states that data can compare: an invoice what is payable, a bill of lading the on-board date and
// the ports.
type States struct {
	Currency        string `json:"currency,omitempty"`
	MinorUnits      int    `json:"minor_units,omitempty"`
	PayableMinor    string `json:"payable_minor,omitempty"`
	OnBoard         string `json:"on_board,omitempty"`
	PortOfLoading   string `json:"port_of_loading,omitempty"`
	PortOfDischarge string `json:"port_of_discharge,omitempty"`
}

// Document is a presented document: version Version of FUL's document set, with its number and SHA-256, or EVD source
// SourceID. Replaced says that a correction took its place.
type Document struct {
	Kind      string
	Version   int64
	Number    string
	SHA256    string
	SourceID  string
	Originals int
	Copies    int
	States    States
	Added     Act
	Replaced  bool
}

// Discrepancy is a difference between the documents and what they are presented under: Stated is what the terms say, Found
// what the documents show, and Text what a person or the bank wrote.
type Discrepancy struct {
	No          int
	Code        string
	Source      string
	Stated      string
	Found       string
	Text        string
	Status      string
	Raised      Act
	Resolution  string
	CorrectedOn string
	Evidence    []string
	Resolved    *Act
}

// Response is an answer of the bank.
type Response struct {
	No         int
	Outcome    string
	ReceivedOn string
	Evidence   []string
	Recorded   Act
}

// Handover is how the bank took the documents.
type Handover struct {
	On        string
	Reference string
	Evidence  []string
	Recorded  Act
}

// Undertaking is what the bank, or the customer through it, answered for good. MaturesOn is when an accepted draft or a
// deferred payment falls due.
type Undertaking struct {
	Outcome    string
	AnsweredOn string
	MaturesOn  string
	Evidence   []string
	Recorded   Act
}

// Presentation is the root of STL-AGG-Presentation. LetterID and LetterRevision are the letter of credit and the revision of
// its terms it is presented under, or Collection says how it is collected. ShippedOn is the on-board date of its bill of
// lading, LastDay the last day to present, "" for a collection.
type Presentation struct {
	ID             string
	Instrument     string
	LetterID       string
	LetterRevision int
	Collection     *Collection
	ShipmentID     string
	OrderID        string
	OrderRevision  int64
	Amount         kernel.Money
	Status         string
	Version        int64
	ShippedOn      string
	LastDay        string
	Documents      []Document
	Discrepancies  []Discrepancy
	Responses      []Response
	Handover       *Handover
	Undertaking    *Undertaking
	Cancelled      *Act
	OwnerActor     string
	OwnerTeam      string
	Prepared       Act
}

// Basis is what a presentation is judged against: the terms it is presented under (nil for a collection), what the other
// presentations that stand draw under them and how many they are, and what the order's stages that are paid otherwise come
// to. Today is the day it is judged on.
type Basis struct {
	Terms     *lettercredit.Terms
	Drawn     kernel.Money
	Drawings  int
	Elsewhere kernel.Money
	Today     string
}

func reject(code, path, reason string) *kernel.Rejection {
	return kernel.RejectAs(code, Codes[code], path, reason)
}

func human(by Act) error {
	if !by.By.IsHuman() {
		return kernel.Reject(kernel.CodePermissionDenied, "/", "")
	}
	return nil
}

// Standing reports whether a presentation in status counts as drawn.
func Standing(status string) bool { return status != StatusRefused && status != StatusCancelled }

// Settled reports whether the bank has answered for good or the presentation was withdrawn.
func Settled(status string) bool { return status != StatusPrepared && status != StatusPresented }

// Prepare prepares p, which names what it is presented under, its shipment, order, amount and documents, against b.
// discrepancies are those a person sees.
func Prepare(p Presentation, b Basis, discrepancies []string, by Act, team string) (*Presentation, error) {
	if err := human(by); err != nil {
		return nil, err
	}
	p.Status, p.Version, p.Prepared, p.OwnerActor, p.OwnerTeam = StatusPrepared, 1, by, by.By.ID, team
	for i := range p.Documents {
		p.Documents[i].Added = by
	}
	p.judge(b, b.Today, by)
	for _, text := range discrepancies {
		p.raise(Discrepancy{Code: DiscrepancyOther, Source: SourcePerson, Text: text}, by)
	}
	return &p, nil
}

// Presented returns the document of kind that is presented, or nil.
func (p *Presentation) Presented(kind string) *Document {
	for i := range p.Documents {
		if d := &p.Documents[i]; d.Kind == kind && !d.Replaced {
			return d
		}
	}
	return nil
}

// Open returns how many discrepancies are not settled.
func (p *Presentation) Open() int { return len(p.open()) }

func (p *Presentation) open() []string {
	var out []string
	for _, d := range p.Discrepancies {
		if d.Status == DiscrepancyOpen {
			out = append(out, strconv.Itoa(d.No))
		}
	}
	return out
}

func (p *Presentation) raise(d Discrepancy, by Act) {
	by.Reason = ""
	d.No, d.Status, d.Raised = len(p.Discrepancies)+1, DiscrepancyOpen, by
	p.Discrepancies = append(p.Discrepancies, d)
}

func (d *Discrepancy) resolve(resolution string, evidence []string, by Act) {
	d.Status, d.Resolution, d.Evidence, d.Resolved = DiscrepancyResolved, resolution, evidence, &by
}

// judge states the shipment date and the last day, opens what data prove to differ and has no discrepancy yet, and settles
// as corrected what they no longer prove. on is the day it is prepared or corrected.
func (p *Presentation) judge(b Basis, on string, by Act) {
	p.ShippedOn, p.LastDay = "", ""
	if bl := p.Presented(kindLading); bl != nil {
		p.ShippedOn = bl.States.OnBoard
	}
	if b.Terms != nil {
		p.LastDay = b.Terms.ExpiresOn
		if p.ShippedOn != "" {
			p.LastDay = min(p.LastDay, lettercredit.AddDays(p.ShippedOn, b.Terms.PresentationDays))
		}
	}
	proven := p.prove(b, on)
	for i := range p.Discrepancies {
		d := &p.Discrepancies[i]
		at := slices.IndexFunc(proven, func(x Discrepancy) bool {
			return x.Code == d.Code && x.Stated == d.Stated && x.Found == d.Found && x.Text == d.Text
		})
		switch {
		case d.Source != SourceServer:
		case at >= 0 && d.Resolution != ResolutionCorrected:
			proven = slices.Delete(proven, at, at+1)
		case at < 0 && d.Status == DiscrepancyOpen:
			d.resolve(ResolutionCorrected, nil, by)
			d.CorrectedOn = on
		}
	}
	for _, d := range proven {
		p.raise(d, by)
	}
}

// prove lists what the documents show otherwise than the terms state, and a drawing beyond the invoice.
func (p *Presentation) prove(b Basis, on string) []Discrepancy {
	var out []Discrepancy
	add := func(code, stated, found, text string) {
		out = append(out, Discrepancy{Code: code, Source: SourceServer, Stated: stated, Found: found, Text: text})
	}
	payable := p.payable()
	switch {
	case payable.Currency().IsZero():
	case payable.Currency() != p.Amount.Currency():
		add(DiscrepancyCurrency, p.Amount.Currency().Code(), payable.Currency().Code(), "The invoice is in another currency than the drawing")
		payable = kernel.Money{}
	case p.Amount.Minor().Cmp(payable.Minor()) > 0:
		add(DiscrepancyBeyondInvoice, payable.String(), p.Amount.String(), "More is drawn than the invoice asks")
	}
	t := b.Terms
	if t == nil {
		return out
	}
	for _, need := range t.Documents {
		have := p.Presented(need.Kind)
		switch all := need.Originals + need.Copies; {
		case have == nil:
			add(DiscrepancyMissing, counted(need.Originals, need.Copies), "", "The "+strings.ReplaceAll(need.Kind, "_", " ")+" is missing")
		case have.Originals < need.Originals:
			add(DiscrepancyOriginals, counted(need.Originals, need.Copies), counted(have.Originals, have.Copies), need.Kind)
		case have.Originals+have.Copies < all:
			add(DiscrepancyCopies, counted(need.Originals, need.Copies), counted(have.Originals, have.Copies), need.Kind)
		}
	}
	most := t.Most()
	if !payable.Currency().IsZero() {
		if beyond, err := payable.Sub(b.Elsewhere); err == nil && beyond.Minor().Cmp(most.Minor()) > 0 {
			add(DiscrepancyInvoice, most.String(), payable.String(), "The invoice asks more than the letter of credit and the order's other payment stages carry")
		}
	}
	if drawn, err := b.Drawn.Add(p.Amount); err == nil && drawn.Minor().Cmp(most.Minor()) > 0 {
		add(DiscrepancyBeyondCredit, most.String(), drawn.String(), "The presentations that stand draw more than the letter of credit is for")
	}
	if t.PartialShipments == lettercredit.Prohibited && b.Drawings > 0 {
		add(DiscrepancyPartialShipment, lettercredit.Prohibited, strconv.Itoa(b.Drawings+1)+" drawings", "Another presentation stands under the letter of credit")
	}
	if t.LatestShipment != "" && p.ShippedOn > t.LatestShipment {
		add(DiscrepancyShippedLate, t.LatestShipment, p.ShippedOn, "Shipped on board after the latest shipment date")
	}
	if bl := p.Presented(kindLading); bl != nil {
		for _, port := range []struct{ code, stated, found string }{{DiscrepancyPortOfLoading, t.PortOfLoading, bl.States.PortOfLoading},
			{DiscrepancyPortOfDischarge, t.PortOfDischarge, bl.States.PortOfDischarge}} {
			if port.stated != port.found && lettercredit.UNLocation(port.stated) && lettercredit.UNLocation(port.found) {
				add(port.code, port.stated, port.found, "The bill of lading names another port")
			}
		}
	}
	if on > p.LastDay {
		add(DiscrepancyPresentedLate, p.LastDay, "", "The last day to present has passed")
	}
	return out
}

// payable is what the presented commercial invoice asks, without a currency when none does.
func (p *Presentation) payable() kernel.Money {
	if ci := p.Presented(kindInvoice); ci != nil && ci.States.PayableMinor != "" {
		return lettercredit.Money(ci.States.Currency, ci.States.MinorUnits, ci.States.PayableMinor)
	}
	return kernel.Money{}
}

func counted(originals, copies int) string {
	return strconv.Itoa(originals) + " originals, " + strconv.Itoa(copies) + " copies"
}

// Check is something data do not prove: Code says what, Text what the letter of credit or the invoice states.
type Check struct {
	Code string
	Text string
}

// Stages is what the payment stages of a presentation's order say of the drawing: Elsewhere what those come to that the
// customer pays otherwise, and Left what those paid by the presentation's instrument leave after what the order's presentations
// before it that stand draw.
type Stages struct {
	Elsewhere kernel.Money
	Left      kernel.Money
}

// Checks lists what a person has to compare, which data do not prove: the documents with terms t (nil for a collection), and
// the drawing with the order's payment stages s. A bank pays what is drawn, so nobody else says that it is too little; nor
// that it is more than the customer owes by this instrument, where the letter of credit has room for more. How an advance is
// spread over several shipments data do not say: a drawing is only named when it is beyond both what its own invoice asks
// after the stages paid otherwise and what the stages paid by the instrument leave.
func (p *Presentation) Checks(t *lettercredit.Terms, s Stages) []Check {
	var out []Check
	asked, err := p.payable().Sub(s.Elsewhere)
	invoiced := err == nil && asked.Currency() == p.Amount.Currency()
	if invoiced && p.Amount.Minor().Cmp(asked.Minor()) < 0 {
		out = append(out, Check{CheckBelowInvoice, "The invoice asks " + asked.String() + " beyond the order's other payment stages: " + p.Amount.String() + " is drawn"})
	}
	if s.Left.Currency() == p.Amount.Currency() && p.Amount.Minor().Cmp(s.Left.Minor()) > 0 && (!invoiced || p.Amount.Minor().Cmp(asked.Minor()) > 0) {
		out = append(out, Check{CheckBeyondStages, "The order's payment stages by " + strings.ReplaceAll(p.Instrument, "_", " ") + " leave " + s.Left.String() + ": " +
			p.Amount.String() + " is drawn"})
	}
	if t == nil {
		return out
	}
	for _, d := range t.Documents {
		if d.Wording != "" {
			out = append(out, Check{CheckWording, d.Kind + ": " + d.Wording})
		}
	}
	out = append(out, Check{CheckGoods, t.Goods})
	for _, c := range t.Conditions {
		out = append(out, Check{CheckCondition, c})
	}
	if t.Transhipment == lettercredit.Prohibited {
		out = append(out, Check{CheckTranshipment, lettercredit.Prohibited})
	}
	if p.ShippedOn == "" {
		out = append(out, Check{CheckOnBoardDate, "No presented document states an on-board date: the last day is the expiry"})
	}
	var bl States
	if d := p.Presented(kindLading); d != nil {
		bl = d.States
	}
	for _, port := range []struct{ code, stated, found string }{{CheckPortOfLoading, t.PortOfLoading, bl.PortOfLoading},
		{CheckPortOfDischarge, t.PortOfDischarge, bl.PortOfDischarge}} {
		if port.stated != "" && port.stated != port.found && (!lettercredit.UNLocation(port.stated) || !lettercredit.UNLocation(port.found)) {
			out = append(out, Check{port.code, port.stated})
		}
	}
	if t.PartialShipments == lettercredit.Prohibited && p.Amount.Minor().Cmp(t.Least().Minor()) < 0 {
		out = append(out, Check{CheckDrawingShort, "Partial shipments are prohibited and the drawing is below " + t.Least().String() + ": compare UCP 600 article 30"})
	}
	return out
}

func (p *Presentation) in(states ...string) error {
	if !slices.Contains(states, p.Status) {
		return kernel.Reject(kernel.CodeInvalidState, "/args/presentation_id", "The presentation is "+p.Status)
	}
	return nil
}

func (p *Presentation) settled() error {
	if left := p.open(); len(left) > 0 {
		return reject(CodeDiscrepancyOpen, "/args/presentation_id", "Discrepancies not settled: "+strings.Join(left, ", "))
	}
	return nil
}

// Present records that the bank took the documents. After the last day the presentation is late: a discrepancy, unless that
// was accepted before.
func (p *Presentation) Present(h Handover, by Act) error {
	if err := human(by); err != nil {
		return err
	}
	if err := p.in(StatusPrepared); err != nil {
		return err
	}
	if err := p.settled(); err != nil {
		return err
	}
	if err := lettercredit.Happened(h.On, "/args/presented_on", by.At); err != nil {
		return err
	}
	h.Recorded = by
	p.Status, p.Handover = StatusPresented, &h
	if late := p.LastDay != "" && h.On > p.LastDay; late && !slices.ContainsFunc(p.Discrepancies, func(d Discrepancy) bool {
		return d.Code == DiscrepancyPresentedLate && d.Resolution != ResolutionCorrected
	}) {
		p.raise(Discrepancy{Code: DiscrepancyPresentedLate, Source: SourceServer, Stated: p.LastDay, Text: "Presented after the last day"}, by)
	}
	p.Version++
	return nil
}

// Respond records an answer of the bank: complying settles what is open as accepted by it, discrepant opens each
// discrepancy it names.
func (p *Presentation) Respond(outcome, receivedOn string, discrepancies, evidence []string, by Act) error {
	if err := human(by); err != nil {
		return err
	}
	if err := p.in(StatusPresented); err != nil {
		return err
	}
	if receivedOn < p.Handover.On {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/received_on", "The documents were presented on "+p.Handover.On)
	}
	if err := lettercredit.Happened(receivedOn, "/args/received_on", by.At); err != nil {
		return err
	}
	p.Responses = append(p.Responses, Response{No: len(p.Responses) + 1, Outcome: outcome, ReceivedOn: receivedOn, Evidence: evidence, Recorded: by})
	if outcome == Complying {
		for i := range p.Discrepancies {
			if d := &p.Discrepancies[i]; d.Status == DiscrepancyOpen {
				d.resolve(ResolutionAcceptedByBank, evidence, by)
			}
		}
	}
	for _, text := range discrepancies {
		p.raise(Discrepancy{Code: DiscrepancyBank, Source: SourceBank, Text: text}, by)
	}
	p.Version++
	return nil
}

// Correction is a document that takes the place of the presented one of its kind, or is added, on day On.
type Correction struct {
	Document Document
	On       string
}

// Resolve settles discrepancy no. A correction is judged against b, and has to settle a discrepancy data prove.
func (p *Presentation) Resolve(no int, resolution string, c *Correction, b Basis, evidence []string, by Act) error {
	if err := human(by); err != nil {
		return err
	}
	if err := p.in(StatusPrepared, StatusPresented); err != nil {
		return err
	}
	if no < 1 || no > len(p.Discrepancies) || p.Discrepancies[no-1].Status != DiscrepancyOpen {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/discrepancy", "Discrepancy "+strconv.Itoa(no)+" is not open")
	}
	switch {
	case resolution == ResolutionNotADiscrepancy && p.Discrepancies[no-1].Source == SourceBank:
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/resolution", "The bank raised it: it is corrected, or the bank or the applicant accepts it")
	case resolution == ResolutionNotADiscrepancy && by.By == p.Prepared.By:
		return reject(CodeIndependentReviewRequired, "/args/resolution", "Whoever prepared the presentation does not judge its discrepancies")
	case resolution == ResolutionCorrected:
		if err := p.correct(*c, b, by); err != nil {
			return err
		}
	}
	d := &p.Discrepancies[no-1]
	if resolution == ResolutionCorrected && d.Source == SourceServer && d.Status == DiscrepancyOpen {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/document", "The new document does not settle discrepancy "+strconv.Itoa(no)+" ("+d.Code+")")
	}
	d.resolve(resolution, evidence, by)
	if c != nil {
		d.CorrectedOn = c.On
	}
	p.Version++
	return nil
}

func (p *Presentation) correct(c Correction, b Basis, by Act) error {
	if err := lettercredit.Happened(c.On, "/args/corrected_on", by.At); err != nil {
		return err
	}
	if p.Handover != nil && c.On < p.Handover.On {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/corrected_on", "The documents were presented on "+p.Handover.On)
	}
	if old := p.Presented(c.Document.Kind); old != nil {
		if old.Version == c.Document.Version && old.SourceID == c.Document.SourceID && old.Originals == c.Document.Originals && old.Copies == c.Document.Copies {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/document", "That document is the one presented")
		}
		old.Replaced = true
	}
	c.Document.Added = by
	p.Documents = append(p.Documents, c.Document)
	p.judge(b, c.On, by)
	if p.LastDay != "" && c.On > p.LastDay {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/corrected_on", "The last day to present was "+p.LastDay)
	}
	return nil
}

// answers are the undertakings a presentation can get: under a letter of credit by how it is available, in a collection by
// what the documents are handed over against.
func (p *Presentation) answers(t *lettercredit.Terms) []string {
	switch {
	case p.Instrument == orderaccount.InstrumentDocumentsAgainstPayment:
		return []string{StatusHonoured, StatusRefused}
	case p.Instrument == orderaccount.InstrumentDocumentsAgainstAcceptance:
		return []string{StatusAccepted, StatusRefused}
	case t.AvailableBy == lettercredit.Acceptance:
		return []string{StatusAccepted, StatusRefused}
	case t.AvailableBy == lettercredit.DeferredPayment:
		return []string{StatusDeferred, StatusRefused}
	case t.AvailableBy == lettercredit.Negotiation:
		return []string{StatusHonoured, StatusAccepted, StatusRefused}
	}
	return []string{StatusHonoured, StatusRefused}
}

// Undertake records what the bank or the customer answered for good, under terms t (nil for a collection).
func (p *Presentation) Undertake(u Undertaking, t *lettercredit.Terms, by Act) error {
	if err := human(by); err != nil {
		return err
	}
	if err := p.in(StatusPresented); err != nil {
		return err
	}
	if can := p.answers(t); !slices.Contains(can, u.Outcome) {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/outcome", "What it is presented under is "+strings.Join(can, " or "))
	}
	if u.Outcome != StatusRefused {
		if err := p.settled(); err != nil {
			return err
		}
	}
	switch {
	case u.AnsweredOn < p.Handover.On:
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/answered_on", "The documents were presented on "+p.Handover.On)
	case u.MaturesOn != "" && u.MaturesOn < u.AnsweredOn:
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/matures_on", "It falls due before it was given")
	}
	if err := lettercredit.Happened(u.AnsweredOn, "/args/answered_on", by.At); err != nil {
		return err
	}
	u.Recorded = by
	p.Status, p.Undertaking = u.Outcome, &u
	p.Version++
	return nil
}

// Cancel withdraws the presentation for by's reason.
func (p *Presentation) Cancel(by Act) error {
	if err := human(by); err != nil {
		return err
	}
	if err := p.in(StatusPrepared, StatusPresented); err != nil {
		return err
	}
	p.Status, p.Cancelled = StatusCancelled, &by
	p.Version++
	return nil
}
