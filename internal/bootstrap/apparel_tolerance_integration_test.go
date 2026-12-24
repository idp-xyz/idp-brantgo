//go:build integration

package bootstrap_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// WBS S7-03 unit B on PostgreSQL 16: the delivery tolerance of an apparel contract (design 5.3,
// ADR-BR-EXT-007, APP-T13, APP-D05). The world is the FUL world (newFulWorld: TRD's, STL's, CNX's,
// PTY's and QLT's real guard functions; PUR's deliveries on the in-memory port) with FUL composed
// as the process composes it for an over shipment — STL's OverShipmentCreditGuard v1 wired — and
// industry.apparel enabled. Its apparel orders are the fixture's one line, 120 PCS at 8.00 USD
// (960.00), with the tolerance the test states. Python V0.50 has no tolerance: the tests cite the
// design.

// creditPlan is 30 % on order confirmation and 70 % 30 days after shipment: 288.00 + 672.00 of the
// 960.00, the credit portion 67200 (TRD-INV-022).
var creditPlan = &polapi.PaymentTerms{Name: "30% on order confirmation, 70% 30 days after shipment", Stages: []polapi.PaymentStage{
	{StageID: "P1", Percent: "30", Trigger: polapi.TriggerOrderConfirmed},
	{StageID: "P2", Percent: "70", Trigger: polapi.TriggerAfterShipment, Days: 30}}}

// newToleranceWorld is the FUL world on plan (nil: the fixture's 100 % before shipment) with the
// credit guard wired and industry.apparel enabled.
func newToleranceWorld(t *testing.T, plan *polapi.PaymentTerms) *fulWorld {
	t.Helper()
	if plan != nil {
		paymentPlans.Store(t, plan)
		defer paymentPlans.Delete(t)
	}
	w := newFulWorld(t)
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	w.must(err)
	w.ful, err = ful.New(db, ful.Upstream{Orders: heldOrders{Orders: ful.TRDOrders(w.c.TRD), hold: w.hold},
		Releases: heldReleases{Releases: ful.QLTReleases(w.qlt), hold: w.hold}, Deliveries: w.deliveries, Screening: ful.PTYScreening(),
		Sources: w.c.EVD, Compliance: ful.CNXCompliance(), Payments: heldPayments{Payments: ful.STLPayments(), hold: w.hold},
		Documents: ful.DocumentPorts(w.c.POL, w.c.PTY, w.c.TRD).WithCertificates(w.c.CNX), Costs: w.c.CST, Credits: ful.STLCredits()})
	w.must(err)
	_, err = w.c.EXT.Enable(w.author, plugin.EnablePlugin{IdempotencyKey: w.key(), PluginID: plugin.ApparelPluginID})
	w.must(err)
	return w
}

// tolerance is a delivery tolerance of whole-order ratio order and per-line ratio line, short and
// over alike.
func tolerance(order, line string) *trdapi.DeliveryTolerance {
	return &trdapi.DeliveryTolerance{ShortPct: order, OverPct: order, PerLineShortPct: line, PerLineOverPct: line}
}

// apparelOrder activates apparel order "order.<id>" under tolerance t (nil: none), makes it the
// world's order and has every stage of its plan paid.
func (w *fulWorld) apparelOrder(id string, t *trdapi.DeliveryTolerance) trdapi.OrderReceipt {
	w.t.Helper()
	d := w.apparelData()
	d.DeliveryTolerance = t
	o := w.activeOrderFrom(id, d)
	w.use(o)
	w.payable(o)
	return o
}

// use makes o the world's order and its line L1 the world's line: the in-memory releases and
// deliveries of the FUL world state the SKU of that line, and an apparel order sells another SKU
// than the world's generic order.
func (w *fulWorld) use(o trdapi.OrderReceipt) {
	w.t.Helper()
	facts, err := w.c.TRD.ResolveActiveOrders(w.author, []string{o.ObjectID})
	w.must(err)
	f := facts[o.ObjectID]
	if f.Code != "" || len(f.Lines) != 1 {
		w.t.Fatalf("order %+v", f)
	}
	w.order, w.line = o, f.Lines[0]
}

// shipmentOf prepares shipment id of the world's order by merchandiser i: one shipment line per
// quantity, each of order line L1 on a release and a delivery line of its own.
func (w *fulWorld) shipmentOf(id string, quantities ...string) (fulapi.ShipmentReceipt, error) {
	w.t.Helper()
	cmd := fulapi.PrepareShipment{IdempotencyKey: w.key(), ShipmentID: id, OrderID: w.order.ObjectID, Route: fulapi.RouteSupplierDirect}
	for i, q := range quantities {
		c := "commitment." + id + "." + string(rune('a'+i))
		rel, d := w.released(c, q), w.delivered(c, q)
		cmd.Lines = append(cmd.Lines, fulapi.ShipmentLine{LineID: "S" + string(rune('1'+i)), OrderLineID: "L1", Quantity: q, SupplierDelivery: d,
			QualityReleaseID: rel})
	}
	return w.ful.PrepareShipment(w.merch, cmd)
}

// confirmed prepares, releases and confirms shipment id of the world's order.
func (w *fulWorld) confirmedOf(id string, quantities ...string) fulapi.ShipmentView {
	w.t.Helper()
	_, err := w.shipmentOf(id, quantities...)
	w.must(err)
	w.granted(id)
	_, err = w.confirm(w.merch, id, 1)
	w.must(err)
	return w.shipment(id)
}

func reason(err error) string {
	if rej, ok := kernel.AsRejection(err); ok && len(rej.Fields) > 0 {
		return rej.Fields[0].Reason
	}
	return ""
}

// APP-T13 on an order of total ±3 % and per line ±5 % on credit terms (ADR-BR-EXT-007, design 5.3):
// the tolerance is sealed with the quote (another business hash than the same quote without one),
// carried by the order and answered by OrderGuard v1; a generic quote states none. STL reserves the
// credit portion with the over-shipment allowance TRD states (67200 + 4800). 123 of 120 (+2.5 %,
// the whole-order cap floor(120 × 1.03)) ships, its 24.00 excess covered by that reservation; 124 is
// beyond the order's cap and 127 beyond the line's (DELIVERY_TOLERANCE_EXCEEDED); STL settles the
// 123 that shipped (984.00). A generic order still ships nothing over (SHIPMENT_QUANTITY_EXCEEDED).
func TestApparelDeliveryToleranceShipsOverWithinCapsAndCreditAPPT13(t *testing.T) {
	w := newToleranceWorld(t, creditPlan)
	generic := w.order

	// The contract: sealed, hashed, refused on a generic quote, limited to 20 %.
	withTolerance := w.apparelData()
	withTolerance.DeliveryTolerance = tolerance("0.03", "0.05")
	_, err := w.saveQuote(w.author, "hash.with", 0, withTolerance)
	w.must(err)
	sealedWith, err := w.freezeQuote(w.author, "hash.with", 1, 1)
	w.must(err)
	_, err = w.saveQuote(w.author, "hash.without", 0, w.apparelData())
	w.must(err)
	sealedWithout, err := w.freezeQuote(w.author, "hash.without", 1, 1)
	w.must(err)
	if sealedWith.BusinessHash == sealedWithout.BusinessHash {
		t.Fatal("the delivery tolerance is not part of the business hash")
	}
	onGeneric := w.data()
	onGeneric.DeliveryTolerance = tolerance("0.03", "0.05")
	_, err = w.saveQuote(w.author, "generic.tolerance", 0, onGeneric)
	if code(err) != plugin.CodeDocumentProfileMismatch || path(err) != "/args/data/delivery_tolerance" {
		t.Fatalf("a generic quote with a tolerance: %s at %s", code(err), path(err))
	}
	tooWide := w.apparelData()
	tooWide.DeliveryTolerance = tolerance("0.03", "0.21")
	_, err = w.saveQuote(w.author, "wide.tolerance", 0, tooWide)
	if code(err) != kernel.CodeSchemaInvalid || path(err) != "/args/data/delivery_tolerance/per_line_short_pct" {
		t.Fatalf("a tolerance above 20 %%: %s at %s", code(err), path(err))
	}

	o := w.apparelOrder("tol", tolerance("0.03", "0.05"))
	guard := w.orderGuard(trdapi.OrderBinding{OrderID: o.ObjectID, OrderRevision: o.OrderRevision, OrderHash: o.OrderHash})
	if r, ok := guard.Tolerance.Ratios(); !guard.Usable() || !ok || r.Over.String() != "0.03" || r.LineOver.String() != "0.05" ||
		r.Short.String() != "0.03" || r.LineShort.String() != "0.05" {
		t.Fatalf("OrderGuard v1 answers %+v", guard)
	}
	snap := w.snapshots(w.author, o.ObjectID)[o.ObjectID]
	if snap.DeliveryTolerance != *tolerance("0.03", "0.05") || snap.CreditPortionMinor != "67200" || snap.OverShipmentAllowanceMinor != "4800" {
		t.Fatalf("order terms %+v portion %s allowance %s", snap.DeliveryTolerance, snap.CreditPortionMinor, snap.OverShipmentAllowanceMinor)
	}
	res, err := w.c.STL.GetReservation(w.credit.officer, "res."+o.ObjectID+".r1")
	w.must(err)
	if res.PortionMinor != "72000" || res.OverShipmentAllowanceMinor != "4800" || res.ExposureMinor != "72000" {
		t.Fatalf("the reservation holds %s with allowance %q, exposure %s", res.PortionMinor, res.OverShipmentAllowanceMinor, res.ExposureMinor)
	}
	if g := w.orderGuard(trdapi.OrderBinding{OrderID: generic.ObjectID, OrderRevision: generic.OrderRevision, OrderHash: generic.OrderHash}); !g.Tolerance.IsZero() {
		t.Fatalf("a generic order's tolerance %+v", g.Tolerance)
	}

	// Beyond the caps: the whole order at 124 (cap 123), one line at 127 (cap 126).
	_, err = w.shipmentOf("over.order", "120", "4")
	if code(err) != fulapi.CodeDeliveryToleranceExceeded || path(err) != "/args/lines" || !strings.Contains(reason(err), "may ship 123") {
		t.Fatalf("124 of 120: %s at %s: %s", code(err), path(err), reason(err))
	}
	_, err = w.shipmentOf("over.line", "120", "7")
	if code(err) != fulapi.CodeDeliveryToleranceExceeded || path(err) != "/args/lines/1/quantity" || !strings.Contains(reason(err), "may ship 126") {
		t.Fatalf("127 of 120: %s at %s: %s", code(err), path(err), reason(err))
	}

	// Within them: 123 ships, and the 24.00 it ships over is covered by the reservation.
	v := w.confirmedOf("over.ok", "120", "3")
	if v.Status != fulapi.StatusConfirmed {
		t.Fatalf("123 of 120 %+v", v)
	}
	if got := guardValue(v, "stl.over_shipment_credit_guard.v1"); got != "covered/res."+o.ObjectID+".r1/excess=2400/allowance=4800/USD" {
		t.Fatalf("the credit guard's evidence %q", got)
	}
	if got := guardValue(v, "delivery_tolerance"); got != "line_over=0.05/over=0.03/total=120" {
		t.Fatalf("the tolerance evidence %q", got)
	}
	if got, err := w.shipped("company.A", o.ObjectID); err != nil || len(got) != 1 || !strings.HasPrefix(got[0], "L1 ") || !strings.Contains(got[0], " 123 ") {
		t.Fatalf("ShipmentFacts v1 %q %v", got, err)
	}
	// Nothing more ships: one piece is beyond the order's cap.
	if _, err = w.shipmentOf("over.more", "1"); code(err) != fulapi.CodeDeliveryToleranceExceeded {
		t.Fatalf("one more piece: %s", code(err))
	}

	// STL settles what shipped: 123 × 8.00.
	st, err := w.c.STL.ConfirmSettlement(w.treasury, stlapi.ConfirmSettlement{IdempotencyKey: w.key(), StatementID: "statement.over",
		StatementKind: stlapi.StatementSales, Sources: []stlapi.SettlementSourceRef{{ShipmentID: "over.ok", LineID: "S1"},
			{ShipmentID: "over.ok", LineID: "S2"}}})
	w.must(err)
	if st.AmountMinor != "98400" {
		t.Fatalf("the statement settles %s", st.AmountMinor)
	}

	// A generic order keeps zero tolerance, byte for byte: the code, the path and the words.
	w.use(generic)
	_, err = w.shipmentOf("generic.over", "120", "1")
	if code(err) != fulapi.CodeShipmentQuantityExceeded || path(err) != "/args/lines/1/quantity" ||
		reason(err) != "Order line L1 orders 120; 0 shipped before and 121 in this shipment exceed it" {
		t.Fatalf("121 of a generic 120: %s at %s: %s", code(err), path(err), reason(err))
	}
	g := w.confirmedOf("generic.full", "120")
	if guardValue(g, "stl.over_shipment_credit_guard.v1") != "" || guardValue(g, "delivery_tolerance") != "" {
		t.Fatalf("a generic confirmation records tolerance evidence: %+v", g.Confirmation.Guards)
	}
}

// ADR-BR-EXT-007 "an over shipment never passes on a prepaid assumption it has not met": on an
// order paid in full before shipment STL holds no credit for it, TRD states no allowance, and the
// confirmation of 123 of 120 — within the caps, its release granted — is refused by the credit
// guard (COMMERCIAL_RELEASE_BLOCKED); the ordered 120 confirm as ever, and the 3 over are then
// refused again.
func TestApparelOverShipmentNeedsCreditOnAPrepaidOrder(t *testing.T) {
	w := newToleranceWorld(t, nil)
	o := w.apparelOrder("prepaid", tolerance("0.03", "0.05"))
	if snap := w.snapshots(w.author, o.ObjectID)[o.ObjectID]; snap.CreditPortionMinor != "0" || snap.OverShipmentAllowanceMinor != "" {
		t.Fatalf("a prepaid order's portion %s and allowance %s", snap.CreditPortionMinor, snap.OverShipmentAllowanceMinor)
	}
	_, err := w.shipmentOf("prepaid.over", "120", "3")
	w.must(err)
	w.granted("prepaid.over")
	_, err = w.confirm(w.merch, "prepaid.over", 1)
	if code(err) != fulapi.CodeCommercialReleaseBlocked || path(err) != "/args/shipment_id" || !strings.Contains(reason(err), "no credit reservation") {
		t.Fatalf("an over shipment of a prepaid order: %s at %s: %s", code(err), path(err), reason(err))
	}
	if v := w.shipment("prepaid.over"); v.Status != fulapi.StatusPrepared || v.RowVersion != 1 {
		t.Fatalf("the refused shipment %+v", v)
	}
	if v := w.confirmedOf("prepaid.exact", "120"); guardValue(v, "stl.over_shipment_credit_guard.v1") != "" {
		t.Fatalf("a confirmation that ships nothing over asked the credit guard: %+v", v.Confirmation.Guards)
	}
	_, err = w.confirm(w.merch, "prepaid.over", 1)
	if code(err) != fulapi.CodeDeliveryToleranceExceeded && code(err) != fulapi.CodeCommercialReleaseBlocked {
		t.Fatalf("the over shipment after the full one: %s", code(err))
	}
}

// APP-T13 "−2.5 % completes within tolerance" (design 5.3, ADR-BR-EXT-007, TRD-INV-019): on total
// ±3 % and per line ±5 %, 116 of 120 is below the order's short floor ceil(120 × 0.97) = 117 and
// order.close stays ORDER_NOT_FULFILLED. At 117 the order may close, giving up three pieces: that is
// a remainder, so the close runs the downstream rule of order.close_remainder — a purchase draft
// still prepared against the order refuses it (DOWNSTREAM_COMMITMENT_OPEN) — and, once the draft is
// voided, is published as a remainder closed, the event PUR, FUL and STL consume, with end_command
// order.close; the order records its end by order.close, 117 shipped of 120. A close that leaves
// nothing unshipped reads no commitment and publishes OrderClosed as before. An apparel order
// without a tolerance closes only on its full quantity.
func TestApparelOrderClosesWithinTheShortTolerance(t *testing.T) {
	w := newToleranceWorld(t, nil)
	closeOrder := func(id string) error {
		_, err := w.c.TRD.CloseOrder(w.author, trdapi.CloseOrder{IdempotencyKey: w.key(), OrderID: id, ExpectedVersion: w.orderVersion(id)})
		return err
	}
	draft := func(id, order string) {
		t.Helper()
		_, err := w.c.PUR.PrepareDraft(w.author, purapi.PrepareDraft{IdempotencyKey: w.key(), DraftID: id, OrderID: order,
			Lines: []purapi.DraftLine{purLine("120", purSource("offer.apparel"))}, SelectionReason: purReason})
		w.must(err)
	}
	lastEnd := func(order string) (string, map[string]any) {
		t.Helper()
		evs := w.events("company.A", trdapi.Source)
		for i := len(evs) - 1; i >= 0; i-- {
			if evs[i].Payload["order_id"] == order && (evs[i].Type == trdapi.EventOrderClosed || evs[i].Type == trdapi.EventOrderRemainderClosed) {
				return evs[i].Type, evs[i].Payload
			}
		}
		t.Fatalf("order %s published no end", order)
		return "", nil
	}

	o := w.apparelOrder("short", tolerance("0.03", "0.05"))
	draft("purchase.short", o.ObjectID)
	w.confirmedOf("short.1", "116")
	err := closeOrder(o.ObjectID)
	if code(err) != trdapi.CodeOrderNotFulfilled || !strings.Contains(reason(err), "needs at least 117") {
		t.Fatalf("closing at 116 of 120: %s: %s", code(err), reason(err))
	}
	w.confirmedOf("short.2", "1")
	err = closeOrder(o.ObjectID)
	if code(err) != trdapi.CodeDownstreamCommitmentOpen || !strings.Contains(reason(err), "purchase_draft purchase.short") {
		t.Fatalf("closing at 117 of 120 with a purchase draft open: %s: %s", code(err), reason(err))
	}
	if v := w.getOrder(o.ObjectID); v.Status != trdapi.OrderActive {
		t.Fatalf("the refused close left the order %s", v.Status)
	}
	_, err = w.c.PUR.VoidDraft(w.author, purapi.VoidDraft{IdempotencyKey: w.key(), DraftID: "purchase.short", ExpectedVersion: 1, Reason: "容差内结案，余量不再采购"})
	w.must(err)
	w.must(closeOrder(o.ObjectID))
	line, end := w.ended(o.ObjectID)
	if v := w.getOrder(o.ObjectID); v.Status != trdapi.OrderClosed || line != "120 117 3" || end.Command != trdapi.CommandCloseOrder ||
		end.DownstreamSource != trdapi.GuardDownstream {
		t.Fatalf("closed within tolerance: %s %s %+v", v.Status, line, end)
	}
	if typ, payload := lastEnd(o.ObjectID); typ != trdapi.EventOrderRemainderClosed || payload["end_command"] != trdapi.CommandCloseOrder ||
		payload["downstream_source"] != trdapi.GuardDownstream {
		t.Fatalf("the close that gave up three pieces published %s %v", typ, payload)
	}

	// Nothing unshipped: no downstream rule, OrderClosed, as before — also with a draft still prepared.
	full := w.apparelOrder("full", tolerance("0.03", "0.05"))
	draft("purchase.full", full.ObjectID)
	w.confirmedOf("full.1", "120")
	w.must(closeOrder(full.ObjectID))
	if line, end := w.ended(full.ObjectID); line != "120 120 0" || end.DownstreamSource != trdapi.GuardNotRequired {
		t.Fatalf("closed in full: %s %+v", line, end)
	}
	if typ, _ := lastEnd(full.ObjectID); typ != trdapi.EventOrderClosed {
		t.Fatalf("the close in full published %s", typ)
	}

	strict := w.apparelOrder("strict", nil)
	w.confirmedOf("strict.1", "119")
	if err = closeOrder(strict.ObjectID); code(err) != trdapi.CodeOrderNotFulfilled {
		t.Fatalf("closing an order without a tolerance at 119 of 120: %s", code(err))
	}
}

// The caps under concurrency (unit file point 2, PG16; S5 D-3): two shipments of 62 of an order
// whose cap is 123 — each fits alone, together they are 124. While the first confirmation holds the
// order's fulfilment root (held right after its last guard), the second waits on that root; once the
// first commits, the second reads its lines and is DELIVERY_TOLERANCE_EXCEEDED. Then three rounds of
// two confirmations racing freely end with exactly one winner each.
func TestTwoApparelConfirmationsNeverExceedTheToleranceCap(t *testing.T) {
	w := newToleranceWorld(t, creditPlan)
	w.apparelOrder("cap", tolerance("0.03", "0.05"))
	_, err := w.shipmentOf("cap.a", "62")
	w.must(err)
	_, err = w.shipmentOf("cap.b", "62")
	w.must(err)
	w.granted("cap.a")
	w.granted("cap.b")
	w.hold.set("order")
	first := make(chan error, 1)
	go func() { _, err := w.confirm(w.merch, "cap.a", 1); first <- err }()
	w.hold.wait(t, first)
	second := make(chan error, 1)
	go func() { _, err := w.confirm(w.merch2, "cap.b", 1); second <- err }()
	select {
	case err := <-second:
		w.hold.open()
		t.Fatalf("the second confirmation did not wait for the fulfilment root: %v (first: %v)", err, <-first)
	case <-time.After(500 * time.Millisecond):
	}
	w.hold.open()
	if err := <-first; err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := <-second; code(err) != fulapi.CodeDeliveryToleranceExceeded || path(err) != "/args/shipment_id" {
		t.Fatalf("second: %s at %s: %s", code(err), path(err), reason(err))
	}

	for round := range 3 {
		suffix := "race" + string(rune('a'+round))
		w.apparelOrder(suffix, tolerance("0.03", "0.05"))
		ids := [2]string{suffix + ".1", suffix + ".2"}
		for _, id := range ids {
			_, err := w.shipmentOf(id, "62")
			w.must(err)
			w.granted(id)
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx := w.merch
				if i == 1 {
					ctx = w.merch2
				}
				_, errs[i] = w.confirm(ctx, id, 1)
			}()
		}
		wg.Wait()
		won, refused := 0, 0
		for _, err := range errs {
			switch code(err) {
			case "OK":
				won++
			case fulapi.CodeDeliveryToleranceExceeded:
				refused++
			default:
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if won != 1 || refused != 1 {
			t.Fatalf("round %d: %d won, %d refused", round, won, refused)
		}
	}
}

// The credit for an excess under concurrency (unit file point 3, ADR-BR-EXT-007, PG16): the order's
// caps allow 126 of a line and 132 in all, and its reservation is made to hold an allowance of two
// pieces only (16.00; as the schema owner, the way a carried-over reservation holds less than the
// revision's allowance). Two shipments of 62 each fit the caps together (124) but ship four pieces
// over, 32.00. Whichever confirms first ships nothing over and asks no credit; the other, judged on
// the first's committed lines under the fulfilment root, is refused by the credit guard. Without
// that serialization both would read an order that shipped nothing and both would pass.
func TestTwoApparelConfirmationsDoNotShareTheOverShipmentCredit(t *testing.T) {
	w := newToleranceWorld(t, creditPlan)
	for round := range 3 {
		suffix := "credit" + string(rune('a'+round))
		o := w.apparelOrder(suffix, &trdapi.DeliveryTolerance{OverPct: "0.1", PerLineOverPct: "0.05"})
		tx, err := pgtest.MigratorPool(t).Begin(t.Context())
		w.must(err)
		s := w.scope("company.A")
		_, err = tx.Exec(t.Context(), `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', $2, true)`, string(s.Tenant),
			string(s.Company))
		w.must(err)
		_, err = tx.Exec(t.Context(), `ALTER TABLE brant_stl.credit_reservation DISABLE TRIGGER credit_reservation_guard`)
		w.must(err)
		tag, err := tx.Exec(t.Context(), `UPDATE brant_stl.credit_reservation SET over_shipment_allowance_minor = 1600 WHERE order_id = $1`, o.ObjectID)
		w.must(err)
		if tag.RowsAffected() != 1 {
			t.Fatalf("round %d: %d reservations of %s", round, tag.RowsAffected(), o.ObjectID)
		}
		_, err = tx.Exec(t.Context(), `ALTER TABLE brant_stl.credit_reservation ENABLE TRIGGER credit_reservation_guard`)
		w.must(err)
		w.must(tx.Commit(t.Context()))

		ids := [2]string{suffix + ".1", suffix + ".2"}
		for _, id := range ids {
			_, err := w.shipmentOf(id, "62")
			w.must(err)
			w.granted(id)
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx := w.merch
				if i == 1 {
					ctx = w.merch2
				}
				_, errs[i] = w.confirm(ctx, id, 1)
			}()
		}
		wg.Wait()
		won, refused := 0, 0
		for _, err := range errs {
			switch {
			case code(err) == "OK":
				won++
			case code(err) == fulapi.CodeCommercialReleaseBlocked && strings.Contains(reason(err), "allows 1600 USD for an over shipment; the order ships 3200 over"):
				refused++
			default:
				t.Fatalf("round %d: %s: %s", round, code(err), reason(err))
			}
		}
		if won != 1 || refused != 1 {
			t.Fatalf("round %d: %d won, %d refused", round, won, refused)
		}
		if got, err := w.shipped("company.A", o.ObjectID); err != nil || len(got) != 1 || !strings.Contains(got[0], " 62 ") {
			t.Fatalf("round %d: shipped %q %v", round, got, err)
		}
	}
}

// confirmBySQL is the UPDATE a confirmation writes on shipment id, for the schema owner: it reaches
// brant_ful.guard_shipment() without FUL's own rules.
func confirmBySQL(id string) string {
	return `UPDATE brant_ful.shipment SET status = 'confirmed', row_version = row_version + 1, confirmed_by_kind = 'human', confirmed_by_id = 'x',
		confirm_epoch = 1, confirmed_at = now(), confirm_evidence_ids = '{}', guard_entries = '[]',
		guard_entries_sha256 = encode(sha256(convert_to('[]', 'UTF8')), 'hex'), unchecked_guards = '{}' WHERE shipment_id = '` + id + `'`
}

// The per-line cap where the order cap does not bind (design 5.3, ADR-BR-EXT-007): total +10 % and
// per line +5 % on the 120 PCS line give an order cap of 132 and a line cap of 126, so 127 is over
// the line and within the order. shipment.prepare refuses it at the line; two shipments of 64 and 63
// are each prepared, the first confirms, and commercial_release.evaluate then blocks the second with
// DELIVERY_TOLERANCE_EXCEEDED at its line, as shipment.confirm does. The database holds the same
// caps on its own: brant_ful.guard_shipment_line_quantity() refuses a line of 127 and
// brant_ful.guard_shipment() refuses the confirmation that takes the line to 127, each written as
// the schema owner past FUL's rules; on total +3 % and per line +10 % it is the order cap (123) that
// refuses 124 while the line cap (132) does not.
func TestApparelLineCapBindsWhereTheOrderCapDoesNot(t *testing.T) {
	w := newToleranceWorld(t, nil)
	o := w.apparelOrder("line", &trdapi.DeliveryTolerance{OverPct: "0.1", PerLineOverPct: "0.05"})
	_, err := w.shipmentOf("line.over", "120", "7")
	if code(err) != fulapi.CodeDeliveryToleranceExceeded || path(err) != "/args/lines/1/quantity" || !strings.Contains(reason(err), "may ship 126") {
		t.Fatalf("127 of a line capped at 126: %s at %s: %s", code(err), path(err), reason(err))
	}
	_, err = w.shipmentOf("line.a", "64")
	w.must(err)
	_, err = w.shipmentOf("line.b", "63")
	w.must(err)
	w.granted("line.a")
	_, err = w.confirm(w.merch, "line.a", 1)
	w.must(err)

	// The release of the second shipment is judged on the same rule as its confirmation.
	r, err := w.evaluateRelease(w.ful, "line.b", fulapi.ScopeShipment)
	if err != nil || r.Status != fulapi.ReleaseBlocked || r.Code != fulapi.CodeDeliveryToleranceExceeded ||
		!strings.Contains(r.Reason, "Order line L1 orders 120 and may ship 126") {
		t.Fatalf("the release of 63 after 64: %+v %v", r, err)
	}
	// Its confirmation is refused too. On this order, paid before shipment, the first unmet guard in
	// FUL's order is STL's credit for the seven pieces over, and the line cap follows it.
	_, err = w.confirm(w.merch, "line.b", 1)
	if code(err) != fulapi.CodeCommercialReleaseBlocked && code(err) != fulapi.CodeDeliveryToleranceExceeded {
		t.Fatalf("confirming 63 after 64: %s at %s", code(err), path(err))
	}
	if v := w.shipment("line.b"); v.Status != fulapi.StatusPrepared {
		t.Fatalf("the refused shipment is %s", v.Status)
	}

	// The same caps in SQL, past FUL's rules.
	err = w.world.asOwner("company.A", confirmBySQL("line.b"))
	if sqlCode(err) != "23000" || !strings.Contains(err.Error(), "ships more of order line L1 than the line orders (FUL-INV-001)") {
		t.Fatalf("guard_shipment() on the line cap: %v", err)
	}
	line := func(quantity string) string {
		return `INSERT INTO brant_ful.shipment_line SELECT (jsonb_populate_record(l, '{"line_id": "SX", "line_no": 9, "quantity": ` + quantity + `}'::jsonb)).*
			FROM brant_ful.shipment_line l WHERE l.shipment_id = 'line.b' AND l.line_id = 'S1'`
	}
	err = w.world.asOwner("company.A", line("127"))
	if sqlCode(err) != "23514" || !strings.Contains(err.Error(), "ships 127.000000 of an order line that orders 120.000000") {
		t.Fatalf("guard_shipment_line_quantity() on 127: %v", err)
	}
	if err = w.world.asOwner("company.A", line("126")); err != nil && strings.Contains(err.Error(), "an order line that orders") {
		t.Fatalf("guard_shipment_line_quantity() on 126: %v", err)
	}
	if got, err := w.shipped("company.A", o.ObjectID); err != nil || len(got) != 1 || !strings.Contains(got[0], " 64 ") {
		t.Fatalf("shipped %q %v", got, err)
	}

	// The other way round: the order cap binds, the line cap does not.
	w.apparelOrder("whole", &trdapi.DeliveryTolerance{OverPct: "0.03", PerLineOverPct: "0.1"})
	_, err = w.shipmentOf("whole.a", "62")
	w.must(err)
	_, err = w.shipmentOf("whole.b", "62")
	w.must(err)
	w.granted("whole.a")
	_, err = w.confirm(w.merch, "whole.a", 1)
	w.must(err)
	if r, err = w.evaluateRelease(w.ful, "whole.b", fulapi.ScopeShipment); err != nil || r.Status != fulapi.ReleaseBlocked ||
		r.Code != fulapi.CodeDeliveryToleranceExceeded || !strings.Contains(r.Reason, "The order orders 120 and may ship 123") {
		t.Fatalf("the release of 62 after 62: %+v %v", r, err)
	}
	err = w.world.asOwner("company.A", confirmBySQL("whole.b"))
	if sqlCode(err) != "23000" || !strings.Contains(err.Error(), "ships 124.000000 of an order that orders 120.000000") {
		t.Fatalf("guard_shipment() on the order cap: %v", err)
	}
}

// order.prepare_partial carries the delivery tolerance of the quote it converts (ADR-BR-EXT-007): a
// multi_order apparel quote of total ±3 % and per line ±5 % gives a partial order of 60 whose row,
// OrderGuard v1 and order facts state the same ratios.
func TestPartialOrderCarriesTheDeliveryTolerance(t *testing.T) {
	w := newToleranceWorld(t, nil)
	d := w.apparelData()
	d.ConversionMode, d.DeliveryTolerance = "multi_order", tolerance("0.03", "0.05")
	a := w.acceptedOn("tol.multi", d)
	o := w.partial(a, "order.tol.partial", "60")
	guard := w.orderGuard(trdapi.OrderBinding{OrderID: o.ObjectID, OrderRevision: o.OrderRevision, OrderHash: o.OrderHash})
	if r, ok := guard.Tolerance.Ratios(); !guard.Known || guard.DocumentProfile != "apparel" || !ok || r.Short.String() != "0.03" ||
		r.Over.String() != "0.03" || r.LineShort.String() != "0.05" || r.LineOver.String() != "0.05" {
		t.Fatalf("OrderGuard v1 on the partial order: %+v", guard)
	}
	if snap := w.snapshots(w.author, o.ObjectID)[o.ObjectID]; snap.DeliveryTolerance != *tolerance("0.03", "0.05") {
		t.Fatalf("the partial order's terms %+v", snap.DeliveryTolerance)
	}
	plain := w.apparelData()
	plain.ConversionMode = "multi_order"
	b := w.partial(w.acceptedOn("plain.multi", plain), "order.plain.partial", "60")
	if g := w.orderGuard(trdapi.OrderBinding{OrderID: b.ObjectID, OrderRevision: b.OrderRevision, OrderHash: b.OrderHash}); !g.Known ||
		!g.Tolerance.IsZero() {
		t.Fatalf("a partial order of a quote without a tolerance: %+v", g)
	}
}

// The allowance follows the order's revisions (ADR-BR-EXT-007, S5 D-9): on 30 % + 70 % terms and a
// per-line over ratio of 5 %, revision 1 of 960.00 states an allowance of 48.00; an approved
// amendment to 100 PCS proposes a revision of 800.00 whose credit portion is 560.00 and whose
// allowance is 40.00, before it is applied, so that STL can reserve or carry it for that revision.
func TestProposedRevisionStatesItsOverShipmentAllowance(t *testing.T) {
	w := newToleranceWorld(t, creditPlan)
	o := w.apparelOrder("prop", tolerance("0.03", "0.05"))
	if snap := w.snapshots(w.author, o.ObjectID)[o.ObjectID]; snap.OverShipmentAllowanceMinor != "4800" || len(snap.Proposed) != 0 {
		t.Fatalf("revision 1: allowance %q, proposed %+v", snap.OverShipmentAllowanceMinor, snap.Proposed)
	}
	w.approvedAmendment(o.ObjectID, "amend.prop", o.OrderRevision, o.OrderHash, "100")
	p := w.proposed(o.ObjectID, "amend.prop")
	if p.Binding.OrderRevision != 2 || p.PayableMinor != "80000" || p.CreditPortionMinor != "56000" || p.OverShipmentAllowanceMinor != "4000" {
		t.Fatalf("the proposed revision: payable %s portion %s allowance %q", p.PayableMinor, p.CreditPortionMinor, p.OverShipmentAllowanceMinor)
	}

	// Over HTTP: the snapshot, the revision an amendment proposes included, is what its response structure says. A page
	// that reserves credit for an amendment reads the binding from it (owner 2026-12-22).
	const route = "/api/brant/v1/trd/orders/{id}/snapshot"
	probe := documentProbe(t, w.platform, w.tenant, "editor")
	readsAnswerBut(t, probe, map[string][]string{route: {strings.Replace(route, "{id}", o.ObjectID, 1)}}, map[string][]string{route: {
		"origin", "old_number", // of an opening order only
		"lines[].supplied_minor", // of an order made from the company's own materials: the cut_make_trim chain checks it
		"code", "ended", "document_refs*", "charges*", "notify_party*", "addresses[].country", "analysis_fx.rate", "analysis_fx.fx_rate_ref*",
		"delivery.anchor_ref*", "delivery.calendar_ref*", "delivery.day_basis", "stages[].calendar_ref*", "stages[].day_basis", "stages[].instrument", "stages[].release_control",
		"proposed[].code", "proposed[].stages[].calendar_ref*", "proposed[].stages[].day_basis", "proposed[].stages[].instrument",
		"proposed[].stages[].release_control"}})
}

// overShipmentGuard runs STL's OverShipmentCreditGuard v1 for excessMinor of order revision b, as FUL
// does inside its transaction.
func overShipmentGuard(cw *creditWorld, scope kernel.Scope, b stl.OrderBinding, excessMinor string) stlapi.OverShipmentVerdict {
	cw.t.Helper()
	q := stlapi.OverShipmentQuery{OrderID: b.OrderID, OrderRevision: b.OrderRevision, ExcessMinor: excessMinor, At: time.Now()}
	var v stlapi.OverShipmentVerdict
	err := newDownstream(cw.world).in(scope, func(ctx context.Context, exec bentopg.Executor) error {
		var err error
		v, err = stlapi.ScanOverShipmentCredit(q, exec.QueryRow(ctx, stlapi.OverShipmentCreditSQL, stlapi.OverShipmentCreditArgs(q)...).Scan)
		return err
	})
	cw.must(err)
	return v
}

// The allowance through the credit carry-over on an amendment (ADR-BR-EXT-007 with S5R-D08), on
// STL's consumer of OrderAmended: revision 1 reserves 9,200.00 on credit with an allowance of 460.00
// (9,660.00 held). The order is amended to 8,280.00 with an allowance of 414.00 and asks no more
// credit, so the system carries the reservation over at 8,694.00, of which 414.00 are the allowance,
// and OverShipmentCreditGuard v1 covers exactly that much on revision 2. A further revision that
// states a larger allowance than the carried reservation holds beyond its portion is carried at
// what was held, no more: a carry-over reserves nothing new.
func TestCreditCarryOverKeepsTheOverShipmentAllowance(t *testing.T) {
	cw := newCreditWorld(t)
	cw.limit()
	cr := newCreditRelay(cw)
	o := cw.onCredit("order.tol", "920000")
	o.OverShipmentAllowanceMinor = "46000"
	cw.orders.put(o)
	_, err := cw.reserve(cw.sales, "res.order.tol.r1", o)
	cw.must(err)
	if r1 := cw.reservation("res.order.tol.r1"); r1.PortionMinor != "966000" || r1.OverShipmentAllowanceMinor != "46000" || r1.ExposureMinor != "966000" {
		t.Fatalf("revision 1's reservation: %+v", r1)
	}
	cw.orders.setStatus("order.tol", stl.OrderActive)
	o.Status = stl.OrderActive
	a, _ := activation(cr.scope, o, 5)
	cr.relay(a)

	o2 := cw.onCreditAt("order.tol", 2, "828000")
	o2.OverShipmentAllowanceMinor = "41400"
	cw.orders.put(o2)
	cr.relay(amendment(cr.scope, o2, 6, ""))
	held := cw.held("order.tol")
	if len(held) != 1 || len(held[2]) != 1 {
		t.Fatalf("held after revision 2: %+v", held)
	}
	c2 := held[2][0]
	if c2.Basis != stlapi.BasisCarriedOver || c2.CarriedFrom != "res.order.tol.r1" || c2.PortionMinor != "869400" ||
		c2.OverShipmentAllowanceMinor != "41400" || c2.ExposureMinor != "869400" || cw.exposureNow() != "869400" {
		t.Fatalf("revision 2's carried-over reservation: %+v, exposure %s", c2, cw.exposureNow())
	}
	if v := overShipmentGuard(cw, cr.scope, o2.Binding, "41400"); !v.Satisfied() || v.ReservationID != c2.ReservationID || v.AllowanceMinor != "41400" {
		t.Fatalf("the guard on revision 2 for the whole allowance: %+v", v)
	}
	if v := overShipmentGuard(cw, cr.scope, o2.Binding, "41401"); v.Satisfied() || v.Status != stlapi.CreditInsufficient ||
		v.Code != stlapi.CodeCreditReservationRequired {
		t.Fatalf("the guard on revision 2 for one minor unit more: %+v", v)
	}
	if v := overShipmentGuard(cw, cr.scope, o.Binding, "1"); v.Satisfied() || v.Status != stlapi.CreditMissing {
		t.Fatalf("the guard on the superseded revision 1: %+v", v)
	}

	o3 := cw.onCreditAt("order.tol", 3, "828000")
	o3.OverShipmentAllowanceMinor = "200000"
	cw.orders.put(o3)
	cr.relay(amendment(cr.scope, o3, 7, ""))
	c3 := cw.held("order.tol")[3]
	if len(c3) != 1 || c3[0].PortionMinor != "869400" || c3[0].OverShipmentAllowanceMinor != "41400" || c3[0].CarriedFrom != c2.ReservationID {
		t.Fatalf("revision 3 carries no more than was held: %+v", c3)
	}
}

// OrderProfile v1 (design 5.1 and 5.4): the document profile of an order is the order's, whoever
// asks. brant_trd.order_profile_v1 answers it in the caller's company without a data scope — what
// PUR states on InspectionSubject v1, so that an inspector to whom TRD shows no order still learns
// that the goods are apparel, and a generic order stays generic for every inspector — and knows no
// order of another company.
func TestOrderProfileIsTheOrdersWhoeverAsks(t *testing.T) {
	w := newToleranceWorld(t, nil)
	generic := w.order
	apparel := w.apparelOrder("profile", nil)
	read := func(company, id string) (string, bool) {
		t.Helper()
		var profile string
		var known bool
		err := newDownstream(w.world).in(w.scope(company), func(ctx context.Context, exec bentopg.Executor) error {
			var err error
			profile, known, err = trdapi.ScanOrderProfile(exec.QueryRow(ctx, trdapi.OrderProfileSQL, trdapi.OrderProfileArgs(id)...).Scan)
			return err
		})
		w.must(err)
		return profile, known
	}
	if p, known := read("company.A", apparel.ObjectID); !known || p != "apparel" {
		t.Fatalf("the apparel order: %q %v", p, known)
	}
	if p, known := read("company.A", generic.ObjectID); !known || p != "generic" {
		t.Fatalf("the generic order: %q %v", p, known)
	}
	if p, known := read("company.A", "order.none"); known || p != "" {
		t.Fatalf("an order TRD does not have: %q %v", p, known)
	}
	if p, known := read("company.B", apparel.ObjectID); known || p != "" {
		t.Fatalf("another company's order: %q %v", p, known)
	}
}
