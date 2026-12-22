//go:build integration

package bootstrap_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// WBS S7-05, STL part, on PostgreSQL 16: the freight and port charges of a container several orders shared
// are split over them by what was measured of each when it was loaded (tactical model STL-AGG-Charge,
// STL-INV-010, STL-INV-018; Context Map R30, ConsolidationLoadRef v1). Python V0.50 has no STL: the tests
// cite the WBS row and design IDs.
//
// The world is the consolidations' (newConsolidationWorld: TRD's, FUL's, POL's and STL's real records) with
// its three orders of 960.00 USD sold CFR, so that the sea freight is the seller's cost, and officer.1 with
// the role template credit_officer, who records and allocates charges.

type containerFreightWorld struct {
	*consolidationWorld
	officer context.Context
}

func newContainerFreightWorld(t *testing.T) *containerFreightWorld {
	t.Helper()
	incoterms.Store(t, "CFR")
	defer incoterms.Delete(t)
	w := newConsolidationWorld(t)
	return &containerFreightWorld{consolidationWorld: w, officer: w.assign("officer.1", "credit_officer")}
}

// ordersOf are the orders of the container as beneficiaries of a charge.
func (w *containerFreightWorld) ordersOf() []stlapi.ChargeTarget {
	var out []stlapi.ChargeTarget
	for _, o := range w.orders {
		out = append(out, orderTarget(o.ObjectID))
	}
	return out
}

// chargeOf is a charge of the forwarder: amount in currency for beneficiaries, with document ref (its bill, or
// its offer while the charge is estimated); rate converts another currency than the orders'.
func (w *containerFreightWorld) chargeOf(id, status, component, amount string, currency polapi.ConfigRef, rate *stlapi.ConfigRef,
	beneficiaries ...stlapi.ChargeTarget) stlapi.RecordCharge {
	fee, cur, today := stlRef(w.freight), stlRef(currency), time.Now().UTC().Format("2006-01-02")
	c := stlapi.RecordCharge{IdempotencyKey: w.key(), ChargeID: id, Status: status, Source: stlapi.ChargeSource{Kind: stlapi.ChargeSourceSupplierBill,
		PartyID: "forwarder.1", Reference: "BILL-" + id}, Beneficiaries: beneficiaries, FeeCategory: &fee, Currency: &cur,
		Conversion: &stlapi.ChargeConversion{Kind: stlapi.ConversionSameCurrency}, CostComponent: component, Amount: amount, OccurredOn: today,
		AnalysisOn: today, Basis: "合成：货代整柜账单", EvidenceIDs: []string{"evidence"}}
	if status == stlapi.ChargeEstimated {
		c.Source.Kind, c.Source.Reference = stlapi.ChargeSourceLogistics, "OFFER-"+id
	}
	if rate != nil {
		c.Conversion = &stlapi.ChargeConversion{Kind: stlapi.ConversionFXRate, FXRate: rate}
	}
	return c
}

// billed records c and has the treasurer confirm it: the charge is then at version 2.
func (w *containerFreightWorld) billed(c stlapi.RecordCharge) {
	w.t.Helper()
	r, err := w.c.STL.RecordCharge(w.officer, c)
	w.must(err)
	_, err = w.c.STL.ConfirmCharge(w.treasury, stlapi.ConfirmCharge{IdempotencyKey: w.key(), ChargeID: c.ChargeID, ExpectedVersion: r.RowVersion,
		EvidenceIDs: []string{"evidence"}, Reason: "账单核对无误"})
	w.must(err)
}

func (w *containerFreightWorld) byMeasure(ctx context.Context, charge string, version int64, consolidation, measure string) (stlapi.ChargeReceipt, error) {
	return w.c.STL.AllocateCharge(ctx, stlapi.AllocateCharge{IdempotencyKey: w.key(), ChargeID: charge, ExpectedVersion: version,
		Consolidation: &stlapi.AllocationConsolidation{ConsolidationID: consolidation, Measure: measure}})
}

// sharesOf names what each shipment weighs and takes, and requires the lines named after the shipments, on the
// shipments, and their sum the amount to the minor unit.
func sharesOf(t *testing.T, amountMinor string, lines []stlapi.AllocationLineView) string {
	t.Helper()
	sum := int64(0)
	var out []string
	for _, l := range lines {
		if l.Target.Kind != stlapi.ChargeTargetShipment || l.Target.ShipmentID != l.LineID {
			t.Fatalf("line %+v", l)
		}
		sum += mustInt(t, l.AmountMinor)
		out = append(out, l.LineID+" "+l.Weight+": "+l.AmountMinor)
	}
	if sum != mustInt(t, amountMinor) {
		t.Fatalf("the shares add up to %d of %s: %v", sum, amountMinor, out)
	}
	return strings.Join(out, ", ")
}

// WBS S7-05 "分摊费用之和与货代账单逐分守恒；各订单经营毛利准确扣减": three orders left in one 40HQ. The forwarder quoted
// 1200.00 USD of sea freight and billed 1234.57, split by volume (24, 22 and 22 CBM), and billed 3456.79 CNY
// of port charges, split by gross weight (8000, 9000 and 9000 KG): neither divides evenly, and each split adds
// up to its bill to the cent. Every order's operating result — expected, executing and confirmed, and that of
// its batch — is lower by exactly its shares, those in CNY at the settlement rate, HALF_UP once; before the
// allocation none is, and the result says so.
func TestAContainersFreightReducesEachOrdersResultByItsShare(t *testing.T) {
	w := newContainerFreightWorld(t)
	shipments := w.three()
	w.planned("ccn.1", 0, shipments...)
	w.loaded("ccn.1", 1)
	for _, id := range shipments {
		w.granted(id)
		_, err := w.confirm(w.merch, id, 2)
		w.must(err)
		_, err = w.c.STL.ConfirmSettlement(w.treasury, salesCmd(w.key(), "st."+id, id))
		w.must(err)
	}
	cny := w.currency(w.author, w.reviewer, "CNY", w.win)
	rate := w.fxRate("CNY", "USD", "0.1393", polapi.PurposeSettlement, time.Now().Add(-time.Hour))
	settlement := stlapi.ConfigRef{Kind: rate.Kind, ConfigID: rate.ID, Revision: rate.Revision}

	quoted := w.chargeOf("freight.usd", stlapi.ChargeEstimated, stlapi.ComponentMainCarriage, "1200.00", w.usd, nil, w.ordersOf()...)
	_, err := w.c.STL.RecordCharge(w.officer, quoted)
	w.must(err)
	e, err := w.byMeasure(w.officer, "freight.usd", 1, "ccn.1", stlapi.MeasureVolume)
	w.must(err)
	if got := sharesOf(t, "120000", e.Lines); got != "sh.1 24: 42353, sh.2 22: 38824, sh.3 22: 38823" || e.Status != stlapi.ChargeEstimated || e.RowVersion != 2 {
		t.Fatalf("the quoted freight %s, %+v", got, e)
	}
	bill := w.chargeOf("freight.usd", stlapi.ChargePending, "", "1234.57", w.usd, nil)
	bill.ExpectedVersion, bill.Beneficiaries, bill.FeeCategory, bill.Currency, bill.Conversion = 2, nil, nil, nil, nil
	_, err = w.c.STL.RecordCharge(w.officer, bill)
	w.must(err)
	_, err = w.c.STL.ConfirmCharge(w.treasury, stlapi.ConfirmCharge{IdempotencyKey: w.key(), ChargeID: "freight.usd", ExpectedVersion: 3,
		EvidenceIDs: []string{"evidence"}, Reason: "账单核对无误"})
	w.must(err)
	f, err := w.byMeasure(w.officer, "freight.usd", 4, "ccn.1", stlapi.MeasureVolume)
	w.must(err)
	if got := sharesOf(t, "123457", f.Lines); got != "sh.1 24: 43573, sh.2 22: 39942, sh.3 22: 39942" || f.AllocationSeq != 2 || f.RowVersion != 5 {
		t.Fatalf("the billed freight %s, %+v", got, f)
	}

	var benefits []stlapi.ChargeTarget
	for i, id := range shipments {
		benefits = append(benefits, shipmentTarget(w.orders[i].ObjectID, id))
	}
	w.billed(w.chargeOf("port.cny", stlapi.ChargePending, stlapi.ComponentOther, "3456.79", cny, &settlement, benefits...))
	for _, o := range w.orders {
		v, err := w.c.STL.GetOrderResult(w.treasury, o.ObjectID)
		w.must(err)
		if gaps := strings.Join(v.Live.Executing.Gaps, "; "); !strings.Contains(gaps, "charge port.cny benefits several orders and is not allocated") {
			t.Fatalf("%s before the port charges are split: %q", o.ObjectID, gaps)
		}
	}
	p, err := w.byMeasure(w.officer, "port.cny", 2, "ccn.1", stlapi.MeasureGrossWeight)
	w.must(err)
	if got := sharesOf(t, "345679", p.Lines); got != "sh.1 8000: 106363, sh.2 9000: 119658, sh.3 9000: 119658" || p.Currency != "CNY" {
		t.Fatalf("the port charges %s, %+v", got, p)
	}

	// 1063.63 CNY × 0.1393 = 148.163659 USD, 1196.58 CNY × 0.1393 = 166.683594 USD.
	for i, want := range []struct{ quoted, freight, port int64 }{{42353, 43573, 14816}, {38824, 39942, 16668}, {38823, 39942, 16668}} {
		v, err := w.c.STL.GetOrderResult(w.treasury, w.orders[i].ObjectID)
		w.must(err)
		share := want.freight + want.port
		confirmed := v.Live.Confirmed
		for what, x := range map[string]struct {
			got  string
			want int64
		}{
			"expected charges": {v.Live.Forecast.DirectChargesMinor, want.quoted}, "expected result": {v.Live.Forecast.ResultMinor, 96000 - want.quoted},
			"executing charges": {v.Live.Executing.DirectChargesMinor, share}, "executing result": {v.Live.Executing.ResultMinor, 96000 - share},
			"confirmed charges": {confirmed.DirectChargesMinor, share}, "confirmed result": {confirmed.ResultMinor, 80000 - share},
			"charges of no batch": {confirmed.OrderLevelChargesMinor, 0},
		} {
			if x.got != strconvI(x.want) {
				t.Errorf("order %d, %s: %s, want %d", i+1, what, x.got, x.want)
			}
		}
		if len(confirmed.Batches) != 1 || confirmed.Batches[0].ShipmentID != shipments[i] || confirmed.Batches[0].DirectChargesMinor != strconvI(share) ||
			confirmed.Batches[0].ResultMinor != strconvI(80000-share) {
			t.Errorf("order %d, its batch: %+v", i+1, confirmed.Batches)
		}
		if gaps := strings.Join(v.Live.Executing.Gaps, "; "); strings.Contains(gaps, "charge ") {
			t.Errorf("order %d, after the split: %q", i+1, gaps)
		}
	}
}

// packed prepares sh.1, sh.2 and sh.3, one of each order, whose cartons, pieces and weights do not go
// together — 7, 5 and 5 cartons with 70, 50 and 100 PCS of 73.5, 60 and 102 KG — and loads them as ccn.1.
func (w *containerFreightWorld) packed() {
	w.t.Helper()
	big := boxes(5, "3", "20.4", "20")
	big.Contents[0].QuantityPerCarton = "20"
	for i, p := range []struct {
		quantity string
		boxes    fulapi.Package
	}{{"70", boxes(7, "1.5", "10.5", "10")}, {"50", boxes(5, "1.5", "12", "11")}, {"100", big}} {
		id := "sh." + strconvI(int64(i+1))
		w.ofOrder(i, id, p.quantity)
		w.measured(id, 1, p.boxes)
	}
	w.planned("ccn.1", 0, "sh.1", "sh.2", "sh.3")
	w.loaded("ccn.1", 1)
}

// A container's charge is split by the measure the credit officer or an AI agent names: cartons, pieces and
// gross weight give the shipments different shares of one bill, a credit is split on its absolute value and
// a currency without minor units in whole units. The newest allocation counts and the earlier ones are
// kept, each with the consolidation, its version and the measure; the event of an allocation says them, and
// says nothing of a consolidation when the weights were stated, which stays possible at any time.
func TestAContainersChargeBySeveralMeasures(t *testing.T) {
	w := newContainerFreightWorld(t)
	w.packed()
	agent := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.stl"), DataScope: "company",
		Permissions: []string{stlapi.CommandAllocateCharge, "stl.read", "ful.read", "trd.read"}})
	w.billed(w.chargeOf("port.usd", stlapi.ChargePending, stlapi.ComponentOther, "100.00", w.usd, nil, w.ordersOf()...))
	for i, x := range []struct {
		ctx                    context.Context
		measure, basis, shares string
	}{
		{w.officer, stlapi.MeasureCartons, stlapi.AllocationByQuantity, "sh.1 7: 4118, sh.2 5: 2941, sh.3 5: 2941"},
		{agent, stlapi.MeasurePieces, stlapi.AllocationByQuantity, "sh.1 70: 3182, sh.2 50: 2273, sh.3 100: 4545"},
	} {
		r, err := w.byMeasure(x.ctx, "port.usd", int64(i+2), "ccn.1", x.measure)
		if err != nil {
			t.Fatalf("%s: %v", x.measure, err)
		}
		if got := sharesOf(t, "10000", r.Lines); got != x.shares {
			t.Errorf("100.00 USD by %s: %s, want %s", x.measure, got, x.shares)
		}
	}
	stated := stlapi.AllocateCharge{IdempotencyKey: w.key(), ChargeID: "port.usd", ExpectedVersion: 4, Basis: stlapi.AllocationByWeight,
		DataBasis: "合成：货代分票重量", Lines: []stlapi.AllocationLine{{LineID: "A", Target: orderTarget(w.orders[0].ObjectID), Weight: "1"},
			{LineID: "B", Target: shipmentTarget(w.orders[1].ObjectID, "sh.2"), Weight: "3"}}}
	if r, err := w.c.STL.AllocateCharge(w.officer, stated); err != nil || r.Lines[0].AmountMinor != "2500" || r.Lines[1].AmountMinor != "7500" {
		t.Fatalf("stated weights after measured ones %+v %v", r, err)
	}
	v, err := w.c.STL.GetCharge(w.officer, "port.usd")
	w.must(err)
	loadedAt := w.consolidation("ccn.1").Loading.LoadedAt
	for i, measure := range []string{stlapi.MeasureCartons, stlapi.MeasurePieces} {
		a := v.Allocations[i]
		if a.Consolidation == nil || *a.Consolidation != (stlapi.AllocationConsolidationView{ConsolidationID: "ccn.1", Version: 2, Measure: measure}) ||
			a.Basis != stlapi.AllocationByQuantity || a.Current || a.DataBasis != "FUL consolidation ccn.1 at version 2: "+measure+
			" of each shipment as measured when 40HQ CSQU3054383 was loaded at "+kernel.FormatTimestamp(loadedAt) {
			t.Errorf("allocation %d as read %+v", i+1, a)
		}
	}
	if a := v.Allocations[2]; len(v.Allocations) != 3 || a.Consolidation != nil || !a.Current || a.Basis != stlapi.AllocationByWeight || a.DataBasis != stated.DataBasis {
		t.Errorf("the stated allocation as read %+v", a)
	}
	var said []string
	for _, e := range w.events("company.A", stlapi.Source) {
		if e.Type == stlapi.EventChargeAllocated && e.Payload["charge_id"] == "port.usd" {
			said = append(said, jsonString([]any{e.Payload["basis"], e.Payload["consolidation_id"], e.Payload["consolidation_version"], e.Payload["measure"]}))
		}
	}
	if got := strings.Join(said, " "); got != `["quantity","ccn.1",2,"cartons"] ["quantity","ccn.1",2,"pieces"] ["weight",null,null,null]` {
		t.Errorf("the events say %s", got)
	}

	w.billed(w.chargeOf("credit.usd", stlapi.ChargePending, stlapi.ComponentOther, "-0.05", w.usd, nil, w.ordersOf()...))
	r, err := w.byMeasure(w.officer, "credit.usd", 2, "ccn.1", stlapi.MeasurePieces)
	w.must(err)
	if got := sharesOf(t, "-5", r.Lines); got != "sh.1 70: -2, sh.2 50: -1, sh.3 100: -2" {
		t.Errorf("a credit of 0.05 USD by pieces: %s", got)
	}
	jpy := w.configure(w.author, w.reviewer, polapi.KindCurrency, "JPY", 0, w.win.from, time.Time{}, currencyData("JPY", 0, "JPY"), true)
	rate := w.fxRate("JPY", "USD", "0.0065", polapi.PurposeSettlement, time.Now().Add(-time.Hour))
	w.billed(w.chargeOf("port.jpy", stlapi.ChargePending, stlapi.ComponentOther, "1000", jpy, &stlapi.ConfigRef{Kind: rate.Kind, ConfigID: rate.ID,
		Revision: rate.Revision}, w.ordersOf()...))
	r, err = w.byMeasure(w.officer, "port.jpy", 2, "ccn.1", stlapi.MeasureGrossWeight)
	w.must(err)
	if got := sharesOf(t, "1000", r.Lines); got != "sh.1 73.5: 312, sh.2 60: 255, sh.3 102: 433" || r.AmountMinor != "1000" {
		t.Errorf("1000 JPY by gross weight: %s", got)
	}
}

// What a container's measures do not answer is refused, and says what to do: a consolidation FUL does not
// show the caller, or not loaded; one whose review is open, until it is settled, which moves the version the
// allocation keeps; a charge that benefits what was not in it, or not all that was. A consolidation stated
// beside weights is one or the other, evidence nobody registered is refused as before, and nothing refused
// is stored.
func TestAConsolidationSplitsOnlyItsOwnBill(t *testing.T) {
	w := newContainerFreightWorld(t)
	shipments := w.three()
	w.ofOrder(0, "sh.other", "10")
	w.planned("ccn.1", 0, shipments...)
	orders := w.ordersOf()
	w.billed(w.chargeOf("freight.all", stlapi.ChargePending, stlapi.ComponentMainCarriage, "1234.57", w.usd, nil,
		shipmentTarget(w.orders[0].ObjectID, "sh.1"), orders[1], orders[2]))
	w.billed(w.chargeOf("freight.two", stlapi.ChargePending, stlapi.ComponentMainCarriage, "10.00", w.usd, nil, orders[0], orders[1]))
	w.billed(w.chargeOf("freight.other", stlapi.ChargePending, stlapi.ComponentMainCarriage, "10.00", w.usd, nil,
		append([]stlapi.ChargeTarget{shipmentTarget(w.orders[0].ObjectID, "sh.other")}, orders...)...))
	const at = "/args/consolidation/consolidation_id"
	refused := func(what, charge, consolidation, code, reason string) {
		t.Helper()
		_, err := w.byMeasure(w.officer, charge, 2, consolidation, stlapi.MeasureVolume)
		refusedBecause(t, what, err, code, at, reason)
	}
	refused("an unknown consolidation", "freight.all", "ccn.none", kernel.CodeReferenceInvalid, "FUL shows no such consolidation, loaded")
	refused("a planned consolidation", "freight.all", "ccn.1", kernel.CodeReferenceInvalid, "FUL shows no such consolidation, loaded")
	w.loaded("ccn.1", 1)
	refused("a beneficiary that was not in it", "freight.other", "ccn.1", kernel.CodeInvalidKnownValue,
		"The charge benefits shipment sh.other, which was not in the container: state the lines")
	refused("a shipment of it the charge does not benefit", "freight.two", "ccn.1", kernel.CodeInvalidKnownValue,
		"Shipment sh.3 of order "+w.orders[2].ObjectID+" was in the container and the charge does not benefit it: state the lines")
	w.measured("sh.2", 2, boxes(10, "2.3", "950", "930"))
	refused("a consolidation under review", "freight.all", "ccn.1", kernel.CodeInvalidState,
		"A review of the consolidation is open: settle it in fulfilment first, or state the lines")
	_, err := w.settled("ccn.1", 3, fulapi.ConsolidationUnaffected)
	w.must(err)

	// officer.2 records a charge of the container and then sees no more than what is their own: the charge, and
	// none of the merchandiser's shipments.
	grant := bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "officer.2"), DataScope: "company",
		Permissions: []string{stlapi.CommandRecordCharge, stlapi.CommandAllocateCharge, "stl.read", "ful.read", "trd.read", "pol.read", "pty.read", "evd.read"}}
	_, err = w.c.STL.RecordCharge(w.provision(grant), w.chargeOf("freight.own", stlapi.ChargePending, stlapi.ComponentMainCarriage, "10.00", w.usd, nil,
		orders...))
	w.must(err)
	grant.DataScope = "own"
	_, err = w.byMeasure(w.provision(grant), "freight.own", 1, "ccn.1", stlapi.MeasureVolume)
	refusedAt(t, "a consolidation the caller does not see", err, kernel.CodeReferenceInvalid, at)
	stranger := w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: actorRef("human", "officer.b"), DataScope: "company",
		Permissions: []string{stlapi.CommandAllocateCharge, "stl.read", "ful.read"}})
	_, err = w.byMeasure(stranger, "freight.all", 2, "ccn.1", stlapi.MeasureVolume)
	refusedAt(t, "another company's charge and consolidation", err, kernel.CodeNotFound, "/args/charge_id")

	allocate := stlapi.AllocateCharge{IdempotencyKey: w.key(), ChargeID: "freight.all", ExpectedVersion: 2, EvidenceIDs: []string{"evidence", "src.none"},
		Consolidation: &stlapi.AllocationConsolidation{ConsolidationID: "ccn.1", Measure: stlapi.MeasureVolume}}
	_, err = w.c.STL.AllocateCharge(w.officer, allocate)
	refusedAt(t, "evidence nobody registered", err, kernel.CodeReferenceInvalid, "/args/evidence_ids/1")
	allocate.EvidenceIDs, allocate.DataBasis = []string{"evidence"}, "合成"
	_, err = w.c.STL.AllocateCharge(w.officer, allocate)
	refusedBecause(t, "a data basis beside it", err, kernel.CodeSchemaInvalid, "/args/data_basis",
		"What the consolidation measured decides it: leave it out, or leave out consolidation")
	if n := w.count("company.A", "brant_stl.charge_allocation"); n != 0 {
		t.Fatalf("the refused allocations stored %d", n)
	}
	allocate.DataBasis = ""
	r, err := w.c.STL.AllocateCharge(w.officer, allocate)
	w.must(err)
	if got := sharesOf(t, "123457", r.Lines); got != "sh.1 24: 43573, sh.2 22: 39942, sh.3 22: 39942" {
		t.Fatalf("a shipment and two orders as beneficiaries, by what was measured at the loading: %s", got)
	}
	if v, err := w.c.STL.GetCharge(w.officer, "freight.all"); err != nil || v.Allocations[0].Consolidation.Version != 4 ||
		len(v.Allocations[0].EvidenceIDs) != 1 {
		t.Fatalf("the allocation after the review %+v %v", v.Allocations, err)
	}
}

// Over HTTP with OIDC access tokens: the credit officer has a container's freight split by volume; the same
// key is answered from the ledger, the command reconciles, a stale version is a conflict, weights beside the
// consolidation and an unknown measure are refused at their member, and an AI actor is refused at the
// transport though its grant holds the command. The charge's read says what its allocation was split by, as
// its schema does. The database keeps an allocation either stated or measured, also around the application.
func TestAllocationByAConsolidationOverHTTP(t *testing.T) {
	const at = "/api/brant/v1/stl/commands/" + stlapi.CommandAllocateCharge
	w := newContainerFreightWorld(t)
	w.planned("ccn.1", 0, w.three()...)
	w.loaded("ccn.1", 1)
	w.billed(w.chargeOf("freight.usd", stlapi.ChargePending, stlapi.ComponentMainCarriage, "1234.57", w.usd, nil, w.ordersOf()...))
	w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.stl"), DataScope: "company",
		Permissions: []string{stlapi.CommandAllocateCharge, "stl.read", "ful.read", "trd.read"}})
	is := newIssuer(t)
	handler, err := w.platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	w.must(err)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	officer := &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", "officer.1", "human")}
	agent := &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", "agent.stl", "ai"), n: 500}

	args := func(version int, measure string) map[string]any {
		return map[string]any{"charge_id": "freight.usd", "expected_version": version, "evidence_ids": []string{"evidence"},
			"consolidation": map[string]any{"consolidation_id": "ccn.1", "measure": measure}}
	}
	if status, out := agent.try("stl", stlapi.Contract, stlapi.CommandAllocateCharge, args(2, stlapi.MeasureVolume)); status != http.StatusForbidden ||
		out["code"] != kernel.CodePermissionDenied {
		t.Fatalf("an AI actor: %d %v", status, out)
	}
	beside := args(2, stlapi.MeasureVolume)
	beside["lines"] = []any{}
	for what, x := range map[string]struct {
		args       map[string]any
		status     int
		code, path string
	}{
		"lines beside it":    {beside, http.StatusUnprocessableEntity, kernel.CodeSchemaInvalid, "/args/lines"},
		"an unknown measure": {args(2, "cbm"), http.StatusUnprocessableEntity, kernel.CodeSchemaInvalid, "/args/consolidation/measure"},
		"a stale version":    {args(1, stlapi.MeasureVolume), http.StatusConflict, kernel.CodeVersionConflict, "/args/expected_version"},
	} {
		status, out := officer.try("stl", stlapi.Contract, stlapi.CommandAllocateCharge, x.args)
		fields, _ := out["field_errors"].([]any)
		if status != x.status || out["code"] != x.code || len(fields) != 1 || figure(fields[0].(map[string]any), "path") != x.path {
			t.Errorf("%s: %d %v", what, status, out)
		}
	}
	body := map[string]any{"contract": stlapi.Contract, "command": stlapi.CommandAllocateCharge, "idempotency_key": "stl.ccn.1", "args": args(2, stlapi.MeasureVolume)}
	status, r := officer.do("POST", at, body)
	if status != http.StatusOK || r["row_version"] != float64(3) || r["status"] != stlapi.ChargeConfirmed {
		t.Fatalf("allocated %d %v", status, r)
	}
	if status, again := officer.do("POST", at, body); status != http.StatusOK || again["replayed"] != true || again["action_id"] != r["action_id"] {
		t.Fatalf("the same key %d %v", status, again)
	}
	if status, rec := officer.do("POST", at+"/reconcile", body); status != http.StatusOK || rec["state"] != "committed" || rec["action_id"] != r["action_id"] {
		t.Fatalf("reconciled %d %v", status, rec)
	}
	const read = "/api/brant/v1/stl/charges/{id}"
	v := documentProbe(t, w.platform, w.tenant, "officer.1").get(read, strings.Replace(read, "{id}", "freight.usd", 1))
	allocations, _ := v["allocations"].([]any)
	if len(allocations) != 1 {
		t.Fatalf("the charge as read %v", v)
	}
	a := allocations[0].(map[string]any)
	if lines, _ := a["lines"].([]any); a["basis"] != stlapi.AllocationByVolume || len(lines) != 3 ||
		jsonString(a["consolidation"]) != `{"consolidation_id":"ccn.1","measure":"volume_cbm","version":2}` || jsonString(lines[0]) !=
		`{"amount_minor":"43573","line_id":"sh.1","target":{"kind":"shipment","order_id":"`+w.orders[0].ObjectID+`","shipment_id":"sh.1"},"weight":"24"}` {
		t.Fatalf("its allocation as read %v", a)
	}

	for what, columns := range map[string]string{
		"volume without a consolidation":       "'volume', NULL, NULL, NULL",
		"a measure without its consolidation":  "'weight', NULL, NULL, 'gross_weight_kg'",
		"a consolidation without a measure":    "'weight', 'ccn.1', 2, NULL",
		"a basis the measure does not lead to": "'amount', 'ccn.1', 2, 'cartons'",
	} {
		err := w.exec("company.A", `INSERT INTO brant_stl.charge_allocation (tenant_id, company_id, charge_id, allocation_seq, charge_version, data_basis,
			evidence_ids, currency, minor_units, amount_minor, allocated_by_kind, allocated_by_id, allocate_epoch, allocated_at, basis, consolidation_id,
			consolidation_version, measure) SELECT tenant_id, company_id, charge_id, 2, 4, data_basis, evidence_ids, currency, minor_units, amount_minor,
			allocated_by_kind, allocated_by_id, allocate_epoch, allocated_at, `+columns+` FROM brant_stl.charge_allocation`)
		if err == nil || !strings.Contains(err.Error(), "charge_allocation_measured") {
			t.Errorf("%s: %v", what, err)
		}
	}
}
