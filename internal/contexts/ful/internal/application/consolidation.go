package application

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/consolidation"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Container consolidations (WBS S7-05; FUL-AGG-ContainerConsolidation, SM-FUL-CONSOLIDATION,
// SM-FUL-CONSOLIDATION-REVIEW, FUL-INV-008, FUL-INV-009). A consolidation is seen by whoever sees every
// shipment that is or was in it, as shipment.get decides it, and by nobody else: no owner of its own, so
// it never names an order to an actor its shipment is not shown to.
//
// Lock order: a consolidation comes last of FUL's own roots. consolidation.plan and
// consolidation.record_loaded lock the shipments they judge FOR SHARE, in shipment ID order, then the
// consolidation FOR UPDATE; consolidation.cancel and consolidation.settle_review lock the consolidation
// alone and then read its shipments. The commands that change a shipment lock its standing consolidation
// after it, and after the fulfilment root and the release where they take them: FOR SHARE in
// shipment.confirm, FOR UPDATE in packing.record_actual, shipment.cancel and shipment_review.open, which
// open its reviews. The authority guard follows, then the POL container_spec revision and TRD's orders in
// order ID order, FOR SHARE. So a shipment under one of those locks joins no consolidation meanwhile, and
// what a consolidation was judged on holds until it commits.

var consolidationCmds = []string{api.CommandPlanConsolidation, api.CommandRecordConsolidationLoaded, api.CommandCancelConsolidation,
	api.CommandSettleConsolidationReview}

// consolidationRules: consolidation.plan is human or AI, as packing.plan is; what the container took, and
// what becomes of it, is a person's (humanOnlyCommands).
func consolidationRules() []authorization.Rule {
	return []authorization.Rule{
		{Command: api.CommandPlanConsolidation, Permission: api.CommandPlanConsolidation, ActorKinds: humanOrAgent},
		authorization.HumanOnly(api.CommandRecordConsolidationLoaded, api.CommandRecordConsolidationLoaded),
		authorization.HumanOnly(api.CommandCancelConsolidation, api.CommandCancelConsolidation),
		authorization.HumanOnly(api.CommandSettleConsolidationReview, api.CommandSettleConsolidationReview),
		{Command: api.CommandGetConsolidation, Permission: api.PermissionRead, ActorKinds: anyActor},
		{Command: api.CommandListConsolidations, Permission: api.PermissionRead, ActorKinds: anyActor},
	}
}

// consolidationRequest is request() for the consolidation commands.
func consolidationRequest(cmd api.Command) (name, key string, args any, ok bool) {
	switch c := cmd.(type) {
	case api.PlanConsolidation:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandPlanConsolidation, key, c, true
	case api.RecordConsolidationLoaded:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandRecordConsolidationLoaded, key, c, true
	case api.CancelConsolidation:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandCancelConsolidation, key, c, true
	case api.SettleConsolidationReview:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandSettleConsolidationReview, key, c, true
	}
	return "", "", nil, false
}

// consolidationVisible is Visible for the consolidation commands, whose results name the consolidation.
func consolidationVisible(ctx context.Context, exec bentopg.Executor, d authorization.Decision, command, id string) (ok, handled bool, err error) {
	if !slices.Contains(consolidationCmds, command) {
		return false, false, nil
	}
	ok, err = seesConsolidation(ctx, exec, d, id)
	return ok, true, err
}

// seesConsolidation reports whether d's actor sees consolidation id: every shipment that is or was in it.
func seesConsolidation(ctx context.Context, exec bentopg.Executor, d authorization.Decision, id string) (bool, error) {
	owners, err := postgres.ConsolidationOwners(ctx, exec, scope(ctx), id)
	return err == nil && len(owners) > 0 && !slices.ContainsFunc(owners, func(o postgres.Owner) bool { return !d.Sees(o.Actor, o.Team) }), err
}

const atConsolidation = "/args/consolidation_id"

// seen refuses a consolidation that does not exist or d's actor does not see (NOT_FOUND).
func seen(ctx context.Context, exec bentopg.Executor, d authorization.Decision, c *consolidation.Consolidation) error {
	if c != nil {
		if ok, err := seesConsolidation(ctx, exec, d, c.ID); ok || err != nil {
			return err
		}
	}
	return kernel.Reject(kernel.CodeNotFound, atConsolidation, "")
}

// candidates locks shipments ids FOR SHARE, in shipment ID order, and returns them in the order of ids,
// each with its current booking and its standing consolidation.
func candidates(ctx context.Context, exec bentopg.Executor, ids []string) ([]consolidation.Candidate, error) {
	sc := scope(ctx)
	out := make([]consolidation.Candidate, len(ids))
	for _, id := range slices.Sorted(slices.Values(ids)) {
		x := consolidation.Candidate{ID: id}
		var err error
		if x.Shipment, err = postgres.LoadShipment(ctx, exec, sc, id, postgres.ForShare); err != nil {
			return nil, err
		}
		if x.Booking, err = postgres.CurrentBooking(ctx, exec, sc, id); err != nil {
			return nil, err
		}
		out[slices.Index(ids, id)] = x
	}
	standing, err := postgres.StandingConsolidations(ctx, exec, sc, ids)
	for i := range out {
		out[i].Standing = standing[out[i].ID]
	}
	return out, err
}

// staleOrders asks TRD whether the order of each of shipments ss that is still prepared serves the
// revision the shipment binds, and holds the orders FOR SHARE, in order ID order, until FUL commits
// (OrderGuard v1, R27). It returns TRD's refusals by shipment ID.
func (s Service) staleOrders(ctx context.Context, exec bentopg.Executor, ss []*shipment.Shipment) (map[string]*kernel.Rejection, error) {
	ss = slices.SortedStableFunc(slices.Values(ss), func(a, b *shipment.Shipment) int { return strings.Compare(a.Order.OrderID, b.Order.OrderID) })
	out := map[string]*kernel.Rejection{}
	for _, sh := range ss {
		if sh.Status != shipment.StatusPrepared {
			continue
		}
		v, err := s.Upstream.Orders.GuardOrder(ctx, exec, binding(sh.Order))
		if err != nil {
			return nil, err
		}
		if _, err = shipment.CheckOrder(sh.Order, orderVerdict(v), ""); err != nil {
			rej, ok := kernel.AsRejection(err)
			if !ok {
				return nil, err
			}
			out[sh.ID] = rej
		}
	}
	return out, nil
}

// guardLoad re-checks in FUL's transaction what a plan or a loading of c rests on: its container
// specification at path atSpec (guardContainer) and the order of every shipment of cs, at the path at
// gives it.
func (s Service) guardLoad(ctx context.Context, exec bentopg.Executor, c *consolidation.Consolidation, atSpec, instead string, cs []consolidation.Candidate,
	at func(int) string) error {
	if err := s.guardContainer(ctx, exec, c.Container, atSpec); err != nil {
		return notInForce(err, atSpec, instead)
	}
	ss := make([]*shipment.Shipment, len(cs))
	for i, x := range cs {
		ss[i] = x.Shipment
	}
	stale, err := s.staleOrders(ctx, exec, ss)
	if err != nil {
		return err
	}
	for i, x := range cs {
		if rej := stale[x.ID]; rej != nil {
			return kernel.RejectAs(rej.Code, rej.Category, at(i), "Shipment "+x.ID+": "+rej.Fields[0].Reason)
		}
	}
	return nil
}

// notInForce words POL's refusal err of a container specification at path at: what to do instead.
func notInForce(err error, at, instead string) error {
	if rej, ok := kernel.AsRejection(err); ok {
		return kernel.RejectAs(rej.Code, rej.Category, at, "The container specification is not in force: "+instead)
	}
	return err
}

func capacity(c shipment.ContainerSpec) plugin.PackingContainer {
	return plugin.PackingContainer{ContainerType: c.Type, NetVolumeCbm: c.NetVolume, PayloadKg: c.Payload}
}

// overloaded words the domain's *consolidation.Overload as packing.validate.v1 does, and by how much the
// load is too large.
func overloaded(err error) error {
	var o *consolidation.Overload
	if !errors.As(err, &o) {
		return err
	}
	var beyond []string
	volume, gross := o.Load.Excess(o.Container)
	if !volume.IsZero() {
		beyond = append(beyond, volume.String()+" CBM")
	}
	if !gross.IsZero() {
		beyond = append(beyond, gross.String()+" KG")
	}
	return api.Reject(api.CodeContainerCapacityExceeded, o.Path,
		capacity(o.Container).Load(o.Load.Cartons, o.Load.Volume, o.Load.Gross)+": "+strings.Join(beyond, " and ")+" too much")
}

func consolidationOutcome(c *consolidation.Consolidation) action.Outcome {
	return action.Outcome{ObjectID: c.ID, RowVersion: c.RowVersion, Status: c.Status}
}

// planConsolidation runs consolidation.plan. Before the transaction it reads the container specification
// from POL. Inside it, it locks the shipments it names and the consolidation, judges the plan
// (consolidation.Plan) and re-checks the specification and the orders. Two plans racing for a shipment
// meet on the unique index of standing members: the ledger runs the second again, which then finds the
// shipment in the first's consolidation.
type planConsolidation struct {
	s        Service
	cmd      api.PlanConsolidation
	req      consolidation.Request
	existing *consolidation.Consolidation
	cs       []consolidation.Candidate
	replay   bool
}

const nameSpecInForce = "name the revision that is"

func (h *planConsolidation) Prepare(ctx context.Context) error {
	var err error
	h.req.Container, h.req.Refused, err = h.s.readContainer(ctx, h.cmd.ContainerSpecRef)
	h.req.Refused = notInForce(h.req.Refused, atContainerSpec, nameSpecInForce)
	return err
}

func (h *planConsolidation) Lock(ctx context.Context, exec bentopg.Executor) error {
	h.existing, h.replay = nil, false
	var err error
	if h.cs, err = candidates(ctx, exec, h.cmd.ShipmentIDs); err != nil {
		return err
	}
	h.existing, err = postgres.LoadConsolidation(ctx, exec, scope(ctx), h.req.ID, postgres.ForUpdate)
	return err
}

func (h *planConsolidation) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	store := postgres.InsertConsolidation
	if h.existing != nil || h.cmd.ExpectedVersion != 0 {
		if err := seen(ctx, exec, d, h.existing); err != nil {
			return action.Outcome{}, err
		}
		if h.cmd.ExpectedVersion == 0 {
			h.replay = true
			return consolidationOutcome(h.existing), h.existing.Answer(h.req.RequestHash, d.Actor)
		}
		store = postgres.ReviseConsolidation
	}
	for i, x := range h.cs {
		if x.Shipment != nil && !d.Sees(x.Shipment.OwnerActor, x.Shipment.OwnerTeam) {
			h.cs[i].Shipment = nil
		}
	}
	c, err := consolidation.Plan(h.existing, h.req, h.cs, shipment.Act{By: d.Actor, Epoch: d.Epoch, At: h.s.Clock.Now()})
	if err != nil {
		return action.Outcome{}, overloaded(err)
	}
	if err = h.s.guardLoad(ctx, exec, c, atContainerSpec, nameSpecInForce, h.cs, func(i int) string {
		return "/args/shipment_ids/" + strconv.Itoa(i)
	}); err != nil {
		return action.Outcome{}, err
	}
	if err = store(ctx, exec, scope(ctx), c); err != nil {
		return action.Outcome{}, conflict(err)
	}
	return consolidationOutcome(c), nil
}

// PlanConsolidation plans a consolidation or replaces the shipments and the container of a planned one
// (consolidation.plan; SM-FUL-CONSOLIDATION → planned). Human or AI.
func (s Service) PlanConsolidation(ctx context.Context, cmd api.PlanConsolidation) (api.Receipt, error) {
	h := &planConsolidation{s: s, cmd: cmd, req: consolidation.Request{ID: cmd.ConsolidationID, Expected: cmd.ExpectedVersion,
		ContainerType: cmd.ContainerType, Note: cmd.Note, RequestHash: requestHash(cmd)}}
	res, err := s.run(ctx, action.Command{Name: api.CommandPlanConsolidation, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ConsolidationID,
		Reason: cmd.Note}, cmd, cmd.Validate(), h)
	res.Replayed = res.Replayed || (err == nil && h.replay)
	return res, err
}

// loadConsolidation runs consolidation.record_loaded (human only). Before the transaction it asks EVD
// about the evidence. Inside it, it reads which shipments the consolidation holds, locks them and then
// the consolidation: when that moved on in between, the version the actor expects is not the one judged.
type loadConsolidation struct {
	s        Service
	cmd      api.RecordConsolidationLoaded
	sources  map[string]bool
	version  int64 // the row version the shipments were read at
	cs       []consolidation.Candidate
	existing *consolidation.Consolidation
}

func (h *loadConsolidation) Prepare(ctx context.Context) error {
	var err error
	h.sources, err = h.s.sources(ctx, h.cmd.EvidenceIDs)
	return err
}

func (h *loadConsolidation) Lock(ctx context.Context, exec bentopg.Executor) error {
	h.existing = nil
	c, err := postgres.LoadConsolidation(ctx, exec, scope(ctx), h.cmd.ConsolidationID, postgres.NoLock)
	if err != nil || c == nil {
		return err
	}
	var ids []string
	for _, m := range c.Current() {
		ids = append(ids, m.ShipmentID)
	}
	h.version = c.RowVersion
	if h.cs, err = candidates(ctx, exec, ids); err != nil {
		return err
	}
	h.existing, err = postgres.LoadConsolidation(ctx, exec, scope(ctx), h.cmd.ConsolidationID, postgres.ForUpdate)
	return err
}

func (h *loadConsolidation) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	c := h.existing
	if err := seen(ctx, exec, d, c); err != nil {
		return action.Outcome{}, err
	}
	if c.RowVersion != h.version {
		return action.Outcome{}, conflict(postgres.ErrConflict)
	}
	at, _ := kernel.ParseTimestamp(h.cmd.LoadedAt) // Validate accepted it
	if err := c.RecordLoaded(h.cmd.ExpectedVersion, consolidation.Loading{ContainerNo: h.cmd.ContainerNo, SealNo: h.cmd.SealNo, LoadedAt: at,
		Evidence: h.cmd.EvidenceIDs, Recorded: shipment.Act{By: d.Actor, Epoch: d.Epoch, At: h.s.Clock.Now()}}, h.sources, h.cs); err != nil {
		return action.Outcome{}, overloaded(err)
	}
	if err := h.s.guardLoad(ctx, exec, c, atConsolidation, "plan the consolidation again with the revision that is", h.cs,
		func(int) string { return atConsolidation }); err != nil {
		return action.Outcome{}, err
	}
	if err := postgres.RecordLoading(ctx, exec, scope(ctx), c); err != nil {
		return action.Outcome{}, conflict(err)
	}
	return consolidationOutcome(c), nil
}

// RecordConsolidationLoaded records the loading of a planned consolidation with what was measured of its
// shipments (consolidation.record_loaded; SM-FUL-CONSOLIDATION planned → loaded). Human only.
func (s Service) RecordConsolidationLoaded(ctx context.Context, cmd api.RecordConsolidationLoaded) (api.Receipt, error) {
	return s.run(ctx, action.Command{Name: api.CommandRecordConsolidationLoaded, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ConsolidationID},
		cmd, cmd.Validate(), &loadConsolidation{s: s, cmd: cmd})
}

// decideConsolidation runs consolidation.cancel and consolidation.settle_review (human only): it locks
// the consolidation, reads how its shipments stand and hands both to decide.
type decideConsolidation struct {
	s        Service
	id       string
	decide   func(ctx context.Context, exec bentopg.Executor, c *consolidation.Consolidation, ss []*shipment.Shipment, by shipment.Act) error
	existing *consolidation.Consolidation
}

func (h *decideConsolidation) Lock(ctx context.Context, exec bentopg.Executor) error {
	var err error
	h.existing, err = postgres.LoadConsolidation(ctx, exec, scope(ctx), h.id, postgres.ForUpdate)
	return err
}

func (h *decideConsolidation) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	c := h.existing
	if err := seen(ctx, exec, d, c); err != nil {
		return action.Outcome{}, err
	}
	ss, err := heldShipments(ctx, exec, c)
	if err != nil {
		return action.Outcome{}, err
	}
	if err = h.decide(ctx, exec, c, ss, shipment.Act{By: d.Actor, Epoch: d.Epoch, At: kernel.Instant(h.s.Clock.Now())}); err != nil {
		return action.Outcome{}, conflict(err)
	}
	return consolidationOutcome(c), nil
}

// heldShipments reads the shipments c holds, in the order of its members, without a lock.
func heldShipments(ctx context.Context, exec bentopg.Executor, c *consolidation.Consolidation) ([]*shipment.Shipment, error) {
	var ss []*shipment.Shipment
	for _, m := range c.Current() {
		sh, err := postgres.LoadShipment(ctx, exec, scope(ctx), m.ShipmentID, postgres.NoLock)
		if err != nil {
			return nil, err
		}
		ss = append(ss, sh)
	}
	return ss, nil
}

// CancelConsolidation cancels a consolidation nothing of which was confirmed (consolidation.cancel;
// SM-FUL-CONSOLIDATION planned, loaded → cancelled). Human only.
func (s Service) CancelConsolidation(ctx context.Context, cmd api.CancelConsolidation) (api.Receipt, error) {
	h := &decideConsolidation{s: s, id: cmd.ConsolidationID, decide: func(ctx context.Context, exec bentopg.Executor, c *consolidation.Consolidation,
		ss []*shipment.Shipment, by shipment.Act) error {
		now := make([]consolidation.State, len(ss))
		for i, sh := range ss {
			now[i] = consolidation.State{ShipmentID: sh.ID, Status: sh.Status}
		}
		if err := c.Cancel(cmd.ExpectedVersion, cmd.Reason, now, by); err != nil {
			return err
		}
		return postgres.CancelConsolidation(ctx, exec, scope(ctx), c)
	}}
	return s.run(ctx, action.Command{Name: api.CommandCancelConsolidation, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ConsolidationID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), h)
}

// SettleConsolidationReview settles the open reviews of a consolidation (consolidation.settle_review;
// SM-FUL-CONSOLIDATION-REVIEW open → settled). TRD says in FUL's transaction which of its prepared
// shipments are stale. Human only.
func (s Service) SettleConsolidationReview(ctx context.Context, cmd api.SettleConsolidationReview) (api.Receipt, error) {
	h := &decideConsolidation{s: s, id: cmd.ConsolidationID, decide: func(ctx context.Context, exec bentopg.Executor, c *consolidation.Consolidation,
		ss []*shipment.Shipment, by shipment.Act) error {
		stale, err := s.staleOrders(ctx, exec, ss)
		if err != nil {
			return err
		}
		now := make([]consolidation.State, len(ss))
		for i, sh := range ss {
			now[i] = consolidation.State{ShipmentID: sh.ID, Status: sh.Status}
			if rej := stale[sh.ID]; rej != nil {
				now[i].Stale = rej.Code
			}
		}
		if err = c.Settle(cmd.ExpectedVersion, cmd.Disposition, cmd.Reason, now, by); err != nil {
			return err
		}
		return postgres.SettleConsolidationReviews(ctx, exec, scope(ctx), c, cmd.Disposition, cmd.Reason, by)
	}}
	return s.run(ctx, action.Command{Name: api.CommandSettleConsolidationReview, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.ConsolidationID,
		Reason: cmd.Reason}, cmd, cmd.Validate(), h)
}

// reviewConsolidation opens a review of c, which the caller locked FOR UPDATE: its member shipmentID, of
// order orderID, changed by cause, revision being the order revision the change is about.
func reviewConsolidation(ctx context.Context, exec bentopg.Executor, c *consolidation.Consolidation, shipmentID, orderID string, revision int64,
	cause string, by shipment.Act) error {
	c.Review(shipmentID, orderID, revision, cause, by)
	return postgres.OpenConsolidationReview(ctx, exec, scope(ctx), c)
}

// lockConsolidationsOf locks the standing consolidations of shipments ids FOR UPDATE, in consolidation ID
// order, after those shipments FOR SHARE, in shipment ID order: what the caller then writes about the
// shipments waits for no command that waits for the consolidations.
func lockConsolidationsOf(ctx context.Context, exec bentopg.Executor, ids []string) ([]*consolidation.Consolidation, error) {
	sc := scope(ctx)
	standing, err := postgres.StandingConsolidations(ctx, exec, sc, ids)
	if err != nil || len(standing) == 0 {
		return nil, err
	}
	in := map[string]bool{}
	for _, id := range slices.Sorted(slices.Values(ids)) {
		if standing[id] == "" {
			continue
		}
		if _, err = postgres.LoadShipment(ctx, exec, sc, id, postgres.ForShare); err != nil {
			return nil, err
		}
		in[standing[id]] = true
	}
	var out []*consolidation.Consolidation
	for _, id := range slices.Sorted(maps.Keys(in)) {
		c, err := postgres.LoadConsolidation(ctx, exec, sc, id, postgres.ForUpdate)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func loadView(l consolidation.Load) api.LoadView {
	v := api.LoadView{VolumeCbm: postgres.Text(l.Volume), GrossWeightKg: postgres.Text(l.Gross), NetWeightKg: postgres.Text(l.Net), CartonCount: l.Cartons,
		UnitID: l.UnitID}
	if l.UnitID != "" {
		v.Pieces = postgres.Text(l.Pieces)
	}
	return v
}

func orderRef(b shipment.OrderBinding) api.OrderBinding {
	return api.OrderBinding{OrderID: b.OrderID, OrderRevision: b.OrderRevision, OrderHash: b.OrderHash}
}

// GetConsolidation returns a consolidation the caller sees, audited as container_consolidation.get
// (ful.read): NOT_FOUND otherwise.
func (s Service) GetConsolidation(ctx context.Context, id string) (api.ConsolidationView, error) {
	if !kernel.ValidIdentifier(id) {
		return api.ConsolidationView{}, invalidID(s, ctx, api.CommandGetConsolidation)
	}
	var v api.ConsolidationView
	err := s.Ledger.Read(ctx, api.CommandGetConsolidation, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		c, err := postgres.LoadConsolidation(ctx, exec, scope(ctx), id, postgres.NoLock)
		if err != nil {
			return err
		}
		if err = seen(ctx, exec, d, c); err != nil {
			if rej, ok := kernel.AsRejection(err); ok {
				return kernel.Reject(rej.Code, "/id", "")
			}
			return err
		}
		ss, err := heldShipments(ctx, exec, c)
		if err != nil {
			return err
		}
		v = consolidationView(c)
		loads := make([]consolidation.Load, 0, len(ss))
		for i, m := range c.Current() {
			sh := ss[i]
			mv := api.ConsolidationMemberView{ShipmentID: sh.ID, ShipmentNumber: sh.Number, ShipmentStatus: sh.Status, Order: orderRef(sh.Order)}
			p := m.Measured
			if p == nil {
				p = consolidation.PackingOf(sh)
			}
			if p != nil {
				l := loadView(p.Load)
				mv.PackingKind, mv.PackingVersion, mv.Load = p.Kind, p.Seq, &l
				loads = append(loads, p.Load)
			}
			b, err := postgres.CurrentBooking(ctx, exec, scope(ctx), sh.ID)
			if err != nil {
				return err
			}
			if b != nil {
				bv := bookingView(b)
				mv.Booking = &bv
			}
			v.Members = append(v.Members, mv)
		}
		if len(loads) == len(ss) {
			t := consolidation.Sum(loads)
			tv := loadView(t)
			v.Totals = &tv
			v.VolumeUtilisationPct, v.PayloadUtilisationPct = capacity(c.Container).Utilisation(t.Volume, t.Gross)
		}
		return nil
	})
	return v, err
}

// consolidationView is c as the read shows it, without its members and their load.
func consolidationView(c *consolidation.Consolidation) api.ConsolidationView {
	k := c.Container
	v := api.ConsolidationView{ConsolidationID: c.ID, Status: c.Status, RowVersion: c.RowVersion, CustomerID: c.CustomerID, DocumentProfile: c.DocumentProfile,
		ContainerType: k.Type, ContainerSpecRef: api.ConfigRef{Kind: api.KindContainerSpec, ID: k.ID, Revision: k.Revision},
		NetVolumeCbm: postgres.Text(k.NetVolume), PayloadKg: postgres.Text(k.Payload), Members: []api.ConsolidationMemberView{}, Note: c.Note,
		Reviews: []api.ConsolidationReviewView{}, PlannedBy: c.Planned.By, PlannedAt: c.Planned.At}
	if r := c.Replanned; r != nil {
		v.RevisedBy, v.RevisedAt = &r.By, r.At
	}
	if l := c.Loading; l != nil {
		v.Loading = &api.ConsolidationLoadingView{ContainerNo: l.ContainerNo, SealNo: l.SealNo, LoadedAt: l.LoadedAt, EvidenceIDs: l.Evidence,
			RecordedBy: l.Recorded.By, RecordedAt: l.Recorded.At, AuthorityEpoch: l.Recorded.Epoch}
	}
	if x := c.Cancellation; x != nil {
		v.Cancellation = &api.CancellationView{Reason: x.Reason, CancelledBy: x.Cancelled.By, CancelledAt: x.Cancelled.At, AuthorityEpoch: x.Cancelled.Epoch}
	}
	for _, r := range c.Reviews {
		rv := api.ConsolidationReviewView{ReviewNo: int64(r.No), ShipmentID: r.ShipmentID, OrderID: r.OrderID, OrderRevision: r.OrderRevision, Cause: r.Cause,
			Status: r.Status, OpenedBy: r.Opened.By, OpenedAt: r.Opened.At, Disposition: r.Disposition, Reason: r.Reason}
		if r.Settled != nil {
			rv.SettledBy, rv.SettledAt = &r.Settled.By, r.Settled.At
		}
		v.Reviews = append(v.Reviews, rv)
	}
	return v
}

// ListConsolidations returns a page of the consolidations the caller sees, most recently planned first,
// audited as container_consolidation.list. A consolidation is in it exactly when
// container_consolidation.get shows it to the caller, in the query. A query that fails validation is
// refused and audited.
func (s Service) ListConsolidations(ctx context.Context, q api.ConsolidationListQuery) (api.ConsolidationPage, error) {
	if err := q.Validate(); err != nil {
		if rej, ok := kernel.AsRejection(err); ok {
			if aerr := s.Ledger.AuditRejected(ctx, api.CommandListConsolidations, "", rej.Code); aerr != nil {
				return api.ConsolidationPage{}, errors.Join(err, aerr)
			}
		}
		return api.ConsolidationPage{}, err
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	f := postgres.ConsolidationFilter{Status: q.Status, CustomerID: q.CustomerID, OrderID: q.OrderID, ShipmentID: q.ShipmentID, ReviewOpen: q.ReviewOpen,
		Search: q.Search}
	var out api.ConsolidationPage
	err := s.Ledger.Read(ctx, api.CommandListConsolidations, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListConsolidations(ctx, exec, scope(ctx), f,
			listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: pos, Limit: size + 1})
		if err != nil {
			return err
		}
		out = api.ConsolidationPage{Consolidations: []api.ConsolidationSummary{}}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].PlannedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			out.Consolidations = append(out.Consolidations, api.ConsolidationSummary{ConsolidationID: r.ID, Status: r.Status, RowVersion: r.RowVersion,
				CustomerID: r.CustomerID, DocumentProfile: r.Profile, ContainerType: r.ContainerType, ContainerNo: r.ContainerNo, SealNo: r.SealNo,
				ShipmentCount: r.Shipments, OrderIDs: r.OrderIDs, ReviewOpen: r.ReviewOpen,
				PlannedBy: kernel.ActorRef{Kind: kernel.ActorKind(r.PlannedKind), ID: r.PlannedID}, PlannedAt: r.PlannedAt, LoadedAt: r.LoadedAt,
				CancelledAt: r.CancelledAt})
		}
		return nil
	})
	if err != nil {
		return api.ConsolidationPage{}, err
	}
	return out, nil
}

// ResolveConsolidationLoad answers ConsolidationLoadRef v1 (R30) lookups of STL in a FUL transaction of
// its own: a loaded consolidation the caller sees (an active grant, FUL's data scope), nil for any other.
func (s Service) ResolveConsolidationLoad(ctx context.Context, id string) (*api.ConsolidationLoadRef, error) {
	var out *api.ConsolidationLoadRef
	err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		c, err := postgres.LoadConsolidation(ctx, exec, scope(ctx), id, postgres.NoLock)
		if err != nil || c == nil || c.Status != consolidation.Loaded {
			return err
		}
		if ok, err := seesConsolidation(ctx, exec, d, id); err != nil || !ok {
			return err
		}
		ss, err := heldShipments(ctx, exec, c)
		if err != nil {
			return err
		}
		ref := &api.ConsolidationLoadRef{ConsolidationID: c.ID, RowVersion: c.RowVersion, ContainerType: c.Container.Type, ContainerNo: c.Loading.ContainerNo,
			LoadedAt: c.Loading.LoadedAt, ReviewOpen: c.OpenReview() != nil}
		for i, m := range c.Current() {
			ref.Members = append(ref.Members, api.ConsolidationLoadMember{ShipmentID: m.ShipmentID, Order: orderRef(ss[i].Order),
				Load: loadView(m.Measured.Load)})
		}
		out = ref
		return nil
	})
	return out, err
}
