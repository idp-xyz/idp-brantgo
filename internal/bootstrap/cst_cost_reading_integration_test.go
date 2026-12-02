//go:build integration

package bootstrap_test

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// One rule decides who reads a cost (decision relayed by the lead, 2026-12-02): what an evaluation
// computed — its total, its currency, the hashes of its input and result — is stated only to a
// caller the check of cost_evaluation.get and cost_snapshot.get lets through, the caller who reads
// every input the evaluation bound. Two reads stated it on the owner sight alone: cost_scenario.get
// in the summaries of a scenario's evaluations, and the snapshots of an RFQ (cost_snapshot.list,
// the read offered to the Q01 agent). Both now give such a caller the identity of the evaluation
// or the snapshot and Restricted, and nothing of the result. The two tests below compare, for
// every caller and every evaluation and snapshot of one world, what those reads state with what
// the reads by ID answer.

// costWorld is the world of those tests: the fixture's generic costing of rfq.1 (scenario.1,
// frozen as q.snap) and an apparel costing of rfq.apparel, both the author's; eve's scenario on the
// author's context.1, evaluated and frozen by the reviewer (east); a draft of the author's
// evaluated twice and not frozen; a draft never evaluated.
type costWorld struct {
	*trdWorld
	callers            []listCaller
	lead, ann, without context.Context
	apparel, east      cstapi.SnapshotReceipt
}

func newCostWorld(t *testing.T) *costWorld {
	q := newTrdWorld(t)
	q.enableApparel()
	_, apparel := q.freezeBasis("apparel", "120", "apparel")
	human := func(company, id string, ds authorization.DataScope, team string, permissions []string) context.Context {
		return q.provision(bootstrap.Grant{Scope: q.scope(company), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: permissions, DataScope: ds, Team: team})
	}
	lead := q.author
	mate := human("company.A", "cost.mate", authorization.DataScopeTeam, "trade", allPermissions)
	eve := human("company.A", "cost.eve", authorization.DataScopeCompany, "east", allPermissions)
	// The east team sees eve's scenario and snapshot and not the author's costing context: an input
	// CST owns. The teammate without evd.read sees everything of the author's team in CST and reads
	// none of the sources an evaluation rests on: an input another context owns.
	ann := human("company.A", "cost.ann", authorization.DataScopeTeam, "east", allPermissions)
	noSources := human("company.A", "cost.nosources", authorization.DataScopeTeam, "trade",
		slices.DeleteFunc(slices.Clone(allPermissions), func(p string) bool { return p == "evd.read" }))
	solo := human("company.A", "cost.solo", "own", "west", allPermissions)
	outside := human("company.B", "cost.outside", authorization.DataScopeCompany, "", allPermissions)
	callers := []listCaller{{"the author", lead}, {"a teammate", mate}, {"the east owner", eve}, {"the east team", ann},
		{"a teammate without evd.read", noSources}, {"an own-scope actor", solo}, {"another company", outside}}

	// eve's scenario on the author's context.1, evaluated and frozen by the reviewer; a draft of the
	// author's evaluated twice and not frozen; a draft never evaluated.
	_, err := q.saveScenario(eve, "scenario.eve", 0, q.scenario("offer.1", "log.1"))
	q.must(err)
	eastEvaluation, err := q.evaluate(q.reviewer, "scenario.eve", 1)
	q.must(err)
	east, err := q.freeze(q.reviewer, eastEvaluation, 1)
	q.must(err)
	_, err = q.saveScenario(lead, "scenario.twice", 0, q.scenario("offer.1", "log.1"))
	q.must(err)
	for range 2 {
		_, err = q.evaluate(q.reviewer, "scenario.twice", 1)
		q.must(err)
	}
	_, err = q.saveScenario(lead, "scenario.draft", 0, cstapi.ScenarioData{SelectionReason: "尚未选定"})
	q.must(err)

	return &costWorld{trdWorld: q, callers: callers, lead: lead, ann: ann, without: noSources, apparel: apparel, east: east}
}

// cost_scenario.get: each summary of an evaluation is full exactly when cost_evaluation.get shows
// the evaluation, and holds nothing but its identity exactly when cost_evaluation.get answers
// PERMISSION_DENIED. The scenario's own draft is shown to whoever sees the scenario: it holds
// references and quantities, no amount.
func TestEvaluationSummariesStateACostOnlyToWhoReadsTheEvaluation(t *testing.T) {
	w := newCostWorld(t)
	q, callers, noSources := w.trdWorld, w.callers, w.without
	// cost_scenario.get: each summary is full exactly when cost_evaluation.get shows the evaluation,
	// and holds nothing but its identity exactly when cost_evaluation.get answers PERMISSION_DENIED.
	forms := map[string]map[bool]int{} // caller → restricted → summaries
	for _, c := range callers {
		forms[c.name] = map[bool]int{}
		for _, id := range []string{"scenario.1", "scenario.apparel", "scenario.eve", "scenario.twice", "scenario.draft"} {
			v, err := q.c.CST.GetScenario(c.ctx, id)
			if code(err) == kernel.CodeNotFound {
				continue
			}
			q.must(err)
			// The draft itself is the scenario's: references and quantities, no amount.
			if v.ContentHash == "" || (id != "scenario.draft" && (v.Data.ContextRef == nil || len(v.Data.Allocations) != 1)) {
				t.Errorf("%s for %s: the draft is not shown: %+v", id, c.name, v)
			}
			for _, e := range v.Evaluations {
				view, err := q.c.CST.GetEvaluation(c.ctx, e.EvaluationID)
				forms[c.name][e.Restricted]++
				switch answer := code(err); answer {
				case "OK":
					if e.Restricted || e.InputHash != view.InputHash || e.ResultHash != view.ResultHash || e.TotalMinor != view.Result.TotalMinor ||
						e.VerificationStatus != view.Result.VerificationStatus || e.ComparisonStatus != view.Result.ComparisonStatus ||
						e.Number != view.Number || e.ScenarioVersion != view.ScenarioVersion || e.EvaluatedBy != view.EvaluatedBy ||
						!e.EvaluatedAt.Equal(view.EvaluatedAt) || e.TotalMinor == "" || e.ResultHash == "" {
						t.Errorf("evaluation %s of %s for %s: cost_evaluation.get shows it, the summary is %+v", e.EvaluationID, id, c.name, e)
					}
				case kernel.CodePermissionDenied:
					only := cstapi.EvaluationSummary{EvaluationID: e.EvaluationID, Number: e.Number, ScenarioVersion: e.ScenarioVersion,
						EvaluatedBy: e.EvaluatedBy, EvaluatedAt: e.EvaluatedAt, Restricted: true}
					if !reflect.DeepEqual(e, only) || e.Number == 0 || e.ScenarioVersion == 0 || e.EvaluatedBy.ID != "reviewer" || e.EvaluatedAt.IsZero() {
						t.Errorf("evaluation %s of %s for %s: cost_evaluation.get answers PERMISSION_DENIED, the summary is %+v", e.EvaluationID, id, c.name, e)
					}
				default:
					t.Errorf("evaluation %s of %s for %s: cost_evaluation.get answers %s", e.EvaluationID, id, c.name, answer)
				}
			}
		}
	}
	// Both forms were met, by the callers they are for: five evaluations in all.
	for name, want := range map[string]map[bool]int{
		"the author":                  {false: 5},
		"a teammate":                  {false: 4}, // not eve's scenario
		"the east owner":              {false: 5},
		"the east team":               {true: 1}, // eve's scenario, on a costing context it does not see
		"a teammate without evd.read": {true: 4},
		"an own-scope actor":          {},
		"another company":             {},
	} {
		if !reflect.DeepEqual(forms[name], want) {
			t.Errorf("%s was given the summaries (restricted → number) %v, want %v", name, forms[name], want)
		}
	}
	twice, err := q.c.CST.GetScenario(noSources, "scenario.twice")
	q.must(err)
	if len(twice.Evaluations) != 2 || !twice.Evaluations[0].Restricted || !twice.Evaluations[1].Restricted || twice.Evaluations[1].Number != 2 ||
		twice.LastEvaluation != 2 || twice.Status != cstapi.ScenarioDraft {
		t.Fatalf("a scenario evaluated twice, read without the sources: %+v", twice)
	}

}
