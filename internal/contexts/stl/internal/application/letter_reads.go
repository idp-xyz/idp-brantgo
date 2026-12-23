package application

import (
	"context"
	"math"
	"slices"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	lc "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/lettercredit"
	pr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/presentation"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of letters of credit and presentations (api/letterofcredit.go, api/presentation.go), audited, with stl.read. What
// TRD and FUL say now — the orders a letter of credit is compared with, the versions of a shipment's documents — is asked
// after STL's read, for the same caller.

// everything is the limit of a query that is not paged: what belongs to one letter of credit, one order.
const everything = math.MaxInt32

// companyWide reads all a query keeps, for a caller found to see what it belongs to.
var companyWide = listquery.Sight{DataScope: string(authorization.DataScopeCompany), Limit: everything}

// settledBy is who decided a, when and why; nil for nobody yet.
func settledBy(a *lc.Act) (*kernel.ActorRef, time.Time, string) {
	if a == nil {
		return nil, time.Time{}, ""
	}
	return &a.By, a.At, a.Reason
}

func letterSummary(r *postgres.LetterRow) (api.LetterSummary, error) {
	t := &r.Terms
	v := api.LetterSummary{LetterOfCreditID: r.ID, Status: r.Status, Version: r.Version, Revision: r.Revision, Number: t.Number, ApplicantID: t.ApplicantID,
		IssuingBank: api.Bank(t.IssuingBank), Currency: t.Currency, MinorUnits: t.MinorUnits, AmountMinor: t.AmountMinor, DrawnMinor: r.Drawn,
		LatestShipmentOn: t.LatestShipment, ExpiresOn: t.ExpiresOn, PresentationDays: t.PresentationDays, PresentationDaysStated: t.PresentationStated,
		OrderIDs: orderIDs(*t), Amendment: r.Amendment, WaitingRevision: r.Waiting, WaitingReviewed: r.Reviewed, OpenMustAmend: r.MustAmend,
		OrderChanged: r.OrderChanged, Outcome: r.Outcome, RecordedBy: r.Recorded.By, RecordedAt: r.Recorded.At, UpdatedAt: r.UpdatedAt}
	if r.Status == lc.StatusClosed {
		return v, nil
	}
	drawn, err := kernel.ParseMinor(t.Amount().Currency(), r.Drawn)
	if err != nil {
		return v, err
	}
	left, drawable, err := t.Left(drawn)
	v.RemainingMinor, v.DrawableMinor = left.MinorString(), drawable.MinorString()
	return v, err
}

// ListLettersOfCredit returns a page of the letters of credit the caller sees (letter_of_credit.list).
func (s Service) ListLettersOfCredit(ctx context.Context, q api.LetterListQuery) (api.LetterPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListLettersOfCredit, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.LetterRow, error) {
			return postgres.ListLetters(ctx, exec, scope(ctx), "", q, sight)
		}, func(r postgres.LetterRow) kernel.ListCursor { return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID} })
	out := api.LetterPage{Next: next}
	for i := range rows {
		v, err := letterSummary(&rows[i])
		if err != nil {
			return api.LetterPage{}, err
		}
		out.LettersOfCredit = append(out.LettersOfCredit, v)
	}
	return out, err
}

// termsView states terms as they were recorded: 0 days to present when the letter of credit is silent.
func termsView(t lc.Terms) api.LetterTerms {
	v := api.LetterTerms{Number: t.Number, Form: t.Form, IssuingBank: api.Bank(t.IssuingBank), AdvisingBank: api.Bank(t.AdvisingBank), ApplicantID: t.ApplicantID,
		Currency: t.Currency, AmountMinor: t.AmountMinor, TolerancePlusPercent: t.TolerancePlus, ToleranceMinusPercent: t.ToleranceMinus,
		AvailableBy: t.AvailableBy, TenorDays: t.TenorDays, TenorFrom: t.TenorFrom, IssuedOn: t.IssuedOn, LatestShipmentOn: t.LatestShipment,
		ExpiresOn: t.ExpiresOn, ExpiryPlace: t.ExpiryPlace, PartialShipments: t.PartialShipments, Transhipment: t.Transhipment,
		PortOfLoading: t.PortOfLoading, PortOfDischarge: t.PortOfDischarge, Incoterm: t.Incoterm, GoodsDescription: t.Goods,
		AdditionalConditions: t.Conditions}
	if t.PresentationStated {
		v.PresentationDays = t.PresentationDays
	}
	for _, d := range t.Documents {
		v.Documents = append(v.Documents, api.LetterDocument(d))
	}
	for _, o := range t.Orders {
		v.Orders = append(v.Orders, api.LetterOrder(o))
	}
	return v
}

func differenceView(d lc.Difference) api.LetterDifference {
	v := api.LetterDifference{Code: d.Code, OrderID: d.OrderID, Severity: api.SeverityNote, Stated: d.Stated, Expected: d.Expected, Text: d.Text}
	if d.MustAmend {
		v.Severity = api.SeverityMustAmend
	}
	return v
}

// GetLetterOfCredit returns letter of credit id with its history, compared with the orders as they are now
// (letter_of_credit.get).
func (s Service) GetLetterOfCredit(ctx context.Context, id string) (api.LetterView, error) {
	var v api.LetterView
	var l *lc.Letter
	var given []postgres.Given
	var standing []string
	err := s.read(ctx, api.CommandGetLetterOfCredit, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc := scope(ctx)
		var err error
		if l, err = postgres.LoadLetter(ctx, exec, sc, id, false); err != nil {
			return err
		}
		seen := false
		if l != nil {
			if seen, err = seesLetter(ctx, exec, d, l); err != nil {
				return err
			}
		}
		if !seen {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		rows, err := postgres.ListLetters(ctx, exec, sc, id, api.LetterListQuery{}, companyWide)
		if err != nil {
			return err
		}
		summary, err := letterSummary(&rows[0])
		if err != nil {
			return err
		}
		v = letterView(l, summary)
		v.CheckedAt = kernel.Instant(s.Clock.Now())
		drawn, err := postgres.DrawnByOrder(ctx, exec, sc, id)
		if err != nil {
			return err
		}
		for i := range v.Orders {
			if m, ok := drawn[v.Orders[i].OrderID]; ok {
				v.Orders[i].DrawnMinor = m
			}
		}
		if v.Presentations, err = presentationRefs(ctx, exec, sc, api.PresentationListQuery{LetterOfCreditID: id}, listquery.SightOf(d, nil, everything)); err != nil {
			return err
		}
		standing = nil
		if l.Status != lc.StatusClosed {
			for _, r := range []*lc.Revision{l.InForce(), l.Waiting()} {
				if r != nil {
					standing = append(standing, orderIDs(r.Terms)...)
				}
			}
			slices.Sort(standing)
			standing = slices.Compact(standing)
		}
		given, err = postgres.OtherLetters(ctx, exec, sc, id, standing)
		return err
	})
	if err != nil {
		return api.LetterView{}, err
	}
	if len(standing) == 0 {
		return v, nil
	}
	orders, err := s.ordersForLetter(ctx, standing)
	if err != nil {
		return api.LetterView{}, err
	}
	for i := range v.Orders {
		if o, ok := orders[v.Orders[i].OrderID]; ok {
			v.Orders[i].OrderRevision, v.Orders[i].NeededMinor = o.Revision, o.Needed.MinorString()
		}
	}
	for i, r := range l.Revisions {
		if r.Status != lc.RevisionReceived && r.Status != lc.RevisionAccepted {
			continue
		}
		covered, err := withOthers(r.Terms, orders, given)
		if err != nil {
			return api.LetterView{}, err
		}
		for _, d := range lc.Compare(r.Terms, covered) {
			v.Revisions[i].Differences = append(v.Revisions[i].Differences, differenceView(d))
		}
	}
	return v, nil
}

// letterView states what l holds itself.
func letterView(l *lc.Letter, summary api.LetterSummary) api.LetterView {
	v := api.LetterView{LetterSummary: summary, Orders: []api.LetterOrderView{}, Revisions: []api.LetterRevisionView{}, Findings: []api.LetterFindingView{},
		Reviews: []api.LetterReviewView{}, Requests: []api.LetterRequestView{}, Notices: []string{api.NoticeBankHolidays}}
	for _, o := range l.Counts().Terms.Orders {
		v.Orders = append(v.Orders, api.LetterOrderView{OrderID: o.OrderID, CoveredMinor: o.AmountMinor, DrawnMinor: "0"})
	}
	for _, r := range l.Revisions {
		x := api.LetterRevisionView{Revision: r.No, Kind: r.Kind, AmendmentNo: r.AmendmentNo, Status: r.Status, ReceivedOn: r.ReceivedOn, Terms: termsView(r.Terms),
			TermsSHA256: r.Hash, PresentationDays: r.Terms.PresentationDays, PresentationDaysStated: r.Terms.PresentationStated, EvidenceIDs: r.Evidence,
			RecordedBy: r.Recorded.By, RecordedAt: r.Recorded.At}
		x.DecidedBy, x.DecidedAt, x.DecisionReason = settledBy(r.Decided)
		v.Revisions = append(v.Revisions, x)
	}
	for _, f := range l.Findings {
		x := api.LetterFindingView{Finding: f.No, Revision: f.Revision, Source: f.Source, LetterDifference: differenceView(f.Difference), Status: f.Status,
			FoundBy: f.Found.By, FoundAt: f.Found.At}
		x.SettledBy, x.SettledAt, x.SettledReason = settledBy(f.Settled)
		v.Findings = append(v.Findings, x)
	}
	for _, r := range l.Reviews {
		x := api.LetterReviewView{Review: r.No, Revision: r.Revision, Orders: []api.LetterReviewedOrder{}, ReviewedBy: r.Reviewed.By, ReviewedAt: r.Reviewed.At}
		for _, o := range r.Orders {
			x.Orders = append(x.Orders, api.LetterReviewedOrder(o))
		}
		v.Reviews = append(v.Reviews, x)
	}
	for _, r := range l.Requests {
		v.Requests = append(v.Requests, api.LetterRequestView{Request: r.No, Revision: r.Revision, Findings: r.Findings, Text: r.Text, RequestedBy: r.Requested.By,
			RequestedAt: r.Requested.At, AnsweredBy: r.Answered})
	}
	if c := l.Closing; c != nil {
		v.UnusedMinor, v.CloseEvidenceIDs = c.Unused.MinorString(), c.Evidence
		v.ClosedBy, v.ClosedAt, v.CloseReason = settledBy(&c.Closed)
	}
	return v
}

func presentationRef(r *postgres.PresentationRow) api.PresentationRef {
	c := r.Amount.Currency()
	v := api.PresentationRef{PresentationID: r.ID, Instrument: r.Instrument, LetterOfCreditID: r.LetterID, OrderID: r.OrderID, ShipmentID: r.ShipmentID,
		Status: r.Status, Currency: c.Code(), MinorUnits: c.MinorUnits(), AmountMinor: r.Amount.MinorString(), LastDay: r.LastDay, OpenDiscrepancies: r.Discrepant}
	if r.Handover != nil {
		v.PresentedOn = r.Handover.On
	}
	if r.Undertaking != nil {
		v.MaturesOn = r.Undertaking.MaturesOn
	}
	return v
}

// presentationRefs returns the presentations q keeps that sight sees.
func presentationRefs(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, q api.PresentationListQuery, sight listquery.Sight) ([]api.PresentationRef, error) {
	rows, err := postgres.ListPresentations(ctx, exec, sc, "", q, sight)
	var out []api.PresentationRef
	for i := range rows {
		out = append(out, presentationRef(&rows[i]))
	}
	return out, err
}

func presentationSummary(r *postgres.PresentationRow) api.PresentationSummary {
	v := api.PresentationSummary{PresentationRef: presentationRef(r), Version: r.Version, PreparedBy: r.Prepared.By, PreparedAt: r.Prepared.At, UpdatedAt: r.UpdatedAt}
	if r.Handover != nil {
		v.BankReference = r.Handover.Reference
	}
	return v
}

// ListPresentations returns a page of the presentations the caller sees (presentation.list).
func (s Service) ListPresentations(ctx context.Context, q api.PresentationListQuery) (api.PresentationPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListPresentations, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.PresentationRow, error) {
			return postgres.ListPresentations(ctx, exec, scope(ctx), "", q, sight)
		}, func(r postgres.PresentationRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID}
		})
	out := api.PresentationPage{Next: next}
	for i := range rows {
		out.Presentations = append(out.Presentations, presentationSummary(&rows[i]))
	}
	return out, err
}

// GetPresentation returns presentation id with its documents, discrepancies and answers (presentation.get).
func (s Service) GetPresentation(ctx context.Context, id string) (api.PresentationView, error) {
	var v api.PresentationView
	err := s.read(ctx, api.CommandGetPresentation, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc := scope(ctx)
		p, err := postgres.LoadPresentation(ctx, exec, sc, id, false)
		if err != nil {
			return err
		}
		if ok, err := seesPresentation(ctx, exec, d, p); err != nil || !ok {
			if err == nil {
				err = kernel.Reject(kernel.CodeNotFound, "/id", "")
			}
			return err
		}
		rows, err := postgres.ListPresentations(ctx, exec, sc, id, api.PresentationListQuery{}, companyWide)
		if err != nil {
			return err
		}
		var terms *lc.Terms
		if p.LetterID != "" {
			l, err := postgres.LoadLetter(ctx, exec, sc, p.LetterID, false)
			if err != nil {
				return err
			}
			terms = termsUnder(p, l)
		}
		a, err := postgres.LoadAccount(ctx, exec, sc, p.OrderID, false)
		if err != nil {
			return err
		}
		applied, err := postgres.StageApplied(ctx, exec, sc, a)
		if err != nil {
			return err
		}
		elsewhere, by, err := stagesPaid(a, p.Instrument)
		if err != nil {
			return err
		}
		drawn, err := postgres.DrawnBefore(ctx, exec, sc, a, p)
		if err != nil {
			return err
		}
		left, err := by.Sub(drawn)
		if err != nil {
			return err
		}
		if left.Sign() < 0 {
			left = zeroIn(a.Currency())
		}
		v = presentationView(p, terms, pr.Stages{Elsewhere: elsewhere, Left: left}, presentationSummary(&rows[0]))
		v.CheckedAt = kernel.Instant(s.Clock.Now())
		for _, st := range stageViews(a, applied) {
			if st.Instrument == p.Instrument {
				v.Stages = append(v.Stages, st)
			}
		}
		return nil
	})
	if err != nil {
		return api.PresentationView{}, err
	}
	if f, ok := s.Upstream.Shipments.(ShipmentDocuments); ok {
		shipment, err := f.ResolveShipmentDocuments(ctx, v.ShipmentID)
		if err != nil {
			return api.PresentationView{}, err
		}
		for i := range v.Documents {
			if x := &v.Documents[i]; shipment != nil && x.DocumentVersion > 0 {
				x.IssuedVersion = shipment.Issued[x.Kind].Version
			}
		}
	}
	return v, nil
}

// presentationView states what p holds itself, under terms t (nil for a collection), and what its order's payment stages say of
// the drawing.
func presentationView(p *pr.Presentation, t *lc.Terms, stages pr.Stages, summary api.PresentationSummary) api.PresentationView {
	v := api.PresentationView{PresentationSummary: summary, LetterRevision: p.LetterRevision, OrderRevision: p.OrderRevision, ShippedOn: p.ShippedOn,
		Documents: []api.PresentedDocumentView{}, Discrepancies: []api.DiscrepancyView{}, Checks: []api.PresentationCheck{}, Responses: []api.ResponseView{},
		Stages: []api.StageView{}}
	if t != nil {
		v.PresentationDays, v.Notices = t.PresentationDays, []string{api.NoticeBankHolidays}
	}
	if c := p.Collection; c != nil {
		v.Collection = &api.Collection{Instrument: p.Instrument, RemittingBank: api.Bank(c.RemittingBank), CollectingBank: api.Bank(c.CollectingBank),
			TenorDays: c.TenorDays, TenorFrom: c.TenorFrom}
	}
	for _, d := range p.Documents {
		v.Documents = append(v.Documents, api.PresentedDocumentView{PresentedDocument: api.PresentedDocument{Kind: d.Kind, DocumentVersion: d.Version,
			SourceID: d.SourceID, Originals: d.Originals, Copies: d.Copies}, DocumentNumber: d.Number, DocumentSHA256: d.SHA256, AddedBy: d.Added.By,
			AddedAt: d.Added.At, Replaced: d.Replaced})
	}
	for _, d := range p.Discrepancies {
		x := api.DiscrepancyView{Discrepancy: d.No, Code: d.Code, Source: d.Source, Stated: d.Stated, Found: d.Found, Text: d.Text, Status: d.Status,
			Resolution: d.Resolution, RaisedBy: d.Raised.By, RaisedAt: d.Raised.At, CorrectedOn: d.CorrectedOn, EvidenceIDs: d.Evidence}
		x.ResolvedBy, x.ResolvedAt, x.Reason = settledBy(d.Resolved)
		v.Discrepancies = append(v.Discrepancies, x)
	}
	for _, c := range p.Checks(t, stages) {
		v.Checks = append(v.Checks, api.PresentationCheck(c))
	}
	for _, r := range p.Responses {
		v.Responses = append(v.Responses, api.ResponseView{Response: r.No, Outcome: r.Outcome, ReceivedOn: r.ReceivedOn, EvidenceIDs: r.Evidence,
			RecordedBy: r.Recorded.By, RecordedAt: r.Recorded.At})
	}
	if h := p.Handover; h != nil {
		v.PresentedBy, v.PresentedAt, _ = settledBy(&h.Recorded)
		v.PresentedEvidenceIDs = h.Evidence
	}
	if u := p.Undertaking; u != nil {
		v.Undertaking = &api.UndertakingView{Outcome: u.Outcome, AnsweredOn: u.AnsweredOn, MaturesOn: u.MaturesOn, Reason: u.Recorded.Reason,
			EvidenceIDs: u.Evidence, RecordedBy: u.Recorded.By, RecordedAt: u.Recorded.At}
	}
	v.CancelledBy, v.CancelledAt, v.CancelReason = settledBy(p.Cancelled)
	return v
}
