//go:build integration

package bootstrap_test

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"testing"

	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// One audit for the whole company (GET /api/brant/v1/audit). Its pages, whatever their size, are together what the
// trails of the contexts hold, newest first, every entry once and with the name of its trail; the filters are those of
// the single trails, and outcome may be given more than once here and there. A trail whose permission the account lacks
// is named and left out, who may read none is refused, and another company reads only its own.
func TestCompanyAuditOverHTTP(t *testing.T) {
	w := newHTTPTaskWorld(t)
	for id, permissions := range map[string][]string{"trails.http": {"trd.audit", "inq.audit"}, "none.http": {"trd.read"}} {
		w.provision(grantOf(w.trdWorld, id, kernel.ActorHuman, "company", permissions...))
	}
	other := grantOf(w.trdWorld, "auditor.b", kernel.ActorHuman, "company", templatePermissions(t, "compliance")...)
	other.Scope = w.scope("company.B")
	w.provision(other)

	// An account's day: what it did in two contexts, one of it refused.
	w.get(w.clerk, "/api/brant/v1/inq/rfqs")
	w.get(w.clerk, "/api/brant/v1/trd/quotes")
	status, out := w.send(w.clerk, "trd", trdapi.Contract, trdapi.CommandSubmitReview, map[string]any{"quote_id": "quote.none", "expected_version": 1,
		"business_revision": 1, "review_request_id": "review.none", "target_command": trdapi.TargetActivate})
	refused(t, "a quote that does not exist", status, out, kernel.CodeNotFound)

	pages := func(c *client, path string, filters url.Values, limit int) (entries []map[string]any, first map[string]any) {
		t.Helper()
		for after := ""; ; {
			q := maps.Clone(filters)
			if q == nil {
				q = url.Values{}
			}
			q.Set("limit", strconv.Itoa(limit))
			if after != "" {
				q.Set("after", after)
			}
			out := w.get(c, path+"?"+q.Encode())
			if first == nil {
				first = out
			}
			page, _ := out["entries"].([]any)
			if len(page) > limit {
				t.Fatalf("%s: a page of %d entries, limit %d", path, len(page), limit)
			}
			for _, e := range page {
				entries = append(entries, e.(map[string]any))
			}
			if after, _ = out["next"].(string); after == "" {
				return entries, first
			}
		}
	}
	// union is what the trails say one by one, in the company read's order.
	union := func(c *client, trails []string, filters url.Values) (entries []map[string]any) {
		t.Helper()
		for _, bc := range trails {
			own, _ := pages(c, "/api/brant/v1/"+bc+"/audit", filters, 200)
			for _, e := range own {
				e["bc"] = bc
				entries = append(entries, e)
			}
		}
		slices.SortFunc(entries, func(a, b map[string]any) int {
			return cmp.Or(cmp.Compare(b["recorded_at"].(string), a["recorded_at"].(string)), cmp.Compare(a["bc"].(string), b["bc"].(string)),
				cmp.Compare(b["seq"].(float64), a["seq"].(float64)))
		})
		return entries
	}
	names := func(out map[string]any, member string) (names []string) {
		for _, n := range out[member].([]any) {
			names = append(names, n.(string))
		}
		return names
	}

	const company = "/api/brant/v1/audit"
	whole, first := pages(w.auditor, company, nil, 200)
	trails := names(first, "read")
	for _, bc := range []string{"ai", "auth", "cat", "crm", "evd", "inq", "pol", "trd", "tsk"} {
		if !slices.Contains(trails, bc) {
			t.Errorf("the auditor's page is not put together from %s: %v", bc, trails)
		}
	}
	// The permission of the plugins' trail is the administrator's alone.
	if not := names(first, "not_permitted"); !slices.Equal(not, []string{"ext"}) || slices.Contains(trails, "ext") {
		t.Errorf("read %v, not permitted %v", trails, not)
	}
	if want := union(w.auditor, trails, nil); len(whole) < 60 || !reflect.DeepEqual(whole, want) {
		t.Errorf("the company's trail has %d entries, its trails %d", len(whole), len(want))
	}
	held := map[string]bool{}
	for _, e := range whole {
		held[e["bc"].(string)] = true
	}
	if len(held) < 5 {
		t.Fatalf("the fixture wrote into %v only", slices.Collect(maps.Keys(held)))
	}

	middle := whole[len(whole)/2]["recorded_at"].(string)
	for name, filters := range map[string]url.Values{
		"an account":            {"actor_id": {"clerk.http"}},
		"what was refused":      {"outcome": {"rejected"}},
		"two outcomes":          {"outcome": {"rejected", "read"}},
		"a command":             {"command": {trdapi.CommandSubmitReview}},
		"until":                 {"until": {middle}},
		"an account's refusals": {"actor_id": {"clerk.http"}, "outcome": {"rejected"}, "from": {middle}},
	} {
		want := union(w.auditor, trails, filters)
		if len(want) == 0 || len(want) == len(whole) {
			t.Errorf("%s: not proven, %d of %d entries", name, len(want), len(whole))
		}
		for _, limit := range []int{1, 7, 200} {
			if limit == 1 && len(want) > 40 {
				continue
			}
			if got, _ := pages(w.auditor, company, filters, limit); !reflect.DeepEqual(got, want) {
				t.Errorf("%s, pages of %d: %d entries, want %d", name, limit, len(got), len(want))
			}
		}
	}
	today, _ := pages(w.auditor, company, url.Values{"actor_id": {"clerk.http"}}, 200)
	var did []string
	for _, e := range today {
		did = append(did, e["bc"].(string)+" "+e["command"].(string)+" "+e["outcome"].(string))
	}
	if want := []string{"trd " + trdapi.CommandSubmitReview + " rejected", "trd quote.list read", "inq rfq.list read"}; !slices.Equal(did, want) {
		t.Errorf("what the account did: %v, want %v", did, want)
	}

	two := w.as("company.A", "trails.http", "human")
	entries, page := pages(two, company, nil, 13)
	if read := names(page, "read"); !slices.Equal(read, []string{"inq", "trd"}) || !slices.Contains(names(page, "not_permitted"), "auth") ||
		len(read)+len(names(page, "not_permitted")) != len(trails)+1 {
		t.Errorf("with two permissions: read %v, not permitted %v", read, names(page, "not_permitted"))
	}
	if want := union(two, []string{"inq", "trd"}, nil); !reflect.DeepEqual(entries, want) {
		t.Errorf("with two permissions: %d entries, want %d", len(entries), len(want))
	}

	if status, out := w.as("company.A", "none.http", "human").do("GET", company, nil); status != http.StatusForbidden || out["code"] != kernel.CodePermissionDenied {
		t.Errorf("without any trail's permission: %d %v", status, out)
	}
	for _, bad := range []string{"outcome=refused", "outcome=read&outcome=read", "actor_id=a&actor_id=b", "after=x", "from=2026-12-22", "bc=trd"} {
		if status, out := w.auditor.do("GET", company+"?"+bad, nil); status != http.StatusUnprocessableEntity || out["code"] != kernel.CodeSchemaInvalid {
			t.Errorf("?%s: %d %v", bad, status, out)
		}
	}
	if got, page := pages(w.as("company.B", "auditor.b", "human"), company, nil, 50); len(got) != 0 || !slices.Equal(names(page, "read"), trails) {
		t.Errorf("another company reads %d entries of %v", len(got), names(page, "read"))
	}
}

// The audit entry of a refused command names the object the entry of its success names, if the request states it, and
// none otherwise: not the shipment, the order or the export lot the command was asked on. What a costing evaluation, a
// snapshot and a number are made from is named all the same: they exist only once the command succeeded.
func TestARefusalNamesTheObjectOfTheSuccess(t *testing.T) {
	w := newWorld(t)
	ctx, auditor := w.actor("nobody.1", "evd.read"), w.assign("auditor.1", "compliance")
	key := w.key()
	receipt := func(_ any, err error) error { return err }
	for _, c := range []struct {
		command, object string
		trail           func(context.Context, kernel.AuditQuery) (kernel.AuditPage, error)
		err             error
	}{
		{cnxapi.CommandCheckBundle, "", w.c.CNX.AuditPage, receipt(w.c.CNX.CheckBundle(ctx, cnxapi.CheckBundle{IdempotencyKey: key, ExportLotID: "lot.1"}))},
		{cnxapi.CommandAllocateTaxEvidence, "", w.c.CNX.AuditPage,
			receipt(w.c.CNX.AllocateTaxEvidence(ctx, cnxapi.AllocateTaxEvidence{IdempotencyKey: key, ExportLotID: "lot.1"}))},
		{cnxapi.CommandEvaluate, "", w.c.CNX.AuditPage, receipt(w.c.CNX.Evaluate(ctx, cnxapi.Evaluate{IdempotencyKey: key, OrderID: "order.1"}))},
		{fulapi.CommandEvaluateRelease, "", w.c.FUL.AuditPage,
			receipt(w.c.FUL.EvaluateRelease(ctx, fulapi.EvaluateRelease{IdempotencyKey: key, ShipmentID: "shipment.1", Scope: fulapi.ScopeShipment}))},
		{fulapi.CommandGrantReleaseException, "", w.c.FUL.AuditPage,
			receipt(w.c.FUL.GrantReleaseException(ctx, fulapi.GrantReleaseException{IdempotencyKey: key, ShipmentID: "shipment.1", Scope: fulapi.ScopeShipment}))},
		{fulapi.CommandRecordDocumentRelease, "", w.c.FUL.AuditPage,
			receipt(w.c.FUL.RecordDocumentRelease(ctx, fulapi.RecordDocumentRelease{IdempotencyKey: key, ShipmentID: "shipment.1"}))},
		{trdapi.CommandVerifyResponse, "acceptance.1", w.c.TRD.AuditPage,
			receipt(w.c.TRD.VerifyResponse(ctx, trdapi.VerifyResponse{IdempotencyKey: key, ResponseID: "response.1", AcceptanceID: "acceptance.1"}))},
		{cstapi.CommandEvaluateScenario, "scenario.1", w.c.CST.AuditPage,
			receipt(w.c.CST.EvaluateScenario(ctx, cstapi.EvaluateScenario{IdempotencyKey: key, ScenarioID: "scenario.1", ExpectedVersion: 1}))},
		{cstapi.CommandFreezeSnapshot, "scenario.1", w.c.CST.AuditPage,
			receipt(w.c.CST.FreezeSnapshot(ctx, cstapi.FreezeSnapshot{IdempotencyKey: key, ScenarioID: "scenario.1", EvaluationID: "eval.1"}))},
		{polapi.CommandIssueNumber, "order.1", w.c.POL.AuditPage,
			receipt(w.c.POL.IssueNumber(ctx, polapi.IssueNumber{IdempotencyKey: key, BusinessRef: "order.1", DocumentType: "order"}))},
	} {
		page, err := c.trail(auditor, kernel.AuditQuery{Command: c.command})
		w.must(err)
		if code(c.err) == "" || len(page.Entries) != 1 || page.Entries[0].Outcome != "rejected" || page.Entries[0].Code != code(c.err) {
			t.Fatalf("%s: %v, the trail %+v", c.command, c.err, page.Entries)
		}
		if got := page.Entries[0].ObjectID; got != c.object {
			t.Errorf("refused %s names %q, want %q", c.command, got, c.object)
		}
	}
}
