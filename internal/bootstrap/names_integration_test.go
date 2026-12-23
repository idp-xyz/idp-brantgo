//go:build integration

package bootstrap_test

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// calledList is one list of the answer of a read of names: the list read whose rows it repeats for the IDs asked, and
// the members it states of each, the ID first.
type calledList struct {
	member, list string
	members      []string
}

// asked is the query string that names every one of ids.
func asked(parameter string, ids ...string) string {
	q := make([]string, len(ids))
	for i, id := range ids {
		q[i] = parameter + "=" + url.QueryEscape(id)
	}
	return "?" + strings.Join(q, "&")
}

// calledAs proves that GET route with query answers c, of each of lists, exactly the rows want names — by the ID the asked
// names, in that order — and every member as the list itself shows it to c.
func calledAs(t *testing.T, who string, c *client, route, query string, want map[string][]string, lists ...calledList) {
	t.Helper()
	status, got := c.do(http.MethodGet, route+query, nil)
	if status != http.StatusOK {
		t.Errorf("GET %s%s answers %s %d %v", route, query, who, status, got)
		return
	}
	expected := row{"ok": true}
	for _, l := range lists {
		_, page := c.do(http.MethodGet, l.list+"?limit=200", nil)
		var rows []any
		listed, _ := page[l.member].([]any)
		for _, r := range listed {
			r, called := r.(row), row{}
			if !slices.Contains(want[l.member], r[l.members[0]].(string)) {
				continue
			}
			for _, m := range l.members {
				if r[m] != nil {
					called[m] = r[m]
				}
			}
			rows = append(rows, called)
		}
		slices.SortFunc(rows, func(a, b any) int {
			return cmp.Compare(a.(row)[l.members[0]].(string), b.(row)[l.members[0]].(string))
		})
		if len(rows) != len(want[l.member]) {
			t.Errorf("%s: %s lists %d of %v", who, l.list, len(rows), want[l.member])
		}
		if len(rows) > 0 {
			expected[l.member] = rows
		}
	}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("GET %s answers %s\n%v, want what the lists show:\n%v", route, who, got, expected)
	}
}

// pty/names and cat/names: what the parties, contacts, SKUs and styles of a page are called. Of the IDs it asks for, a
// caller is answered what the context's lists show it, by the same names; an ID it may not see is missing like one
// nobody holds. A party and a contact, or a SKU and a style, may have the same ID: both are answered.
func TestNamesAreWhatTheListsShow(t *testing.T) {
	w := newWorld(t)
	own, mate, lead := creator(w, "names.own", "trade"), creator(w, "names.mate", "trade"), creator(w, "names.lead", "")
	w.source(lead, "src.1", "合成主数据证据")
	party := func(ctx context.Context, id, name string) {
		t.Helper()
		_, err := w.c.PTY.SaveParty(ctx, ptyapi.SaveParty{IdempotencyKey: w.key(), PartyID: id, Name: name, Roles: []string{ptyapi.RoleCustomer}})
		w.must(err)
	}
	party(own, "p.own", "Acme Trading GmbH")
	_, err := w.c.PTY.ConfirmParty(own, ptyapi.ConfirmParty{IdempotencyKey: w.key(), PartyID: "p.own", ExpectedVersion: 1, EvidenceIDs: []string{"src.1"}})
	w.must(err)
	party(mate, "p.mate", "") // a draft that has no name yet
	w.party(lead, "p.lead", true, "src.1")
	_, err = w.c.PTY.DeactivateParty(lead, ptyapi.DeactivateParty{IdempotencyKey: w.key(), PartyID: "p.lead", ExpectedVersion: 2, Reason: "停止合作"})
	w.must(err)
	w.contact(own, "c.own", "p.own", true, "src.1")
	_, err = w.c.PTY.SaveContact(mate, ptyapi.SaveContact{IdempotencyKey: w.key(), ContactID: "c.mate"}) // neither a name nor a party
	w.must(err)
	w.contact(lead, "p.own", "p.own", false) // a contact with the ID of a party

	w.sku(own, "sku.own", true, "src.1")
	_, err = w.c.CAT.SaveSku(mate, catapi.SaveSku{IdempotencyKey: w.key(), SkuID: "sku.mate"})
	w.must(err)
	w.sku(lead, "sku.lead", true, "src.1")
	_, err = w.c.CAT.DeactivateSku(lead, catapi.DeactivateSku{IdempotencyKey: w.key(), SkuID: "sku.lead", ExpectedVersion: 2, Reason: "停产"})
	w.must(err)
	style := func(ctx context.Context, id, code string, version int64) {
		t.Helper()
		param := func(value, unit string) catapi.MeasuredValue {
			return catapi.MeasuredValue{Value: value, Unit: unit, Measured: true, SourceEvidenceID: "src.1"}
		}
		_, err := w.c.CAT.SaveItem(ctx, catapi.SaveItem{IdempotencyKey: w.key(), ItemID: id, ExpectedVersion: version, DocumentProfile: catapi.ProfileGeneric,
			StyleCode: code, FabricComposition: "棉针织", FabricWidth: param("150", catapi.UnitCentimetre), FabricGSM: param("180", catapi.UnitGSM),
			WarpShrinkage: param("3", catapi.UnitPercent), WeftShrinkage: param("2", catapi.UnitPercent), DyeLotPolicy: catapi.DyeLotNone,
			SizeChartEvidenceID: "src.1", Variants: []catapi.ItemVariant{{ColorCode: "red", SizeCode: "M", SkuID: "sku.own", SpecRevision: 1}}})
		w.must(err)
	}
	confirm := func(ctx context.Context, id string) {
		t.Helper()
		_, err := w.c.CAT.ConfirmItem(ctx, catapi.ConfirmItem{IdempotencyKey: w.key(), ItemID: id, ExpectedVersion: 1, Revision: 1, EvidenceIDs: []string{"src.1"}})
		w.must(err)
	}
	style(own, "item.own", "ST-01", 0)
	confirm(lead, "item.own")
	style(lead, "sku.own", "ST-02", 0) // a style with the ID of a SKU, confirmed and being drafted anew
	confirm(own, "sku.own")
	style(lead, "sku.own", "ST-02", 2)

	l := newListProof(t, w, "trade", "names.own", "names.mate", "pty.read", "pty.audit", "cat.read", "cat.audit")
	const parties, contacts, skus, items = apiRoot + "/pty/parties", apiRoot + "/pty/contacts", apiRoot + "/cat/skus", apiRoot + "/cat/items"
	const ptyNames, catNames = apiRoot + "/pty/names", apiRoot + "/cat/names"
	callers := map[string]*client{"the reader": l.reader}
	for name, c := range l.others {
		callers[name] = c
	}
	everyParty := asked("id", "p.none", "p.own", "c.own", "p.mate", "c.mate", "p.lead", "sku.own")
	everySku := asked("id", "sku.mate", "item.own", "sku.none", "sku.lead", "sku.own", "p.own")
	styles := []string{"item.own", "sku.own"} // a style belongs to the company, whoever owns it
	for name, want := range map[string]map[string][]string{
		"the reader": {"parties": {"p.lead", "p.mate", "p.own"}, "contacts": {"c.mate", "c.own", "p.own"}, "skus": {"sku.lead", "sku.mate", "sku.own"}, "items": styles},
		"own":        {"parties": {"p.own"}, "contacts": {"c.own"}, "skus": {"sku.own"}, "items": styles},
		"team":       {"parties": {"p.mate", "p.own"}, "contacts": {"c.mate", "c.own"}, "skus": {"sku.mate", "sku.own"}, "items": styles},
		"no data":    {"items": styles}, "another company": {}, "another tenant": {},
	} {
		calledAs(t, name, callers[name], ptyNames, everyParty, want, calledList{"parties", parties, []string{"party_id", "name", "status"}},
			calledList{"contacts", contacts, []string{"contact_id", "party_id", "name", "status"}})
		calledAs(t, name, callers[name], catNames, everySku, want, calledList{"skus", skus, []string{"sku_id", "name", "status"}},
			calledList{"items", items, []string{"item_id", "style_code", "status"}})
		delete(callers, name)
	}
	if len(callers) != 0 {
		t.Errorf("nothing is said of %v", callers)
	}
	if status, body := l.reader.do(http.MethodGet, catNames+asked("id", "sku.own"), nil); status != http.StatusOK ||
		!reflect.DeepEqual(body["items"], []any{row{"item_id": "sku.own", "style_code": "ST-02", "status": "draft"}}) {
		t.Errorf("a style drafted anew is called %d %v", status, body)
	}

	// As many as one request takes, and what a refused query answers.
	many := make([]string, kernel.MaxAsked)
	for i := range many {
		many[i] = fmt.Sprintf("p.many.%d", i)
	}
	many[42] = "p.own"
	if _, body := l.reader.do(http.MethodGet, ptyNames+asked("id", many...), nil); len(body) != 3 || len(body["parties"].([]any)) != 1 || len(body["contacts"].([]any)) != 1 {
		t.Errorf("%d IDs, of which one is known, are called %v", len(many), body)
	}
	l.unpaged(t, ptyNames, "pty/name.list", nil, everyParty, asked("id", "p.none"))
	l.unpaged(t, catNames, "cat/name.list", nil, everySku)

	// The permission is the lists': an AI agent asks what its template lets it read, and nothing else.
	w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.names"), Permissions: []string{"pty.read"}, DataScope: authorization.DataScopeCompany})
	agent := &client{t: t, base: l.base, token: l.is.token(w.tenant, "company.A", "agent.names", "ai")}
	if status, body := agent.do(http.MethodGet, ptyNames+asked("id", "p.own"), nil); status != http.StatusOK || len(body["parties"].([]any)) != 1 {
		t.Errorf("an AI agent with pty.read: %d %v", status, body)
	}
	denied := func(command string) int {
		t.Helper()
		_, body := l.reader.do(http.MethodGet, apiRoot+"/cat/audit?actor_id=agent.names&command="+command+"&outcome=rejected", nil)
		return len(body["entries"].([]any))
	}
	if status, body := agent.do(http.MethodGet, catNames+asked("id", "sku.own"), nil); status != http.StatusForbidden || body["code"] != kernel.CodePermissionDenied ||
		denied("name.list") != 1 {
		t.Errorf("an AI agent without cat.read: %d %v, recorded %d times", status, body, denied("name.list"))
	}
}

// pol/document_numbers: the numbers of the documents a page shows, by document type and business reference, as the list
// of issued numbers has them. A reference has a number of its own for each document type; a number belongs to the
// company, whatever part of its records the caller sees; and a document without one is missing from the answer.
func TestDocumentNumbersAreThoseIssued(t *testing.T) {
	w := newWorld(t)
	number := func(w *world, seller string) {
		t.Helper()
		editor, reviewer := w.polActors()
		quote := w.numberSequence(editor, reviewer, "quote.seq", templateSequence(polapi.DocumentTypeQuote, seller+"QT-{seq:4}", polapi.ResetNever, "UTC"))
		order := w.numberSequence(editor, reviewer, "order.seq", templateSequence(polapi.DocumentTypeOrder, seller+"SC-{seq:4}", polapi.ResetNever, "UTC"))
		proforma := w.numberSequence(editor, reviewer, "proforma.seq", templateSequence(polapi.DocumentTypeProformaInvoice, seller+"PI-{seq:4}", polapi.ResetNever, "UTC"))
		w.at(time.Now())
		w.mustIssue(editor, quote, "quote.1:1", seller+"QT-0001")
		w.mustIssue(editor, quote, "quote.1:2", seller+"QT-0002")
		w.mustIssue(reviewer, order, "order.1", seller+"SC-0001")
		w.mustIssue(reviewer, order, "order.2", seller+"SC-0002")
		w.mustIssue(reviewer, proforma, "order.1", seller+"PI-0001")
	}
	number(w, "")
	number(w.in("company.B"), "B-")

	l := newListProof(t, w, "trade", "numbers.own", "numbers.mate", "pol.read", "pol.audit")
	const numbers, issued = apiRoot + "/pol/document_numbers", apiRoot + "/pol/issued_numbers"
	query := asked("ref", "quote:quote.1:2", "proforma_invoice:order.1", "order:order.1", "order:order.none", "claim:order.1")
	_, page := l.reader.do(http.MethodGet, issued+"?limit=200", nil)
	want := map[string][]any{}
	for _, r := range page["numbers"].([]any) {
		r := r.(row)
		ref := r["document_type"].(string) + ":" + r["business_ref"].(string)
		want[ref] = []any{row{"document_type": r["document_type"], "business_ref": r["business_ref"], "number": r["number"], "issued_at": r["issued_at"]}}
	}
	inA := slices.Concat(want["order:order.1"], want["proforma_invoice:order.1"], want["quote:quote.1:2"])
	if len(want) != 5 || len(inA) != 3 {
		t.Fatalf("the company issued %v", want)
	}
	for name, c := range l.others {
		status, body := c.do(http.MethodGet, numbers+query, nil)
		switch got, _ := body["numbers"].([]any); {
		case status != http.StatusOK:
			t.Errorf("%s: %d %v", name, status, body)
		case name == "another tenant":
			if got != nil {
				t.Errorf("%s reads %v", name, got)
			}
		case name == "another company":
			if len(got) != 3 || got[0].(row)["number"] != "B-SC-0001" || got[1].(row)["number"] != "B-PI-0001" || got[2].(row)["number"] != "B-QT-0002" {
				t.Errorf("%s reads %v", name, got)
			}
		default:
			if !reflect.DeepEqual(got, inA) {
				t.Errorf("%s reads %v, want %v", name, got, inA)
			}
		}
	}
	if _, body := l.reader.do(http.MethodGet, numbers+query, nil); !reflect.DeepEqual(body["numbers"], any(inA)) {
		t.Errorf("the reader reads %v, want %v", body, inA)
	}
	l.unpaged(t, numbers, "pol/document_number.list", nil, query, asked("ref", "claim:claim.1"))
	// A quote is found by its ID alone too: by its newest numbered revision, under the reference that was asked.
	_, body := l.reader.do(http.MethodGet, numbers+asked("ref", "quote:quote.1", "quote:quote.1:1", "quote:quote.2", "order:order"), nil)
	if got, _ := body["numbers"].([]any); len(got) != 2 || got[0].(row)["business_ref"] != "quote.1" || got[0].(row)["number"] != "QT-0002" ||
		got[1].(row)["business_ref"] != "quote.1:1" || got[1].(row)["number"] != "QT-0001" {
		t.Errorf("a quote by its ID: %v", body)
	}
	refused := l.recorded("pol/document_number.list", "rejected")
	if status, body := l.reader.do(http.MethodGet, numbers+asked("ref", "order:order.1", "sales_contract:order.1"), nil); status != http.StatusUnprocessableEntity ||
		body["code"] != kernel.CodeInvalidKnownValue || refusedMember(body) != "/ref/1" || l.recorded("pol/document_number.list", "rejected") != refused+1 {
		t.Errorf("a document type the catalogue does not have: %d %v", status, body)
	}
	stranger := l.caller(w.scope("company.A"), "numbers.none", "company", "", []string{"pty.read"})
	if status, body := stranger.do(http.MethodGet, numbers+query, nil); status != http.StatusForbidden || body["code"] != kernel.CodePermissionDenied {
		t.Errorf("a caller without pol.read: %d %v", status, body)
	}
}
