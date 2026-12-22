package application

import (
	"context"
	"errors"
	"slices"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/consolidation"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	stkapi "go.idp.xyz/idp-brant/internal/contexts/stk/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// prepareCommand runs shipment.prepare. Before the transaction it reads the order from TRD
// (ActiveOrderRef v1: whether it serves new work and at which binding; OrderRevisionRef v1 of that
// binding: the lines with their prices, the address roles and the notify party, S5R-D35, D40), the
// releases from QLT, the delivery lines from PUR and the end user the request states from PTY
// (PartyRef v1, S5R-D40); inside it, it locks the shipment its ID names, or else opens and locks the
// order's fulfilment root, reads what the order's confirmed shipments consumed, decides, re-checks the
// order with OrderGuard v1 and writes the shipment with the price of each line at the order revision
// it binds (S5-03b). Nothing is reserved: shipment.confirm decides again.
//
// S7-12: a shipment has a formal number from its first preparation (booking needs it). After the
// reads, the preparation judges the shipment on FUL's own rows as read and, when it would prepare
// it, POL issues the number (prepareNumber); the transaction stores it with the shipment.
type prepareCommand struct {
	s          Service
	cmd        api.PrepareShipment
	req        shipment.Request
	order      *shipment.OrderFact
	prices     shipment.PriceFact
	releases   map[string]shipment.ReleaseFact
	deliveries map[shipment.DeliveryRef]shipment.DeliveryFact
	endUser    *shipment.PartyFact
	stock      []shipment.StockLineFact
	stockOn    bool
	existing   *shipment.Shipment
	consumed   shipment.Consumed
	replay     bool
	number     string // the shipment's number POL issued in the preparation (S7-12)
}

func (h *prepareCommand) rejectMixedProfiles(ctx context.Context) error {
	ids := append([]string(nil), h.cmd.OrderIDs...)
	named := false
	for _, id := range ids {
		if id == h.req.OrderID {
			named = true
		}
	}
	if !named {
		return kernel.Reject(kernel.CodeSchemaInvalid, "/args/order_ids", "order_ids includes order_id")
	}
	orders, err := h.s.Upstream.Orders.ResolveActiveOrders(ctx, ids)
	if err != nil {
		return err
	}
	profiles := make([]string, 0, len(ids))
	for _, id := range ids {
		f, ok := orders[id]
		if !ok {
			return kernel.Reject(kernel.CodeReferenceInvalid, "/args/order_ids", "No order the actor reads")
		}
		profiles = append(profiles, f.DocumentProfile)
	}
	if _, err = plugin.Uniform(profiles, "/args/order_id"); err != nil {
		return err
	}
	return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/order_ids", "A shipment prepares one order")
}

// Prepare reads what the shipment is judged on from FUL's upstreams (prepareFacts: api reads, no
// lock), then has its number issued (prepareNumber, S7-12).
func (h *prepareCommand) Prepare(ctx context.Context) error {
	h.number = ""
	if err := h.prepareFacts(ctx); err != nil {
		return err
	}
	return h.prepareNumber(ctx)
}

// prepareNumber judges the preparation with judge on FUL's own rows as read — the shipment its ID
// names and what the order's confirmed shipments consumed — with who prepares it, and, when it
// would prepare the shipment, POL issues the shipment's number (S7-12; number.issue as the preparer,
// NumberIssue v1, R49; document type shipment and no sequence: the company's rule in force for the
// type, no other; business reference the shipment ID, so a preparation that does not commit and is
// sent again is prepared with the same number). TRD's OrderGuard runs in the transaction only, no
// row of another context is locked here. A preparation the state as read refuses, or answers from
// the stored shipment, takes no number and is not refused here: the transaction decides, as
// before.
func (h *prepareCommand) prepareNumber(ctx context.Context) error {
	prepares := false
	err := h.s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc := scope(ctx)
		s, err := postgres.LoadShipment(ctx, exec, sc, h.req.ID, postgres.NoLock)
		if err != nil || s != nil {
			return err // answered from the stored shipment: no number
		}
		refs, ids := h.consumedRefs()
		consumed, err := postgres.LoadConsumed(ctx, exec, sc, h.req.OrderID, refs, ids)
		if err != nil {
			return err
		}
		s, _, err = h.judge(d, consumed)
		prepares = s != nil
		return err
	})
	if err != nil || !prepares {
		return passed(err) // the transaction decides, and takes no number
	}
	issued, err := h.s.Upstream.Documents.Numbers.IssueNumber(ctx, polapi.IssueNumber{IdempotencyKey: numberKey(api.CommandPrepareShipment,
		h.cmd.IdempotencyKey), DocumentType: polapi.DocumentTypeShipment, BusinessRef: h.req.ID})
	if err != nil {
		return polapi.AtDocument(err, "/args/shipment_id")
	}
	h.number = issued.ObjectID
	return nil
}

// judge judges the preparation on consumed — what the order's confirmed shipments consumed, as read
// or as held under the order's fulfilment root — and the upstream facts read before: every check of
// the command after the shipment its ID names and before TRD's OrderGuard, in its order. It returns
// the shipment the command prepares, without its number, and the price of each line.
func (h *prepareCommand) judge(d authorization.Decision, consumed shipment.Consumed) (*shipment.Shipment, map[string]shipment.Price, error) {
	s, err := shipment.Prepare(h.req, shipment.Inputs{Order: h.order, Releases: h.releases, Deliveries: h.deliveries, EndUser: h.endUser,
		Consumed: consumed, Preparer: d.Actor, Epoch: d.Epoch, Team: d.Team, Now: h.s.Clock.Now(), StockEnabled: h.stockOn, Stock: h.stock})
	if err != nil {
		return nil, nil, err
	}
	prices, err := s.Prices(h.prices)
	if err != nil {
		return nil, nil, err
	}
	return s, prices, nil
}

// consumedRefs are the delivery lines and the quality releases the request's lines name, whose
// consumption the shipment is judged on.
func (h *prepareCommand) consumedRefs() ([]shipment.DeliveryRef, []string) {
	var refs []shipment.DeliveryRef
	var ids []string
	for _, l := range h.req.Lines {
		if l.Delivery.DeliveryID != "" {
			refs = append(refs, l.Delivery)
		}
		if l.ReleaseID != "" {
			ids = append(ids, l.ReleaseID)
		}
	}
	return refs, ids
}

// prepareFacts reads the upstream facts of the preparation, before its transaction.
func (h *prepareCommand) prepareFacts(ctx context.Context) error {
	var taken bool
	err := h.s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		s, err := postgres.LoadShipment(ctx, exec, scope(ctx), h.req.ID, postgres.NoLock)
		taken = s != nil
		return err
	})
	if err != nil || taken {
		return err
	}
	if len(h.cmd.OrderIDs) > 1 {
		// Mixed profiles are DOCUMENT_PROFILE_MISMATCH. A uniform list is still one shipment of
		// one order: the platform does not consolidate orders in this command.
		return h.rejectMixedProfiles(ctx)
	}
	if h.req.Route == shipment.RouteStock {
		if h.s.Upstream.Stock == nil {
			return nil
		}
		return h.prepareStock(ctx)
	}
	if h.req.Route != shipment.RouteSupplierDirect {
		return nil
	}
	orderIDs := []string{h.req.OrderID}
	if len(h.cmd.OrderIDs) > 0 {
		orderIDs = append([]string(nil), h.cmd.OrderIDs...)
		named := false
		for _, id := range orderIDs {
			if id == h.req.OrderID {
				named = true
			}
		}
		if !named {
			return kernel.Reject(kernel.CodeSchemaInvalid, "/args/order_ids", "order_ids includes order_id")
		}
	}
	orders, err := h.s.Upstream.Orders.ResolveActiveOrders(ctx, orderIDs)
	if err != nil {
		return err
	}
	if f, ok := orders[h.req.OrderID]; ok {
		var rev *trdapi.OrderRevisionFact
		if f.Code == "" {
			if rev, err = h.s.boundRevision(ctx, f.Binding); err != nil {
				return err
			}
		}
		h.order, h.prices = orderFact(f, rev), priceFact(rev)
	}
	if u := h.req.EndUser; u != nil {
		got, err := h.s.Upstream.Documents.Parties.ResolveParties(ctx, ptyapi.Resolve{PartyIDs: []string{u.PartyID}})
		if err != nil {
			return err
		}
		if p, ok := got.Parties[u.PartyID]; ok {
			h.endUser = &shipment.PartyFact{PartyID: p.PartyID, Status: p.Status, Revision: p.Revision}
		}
	}
	var ids []string
	var refs []api.DeliveryLineRef
	for _, l := range h.cmd.Lines {
		if !slices.Contains(ids, l.QualityReleaseID) {
			ids = append(ids, l.QualityReleaseID)
		}
		if !slices.Contains(refs, l.SupplierDelivery) {
			refs = append(refs, l.SupplierDelivery)
		}
	}
	releases, err := h.s.Upstream.Releases.ResolveReleases(ctx, ids, h.s.Clock.Now())
	if err != nil {
		return err
	}
	h.releases = map[string]shipment.ReleaseFact{}
	for _, r := range releases {
		h.releases[r.Ref.ReleaseID] = releaseFact(r)
	}
	lines, err := h.s.Upstream.Deliveries.ResolveDeliveryLines(ctx, refs)
	if err != nil {
		return err
	}
	// A delivery line keeps the version its first shipment line names; the domain refuses another.
	h.deliveries = map[shipment.DeliveryRef]shipment.DeliveryFact{}
	for _, l := range h.cmd.Lines {
		ref := shipment.DeliveryRef{DeliveryID: l.SupplierDelivery.DeliveryID, LineID: l.SupplierDelivery.LineID}
		if _, seen := h.deliveries[ref]; seen {
			continue
		}
		if got, ok := lines[l.SupplierDelivery]; ok {
			h.deliveries[ref] = deliveryFact(got)
		}
	}
	return nil
}

// prepareStock reads the order and, for each line, STK's availability. It does not read a delivery
// or a quality release. The read is before FUL's transaction and writes nothing.
func (h *prepareCommand) prepareStock(ctx context.Context) error {
	orders, err := h.s.Upstream.Orders.ResolveActiveOrders(ctx, []string{h.req.OrderID})
	if err != nil {
		return err
	}
	if f, ok := orders[h.req.OrderID]; ok {
		var rev *trdapi.OrderRevisionFact
		if f.Code == "" {
			if rev, err = h.s.boundRevision(ctx, f.Binding); err != nil {
				return err
			}
		}
		h.order, h.prices = orderFact(f, rev), priceFact(rev)
	}
	if u := h.req.EndUser; u != nil {
		got, err := h.s.Upstream.Documents.Parties.ResolveParties(ctx, ptyapi.Resolve{PartyIDs: []string{u.PartyID}})
		if err != nil {
			return err
		}
		if p, ok := got.Parties[u.PartyID]; ok {
			h.endUser = &shipment.PartyFact{PartyID: p.PartyID, Status: p.Status, Revision: p.Revision}
		}
	}
	h.stock = make([]shipment.StockLineFact, len(h.req.Lines))
	h.stockOn = true
	if h.order == nil {
		return nil
	}
	for i, l := range h.req.Lines {
		if l.Stock == nil {
			continue
		}
		sku := skuOf(h.order, l.OrderLineID)
		if sku == "" {
			continue
		}
		av, err := h.s.Upstream.Stock.ResolveAvailability(ctx, stkapi.AvailabilityQuery{SkuID: sku,
			LocationID: l.Stock.LocationID, BatchID: l.Stock.BatchID, CustodyKind: l.Stock.CustodyKind, Quantity: postgres.Text(l.Quantity)})
		if err != nil {
			return err
		}
		fact := shipment.StockLineFact{Enabled: av.Enabled, UnitID: av.UnitID, UnitRevision: av.UnitRevision}
		if av.Enabled {
			if fact.OnHand, err = qtyText(av.OnHand); err != nil {
				return err
			}
			if fact.Reserved, err = qtyText(av.Reserved); err != nil {
				return err
			}
			if fact.Available, err = qtyText(av.Available); err != nil {
				return err
			}
		}
		h.stock[i] = fact
	}
	return nil
}

func skuOf(order *shipment.OrderFact, lineID string) string {
	if order == nil {
		return ""
	}
	for _, l := range order.Lines {
		if l.LineID == lineID {
			return l.SkuID
		}
	}
	return ""
}

func qtyText(s string) (kernel.Decimal, error) {
	if s == "" {
		return kernel.Decimal{}, nil
	}
	return kernel.ParseDecimal(s, kernel.QuantityFormat)
}

func (h *prepareCommand) Lock(ctx context.Context, exec bentopg.Executor) error {
	h.existing, h.consumed, h.replay = nil, shipment.Consumed{}, false
	sc := scope(ctx)
	s, err := postgres.LoadShipment(ctx, exec, sc, h.req.ID, postgres.ForUpdate)
	if err != nil || s != nil {
		h.existing = s
		return err
	}
	p, err := identity.FromContext(ctx)
	if err != nil {
		return err
	}
	if err = postgres.OpenFulfilment(ctx, exec, sc, h.req.OrderID, p.Actor, h.s.Clock.Now()); err != nil {
		return err
	}
	refs, ids := h.consumedRefs()
	h.consumed, err = postgres.LoadConsumed(ctx, exec, sc, h.req.OrderID, refs, ids)
	return err
}

func (h *prepareCommand) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if s := h.existing; s != nil {
		if !d.Sees(s.OwnerActor, s.OwnerTeam) {
			return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/shipment_id", "")
		}
		if err := s.Answer(h.req.RequestHash, d.Actor); err != nil {
			return action.Outcome{}, err
		}
		h.replay = true
		return action.Outcome{ObjectID: s.ID, RowVersion: s.RowVersion, Status: s.Status}, nil
	}
	s, prices, err := h.judge(d, h.consumed)
	if err != nil {
		return action.Outcome{}, err
	}
	v, err := h.s.Upstream.Orders.GuardOrder(ctx, exec, binding(s.Order))
	if err != nil {
		return action.Outcome{}, err
	}
	if _, err = shipment.CheckOrder(s.Order, orderVerdict(v), "/args/order_id"); err != nil {
		return action.Outcome{}, err
	}
	if !shipment.DocumentNumber(h.number) {
		return action.Outcome{}, errNumberNotPrepared
	}
	s.Number = h.number
	if err = postgres.InsertShipment(ctx, exec, scope(ctx), s); err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.InsertPrices(ctx, exec, scope(ctx), s, prices); err != nil {
		return action.Outcome{}, err
	}
	return action.Outcome{ObjectID: s.ID, RowVersion: s.RowVersion, Status: s.Status}, nil
}

// errNumberNotPrepared is how the transaction of shipment.prepare says that it would prepare the
// shipment and its preparation took no number, because what the order's shipments consumed as read
// was what the preparation would be refused on and a command that committed meanwhile changed that.
// It never leaves PrepareShipment: the command is prepared again on what was committed.
var errNumberNotPrepared = errors.New("ful: the preparation creates a shipment its preparation took no number for")

// PrepareShipment prepares a shipment of an active order (shipment.prepare; SM-FUL-SHIPMENT, R27,
// R26, R59, D-10, BT11; S5R-D35 the bound revision, S5R-D40 the notify party and the stated end
// user) with its formal number (S7-12; POL document type shipment). Prepared again when the
// transaction would prepare a shipment its preparation took no number for (errNumberNotPrepared):
// what made the preparation pass has committed by then — the transaction read after it under the
// order's fulfilment root — so the next preparation reads it. A third finding is not expected; it is
// answered as the conflict a caller retries on.
func (s Service) PrepareShipment(ctx context.Context, cmd api.PrepareShipment) (api.ShipmentReceipt, error) {
	for attempt := 1; ; attempt++ {
		res, err := s.prepareShipment(ctx, cmd)
		if errors.Is(err, errNumberNotPrepared) {
			if attempt < 3 {
				continue
			}
			err = kernel.Reject(kernel.CodeVersionConflict, "/args/shipment_id", "")
			if auditErr := s.Ledger.AuditRejected(ctx, api.CommandPrepareShipment, cmd.ShipmentID, kernel.CodeVersionConflict); auditErr != nil {
				err = errors.Join(err, auditErr)
			}
		}
		if err != nil {
			return api.ShipmentReceipt{}, err
		}
		return res, nil
	}
}

func (s Service) prepareShipment(ctx context.Context, cmd api.PrepareShipment) (api.ShipmentReceipt, error) {
	h := &prepareCommand{s: s, cmd: cmd}
	err := cmd.Validate()
	if err == nil {
		h.req = shipment.Request{ID: cmd.ShipmentID, OrderID: cmd.OrderID, Route: cmd.Route, RequestHash: requestHash(cmd)}
		if u := cmd.EndUserParty; u != nil {
			h.req.EndUser = &shipment.PartyRef{PartyID: u.PartyID, Revision: u.Revision}
		}
		for _, l := range cmd.Lines {
			q, _ := api.Quantity(l.Quantity)
			line := shipment.RequestLine{ID: l.LineID, OrderLineID: l.OrderLineID, Quantity: q,
				Delivery: shipment.DeliveryRef{DeliveryID: l.SupplierDelivery.DeliveryID, LineID: l.SupplierDelivery.LineID},
				Version:  l.SupplierDelivery.Version, ReleaseID: l.QualityReleaseID}
			if l.Stock != nil {
				line.Stock = &shipment.StockPlace{LocationID: l.Stock.LocationID, BatchID: l.Stock.BatchID, CustodyKind: l.Stock.CustodyKind,
					ReservationID: l.Stock.ReservationID}
			}
			h.req.Lines = append(h.req.Lines, line)
		}
	}
	res, err := s.run(ctx, action.Command{Name: api.CommandPrepareShipment, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ShipmentID}, cmd, err, h)
	if err != nil {
		return api.ShipmentReceipt{}, err
	}
	res.Replayed = res.Replayed || h.replay
	return s.shipmentReceipt(ctx, res)
}

// packCommand runs packing.plan and packing.record_actual: it locks the shipment and records the
// packing (UL FUL-ActualPackage; BT11 "箱至订单数量一致").
//
// S7-03: a record that states apparel members (apparel, stated: the packages as the request gave
// them), and every record of an apparel shipment, is judged by the industry plugin's
// packing.validate.v1 (packing_apparel.go); before the transaction the command then reads the
// style of the assortment and the container specification (facts).
//
// S7-05: the actual packing of a shipment in a loaded consolidation, recorded again, opens a review of the
// consolidation, which it locks after the shipment (consolidation.go).
type packCommand struct {
	s        Service
	kind     string
	id       string
	expected int64
	packages []shipment.Package
	evidence []string
	sources  map[string]bool
	existing *shipment.Shipment
	in       *consolidation.Consolidation
	apparel  api.ApparelPacking
	stated   []api.Package
	facts    apparelFacts
}

func (h *packCommand) Prepare(ctx context.Context) error {
	var err error
	if h.sources, err = h.s.sources(ctx, h.evidence); err != nil {
		return err
	}
	h.facts = apparelFacts{}
	if h.apparel.Stated(h.stated) {
		h.facts, err = h.s.readApparel(ctx, h.apparel)
	}
	return err
}

func (h *packCommand) Lock(ctx context.Context, exec bentopg.Executor) error {
	h.in = nil
	var err error
	if h.existing, err = postgres.LoadShipment(ctx, exec, scope(ctx), h.id, postgres.ForUpdate); err != nil || h.kind != shipment.KindActual {
		return err
	}
	h.in, err = postgres.LoadStanding(ctx, exec, scope(ctx), h.id, postgres.ForUpdate)
	return err
}

func (h *packCommand) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	s := h.existing
	if s == nil || !d.Sees(s.OwnerActor, s.OwnerTeam) {
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/shipment_id", "")
	}
	from := s.RowVersion
	act := shipment.Act{By: d.Actor, Epoch: d.Epoch, At: h.s.Clock.Now()}
	var rec *shipment.Packing
	var err error
	if s.Apparel() || h.apparel.Stated(h.stated) {
		rec, err = h.packApparel(ctx, exec, s, act)
	} else {
		rec, err = s.Pack(h.kind, h.expected, h.packages, h.evidence, h.sources, act)
	}
	if err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.InsertPacking(ctx, exec, scope(ctx), s, rec, from); err != nil {
		return action.Outcome{}, conflict(err)
	}
	if h.in != nil && h.in.Status == consolidation.Loaded {
		if err = reviewConsolidation(ctx, exec, h.in, s.ID, s.Order.OrderID, s.Order.OrderRevision, consolidation.CausePackingRecordedAgain, act); err != nil {
			return action.Outcome{}, err
		}
	}
	return action.Outcome{ObjectID: s.ID, RowVersion: s.RowVersion, Status: s.Status}, nil
}

func packages(ps []api.Package) []shipment.Package {
	out := make([]shipment.Package, 0, len(ps))
	measure := func(s string) *kernel.Decimal {
		if s == "" {
			return nil
		}
		d, _ := api.Quantity(s)
		return &d
	}
	for _, p := range ps {
		k := shipment.Package{Cartons: p.Cartons, CartonFrom: p.CartonFrom, Gross: measure(p.GrossWeightKg), Net: measure(p.NetWeightKg),
			Volume: measure(p.VolumeCbm), Remainder: p.Remainder}
		for _, c := range p.Contents {
			q, _ := api.Quantity(c.QuantityPerCarton)
			k.Contents = append(k.Contents, shipment.Content{LineID: c.LineID, PerCarton: q, DyeLot: c.DyeLotNo})
		}
		out = append(out, k)
	}
	return out
}

func (s Service) pack(ctx context.Context, name, kind string, cmd api.Command, key, id string, expected int64, ps []api.Package, evidence []string,
	apparel api.ApparelPacking, validation error) (api.ShipmentReceipt, error) {
	h := &packCommand{s: s, kind: kind, id: id, expected: expected, evidence: slices.Clone(evidence)}
	if validation == nil {
		h.packages, h.apparel, h.stated = packages(ps), apparel, ps
	}
	res, err := s.run(ctx, action.Command{Name: name, IdempotencyKey: key, ObjectID: id}, cmd, validation, h)
	if err != nil {
		return api.ShipmentReceipt{}, err
	}
	return s.shipmentReceipt(ctx, res)
}

// PlanPacking records the planned packing of a prepared shipment (packing.plan).
func (s Service) PlanPacking(ctx context.Context, cmd api.PlanPacking) (api.ShipmentReceipt, error) {
	return s.pack(ctx, api.CommandPlanPacking, shipment.KindPlan, cmd, cmd.IdempotencyKey, cmd.ShipmentID, cmd.ExpectedVersion, cmd.Packages,
		cmd.EvidenceIDs, api.ApparelPacking{Assortment: cmd.Assortment, CartonSpec: cmd.CartonSpec, ContainerType: cmd.ContainerType,
			ContainerSpecRef: cmd.ContainerSpecRef}, cmd.Validate())
}

// RecordPacking records the actual packing of a prepared shipment (packing.record_actual; UL
// FUL-ActualPackage, R74).
func (s Service) RecordPacking(ctx context.Context, cmd api.RecordPacking) (api.ShipmentReceipt, error) {
	return s.pack(ctx, api.CommandRecordPacking, shipment.KindActual, cmd, cmd.IdempotencyKey, cmd.ShipmentID, cmd.ExpectedVersion, cmd.Packages,
		cmd.EvidenceIDs, api.ApparelPacking{Assortment: cmd.Assortment, CartonSpec: cmd.CartonSpec, ContainerType: cmd.ContainerType,
			ContainerSpecRef: cmd.ContainerSpecRef}, cmd.Validate())
}

// cancelCommand runs shipment.cancel: it locks the shipment and cancels it (SM-FUL-SHIPMENT
// prepared → cancelled). S7-05: it then opens a review of the consolidation the shipment is in, which it
// locks after the shipment.
type cancelCommand struct {
	s        Service
	cmd      api.CancelShipment
	existing *shipment.Shipment
	in       *consolidation.Consolidation
}

func (h *cancelCommand) Lock(ctx context.Context, exec bentopg.Executor) error {
	h.in = nil
	var err error
	if h.existing, err = postgres.LoadShipment(ctx, exec, scope(ctx), h.cmd.ShipmentID, postgres.ForUpdate); err != nil {
		return err
	}
	h.in, err = postgres.LoadStanding(ctx, exec, scope(ctx), h.cmd.ShipmentID, postgres.ForUpdate)
	return err
}

func (h *cancelCommand) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	s := h.existing
	if s == nil || !d.Sees(s.OwnerActor, s.OwnerTeam) {
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/shipment_id", "")
	}
	from := s.RowVersion
	act := shipment.Act{By: d.Actor, Epoch: d.Epoch, At: h.s.Clock.Now()}
	if err := s.Cancel(h.cmd.ExpectedVersion, h.cmd.Reason, act); err != nil {
		return action.Outcome{}, err
	}
	if err := postgres.CancelShipment(ctx, exec, scope(ctx), s, from); err != nil {
		return action.Outcome{}, conflict(err)
	}
	if h.in != nil {
		if err := reviewConsolidation(ctx, exec, h.in, s.ID, s.Order.OrderID, s.Order.OrderRevision, consolidation.CauseShipmentCancelled, act); err != nil {
			return action.Outcome{}, err
		}
	}
	return action.Outcome{ObjectID: s.ID, RowVersion: s.RowVersion, Status: s.Status}, nil
}

// CancelShipment cancels a prepared shipment (shipment.cancel).
func (s Service) CancelShipment(ctx context.Context, cmd api.CancelShipment) (api.ShipmentReceipt, error) {
	h := &cancelCommand{s: s, cmd: cmd}
	res, err := s.run(ctx, action.Command{Name: api.CommandCancelShipment, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ShipmentID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), h)
	if err != nil {
		return api.ShipmentReceipt{}, err
	}
	return s.shipmentReceipt(ctx, res)
}

// shipmentReceipt completes res with the order the stored shipment binds and, for a confirmed one,
// the extension points its confirmation recorded as not wired.
func (s Service) shipmentReceipt(ctx context.Context, res api.Receipt) (api.ShipmentReceipt, error) {
	out := api.ShipmentReceipt{Receipt: res, UncheckedGuards: []string{}}
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		sh, err := postgres.LoadShipment(ctx, exec, scope(ctx), res.ObjectID, postgres.NoLock)
		if err != nil || sh == nil {
			return err
		}
		out.Order = api.OrderBinding{OrderID: sh.Order.OrderID, OrderRevision: sh.Order.OrderRevision, OrderHash: sh.Order.OrderHash}
		if sh.Confirmation != nil {
			out.UncheckedGuards = slices.Clone(sh.Confirmation.Unchecked)
		}
		return nil
	})
	return out, err
}

func releaseRef(id string) qltapi.QualityReleaseRef { return qltapi.QualityReleaseRef{ReleaseID: id} }
