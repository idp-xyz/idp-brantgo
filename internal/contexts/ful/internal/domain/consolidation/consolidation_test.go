package consolidation

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
	"go.idp.xyz/idp-brant/internal/kernel"
)

func dec(s string) kernel.Decimal { return kernel.MustDecimal(s) }

var (
	noon = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	act  = shipment.Act{By: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "merch.1"}, Epoch: 1, At: noon}
	hq   = shipment.ContainerSpec{ID: "container.40hq", Revision: 2, Hash: "h", Type: "40HQ", NetVolume: dec("68"), Payload: dec("26000")}
)

// packing is a record of kind with one package of cartons, each of gross and net KG and of volume CBM.
func packing(kind string, seq, cartons int64, gross, net, volume string) *shipment.Packing {
	g, n, v := dec(gross), dec(net), dec(volume)
	return &shipment.Packing{Kind: kind, Seq: seq, Packages: []shipment.Package{{Cartons: cartons, Gross: &g, Net: &n, Volume: &v}}}
}

// prepared is a prepared generic shipment id of customer.1 with 100 cartons of 10 PCS each planned:
// 20 CBM, 5000 KG gross and 4500 KG net.
func prepared(id string) *shipment.Shipment {
	return &shipment.Shipment{ID: id, Status: shipment.StatusPrepared, RowVersion: 2, CustomerID: "customer.1",
		DocumentProfile: shipment.ProfileGeneric, Order: shipment.OrderBinding{OrderID: "order." + id, OrderRevision: 1, OrderHash: "h"},
		Lines: []shipment.Line{{ID: "S1", UnitID: "PCS", Quantity: dec("600")}, {ID: "S2", UnitID: "PCS", Quantity: dec("400")}},
		Plan:  packing(shipment.KindPlan, 1, 100, "50", "45", "0.2")}
}

// three are the shipments a, b and c, a without a booking.
func three() []Candidate {
	b := func() *shipment.Booking {
		return &shipment.Booking{ContainerType: "40HQ", PortOfLoading: "CNSZX", PortOfDischarge: "USLAX"}
	}
	return []Candidate{{ID: "a", Shipment: prepared("a")}, {ID: "b", Shipment: prepared("b"), Booking: b()}, {ID: "c", Shipment: prepared("c"), Booking: b()}}
}

func request() Request {
	spec := hq
	return Request{ID: "ccn.1", ContainerType: "40HQ", Container: &spec, RequestHash: "r"}
}

// planned is a consolidation of a, b and c at version 1, loaded the same at version 2.
func planned(t *testing.T) *Consolidation {
	t.Helper()
	c, err := Plan(nil, request(), three(), act)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func measured() []Candidate {
	cs := three()
	cs[0].Shipment.Actual = packing(shipment.KindActual, 1, 100, "51", "46", "0.21")
	cs[1].Shipment.Actual = packing(shipment.KindActual, 3, 99, "50", "45", "0.2")
	cs[2].Shipment.Actual = packing(shipment.KindActual, 1, 100, "50.5", "45", "0.2")
	return cs
}

func loading() Loading {
	return Loading{ContainerNo: "CSQU3054383", SealNo: "SEAL1", LoadedAt: noon.Add(-time.Hour), Evidence: []string{"src.1"}, Recorded: act}
}

var readable = map[string]bool{"src.1": true}

func loaded(t *testing.T) *Consolidation {
	t.Helper()
	c := planned(t)
	if err := c.RecordLoaded(1, loading(), readable, measured()); err != nil {
		t.Fatal(err)
	}
	return c
}

func outcome(err error) string {
	var over *Overload
	if errors.As(err, &over) {
		return "overload " + over.Path
	}
	if rej, ok := kernel.AsRejection(err); ok {
		return rej.Code + " " + rej.Fields[0].Path
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func standing(c *Consolidation) string {
	var out []string
	for _, m := range c.Current() {
		out = append(out, m.ShipmentID)
	}
	return strings.Join(out, " ")
}

// Three orders of one customer go into one 40HQ: the load is the sum of what every shipment packs.
func TestPlanSumsItsMembers(t *testing.T) {
	c := planned(t)
	if c.Status != Planned || c.RowVersion != 1 || c.CustomerID != "customer.1" || c.DocumentProfile != shipment.ProfileGeneric ||
		c.Container != hq || standing(c) != "a b c" || c.Planned.By != act.By || c.Replanned != nil {
		t.Fatalf("%+v", c)
	}
	cs := three()
	cs[1].Shipment.Actual = packing(shipment.KindActual, 1, 90, "50", "45", "0.25") // what was measured takes the plan's place
	var loads []Load
	for _, x := range cs {
		loads = append(loads, PackingOf(x.Shipment).Load)
	}
	sum := Sum(loads)
	if sum.Volume.String() != "62.5" || sum.Gross.String() != "14500" || sum.Net.String() != "13050" || sum.Cartons != 290 ||
		sum.Pieces.String() != "3000" || sum.UnitID != "PCS" {
		t.Fatalf("%+v", sum)
	}
}

// Pieces add up in one unit only: a shipment of two units, or shipments of different units, have none.
func TestPiecesAddUpInOneUnitOnly(t *testing.T) {
	two := prepared("a")
	two.Lines[1].UnitID = "SET"
	if p := PackingOf(two); p.Load.UnitID != "" || !p.Load.Pieces.IsZero() || p.Load.Cartons != 100 {
		t.Fatalf("%+v", p)
	}
	pcs, set := Load{Pieces: dec("10"), UnitID: "PCS"}, Load{Pieces: dec("4"), UnitID: "SET"}
	for _, loads := range [][]Load{{pcs, set}, {pcs, set, pcs}, {pcs, PackingOf(two).Load}} {
		if s := Sum(loads); s.UnitID != "" || !s.Pieces.IsZero() {
			t.Fatalf("%+v", s)
		}
	}
}

// Exactly the container's net volume and payload fit; 0.001 CBM or 0.001 KG more does not, and the
// refusal carries by how much.
func TestCapacityLimit(t *testing.T) {
	for _, x := range []struct {
		volume, gross         string // of c's 100 cartons together
		wantVolume, wantGross string
	}{
		{"28", "16000", "0", "0"},
		{"28.001", "16000", "0.001", "0"},
		{"28", "16000.001", "0", "0.001"},
		{"30", "17000", "2", "1000"},
	} {
		cs := three()
		cs[2].Shipment.Plan = packing(shipment.KindPlan, 1, 1, x.gross, "1", x.volume)
		_, err := Plan(nil, request(), cs, act)
		if x.wantVolume == "0" && x.wantGross == "0" {
			if err != nil {
				t.Errorf("%+v: %v", x, err)
			}
			continue
		}
		var over *Overload
		if !errors.As(err, &over) || over.Path != "/args/container_type" || over.Container != hq {
			t.Errorf("%+v: %v", x, err)
			continue
		}
		if v, g := over.Load.Excess(over.Container); v.String() != x.wantVolume || g.String() != x.wantGross {
			t.Errorf("%+v: beyond by %s CBM and %s KG", x, v, g)
		}
	}
}

// What a plan refuses, at the member of the request at fault.
func TestPlanRefusals(t *testing.T) {
	booked := func(kind, from, to string) *shipment.Booking {
		return &shipment.Booking{ContainerType: kind, PortOfLoading: from, PortOfDischarge: to}
	}
	for name, x := range map[string]struct {
		change func(*Request, []Candidate)
		want   string
	}{
		"POL's refusal of the specification": {func(r *Request, _ []Candidate) {
			r.Refused = shipment.Reject(shipment.CodeReferenceStale, "/args/container_spec_ref", "retired")
		}, "REFERENCE_STALE /args/container_spec_ref"},
		"a specification of another type": {func(r *Request, _ []Candidate) { r.ContainerType = "40GP" }, "REFERENCE_INVALID /args/container_spec_ref"},
		"a shipment the planner does not see": {func(_ *Request, cs []Candidate) { cs[1].Shipment = nil },
			"REFERENCE_INVALID /args/shipment_ids/1"},
		"a confirmed shipment": {func(_ *Request, cs []Candidate) { cs[0].Shipment.Status = shipment.StatusConfirmed },
			"INVALID_STATE /args/shipment_ids/0"},
		"a cancelled shipment": {func(_ *Request, cs []Candidate) { cs[2].Shipment.Status = shipment.StatusCancelled },
			"INVALID_STATE /args/shipment_ids/2"},
		"a member of another consolidation": {func(_ *Request, cs []Candidate) { cs[2].Standing = "ccn.0" },
			"SHIPMENT_ALREADY_CONSOLIDATED /args/shipment_ids/2"},
		"another customer": {func(_ *Request, cs []Candidate) { cs[1].Shipment.CustomerID = "customer.2" },
			"CONSOLIDATION_CUSTOMER_MISMATCH /args/shipment_ids/1"},
		"an apparel shipment with generic ones": {func(_ *Request, cs []Candidate) { cs[2].Shipment.DocumentProfile = shipment.ProfileApparel },
			"CONSOLIDATION_PROFILE_MISMATCH /args/shipment_ids/2"},
		"no packing": {func(_ *Request, cs []Candidate) { cs[1].Shipment.Plan = nil }, "INVALID_STATE /args/shipment_ids/1"},
		"a plan without a volume": {func(_ *Request, cs []Candidate) { cs[1].Shipment.Plan.Packages[0].Volume = nil },
			"INVALID_STATE /args/shipment_ids/1"},
		"a booking of another container type": {func(_ *Request, cs []Candidate) { cs[1].Booking = booked("40GP", "CNSZX", "USLAX") },
			"INVALID_KNOWN_VALUE /args/shipment_ids/1"},
		"a booking from another port": {func(_ *Request, cs []Candidate) { cs[2].Booking = booked("40HQ", "CNSHA", "USLAX") },
			"INVALID_KNOWN_VALUE /args/shipment_ids/2"},
		"a booking to another port": {func(_ *Request, cs []Candidate) { cs[2].Booking = booked("40HQ", "CNSZX", "USNYC") },
			"INVALID_KNOWN_VALUE /args/shipment_ids/2"},
	} {
		req, cs := request(), three()
		x.change(&req, cs)
		if _, err := Plan(nil, req, cs, act); outcome(err) != x.want {
			t.Errorf("%s: %s, want %s", name, outcome(err), x.want)
		}
	}
	// A shipment the planned consolidation itself holds is no obstacle to planning it again.
	cs := three()
	cs[0].Standing = "ccn.1"
	if _, err := Plan(planned(t), Request{ID: "ccn.1", Expected: 1, ContainerType: "40HQ", Container: &hq}, cs, act); err != nil {
		t.Fatal(err)
	}
}

// Planning again replaces the members: who stays keeps its place, who leaves is kept with the version
// that let it go, and who comes back is a new membership.
func TestPlanReplacesTheMembers(t *testing.T) {
	c := planned(t)
	req := request()
	req.Expected, req.Note = 1, "b waits"
	cs := three()
	c, err := Plan(c, req, []Candidate{cs[2], cs[0]}, act)
	if err != nil || c.RowVersion != 2 || standing(c) != "a c" || c.Replanned == nil || c.Note != "b waits" || c.RequestHash != "r" {
		t.Fatalf("%+v %v", c, err)
	}
	if c, err = Plan(c, Request{ID: "ccn.1", Expected: 2, ContainerType: "40HQ", Container: &hq}, cs, act); err != nil || standing(c) != "a c b" {
		t.Fatalf("%+v %v", c, err)
	}
	if want := []Member{{ShipmentID: "a", Joined: 1}, {ShipmentID: "b", Joined: 1, Left: 2}, {ShipmentID: "c", Joined: 1},
		{ShipmentID: "b", Joined: 3}}; !reflect.DeepEqual(c.Members, want) {
		t.Fatalf("%+v", c.Members)
	}
	if _, err = Plan(c, req, cs, act); outcome(err) != "VERSION_CONFLICT /args/expected_version" {
		t.Fatal(outcome(err))
	}
	if _, err = Plan(loaded(t), Request{Expected: 2}, cs, act); outcome(err) != "INVALID_STATE /args/consolidation_id" {
		t.Fatal(outcome(err))
	}
}

// The same request of the same planner is answered from the consolidation; anything else under its ID
// conflicts.
func TestAnswer(t *testing.T) {
	c := planned(t)
	if err := c.Answer("r", act.By); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{c.Answer("x", act.By), c.Answer("r", kernel.ActorRef{Kind: kernel.ActorHuman, ID: "merch.2"})} {
		if outcome(err) != "BUSINESS_KEY_CONFLICT /args/consolidation_id" {
			t.Fatal(outcome(err))
		}
	}
}

// The loading keeps what was measured of every member.
func TestRecordLoadedKeepsWhatWasMeasured(t *testing.T) {
	c := loaded(t)
	if c.Status != Loaded || c.RowVersion != 2 || c.Loading.ContainerNo != "CSQU3054383" || standing(c) != "a b c" {
		t.Fatalf("%+v", c)
	}
	b := c.Members[1].Measured
	if b.Kind != shipment.KindActual || b.Seq != 3 || b.Load.Cartons != 99 || b.Load.Volume.String() != "19.8" || b.Load.Gross.String() != "4950" ||
		b.Load.Pieces.String() != "1000" {
		t.Fatalf("%+v", b)
	}
}

// What a loading refuses.
func TestRecordLoadedRefusals(t *testing.T) {
	for name, x := range map[string]struct {
		change func(*Consolidation, *Loading, []Candidate)
		want   string
	}{
		"another version": {func(c *Consolidation, _ *Loading, _ []Candidate) { c.RowVersion = 2 }, "VERSION_CONFLICT /args/expected_version"},
		"loaded already":  {func(c *Consolidation, _ *Loading, _ []Candidate) { c.Status = Loaded }, "INVALID_STATE /args/consolidation_id"},
		"evidence the actor does not read": {func(_ *Consolidation, l *Loading, _ []Candidate) { l.Evidence = []string{"src.1", "src.2"} },
			"REFERENCE_INVALID /args/evidence_ids/1"},
		"in the future": {func(_ *Consolidation, l *Loading, _ []Candidate) { l.LoadedAt = noon.Add(time.Second) }, "INVALID_KNOWN_VALUE /args/loaded_at"},
		"an open review": {func(c *Consolidation, _ *Loading, _ []Candidate) {
			c.Reviews = []Review{{No: 1, ShipmentID: "b", Cause: CauseOrderAmended, Status: ReviewOpen}}
		}, "CONSOLIDATION_NOT_READY /args/consolidation_id"},
		"a cancelled member": {func(_ *Consolidation, _ *Loading, cs []Candidate) { cs[1].Shipment.Status = shipment.StatusCancelled },
			"CONSOLIDATION_NOT_READY /args/consolidation_id"},
		"a member that was only planned": {func(_ *Consolidation, _ *Loading, cs []Candidate) { cs[2].Shipment.Actual = nil },
			"CONSOLIDATION_NOT_READY /args/consolidation_id"},
		"a booking since to another port": {func(_ *Consolidation, _ *Loading, cs []Candidate) { cs[2].Booking.PortOfDischarge = "USNYC" },
			"INVALID_KNOWN_VALUE /args/consolidation_id"},
		"more than planned was measured": {func(_ *Consolidation, _ *Loading, cs []Candidate) {
			cs[0].Shipment.Actual = packing(shipment.KindActual, 1, 1, "1", "1", "28.201")
		}, "overload /args/consolidation_id"},
	} {
		c, in, cs := planned(t), loading(), measured()
		x.change(c, &in, cs)
		if err := c.RecordLoaded(1, in, readable, cs); outcome(err) != x.want {
			t.Errorf("%s: %s, want %s", name, outcome(err), x.want)
		}
	}
}

func states(status ...string) []State {
	out := []State{{ShipmentID: "a", Status: shipment.StatusPrepared}, {ShipmentID: "b", Status: shipment.StatusPrepared},
		{ShipmentID: "c", Status: shipment.StatusPrepared}}
	for i, s := range status {
		out[i].Status = s
	}
	return out
}

// A member is confirmed only when the container is loaded and no review of it is open.
func TestReady(t *testing.T) {
	c := planned(t)
	if err := c.Ready(); outcome(err) != "CONSOLIDATION_NOT_READY /args/shipment_id" {
		t.Fatal(outcome(err))
	}
	c = loaded(t)
	if err := c.Ready(); err != nil {
		t.Fatal(err)
	}
	c.Review("b", "order.b", 1, CausePackingRecordedAgain, act)
	if err := c.Ready(); outcome(err) != "CONSOLIDATION_NOT_READY /args/shipment_id" || c.RowVersion != 3 {
		t.Fatal(outcome(err), c.RowVersion)
	}
	if err := c.Settle(3, Unaffected, "recounted, the same load", states(), act); err != nil || c.Ready() != nil || c.RowVersion != 4 {
		t.Fatal(err, c.Ready(), c.RowVersion)
	}
	if r := c.Reviews[0]; r.No != 1 || r.Status != ReviewSettled || r.Disposition != Unaffected || r.Reason != "recounted, the same load" ||
		r.Settled == nil || r.OrderRevision != 1 {
		t.Fatalf("%+v", r)
	}
}

// An amended order opens a review that is settled as replanned once the member it is about has left,
// and by neither disposition while a member is stale or cancelled.
func TestReviewIsSettledWhenNothingStaleIsLeft(t *testing.T) {
	c := planned(t)
	if err := c.Settle(1, Unaffected, "x", states(), act); outcome(err) != "INVALID_STATE /args/consolidation_id" {
		t.Fatal("no review is open:", outcome(err))
	}
	c.Review("b", "order.b", 2, CauseOrderAmended, act)
	stale := states()
	stale[1].Stale = shipment.CodeReferenceStale
	for name, x := range map[string]struct {
		disposition string
		now         []State
	}{
		"unaffected while the member is stale": {Unaffected, stale},
		"unaffected while one is cancelled":    {Unaffected, states(shipment.StatusPrepared, shipment.StatusCancelled)},
		"replanned with the same member":       {Replanned, states()},
	} {
		if err := c.Settle(2, x.disposition, "x", x.now, act); outcome(err) != "INVALID_STATE /args/disposition" {
			t.Errorf("%s: %s", name, outcome(err))
		}
	}
	cs := three()
	cs[1] = Candidate{ID: "b2", Shipment: prepared("b2")}
	c, err := Plan(c, Request{ID: "ccn.1", Expected: 2, ContainerType: "40HQ", Container: &hq}, cs, act)
	if err != nil {
		t.Fatal(err)
	}
	now := states()
	now[1].ShipmentID = "b2"
	stale = append([]State(nil), now...)
	stale[2].Stale = shipment.CodeReferenceStale
	if err = c.Settle(3, Replanned, "x", stale, act); outcome(err) != "INVALID_STATE /args/disposition" {
		t.Fatal("another member is stale:", outcome(err))
	}
	if err = c.Settle(2, Replanned, "x", now, act); outcome(err) != "VERSION_CONFLICT /args/expected_version" {
		t.Fatal(outcome(err))
	}
	if err = c.Settle(3, Replanned, "b goes on its second revision", now, act); err != nil || c.OpenReview() != nil || c.RowVersion != 4 {
		t.Fatalf("%v %+v", err, c)
	}
}

// A container that has left holds what is still to be confirmed of it until somebody has looked at the
// change: unaffected settles the review, whatever became of the member it is about.
func TestAContainerThatHasLeftIsSettledAsUnaffected(t *testing.T) {
	gone := states(shipment.StatusConfirmed, shipment.StatusCancelled)
	gone[2].Stale = shipment.CodeReferenceStale
	c := loaded(t)
	c.Review("b", "order.b", 1, CauseShipmentCancelled, act)
	c.Review("c", "order.c", 2, CauseOrderAmended, act)
	if err := c.Settle(4, Replanned, "x", gone, act); outcome(err) != "INVALID_STATE /args/disposition" {
		t.Fatal("its members do not change any more:", outcome(err))
	}
	if err := c.Settle(4, Unaffected, "b stays on board, c goes on another shipment", gone, act); err != nil || c.Ready() != nil {
		t.Fatal(err, c.Ready())
	}
	if standing(c) != "a b c" || c.Members[1].Measured == nil || c.Reviews[1].Status != ReviewSettled {
		t.Fatalf("what was loaded stays as it was measured: %+v", c)
	}
}

// Cancelling frees the members and closes the open reviews; a container that has left is not cancelled.
func TestCancel(t *testing.T) {
	c := loaded(t)
	c.Review("a", "order.a", 1, CauseShipmentCancelled, act)
	if err := c.Cancel(3, "x", states(shipment.StatusCancelled, shipment.StatusConfirmed), act); outcome(err) != "INVALID_STATE /args/consolidation_id" {
		t.Fatal(outcome(err))
	}
	if err := c.Cancel(2, "x", states(), act); outcome(err) != "VERSION_CONFLICT /args/expected_version" {
		t.Fatal(outcome(err))
	}
	if err := c.Cancel(3, "loaded anew", states(shipment.StatusCancelled), act); err != nil {
		t.Fatal(err)
	}
	if c.Status != Cancelled || c.RowVersion != 4 || c.Holds("a") || standing(c) != "a b c" || c.Reviews[0].Status != ReviewClosed ||
		c.Reviews[0].Settled != nil || c.Cancellation.Reason != "loaded anew" || c.Members[1].Measured == nil {
		t.Fatalf("%+v", c)
	}
	for _, err := range []error{c.Cancel(4, "x", nil, act), c.Settle(4, Unaffected, "x", nil, act), c.RecordLoaded(4, loading(), readable, nil)} {
		if outcome(err) != "INVALID_STATE /args/consolidation_id" {
			t.Fatal(outcome(err))
		}
	}
}
