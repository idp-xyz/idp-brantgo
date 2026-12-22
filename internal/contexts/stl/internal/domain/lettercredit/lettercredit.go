// Package lettercredit holds the rules of STL's letter of credit (信用证; tactical model STL-AGG-LetterOfCredit,
// SM-STL-LETTER-OF-CREDIT, STL-INV-019, STL-INV-020; WBS S8-01) as the exporter keeps it: the customer has its bank issue it,
// our bank advises it, we compare it with the orders it is to pay for, ask the customer for amendments, accept it and present
// documents under it (package presentation). NOT VERIFIED: no bank, no SWIFT message and no expert on UCP 600 has checked
// these rules.
//
// A letter of credit is received, then accepted, then closed; or received, then closed. Its terms are kept in revisions that
// never change: the terms as advised, and the terms as each amendment leaves them. A revision counts only once we accept it,
// whole or not at all (UCP 600 article 10 c): until then the revision before it stays in force, and what is ours to ship
// under is the accepted revision alone. A later amendment may stand on one we have not decided; rejecting it brings the one
// before back.
//
// A review compares the revision that waits — or, when none does, the accepted one — with the orders as they are now
// (Compare). What it finds stays open until a review no longer finds it, or whoever accepts waives it with a reason: for the
// revision accepted, not for an amendment that leaves it as it is. What a person found stays open until a person clears it.
// STL-INV-020: a revision is accepted by someone who did not record it, after a review of it that still holds, with no
// difference open that has to be amended.
package lettercredit

import (
	"slices"
	"strconv"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// States of a letter of credit (SM-STL-LETTER-OF-CREDIT).
const (
	StatusReceived = "received"
	StatusAccepted = "accepted"
	StatusClosed   = "closed"
)

// Kinds and states of a revision of the terms. A superseded one was replaced by a later one before or when that was accepted.
const (
	KindIssue     = "issue"
	KindAmendment = "amendment"

	RevisionReceived   = "received"
	RevisionAccepted   = "accepted"
	RevisionRejected   = "rejected"
	RevisionSuperseded = "superseded"
)

// Where the amendment of a letter of credit stands: none asked for or waiting, asked for and not received, or received and not
// decided.
const (
	AmendmentNone      = ""
	AmendmentRequested = "requested"
	AmendmentReceived  = "received"
)

// Who found a difference, and what became of it.
const (
	SourceServer = "server"
	SourcePerson = "person"

	FindingOpen    = "open"
	FindingCleared = "cleared"
	FindingWaived  = "waived"
)

// Why a letter of credit was closed.
const (
	OutcomeUsedUp    = "used_up"
	OutcomeExpired   = "expired"
	OutcomeCancelled = "cancelled"
)

// Codes of the rules.
const (
	CodeIndependentReviewRequired = "INDEPENDENT_REVIEW_REQUIRED"
	CodeReferenceStale            = "REFERENCE_STALE"
	CodeFindingsOpen              = "LETTER_OF_CREDIT_FINDINGS_OPEN"
)

// Codes maps each code to its category.
var Codes = map[string]kernel.Category{CodeIndependentReviewRequired: kernel.CategoryInvalid, CodeReferenceStale: kernel.CategoryConflict,
	CodeFindingsOpen: kernel.CategoryConflict}

func reject(code, path, reason string) *kernel.Rejection {
	return kernel.RejectAs(code, Codes[code], path, reason)
}

// Act is who did something, under which authority epoch, when, and why.
type Act = fundrecord.Act

// Revision is one state of the terms: the letter of credit as it was issued or as amendment AmendmentNo leaves it, received on
// ReceivedOn. Hash is the SHA-256 of the terms.
type Revision struct {
	No          int
	Kind        string
	AmendmentNo int
	ReceivedOn  string
	Terms       Terms
	Hash        string
	Evidence    []string
	Status      string
	Recorded    Act
	Decided     *Act
}

// Finding is a difference between the terms and an order a review found, or a person did: in which revision, and what became
// of it.
type Finding struct {
	No       int
	Revision int
	Source   string
	Difference
	Status  string
	Found   Act
	Settled *Act
}

// Basis is an order revision a review compared, and what its stages by letter of credit needed.
type Basis struct {
	OrderID       string `json:"order_id"`
	OrderRevision int64  `json:"order_revision"`
	OrderHash     string `json:"order_hash"`
	NeededMinor   string `json:"needed_minor"`
}

// Review is one comparison of revision Revision with the orders of Orders.
type Review struct {
	No       int
	Revision int
	Orders   []Basis
	Reviewed Act
}

// Request is an amendment we asked the customer for: the findings it is to settle and the text sent. Answered is the revision
// received next, 0 while none was.
type Request struct {
	No        int
	Revision  int
	Findings  []int
	Text      string
	Requested Act
	Answered  int
}

// Closing is how a letter of credit ended, and what of its amount was not drawn.
type Closing struct {
	Outcome  string
	Unused   kernel.Money
	Evidence []string
	Closed   Act
}

// Letter is the root of STL-AGG-LetterOfCredit.
type Letter struct {
	ID         string
	Status     string
	Version    int64
	Revisions  []Revision
	Findings   []Finding
	Reviews    []Review
	Requests   []Request
	Closing    *Closing
	OwnerActor string
	OwnerTeam  string
}

// Record records the letter of credit id as its bank advised it.
func Record(id string, terms Terms, receivedOn string, evidence []string, by Act, team string) (*Letter, error) {
	l := &Letter{ID: id, Status: StatusReceived, Version: 1, OwnerActor: by.By.ID, OwnerTeam: team}
	return l, l.add(KindIssue, 0, terms, receivedOn, evidence, by)
}

func (l *Letter) add(kind string, amendment int, terms Terms, receivedOn string, evidence []string, by Act) error {
	if err := human(by); err != nil {
		return err
	}
	if err := terms.check(); err != nil {
		return err
	}
	if receivedOn < terms.IssuedOn {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/received_on", "The letter of credit was issued on "+terms.IssuedOn)
	}
	if err := Happened(receivedOn, "/args/received_on", by.At); err != nil {
		return err
	}
	l.Revisions = append(l.Revisions, Revision{No: len(l.Revisions) + 1, Kind: kind, AmendmentNo: amendment, ReceivedOn: receivedOn, Terms: terms,
		Hash: terms.hash(), Evidence: evidence, Status: RevisionReceived, Recorded: by})
	return nil
}

func human(by Act) error {
	if !by.By.IsHuman() {
		return kernel.Reject(kernel.CodePermissionDenied, "/", "")
	}
	return nil
}

func (l *Letter) standing() error {
	if l.Status == StatusClosed {
		return kernel.Reject(kernel.CodeInvalidState, "/args/letter_of_credit_id", "The letter of credit is closed")
	}
	return nil
}

// Waiting returns the last revision received and not decided, or nil: the one a review compares and an acceptance is about.
func (l *Letter) Waiting() *Revision {
	for i := len(l.Revisions) - 1; i >= 0; i-- {
		if l.Revisions[i].Status == RevisionReceived {
			return &l.Revisions[i]
		}
	}
	return nil
}

// InForce returns the accepted revision, or nil.
func (l *Letter) InForce() *Revision {
	i := slices.IndexFunc(l.Revisions, func(r Revision) bool { return r.Status == RevisionAccepted })
	if i < 0 {
		return nil
	}
	return &l.Revisions[i]
}

// Current returns the revision that waits, else the accepted one.
func (l *Letter) Current() *Revision {
	if r := l.Waiting(); r != nil {
		return r
	}
	return l.InForce()
}

// Counts returns the revision the letter of credit stands on: the accepted one, else the one that waits.
func (l *Letter) Counts() *Revision {
	if r := l.InForce(); r != nil {
		return r
	}
	return l.Waiting()
}

// Amendment says where the amendment of the letter of credit stands.
func (l *Letter) Amendment() string {
	if r := l.Waiting(); r != nil && r.Kind == KindAmendment {
		return AmendmentReceived
	}
	if slices.ContainsFunc(l.Requests, func(r Request) bool { return r.Answered == 0 }) {
		return AmendmentRequested
	}
	return AmendmentNone
}

// Replace records the letter of credit again, as whoever recorded it wrongly corrects it: until we accepted it.
func (l *Letter) Replace(terms Terms, receivedOn string, evidence []string, by Act) error {
	if err := l.standing(); err != nil {
		return err
	}
	if l.Status != StatusReceived {
		return kernel.Reject(kernel.CodeInvalidState, "/args/letter_of_credit_id", "The letter of credit is accepted: record its amendment")
	}
	if err := l.add(KindIssue, 0, terms, receivedOn, evidence, by); err != nil {
		return err
	}
	l.supersede(len(l.Revisions))
	l.Version++
	return nil
}

// supersede ends every revision that stands besides revision no.
func (l *Letter) supersede(no int) {
	for i := range l.Revisions {
		if r := &l.Revisions[i]; r.No != no && (r.Status == RevisionReceived || r.Status == RevisionAccepted) {
			r.Status = RevisionSuperseded
		}
	}
}

// RecordAmendment records the terms as amendment number no leaves them: the number, the issuing bank and the currency stay. The
// bank numbers the amendments of a letter of credit upwards; the last one recorded again before we decided on it replaces what
// was recorded of it.
func (l *Letter) RecordAmendment(no int, terms Terms, receivedOn string, evidence []string, by Act) error {
	if err := l.standing(); err != nil {
		return err
	}
	last := 0
	for _, r := range l.Revisions {
		last = max(last, r.AmendmentNo)
	}
	again := l.Amendment() == AmendmentReceived && no == last
	if no <= last && !again {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/amendment_no", "Amendment "+strconv.Itoa(last)+" is recorded already")
	}
	was := l.Current().Terms
	for _, stays := range []struct{ path, now, was string }{{"number", terms.Number, was.Number}, {"issuing_bank/bic", terms.IssuingBank.BIC, was.IssuingBank.BIC},
		{"currency", terms.Currency, was.Currency}} {
		if stays.now != stays.was {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/terms/"+stays.path, "An amendment leaves "+stays.was+" as it is: another is another letter of credit")
		}
	}
	before := l.Current().No
	if err := l.add(KindAmendment, no, terms, receivedOn, evidence, by); err != nil {
		return err
	}
	if again {
		l.Revisions[before-1].Status = RevisionSuperseded
	}
	for i := range l.Requests {
		if l.Requests[i].Answered == 0 {
			l.Requests[i].Answered = len(l.Revisions)
		}
	}
	l.Version++
	return nil
}

// Added is a difference a person found; OrderID is "" when it is about the terms themselves.
type Added struct {
	OrderID   string
	MustAmend bool
	Text      string
}

// Settled says, with a reason, that a finding no longer stands or is waived.
type Settled struct {
	Finding int
	Reason  string
}

// Review compares the current revision with orders, the orders it covers as they are now. A difference found before and still
// there stays the finding it is, and one waived when the revision was accepted stays waived; one no longer there is cleared. A
// person adds findings and clears those a person made.
func (l *Letter) Review(orders []Order, added []Added, cleared []Settled, by Act) error {
	if err := human(by); err != nil {
		return err
	}
	if err := l.standing(); err != nil {
		return err
	}
	r := l.Current()
	for i, s := range cleared {
		f := l.finding(s.Finding)
		if f == nil || f.Status != FindingOpen || f.Source != SourcePerson {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/cleared/"+strconv.Itoa(i)+"/finding", "Finding "+strconv.Itoa(s.Finding)+
				" is no open finding of a person")
		}
		f.settle(FindingCleared, by, s.Reason)
	}
	for i, a := range added {
		if _, ok := r.Terms.Covered(a.OrderID); a.OrderID != "" && !ok {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/findings/"+strconv.Itoa(i)+"/order_id", "The letter of credit does not cover the order")
		}
	}
	found := Compare(r.Terms, orders)
	for i := range l.Findings {
		f := &l.Findings[i]
		waived := f.Status == FindingWaived && r.Decided != nil && f.Settled.At.Equal(r.Decided.At)
		if f.Source != SourceServer || (f.Status != FindingOpen && !waived) {
			continue
		}
		if at := slices.Index(found, f.Difference); at >= 0 {
			found = slices.Delete(found, at, at+1)
		} else if !waived {
			f.settle(FindingCleared, by, "")
		}
	}
	for _, d := range found {
		l.find(r.No, SourceServer, d, by)
	}
	for _, a := range added {
		l.find(r.No, SourcePerson, Difference{Code: FindingOther, OrderID: a.OrderID, MustAmend: a.MustAmend, Text: a.Text}, by)
	}
	review := Review{No: len(l.Reviews) + 1, Revision: r.No, Reviewed: by}
	for _, o := range orders {
		review.Orders = append(review.Orders, Basis{OrderID: o.ID, OrderRevision: o.Revision, OrderHash: o.Hash, NeededMinor: o.Needed.MinorString()})
	}
	l.Reviews = append(l.Reviews, review)
	l.Version++
	return nil
}

func (l *Letter) find(revision int, source string, d Difference, by Act) {
	l.Findings = append(l.Findings, Finding{No: len(l.Findings) + 1, Revision: revision, Source: source, Difference: d, Status: FindingOpen, Found: by})
}

func (l *Letter) finding(no int) *Finding {
	if no < 1 || no > len(l.Findings) {
		return nil
	}
	return &l.Findings[no-1]
}

func (f *Finding) settle(status string, by Act, reason string) {
	by.Reason = reason
	f.Status, f.Settled = status, &by
}

// Open returns the numbers of the open findings that have to be amended.
func (l *Letter) Open() []int {
	var out []int
	for _, f := range l.Findings {
		if f.Status == FindingOpen && f.MustAmend {
			out = append(out, f.No)
		}
	}
	return out
}

// RequestAmendment asks the customer to have the letter of credit amended: findings are the open findings it is to settle,
// text what was sent.
func (l *Letter) RequestAmendment(findings []int, text string, by Act) error {
	if err := human(by); err != nil {
		return err
	}
	if err := l.standing(); err != nil {
		return err
	}
	for i, no := range findings {
		if f := l.finding(no); f == nil || f.Status != FindingOpen {
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/findings/"+strconv.Itoa(i), "Finding "+strconv.Itoa(no)+" is not open")
		}
	}
	l.Requests = append(l.Requests, Request{No: len(l.Requests) + 1, Revision: l.Current().No, Findings: findings, Text: text, Requested: by})
	l.Version++
	return nil
}

// Accept accepts the revision that waits (STL-INV-020), on orders as they are now: whoever recorded it does not accept it, its
// last review still finds what has to be amended, and waivers name every such finding with a reason. A letter of credit in
// another currency than an order's is not waived: it pays for nothing of the order, and only a new one does.
func (l *Letter) Accept(orders []Order, waivers []Settled, by Act) error {
	if err := human(by); err != nil {
		return err
	}
	if err := l.standing(); err != nil {
		return err
	}
	r := l.Waiting()
	switch {
	case r == nil:
		return kernel.Reject(kernel.CodeInvalidState, "/args/letter_of_credit_id", "Nothing waits for acceptance")
	case r.Recorded.By == by.By:
		return reject(CodeIndependentReviewRequired, "/args/letter_of_credit_id", "Whoever recorded revision "+strconv.Itoa(r.No)+" does not accept it")
	case len(l.Reviews) == 0 || l.Reviews[len(l.Reviews)-1].Revision != r.No:
		return kernel.Reject(kernel.CodeInvalidState, "/args/letter_of_credit_id", "Review revision "+strconv.Itoa(r.No)+" first")
	}
	for _, d := range Compare(r.Terms, orders) {
		if d.MustAmend && !slices.ContainsFunc(l.Findings, func(f Finding) bool { return f.Status == FindingOpen && f.Difference == d }) {
			return reject(CodeReferenceStale, "/args/letter_of_credit_id", "What the review compared has changed ("+d.Code+" of order "+d.OrderID+"): review it again")
		}
	}
	for i, w := range waivers {
		path := "/args/waivers/" + strconv.Itoa(i) + "/finding"
		f := l.finding(w.Finding)
		switch {
		case f == nil || f.Status != FindingOpen || !f.MustAmend:
			return kernel.Reject(kernel.CodeInvalidKnownValue, path, "Finding "+strconv.Itoa(w.Finding)+" is not open for a waiver")
		case f.Code == FindingCurrency:
			return kernel.Reject(kernel.CodeInvalidKnownValue, path, "A letter of credit in another currency pays for nothing of the order: a new one has to be issued")
		}
		f.settle(FindingWaived, by, w.Reason)
	}
	if left := l.Open(); len(left) > 0 {
		return reject(CodeFindingsOpen, "/args/waivers", "Findings to be amended or waived with a reason: "+numbers(left))
	}
	r.Status, r.Decided = RevisionAccepted, &by
	l.supersede(r.No)
	l.Status = StatusAccepted
	l.Version++
	return nil
}

// RejectAmendment rejects the amendment that waits, for by's reason: the revision before it counts, and what was found in the
// rejected terms is cleared.
func (l *Letter) RejectAmendment(by Act) error {
	if err := human(by); err != nil {
		return err
	}
	if err := l.standing(); err != nil {
		return err
	}
	r := l.Waiting()
	if r == nil || r.Kind != KindAmendment {
		return kernel.Reject(kernel.CodeInvalidState, "/args/letter_of_credit_id", "No amendment waits for a decision")
	}
	r.Status, r.Decided = RevisionRejected, &by
	for i := range l.Findings {
		if f := &l.Findings[i]; f.Status == FindingOpen && f.Revision == r.No {
			f.settle(FindingCleared, by, by.Reason)
		}
	}
	l.Version++
	return nil
}

// Close ends the letter of credit for by's reason, drawn being what was drawn under it and today the day: used up (something
// was drawn), expired (its expiry has passed) or cancelled (the banks and we agreed, on evidence).
func (l *Letter) Close(outcome string, drawn kernel.Money, today string, evidence []string, by Act) error {
	if err := human(by); err != nil {
		return err
	}
	if err := l.standing(); err != nil {
		return err
	}
	r := l.Counts()
	switch {
	case outcome == OutcomeUsedUp && drawn.Sign() <= 0:
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/outcome", "Nothing was drawn under the letter of credit")
	case outcome == OutcomeExpired && today <= r.Terms.ExpiresOn:
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/outcome", "The letter of credit expires on "+r.Terms.ExpiresOn)
	case outcome == OutcomeCancelled && len(evidence) == 0:
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/evidence_ids", "Cite the agreement to cancel it (UCP 600 article 10 a)")
	}
	unused, err := r.Terms.Amount().Sub(drawn)
	if err != nil {
		return err
	}
	if unused.Sign() < 0 { // the plus tolerance was drawn on
		unused = r.Terms.money("0")
	}
	l.Status, l.Closing = StatusClosed, &Closing{Outcome: outcome, Unused: unused, Evidence: evidence, Closed: by}
	l.Version++
	return nil
}
