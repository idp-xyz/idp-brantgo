//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// schemaProbe checks what a route really answers against the 200 schema the OpenAPI document gives
// it, and remembers which of the members the schema names it has met in an answer.
type schemaProbe struct {
	t      *testing.T
	paths  map[string]any
	named  map[string]map[string]bool // route → members its schema names
	met    map[string]map[string]bool // route → members an answer held
	client *client
}

func newSchemaProbe(t *testing.T, c *client) *schemaProbe {
	t.Helper()
	return &schemaProbe{t: t, paths: contractPaths(), named: map[string]map[string]bool{}, met: map[string]map[string]bool{}, client: c}
}

// schema returns the 200 schema of GET route.
func (p *schemaProbe) schema(route string) map[string]any {
	p.t.Helper()
	at := []string{route, "get", "responses", "200", "content", "application/json", "schema"}
	var v any = p.paths
	for _, k := range at {
		m, ok := v.(map[string]any)
		if !ok || m[k] == nil {
			p.t.Fatalf("GET %s has no 200 schema (missing %q)", route, k)
		}
		v = m[k]
	}
	return v.(map[string]any)
}

// get reads path, which is route with its parameters filled in, requires a 200 that satisfies the
// route's schema, and returns the answer.
func (p *schemaProbe) get(route, path string) map[string]any {
	p.t.Helper()
	status, out := p.client.do("GET", path, nil)
	if status != http.StatusOK || out["ok"] != true {
		p.t.Fatalf("GET %s: %d %v", path, status, out)
	}
	for _, problem := range p.record(route, out) {
		p.t.Errorf("GET %s answers what its schema does not say: %s", path, problem)
	}
	return out
}

// record remembers the members out, an answer of route, holds, and returns how it differs from the route's schema.
func (p *schemaProbe) record(route string, out map[string]any) []string {
	p.t.Helper()
	s := p.schema(route)
	if p.named[route] == nil {
		p.named[route], p.met[route] = map[string]bool{}, map[string]bool{}
		names(s, "", p.named[route])
	}
	return conform(s, out, "", p.met[route])
}

// unmet returns the members the schema of route names that no answer of get held.
func (p *schemaProbe) unmet(route string) []string {
	var out []string
	for name := range p.named[route] {
		if !p.met[route][name] {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// names collects the members schema names, as paths ("revisions[].saved_by.id").
func names(schema map[string]any, at string, into map[string]bool) {
	switch schema["type"] {
	case "object":
		props, _ := schema["properties"].(map[string]any)
		for k, v := range props {
			into[at+k] = true
			names(v.(map[string]any), at+k+".", into)
		}
	case "array":
		if items, ok := schema["items"].(map[string]any); ok {
			names(items, strings.TrimSuffix(at, ".")+"[].", into)
		}
	}
}

// conform returns how v differs from schema: a member the schema does not name, a required member
// that is absent, a value of another type, an empty string. It records the members v holds in met.
// It knows the keywords the document's response schemas use: type, properties, required,
// additionalProperties, items, minLength and enum; a schema without a type accepts any value.
func conform(schema map[string]any, v any, at string, met map[string]bool) []string {
	if _, ref := schema["$ref"]; ref {
		return []string{at + ": a $ref, which this check does not follow"}
	}
	var out []string
	switch schema["type"] {
	case nil:
	case "object":
		m, ok := v.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: %T, not an object", at, v)}
		}
		props, _ := schema["properties"].(map[string]any)
		for k, mv := range m {
			ps, named := props[k].(map[string]any)
			if !named {
				if schema["additionalProperties"] == false {
					out = append(out, at+k+": a member the schema does not name")
				}
				continue
			}
			met[at+k] = true
			out = append(out, conform(ps, mv, at+k+".", met)...)
		}
		required, _ := schema["required"].([]any)
		for _, r := range required {
			if _, ok := m[r.(string)]; !ok {
				out = append(out, at+r.(string)+": required and absent")
			}
		}
	case "array":
		l, ok := v.([]any)
		if !ok {
			return []string{fmt.Sprintf("%s: %T, not a list", at, v)}
		}
		items, _ := schema["items"].(map[string]any)
		for _, e := range l {
			out = append(out, conform(items, e, strings.TrimSuffix(at, ".")+"[].", met)...)
		}
	case "string":
		s, ok := v.(string)
		if !ok {
			return []string{fmt.Sprintf("%s: %T, not a string", at, v)}
		}
		if min, _ := schema["minLength"].(float64); float64(len(s)) < min {
			out = append(out, at+": an empty string")
		}
		if values, _ := schema["enum"].([]any); values != nil && !slices.Contains(values, any(s)) {
			out = append(out, fmt.Sprintf("%s: %q, not one of %v", at, s, values))
		}
	case "integer":
		if n, ok := v.(float64); !ok || n != math.Trunc(n) {
			out = append(out, fmt.Sprintf("%s: %v (%T), not an integer", at, v, v))
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			out = append(out, fmt.Sprintf("%s: %T, not a boolean", at, v))
		}
	default:
		out = append(out, fmt.Sprintf("%s: schema type %v, which this check does not know", at, schema["type"]))
	}
	return out
}

// The response schemas of the reads the costing, cost BOM and style pages use (S7-06 unit F) say
// what the handlers write: the workbench's types are generated from them. Every answer of the six
// list reads and of the nine reads by ID — objects that are drafts, sealed, superseded and revoked,
// generic and apparel — satisfies its schema: no member the schema does not name, none it requires
// absent, every value of the type it says. Every member a list entry names appears in a real entry.
// A cost snapshot is listed, and an evaluation summarized, in both forms: in full and restricted.
// A structure written with nothing in it (who verified a revision that is not verified) is the
// case the schema must allow: it is in the answers here.
func TestCostingAndStyleReadsAnswerWhatTheirSchemasSay(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	_, apparel := q.freezeBasis("apparel", "120", "apparel")
	// A working revision beside the active one, a snapshot that supersedes the fixture's, a draft
	// scenario, a draft cost BOM of a SKU, a redrafted style, and sample approvals in every status.
	_, err := q.c.CST.ReviseContext(q.author, cstapi.ReviseContext{IdempotencyKey: q.key(), ContextID: "context.1", ExpectedVersion: 2, BaseRevision: 1, Reason: "数量有变"})
	q.must(err)
	again, err := q.evaluated(q.scenario("offer.1", "log.1"))
	q.must(err)
	freeze := q.freezeCmd(again, 1)
	freeze.SupersedesSnapshotID = q.snap.SnapshotID
	successor, err := q.c.CST.FreezeSnapshot(q.reviewer, freeze)
	q.must(err)
	_, err = q.saveScenario(q.author, "scenario.draft", 0, cstapi.ScenarioData{SelectionReason: "尚未选定"})
	q.must(err)
	_, err = q.c.CST.SaveCostBOM(q.author, cstapi.SaveCostBOM{IdempotencyKey: q.key(), BomID: "bom.sku", Data: cstapi.CostBOMData{DocumentProfile: "generic",
		BaseSizeCode: "M", SkuID: "sku.1", SpecRevision: q.spec, Lines: []cstapi.CostBOMLine{{LineID: "T1", MaterialKind: cstapi.MaterialTrim,
			MaterialCode: "trim.1", Unit: "M", GradingMode: cstapi.GradingUniform, ConsumptionPerUnit: "0.05", WastageRatio: "0", ShrinkageFactor: "1",
			Measured: true, FormulaBasis: cstapi.FormulaDirect}}}})
	q.must(err)
	q.sku(q.author, "sku.dr", true, "src.1")
	q.style("item.draft", "DR-01", "150", catapi.ItemVariant{ColorCode: "navy", SizeCode: "L", SkuID: "sku.dr", SpecRevision: 1})
	_, err = q.c.CAT.SaveItem(q.author, catapi.SaveItem{IdempotencyKey: q.key(), ItemID: "item.draft", ExpectedVersion: 2, DocumentProfile: catapi.ProfileApparel,
		StyleCode: "DR-01", FabricComposition: "棉针织", FabricSpec: "40s 精梳", FabricWidth: catapi.MeasuredValue{Value: "150", Unit: catapi.UnitCentimetre, SourceEvidenceID: "src.1"},
		FabricGSM:     catapi.MeasuredValue{Value: "180", Unit: catapi.UnitGSM, Measured: true, SourceEvidenceID: "src.1"},
		WarpShrinkage: catapi.MeasuredValue{Value: "3", Unit: catapi.UnitPercent, Measured: true, SourceEvidenceID: "src.1"},
		WeftShrinkage: catapi.MeasuredValue{Value: "2", Unit: catapi.UnitPercent, Measured: true, SourceEvidenceID: "src.1"}, DyeLotPolicy: catapi.DyeLotNone,
		SizeChartEvidenceID: "src.1", Variants: []catapi.ItemVariant{{ColorCode: "navy", SizeCode: "L", SkuID: "sku.dr", SpecRevision: 1}}})
	q.must(err)
	q.approvedSample("sample.pp", apparelSKU, 1, catapi.StagePPSample)
	_, err = q.c.CAT.SaveSample(q.author, catapi.SaveSample{IdempotencyKey: q.key(), SampleApprovalID: "sample.fit", SkuID: apparelSKU, SpecRevision: 1,
		SampleStage: catapi.StageFit, TechPackSHA256: strings.Repeat("ab", 32), EvidenceIDs: []string{"src.1"}})
	q.must(err)
	proto := q.approvedSample("sample.proto", "sku.dr", 1, catapi.StageProto)
	_, err = q.c.CAT.RevokeSample(q.reviewer, catapi.RevokeSample{IdempotencyKey: q.key(), SampleApprovalID: "sample.proto", ExpectedVersion: proto.RowVersion, Reason: "面料改了"})
	q.must(err)

	// A snapshot its reader sees and may not read: a scenario of an owner in the east team on the
	// author's costing context, frozen by the reviewer, listed to the east team.
	grant := func(id string, ds authorization.DataScope) context.Context {
		return q.provision(bootstrap.Grant{Scope: q.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: allPermissions, DataScope: ds, Team: "east"})
	}
	_, err = q.saveScenario(grant("schema.eve", authorization.DataScopeCompany), "scenario.eve", 0, q.scenario("offer.1", "log.1"))
	q.must(err)
	grant("schema.ann", authorization.DataScopeTeam)
	eastEvaluation, err := q.evaluate(q.reviewer, "scenario.eve", 1)
	q.must(err)
	east, err := q.freeze(q.reviewer, eastEvaluation, 1)
	q.must(err)

	is := newIssuer(t)
	handler, err := q.platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	q.must(err)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	p := newSchemaProbe(t, &client{t: t, base: srv.URL, token: is.token(q.tenant, "company.A", "editor", "human")})
	const api = "/api/brant/v1"

	// The six list reads: whole, and narrowed, so that an empty page is met too.
	lists := map[string][]string{
		api + "/cst/costing_contexts": {"", "?rfq_id=rfq.1&status=working", "?rfq_id=rfq.none", "?limit=1"},
		api + "/cst/cost_scenarios":   {"", "?context_id=context.1&rfq_id=rfq.1&status=frozen", "?status=draft", "?limit=1"},
		api + "/cst/cost_snapshots":   {"", "?rfq_id=rfq.apparel&scenario_id=scenario.apparel", "?rfq_id=rfq.none", "?limit=1"},
		api + "/cst/cost_boms":        {"", "?status=verified&item_id=item.st01&document_profile=apparel&q=bom", "?sku_id=sku.1", "?limit=1"},
		api + "/cat/items":            {"", "?status=draft&document_profile=apparel&q=dr-0", "?q=nothing", "?limit=1"},
		api + "/cat/sample_approvals": {"", "?sku_id=" + apparelSKU + "&status=approved&stage=pp_sample", "?status=revoked", "?limit=1"},
	}
	for route, queries := range lists {
		for _, query := range queries {
			out := p.get(route, route+query)
			if query == "?limit=1" {
				// The cursor a page gives reads the next page.
				next, _ := out["next"].(string)
				if next == "" {
					t.Errorf("GET %s%s has no next", route, query)
					continue
				}
				p.get(route, route+"?limit=1&after="+url.QueryEscape(next))
			}
		}
		if unmet := p.unmet(route); len(unmet) != 0 {
			t.Errorf("GET %s: its schema names %v, which no entry held", route, unmet)
		}
	}
	// The two forms of a snapshot's entry. One its caller may read says restricted false among the
	// rest; one cost_snapshot.get refuses the caller (PERMISSION_DENIED) holds what identifies it and
	// restricted true, and no other member: both satisfy the one schema.
	for _, e := range p.get(api+"/cst/cost_snapshots", api+"/cst/cost_snapshots")["snapshots"].([]any) {
		if e := e.(map[string]any); e["restricted"] != false || e["total_minor"] == nil || e["context_revision"] == nil {
			t.Errorf("an entry its caller may read: %v", e)
		}
	}
	eastTeam := newSchemaProbe(t, &client{t: t, base: srv.URL, token: is.token(q.tenant, "company.A", "schema.ann", "human")})
	if status, out := eastTeam.client.do("GET", api+"/cst/cost_snapshots/"+east.SnapshotID, nil); status != http.StatusForbidden || out["code"] != "PERMISSION_DENIED" {
		t.Fatalf("the east team reads the snapshot by ID: %d %v", status, out)
	}
	restricted := eastTeam.get(api+"/cst/cost_snapshots", api+"/cst/cost_snapshots")["snapshots"].([]any)
	if len(restricted) != 1 {
		t.Fatalf("the east team is listed %v", restricted)
	}
	entry := restricted[0].(map[string]any)
	members := slices.Sorted(maps.Keys(entry))
	if !slices.Equal(members, []string{"frozen_at", "owner_actor_id", "restricted", "scenario_id", "snapshot_id"}) || entry["restricted"] != true ||
		entry["snapshot_id"] != east.SnapshotID || entry["scenario_id"] != "scenario.eve" || entry["owner_actor_id"] != "schema.eve" {
		t.Errorf("a restricted entry holds %v: %v", members, entry)
	}
	// The same two forms in cost_scenario.get, for the summaries of a scenario's evaluations: the
	// east team reads eve's scenario and its draft, and of the evaluation only what identifies it.
	if status, out := eastTeam.client.do("GET", api+"/cst/cost_evaluations/"+eastEvaluation.EvaluationID, nil); status != http.StatusForbidden || out["code"] != "PERMISSION_DENIED" {
		t.Fatalf("the east team reads the evaluation by ID: %d %v", status, out)
	}
	scenario := eastTeam.get(api+"/cst/cost_scenarios/{id}", api+"/cst/cost_scenarios/scenario.eve")
	summary := scenario["evaluations"].([]any)[0].(map[string]any)
	members = slices.Sorted(maps.Keys(summary))
	if !slices.Equal(members, []string{"evaluated_at", "evaluated_by", "evaluation_id", "number", "restricted", "scenario_version"}) ||
		summary["restricted"] != true || summary["evaluation_id"] != eastEvaluation.EvaluationID || scenario["data"] == nil || scenario["content_hash"] == nil {
		t.Errorf("a restricted evaluation summary holds %v: %v", members, summary)
	}
	for _, e := range p.get(api+"/cst/cost_scenarios/{id}", api+"/cst/cost_scenarios/scenario.eve")["evaluations"].([]any) {
		if e := e.(map[string]any); e["restricted"] != false || e["total_minor"] == nil || e["result_hash"] == nil || e["verification_status"] == nil {
			t.Errorf("an evaluation summary its caller may read: %v", e)
		}
	}
	// A filter the route does not have, and one the context refuses, are answered as rejections.
	for _, bad := range []string{"/cst/cost_snapshots?status=frozen", "/cst/cost_boms?document_profile=footwear", "/cat/items?stage=fit", "/cat/sample_approvals?stage=final"} {
		if status, out := p.client.do("GET", api+bad, nil); status != http.StatusUnprocessableEntity || out["code"] != "SCHEMA_INVALID" {
			t.Errorf("GET %s: %d %v", bad, status, out)
		}
	}

	// The nine reads by ID, on objects in every state the fixture reaches.
	apparelView, err := q.c.CST.GetSnapshot(q.author, apparel.SnapshotID)
	q.must(err)
	proposal := "?currency=USD&pricing_policy_id=policy.1&pricing_policy_revision=1"
	reads := map[string][]string{
		api + "/cst/costing_contexts/{id}": {"/cst/costing_contexts/context.1", "/cst/costing_contexts/context.apparel"},
		api + "/cst/cost_scenarios/{id}":   {"/cst/cost_scenarios/scenario.1", "/cst/cost_scenarios/scenario.apparel", "/cst/cost_scenarios/scenario.draft"},
		api + "/cst/cost_evaluations/{id}": {"/cst/cost_evaluations/" + again.EvaluationID, "/cst/cost_evaluations/" + apparelView.EvaluationID},
		api + "/cst/cost_snapshots/{id}":   {"/cst/cost_snapshots/" + q.snap.SnapshotID, "/cst/cost_snapshots/" + successor.SnapshotID, "/cst/cost_snapshots/" + apparel.SnapshotID},
		api + "/cst/cost_snapshots/{id}/adoptability": {"/cst/cost_snapshots/" + q.snap.SnapshotID + "/adoptability",
			"/cst/cost_snapshots/" + apparel.SnapshotID + "/adoptability"},
		api + "/cat/items/{id}":            {"/cat/items/item.st01", "/cat/items/item.draft"},
		api + "/cat/sample_approvals/{id}": {"/cat/sample_approvals/sample.pp", "/cat/sample_approvals/sample.fit", "/cat/sample_approvals/sample.proto"},
		api + "/trd/rfqs/{id}/price_proposal": {"/trd/rfqs/rfq.1/price_proposal" + proposal,
			"/trd/rfqs/rfq.1/price_proposal" + proposal + "&cost_snapshot_id=" + successor.SnapshotID + "&cost_snapshot_result_hash=" + successor.ResultHash + "&customer_id=customer.1"},
		api + "/ext/plugins": {"/ext/plugins"},
	}
	for route, paths := range reads {
		for _, path := range paths {
			p.get(route, api+path)
		}
	}
	// Above, policy.1 states no target margin and no sales price is in force: no price, with the
	// reason. The proposal by formula needs a pricing policy that states a target margin, the
	// proposal from the price list a sales price in force.
	q.configure(q.author, q.reviewer, polapi.KindPricingPolicy, "policy.target", 0, q.win.from, time.Time{}, polapi.ConfigData{
		PricingPolicy: &polapi.PricingPolicy{Name: "with a target margin", CalculationCurrency: "USD", MinimumMargin: "0.1", TargetMargin: "0.2",
			QuoteValidDays: 7, MaxFXAgeSeconds: 3600, TaxProfile: q.tax}}, true)
	costed := "/trd/rfqs/rfq.1/price_proposal?currency=USD&pricing_policy_id=policy.target&pricing_policy_revision=1&cost_snapshot_id=" +
		successor.SnapshotID + "&cost_snapshot_result_hash=" + successor.ResultHash
	if line := p.get(api+"/trd/rfqs/{id}/price_proposal", api+costed)["lines"].([]any)[0].(map[string]any); line["unit_price"] == nil || line["unit_cost"] == nil {
		t.Errorf("the proposal by formula holds no price: %v", line)
	}
	q.configure(q.author, q.reviewer, polapi.KindSalesPrice, "price.sku1", 0, q.win.from, time.Time{}, polapi.ConfigData{
		SalesPrice: &polapi.SalesPrice{SkuID: "sku.1", Currency: "USD", Unit: "PCS", UnitPrice: "8.60", PriceBasisQuantity: "1"}}, true)
	if line := p.get(api+"/trd/rfqs/{id}/price_proposal", api+costed)["lines"].([]any)[0].(map[string]any); line["price_list_ref"] == nil {
		t.Errorf("the proposal from the price list names no price: %v", line)
	}
	for route := range reads {
		// What the schema names and these answers did not hold is optional in the schema (only "ok"
		// is required at the top): logged for the report, not a failure.
		t.Logf("GET %s: named by the schema and in none of these answers: %v", route, p.unmet(route))
	}
	// Reads that had a schema before this unit and write structures by value: a draft quote (nobody
	// froze, reviewed or activated it), a verified supplier offer (nobody ended it), and the cost
	// BOMs. Their schemas required an "id" of each of those structures; they no longer do.
	_, err = q.saveQuote(q.author, "quote.draft", 0, q.data())
	q.must(err)
	// Purchase terms in force formed from offer.1, for their list and their read.
	q.verified(supapi.KindPurchaseTerms, "terms.1", q.terms("offer.1", supapi.ValidityIndependent))
	for route, path := range map[string]string{
		api + "/sup/purchase_terms":       "/sup/purchase_terms?supplier_id=supplier.1&status=active",
		api + "/sup/purchase_terms/{id}":  "/sup/purchase_terms/terms.1",
		api + "/trd/quotes/{id}":          "/trd/quotes/quote.draft",
		api + "/sup/supplier_offers/{id}": "/sup/supplier_offers/offer.1",
		api + "/cst/cost_boms/{id}":       "/cst/cost_boms/bom.sku",
	} {
		p.get(route, api+path)
	}
	p.get(api+"/cst/cost_boms/{id}", api+"/cst/cost_boms/bom.apparel")
	if got := p.get(api+"/sup/purchase_terms", api+"/sup/purchase_terms")["purchase_terms"].([]any); len(got) != 1 || got[0].(map[string]any)["terms_id"] != "terms.1" ||
		got[0].(map[string]any)["active_revision"] != float64(1) || got[0].(map[string]any)["source_offer_id"] != "offer.1" {
		t.Errorf("purchase terms listed: %v", got)
	}
	// The case the schemas must allow, met above: a structure written with nothing in it.
	working := p.get(api+"/cst/costing_contexts/{id}", api+"/cst/costing_contexts/context.1")["revisions"].([]any)[1].(map[string]any)
	if by, ok := working["verified_by"].(map[string]any); !ok || len(by) != 0 || working["status"] != cstapi.StatusWorking {
		t.Errorf("the working revision's verified_by is %v, written as {} when the schemas were made", working["verified_by"])
	}
	draft := p.get(api+"/cat/sample_approvals/{id}", api+"/cat/sample_approvals/sample.fit")["revisions"].([]any)[0].(map[string]any)
	if by, ok := draft["approved_by"].(map[string]any); !ok || len(by) != 0 {
		t.Errorf("the draft sample's approved_by is %v, written as {} when the schemas were made", draft["approved_by"])
	}
}
