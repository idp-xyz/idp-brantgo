//go:build integration

package bootstrap_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-bento-go/eventing"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The platform's own lists over HTTP (S7-06): the accounts and roles of a company for who holds auth.read, and the dead
// letters for who may replay them, recorded in the platform's own audit trail (GET /auth/audit).

const (
	accountList = apiRoot + "/auth/accounts"
	roleList    = apiRoot + "/auth/roles"
	letterList  = apiRoot + "/msg/dead_letters"
)

// texts are the strings of a JSON array.
func texts(v any) []string {
	list, _ := v.([]any)
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = s.(string)
	}
	return out
}

func TestAccountAndRoleLists(t *testing.T) {
	w := newWorld(t)
	scope := w.scope("company.A")
	_, err := w.platform.DefineRole(context.Background(), scope, "front.office", "前台", []string{"sales_clerk", "merchandiser"})
	w.must(err)
	w.assign("buyer.1", "purchaser")
	w.assign("buyer.1", "purchaser", "documentation")
	w.assign("buyer.1", "purchaser")
	w.must(w.platform.NameFor(context.Background(), string(scope.Tenant), string(scope.Company), "buyer.1", "测试采购"))
	w.assign("front.1", "front.office", "documentation")
	w.assign("gone.1", "purchaser")
	w.provision(bootstrap.Grant{Scope: scope, Actor: actorRef("ai", "agent.1"), Permissions: []string{"ai.read", "auth.read"}, DataScope: "team", Team: "east"})
	w.provision(bootstrap.Grant{Scope: scope, Actor: actorRef("system", "system:inbox.pur.order"), Permissions: []string{"auth.read"}, DataScope: "company"})
	db, closeDB := w.helperDB()
	defer closeDB()
	w.must(bento.ScopeTransactor{DB: db, Scope: scope}.WithinTransaction(context.Background(), func(ctx context.Context) error {
		exec, err := db.RequireExecutor(ctx)
		if err == nil {
			_, err = authorization.Grants{}.Revoke(ctx, exec, scope, "gone.1", time.Now())
		}
		return err
	}))

	l := newListProof(t, w, "east", "acc.own", "acc.mate", "auth.read")
	// An account has no owner: every reader of the company sees each of them, and another company its own only.
	for _, name := range []string{"another company", "another tenant"} {
		status, body := l.others[name].do(http.MethodGet, accountList, nil)
		if rows, _ := body["accounts"].([]any); status != http.StatusOK || len(rows) != 1 || !reflect.DeepEqual(rows[0].(row)["actor"], row{"kind": "human", "id": "proof.reader"}) {
			t.Errorf("%s is listed %d %v", name, status, body)
		}
		if status, body = l.others[name].do(http.MethodGet, roleList, nil); status != http.StatusOK || body["company_roles"] != nil || body["templates"] == nil {
			t.Errorf("%s reads the roles %d %v", name, status, body["company_roles"])
		}
		delete(l.others, name)
	}
	everyone := func(row) bool { return true }
	actor := func(r row) string { return r["actor"].(row)["id"].(string) }
	kind := func(k string) func(row) bool { return func(r row) bool { return r["actor"].(row)["kind"] == k } }
	holds := func(code string) func(row) bool {
		return func(r row) bool {
			roles, _ := r["roles"].([]any)
			return slices.ContainsFunc(roles, func(v any) bool { return v.(row)["code"] == code })
		}
	}
	l.prove(t, provedList{route: accountList, rows: "accounts", id: actor, at: "changed_at", command: "auth/auth.account.list",
		sees: map[string]func(row) bool{"own": everyone, "team": everyone, "no data": everyone},
		filters: map[string]func(row) bool{"kind=human": kind("human"), "kind=ai": kind("ai"), "kind=system": kind("system"), "active=false": is("active", false),
			"active=true": is("active", true), "role=documentation": holds("documentation"), "role=front.office": holds("front.office"),
			"role=purchaser&active=true": func(r row) bool { return actor(r) == "buyer.1" }, "q=BUYER": func(r row) bool { return actor(r) == "buyer.1" }}})

	// Each person's row is what the person reads of itself; an account taken away reads nothing and stays listed as it was.
	account := func(id string) row {
		return oneOf(l.reader, accountList, "accounts", func(r row) bool { return actor(r) == id })
	}
	for _, id := range []string{"buyer.1", "front.1", "acc.own", "acc.mate", "gone.1"} {
		c := &client{t: t, base: l.base, token: l.is.token(string(scope.Tenant), string(scope.Company), id, "human")}
		status, own := c.do(http.MethodGet, apiRoot+"/auth/permissions", nil)
		r := account(id)
		if id == "gone.1" {
			if status != http.StatusForbidden || r["active"] != false || !slices.Contains(texts(r["permissions"]), "sku.save_draft") {
				t.Errorf("gone.1 reads %d %v of itself and is listed %v", status, own, r)
			}
			continue
		}
		if status != http.StatusOK || !reflect.DeepEqual(own["actor"], r["actor"]) || own["data_scope"] != r["data_scope"] || own["team"] != r["team"] ||
			!reflect.DeepEqual(own["permissions"], r["permissions"]) || r["active"] != true {
			t.Errorf("%s reads %v of itself and is listed %v", id, own, r)
		}
	}
	purchaser, _ := authorization.TemplateByCode("purchaser")
	roles, _ := account("buyer.1")["roles"].([]any)
	if len(roles) != 1 || roles[0].(row)["code"] != "purchaser" || roles[0].(row)["name"] != purchaser.Name ||
		roles[0].(row)["since"].(string) >= account("buyer.1")["changed_at"].(string) {
		t.Errorf("buyer.1 holds %v: only what it holds now, since it was first given", roles)
	}
	if roles, _ = account("front.1")["roles"].([]any); len(roles) != 2 || roles[0].(row)["code"] != "documentation" || roles[1].(row)["name"] != "前台" {
		t.Errorf("front.1 holds %v", roles)
	}

	// One account by its ID is the row the list shows, for a person, an agent and an account taken away; one of another
	// company is none here.
	for _, id := range []string{"buyer.1", "front.1", "gone.1", "agent.1", "system:inbox.pur.order"} {
		single := l.probe.get(accountList+"/{id}", accountList+"/"+id)
		delete(single, "ok")
		if !reflect.DeepEqual(single, account(id)) {
			t.Errorf("%s is read %v and listed %v", id, single, account(id))
		}
	}
	w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: actorRef("human", "acc.other"), Permissions: []string{"auth.read"}, DataScope: "company"})
	for _, id := range []string{"acc.other", "nobody"} {
		if status, body := l.reader.do(http.MethodGet, accountList+"/"+id, nil); status != http.StatusNotFound || body["code"] != kernel.CodeNotFound {
			t.Errorf("%s: %d %v", id, status, body)
		}
	}
	if l.recorded("auth/auth.account.get", "read") != 5 || l.recorded("auth/auth.account.get", "rejected") != 2 {
		t.Errorf("the reads of single accounts are recorded %d times and refused %d", l.recorded("auth/auth.account.get", "read"), l.recorded("auth/auth.account.get", "rejected"))
	}

	// The roles: every template as the product ships it, the company's own with what its templates give together.
	l.unpaged(t, roleList, "auth/auth.role.list", nil, "")
	_, body := l.reader.do(http.MethodGet, roleList, nil)
	var codes []string
	for _, v := range body["templates"].([]any) {
		r := v.(row)
		tpl, ok := authorization.TemplateByCode(r["code"].(string))
		if !ok || r["name"] != tpl.Name || r["duties"] != tpl.Duties || !slices.Equal(texts(r["permissions"]), tpl.Permissions) {
			t.Errorf("template %v", r)
		}
		codes = append(codes, tpl.Code)
	}
	if len(codes) != len(authorization.Templates()) || !slices.IsSorted(codes) {
		t.Errorf("templates %v", codes)
	}
	together := slices.Compact(slices.Sorted(slices.Values(slices.Concat(templatePermissions(t, "sales_clerk"), templatePermissions(t, "merchandiser")))))
	own := body["company_roles"].([]any)
	front := own[0].(row)
	if len(own) != 1 || front["code"] != "front.office" || front["name"] != "前台" || !slices.Equal(texts(front["templates"]), []string{"merchandiser", "sales_clerk"}) ||
		!slices.Equal(texts(front["permissions"]), together) {
		t.Errorf("company roles %v", own)
	}
	forbidden := authorization.ForbiddenCombinations()
	pairs := body["forbidden_combinations"].([]any)
	if len(pairs) != len(forbidden) {
		t.Fatalf("%d forbidden combinations, want %d", len(pairs), len(forbidden))
	}
	for i, f := range forbidden {
		if p := pairs[i].(row); !slices.Equal(texts(p["templates"]), []string{f.A, f.B}) || p["rule"] != f.Rule {
			t.Errorf("forbidden combination %v, want %+v", p, f)
		}
	}

	// Without auth.read, and for an agent or a system actor whatever it holds, nothing is read and no permission named.
	refused := map[string]*client{
		"no auth.read": l.caller(scope, "acc.none", "company", "", []string{"ai.audit", "pol.read"}),
		"an AI agent":  {t: t, base: l.base, token: l.is.token(string(scope.Tenant), string(scope.Company), "agent.1", "ai")},
		"a system":     {t: t, base: l.base, token: l.is.token(string(scope.Tenant), string(scope.Company), "system:inbox.pur.order", "system")},
	}
	for name, c := range refused {
		for _, path := range []string{accountList, accountList + "/buyer.1", roleList, apiRoot + "/auth/audit"} {
			status, body := c.do(http.MethodGet, path, nil)
			raw, _ := json.Marshal(body)
			if status != http.StatusForbidden || body["code"] != kernel.CodePermissionDenied || strings.Contains(string(raw), "auth.read") {
				t.Errorf("GET %s answers %s %d %s", path, name, status, raw)
			}
		}
	}
	// The trail holds who asked and was refused.
	_, body = l.reader.do(http.MethodGet, apiRoot+"/auth/audit?actor_id=acc.none", nil)
	entries := body["entries"].([]any)
	if len(entries) != 3 || entries[0].(row)["command"] != "auth.role.list" || entries[1].(row)["command"] != "auth.account.get" ||
		entries[1].(row)["object_id"] != "buyer.1" || entries[2].(row)["command"] != "auth.account.list" ||
		entries[2].(row)["outcome"] != "rejected" || entries[2].(row)["code"] != kernel.CodePermissionDenied {
		t.Errorf("the trail of acc.none %v", entries)
	}
}

func TestDeadLetterList(t *testing.T) {
	w := newWorld(t)
	scope := w.scope("company.A")
	db, closeDB := w.helperDB()
	defer closeDB()
	const secret = "agreed at 12.40 with Ada"
	at := kernel.Instant(time.Now()).Add(-time.Hour)
	bury := func(id, source, eventType, subject string, deadAt time.Time, critical bool) {
		t.Helper()
		letter := messaging.DeadLetter{Scope: scope, Source: source, EventID: eventing.EventID(id), Attempt: 9, Failures: 8, Code: messaging.FailurePublishFailed,
			LastError: "consumer brant.pur.order: " + secret, Critical: critical, DeadAt: deadAt,
			Envelope: eventing.Envelope{SpecVersion: eventing.SpecVersionV1, ID: eventing.EventID(id), Source: source, Type: eventing.EventType(eventType), Version: 1,
				Scope: scope.String(), Subject: subject, PartitionKey: scope.String() + "/" + subject, OccurredAt: at, RecordedAt: at, CorrelationID: "cor.1",
				ContentType: eventing.JSONContentType, Payload: json.RawMessage(`{"note":"` + secret + `"}`)}}
		w.must(messaging.DeadLetterStore{DB: db}.Bury(context.Background(), letter, func(context.Context) error { return nil }))
	}
	bury("evt.1", "idp-brant.trd", "idp-brant.trd.order_activated.v1", "order.1", at, true)
	bury("evt.2", "idp-brant.trd", "idp-brant.trd.order_amendment_applied.v1", "order.1", at, false)
	bury("evt.3", "idp-brant.ful", "idp-brant.ful.shipment_confirmed.v1", "shipment.1", at.Add(time.Minute), false)
	bury("evt.4", "idp-brant.trd", "idp-brant.trd.order_activated.v1", "order.2", at.Add(2*time.Minute), true)

	// The sink takes evt.3 and refuses evt.2: one replay succeeds and one fails.
	sink := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var e eventing.Envelope
		if json.NewDecoder(r.Body).Decode(&e) != nil || e.ID == "evt.2" {
			rw.WriteHeader(http.StatusInternalServerError)
			return
		}
		rw.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(sink.Close)
	l := newListProof(t, w, "east", "let.own", "let.mate", "dead_letter.replay", "auth.read")
	handler, err := w.platform.API(bootstrap.APIConfig{Issuer: l.is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true, ReplaySinkURL: sink.URL,
		ReplayPublishTimeout: 5 * time.Second})
	w.must(err)
	operator := &client{t: t, base: newHTTP(t, handler), token: l.reader.token}
	replay := func(r row) (int, map[string]any) {
		return operator.do(http.MethodPost, letterList+"/"+r["source"].(string)+"/"+r["event_id"].(string)+"/replay", nil)
	}
	letter := func(query, id string) row {
		t.Helper()
		return oneOf(l.reader, letterList+"?limit=200"+query, "dead_letters", is("event_id", id))
	}
	if status, body := replay(letter("", "evt.3")); status != http.StatusOK {
		t.Fatalf("replay evt.3: %d %v", status, body)
	}
	if status, body := replay(letter("", "evt.2")); status == http.StatusOK {
		t.Fatalf("replay evt.2: %d %v", status, body)
	}

	everyone := func(row) bool { return true }
	l.prove(t, provedList{route: letterList, rows: "dead_letters", id: by("event_id"), at: "dead_at", command: "auth/dead_letter.list",
		sees:    map[string]func(row) bool{"own": everyone, "team": everyone, "no data": everyone},
		filters: map[string]func(row) bool{"type=idp-brant.trd.order_activated.v1": is("event_type", "idp-brant.trd.order_activated.v1")},
		apart: map[string][]string{"replayed=true": {"evt.3"}, "source=idp-brant.ful": nil, "source=idp-brant.ful&replayed=true": {"evt.3"},
			"source=idp-brant.trd&type=idp-brant.trd.order_amendment_applied.v1": {"evt.2"}}})

	if r := letter("", "evt.2"); r["state"] != "dead" || r["replay_attempts"] != 1.0 || r["last_replay_at"] == nil || r["replayed_at"] != nil ||
		r["subject"] != "order.1" || r["failure_code"] != "publish.failed" || r["attempts"] != 9.0 || r["failures"] != 8.0 || r["critical"] != false {
		t.Errorf("evt.2 is listed %v", r)
	}
	if r := letter("&replayed=true", "evt.3"); r["state"] != "replayed" || r["replay_attempts"] != 1.0 || r["replayed_at"] != r["last_replay_at"] ||
		!reflect.DeepEqual(r["replayed_by"], row{"kind": "human", "id": "proof.reader"}) {
		t.Errorf("evt.3 is listed %v", r)
	} else if status, body := replay(r); status != http.StatusUnprocessableEntity || body["code"] != kernel.CodeInvalidState {
		t.Errorf("a letter replayed twice: %d %v", status, body)
	}
	for _, query := range []string{"", "?replayed=true"} {
		_, body := l.reader.do(http.MethodGet, letterList+query, nil)
		if raw, _ := json.Marshal(body); strings.Contains(string(raw), secret) || strings.Contains(string(raw), "consumer") {
			t.Errorf("the list shows what an event says: %s", raw)
		}
	}
	// Whoever may not replay is not shown the letters, auth.read or not.
	reader := l.caller(scope, "let.reader", "company", "", []string{"auth.read"})
	if status, body := reader.do(http.MethodGet, letterList, nil); status != http.StatusForbidden || body["code"] != kernel.CodePermissionDenied {
		t.Errorf("without dead_letter.replay: %d %v", status, body)
	}
}
