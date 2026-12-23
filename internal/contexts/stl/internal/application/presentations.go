package application

import (
	"context"
	"slices"
	"strconv"
	"strings"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	lc "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/lettercredit"
	oa "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/orderaccount"
	pr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/presentation"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Presentations of documents (WBS S8-01; tactical model STL-AGG-Presentation, SM-STL-PRESENTATION; api/presentation.go; the
// rules are domain package presentation's). The shipment with its issued documents (FUL, R30) and the evidence (EVD) are read
// before STL's transaction, without a lock: an issued version never changes. The transaction locks the letter of credit, then
// the presentation, FOR UPDATE, so what is drawn under a letter of credit is judged by one command at a time and
// PaymentConditionGuard v2, which locks both FOR SHARE, never sees half of one.

// documentsFor are what the documents of a command name upstream.
type documentsFor struct {
	shipment *DocumentedShipment
	found    map[string]bool
}

// read asks FUL for the shipment and EVD for the sources among the documents.
func (f *documentsFor) read(ctx context.Context, s Service, shipmentID string, list ...api.PresentedDocument) (err error) {
	if p, ok := s.Upstream.Shipments.(ShipmentDocuments); ok {
		if f.shipment, err = p.ResolveShipmentDocuments(ctx, shipmentID); err != nil {
			return err
		}
	}
	var ids []string
	for _, d := range list {
		if d.SourceID != "" {
			ids = append(ids, d.SourceID)
		}
	}
	f.found, err = s.resolveEvidence(ctx, ids)
	return err
}

// document is d at path as it is presented: the version FUL has issued now, or an EVD source.
func (f *documentsFor) document(d api.PresentedDocument, path string) (pr.Document, error) {
	out := pr.Document{Kind: d.Kind, SourceID: d.SourceID, Originals: d.Originals, Copies: d.Copies}
	if d.SourceID != "" {
		if !f.found[d.SourceID] {
			return out, kernel.Reject(kernel.CodeReferenceInvalid, path+"/source_id", "EVD shows no such source")
		}
		return out, nil
	}
	name := strings.ReplaceAll(d.Kind, "_", " ")
	var issued pr.Document
	if f.shipment != nil {
		issued = f.shipment.Issued[d.Kind]
	}
	switch {
	case issued.Version == 0:
		return out, kernel.Reject(kernel.CodeReferenceInvalid, path+"/document_version", "No "+name+" of the shipment is issued")
	case issued.Version != d.DocumentVersion:
		return out, api.Reject(api.CodeReferenceStale, path+"/document_version", "Version "+strconv.FormatInt(issued.Version, 10)+" of the "+name+" is issued now")
	}
	out.Version, out.Number, out.SHA256, out.States = issued.Version, issued.Number, issued.SHA256, issued.States
	return out, nil
}

// preparePresentation runs presentation.prepare.
type preparePresentation struct {
	s         Service
	cmd       api.PreparePresentation
	documents documentsFor
	existing  *pr.Presentation
	letter    *lc.Letter
}

func (h *preparePresentation) Prepare(ctx context.Context) error {
	return h.documents.read(ctx, h.s, h.cmd.ShipmentID, h.cmd.Documents...)
}

func (h *preparePresentation) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.letter = nil
	if id := h.cmd.Under.LetterOfCreditID; id != "" {
		if h.letter, err = postgres.LoadLetter(ctx, exec, scope(ctx), id, true); err != nil {
			return err
		}
	}
	h.existing, err = postgres.LoadPresentation(ctx, exec, scope(ctx), h.cmd.PresentationID, false)
	return err
}

func (h *preparePresentation) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if h.existing != nil {
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/presentation_id", "The presentation ID is taken")
	}
	c, sc, now := h.cmd, scope(ctx), kernel.Instant(h.s.Clock.Now())
	p := pr.Presentation{ID: c.PresentationID, ShipmentID: c.ShipmentID}
	var currency kernel.Currency
	if c.Under.LetterOfCreditID != "" {
		l := h.letter
		if l != nil {
			if ok, err := seesLetter(ctx, exec, d, l); err != nil || !ok {
				if err != nil {
					return action.Outcome{}, err
				}
				l = nil
			}
		}
		switch {
		case l == nil:
			return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/under/letter_of_credit_id", "STL shows no such letter of credit")
		case l.Status != lc.StatusAccepted:
			return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/under/letter_of_credit_id", "The letter of credit is "+l.Status)
		}
		r := l.InForce()
		p.Instrument, p.LetterID, p.LetterRevision, currency = oa.InstrumentLetterOfCredit, l.ID, r.No, r.Terms.Amount().Currency()
	}
	sh := h.documents.shipment
	switch {
	case sh == nil:
		return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/shipment_id", "FUL shows no such shipment")
	case sh.Status == "cancelled":
		return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/shipment_id", "The shipment is cancelled")
	}
	p.OrderID, p.OrderRevision = sh.Order.OrderID, sh.Order.OrderRevision
	if h.letter != nil {
		if _, covered := h.letter.InForce().Terms.Covered(p.OrderID); !covered {
			return action.Outcome{}, kernel.Reject(kernel.CodeInvalidKnownValue, "/args/shipment_id", "The letter of credit does not cover the shipment's order "+p.OrderID)
		}
	}
	a, err := postgres.LoadAccount(ctx, exec, sc, p.OrderID, false)
	if err != nil {
		return action.Outcome{}, err
	}
	if a == nil {
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/shipment_id", "The shipment's order has no order account: open it first")
	}
	if x := c.Under.Collection; x != nil {
		if !slices.ContainsFunc(a.Stages, func(s oa.Stage) bool { return s.Instrument == x.Instrument }) {
			return action.Outcome{}, kernel.Reject(kernel.CodeInvalidKnownValue, "/args/under/collection/instrument", "No payment stage of the order is paid by "+
				strings.ReplaceAll(x.Instrument, "_", " "))
		}
		p.Instrument, currency = x.Instrument, a.Currency()
		p.Collection = &pr.Collection{RemittingBank: lc.Bank(x.RemittingBank), CollectingBank: lc.Bank(x.CollectingBank), TenorDays: x.TenorDays, TenorFrom: x.TenorFrom}
	}
	standing, err := postgres.StandingPresentation(ctx, exec, sc, p.ShipmentID, p.Instrument, p.LetterID)
	if err != nil {
		return action.Outcome{}, err
	}
	if standing != "" {
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/shipment_id", "Presentation "+standing+" of the shipment stands: cancel it first")
	}
	for i, x := range c.Documents {
		document, err := h.documents.document(x, "/args/documents/"+strconv.Itoa(i))
		if err != nil {
			return action.Outcome{}, err
		}
		p.Documents = append(p.Documents, document)
	}
	if p.Amount, err = kernel.ParseMinor(currency, c.AmountMinor); err != nil {
		return action.Outcome{}, err
	}
	by := fundAct(d, now, "")
	b, err := drawingBasis(ctx, exec, &p, h.letter, a, today(by))
	if err != nil {
		return action.Outcome{}, err
	}
	prepared, err := pr.Prepare(p, b, c.Discrepancies, by, d.Team)
	if err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.SavePresentation(ctx, exec, sc, prepared, 0, now); err != nil {
		return action.Outcome{}, err
	}
	fields := map[string]any{"currency": currency.Code(), "amount_minor": prepared.Amount.MinorString()}
	if prepared.LastDay != "" {
		fields["last_day"] = prepared.LastDay
	}
	return presentationOutcome(prepared, api.EventPresentationPrepared, fields), nil
}

// drawingBasis is what presentation p is judged against: the terms of letter of credit l it is under, what the other presentations
// under it draw, and what the order's payment stages that are paid otherwise come to. l is nil for a collection.
func drawingBasis(ctx context.Context, exec bentopg.Executor, p *pr.Presentation, l *lc.Letter, a *oa.Account, today string) (pr.Basis, error) {
	b := pr.Basis{Today: today}
	if l == nil {
		return b, nil
	}
	drawn, err := postgres.DrawnUnder(ctx, exec, scope(ctx), l, p.ID)
	if err != nil {
		return b, err
	}
	b.Terms, b.Drawn, b.Drawings = &l.Revisions[p.LetterRevision-1].Terms, drawn.Total, drawn.Count
	b.Elsewhere, _, err = stagesPaid(a, p.Instrument)
	return b, err
}

// stagesPaid is what the payment stages of a come to that are paid otherwise than by instrument, and what those paid by it.
func stagesPaid(a *oa.Account, instrument string) (otherwise, by kernel.Money, err error) {
	otherwise, by = zeroIn(a.Currency()), zeroIn(a.Currency())
	for _, s := range a.Stages {
		sum := &otherwise
		if s.Instrument == instrument {
			sum = &by
		}
		if *sum, err = sum.Add(s.Amount); err != nil {
			return otherwise, by, err
		}
	}
	return otherwise, by, nil
}

// presentationOutcome is what a command made of p, with its event and the event's own fields.
func presentationOutcome(p *pr.Presentation, event string, fields map[string]any) action.Outcome {
	fields["presentation_id"], fields["instrument"], fields["shipment_id"], fields["order_id"] = p.ID, p.Instrument, p.ShipmentID, p.OrderID
	fields["status"], fields["open_discrepancies"] = p.Status, p.Open()
	if p.LetterID != "" {
		fields["letter_of_credit_id"] = p.LetterID
	}
	return action.Outcome{ObjectID: p.ID, RowVersion: p.Version, Status: p.Status, Events: []action.Event{{Type: event, AggregateType: "Presentation",
		AggregateID: p.ID, AggregateVersion: p.Version, Fields: fields}}}
}

// PreparePresentation runs presentation.prepare.
func (s Service) PreparePresentation(ctx context.Context, cmd api.PreparePresentation) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandPreparePresentation, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.PresentationID}, cmd,
		cmd.Validate(), &preparePresentation{s: s, cmd: cmd})
}

// movePresentation runs a command on a presentation that is there. evidence is checked at /args/evidence_ids, and read asks
// upstream for more, before the transaction. move changes the presentation, which is under letter of credit l (nil for a
// collection), and answers with the fields of the command's event of its own.
type movePresentation struct {
	s            Service
	id           string
	version      int64
	reason       string
	evidence     []string
	event        string
	read         func(ctx context.Context) error
	move         func(ctx context.Context, exec bentopg.Executor, p *pr.Presentation, l *lc.Letter, by pr.Act) (map[string]any, error)
	found        map[string]bool
	letter       *lc.Letter
	presentation *pr.Presentation
}

func (h *movePresentation) Prepare(ctx context.Context) (err error) {
	if h.found, err = h.s.resolveEvidence(ctx, h.evidence); err != nil || h.read == nil {
		return err
	}
	return h.read(ctx)
}

func (h *movePresentation) Lock(ctx context.Context, exec bentopg.Executor) error {
	h.letter = nil
	letter, err := postgres.LetterOfPresentation(ctx, exec, scope(ctx), h.id)
	if err != nil {
		return err
	}
	if letter != "" {
		if h.letter, err = postgres.LoadLetter(ctx, exec, scope(ctx), letter, true); err != nil {
			return err
		}
	}
	h.presentation, err = postgres.LoadPresentation(ctx, exec, scope(ctx), h.id, true)
	return err
}

func (h *movePresentation) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	p, now := h.presentation, kernel.Instant(h.s.Clock.Now())
	if ok, err := seesPresentation(ctx, exec, d, p); err != nil || !ok {
		if err == nil {
			err = kernel.Reject(kernel.CodeNotFound, "/args/presentation_id", "")
		}
		return action.Outcome{}, err
	}
	from := p.Version
	if from != h.version {
		return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	}
	if err := evidenceFound(h.found, h.evidence, "/args/evidence_ids"); err != nil {
		return action.Outcome{}, err
	}
	fields, err := h.move(ctx, exec, p, h.letter, fundAct(d, now, h.reason))
	if err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.SavePresentation(ctx, exec, scope(ctx), p, from, now); err != nil {
		return action.Outcome{}, err
	}
	return presentationOutcome(p, h.event, fields), nil
}

// seesPresentation reports whether d sees p: whoever prepared it and their team, and whoever sees its order's account.
func seesPresentation(ctx context.Context, exec bentopg.Executor, d authorization.Decision, p *pr.Presentation) (bool, error) {
	if p == nil || d.Sees(p.OwnerActor, p.OwnerTeam) {
		return p != nil, nil
	}
	return postgres.SeesOrders(ctx, exec, scope(ctx), listquery.SightOf(d, nil, 0), []string{p.OrderID})
}

func (s Service) movePresentation(ctx context.Context, name, key string, cmd api.Command, valid error, h *movePresentation) (api.Receipt, error) {
	h.s = s
	return s.run(ctx, action.Command{Name: name, IdempotencyKey: key, ObjectID: h.id, Reason: h.reason}, cmd, valid, h)
}

// termsUnder are the terms of l that p is presented under, nil for a collection.
func termsUnder(p *pr.Presentation, l *lc.Letter) *lc.Terms {
	if l == nil {
		return nil
	}
	return &l.Revisions[p.LetterRevision-1].Terms
}

// Present runs presentation.present.
func (s Service) Present(ctx context.Context, cmd api.Present) (api.Receipt, error) {
	return s.movePresentation(ctx, api.CommandPresent, cmd.IdempotencyKey, cmd, cmd.Validate(), &movePresentation{id: cmd.PresentationID,
		version: cmd.ExpectedVersion, evidence: cmd.EvidenceIDs, event: api.EventPresentationPresented,
		move: func(_ context.Context, _ bentopg.Executor, p *pr.Presentation, _ *lc.Letter, by pr.Act) (map[string]any, error) {
			return map[string]any{"presented_on": cmd.PresentedOn}, p.Present(pr.Handover{On: cmd.PresentedOn, Reference: cmd.BankReference,
				Evidence: cmd.EvidenceIDs}, by)
		}})
}

// RecordResponse runs presentation.record_response.
func (s Service) RecordResponse(ctx context.Context, cmd api.RecordResponse) (api.Receipt, error) {
	return s.movePresentation(ctx, api.CommandRecordResponse, cmd.IdempotencyKey, cmd, cmd.Validate(), &movePresentation{id: cmd.PresentationID,
		version: cmd.ExpectedVersion, evidence: cmd.EvidenceIDs, event: api.EventPresentationAnswered,
		move: func(_ context.Context, _ bentopg.Executor, p *pr.Presentation, _ *lc.Letter, by pr.Act) (map[string]any, error) {
			return map[string]any{"outcome": cmd.Outcome}, p.Respond(cmd.Outcome, cmd.ReceivedOn, cmd.Discrepancies, cmd.EvidenceIDs, by)
		}})
}

// ResolveDiscrepancy runs presentation.resolve_discrepancy. A corrected document is judged with what the letter of credit has
// drawn now.
func (s Service) ResolveDiscrepancy(ctx context.Context, cmd api.ResolveDiscrepancy) (api.Receipt, error) {
	var documents documentsFor
	h := &movePresentation{id: cmd.PresentationID, version: cmd.ExpectedVersion, reason: cmd.Reason, evidence: cmd.EvidenceIDs,
		event: api.EventDiscrepancyResolved}
	if cmd.Document != nil {
		h.read = func(ctx context.Context) error {
			var shipment string
			if err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
				p, err := postgres.LoadPresentation(ctx, exec, scope(ctx), cmd.PresentationID, false)
				if err == nil && p != nil {
					shipment = p.ShipmentID
				}
				return err
			}); err != nil || shipment == "" {
				return err
			}
			return documents.read(ctx, s, shipment, *cmd.Document)
		}
	}
	h.move = func(ctx context.Context, exec bentopg.Executor, p *pr.Presentation, l *lc.Letter, by pr.Act) (map[string]any, error) {
		var c *pr.Correction
		var b pr.Basis
		if cmd.Document != nil {
			document, err := documents.document(*cmd.Document, "/args/document")
			if err != nil {
				return nil, err
			}
			c = &pr.Correction{Document: document, On: cmd.CorrectedOn}
			a, err := postgres.LoadAccount(ctx, exec, scope(ctx), p.OrderID, false)
			if err != nil {
				return nil, err
			}
			if b, err = drawingBasis(ctx, exec, p, l, a, today(by)); err != nil {
				return nil, err
			}
		}
		return map[string]any{"discrepancy": cmd.Discrepancy, "resolution": cmd.Resolution}, p.Resolve(cmd.Discrepancy, cmd.Resolution, c, b, cmd.EvidenceIDs, by)
	}
	return s.movePresentation(ctx, api.CommandResolveDiscrepancy, cmd.IdempotencyKey, cmd, cmd.Validate(), h)
}

// RecordUndertaking runs presentation.record_undertaking.
func (s Service) RecordUndertaking(ctx context.Context, cmd api.RecordUndertaking) (api.Receipt, error) {
	return s.movePresentation(ctx, api.CommandRecordUndertaking, cmd.IdempotencyKey, cmd, cmd.Validate(), &movePresentation{id: cmd.PresentationID,
		version: cmd.ExpectedVersion, reason: cmd.Reason, evidence: cmd.EvidenceIDs, event: api.EventUndertakingRecorded,
		move: func(_ context.Context, _ bentopg.Executor, p *pr.Presentation, l *lc.Letter, by pr.Act) (map[string]any, error) {
			fields := map[string]any{}
			if cmd.MaturesOn != "" {
				fields["matures_on"] = cmd.MaturesOn
			}
			return fields, p.Undertake(pr.Undertaking{Outcome: cmd.Outcome, AnsweredOn: cmd.AnsweredOn, MaturesOn: cmd.MaturesOn, Evidence: cmd.EvidenceIDs},
				termsUnder(p, l), by)
		}})
}

// CancelPresentation runs presentation.cancel.
func (s Service) CancelPresentation(ctx context.Context, cmd api.CancelPresentation) (api.Receipt, error) {
	return s.movePresentation(ctx, api.CommandCancelPresentation, cmd.IdempotencyKey, cmd, cmd.Validate(), &movePresentation{id: cmd.PresentationID,
		version: cmd.ExpectedVersion, reason: cmd.Reason, event: api.EventPresentationCancelled,
		move: func(_ context.Context, _ bentopg.Executor, p *pr.Presentation, _ *lc.Letter, by pr.Act) (map[string]any, error) {
			return map[string]any{}, p.Cancel(by)
		}})
}
