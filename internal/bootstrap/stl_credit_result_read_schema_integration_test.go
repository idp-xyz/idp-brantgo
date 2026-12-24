//go:build integration

package bootstrap_test

import (
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// rdListsAnswerBut reads each list route of lists with each of its queries, and the page after the first one
// ?limit=1 gives, every answer satisfying the route's schema; it fails unless the members the schema names that no
// entry held are exactly unreached[route], each named with why the fixture does not reach it.
func rdListsAnswerBut(t *testing.T, p *schemaProbe, lists map[string][]string, unreached map[string][]string) {
	t.Helper()
	for route, queries := range lists {
		for _, query := range queries {
			out := p.get(route, route+query)
			if query == "?limit=1" {
				next, _ := out["next"].(string)
				if next == "" {
					t.Errorf("GET %s%s has no next", route, query)
					continue
				}
				p.get(route, route+"?limit=1&after="+url.QueryEscape(next))
			}
		}
		want := append([]string{}, unreached[route]...)
		slices.Sort(want)
		if got := p.unmet(route); !slices.Equal(got, want) {
			t.Errorf("GET %s: no entry held %q; the fixture is known not to reach %q", route, got, want)
		}
	}
}

// The response schemas of the reads of the pages 客户信用 and 订单损益 (owner 2026-12-21, ui-reads-d) say what the
// handlers write: the workbench's types are generated from them. Over HTTP through the composed platform's API, every
// answer of the five list reads — whole, narrowed by every filter at once, empty, a page at a time with the cursor —
// and of the reads by ID (credit_decision.get, credit_limit_request.get and order_result.get, typed now; and the
// credit reads typed before) satisfies its schema: no member the schema does not name, none it requires absent, every
// value of the type it says. The members no answer held are exactly the ones named here with the reason. An object the
// caller does not see is answered exactly as one that does not exist, by the read by ID and by a list narrowed to it.
//
// The credit reads run on the credit list fixture; the order results on BRC-001's composed process with TRD's real
// order (the statement world): the result reviewed, closed, reopened and reviewed again; a reader TRD does not show
// the order lists nothing and reads it as a missing order.
func TestRdCreditAndResultReadsAnswerWhatTheirSchemasSay(t *testing.T) {
	const api = "/api/brant/v1"
	at := func(t time.Time) string { return url.QueryEscape(kernel.FormatTimestamp(t)) }

	t.Run("credit", func(t *testing.T) {
		w := newRdCreditFixture(t)
		p := documentProbe(t, w.platform, w.tenant, "rd.lead")
		half, err := w.stl.GetLimitRequest(w.lead, "req.half")
		w.must(err)
		res, err := w.stl.GetReservation(w.lead, "res.c")
		w.must(err)
		dec, err := w.stl.GetDecision(w.lead, w.decX)
		w.must(err)
		rdListsAnswerBut(t, p, map[string][]string{
			api + "/stl/customer_credits": {"", "?party_id=customer.1&limit_status=in_force&q=customer", "?request_pending=true&limit_status=none",
				"?q=nothing", "?limit=1"},
			api + "/stl/credit_limit_requests": {"", "?party_id=customer.2&status=requested&from=" + at(half.RequestedAt) + "&until=" +
				at(half.RequestedAt.Add(time.Second)) + "&q=half", "?status=published", "?q=nothing", "?limit=1"},
			api + "/stl/credit_reservations": {"", "?party_id=customer.1&order_id=order.c&status=released&from=" + at(res.ReservedAt) + "&until=" +
				at(res.ReservedAt.Add(time.Second)) + "&q=res", "?status=consumed", "?q=nothing", "?limit=1"},
			api + "/stl/credit_decisions": {"", "?party_id=customer.1&order_id=order.x&status=open&from=" + at(dec.OpenedAt) + "&until=" +
				at(dec.OpenedAt.Add(time.Second)) + "&q=" + url.QueryEscape(w.decX), "?status=rejected", "?q=nothing", "?limit=1"},
		}, map[string][]string{
			// Every reservation of the fixture is in the limit's currency, of an order without an over-shipment allowance,
			// and none was carried over to an amended order revision (S5R-D08).
			api + "/stl/credit_reservations": {"reservations[].fx_rate", "reservations[].fx_rate.id", "reservations[].fx_rate.kind",
				"reservations[].fx_rate.revision", "reservations[].over_shipment_allowance_minor", "reservations[].carried_from",
				"reservations[].insured_limit_id"},
			// No limit of the fixture rests on an insured buyer limit (S8-01), here and below:
			// TestAnInsuredOrderFromItsLimitToTheDeclarationOverHTTP reads one everywhere.
			api + "/stl/customer_credits":      {"customer_credits[].limit_in_force.insured_limit_id"},
			api + "/stl/credit_limit_requests": {"limit_requests[].sources[].insured_limit_id"},
		})
		paths := func(prefix string, ids ...string) []string {
			out := []string{}
			for _, id := range ids {
				out = append(out, api+prefix+id)
			}
			return out
		}
		scReadsAnswerBut(t, p, map[string][]string{
			api + "/stl/credit_decisions/{id}":      paths("/stl/credit_decisions/", w.decE, w.decX, w.decR),
			api + "/stl/credit_limit_requests/{id}": paths("/stl/credit_limit_requests/", "req.lead", "req.solo", "req.rej", "req.eve", "req.half", "req.solo2"),
			api + "/stl/credit_reservations/{id}":   paths("/stl/credit_reservations/", "res.a", "res.b", "res.c", "res.s", "res.e"),
			api + "/stl/customers/{id}/credit":      paths("/stl/customers/", "customer.1/credit", "customer.2/credit", "customer.solo/credit"),
		}, slices.Concat([]string{
			// As above: no cross-currency reservation, no allowance, nothing carried over; and no customer has an open
			// receivable in another currency, so no currency is left unconverted.
			"stl/credit_reservations/{id} carried_from", "stl/credit_reservations/{id} fx_rate",
			"stl/credit_reservations/{id} over_shipment_allowance_minor", "stl/customers/{id}/credit unconverted_currencies",
			"stl/credit_limit_requests/{id} sources[].insured_limit_id", "stl/credit_reservations/{id} insured_limit_id",
			"stl/customers/{id}/credit limit_in_force.insured_limit_id", "stl/customers/{id}/credit insured_limit"},
			scUnder("stl/customers/{id}/credit insured_limit.", "currency", "ended_from", "insured_limit_id", "minor_units", "open_minor", "party_id",
				"policy_id", "policy_number", "policy_state", "remaining_minor", "row_version", "state", "terms", "updated_at"),
			scUnder("stl/customers/{id}/credit insured_limit.terms.", "approval_number", "approved_minor", "conditions", "max_term_days",
				"payment_modes", "valid_from", "valid_until")))
		// As the east team: the lead's request, decision and reservation are answered as missing ones, and the lists
		// narrowed to the lead's customer or order as lists narrowed to one that does not exist.
		ann := documentProbe(t, w.platform, w.tenant, "rd.ann")
		unseenAsMissing(t, ann.client, [][2]string{
			{api + "/stl/credit_limit_requests/req.lead", api + "/stl/credit_limit_requests/req.none"},
			{api + "/stl/credit_decisions/" + w.decX, api + "/stl/credit_decisions/dec.none"},
			{api + "/stl/credit_reservations/res.a", api + "/stl/credit_reservations/res.none"},
			{api + "/stl/credit_reservations?order_id=order.a", api + "/stl/credit_reservations?order_id=order.none"},
			{api + "/stl/credit_decisions?order_id=order.x", api + "/stl/credit_decisions?order_id=order.none"},
			{api + "/stl/credit_limit_requests?party_id=customer.1", api + "/stl/credit_limit_requests?party_id=customer.none"},
			{api + "/stl/credit_limit_requests?q=lead", api + "/stl/credit_limit_requests?q=none"},
		})
		// The pending request is the caller's sight: the lead's team sees none on customer.2, the east team one.
		for actor, want := range map[string]bool{"rd.mate": false, "rd.ann": true} {
			status, out := documentProbe(t, w.platform, w.tenant, actor).client.do("GET", api+"/stl/customer_credits?party_id=customer.2", nil)
			if pending, _ := scEntry(out, "customer_credits", 0)["limit_request_pending"].(bool); status != http.StatusOK || pending != want {
				t.Errorf("%s reads customer.2's credit %d %v", actor, status, out)
			}
		}
	})

	t.Run("order results", func(t *testing.T) {
		w := newStatementWorld(t)
		order := w.order.ObjectID
		w.statementSettled()
		result := func(r stlapi.OrderResultReceipt, err error) {
			t.Helper()
			w.must(err)
		}
		result(w.c.STL.ReviewOrderResult(w.treasury, stlapi.ReviewOrderResult{IdempotencyKey: w.key(), OrderID: order, ExpectedVersion: 0,
			Note: "出运、结算、收付款已完成，复核"}))
		_, err := w.c.TRD.CloseOrder(w.merch, trdapi.CloseOrder{IdempotencyKey: w.key(), OrderID: order, ExpectedVersion: w.orderVersion(order)})
		w.must(err)
		result(w.c.STL.CloseOrderResult(w.treasury, stlapi.CloseOrderResult{IdempotencyKey: w.key(), OrderID: order, ExpectedVersion: 1,
			Reason: "BRC-001 成本结算完成"}))
		result(w.c.STL.ReopenOrderResult(w.treasury, stlapi.ReopenOrderResult{IdempotencyKey: w.key(), OrderID: order, ExpectedVersion: 2,
			Reason: "迟到的费用账单（合成）", EvidenceIDs: []string{"evidence"}}))
		result(w.c.STL.ReviewOrderResult(w.treasury, stlapi.ReviewOrderResult{IdempotencyKey: w.key(), OrderID: order, ExpectedVersion: 3,
			Note: "重新打开后复核"}))
		v, err := w.c.STL.GetOrderResult(w.treasury, order)
		w.must(err)
		if v.Status != stlapi.ResultReviewed || v.Version != 4 || len(v.Snapshots) != 1 || !v.Snapshots[0].Reopened || len(v.Reviews) != 2 {
			t.Fatalf("the result %s version %d, %d snapshots, %d reviews", v.Status, v.Version, len(v.Snapshots), len(v.Reviews))
		}
		closed := v.Snapshots[0].ClosedAt

		p := documentProbe(t, w.platform, w.tenant, "treasury.1")
		route := api + "/stl/order_results"
		for _, query := range []string{"", "?order_id=" + order + "&status=reviewed&from=" + at(closed) + "&until=" + at(closed.Add(time.Second)) +
			"&q=" + url.QueryEscape(order[1:]), "?status=settled", "?q=nothing", "?limit=1", "?figures=true"} {
			out := p.get(route, route+query)
			if query == "" {
				e := scEntry(out, "order_results", 0)
				closing, _ := e["last_closing"].(map[string]any)
				review, _ := e["last_review"].(map[string]any)
				if len(scList(out, "order_results")) != 1 || e["order_id"] != order || e["status"] != "reviewed" || e["version"] != float64(4) ||
					closing["result_minor"] != "36000" || closing["net_sales_minor"] != "96000" || closing["purchase_cost_minor"] != "60000" ||
					closing["currency"] != "USD" || closing["margin"] != "37.50" || closing["reopened"] != true || review["seq"] != float64(2) {
					t.Errorf("the order result is listed %v", out)
				}
			}
		}
		// BRC-001's process has one order, so no page of it has a next (paging is checked in process,
		// TestRdOrderResultListFollowsTheReadByID, and at the transport, TestCreditAndResultListRoutes); its figures lack
		// nothing and are not refused.
		if got := p.unmet(route); !slices.Equal(got, []string{"next", "order_results[].figures.confirmed.gaps", "order_results[].figures.executing.gaps",
			"order_results[].figures.forecast.gaps", "order_results[].figures_refused"}) {
			t.Errorf("GET %s: no entry held %q", route, got)
		}
		scReadsAnswerBut(t, p, map[string][]string{api + "/stl/orders/{id}/result": {api + "/stl/orders/" + order + "/result"}}, rdResultUnreached)

		// A reader TRD does not show the order (a team of its own): the list holds nothing, and the read and the
		// narrowed list answer as for an order that does not exist; a reader of the company reads it.
		w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "rr.other"},
			Permissions: []string{stlapi.PermissionRead}, DataScope: authorization.DataScopeTeam, Team: "nobody"})
		other := documentProbe(t, w.platform, w.tenant, "rr.other")
		if status, out := other.client.do("GET", route, nil); status != http.StatusOK || len(out) != 1 {
			t.Errorf("a reader TRD does not show the order lists %d %v", status, out)
		}
		unseenAsMissing(t, other.client, [][2]string{
			{api + "/stl/orders/" + order + "/result", api + "/stl/orders/order.none/result"},
			{route + "?order_id=" + order, route + "?order_id=order.none"},
		})
	})
}

// rdResultUnreached are the members of order_result.get's schema BRC-001's result holds nowhere (in its live figures
// and in its snapshot's, one structure), each because the process has no such case: one currency (USD) end to end, so
// no cross-currency receipt with a business settlement FX difference (fx_difference.items); no charge at all, so none
// unpaid (net_cash.unpaid) and none recharged to the buyer (recharged); and the confirmed and executing figures, the FX
// difference and the net cash have every source they need, so no gap (an empty list is not written). Nor does the company
// supply any material (supplied_material): the apparel chain on cut_make_trim checks that part of the structure.
var rdResultUnreached = slices.Concat(
	scUnder("stl/orders/{id}/result live.", "confirmed.gaps", "executing.gaps", "fx_difference.gaps", "net_cash.gaps", "net_cash.unpaid", "recharged",
		"fx_difference.items"),
	scUnder("stl/orders/{id}/result live.fx_difference.items[].", "application_id", "basis", "conversion_ids", "difference_minor", "fund_record_id", "rate",
		"source_amount_minor", "source_currency", "stage_id", "statement_id", "target_amount_minor", "target_currency", "target_kind", "unrealized"),
	scUnder("stl/orders/{id}/result live.", "supplied_material"),
	scUnder("stl/orders/{id}/result live.supplied_material.", "confirmed_minor", "expected_minor", "outstanding_minor", "recorded_minor", "unpriced_lines"))
