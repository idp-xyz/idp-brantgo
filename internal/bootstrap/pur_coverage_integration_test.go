//go:build integration

package bootstrap_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pur"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// demand_allocation.coverage (owner 2026-12-22; the page 供需分配): how many of an order's lines the purchase drafts
// and commitments cover, at the order's revision now. The order decides — TRD's current lines and the caller's sight of
// them — not what PUR stored when it last allocated: an amended order is right at once, and an order PUR never
// allocated is answered. An order the caller does not read is not in the answer.
func TestOrderCoverageCountsAnOrdersLinesAtItsRevisionNow(t *testing.T) {
	r := newPurReview(t, nil)
	one := r.activeOrder("quote.1").ObjectID
	_, drafted := r.prepared("quote.2")
	east := r.provision(goodsGrant(r.world, "gf.east", "team", "east", goodsReaders))
	mate := r.provision(goodsGrant(r.world, "gf.mate", "team", "trade", goodsReaders))
	none := r.provision(goodsGrant(r.world, "gf.none", "company", "", []string{"trd.read"}))
	other := goodsGrant(r.world, "gf.outside", "company", "", goodsReaders)
	other.Scope = r.scope("company.B")
	outside := r.provision(other)

	// coverage is each answered order as "revision lines: allocated partly unallocated excess removed code".
	coverage := func(m *pur.Module, ctx context.Context, ids ...string) string {
		t.Helper()
		v, err := m.OrderCoverage(ctx, purapi.OrderCoverageQuery{OrderIDs: ids})
		if err != nil {
			return code(err)
		}
		if v.Orders == nil {
			t.Errorf("the coverage of %v is answered without its list", ids)
		}
		var out []string
		for _, o := range v.Orders {
			out = append(out, strings.TrimSpace(fmt.Sprintf("%s r%d of %d: %d %d %d %d %d %s", strings.TrimPrefix(o.OrderID, "order.quote."), o.OrderRevision, o.LineCount,
				o.AllocatedLines, o.PartlyLines, o.UnallocatedLines, o.ExcessLines, o.RemovedLines, o.Code)))
		}
		return strings.Join(out, ", ")
	}
	at := func(when, want string) {
		t.Helper()
		if got := coverage(r.c.PUR, r.author, one); got != want {
			t.Errorf("%s: %s, want %s", when, got, want)
		}
	}
	void := func(id string) {
		t.Helper()
		_, err := r.c.PUR.VoidDraft(r.author, purapi.VoidDraft{IdempotencyKey: r.key(), DraftID: id, ExpectedVersion: 1, Reason: "合成：草稿作废"})
		r.must(err)
	}

	at("never allocated", "1 r1 of 1: 0 0 1 0 0")
	r.draft("draft.a", one, "40", "60")
	at("40 of 120", "1 r1 of 1: 0 1 0 0 0")
	r.draft("draft.b", one, "80", "20")
	at("120 of 120", "1 r1 of 1: 1 0 0 0 0")
	r.amended(one, "amendment.more", "130")
	at("raised to 130", "1 r2 of 1: 0 1 0 0 0")
	r.amended(one, "amendment.less", "100")
	at("reduced to 100", "1 r3 of 1: 0 0 0 1 0")
	void("draft.a")
	at("80 of 100", "1 r3 of 1: 0 1 0 0 0")
	void("draft.b")
	at("all released", "1 r3 of 1: 0 0 1 0 0")

	// Several orders in one question, answered by their IDs' order; what the caller does not read is left out, and so
	// is what does not exist. A draft order takes no purchase work: its lines are counted, with TRD's reason.
	asked := []string{drafted.ObjectID, one, "order.none"}
	const both = "1 r3 of 1: 0 0 1 0 0, 2 r1 of 1: 0 0 1 0 0 ORDER_NOT_ACTIVE"
	for _, c := range []struct {
		who  string
		ctx  context.Context
		want string
	}{{"the author", r.author, both}, {"the author's team", mate, both}, {"another team", east, ""}, {"another company", outside, ""},
		{"a caller without pur.read", none, kernel.CodePermissionDenied}} {
		if got := coverage(r.c.PUR, c.ctx, asked...); got != c.want {
			t.Errorf("%s: %q, want %q", c.who, got, c.want)
		}
	}
	full := make([]string, purapi.MaxCoverageOrders)
	for i := range full {
		full[i] = fmt.Sprintf("order.none%d", i)
	}
	full[7] = one
	if got := coverage(r.c.PUR, r.author, full...); got != "1 r3 of 1: 0 0 1 0 0" {
		t.Errorf("as many orders as one question takes: %q", got)
	}

	// Every member of the answer over HTTP is what the contract says.
	const route = "/api/brant/v1/pur/order_coverage"
	probe := documentProbe(t, r.platform, r.tenant, "editor")
	readsAnswerBut(t, probe, map[string][]string{route: {route + "?order_id=" + one + "&order_id=" + drafted.ObjectID, route + "?order_id=order.none"}}, nil)

	_, err := r.endCancel(one)
	r.must(err)
	at("cancelled", "1 r3 of 1: 0 0 1 0 0 ORDER_NOT_ACTIVE")

	// TRD refusing the caller shows no order; a TRD that cannot be asked fails the read. A refused query and a caller
	// without the permission cost it no question, and every read is audited.
	count := 0
	port := &steeredOrders{Orders: pur.TRDOrders(r.c.TRD), asked: &count}
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	r.must(err)
	steered, err := pur.New(db, pur.Upstream{Orders: port, Supply: r.c.SUP, Snapshots: r.c.CST, Parties: r.c.PTY, Configs: r.c.POL, Numbers: r.c.POL,
		Skus: r.c.CAT, Sources: r.c.EVD})
	r.must(err)
	port.answer = kernel.Reject(kernel.CodePermissionDenied, "/", "synthetic: TRD refuses the caller")
	if got := coverage(steered, r.author, one); got != "" || count != 1 {
		t.Errorf("TRD refuses the caller: %q, asked %d times", got, count)
	}
	port.answer = errors.New("synthetic: TRD cannot be asked")
	if _, err := steered.OrderCoverage(r.author, purapi.OrderCoverageQuery{OrderIDs: []string{one}}); !errors.Is(err, port.answer) {
		t.Errorf("TRD cannot be asked: %v", err)
	}
	count = 0
	bad := [][]string{nil, {"o/1"}, {one, one}, append(slices.Clone(full), one+".x")}
	for _, ids := range bad {
		if got := coverage(steered, r.author, ids...); got != kernel.CodeSchemaInvalid {
			t.Errorf("the coverage of %d orders %v: %s", len(ids), ids, got)
		}
	}
	if got := coverage(steered, none, one); got != kernel.CodePermissionDenied || count != 0 {
		t.Errorf("without pur.read: %s; TRD was asked %d times by refused reads", got, count)
	}
	trail, err := r.c.PUR.Audit(r.author)
	r.must(err)
	denied := 0
	for _, e := range trail {
		if e.Command == purapi.CommandOrderCoverage && e.Code == kernel.CodePermissionDenied {
			denied++
		}
	}
	if refused, read := auditedList(trail, purapi.CommandOrderCoverage); refused != len(bad) || read == 0 || denied != 2 {
		t.Errorf("the audit trail holds %d refused (want %d), %d answered and %d denied (want 2)", refused, len(bad), read, denied)
	}
}
