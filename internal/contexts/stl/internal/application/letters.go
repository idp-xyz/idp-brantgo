package application

import (
	"context"
	"slices"
	"strconv"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	lc "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/lettercredit"
	oa "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/orderaccount"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Letters of credit (WBS S8-01; tactical model STL-AGG-LetterOfCredit, SM-STL-LETTER-OF-CREDIT; api/letterofcredit.go; the
// rules are domain package lettercredit's). What a command names upstream — the applicant (PTY), the currency (POL), the
// covered orders (TRD, R32) with their shipments (FUL, R30) and the evidence (EVD) — is read before STL's transaction,
// without a lock. The transaction locks the letter of credit FOR UPDATE, as every command on a presentation under it does
// first; PaymentConditionGuard v2 locks it FOR SHARE.

// moveLetter runs a command on a letter of credit. read asks upstream before the transaction, and what it refuses is
// answered once the letter of credit is found, seen and at its version. move changes the letter of credit, which is nil when
// letter_of_credit.record records it new, and answers with the revision the command is about and its event.
type moveLetter struct {
	s       Service
	id      string
	version int64
	reason  string
	read    func(ctx context.Context) error
	move    func(ctx context.Context, exec bentopg.Executor, l *lc.Letter, d authorization.Decision, by lc.Act) (*lc.Letter, letterEvent, error)
	refusal error
	letter  *lc.Letter
}

// letterEvent is an event of a letter of credit: its type, the revision it is about and its own fields.
type letterEvent struct {
	event    string
	revision int
	fields   map[string]any
}

func (h *moveLetter) Prepare(ctx context.Context) error {
	if h.read == nil {
		return nil
	}
	h.refusal = h.read(ctx)
	return passed(h.refusal)
}

func (h *moveLetter) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.letter, err = postgres.LoadLetter(ctx, exec, scope(ctx), h.id, true)
	return err
}

func (h *moveLetter) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	now, from := kernel.Instant(h.s.Clock.Now()), int64(0)
	if h.letter != nil {
		from = h.letter.Version
		if ok, err := seesLetter(ctx, exec, d, h.letter); err != nil || (!ok && h.version > 0) {
			if err == nil {
				err = kernel.Reject(kernel.CodeNotFound, "/args/letter_of_credit_id", "")
			}
			return action.Outcome{}, err
		}
	} else if h.version > 0 {
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/letter_of_credit_id", "")
	}
	if from != h.version {
		return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	}
	if h.refusal != nil {
		return action.Outcome{}, h.refusal
	}
	l, e, err := h.move(ctx, exec, h.letter, d, fundAct(d, now, h.reason))
	if err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.SaveLetter(ctx, exec, scope(ctx), l, from, now); err != nil {
		return action.Outcome{}, err
	}
	fields := map[string]any{"letter_of_credit_id": l.ID, "revision": e.revision, "order_ids": orderIDs(l.Revisions[e.revision-1].Terms)}
	for name, v := range e.fields {
		fields[name] = v
	}
	return action.Outcome{ObjectID: l.ID, RowVersion: l.Version, Status: l.Status, Events: []action.Event{{Type: e.event, AggregateType: "LetterOfCredit",
		AggregateID: l.ID, AggregateVersion: l.Version, Fields: fields}}}, nil
}

func (s Service) moveLetter(ctx context.Context, name, key string, cmd api.Command, valid error, h *moveLetter) (api.Receipt, error) {
	h.s = s
	return s.run(ctx, action.Command{Name: name, IdempotencyKey: key, ObjectID: h.id, Reason: h.reason}, cmd, valid, h)
}

func orderIDs(t lc.Terms) []string {
	out := make([]string, len(t.Orders))
	for i, o := range t.Orders {
		out[i] = o.OrderID
	}
	return out
}

// seesLetter reports whether d sees l: whoever recorded it and their team, and whoever sees the account of every order any of
// its revisions covers.
func seesLetter(ctx context.Context, exec bentopg.Executor, d authorization.Decision, l *lc.Letter) (bool, error) {
	if d.Sees(l.OwnerActor, l.OwnerTeam) {
		return true, nil
	}
	var orders []string
	for _, r := range l.Revisions {
		orders = append(orders, orderIDs(r.Terms)...)
	}
	slices.Sort(orders)
	return postgres.SeesOrders(ctx, exec, scope(ctx), listquery.SightOf(d, nil, 0), slices.Compact(orders))
}

// termsOf states a command's terms as the rules keep them, in the currency POL defines.
func termsOf(t api.LetterTerms, c kernel.Currency) lc.Terms {
	out := lc.Terms{Number: t.Number, Form: t.Form, IssuingBank: lc.Bank(t.IssuingBank), AdvisingBank: lc.Bank(t.AdvisingBank), ApplicantID: t.ApplicantID,
		Currency: c.Code(), MinorUnits: c.MinorUnits(), AmountMinor: t.AmountMinor, TolerancePlus: t.TolerancePlusPercent, ToleranceMinus: t.ToleranceMinusPercent,
		AvailableBy: t.AvailableBy, TenorDays: t.TenorDays, TenorFrom: t.TenorFrom, IssuedOn: t.IssuedOn, LatestShipment: t.LatestShipmentOn,
		ExpiresOn: t.ExpiresOn, ExpiryPlace: t.ExpiryPlace, PresentationDays: t.PresentationDays, PresentationStated: t.PresentationDays > 0,
		PartialShipments: t.PartialShipments, Transhipment: t.Transhipment, PortOfLoading: t.PortOfLoading, PortOfDischarge: t.PortOfDischarge,
		Incoterm: t.Incoterm, Goods: t.GoodsDescription, Conditions: append([]string{}, t.AdditionalConditions...)}
	if !out.PresentationStated {
		out.PresentationDays = lc.SilentPresentationDays
	}
	for _, d := range t.Documents {
		out.Documents = append(out.Documents, lc.RequiredDocument(d))
	}
	for _, o := range t.Orders {
		out.Orders = append(out.Orders, lc.Cover(o))
	}
	return out
}

// letterFacts are what a command that records terms names upstream.
type letterFacts struct{ terms lc.Terms }

// read asks POL for the currency, PTY for the applicant, TRD for the orders and EVD for the evidence.
func (f *letterFacts) read(ctx context.Context, s Service, t api.LetterTerms, evidence []string) error {
	currency, err := s.currencyOf(ctx, t.Currency, "/args/terms/currency")
	if err != nil {
		return err
	}
	f.terms = termsOf(t, currency)
	parties, err := s.Upstream.Parties.ResolveParties(ctx, ptyapi.Resolve{PartyIDs: []string{t.ApplicantID}})
	if err != nil {
		return err
	}
	if p, ok := parties.Parties[t.ApplicantID]; !ok || p.Status != ptyapi.StatusConfirmed {
		return kernel.Reject(kernel.CodeReferenceInvalid, "/args/terms/applicant_id", "PTY shows no such confirmed party")
	}
	orders, err := s.Upstream.Orders.ResolveOrders(ctx, orderIDs(f.terms))
	if err != nil {
		return err
	}
	for i, o := range f.terms.Orders {
		if _, ok := orders[o.OrderID]; !ok {
			return kernel.Reject(kernel.CodeReferenceInvalid, "/args/terms/orders/"+strconv.Itoa(i)+"/order_id", "TRD shows no such order")
		}
	}
	found, err := s.resolveEvidence(ctx, evidence)
	if err != nil {
		return err
	}
	return evidenceFound(found, evidence, "/args/evidence_ids")
}

// unused refuses terms whose number another standing letter of credit of the bank has.
func (f *letterFacts) unused(ctx context.Context, exec bentopg.Executor, id string) error {
	other, err := postgres.LetterOfNumber(ctx, exec, scope(ctx), f.terms.IssuingBank.BIC, f.terms.Number)
	if err != nil || other == "" || other == id {
		return err
	}
	return api.Reject(api.CodeBusinessKeyConflict, "/args/terms/number", "Letter of credit "+other+" stands with this number of the bank")
}

// RecordLetterOfCredit runs letter_of_credit.record.
func (s Service) RecordLetterOfCredit(ctx context.Context, cmd api.RecordLetterOfCredit) (api.Receipt, error) {
	var f letterFacts
	return s.moveLetter(ctx, api.CommandRecordLetterOfCredit, cmd.IdempotencyKey, cmd, cmd.Validate(), &moveLetter{id: cmd.LetterOfCreditID,
		version: cmd.ExpectedVersion, read: func(ctx context.Context) error { return f.read(ctx, s, cmd.Terms, cmd.EvidenceIDs) },
		move: func(ctx context.Context, exec bentopg.Executor, l *lc.Letter, d authorization.Decision, by lc.Act) (*lc.Letter, letterEvent, error) {
			err := f.unused(ctx, exec, cmd.LetterOfCreditID)
			if err == nil && l == nil {
				l, err = lc.Record(cmd.LetterOfCreditID, f.terms, cmd.ReceivedOn, cmd.EvidenceIDs, by, d.Team)
			} else if err == nil {
				err = l.Replace(f.terms, cmd.ReceivedOn, cmd.EvidenceIDs, by)
			}
			if err != nil {
				return nil, letterEvent{}, err
			}
			return l, letterEvent{event: api.EventLetterOfCreditRecorded, revision: len(l.Revisions)}, nil
		}})
}

// RecordLetterAmendment runs letter_of_credit.record_amendment.
func (s Service) RecordLetterAmendment(ctx context.Context, cmd api.RecordLetterAmendment) (api.Receipt, error) {
	var f letterFacts
	return s.moveLetter(ctx, api.CommandRecordLetterAmendment, cmd.IdempotencyKey, cmd, cmd.Validate(), &moveLetter{id: cmd.LetterOfCreditID,
		version: cmd.ExpectedVersion, read: func(ctx context.Context) error { return f.read(ctx, s, cmd.Terms, cmd.EvidenceIDs) },
		move: func(_ context.Context, _ bentopg.Executor, l *lc.Letter, _ authorization.Decision, by lc.Act) (*lc.Letter, letterEvent, error) {
			err := l.RecordAmendment(cmd.AmendmentNo, f.terms, cmd.ReceivedOn, cmd.EvidenceIDs, by)
			return l, letterEvent{event: api.EventLetterOfCreditAmended, revision: len(l.Revisions), fields: map[string]any{"amendment_no": cmd.AmendmentNo}}, err
		}})
}

// coveredOrders are the orders of a letter of credit as they were read before the transaction, for the comparison.
type coveredOrders struct {
	version int64 // of the letter of credit that named them
	orders  map[string]lc.Order
}

// read reads which orders the current terms of letter of credit id cover, and then what TRD and FUL say of them.
func (c *coveredOrders) read(ctx context.Context, s Service, id string) error {
	var ids []string
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		l, err := postgres.LoadLetter(ctx, exec, scope(ctx), id, false)
		if err == nil && l != nil {
			c.version, ids = l.Version, orderIDs(l.Current().Terms)
		}
		return err
	})
	if err != nil || len(ids) == 0 {
		return err
	}
	if c.orders, err = s.ordersForLetter(ctx, ids); err != nil {
		return err
	}
	for _, id := range ids {
		if _, ok := c.orders[id]; !ok {
			return kernel.Reject(kernel.CodeReferenceInvalid, "/args/letter_of_credit_id", "TRD shows no order "+id+
				" as it stands: whoever compares a letter of credit sees every order it covers")
		}
	}
	return nil
}

// of returns the orders letter of credit l covers, as its current terms name them.
func (c *coveredOrders) of(ctx context.Context, exec bentopg.Executor, l *lc.Letter) ([]lc.Order, error) {
	if c.version != l.Version { // its terms may cover other orders than those read
		return nil, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	}
	t := l.Current().Terms
	given, err := postgres.OtherLetters(ctx, exec, scope(ctx), l.ID, orderIDs(t))
	if err != nil {
		return nil, err
	}
	return withOthers(t, c.orders, given)
}

// withOthers returns those of orders that terms t cover, in their order, each with what other letters of credit give it.
func withOthers(t lc.Terms, orders map[string]lc.Order, given []postgres.Given) ([]lc.Order, error) {
	var out []lc.Order
	for _, id := range orderIDs(t) {
		o, ok := orders[id]
		if !ok {
			continue
		}
		for _, g := range given {
			if currency := o.Needed.Currency(); g.OrderID == id && g.Currency == currency.Code() {
				m, err := kernel.ParseMinor(currency, g.Minor)
				if err != nil {
					return nil, err
				}
				if o.Other, err = o.Other.Add(m); err != nil {
					return nil, err
				}
			}
		}
		out = append(out, o)
	}
	return out, nil
}

// ordersForLetter asks TRD for orders ids at their current revision and FUL for their shipments, and states of each what the
// comparison needs, but what other letters of credit give it. An order TRD does not show intact is absent.
func (s Service) ordersForLetter(ctx context.Context, ids []string) (map[string]lc.Order, error) {
	found, err := s.Upstream.Orders.ResolveOrders(ctx, ids)
	if err != nil {
		return nil, err
	}
	refs := map[string]polapi.ConfigRef{}
	for id, o := range found {
		if o.Code == "" {
			refs[id] = polapi.ConfigRef{Kind: polapi.KindCurrency, ConfigID: o.Currency.ID, Revision: o.Currency.Revision}
		}
	}
	currencies, err := s.resolveConfigs(ctx, s.Clock.Now(), refs)
	if err != nil {
		return nil, err
	}
	shipments, _, err := s.orderShipments(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]lc.Order{}
	for id := range refs {
		c := currencies[id].Data.Currency
		if c == nil {
			continue
		}
		currency, err := kernel.NewCurrency(c.Code, c.MinorUnits)
		if err != nil {
			return nil, err
		}
		o := found[id]
		stages, err := stagesOf(o.Stages, currency)
		if err != nil {
			return nil, err
		}
		x := lc.Order{ID: id, Revision: o.Binding.OrderRevision, Hash: o.Binding.OrderHash, Status: o.Status, Ended: o.Ended != "", CustomerID: o.CustomerID,
			Needed: zeroIn(currency), Other: zeroIn(currency), Incoterm: o.Incoterm, Place: o.NamedPlace}
		for _, st := range stages {
			if st.Instrument == oa.InstrumentLetterOfCredit {
				if x.Needed, err = x.Needed.Add(st.Amount); err != nil {
					return nil, err
				}
			}
		}
		x.ShipBy, x.Promise = promised(o.Delivery)
		var standing []string
		for _, l := range shipments[id] {
			if l.Status != "cancelled" && !slices.Contains(standing, l.ShipmentID) {
				standing = append(standing, l.ShipmentID)
			}
		}
		x.Shipments = len(standing)
		out[id] = x
	}
	return out, nil
}

// promised is the day the goods are promised to be ready or handed over, or in words what is promised instead.
func promised(d OrderDelivery) (day, promise string) {
	if d.Date != "" && d.Milestone != "arrival" {
		return d.Date, ""
	}
	if d.Date != "" {
		return "", d.Milestone + " on " + d.Date
	}
	return "", d.Milestone + " after " + strconv.Itoa(d.Days) + " " + d.DayBasis + " days"
}

// ReviewLetterOfCredit runs letter_of_credit.review.
func (s Service) ReviewLetterOfCredit(ctx context.Context, cmd api.ReviewLetterOfCredit) (api.Receipt, error) {
	var covered coveredOrders
	added := make([]lc.Added, len(cmd.Findings))
	for i, f := range cmd.Findings {
		added[i] = lc.Added{OrderID: f.OrderID, MustAmend: f.Severity == api.SeverityMustAmend, Text: f.Text}
	}
	return s.moveLetter(ctx, api.CommandReviewLetterOfCredit, cmd.IdempotencyKey, cmd, cmd.Validate(), &moveLetter{id: cmd.LetterOfCreditID,
		version: cmd.ExpectedVersion, read: func(ctx context.Context) error { return covered.read(ctx, s, cmd.LetterOfCreditID) },
		move: func(ctx context.Context, exec bentopg.Executor, l *lc.Letter, _ authorization.Decision, by lc.Act) (*lc.Letter, letterEvent, error) {
			orders, err := covered.of(ctx, exec, l)
			if err == nil {
				err = l.Review(orders, added, settledOf(cmd.Cleared), by)
			}
			return l, letterEvent{event: api.EventLetterOfCreditReviewed, revision: l.Current().No, fields: map[string]any{"must_amend": len(l.Open())}}, err
		}})
}

func settledOf(list []api.LetterFindingReason) []lc.Settled {
	out := make([]lc.Settled, len(list))
	for i, f := range list {
		out[i] = lc.Settled(f)
	}
	return out
}

// RequestLetterAmendment runs letter_of_credit.request_amendment.
func (s Service) RequestLetterAmendment(ctx context.Context, cmd api.RequestLetterAmendment) (api.Receipt, error) {
	return s.moveLetter(ctx, api.CommandRequestLetterAmendment, cmd.IdempotencyKey, cmd, cmd.Validate(), &moveLetter{id: cmd.LetterOfCreditID,
		version: cmd.ExpectedVersion,
		move: func(_ context.Context, _ bentopg.Executor, l *lc.Letter, _ authorization.Decision, by lc.Act) (*lc.Letter, letterEvent, error) {
			if err := l.RequestAmendment(cmd.Findings, cmd.Text, by); err != nil {
				return nil, letterEvent{}, err
			}
			r := l.Requests[len(l.Requests)-1]
			return l, letterEvent{event: api.EventLetterOfCreditRequested, revision: r.Revision, fields: map[string]any{"request": r.No}}, nil
		}})
}

// AcceptLetterOfCredit runs letter_of_credit.accept. A presentation the bank has not got yet was judged by the terms before: it
// is presented or cancelled first, so that no document leaves by terms that no longer count (STL-INV-021).
func (s Service) AcceptLetterOfCredit(ctx context.Context, cmd api.AcceptLetterOfCredit) (api.Receipt, error) {
	var covered coveredOrders
	return s.moveLetter(ctx, api.CommandAcceptLetterOfCredit, cmd.IdempotencyKey, cmd, cmd.Validate(), &moveLetter{id: cmd.LetterOfCreditID,
		version: cmd.ExpectedVersion, read: func(ctx context.Context) error { return covered.read(ctx, s, cmd.LetterOfCreditID) },
		move: func(ctx context.Context, exec bentopg.Executor, l *lc.Letter, _ authorization.Decision, by lc.Act) (*lc.Letter, letterEvent, error) {
			orders, err := covered.of(ctx, exec, l)
			if err == nil {
				err = l.Accept(orders, settledOf(cmd.Waivers), by)
			}
			if err != nil {
				return nil, letterEvent{}, err
			}
			drawn, err := postgres.DrawnUnder(ctx, exec, scope(ctx), l, "")
			if err == nil && drawn.Prepared != "" {
				err = kernel.Reject(kernel.CodeInvalidState, "/args/letter_of_credit_id", "Presentation "+drawn.Prepared+
					" is prepared by the terms before: present it, or cancel it and prepare it anew once the amendment is accepted")
			}
			return l, letterEvent{event: api.EventLetterOfCreditAccepted, revision: l.Counts().No}, err
		}})
}

// RejectLetterAmendment runs letter_of_credit.reject_amendment.
func (s Service) RejectLetterAmendment(ctx context.Context, cmd api.RejectLetterAmendment) (api.Receipt, error) {
	return s.moveLetter(ctx, api.CommandRejectLetterAmendment, cmd.IdempotencyKey, cmd, cmd.Validate(), &moveLetter{id: cmd.LetterOfCreditID,
		version: cmd.ExpectedVersion, reason: cmd.Reason,
		move: func(_ context.Context, _ bentopg.Executor, l *lc.Letter, _ authorization.Decision, by lc.Act) (*lc.Letter, letterEvent, error) {
			r := l.Current()
			return l, letterEvent{event: api.EventLetterOfCreditAmendmentRejected, revision: r.No, fields: map[string]any{"amendment_no": r.AmendmentNo}},
				l.RejectAmendment(by)
		}})
}

// CloseLetterOfCredit runs letter_of_credit.close. A presentation the bank has not answered for good keeps it open.
func (s Service) CloseLetterOfCredit(ctx context.Context, cmd api.CloseLetterOfCredit) (api.Receipt, error) {
	return s.moveLetter(ctx, api.CommandCloseLetterOfCredit, cmd.IdempotencyKey, cmd, cmd.Validate(), &moveLetter{id: cmd.LetterOfCreditID,
		version: cmd.ExpectedVersion, reason: cmd.Reason, read: func(ctx context.Context) error {
			found, err := s.resolveEvidence(ctx, cmd.EvidenceIDs)
			if err != nil {
				return err
			}
			return evidenceFound(found, cmd.EvidenceIDs, "/args/evidence_ids")
		},
		move: func(ctx context.Context, exec bentopg.Executor, l *lc.Letter, _ authorization.Decision, by lc.Act) (*lc.Letter, letterEvent, error) {
			drawn, err := postgres.DrawnUnder(ctx, exec, scope(ctx), l, "")
			switch {
			case err != nil:
				return nil, letterEvent{}, err
			case drawn.Open != "":
				return nil, letterEvent{}, kernel.Reject(kernel.CodeInvalidState, "/args/letter_of_credit_id", "The bank has not answered presentation "+
					drawn.Open+" for good")
			}
			err = l.Close(cmd.Outcome, drawn.Total, today(by), cmd.EvidenceIDs, by)
			return l, letterEvent{event: api.EventLetterOfCreditClosed, revision: l.Counts().No, fields: map[string]any{"outcome": cmd.Outcome}}, err
		}})
}

// today is the UTC day of act by, as PaymentConditionGuard v2 counts it.
func today(by lc.Act) string { return by.At.UTC().Format(time.DateOnly) }
