package authorization

import (
	"slices"
	"strings"
	"testing"
)

// The owner's decision of 2026-12-02 (for the workbench, WBS S7-06): every job a person holds reads the
// industry plugin's state (ext.read, GET /ext/plugins), so that a page can say whether the apparel
// plugin is on before a form is filled. Turning a plugin on, to read-only or off, and the plugin
// platform's audit, stay the administrator's alone. The Q01 AI execution identity is not a job a
// person holds and gets nothing: TestTheQ01AgentTemplateIsWhatItsPinsWereTakenOn.
func TestEveryHumanTemplateReadsThePluginState(t *testing.T) {
	for _, tpl := range Templates() {
		if got, want := slices.Contains(tpl.Permissions, "ext.read"), tpl.Code != "ai_q01_agent"; got != want {
			t.Errorf("%s holds ext.read = %v, want %v", tpl.Code, got, want)
		}
		if !slices.IsSorted(tpl.Permissions) {
			t.Errorf("%s: permissions are not sorted", tpl.Code)
		}
	}
	for _, permission := range []string{"plugin.enable", "plugin.enter_readonly", "plugin.disable", "ext.audit"} {
		var holders []string
		for _, tpl := range Templates() {
			if slices.Contains(tpl.Permissions, permission) {
				holders = append(holders, tpl.Code)
			}
		}
		if !slices.Equal(holders, []string{"administrator"}) {
			t.Errorf("%s is held by %v, want the administrator alone", permission, holders)
		}
	}
}

// The Q01 AI execution identity holds exactly what it held when its tool list and its execution
// bundles were pinned (internal/ai/execution TestQ01ToolListIsPinned, the q01.agent and
// q01.agent.apparel bundle hashes): a delegation and an evaluation run are read against this list.
// A change here is a decision about the agent, never a side effect of a change to the people's
// templates (role templates principle 7, S5R-D32).
func TestTheQ01AgentTemplateIsWhatItsPinsWereTakenOn(t *testing.T) {
	tpl, ok := TemplateByCode("ai_q01_agent")
	if !ok {
		t.Fatal("no template ai_q01_agent")
	}
	want := []string{"action.reconcile", "action.record_attempt", "ai.read", "cat.read", "cost_scenario.evaluate", "cost_scenario.save_draft",
		"costing_context.save_draft", "cst.read", "evd.read", "file.register", "inq.read", "order.prepare", "order.review.request", "pol.read",
		"pty.read", "quote.metadata.update", "quote.response.record", "quote.revise", "quote.save_draft", "ref.read", "rfq.save_draft",
		"source.register", "sup.read", "trd.read", "tsk.read"}
	if !slices.Equal(tpl.Permissions, want) {
		t.Fatalf("ai_q01_agent holds %v", tpl.Permissions)
	}
}

// S7-11 (numbering design chapter 06): the jobs that run the commands at which a document takes its
// number hold number.issue, since POL issues a number as the actor of the command. Before, the
// sales clerk, the purchaser, documentation and the administrator held it; the merchandiser, the
// order reviewer, the quality inspector, treasury and the credit manager run commands that are to
// take numbers (shipments and claims, contract amendments, inspection reports, receipts, payments,
// statements and charges, credit notes and payable adjustments) and get it once, for all of S7-12.
// The jobs that run none of those commands do not. internal/bootstrap's
// TestEveryJobThatRunsANumberedCommandIssuesNumbers holds this list against the catalogue of
// document types; the Q01 agent's template is pinned above.
func TestTheJobsThatRunNumberedCommandsHoldNumberIssue(t *testing.T) {
	var holders []string
	for _, tpl := range Templates() {
		if slices.Contains(tpl.Permissions, "number.issue") {
			holders = append(holders, tpl.Code)
		}
		if !slices.IsSorted(tpl.Permissions) {
			t.Errorf("%s: permissions are not sorted", tpl.Code)
		}
	}
	slices.Sort(holders)
	if !slices.Equal(holders, []string{"administrator", "credit_manager", "documentation", "merchandiser", "order_reviewer", "purchaser",
		"quality_inspector", "sales_clerk", "treasury"}) {
		t.Fatalf("number.issue is held by %v", holders)
	}
}

// The owner's decision of 2026-12-25: whoever works on what a task holds does it as a step of the task,
// recorded and reconciled as themselves (principle 10), so a job has both permissions or neither.
// The two reviewers, the margin approver and documentation got them with it; an AI's quote or order
// waited for somebody with a second job before. The other jobs have none, and need none: a job with a
// command that a task's control fences (TRD's on a quote or an order) works in tasks.
func TestTheJobsThatWorkInTasksHoldBothActionPermissions(t *testing.T) {
	want := []string{"sales_clerk", "merchandiser", "purchaser", "costing", "quote_reviewer", "order_reviewer", "margin_approver", "documentation", "ai_q01_agent"}
	for _, permission := range []string{"action.record_attempt", "action.reconcile"} {
		var holders []string
		for _, tpl := range Templates() {
			if slices.Contains(tpl.Permissions, permission) {
				holders = append(holders, tpl.Code)
			}
			if !slices.IsSorted(tpl.Permissions) {
				t.Errorf("%s: permissions are not sorted", tpl.Code)
			}
		}
		if !slices.Equal(holders, want) {
			t.Errorf("%s is held by %v, want %v", permission, holders, want)
		}
	}
	for _, tpl := range Templates() {
		for _, p := range tpl.Permissions {
			if object, _, _ := strings.Cut(p, "."); (object == "quote" || object == "order") && !slices.Contains(want, tpl.Code) {
				t.Errorf("%s holds %s and may not work in tasks", tpl.Code, p)
			}
		}
	}
}

// S7-06: who has an account in the company, what each may do and which roles there are is read by the
// administrator and by compliance alone (auth.read); every other job reads its own permissions. The
// dead letters stay the administrator's: their list takes the permission of the replay.
func TestTheAccountsAreReadByTheAdministratorAndCompliance(t *testing.T) {
	for permission, want := range map[string][]string{"auth.read": {"administrator", "compliance"}, "dead_letter.replay": {"administrator"}} {
		var holders []string
		for _, tpl := range Templates() {
			if slices.Contains(tpl.Permissions, permission) {
				holders = append(holders, tpl.Code)
			}
			if !slices.IsSorted(tpl.Permissions) {
				t.Errorf("%s: permissions are not sorted", tpl.Code)
			}
		}
		slices.Sort(holders)
		if !slices.Equal(holders, want) {
			t.Errorf("%s is held by %v, want %v", permission, holders, want)
		}
	}
}
