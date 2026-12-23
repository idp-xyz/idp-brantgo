//go:build integration

package bootstrap_test

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/ai"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/kernel"
	refapi "go.idp.xyz/idp-brant/internal/reference/api"
)

// A person whose connection broke while CAT, PTY, POL, the AI layer or reference data ran a command
// asks what became of it with the request as it was sent (contract 06, 动作对账; the other contexts had
// the route before). On the composed API and PostgreSQL, for a command of each:
//
//   - committed, with the stored receipt, for the sender and for a reader without the command's
//     permission; the request under a key nothing used is not_committed, and another request under the
//     key payload_conflict, naming the object and no receipt;
//   - nothing is executed: the ledger of the context holds one more row only when the not committed
//     request is really sent;
//   - without the context's read permission PERMISSION_DENIED, and an object of another owner is
//     NOT_FOUND for a reader who sees only their own (a SKU, a party, a delegation); what belongs to
//     the company (a style, a configuration, a list) is answered;
//   - an AI actor is refused before the body is read; each answer is in the context's audit trail.
func TestReconcileInTheContextsThatHadNoRoute(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	w.currency(editor, reviewer, "CNY", newWindow())
	company := w.scope("company.A")
	reads := []string{"cat.read", "pty.read", "pol.read", "ai.read", "ref.read"}
	sender := w.provision(bootstrap.Grant{Scope: company, Actor: actorRef("human", "clerk"), Team: "trade", DataScope: "company",
		Permissions: append([]string{"ai.delegation.grant", "ai.read", "country_programme.import", "tsk.read", "task.create"}, allPermissions...)})
	w.provision(bootstrap.Grant{Scope: company, Actor: actorRef("human", "reader"), Permissions: reads, DataScope: "company"})
	w.provision(bootstrap.Grant{Scope: company, Actor: actorRef("human", "newcomer"), Permissions: reads, DataScope: "own"})
	w.provision(bootstrap.Grant{Scope: company, Actor: actorRef("human", "visitor"), DataScope: "company"})
	w.provision(bootstrap.Grant{Scope: company, Actor: actorRef("ai", "agent"), Permissions: append([]string{"ai.read"}, allPermissions...), DataScope: "company"})
	agentTask(t, w.c, sender, "task.rec", "agent") // what the delegation below is granted for
	is := newIssuer(t)
	handler, err := w.platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	w.must(err)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	as := func(actor, kind string) *client {
		return &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", actor, kind)}
	}
	clerk, reader, newcomer, visitor, agent := as("clerk", "human"), as("reader", "human"), as("newcomer", "human"), as("visitor", "human"), as("agent", "ai")
	from := kernel.FormatTimestamp(newWindow().from)
	w.sku(editor, "sku.cell", true, "evidence")
	measured := func(value, unit string) map[string]any {
		return map[string]any{"value": value, "unit": unit, "measured": true, "source_evidence_id": "evidence"}
	}

	for _, c := range []struct {
		bc, contract, command, ledger string
		args                          map[string]any
		change                        map[string]any // what another request under the key states instead
		object                        string
		owned                         bool // the object has an owner, so a reader of their own records does not see it
	}{
		{"cat", catapi.Contract, catapi.CommandSaveSku, "brant_cat", map[string]any{"id": "sku.rec", "expected_version": 0, "name": "ST01 red S", "base_uom": "PCS"},
			map[string]any{"name": "ST01 red M"}, "sku.rec", true},
		{"cat", catapi.Contract, catapi.CommandSaveItem, "brant_cat", map[string]any{"id": "style.rec", "expected_version": 0, "document_profile": "generic",
			"style_code": "GEN-1", "fabric_composition": "95% cotton, 5% elastane", "fabric_width": measured("150", "cm"), "fabric_gsm": measured("180", "g/m2"),
			"warp_shrinkage": measured("3", "pct"), "weft_shrinkage": measured("2.5", "pct"), "dye_lot_policy": "none",
			"variants": []any{map[string]any{"color_code": "RED", "size_code": "S", "sku_id": "sku.cell", "spec_revision": 1}}},
			map[string]any{"fabric_composition": "100% cotton"}, "style.rec", false},
		{"pty", ptyapi.Contract, ptyapi.CommandSaveParty, "brant_pty", map[string]any{"id": "customer.rec", "expected_version": 0, "name": "Acme", "roles": []string{"customer"}},
			map[string]any{"name": "Acme Ltd"}, "customer.rec", true},
		{"pol", polapi.Contract, polapi.CommandSaveDraft, "brant_pol", map[string]any{"kind": "currency", "id": "USD", "expected_version": 0, "valid_from": from,
			"data": map[string]any{"code": "USD", "name": "US Dollar", "minor_units": 2, "rounding": "HALF_UP"}},
			map[string]any{"data": map[string]any{"code": "USD", "name": "Dollar", "minor_units": 2, "rounding": "HALF_UP"}}, "currency:USD", false},
		{"ai", ai.Contract, "ai.delegation.grant", "brant_ai", map[string]any{"id": "del.rec", "agent_id": "agent", "task_id": "task.rec",
			"capabilities": []string{"rfq.save_draft"}, "autonomy": "draft", "expires_at": kernel.FormatTimestamp(time.Now().Add(time.Hour))},
			map[string]any{"task_id": "task.other"}, "del.rec", true},
		{"ref", refapi.Contract, refapi.CommandImportScreeningList, "brant_ref", map[string]any{"list_code": "un.sc", "jurisdiction": "UN", "version": "2026-11-01",
			"source_name": "Synthetic UN list", "source_url": "https://lists.example.org/un.sc", "published_on": "2026-11-01",
			"file_sha256": strings.Repeat("4f", 32), "entry_count": 1, "entries": []any{map[string]any{"entry_id": "QDe.001", "primary_name": "Synthetic Trading",
				"entity_type": "entity"}}}, map[string]any{"source_name": "Another list"}, "un.sc:2026-11-01", false},
	} {
		t.Run(c.command, func(t *testing.T) {
			route := "/api/brant/v1/" + c.bc + "/commands/" + c.command
			envelope := func(key string, change map[string]any) map[string]any {
				args := maps.Clone(c.args)
				maps.Copy(args, change)
				return map[string]any{"contract": c.contract, "command": c.command, "idempotency_key": key, "args": args}
			}
			audited := func(outcome string) int {
				return w.count("company.A", c.ledger+".audit_event WHERE command = 'action.reconcile' AND outcome = '"+outcome+"'")
			}
			answers, refusals := audited("read"), audited("rejected")
			sent := envelope("lost."+c.object[:3], nil)
			status, before := clerk.do("POST", route+"/reconcile", sent)
			if status != http.StatusOK || before["state"] != "not_committed" || before["action_id"] != nil || before["object_id"] != nil || before["receipt"] != nil {
				t.Fatalf("before it was sent: %d %v", status, before)
			}
			rows := w.count("company.A", c.ledger+".action_result")
			status, answer := clerk.do("POST", route, sent)
			if status != http.StatusOK || answer["object_id"] != c.object || answer["replayed"] != false {
				t.Fatalf("the command: %d %v", status, answer)
			}
			for who, person := range map[string]*client{"the sender": clerk, "a reader": reader} {
				status, got := person.do("POST", route+"/reconcile", sent)
				receipt, _ := got["receipt"].(map[string]any)
				if status != http.StatusOK || got["state"] != "committed" || got["action_id"] != answer["action_id"] || got["object_id"] != c.object ||
					!maps.Equal(receipt, answer) {
					t.Fatalf("%s: %d %v, the command answered %v", who, status, got, answer)
				}
			}
			status, got := reader.do("POST", route+"/reconcile", envelope(sent["idempotency_key"].(string), c.change))
			if status != http.StatusOK || got["state"] != "payload_conflict" || got["action_id"] != answer["action_id"] || got["object_id"] != c.object || got["receipt"] != nil {
				t.Fatalf("another request under the key: %d %v", status, got)
			}
			if status, got = reader.do("POST", route+"/reconcile", envelope("never.sent", nil)); status != http.StatusOK || got["state"] != "not_committed" {
				t.Fatalf("a key nothing used: %d %v", status, got)
			}
			if now := w.count("company.A", c.ledger+".action_result"); now != rows+1 {
				t.Fatalf("the ledger grew by %d rows, the command is one", now-rows)
			}
			status, got = newcomer.do("POST", route+"/reconcile", sent)
			switch {
			case c.owned && (status != http.StatusNotFound || got["code"] != kernel.CodeNotFound):
				t.Fatalf("another owner's object: %d %v", status, got)
			case !c.owned && (status != http.StatusOK || got["state"] != "committed"):
				t.Fatalf("an object of the company: %d %v", status, got)
			}
			if status, got = visitor.do("POST", route+"/reconcile", sent); status != http.StatusForbidden || got["code"] != kernel.CodePermissionDenied {
				t.Fatalf("without the read permission: %d %v", status, got)
			}
			if status, got = agent.do("POST", route+"/reconcile", sent); status != http.StatusForbidden || got["code"] != kernel.CodePermissionDenied {
				t.Fatalf("an AI actor: %d %v", status, got)
			}
			// Six people's questions reached the context and were answered, the newcomer's only about an
			// object of the company; the AI actor's never reached it.
			wantAnswers, wantRefusals := 6, 1
			if c.owned {
				wantAnswers, wantRefusals = 5, 2
			}
			if a, r := audited("read")-answers, audited("rejected")-refusals; a != wantAnswers || r != wantRefusals {
				t.Fatalf("the audit trail has %d answers and %d refusals, want %d and %d", a, r, wantAnswers, wantRefusals)
			}
		})
	}
}

// Which bank accounts a person sees is decided by GetConfig (a party's account is hidden from a
// reader whose data scope is narrower than the company), not by the ledger. So a reconciliation whose
// key committed another request about a bank account says that much and does not name the account,
// while the person who sent the request itself gets their receipt.
func TestReconcileDoesNotNameABankAccount(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	win := newWindow()
	w.currency(editor, reviewer, "CNY", win)
	save := polapi.SaveDraft{IdempotencyKey: "k.bank", Kind: polapi.KindBankAccount, ConfigID: "bank.hidden", ValidFrom: kernel.FormatTimestamp(win.from),
		Data: bankData(polapi.OwnerParty, "supplier.1", "1234567890")}
	r, err := w.c.POL.SaveDraft(editor, save)
	w.must(err)
	guess := save
	guess.ConfigID = "bank.other"
	reader := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "newcomer"), Permissions: []string{"pol.read"}, DataScope: "own"})
	if _, err = w.c.POL.GetConfig(reader, polapi.KindBankAccount, "bank.hidden"); code(err) != kernel.CodeNotFound {
		t.Fatalf("the reader sees the account: %v", err)
	}
	got, err := w.c.POL.Reconcile(reader, guess)
	w.must(err)
	if got != (polapi.Reconciliation{State: kernel.ReconcilePayloadConflict}) {
		t.Fatalf("another request under the key: %+v", got)
	}
	got, err = w.c.POL.Reconcile(editor, save)
	w.must(err)
	if got.State != kernel.ReconcileCommitted || got.ActionID != r.ActionID || got.ObjectID != "bank_account:bank.hidden" || got.Receipt == nil || *got.Receipt != r {
		t.Fatalf("the request itself: %+v, the command answered %+v", got, r)
	}
}
