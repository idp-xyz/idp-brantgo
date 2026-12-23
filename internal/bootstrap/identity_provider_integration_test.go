//go:build integration

package bootstrap_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4/jwt"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
)

// What an identity provider's tokens and the operator's brant-admin do to a person's access (S8-03). The same is shown
// against a real Keycloak by make oidc-drill.

const (
	ownGrant  = apiRoot + "/auth/permissions"
	nameList  = apiRoot + "/auth/names"
	sourceOne = apiRoot + "/evd/sources/source.1"
)

// api serves the platform behind is, with the claims a deployment names.
func (w *world) api(is *issuer, claims bootstrap.ClaimNames) string {
	w.t.Helper()
	handler, err := w.platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true, Claims: claims})
	w.must(err)
	srv := httptest.NewServer(handler)
	w.t.Cleanup(srv.Close)
	return srv.URL
}

// A company whose provider gives a random sub names its people by a claim of its own: that claim is the actor, and a
// token without it is refused although it has a sub.
func TestActorComesFromTheConfiguredClaim(t *testing.T) {
	w := newWorld(t)
	is := newIssuer(t)
	base := w.api(is, bootstrap.ClaimNames{Actor: "staff_code", Tenant: "tid"})
	w.actor("sales.1", "source.register", "evd.read")
	mint := func(claims map[string]any) *client {
		now := time.Now()
		raw, err := jwt.Signed(is.signer).Claims(jwt.Claims{Issuer: is.srv.URL, Subject: "0d9f6c1e-7a54-4d0b-8f5e-2f1f6f0c9a11", Audience: jwt.Audience{"brant-api"},
			Expiry: jwt.NewNumericDate(now.Add(5 * time.Minute)), IssuedAt: jwt.NewNumericDate(now)}).Claims(claims).Serialize()
		w.must(err)
		return &client{t: t, base: base, token: raw}
	}
	person := mint(map[string]any{"staff_code": "sales.1", "tid": w.tenant, "brant_company": "company.A", "brant_actor_kind": "human"})
	person.command("evd", "brant.evd/0.1.0", "source.register", map[string]any{"id": "source.1", "source_kind": "manual_text", "content_text": "claim"})
	if status, own := person.do(http.MethodGet, ownGrant, nil); status != http.StatusOK || !reflect.DeepEqual(own["actor"], row{"kind": "human", "id": "sales.1"}) {
		t.Errorf("the caller is %d %v, want the staff code", status, own["actor"])
	}
	if got := w.scalar("company.A", `SELECT DISTINCT actor_id FROM brant_evd.audit_event`); got != "sales.1" {
		t.Errorf("the audit trail names %q", got)
	}
	without := mint(map[string]any{"tid": w.tenant, "brant_company": "company.A", "brant_actor_kind": "human"})
	if status, out := without.do(http.MethodGet, ownGrant, nil); status != http.StatusUnauthorized || out["code"] != "UNAUTHENTICATED" {
		t.Errorf("a token without the staff code: %d %v", status, out)
	}
}

// The operator closes an account: the next request is refused although the token has minutes to live, whether it reads
// or commands, and another company of the same person is not touched. Opening it again needs no new token.
func TestRevokedAccountStopsAtOnce(t *testing.T) {
	w := newWorld(t)
	is := newIssuer(t)
	base := w.api(is, bootstrap.ClaimNames{})
	ctx := context.Background()
	for _, company := range []string{"company.A", "company.B"} {
		w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: actorRef("human", "leaver.1"), Permissions: []string{"source.register", "evd.read"}, DataScope: "company"})
	}
	in := func(company string) *client {
		return &client{t: t, base: base, token: is.token(w.tenant, company, "leaver.1", "human")}
	}
	here, there := in("company.A"), in("company.B")
	register := map[string]any{"id": "source.1", "source_kind": "manual_text", "content_text": "before"}
	here.command("evd", "brant.evd/0.1.0", "source.register", register)
	before := w.scalar("company.A", `SELECT authority_epoch::text FROM brant_auth.authority_scope`)

	if _, err := w.platform.RevokeFor(ctx, w.tenant, "company.A", "leaver.l"); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("a mistyped account is revoked without a word: %v", err)
	}
	epoch, err := w.platform.RevokeFor(ctx, w.tenant, "company.A", "leaver.1")
	w.must(err)
	if fmt.Sprint(epoch) == before {
		t.Errorf("the authority epoch stays %s", before)
	}
	again, err := w.platform.RevokeFor(ctx, w.tenant, "company.A", "leaver.1")
	w.must(err)
	if again != epoch {
		t.Errorf("closing a closed account moves the epoch from %d to %d", epoch, again)
	}
	for _, path := range []string{sourceOne, ownGrant, nameList} {
		if status, out := here.do(http.MethodGet, path, nil); status != http.StatusForbidden || out["code"] != "PERMISSION_DENIED" {
			t.Errorf("GET %s after the account was closed: %d %v", path, status, out)
		}
	}
	if status, out := here.try("evd", "brant.evd/0.1.0", "source.register", map[string]any{"id": "source.2", "source_kind": "manual_text", "content_text": "after"}); status != http.StatusForbidden {
		t.Errorf("a command after the account was closed: %d %v", status, out)
	}
	there.command("evd", "brant.evd/0.1.0", "source.register", register)

	w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "leaver.1"), Permissions: []string{"evd.read"}})
	if status, out := here.do(http.MethodGet, sourceOne, nil); status != http.StatusOK {
		t.Errorf("the account is open again: %d %v", status, out)
	}
}

// The name colleagues know a person by: written by the operator, read by the people of the company and by nobody else,
// kept when the account is closed, taken away with an empty one, and no change of anybody's authority.
func TestAccountNames(t *testing.T) {
	w := newWorld(t)
	is := newIssuer(t)
	base := w.api(is, bootstrap.ClaimNames{})
	ctx := context.Background()
	name := func(company, actor, name string) error {
		return w.platform.NameFor(ctx, w.tenant, company, actor, name)
	}
	w.actor("zhang.san")
	w.actor("li.si", "auth.read")
	w.actor("no.name")
	w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: actorRef("human", "zhang.san")})
	w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.1"), Permissions: []string{"auth.read"}})
	w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("system", "erp.sync")})
	epoch := w.scalar("company.A", `SELECT authority_epoch::text FROM brant_auth.authority_scope`)
	w.must(errors.Join(name("company.A", "zhang.san", "测试甲"), name("company.A", "li.si", "测试乙"), name("company.B", "zhang.san", "测试甲（分公司）")))

	as := func(company, actor, kind string) *client {
		return &client{t: t, base: base, token: is.token(w.tenant, company, actor, kind)}
	}
	names := func(c *client) string {
		t.Helper()
		status, out := c.do(http.MethodGet, nameList, nil)
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d %v", nameList, status, out)
		}
		var said []string
		rows, _ := out["names"].([]any)
		for _, r := range rows {
			said = append(said, r.(row)["actor"].(row)["id"].(string)+"="+r.(row)["name"].(string))
		}
		return strings.Join(said, " ")
	}
	if got := names(as("company.A", "no.name", "human")); got != "li.si=测试乙 zhang.san=测试甲" {
		t.Errorf("a person without any permission reads %q", got)
	}
	if got := names(as("company.B", "zhang.san", "human")); got != "zhang.san=测试甲（分公司）" {
		t.Errorf("another company reads %q", got)
	}
	for _, c := range []*client{as("company.A", "agent.1", "ai"), as("company.A", "erp.sync", "system"), as("company.A", "nobody", "human"), as("company.B", "li.si", "human")} {
		if status, out := c.do(http.MethodGet, nameList, nil); status != http.StatusForbidden {
			t.Errorf("who is no person of the company reads %d %v", status, out)
		}
	}
	if status, _ := as("company.A", "li.si", "human").do(http.MethodGet, nameList+"?actor_id=zhang.san", nil); status != http.StatusUnprocessableEntity {
		t.Errorf("the read takes no parameter: %d", status)
	}
	reader := as("company.A", "li.si", "human")
	account := func(q string) row {
		return oneOf(reader, accountList+q, "accounts", func(r row) bool { return r["actor"].(row)["id"] == "zhang.san" })
	}
	if got := account("?q=测试甲")["name"]; got != "测试甲" {
		t.Errorf("the account found by its name is called %v", got)
	}

	// A closed account keeps its name, and naming it does not open it.
	_, err := w.platform.RevokeFor(ctx, w.tenant, "company.A", "zhang.san")
	w.must(errors.Join(err, name("company.A", "zhang.san", "测试甲（已离职）")))
	if got := names(reader); got != "li.si=测试乙 zhang.san=测试甲（已离职）" || account("")["active"] != false {
		t.Errorf("after the account was closed: %q, active %v", got, account("")["active"])
	}
	w.must(name("company.A", "zhang.san", ""))
	if got := names(reader); got != "li.si=测试乙" {
		t.Errorf("after the name was taken away: %q", got)
	}
	if got := w.scalar("company.A", `SELECT authority_epoch::text FROM brant_auth.authority_scope`); got == epoch {
		t.Errorf("closing the account moves the epoch %s", got)
	} else if closed := fmt.Sprint(mustInt(t, epoch) + 1); got != closed {
		t.Errorf("the epoch is %s after one closing, want %s: a name is no authority", got, closed)
	}
	for _, bad := range []string{" 甲", "甲\n乙", strings.Repeat("名", authorization.MaxDisplayName+1), "\xff"} {
		if err = name("company.A", "li.si", bad); !errors.Is(err, authorization.ErrInvalidPolicy) || strings.Contains(err.Error(), "名") {
			t.Errorf("name %q: %v", bad, err)
		}
	}
	if err = name("company.A", "li.shi", "测试"); !errors.Is(err, authorization.ErrForbidden) {
		t.Errorf("a mistyped account is named without a word: %v", err)
	}
}
