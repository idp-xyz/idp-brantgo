package application

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	"go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/release"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
	stkapi "go.idp.xyz/idp-brant/internal/contexts/stk/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// judgement is what every guard answered in one FUL transaction for a shipment and a release
// scope: the evidence entries, bindings and gates, the order binding the payment condition was
// judged on, STL's payment verdict, the first unmet guard with its refusal, the first unmet guard
// other than the payment condition, and the exception that covered the payment condition.
type judgement struct {
	entries   []shipment.Entry
	bindings  release.Bindings
	gates     release.Gates
	order     shipment.OrderBinding
	payment   release.PaymentVerdict
	failure   *kernel.Rejection
	guard     string
	other     *kernel.Rejection
	exception int64
}

// note records an answer of guard, nil when it is met: the first refusal decides the outcome, the
// first one that is not the payment condition's decides an exception. An error that is not a
// refusal is returned.
func (j *judgement) note(guard string, err error) error {
	rej, ok := kernel.AsRejection(err)
	if err != nil && !ok {
		return err
	}
	j.gates.Answer(guard, rej)
	if rej == nil {
		return nil
	}
	if j.failure == nil {
		j.failure, j.guard = rej, guard
	}
	if guard != shipment.GuardPaymentCondition && j.other == nil {
		j.other = rej
	}
	return nil
}

// upstream turns a refusal an upstream contract's Check gave into FUL's own code at the same path
// (shipment.Upstream: a code FUL does not declare is REFERENCE_INVALID).
func upstream(err error) error {
	rej, ok := kernel.AsRejection(err)
	if !ok || len(rej.Fields) == 0 {
		return err
	}
	return shipment.Upstream(rej.Code, rej.Fields[0].Path, rej.Fields[0].Reason)
}

// licenseLines are the shipment's lines as CNX's ExportLicenseGuard v1 compares them with the
// allocation (cnxapi.LinesHash): the unit is FUL's unit ID.
func licenseLines(s *shipment.Shipment) []cnxapi.ShipmentLine {
	out := make([]cnxapi.ShipmentLine, 0, len(s.Lines))
	for _, l := range s.Lines {
		out = append(out, cnxapi.ShipmentLine{LineID: l.ID, SkuID: l.SkuID, SpecRevision: l.SpecRevision, Quantity: postgres.Text(l.Quantity),
			Unit: l.UnitID})
	}
	return out
}

// judgeRelease judges the release of scope of the shipment r locked: the documents release of a
// confirmed shipment whose confirmation consumed a shipment release by judgeDocuments (owner
// decision 2026-11-12, S5 C1b), every other release by judge.
func (s Service) judgeRelease(ctx context.Context, exec bentopg.Executor, r *releaseRootsOf, releaseScope string, now time.Time) (*judgement, error) {
	if releaseScope == release.ScopeDocuments && r.existing.Status == shipment.StatusConfirmed {
		if goods, entry, ok := r.confirmation.Confirmation(); ok {
			return s.judgeDocuments(ctx, exec, r.existing, goods, entry, r.release, now)
		}
	}
	return s.judge(ctx, exec, r.existing, r.consumed, releaseScope, r.release, now)
}

func complianceVerdict(b shipment.OrderBinding, v cnxapi.TradeComplianceVerdict) release.ComplianceVerdict {
	return release.ComplianceVerdict{Order: b, Status: v.Status, Reason: v.Reason, CheckID: v.CheckID,
		DecisionID: v.DecisionID, LicenseRequired: v.LicenseRequired, RegulationID: v.RegulationID, RegulationRevision: v.RegulationRevision,
		ValidUntil: v.ValidUntil}
}

func paymentVerdict(v stlapi.PaymentVerdict) release.PaymentVerdict {
	return release.PaymentVerdict{Scope: v.Query.Scope, Satisfied: v.Satisfied(), Status: v.Status, Reason: v.Reason, OrderRevision: v.OrderRevision,
		OrderHash: v.OrderHash, Currency: v.Currency, RequiredMinor: v.RequiredMinor, AppliedMinor: v.AppliedMinor, StageID: v.StageID,
		StageTrigger: v.StageTrigger, StageDueMinor: v.StageDueMinor, StageAppliedMinor: v.StageAppliedMinor, ShortfallMinor: v.ShortfallMinor,
		StageInstrument: v.StageInstrument, SecuredMinor: v.SecuredMinor, LettersOfCredit: v.LetterOfCreditIDs, Presentations: v.PresentationIDs,
		BillsOfLading: v.BillOfLadingVersions, Why: v.Explain()}
}

// judge runs, with FUL's executor in the caller's transaction (which holds the shipment, the
// order's fulfilment root and the release FOR UPDATE), every guard of a shipment for a release
// scope in context code order (ADR-BR-011, FUL-INV-002, D-11), each keeping its rows FOR SHARE until
// the transaction ends: CNX TradeComplianceGuard v1 on the order revision the shipment binds and,
// when its clear conclusion says a licence is required, ExportLicenseGuard v1 on the shipment's
// lines (R56); PTY PartyScreeningGuard v1 on every party (R44); PUR SupplierDeliveryGuard v2 on
// every delivery line, then the commitment lines' totals it stated (R59, FUL-INV-003, S5R-D05); QLT
// QualityReleaseGuard v1 on every release (R26); STL PaymentConditionGuard v2 for the scope and the
// shipment (R45), which a live exception of rel may cover, and for the scope shipment
// CreditInsuranceGuard v2 (R45, S8-01); TRD OrderGuard v1 (R27); then FUL-INV-001. The quantities are
// judged on what FUL's confirmed shipments consumed besides this one. Every guard runs; the first
// refusal in this order decides. rel may be nil. The documents release of a confirmed shipment is
// judged by judgeDocuments instead (judgeRelease).
func (s Service) judge(ctx context.Context, exec bentopg.Executor, sh *shipment.Shipment, consumed shipment.Consumed, scope string,
	rel *release.Release, now time.Time) (*judgement, error) {
	return s.judgeAt(ctx, exec, sh, consumed, scope, rel, now, false, authorization.Decision{})
}

// judgeAt is judge. issue is true only for shipment.confirm: the goods leave now, which STL's
// CreditInsuranceGuard v2 then writes for an order on insured credit; for a stock route it calls
// StockAvailability v2 with this executor after the payment condition and before TRD's order guard.
// commercial_release.evaluate and judgeDocuments pass issue false.
func (s Service) judgeAt(ctx context.Context, exec bentopg.Executor, sh *shipment.Shipment, consumed shipment.Consumed, scope string,
	rel *release.Release, now time.Time, issue bool, d authorization.Decision) (*judgement, error) {
	const at = "/args/shipment_id"
	j := &judgement{entries: []shipment.Entry{{Name: "guards_checked_at", Value: kernel.FormatTimestamp(now)}}, gates: release.NewGates(),
		bindings: release.Bindings{Screenings: []release.ScreeningBinding{}, Deliveries: []release.DeliveryBinding{},
			QualityReleases: []release.QualityBinding{}}, order: sh.Order}
	b := cnxapi.OrderBinding{OrderID: sh.Order.OrderID, OrderRevision: sh.Order.OrderRevision, OrderHash: sh.Order.OrderHash}
	cv, err := s.Upstream.Compliance.GuardTradeCompliance(ctx, exec, b, now)
	if err != nil {
		return nil, err
	}
	j.entries = append(j.entries, shipment.Entry{Name: shipment.GuardTradeCompliance, Value: cv.Evidence()})
	j.bindings.TradeCompliance = &release.ComplianceBinding{Status: cv.Status, CheckID: cv.CheckID, DecisionID: cv.DecisionID,
		LicenseRequired: cv.LicenseRequired, RegulationID: cv.RegulationID, RegulationRevision: cv.RegulationRevision, ValidUntil: cv.ValidUntil}
	clear := cv.Check(at)
	if err = j.note(shipment.GuardTradeCompliance, upstream(clear)); err != nil {
		return nil, err
	}
	if clear == nil && cv.LicenseRequired {
		lv, err := s.Upstream.Compliance.GuardExportLicense(ctx, exec, sh.ID, now)
		if err != nil {
			return nil, err
		}
		j.entries = append(j.entries, shipment.Entry{Name: shipment.GuardExportLicense, Value: lv.Evidence()})
		j.bindings.ExportLicense = &release.LicenseBinding{Status: lv.Status, LicenseID: lv.LicenseID, AllocationID: lv.AllocationID,
			LinesHash: lv.LinesHash, Quantity: lv.Quantity, Unit: lv.Unit}
		if err = j.note(shipment.GuardExportLicense, upstream(lv.Check(at, licenseLines(sh)))); err != nil {
			return nil, err
		}
	}
	screened, err := s.screen(ctx, exec, j, sh, now)
	if err != nil {
		return nil, err
	}
	for _, p := range screened {
		j.bindings.Screenings = append(j.bindings.Screenings, release.ScreeningBinding{PartyID: p.PartyID, Status: p.Status, ScreeningID: p.ScreeningID,
			PartyRevision: p.PartyRevision})
	}
	before := sh.Before(consumed)
	totals := map[shipment.CommitmentLine]shipment.CommitmentLineTotals{}
	for _, u := range sh.Deliveries() {
		l, err := s.Upstream.Deliveries.GuardDeliveryLine(ctx, exec, api.DeliveryLineRef{DeliveryID: u.Ref.DeliveryID, LineID: u.Ref.LineID,
			Version: u.Version})
		if err != nil {
			return nil, err
		}
		v := deliveryVerdict(l)
		e, refused := sh.CheckDelivery(u, v, before.Deliveries[u.Ref])
		j.entries = append(j.entries, e)
		j.bindings.Deliveries = append(j.bindings.Deliveries, release.DeliveryBinding{DeliveryID: u.Ref.DeliveryID, LineID: u.Ref.LineID,
			Version: u.Version, Status: l.Status, VerifiedVersion: l.VerifiedVersion, Verified: l.VerifiedQuantity})
		if err = j.note(shipment.GuardSupplierDelivery, refused); err != nil {
			return nil, err
		}
		if v.Known && v.Code == "" {
			// The guard holds the commitment root now: a later answer for the same line states the same totals.
			totals[shipment.CommitmentLine{CommitmentID: v.Scope.CommitmentID, OrderLineID: v.Scope.OrderLineID}] = v.Line
		}
	}
	for _, u := range sh.CommitmentLines() {
		t, ok := totals[u.Ref]
		if !ok {
			continue // every delivery line of it was refused above
		}
		e, refused := sh.CheckCommitmentLine(u, t, before.CommitmentLines[u.Ref])
		j.entries = append(j.entries, e)
		if err = j.note(shipment.GuardSupplierDelivery, refused); err != nil {
			return nil, err
		}
	}
	for _, u := range sh.Releases() {
		v, err := s.Upstream.Releases.GuardRelease(ctx, exec, releaseRef(u.ID), now)
		if err != nil {
			return nil, err
		}
		e, refused := sh.CheckRelease(u, releaseVerdict(v), before.Releases[u.ID])
		j.entries = append(j.entries, e)
		j.bindings.QualityReleases = append(j.bindings.QualityReleases, release.QualityBinding{ReleaseID: u.ID, Status: v.Status,
			Released: v.Quantity, ValidUntil: v.ValidUntil})
		if err = j.note(shipment.GuardQualityRelease, refused); err != nil {
			return nil, err
		}
	}
	if err = s.judgePayment(ctx, exec, j, sh.ID, scope, rel, now); err != nil {
		return nil, err
	}
	if scope == release.ScopeShipment {
		if err = s.judgeInsurance(ctx, exec, j, sh, issue, now); err != nil {
			return nil, err
		}
	}
	if issue && sh.Apparel() {
		// ADR-BR-EXT-007: what the confirmation ships over the ordered quantities is covered by the
		// credit STL reserved for the order. After STL's payment condition, before STK and TRD.
		if err = s.judgeOverShipment(ctx, exec, j, sh, before.OrderLines, now); err != nil {
			return nil, err
		}
	}
	if issue && sh.Route == shipment.RouteStock {
		if err = s.issueStock(ctx, exec, j, sh, d, now); err != nil {
			return nil, err
		}
	}
	ov, err := s.Upstream.Orders.GuardOrder(ctx, exec, binding(sh.Order))
	if err != nil {
		return nil, err
	}
	e, refused := shipment.CheckOrder(sh.Order, orderVerdict(ov), at)
	j.entries = append(j.entries, e)
	j.bindings.Order = &release.OrderBindingSeen{OrderID: sh.Order.OrderID, OrderRevision: ov.OrderRevision, OrderHash: sh.Order.OrderHash,
		Status: ov.Status}
	if err = j.note(shipment.GuardOrder, refused); err != nil {
		return nil, err
	}
	if !sh.Apparel() {
		// A generic shipment ships at most what each line orders (FUL-INV-001), as before.
		if err = j.note(release.GuardFulfilment, sh.CheckOrderLines(before.OrderLines)); err != nil {
			return nil, err
		}
		return j, nil
	}
	// An apparel shipment ships within the delivery tolerance OrderGuard v1 just answered, which
	// holds the order row FOR SHARE until FUL commits (ADR-BR-EXT-007).
	t, ok := tolerance(ov.Tolerance)
	if ov.Known && ov.DocumentProfile != shipment.ProfileApparel {
		ok = false
	}
	j.entries = append(j.entries, shipment.Entry{Name: "delivery_tolerance", Value: t.String() + "/total=" + sh.OrderTotal.String()})
	var over error
	switch {
	case !ov.Known:
		return j, nil // CheckOrder refused the unknown order above; no tolerance is judged on it
	case !ok:
		over = shipment.Reject(kernel.CodeReferenceInvalid, at, "The order's delivery tolerance is not readable")
	default:
		over = sh.CheckDeliveryTolerance(before.OrderLines, t)
	}
	if err = j.note(release.GuardFulfilment, over); err != nil {
		return nil, err
	}
	return j, nil
}

// judgeInsurance asks STL's CreditInsuranceGuard v2 (R45, S8-01), with FUL's executor, whether what sh leaves on credit is
// within the limit the export credit insurer approved for the buyer: first without what the goods are worth and, only for
// an order on insured credit, again with it. confirm: the goods leave now. Of an order on no insured credit nothing is
// recorded. A refusal is COMMERCIAL_RELEASE_BLOCKED under the guard's own name, so no payment-condition exception stands in
// for it.
func (s Service) judgeInsurance(ctx context.Context, exec bentopg.Executor, j *judgement, sh *shipment.Shipment, confirm bool, now time.Time) error {
	q := stlapi.CreditInsuranceQuery{OrderID: sh.Order.OrderID, OrderRevision: sh.Order.OrderRevision, ShipmentID: sh.ID, Confirm: confirm, At: now}
	v, err := s.Upstream.Payments.GuardCreditInsurance(ctx, exec, q)
	if err != nil || !v.Insured() {
		return err
	}
	if v.Status == stlapi.InsuranceAmountsRequired {
		before, value, priced, err := postgres.LoadShippedValue(ctx, exec, scope(ctx), sh.Order.OrderID, sh.ID)
		if err != nil {
			return err
		}
		if priced {
			q.BeforeMinor, q.AmountMinor = before.String(), value.String()
			if v, err = s.Upstream.Payments.GuardCreditInsurance(ctx, exec, q); err != nil {
				return err
			}
		}
	}
	j.entries = append(j.entries, shipment.Entry{Name: shipment.GuardCreditInsurance, Value: v.Evidence()})
	if v.Satisfied() {
		return j.note(shipment.GuardCreditInsurance, nil)
	}
	return j.note(shipment.GuardCreditInsurance, shipment.Reject(shipment.CodeCommercialReleaseBlocked, "/args/shipment_id", v.Reason()))
}

// judgeOverShipment asks, for a confirmation of an apparel shipment that takes an order line beyond
// its ordered quantity, STL's OverShipmentCreditGuard v1 whether the credit reserved for the order
// revision covers what the order's lines have then shipped over (ADR-BR-EXT-007), and records its
// answer. An excess no reservation covers — an order paid before shipment or held by its documents
// has none — is COMMERCIAL_RELEASE_BLOCKED under the guard's own name, so no payment-condition
// exception stands in for it. A confirmation that ships nothing over asks nothing.
func (s Service) judgeOverShipment(ctx context.Context, exec bentopg.Executor, j *judgement, sh *shipment.Shipment,
	before map[string]kernel.Decimal, now time.Time) error {
	const at = "/args/shipment_id"
	prices, _, err := postgres.LoadOrderLineAmounts(ctx, exec, scope(ctx), sh.Order.OrderID, sh.ID)
	if err != nil {
		return err
	}
	excess, taken, refused := sh.OverShipped(before, prices)
	if !taken {
		return nil
	}
	if refused != nil {
		return j.note(shipment.GuardCredit, refused)
	}
	if s.Upstream.Credits == nil {
		j.entries = append(j.entries, shipment.Entry{Name: shipment.GuardCredit, Value: shipment.NotWired + "/excess=" + excess.String()})
		return j.note(shipment.GuardCredit, shipment.Reject(shipment.CodeCommercialReleaseBlocked, at,
			"The shipment ships over the ordered quantities and no credit guard answers for the excess"))
	}
	q := stlapi.OverShipmentQuery{OrderID: sh.Order.OrderID, OrderRevision: sh.Order.OrderRevision, ExcessMinor: excess.String(), At: now}
	v, err := s.Upstream.Credits.GuardOverShipmentCredit(ctx, exec, q)
	if err != nil {
		return err
	}
	j.entries = append(j.entries, shipment.Entry{Name: shipment.GuardCredit, Value: v.Evidence()})
	if v.Satisfied() {
		return j.note(shipment.GuardCredit, nil)
	}
	return j.note(shipment.GuardCredit, shipment.Reject(shipment.CodeCommercialReleaseBlocked, at, v.Reason()))
}

// screen asks PTY's PartyScreeningGuard v1 (R44) with FUL's executor on every party of sh, in party
// ID order, each keeping the party's screening FOR SHARE until the transaction ends; it records
// every answer in j's evidence, notes the first party not screened clear (PARTY_SCREENING_NOT_CLEAR,
// shipment.CheckScreening) and returns the answers.
func (s Service) screen(ctx context.Context, exec bentopg.Executor, j *judgement, sh *shipment.Shipment, now time.Time) ([]release.RecheckedScreening,
	error) {
	out := []release.RecheckedScreening{}
	for _, id := range sh.ScreenedParties() {
		g, err := s.Upstream.Screening.GuardScreening(ctx, exec, id, now)
		if err != nil {
			return nil, err
		}
		e, refused := sh.CheckScreening(id, shipment.ScreeningVerdict{Clear: g.Clear, Status: g.Status, Reason: g.Reason, ScreeningID: g.ScreeningID,
			PartyRevision: g.PartyRevision})
		j.entries = append(j.entries, e)
		out = append(out, release.RecheckedScreening{PartyID: id, Status: g.Status, Reason: g.Reason, ScreeningID: g.ScreeningID,
			PartyRevision: g.PartyRevision})
		if err = j.note(shipment.GuardPartyScreening, refused); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// judgePayment asks STL's PaymentConditionGuard v2 (R45) for scope and shipment id on the order binding j judges
// (j.order), with FUL's executor, and records its answer: satisfied, covered by a live exception of
// rel, or COMMERCIAL_RELEASE_BLOCKED.
func (s Service) judgePayment(ctx context.Context, exec bentopg.Executor, j *judgement, id, scope string, rel *release.Release, now time.Time) error {
	q := stlapi.PaymentQuery{OrderID: j.order.OrderID, OrderRevision: j.order.OrderRevision, Scope: scope, ShipmentID: id, At: now}
	pv, err := s.Upstream.Payments.GuardPaymentCondition(ctx, exec, q)
	if err != nil {
		return err
	}
	j.payment = paymentVerdict(pv)
	e, exception, refused := rel.CheckPayment(j.payment, now, "/args/shipment_id")
	j.entries, j.exception = append(j.entries, e), exception
	p := j.payment
	j.bindings.Payment = &release.PaymentBinding{Scope: scope, Status: p.Status, Reason: p.Reason, OrderRevision: p.OrderRevision,
		OrderHash: p.OrderHash, Currency: p.Currency, RequiredMinor: p.RequiredMinor, AppliedMinor: p.AppliedMinor, StageID: p.StageID,
		ShortfallMinor: p.ShortfallMinor, ExceptionSeq: exception, SecuredMinor: p.SecuredMinor, LetterOfCreditIDs: p.LettersOfCredit,
		PresentationIDs: p.Presentations}
	return j.note(shipment.GuardPaymentCondition, refused)
}

// issueStock calls StockAvailability v2 once per stock line, in balance-key order so two shipments
// lock the same balances in the same order. The arguments other than actor, epoch and the instant
// are the stored line, so a retry of the same line passes the same business arguments. A status
// other than ok writes nothing. An ok write lives in this transaction and rolls back with it.
func (s Service) issueStock(ctx context.Context, exec bentopg.Executor, j *judgement, sh *shipment.Shipment, d authorization.Decision, now time.Time) error {
	order := make([]int, len(sh.Lines))
	for i := range sh.Lines {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		la, lb := sh.Lines[a], sh.Lines[b]
		return cmp.Or(cmp.Compare(la.SkuID, lb.SkuID), cmp.Compare(la.LocationID, lb.LocationID), cmp.Compare(la.BatchID, lb.BatchID),
			cmp.Compare(la.CustodyKind, lb.CustodyKind), cmp.Compare(la.ID, lb.ID))
	})
	for _, i := range order {
		l := sh.Lines[i]
		in := stkapi.StockIssue{ShipmentID: sh.ID, ShipmentLineID: l.ID, OrderID: sh.Order.OrderID, OrderLineID: l.OrderLineID, SkuID: l.SkuID,
			LocationID: l.LocationID, BatchID: l.BatchID, CustodyKind: l.CustodyKind, ReservationID: l.ReservationID, Quantity: postgres.Text(l.Quantity), UnitID: l.UnitID,
			UnitRevision: l.UnitRevision, ActorKind: string(d.Actor.Kind), ActorID: d.Actor.ID, Epoch: d.Epoch, At: now}
		v, err := stkapi.ScanStockAvailability(exec.QueryRow(ctx, stkapi.StockAvailabilityV2SQL, stkapi.StockAvailabilityV2Args(in)...).Scan)
		if err != nil {
			return err
		}
		if !v.OK() {
			if err = j.note(shipment.GuardStock, stockRefusal(v, i)); err != nil {
				return err
			}
			continue
		}
		j.entries = append(j.entries, shipment.Entry{Name: shipment.GuardStock + ":" + l.ID, Value: "ok/" + v.MovementID + "/" +
			strconv.FormatInt(v.TotalCostMinor, 10) + "/" + v.Currency + "/replayed=" + strconv.FormatBool(v.Replayed)})
		if err = j.note(shipment.GuardStock, nil); err != nil {
			return err
		}
	}
	return nil
}

// stockRefusal is why StockAvailability v2 did not issue the shipment's line i.
func stockRefusal(v stkapi.StockAvailabilityVerdict, i int) error {
	path := shipment.StoredLinePath(i, "quantity")
	switch v.Status {
	case stkapi.AvailabilityInsufficient, stkapi.AvailabilityCostShort:
		return shipment.Reject(shipment.CodeStockInsufficient, path, "The stock on hand does not cover the shipment line")
	case stkapi.AvailabilityConflict:
		return shipment.Reject(shipment.CodeStockReservationConflict, path, "The reservation does not cover the shipment line")
	case stkapi.AvailabilityOtherOrder:
		return shipment.Reject(shipment.CodeStockReservationConflict, shipment.StoredLinePath(i, "reservation_id"),
			"The reservation holds the goods for another order line: name one of this order line, one made for no order, or none")
	case stkapi.AvailabilityDisabled:
		return shipment.Reject(shipment.CodeDependencyNotSupported, path, "STK is not enabled for the company")
	case stkapi.AvailabilityUnitMismatch:
		return shipment.Reject(kernel.CodeInvalidKnownValue, path, "The stock balance is in another unit than the order line")
	default:
		return shipment.Reject(kernel.CodeReferenceInvalid, path, "Stock availability returned "+v.Status)
	}
}

// judgeDocuments judges, with FUL's executor in the caller's transaction (which holds the shipment,
// the order's fulfilment root, the documents release and — for document_release.record — the
// document set), the documents release of confirmed shipment sh by the owner's rules of 2026-11-12
// (S5 C1b, release/confirmed.go; S5 C1c, release/blocks.go): goods and entry are what the shipment's
// confirmation bound (release.Confirmation) — the export licence, supplier deliveries, quality
// releases and FUL-INV-001 are not asked again —; TRD's order state read, which takes no lock, gives
// the order's current revision and hash (R27); then, each keeping its rows FOR SHARE until the
// transaction ends, in context code order: CNX's TradeComplianceGuard v1 on the revision the goods
// left under and, when later, on the current revision, refusing only a blocked conclusion (R56,
// CNX-INV-001); PTY's PartyScreeningGuard v1 on every party, refusing anything but clear (R44); STL's
// PaymentConditionGuard v2 for the documents scope on the current revision, which a live exception
// of rel may cover (R45, D-5); TRD's OrderGuard v1 on the current binding (R27). rel may be nil.
func (s Service) judgeDocuments(ctx context.Context, exec bentopg.Executor, sh *shipment.Shipment, goods release.Bindings, entry shipment.Entry,
	rel *release.Release, now time.Time) (*judgement, error) {
	const at = "/args/shipment_id"
	j := &judgement{entries: []shipment.Entry{{Name: "guards_checked_at", Value: kernel.FormatTimestamp(now)}, entry}, bindings: goods,
		gates: release.NewGates()}
	st, err := s.Upstream.Orders.OrderState(ctx, exec, sh.Order.OrderID)
	if err != nil {
		return nil, err
	}
	j.order = release.Current(sh.Order, st.Known, st.OrderRevision, st.OrderHash)
	again := &release.RecheckBinding{TradeCompliance: []release.RecheckedCompliance{}}
	revisions := []shipment.OrderBinding{sh.Order}
	if j.order.OrderRevision > sh.Order.OrderRevision {
		revisions = append(revisions, j.order)
	}
	for i, b := range revisions {
		cv, err := s.Upstream.Compliance.GuardTradeCompliance(ctx, exec, cnxapi.OrderBinding{OrderID: b.OrderID, OrderRevision: b.OrderRevision,
			OrderHash: b.OrderHash}, now)
		if err != nil {
			return nil, err
		}
		e, seen, refused := release.CheckComplianceBlock(complianceVerdict(b, cv), i > 0, at)
		j.entries, again.TradeCompliance = append(j.entries, e), append(again.TradeCompliance, seen)
		if err = j.note(shipment.GuardTradeCompliance, refused); err != nil {
			return nil, err
		}
	}
	if again.Screenings, err = s.screen(ctx, exec, j, sh, now); err != nil {
		return nil, err
	}
	j.bindings.Rechecked = again
	if err = s.judgePayment(ctx, exec, j, sh.ID, release.ScopeDocuments, rel, now); err != nil {
		return nil, err
	}
	ov, err := s.Upstream.Orders.GuardOrder(ctx, exec, binding(j.order))
	if err != nil {
		return nil, err
	}
	e, refused := release.CheckDocumentsOrder(j.order, orderVerdict(ov), at)
	j.entries = append(j.entries, e)
	j.bindings.Order = &release.OrderBindingSeen{OrderID: j.order.OrderID, OrderRevision: j.order.OrderRevision, OrderHash: j.order.OrderHash,
		Status: ov.Status}
	if err = j.note(shipment.GuardOrder, refused); err != nil {
		return nil, err
	}
	return j, nil
}

// releaseRoots locks, after shipment sh (held FOR UPDATE by the caller), the order's fulfilment root
// FOR UPDATE, reads what the order's confirmed shipments consumed, and locks the shipment's release
// of releaseScope FOR UPDATE (nil when it has none): FUL's own roots before the authority guard.
func releaseRoots(ctx context.Context, exec bentopg.Executor, sh *shipment.Shipment, releaseScope string) (shipment.Consumed, *release.Release, error) {
	sc := scope(ctx)
	if err := postgres.LockFulfilment(ctx, exec, sc, sh.Order.OrderID); err != nil {
		return shipment.Consumed{}, nil, err
	}
	var refs []shipment.DeliveryRef
	var ids []string
	for _, u := range sh.Deliveries() {
		refs = append(refs, u.Ref)
	}
	for _, u := range sh.Releases() {
		ids = append(ids, u.ID)
	}
	consumed, err := postgres.LoadConsumed(ctx, exec, sc, sh.Order.OrderID, refs, ids)
	if err != nil {
		return consumed, nil, err
	}
	rel, err := postgres.LoadRelease(ctx, exec, sc, sh.ID, releaseScope, postgres.ForUpdate)
	return consumed, rel, err
}
