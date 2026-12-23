//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ICO-INV-003, ICO-INV-005: the lists say what waits for the company that reads them, and find it: the agreements whose
// latest version lacks its signature, also while an earlier version is in force; the internal orders it has to answer, the
// seller a version and the buyer the seller's request to cancel; and those it has bound no document to. Migration
// ico/000002, on the rows as the binary before it wrote them, says the same of every one of them.
func TestWhatWaitsForACompanyIsInItsLists(t *testing.T) {
	x := newIcoTrade(t)
	hk, cn := x.hk, x.cn
	ico := hk.c.ICO
	external := &s5scDeal{id: "hk", consignee: "cons.de", freight: "10.00", lines: []s5scLine{{"L1", "ST01.red.S", "90", "8.05", "5.01"}}}
	hk.sells(external)
	sale := &s5scDeal{id: "cn1", consignee: "cons.de", freight: "10.00", lines: []s5scLine{{"M1", "ST01.red.S", "10", "5.01", "3.00"}}}
	cn.sells(sale)
	x.carry()

	// The agreements, by what became of them.
	terms := func(sku string) func(*icoapi.ProposeAgreement) {
		return func(c *icoapi.ProposeAgreement) {
			c.Number, c.SkuIDs = "ICA-"+sku, []string{sku}
			c.Price = icoapi.PriceRule{Rule: icoapi.RuleStated, Digits: 2, Items: []icoapi.PriceItem{{SkuID: sku, UnitID: "PCS", Amount: "5.01"}}}
		}
	}
	agreements := map[string]string{"renewed": x.agreed(terms("ST01.red.S")), "ended": x.agreed(terms("sku.ended"))}
	for _, name := range []string{"proposed", "signed by cn", "declined", "signed by one person twice"} {
		agreements[name] = cn.propose(terms("sku." + strings.ReplaceAll(name, " ", "."))).ObjectID
	}
	x.carry()
	cn.sign(agreements["signed by cn"])
	hk.must2(ico.DeclineAgreement(hk.approver, icoapi.DeclineAgreement{IdempotencyKey: hk.key(), AgreementID: agreements["declined"], Version: 1, Reason: "价格未经复核",
		ExpectedVersion: hk.agreement(agreements["declined"]).RowVersion}))
	hk.must2(ico.EndAgreement(hk.approver, icoapi.EndAgreement{IdempotencyKey: hk.key(), AgreementID: agreements["ended"], Reason: "调整交易结构",
		EndsAt: kernel.FormatTimestamp(time.Now().Add(24 * time.Hour)), ExpectedVersion: hk.agreement(agreements["ended"]).RowVersion}))
	for _, c := range x.companies() { // before either company knows that the other signed
		both := c.provision(bootstrap.Grant{Scope: c.scope(c.home), Actor: actorRef("human", "director"), DataScope: "company",
			Permissions: append([]string{icoapi.CommandSignAgreement}, icoReads...)})
		c.must2(ico.SignAgreement(both, c.signCmd(agreements["signed by one person twice"])))
	}
	x.carry()

	// The internal orders for 10 of L1 each, by what became of them.
	place := func(id string) icoapi.PlaceOrder {
		cmd := icoapi.PlaceOrder{IdempotencyKey: hk.key(), InternalOrderID: id, AgreementID: agreements["renewed"], OrderID: external.order(),
			Lines: []icoapi.PlacedLine{{OrderLineID: "L1", Quantity: "10"}}}
		if id != "" {
			cmd.ExpectedVersion = hk.order(id).RowVersion
		}
		return cmd
	}
	accept := func(id string) {
		t.Helper()
		v := cn.order(id)
		cn.must2(ico.AcceptOrder(cn.reviewer, icoapi.AcceptOrder{IdempotencyKey: cn.key(), InternalOrderID: id, Version: v.WaitingVersion, ExpectedVersion: v.RowVersion}))
		x.carry()
	}
	cancel := func(c *icoCompany, id string) {
		t.Helper()
		c.must2(ico.CancelOrder(c.reviewer, icoapi.CancelOrder{IdempotencyKey: c.key(), InternalOrderID: id, Reason: "客户取消", ExpectedVersion: c.order(id).RowVersion}))
		x.carry()
	}
	orders := map[string]string{}
	for _, name := range []string{"placed", "declined", "accepted", "bound by cn", "changed", "asked to cancel", "changed after the request", "cancelled"} {
		r, err := ico.PlaceOrder(hk.purchaser, place(""))
		hk.must(err)
		x.carry()
		orders[name] = r.ObjectID
		if name != "placed" && name != "declined" {
			accept(r.ObjectID)
		}
	}
	cn.must2(ico.DeclineOrder(cn.reviewer, icoapi.DeclineOrder{IdempotencyKey: cn.key(), InternalOrderID: orders["declined"], Version: 1, Reason: "产能不足",
		ExpectedVersion: cn.order(orders["declined"]).RowVersion}))
	cn.must2(ico.BindOrder(cn.merchandiser, icoapi.BindOrder{IdempotencyKey: cn.key(), InternalOrderID: orders["bound by cn"], OrderID: sale.order(),
		Lines: []icoapi.BoundLine{{LineID: "L1", OrderLineID: "M1"}}, ExpectedVersion: cn.order(orders["bound by cn"]).RowVersion}))
	for _, name := range []string{"asked to cancel", "changed after the request", "cancelled"} {
		cancel(cn, orders[name])
	}
	cancel(hk, orders["cancelled"])
	for _, name := range []string{"changed", "changed after the request"} {
		hk.must2(ico.PlaceOrder(hk.purchaser, place(orders[name])))
		x.carry()
	}
	accept(orders["changed after the request"])
	// The agreement they were placed under gets a next version last: orders are placed under one in force.
	cn.must2(ico.ProposeAgreement(cn.costing, cn.terms(func(c *icoapi.ProposeAgreement) {
		terms("ST01.red.S")(c)
		c.AgreementID, c.ExpectedVersion = agreements["renewed"], cn.agreement(agreements["renewed"]).RowVersion
	})))
	x.carry()

	// What each company's lists say of them, and what they find.
	named := func(of map[string]string, id string) string {
		for name, one := range of {
			if one == id {
				return name
			}
		}
		t.Fatalf("a list has %s, which the test did not make", id)
		return ""
	}
	want := func(c *icoCompany, what string, got []string, want ...string) {
		t.Helper()
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s, %s: %q, want %q", c.home, what, got, want)
		}
	}
	agreementsOf := func(c *icoCompany, q icoapi.AgreementListQuery, text func(icoapi.AgreementSummary) string) (out []string) {
		t.Helper()
		p, err := ico.ListAgreements(c.approver, q)
		c.must(err)
		for _, a := range p.Agreements {
			out = append(out, named(agreements, a.AgreementID)+text(a))
		}
		return out
	}
	ordersOf := func(c *icoCompany, q icoapi.InternalOrderListQuery, text func(icoapi.InternalOrderSummary) string) (out []string) {
		t.Helper()
		p, err := ico.ListOrders(c.purchaser, q)
		c.must(err)
		for _, o := range p.InternalOrders {
			out = append(out, named(orders, o.InternalOrderID)+text(o))
		}
		return out
	}
	name, nameOf := func(icoapi.AgreementSummary) string { return "" }, func(icoapi.InternalOrderSummary) string { return "" }
	waiting := func(a icoapi.AgreementSummary) string {
		return fmt.Sprintf(": %s %d %t", a.State, a.WaitingVersion, a.ToSign)
	}
	asked := func(o icoapi.InternalOrderSummary) string {
		return fmt.Sprintf(": %s %d %t", o.State, o.WaitingVersion, o.CancelRequested)
	}
	for _, c := range x.companies() {
		want(c, "agreements", agreementsOf(c, icoapi.AgreementListQuery{}, waiting), "renewed: signed 2 true", "ended: ended 0 false", "proposed: proposed 1 true",
			fmt.Sprintf("signed by cn: proposed 1 %t", c == hk), "declined: declined 0 false", "signed by one person twice: proposed 1 true")
		toSign := []string{"renewed", "proposed", "signed by one person twice"}
		if c == hk {
			toSign = append(toSign, "signed by cn")
		}
		want(c, "agreements to sign", agreementsOf(c, icoapi.AgreementListQuery{ToSign: true}, name), toSign...)
		for _, a := range []string{"renewed", "signed by cn", "declined"} { // each object's own read says the same
			v := c.agreement(agreements[a])
			want(c, a, []string{waiting(icoapi.AgreementSummary{State: v.State, WaitingVersion: v.WaitingVersion, ToSign: v.ToSign})},
				map[string]string{"renewed": ": signed 2 true", "signed by cn": fmt.Sprintf(": proposed 1 %t", c == hk), "declined": ": declined 0 false"}[a])
		}

		want(c, "internal orders", ordersOf(c, icoapi.InternalOrderListQuery{AgreementID: agreements["renewed"]}, asked), "placed: placed 1 false", "declined: declined 0 false",
			"accepted: accepted 0 false", "bound by cn: accepted 0 false", "changed: accepted 2 false", "asked to cancel: accepted 0 true",
			"changed after the request: accepted 0 false", "cancelled: cancelled 0 false")
		want(c, "internal orders of another agreement", ordersOf(c, icoapi.InternalOrderListQuery{AgreementID: agreements["ended"]}, nameOf))
	}
	want(cn, "to answer", ordersOf(cn, icoapi.InternalOrderListQuery{ToAnswer: true}, nameOf), "placed", "changed")
	want(hk, "to answer", ordersOf(hk, icoapi.InternalOrderListQuery{ToAnswer: true}, nameOf), "asked to cancel")
	want(cn, "to bind", ordersOf(cn, icoapi.InternalOrderListQuery{ToBind: true}, nameOf), "accepted", "changed after the request")
	want(hk, "to bind", ordersOf(hk, icoapi.InternalOrderListQuery{ToBind: true}, nameOf), "accepted", "bound by cn", "changed after the request")

	// The migration says of the rows from before it what the commands say now.
	old := newOldSchema(t, "ico", "000002_ico_what_waits.sql")
	for _, c := range x.companies() {
		old.copyOf(c.scope(c.home))
	}
	hk.must(old.migrate())
	columns := map[string]string{"agreement": "agreement_id || ' ' || row_version || ' ' || waiting_version || ' ' || to_sign",
		"internal_order": "internal_order_id || ' ' || row_version || ' ' || waiting_version || ' ' || cancel_requested"}
	for _, c := range x.companies() {
		for _, table := range slices.Sorted(maps.Keys(columns)) {
			rows := func(schema string) (out []string) {
				t.Helper()
				hk.must(pgx.BeginFunc(context.Background(), old.migrator, func(tx pgx.Tx) error {
					if _, err := tx.Exec(context.Background(), `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', $2, true)`, c.tenant, c.home); err != nil {
						return err
					}
					r, err := tx.Query(context.Background(), "SELECT "+columns[table]+" FROM "+schema+"."+table)
					if err != nil {
						return err
					}
					out, err = pgx.CollectRows(r, pgx.RowTo[string])
					return err
				}))
				slices.Sort(out)
				return out
			}
			before, now := rows(old.schema), rows(old.real)
			if n := map[string]int{"agreement": len(agreements), "internal_order": len(orders)}[table]; len(now) != n || !slices.Equal(before, now) {
				t.Errorf("%s, %s: the migration says\n%q, the commands\n%q", c.home, table, before, now)
			}
		}
	}
}
