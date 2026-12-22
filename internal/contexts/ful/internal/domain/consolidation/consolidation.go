// Package consolidation holds the rules of FUL's ContainerConsolidation aggregate (WBS S7-05; tactical
// model FUL-AGG-ContainerConsolidation, SM-FUL-CONSOLIDATION, SM-FUL-CONSOLIDATION-REVIEW, FUL-INV-008,
// FUL-INV-009): the prepared shipments of one customer and one document profile that go into one
// container, whether they fit it as planned and as measured, what was measured when it was loaded, and
// the reviews a change of a member opens, which hold its confirmation. The package knows no database: the
// application gives it the shipments as FUL holds them and what POL and TRD answered.
package consolidation

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// States of a consolidation (SM-FUL-CONSOLIDATION) and of a review of it
// (SM-FUL-CONSOLIDATION-REVIEW), what opens a review and how it is settled.
const (
	Planned   = "planned"
	Loaded    = "loaded"
	Cancelled = "cancelled"

	ReviewOpen    = "open"
	ReviewSettled = "settled"
	ReviewClosed  = "closed" // by the cancellation of the consolidation

	CauseOrderAmended         = "order_amended"
	CauseOrderCancelled       = "order_cancelled"
	CauseOrderRemainderClosed = "order_remainder_closed"
	CauseShipmentCancelled    = "shipment_cancelled"
	CausePackingRecordedAgain = "packing_recorded_again"

	Replanned  = "replanned"
	Unaffected = "unaffected"
)

// Codes of the consolidation's rules besides the shared kernel codes and those of package shipment, with
// the error catalog's categories. Package api declares the same; the application's tests keep them equal.
const (
	// CodeCustomerMismatch and CodeProfileMismatch (422): a shipment of another customer, or of another
	// document profile, than the other members.
	CodeCustomerMismatch = "CONSOLIDATION_CUSTOMER_MISMATCH"
	CodeProfileMismatch  = "CONSOLIDATION_PROFILE_MISMATCH"
	// CodeAlreadyConsolidated (409): the shipment is a member of another standing consolidation.
	CodeAlreadyConsolidated = "SHIPMENT_ALREADY_CONSOLIDATED"
	// CodeNotReady (409): the consolidation is not loaded, has an open review, or a member of it has no
	// actual packing, and the command needs that.
	CodeNotReady = "CONSOLIDATION_NOT_READY"
)

// Codes maps every code of the consolidation's rules to its category.
var Codes = map[string]kernel.Category{
	CodeCustomerMismatch:    kernel.CategoryInvalid,
	CodeProfileMismatch:     kernel.CategoryInvalid,
	CodeAlreadyConsolidated: kernel.CategoryConflict,
	CodeNotReady:            kernel.CategoryConflict,
}

// reject returns a rejection with a code of these rules, of package shipment or the kernel, at path.
func reject(code, path, reason string) *kernel.Rejection {
	if c, ok := Codes[code]; ok {
		return kernel.RejectAs(code, c, path, reason)
	}
	return shipment.Reject(code, path, reason)
}

// Load is what goes into the container, of one member or of all together: volume in CBM, gross and net
// weight in KG, cartons, and the pieces in UnitID. Goods in several units do not add up: UnitID is then
// empty and Pieces zero.
type Load struct {
	Volume  kernel.Decimal
	Gross   kernel.Decimal
	Net     kernel.Decimal
	Cartons int64
	Pieces  kernel.Decimal
	UnitID  string
}

// Sum adds up the loads of the members.
func Sum(loads []Load) Load {
	var t Load
	for i, l := range loads {
		t.Volume, t.Gross, t.Net, t.Cartons = t.Volume.Add(l.Volume), t.Gross.Add(l.Gross), t.Net.Add(l.Net), t.Cartons+l.Cartons
		switch {
		case i == 0:
			t.Pieces, t.UnitID = l.Pieces, l.UnitID
		case l.UnitID == t.UnitID:
			t.Pieces = t.Pieces.Add(l.Pieces)
		default:
			t.Pieces, t.UnitID = kernel.Decimal{}, ""
		}
	}
	return t
}

// Excess is how far l is beyond container c: the volume above its net volume and the gross weight above
// its payload, zero for what fits. A load exactly at a limit fits.
func (l Load) Excess(c shipment.ContainerSpec) (volume, gross kernel.Decimal) {
	if d := l.Volume.Sub(c.NetVolume); d.Sign() > 0 {
		volume = d
	}
	if d := l.Gross.Sub(c.Payload); d.Sign() > 0 {
		gross = d
	}
	return volume, gross
}

// Overload refuses, at Path, a load that does not fit its container. It is CONTAINER_CAPACITY_EXCEEDED,
// which the application words as packing.validate.v1 does.
type Overload struct {
	Path      string
	Load      Load
	Container shipment.ContainerSpec
}

func (o *Overload) Error() string {
	return fmt.Sprintf("consolidation: the load is beyond the %s at %s", o.Container.Type, o.Path)
}

// fits returns the *Overload of load l at path, nil when it fits c.
func fits(l Load, c shipment.ContainerSpec, path string) error {
	if volume, gross := l.Excess(c); !volume.IsZero() || !gross.IsZero() {
		return &Overload{Path: path, Load: l, Container: c}
	}
	return nil
}

// Packing is the packing record of a shipment its load is taken from: record Seq of Kind.
type Packing struct {
	Kind string
	Seq  int64
	Load Load
}

// PackingOf is the current packing of shipment s: the actual one when it is recorded, the plan
// otherwise. It is nil when s has none, or has one that leaves out a weight or a volume.
func PackingOf(s *shipment.Shipment) *Packing {
	p := s.Actual
	if p == nil {
		p = s.Plan
	}
	if p == nil {
		return nil
	}
	gross, net, volume, ok := p.Totals()
	if !ok {
		return nil
	}
	out := &Packing{Kind: p.Kind, Seq: p.Seq, Load: Load{Volume: volume, Gross: gross, Net: net, Cartons: p.Cartons()}}
	unit := s.Lines[0].UnitID
	if !slices.ContainsFunc(s.Lines, func(l shipment.Line) bool { return l.UnitID != unit }) {
		out.Load.Pieces, out.Load.UnitID = s.Quantity(), unit
	}
	return out
}

// Member is a shipment of a consolidation: the row version of the consolidation that took it in
// (Joined) and the one that let it go (Left, 0 while it is a member), and, once the container is loaded,
// what was measured of it, which never changes afterwards.
type Member struct {
	ShipmentID string
	Joined     int64
	Left       int64
	Measured   *Packing
}

// Review is a review of a consolidation: member ShipmentID changed by Cause. OrderRevision is the
// revision of its order the change is about — the change's after an order change, the one the shipment
// binds otherwise. One disposition settles every open review.
type Review struct {
	No            int
	ShipmentID    string
	OrderID       string
	OrderRevision int64
	Cause         string
	Status        string
	Opened        shipment.Act
	Disposition   string
	Reason        string
	Settled       *shipment.Act
}

// Loading is the loading of the container as it was recorded.
type Loading struct {
	ContainerNo string
	SealNo      string
	LoadedAt    time.Time
	Evidence    []string
	Recorded    shipment.Act
}

// Consolidation is the aggregate root. RowVersion counts its commands and the reviews opened on it.
// Container is the POL container_spec revision it was last planned with. Members holds every shipment
// that is or was a member, Replanned who replaced the members or the container last (nil: never).
type Consolidation struct {
	ID              string
	Status          string
	RowVersion      int64
	CustomerID      string
	DocumentProfile string
	Container       shipment.ContainerSpec
	Note            string
	RequestHash     string
	Members         []Member
	Reviews         []Review
	Planned         shipment.Act
	Replanned       *shipment.Act
	Loading         *Loading
	Cancellation    *shipment.Cancellation
}

// Current are the shipments the consolidation holds: its members, or, once it is cancelled, those it
// held when it was.
func (c *Consolidation) Current() []Member {
	var out []Member
	for _, m := range c.Members {
		if m.Left == 0 || (c.Status == Cancelled && m.Left == c.RowVersion) {
			out = append(out, m)
		}
	}
	return out
}

// Holds reports whether shipment id is a member of the consolidation, which stands.
func (c *Consolidation) Holds(id string) bool {
	return slices.ContainsFunc(c.Members, func(m Member) bool { return m.ShipmentID == id && m.Left == 0 })
}

// OpenReview is the first open review, nil when none is.
func (c *Consolidation) OpenReview() *Review {
	if i := slices.IndexFunc(c.Reviews, func(r Review) bool { return r.Status == ReviewOpen }); i >= 0 {
		return &c.Reviews[i]
	}
	return nil
}

const atConsolidation = "/args/consolidation_id"

// open refuses a consolidation in none of states (INVALID_STATE, with what may be done instead) and one
// at another row version than expected (VERSION_CONFLICT).
func (c *Consolidation) open(expected int64, instead string, states ...string) error {
	if !slices.Contains(states, c.Status) {
		return reject(kernel.CodeInvalidState, atConsolidation, "The consolidation is "+c.Status+instead)
	}
	if c.RowVersion != expected {
		return reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	}
	return nil
}

// Answer decides what a consolidation.plan of a new consolidation gets whose ID is taken: nil when the
// stored one was planned by the same request of the same planner, BUSINESS_KEY_CONFLICT otherwise.
func (c *Consolidation) Answer(requestHash string, by kernel.ActorRef) error {
	if c.RequestHash != requestHash || c.Planned.By != by {
		return reject(shipment.CodeBusinessKeyConflict, atConsolidation, "The consolidation ID holds another request")
	}
	return nil
}

// Request is a consolidation.plan as the contract checked it. Container is what POL said of the
// container specification it names, before the transaction (nil: nothing the planner reads), and Refused
// POL's refusal of it.
type Request struct {
	ID            string
	Expected      int64
	ContainerType string
	Container     *shipment.ContainerSpec
	Refused       error
	Note          string
	RequestHash   string
}

// Candidate is a shipment a plan names or a loading measures, as FUL holds it now: ID, the shipment (nil
// for one the actor does not see), its current booking (nil: none) and the standing consolidation it is
// a member of ("" for none).
type Candidate struct {
	ID       string
	Shipment *shipment.Shipment
	Booking  *shipment.Booking
	Standing string
}

// Plan plans a new consolidation (c nil) of shipments cs, or replaces the members and the container of
// planned consolidation c. It refuses, in this order: a consolidation that is not planned
// (INVALID_STATE) or is at another version (VERSION_CONFLICT); the container specification
// (shipment.CheckContainer); a shipment, at its place in the request — one the planner does not see
// (REFERENCE_INVALID), one that is not prepared (INVALID_STATE), one another standing consolidation
// holds (SHIPMENT_ALREADY_CONSOLIDATED), one of another customer or document profile than the first
// (CONSOLIDATION_CUSTOMER_MISMATCH, CONSOLIDATION_PROFILE_MISMATCH), one without a packing that states
// its weights and volume (INVALID_STATE); a booking that contradicts the container type or another
// booking (INVALID_KNOWN_VALUE); a load beyond the container (*Overload).
func Plan(c *Consolidation, req Request, cs []Candidate, act shipment.Act) (*Consolidation, error) {
	if c != nil {
		if err := c.open(req.Expected, instead(c.Status), Planned); err != nil {
			return nil, err
		}
	}
	spec, err := shipment.CheckContainer(req.ContainerType, req.Container, req.Refused)
	if err != nil {
		return nil, err
	}
	loads := make([]Load, len(cs))
	for i, x := range cs {
		at := member(i)
		s := x.Shipment
		switch {
		case s == nil:
			return nil, reject(kernel.CodeReferenceInvalid, at, "No shipment the actor sees")
		case s.Status != shipment.StatusPrepared:
			return nil, reject(kernel.CodeInvalidState, at, "Shipment "+s.ID+" is "+s.Status+"; only a prepared shipment is consolidated")
		case x.Standing != "" && x.Standing != req.ID:
			return nil, reject(CodeAlreadyConsolidated, at, "Shipment "+s.ID+" is in consolidation "+x.Standing+": take it out there first")
		case s.CustomerID != cs[0].Shipment.CustomerID:
			return nil, reject(CodeCustomerMismatch, at, "Shipment "+s.ID+" is of customer "+s.CustomerID+", shipment "+cs[0].ID+" of customer "+
				cs[0].Shipment.CustomerID)
		case profile(s) != profile(cs[0].Shipment):
			return nil, reject(CodeProfileMismatch, at, "Shipment "+s.ID+" is "+profile(s)+", shipment "+cs[0].ID+" is "+
				profile(cs[0].Shipment)+"; plan a container for each")
		}
		p := PackingOf(s)
		if p == nil {
			return nil, reject(kernel.CodeInvalidState, at, "Shipment "+s.ID+" has no packing with its weights and volume: plan or record it first")
		}
		loads[i] = p.Load
	}
	if err = bookings(spec.Type, cs, member); err != nil {
		return nil, err
	}
	if err = fits(Sum(loads), *spec, "/args/container_type"); err != nil {
		return nil, err
	}
	act.At = kernel.Instant(act.At)
	if c == nil {
		c = &Consolidation{ID: req.ID, Status: Planned, RequestHash: req.RequestHash, Planned: act}
	} else {
		c.Replanned = &act
	}
	c.RowVersion++
	c.CustomerID, c.DocumentProfile, c.Container, c.Note = cs[0].Shipment.CustomerID, profile(cs[0].Shipment), *spec, req.Note
	for i, m := range c.Members {
		if m.Left == 0 && !slices.ContainsFunc(cs, func(x Candidate) bool { return x.ID == m.ShipmentID }) {
			c.Members[i].Left = c.RowVersion
		}
	}
	for _, x := range cs {
		if !c.Holds(x.ID) {
			c.Members = append(c.Members, Member{ShipmentID: x.ID, Joined: c.RowVersion})
		}
	}
	return c, nil
}

func member(i int) string { return "/args/shipment_ids/" + strconv.Itoa(i) }

func instead(status string) string {
	if status == Loaded {
		return ": its members do not change any more; cancel it to load another way"
	}
	return ""
}

func profile(s *shipment.Shipment) string {
	if s.DocumentProfile == "" {
		return shipment.ProfileGeneric
	}
	return s.DocumentProfile
}

// bookings refuses, at the place of the shipment, a booking for another container type than
// containerType, and one from or to another port than an earlier member's.
func bookings(containerType string, cs []Candidate, at func(int) string) error {
	var first *shipment.Booking
	var of string
	for i, c := range cs {
		b := c.Booking
		if b == nil {
			continue
		}
		contradicts := func(what, mine, other string) error {
			return reject(kernel.CodeInvalidKnownValue, at(i), "Shipment "+c.ID+" is booked "+what+" "+mine+", "+other)
		}
		switch {
		case b.ContainerType != containerType:
			return contradicts("in a", b.ContainerType, "the consolidation is a "+containerType)
		case first != nil && b.PortOfLoading != first.PortOfLoading:
			return contradicts("from", b.PortOfLoading, "shipment "+of+" from "+first.PortOfLoading)
		case first != nil && b.PortOfDischarge != first.PortOfDischarge:
			return contradicts("to", b.PortOfDischarge, "shipment "+of+" to "+first.PortOfDischarge)
		}
		if first == nil {
			first, of = b, c.ID
		}
	}
	return nil
}

// RecordLoaded records the loading of a planned consolidation, whose members are cs, with what was
// measured of every member. It refuses, in this order: another state (INVALID_STATE) or version
// (VERSION_CONFLICT); evidence the actor does not read, as found says (REFERENCE_INVALID); a loading in
// the future (INVALID_KNOWN_VALUE); an open review, a member that is not prepared or has no actual
// packing (CONSOLIDATION_NOT_READY); bookings that contradict each other or the container type
// (INVALID_KNOWN_VALUE); a measured load beyond the container (*Overload).
func (c *Consolidation) RecordLoaded(expected int64, in Loading, found map[string]bool, cs []Candidate) error {
	if err := c.open(expected, "", Planned); err != nil {
		return err
	}
	if err := shipment.Readable(in.Evidence, found, "/args/evidence_ids"); err != nil {
		return err
	}
	in.LoadedAt, in.Recorded.At = kernel.Instant(in.LoadedAt), kernel.Instant(in.Recorded.At)
	if in.LoadedAt.After(in.Recorded.At) {
		return reject(kernel.CodeInvalidKnownValue, "/args/loaded_at", "The loading is in the future")
	}
	if r := c.OpenReview(); r != nil {
		return reject(CodeNotReady, atConsolidation, "The consolidation has an open review of shipment "+r.ShipmentID+" ("+r.Cause+"): settle it first")
	}
	loads := make([]Load, len(cs))
	measured := map[string]*Packing{}
	for i, x := range cs {
		s := x.Shipment
		if s.Status != shipment.StatusPrepared {
			return reject(CodeNotReady, atConsolidation, "Shipment "+s.ID+" is "+s.Status+": plan the consolidation without it")
		}
		if s.Actual == nil {
			return reject(CodeNotReady, atConsolidation, "Shipment "+s.ID+" has no actual packing: record what was packed first")
		}
		p := PackingOf(s) // never nil: an actual packing states every weight and volume
		loads[i], measured[s.ID] = p.Load, p
	}
	if err := bookings(c.Container.Type, cs, func(int) string { return atConsolidation }); err != nil {
		return err
	}
	if err := fits(Sum(loads), c.Container, atConsolidation); err != nil {
		return err
	}
	c.Status, c.RowVersion, c.Loading = Loaded, c.RowVersion+1, &in
	for i, m := range c.Members {
		if m.Left == 0 {
			c.Members[i].Measured = measured[m.ShipmentID]
		}
	}
	return nil
}

// Ready refuses the confirmation of a member while the container is not loaded or a review of c is open
// (CONSOLIDATION_NOT_READY). It names no other member, which the actor may not see.
func (c *Consolidation) Ready() error {
	const at = "/args/shipment_id"
	if c.Status != Loaded {
		return reject(CodeNotReady, at, "The shipment is in consolidation "+c.ID+", which is not loaded: record its loading first")
	}
	if r := c.OpenReview(); r != nil {
		return reject(CodeNotReady, at, "The shipment is in consolidation "+c.ID+", which has an open review ("+r.Cause+"): settle it first")
	}
	return nil
}

// Review opens a review of c: member shipmentID of order orderID changed by cause; revision is the order
// revision the change is about.
func (c *Consolidation) Review(shipmentID, orderID string, revision int64, cause string, act shipment.Act) {
	act.At = kernel.Instant(act.At)
	c.RowVersion++
	c.Reviews = append(c.Reviews, Review{No: len(c.Reviews) + 1, ShipmentID: shipmentID, OrderID: orderID, OrderRevision: revision, Cause: cause,
		Status: ReviewOpen, Opened: act})
}

// State is a member as it stands now: its shipment's status and, for a prepared shipment whose order no
// longer serves the revision it binds, TRD's refusal (Stale, "" when it still does).
type State struct {
	ShipmentID string
	Status     string
	Stale      string
}

// departed is a member that was confirmed, nil for none: with it the container has left.
func departed(now []State) *State {
	if i := slices.IndexFunc(now, func(s State) bool { return s.Status == shipment.StatusConfirmed }); i >= 0 {
		return &now[i]
	}
	return nil
}

// Settle settles every open review of c, whose members stand as now says, with disposition and reason.
// Besides another state or version it refuses, as INVALID_STATE: a consolidation without an open review;
// replanned while a shipment under review is still a member; either disposition while a member is
// cancelled or stale and the container has not left. Once it has, nothing of it can be loaded another way,
// so the review of such a member holds the others for nothing: unaffected settles it. The member itself is
// not confirmed any more, for what became of it.
func (c *Consolidation) Settle(expected int64, disposition, reason string, now []State, act shipment.Act) error {
	const at = "/args/disposition"
	if err := c.open(expected, "", Planned, Loaded); err != nil {
		return err
	}
	if c.OpenReview() == nil {
		return reject(kernel.CodeInvalidState, atConsolidation, "The consolidation has no open review")
	}
	for _, r := range c.Reviews {
		if disposition == Replanned && r.Status == ReviewOpen && c.Holds(r.ShipmentID) {
			return reject(kernel.CodeInvalidState, at, "Shipment "+r.ShipmentID+", which review "+strconv.Itoa(r.No)+" is about, is still a member")
		}
	}
	for _, s := range now {
		switch {
		case departed(now) != nil:
		case s.Status == shipment.StatusCancelled:
			return reject(kernel.CodeInvalidState, at, "Shipment "+s.ShipmentID+" is cancelled and still a member: "+c.without())
		case s.Stale != "":
			return reject(kernel.CodeInvalidState, at, "Shipment "+s.ShipmentID+" is stale ("+s.Stale+"): "+c.without())
		}
	}
	act.At = kernel.Instant(act.At)
	c.RowVersion++
	for i, r := range c.Reviews {
		if r.Status == ReviewOpen {
			c.Reviews[i].Status, c.Reviews[i].Disposition, c.Reviews[i].Reason, c.Reviews[i].Settled = ReviewSettled, disposition, reason, &act
		}
	}
	return nil
}

// without says how a member leaves c.
func (c *Consolidation) without() string {
	if c.Status == Loaded {
		return "cancel the consolidation"
	}
	return "plan without it"
}

// Cancel cancels c, whose members stand as now says, for reason: its members are free for another
// consolidation and its open reviews are closed. A consolidation of which a member was confirmed is not
// cancelled (INVALID_STATE): that container has left.
func (c *Consolidation) Cancel(expected int64, reason string, now []State, act shipment.Act) error {
	if err := c.open(expected, "", Planned, Loaded); err != nil {
		return err
	}
	if s := departed(now); s != nil {
		return reject(kernel.CodeInvalidState, atConsolidation, "Shipment "+s.ShipmentID+" was confirmed: the container has left")
	}
	act.At = kernel.Instant(act.At)
	c.Status, c.RowVersion, c.Cancellation = Cancelled, c.RowVersion+1, &shipment.Cancellation{Reason: reason, Cancelled: act}
	for i, m := range c.Members {
		if m.Left == 0 {
			c.Members[i].Left = c.RowVersion
		}
	}
	for i, r := range c.Reviews {
		if r.Status == ReviewOpen {
			c.Reviews[i].Status = ReviewClosed
		}
	}
	return nil
}
