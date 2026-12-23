//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// config.list (S7-06 read models): a page of the configurations of one kind, most recently
// changed first, each with its latest revision's status and its active revision, never a body.
// A refused query is audited.
func TestConfigListReturnsOneKindWithoutBodies(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	win := newWindow()
	w.currency(editor, reviewer, "USD", win)
	w.currency(editor, reviewer, "EUR", win)
	w.configure(editor, reviewer, polapi.KindCurrency, "CNY", 0, win.from, time.Time{}, currencyData("CNY", 2, "CNY"), false) // a draft, never published
	w.tax(editor, reviewer, polapi.RecoveryNonrecoverable, "tax.a", win)
	inB := func(id string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: allPermissions, DataScope: "company"})
	}
	outside := inB("pol.outside")
	w.source(outside, "evidence", "另一家公司的依据")
	w.currency(outside, inB("pol.outside.reviewer"), "JPY", win)

	list := func(ctx context.Context, q polapi.ConfigQuery) []string {
		t.Helper()
		p, err := w.c.POL.ListConfigs(ctx, q)
		w.must(err)
		ids := []string{}
		for _, c := range p.Configs {
			ids = append(ids, c.ConfigID)
		}
		return ids
	}
	if got := list(editor, polapi.ConfigQuery{Kind: polapi.KindCurrency}); !slices.Equal(got, []string{"CNY", "EUR", "USD"}) {
		t.Fatalf("currencies %v", got)
	}
	if got := list(editor, polapi.ConfigQuery{Kind: polapi.KindCurrency, Active: true}); !slices.Equal(got, []string{"EUR", "USD"}) {
		t.Fatalf("active currencies %v", got)
	}
	if got := list(editor, polapi.ConfigQuery{Kind: polapi.KindCurrency, Search: "us"}); !slices.Equal(got, []string{"USD"}) {
		t.Fatalf("search %v", got)
	}
	if got := list(editor, polapi.ConfigQuery{Kind: polapi.KindTaxProfile, Search: "%"}); len(got) != 0 {
		t.Fatalf("a percent sign matched %v", got)
	}
	if got := list(editor, polapi.ConfigQuery{Kind: polapi.KindUnit}); len(got) != 0 {
		t.Fatalf("units %v", got)
	}
	if got := list(outside, polapi.ConfigQuery{Kind: polapi.KindCurrency}); !slices.Equal(got, []string{"JPY"}) {
		t.Fatalf("another company lists %v", got)
	}

	page, err := w.c.POL.ListConfigs(editor, polapi.ConfigQuery{Kind: polapi.KindCurrency, Limit: 2})
	w.must(err)
	draft, eur := page.Configs[0], page.Configs[1]
	if page.Kind != polapi.KindCurrency || page.Next == "" || draft.Status != polapi.StatusWorking || draft.ActiveRevision != 0 || !draft.ValidFrom.IsZero() ||
		eur.Status != polapi.StatusActive || eur.ActiveRevision != 1 || eur.LastRevision != 1 || eur.RootVersion != 2 || !eur.ValidFrom.Equal(win.from) || !eur.ValidUntil.IsZero() {
		t.Fatalf("page %+v", page)
	}
	if got := list(editor, polapi.ConfigQuery{Kind: polapi.KindCurrency, Limit: 2, After: page.Next}); !slices.Equal(got, []string{"USD"}) {
		t.Fatalf("second page %v", got)
	}
	tax, err := w.c.POL.ListConfigs(editor, polapi.ConfigQuery{Kind: polapi.KindTaxProfile})
	w.must(err)
	if c := tax.Configs[0]; len(tax.Configs) != 1 || !c.ValidUntil.Equal(win.until) {
		t.Fatalf("tax profiles %+v", tax)
	}

	// Refusals.
	for _, bad := range []polapi.ConfigQuery{{Kind: "colour"}, {}, {Kind: polapi.KindCurrency, Search: " "}, {Kind: polapi.KindCurrency, After: "x"},
		{Kind: polapi.KindCurrency, Limit: kernel.MaxListPage + 1}} {
		_, err = w.c.POL.ListConfigs(editor, bad)
		w.want(err, kernel.CodeSchemaInvalid)
	}
	_, err = w.c.POL.ListConfigs(w.actor("pol.none"), polapi.ConfigQuery{Kind: polapi.KindCurrency})
	w.want(err, kernel.CodePermissionDenied)
	trail, err := w.c.POL.Audit(editor)
	w.must(err)
	refused := 0
	for _, e := range trail {
		if e.Command == "config.list" && e.Outcome != "" && (e.Code == kernel.CodeSchemaInvalid || e.Code == kernel.CodePermissionDenied) {
			refused++
		}
	}
	if refused < 5 {
		t.Fatalf("%d refused config.list entries in the audit trail", refused)
	}
}

// The list of bank accounts follows the read rules of the read by ID: for each reader it holds exactly the accounts that
// read answers, each with the number as that read shows it, a page at a time too; what the reader does not see leaves no
// trace. An account shows its active revision, not the draft that is to change it, and says which revision it shows when
// the reader sees another than the active one.
func TestBankAccountsAreListedAsTheirReadShowsThem(t *testing.T) {
	const api = "/api/brant/v1/pol/configs/{kind}"
	w := newWorld(t)
	editor, reviewer := w.polActors()
	win := newWindow()
	w.currency(editor, reviewer, "CNY", win)
	account := func(id string, expected int64, owner, ownerID, number string, publish bool) {
		d := bankData(owner, ownerID, number)
		if id == "moved" { // what a payer abroad needs, which nobody sees masked
			d.BankAccount.HolderName, d.BankAccount.BankAddress, d.BankAccount.BIC = "SYNTHETIC EXPORTER CO., LTD.", "1 Synthetic Road", "SYNTCNSHXXX"
			d.BankAccount.IntermediaryBankName, d.BankAccount.IntermediaryBIC = "SYNTHETIC BANK, NEW YORK", "SYNTUS33"
		}
		w.configure(editor, reviewer, polapi.KindBankAccount, id, expected, win.from, win.until, d, publish)
	}
	account("own", 0, polapi.OwnerCompany, "company.A", "OWN-0001-1111", true)
	account("own", 2, polapi.OwnerCompany, "company.A", "OWN-0001-2222", false) // the draft of a second revision
	account("own.draft", 0, polapi.OwnerCompany, "company.A", "OWN-0002-1111", false)
	account("customers", 0, polapi.OwnerParty, "customer", "CUST-0001-1111", true)
	account("customers.draft", 0, polapi.OwnerParty, "customer", "CUST-0002-1111", false)
	account("moved", 0, polapi.OwnerCompany, "company.A", "MOVED-0001-1111", true)
	account("moved", 2, polapi.OwnerParty, "customer", "MOVED-0001-2222", true)  // now a party's
	all := []string{"moved", "customers.draft", "customers", "own.draft", "own"} // the last changed first

	who := func(kind, id, scope string, permissions ...string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef(kind, id), Permissions: permissions, DataScope: authorization.DataScope(scope), Team: "trade"})
	}
	for name, reader := range map[string]struct {
		ctx    context.Context
		ids    []string
		number map[string]string // of the revision shown
		moved  int64
	}{
		"the company, with the sensitive grant": {who("human", "treasurer", "company", "pol.read", "pol.read_sensitive"), all,
			map[string]string{"own": "OWN-0001-1111", "moved": "MOVED-0001-2222", "customers": "CUST-0001-1111", "own.draft": "OWN-0002-1111", "customers.draft": "CUST-0002-1111"}, 2},
		"the company, without it": {who("human", "clerk", "company", "pol.read"), all,
			map[string]string{"own": "*********1111", "moved": "***********2222", "customers": "**********1111", "own.draft": "*********1111", "customers.draft": "**********1111"}, 2},
		"a team, with it": {who("human", "seller", "team", "pol.read", "pol.read_sensitive"), []string{"moved", "own.draft", "own"},
			map[string]string{"own": "OWN-0001-1111", "moved": "MOVED-0001-1111", "own.draft": "OWN-0002-1111"}, 1},
		"an agent": {who("ai", "agent", "company", "pol.read", "pol.read_sensitive"), all,
			map[string]string{"own": "*********1111", "moved": "***********2222", "customers": "**********1111", "own.draft": "*********1111", "customers.draft": "**********1111"}, 2},
	} {
		var listed []polapi.ConfigSummary
		for q := (polapi.ConfigQuery{Kind: polapi.KindBankAccount, Limit: 1}); ; {
			page, err := w.c.POL.ListConfigs(reader.ctx, q)
			w.must(err)
			listed = append(listed, page.Configs...)
			if q.After = page.Next; q.After == "" {
				break
			}
		}
		ids := []string{}
		for _, c := range listed {
			ids = append(ids, c.ConfigID)
			v, err := w.c.POL.GetConfig(reader.ctx, polapi.KindBankAccount, c.ConfigID)
			w.must(err)
			shown := v.Revisions[slices.IndexFunc(v.Revisions, func(r polapi.RevisionView) bool { return r.Revision == c.BankAccount.Revision })]
			if (c.ConfigID == "moved") != (c.BankAccount.BIC == "SYNTCNSHXXX" && c.BankAccount.HolderName == "SYNTHETIC EXPORTER CO., LTD.") {
				t.Errorf("%s: %s states its BIC and its holder to every reader: %+v", name, c.ConfigID, c)
			}
			if c.BankAccount.BankAccount != *shown.Data.BankAccount || c.BankAccount.AccountNumber != reader.number[c.ConfigID] || c.ActiveRevision != v.ActiveRevision {
				t.Errorf("%s lists %+v, its read says %+v", name, c, shown)
			}
			if active := c.BankAccount.Revision == v.ActiveRevision; active == c.ValidFrom.IsZero() || active == c.ValidUntil.IsZero() {
				t.Errorf("%s: %s states the validity of its active revision when the reader sees it: %+v", name, c.ConfigID, c)
			}
			if c.ConfigID == "moved" && c.BankAccount.Revision != reader.moved {
				t.Errorf("%s: moved shows revision %d, want %d", name, c.BankAccount.Revision, reader.moved)
			}
		}
		if !slices.Equal(ids, reader.ids) {
			t.Errorf("%s lists %v, want %v", name, ids, reader.ids)
		}
		for _, id := range all {
			if _, err := w.c.POL.GetConfig(reader.ctx, polapi.KindBankAccount, id); (err == nil) != slices.Contains(ids, id) {
				t.Errorf("%s lists %v, and the read of %s answers %v", name, ids, id, err)
			}
		}
		active, err := w.c.POL.ListConfigs(reader.ctx, polapi.ConfigQuery{Kind: polapi.KindBankAccount, Active: true, Search: "CUSTOM"})
		w.must(err)
		if want := slices.Contains(reader.ids, "customers"); (len(active.Configs) == 1) != want {
			t.Errorf("%s finds %+v among the active accounts called custom", name, active.Configs)
		}
	}

	// The answer is what its schema says, for a bank account and for a kind that shows no body.
	p := documentProbe(t, w.platform, w.tenant, "clerk")
	readsAnswer(t, p, map[string][]string{api: {strings.Replace(api, "{kind}", "bank_account?limit=1", 1), strings.Replace(api, "{kind}", "currency", 1)}})
	entry := brcList(p.get(api, strings.Replace(api, "{kind}", "currency", 1))["configs"])[0]
	if _, stated := entry.(map[string]any)["bank_account"]; stated {
		t.Errorf("a currency states a bank account: %v", entry)
	}
}
