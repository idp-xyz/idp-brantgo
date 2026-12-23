//go:build integration

package bootstrap_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/transport/httpapi"
)

const apiRoot = "/api/brant/v1"

// contractPaths are the paths of the OpenAPI document.
var contractPaths = sync.OnceValue(func() map[string]any {
	raw, err := httpapi.OpenAPI()
	if err != nil {
		panic(err)
	}
	var doc struct {
		Paths map[string]any `json:"paths"`
	}
	if err = json.Unmarshal(raw, &doc); err != nil {
		panic(err)
	}
	return doc.Paths
})

// readRouteOf returns the GET route of the document that serves path, as the transport's multiplexer chooses it: the one
// with the most segments the path spells out.
func readRouteOf(path string) string {
	want, best, fixed := strings.Split(path, "/"), "", -1
	for route, operations := range contractPaths() {
		segments := strings.Split(route, "/")
		if operations.(map[string]any)["get"] == nil || len(segments) != len(want) {
			continue
		}
		n, fits := 0, true
		for i, s := range segments {
			if s == want[i] {
				n++
			} else if !strings.HasPrefix(s, "{") {
				fits = false
				break
			}
		}
		if fits && n > fixed {
			best, fixed = route, n
		}
	}
	return best
}

// asDocumented fails t when out, the 200 answer of GET target, is not what the OpenAPI document says of its route. Every
// read an integration test makes over HTTP is checked (client.do): the web workbench's types are generated from it.
func asDocumented(t *testing.T, target string, out map[string]any) {
	t.Helper()
	path, _, _ := strings.Cut(target, "?")
	if !strings.HasPrefix(path, apiRoot+"/") {
		return
	}
	route := readRouteOf(path)
	if route == "" {
		t.Errorf("GET %s answers, and the document has no route for it", target)
		return
	}
	p := &schemaProbe{t: t, paths: contractPaths()}
	for _, problem := range conform(p.schema(route), out, "", map[string]bool{}) {
		t.Errorf("GET %s answers what the schema of %s does not say: %s", target, route, problem)
	}
}

// publishedReasons is contracts/reasons/brant-api.reasons.json: what the reason of a refusal can say.
type publishedReasons struct {
	fixed            map[string]bool
	composed, listed []*regexp.Regexp
}

var published = sync.OnceValue(func() publishedReasons {
	raw, err := os.ReadFile(filepath.Join("..", "..", "contracts", "reasons", "brant-api.reasons.json"))
	if err != nil {
		panic(err)
	}
	var list struct{ Fixed, Composed, Listed []string }
	if err = json.Unmarshal(raw, &list); err != nil {
		panic(err)
	}
	p := publishedReasons{fixed: map[string]bool{}}
	for _, text := range list.Fixed {
		p.fixed[text] = true
	}
	forms := func(texts []string) (out []*regexp.Regexp) {
		for _, form := range texts {
			out = append(out, regexp.MustCompile("(?s)^"+strings.ReplaceAll(regexp.QuoteMeta(form), `\{\}`, ".*")+"$"))
		}
		return out
	}
	p.composed, p.listed = forms(list.Composed), forms(list.Listed)
	return p
})

// condition is what the refusal to close an order result says of one condition: its name and the items open in it.
var condition = regexp.MustCompile(`(?s)^[a-z_]+: (.*)$`)

func (p publishedReasons) knows(reason string) bool {
	if utf8.RuneCountInString(reason) >= 200 {
		return true // cut there: how it would have ended is not in it
	}
	said := func(forms []*regexp.Regexp, text string) bool {
		return slices.ContainsFunc(forms, func(form *regexp.Regexp) bool { return form.MatchString(text) })
	}
	if p.fixed[reason] || said(p.composed, reason) {
		return true
	}
	m := condition.FindStringSubmatch(reason)
	return m != nil && !slices.ContainsFunc(strings.Split(m[1], "; "), func(item string) bool { return !said(p.listed, item) })
}

// asPublished fails when a refusal gives a reason the published list does not know: a client that says the reasons in
// another language would be silent there. A refusal that states no reason repeats its code.
func asPublished(t *testing.T, target string, out map[string]any) {
	t.Helper()
	fields, _ := out["field_errors"].([]any)
	for _, x := range fields {
		field, _ := x.(map[string]any)
		if reason, _ := field["reason"].(string); reason != "" && reason != out["code"] && !published().knows(reason) {
			t.Errorf("%s refuses with a reason that contracts/reasons does not publish: %v %q", target, out["code"], reason)
		}
	}
}

// listProof proves list reads over HTTP: one reader who sees the whole company, and callers of other data scopes, another
// company and another tenant, each with a token of its own.
type listProof struct {
	w      *world
	is     *issuer
	base   string
	reader *client
	others map[string]*client
	probe  *schemaProbe
}

// newListProof serves w and gives the reader and the other callers the permissions named: own and team are the actors of
// an own and a team scope, both of which the test's objects may belong to.
func newListProof(t *testing.T, w *world, team string, own, mate string, permissions ...string) *listProof {
	t.Helper()
	l := &listProof{w: w, is: newIssuer(t), others: map[string]*client{}}
	handler, err := w.platform.API(bootstrap.APIConfig{Issuer: l.is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	w.must(err)
	l.base = newHTTP(t, handler)
	l.reader = l.caller(w.scope("company.A"), "proof.reader", "company", "", permissions)
	l.others["own"] = l.caller(w.scope("company.A"), own, "own", team, permissions)
	l.others["team"] = l.caller(w.scope("company.A"), mate, "team", team, permissions)
	l.others["no data"] = l.caller(w.scope("company.A"), "proof.stranger", "own", "nowhere", permissions)
	l.others["another company"] = l.caller(w.scope("company.B"), "proof.reader", "company", "", permissions)
	foreign, err := kernel.NewScope(pgtest.UniqueID(t, "tenant."), "company.A")
	w.must(err)
	l.others["another tenant"] = l.caller(foreign, "proof.reader", "company", "", permissions)
	l.probe = newSchemaProbe(t, l.reader)
	return l
}

func (l *listProof) caller(scope kernel.Scope, actor, dataScope, team string, permissions []string) *client {
	l.w.t.Helper()
	l.w.provision(bootstrap.Grant{Scope: scope, Actor: actorRef("human", actor), Permissions: permissions,
		DataScope: authorization.DataScope(dataScope), Team: team})
	return &client{t: l.w.t, base: l.base, token: l.is.token(string(scope.Tenant), string(scope.Company), actor, "human")}
}

// as is the request context of a human actor of company.A whose grant another call made.
func (l *listProof) as(actor string) context.Context {
	l.w.t.Helper()
	ctx, err := identity.WithPrincipal(context.Background(), identity.Principal{Actor: actorRef("human", actor), Scope: l.w.scope("company.A")})
	l.w.must(err)
	return ctx
}

// creator is an actor of company.A with every permission, the company's data scope and team: what it creates belongs to it
// and to team. newListProof narrows the grants of the actors it names afterwards.
func creator(w *world, id, team string) context.Context {
	w.t.Helper()
	return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", id), Permissions: allPermissions,
		DataScope: authorization.DataScopeCompany, Team: team})
}

type row = map[string]any

// provedList is one list and what proves it.
type provedList struct {
	route   string           // as the document names it
	path    string           // the route with its path parameters filled in; empty when it has none
	rows    string           // the member that holds the rows
	id      func(row) string // what identifies a row
	at      string           // the member the page is ordered by, latest first; empty when a row states no such instant
	command string           // <bc>/<command>: the read as the context's audit trail names it
	// get is the path of the row's read by ID: a caller is listed exactly the rows it answers. Without one, sees says
	// which rows of the whole list each of the other callers is listed (none when it has no entry).
	get  func(row) string
	sees map[string]func(row) bool
	// filters holds queries and which rows of the whole list each keeps.
	filters map[string]func(row) bool
	// apart holds queries that answer a list of their own, not a part of the whole one, and what identifies its rows, in
	// order.
	apart map[string][]string
	// unmet names the members of the schema no row of the fixture holds.
	unmet []string
}

func by(member string) func(row) string { return func(r row) string { return r[member].(string) } }

func is(member string, value any) func(row) bool {
	return func(r row) bool { return r[member] == value }
}

// since and before keep the rows a period from at, or until at, keeps: at is the instant a row of the list states.
func since(member, at string) func(row) bool {
	return func(r row) bool { return r[member].(string) >= at }
}

func before(member, at string) func(row) bool {
	return func(r row) bool { return r[member].(string) < at }
}

// oneOf returns the first row of the list at path (which may hold a query) that keep keeps, as c is answered it.
func oneOf(c *client, path, rows string, keep func(row) bool) row {
	c.t.Helper()
	if !strings.Contains(path, "?") {
		path += "?limit=200"
	}
	status, body := c.do(http.MethodGet, path, nil)
	list, _ := body[rows].([]any)
	for _, r := range list {
		if keep(r.(row)) {
			return r.(row)
		}
	}
	c.t.Fatalf("GET %s: %d, and no such row in %v", path, status, body)
	return nil
}

// under returns the path of the read by ID beneath the list's route.
func under(route, member string) func(row) string {
	return func(r row) string { return route + "/" + url.PathEscape(r[member].(string)) }
}

// prove fails unless the list shows its reader every row once, latest first, whatever the page size; each filter exactly
// the rows it should keep; every other caller exactly the rows its read by ID answers; refuses each parameter that is not
// valid at its name; records every read and every refused query in the audit trail; and answers what the document says,
// every member of it met.
func (l *listProof) prove(t *testing.T, p provedList) {
	t.Helper()
	path := p.path
	if path == "" {
		path = p.route
	}
	readBefore, refusedBefore, reads := l.recorded(p.command, "read"), l.recorded(p.command, "rejected"), 0
	read := func(c *client, query string) []row {
		t.Helper()
		var out []row
		for after := ""; ; {
			target := path + "?limit=200" + query
			if strings.Contains(query, "limit=") {
				target = path + "?" + query
			}
			if after != "" {
				target += "&after=" + url.QueryEscape(after)
			}
			status, body := c.do(http.MethodGet, target, nil)
			if status != http.StatusOK {
				t.Fatalf("GET %s: %d %v", target, status, body)
			}
			if c == l.reader {
				reads++
				l.probe.record(p.route, body)
			}
			page, _ := body[p.rows].([]any)
			for _, r := range page {
				out = append(out, r.(row))
			}
			if after, _ = body["next"].(string); after == "" {
				return out
			}
			if len(page) == 0 {
				t.Fatalf("GET %s: an empty page with a next", target)
			}
		}
	}
	names := func(rows []row) []string {
		out := make([]string, len(rows))
		for i, r := range rows {
			out[i] = p.id(r)
		}
		return out
	}
	whole := read(l.reader, "")
	if len(whole) < 2 {
		t.Fatalf("%s lists %d rows: nothing is proven of its order and its pages", path, len(whole))
	}
	if unique := slices.Compact(slices.Sorted(slices.Values(names(whole)))); len(unique) != len(whole) {
		t.Fatalf("%s repeats a row: %v", path, names(whole))
	}
	if p.at != "" && !slices.IsSortedFunc(whole, func(a, b row) int { return strings.Compare(b[p.at].(string), a[p.at].(string)) }) {
		t.Errorf("%s is not ordered by %s, latest first: %v", path, p.at, whole)
	}
	for _, limit := range []string{"limit=1", "limit=2"} {
		if got := read(l.reader, limit); !reflect.DeepEqual(got, whole) {
			t.Errorf("%s?%s pages through %v, want %v", path, limit, names(got), names(whole))
		}
	}
	keep := func(f func(row) bool) []row {
		out := []row{}
		for _, r := range whole {
			if f(r) {
				out = append(out, r)
			}
		}
		return out
	}
	parameters := l.parameters(p.route)
	tried := map[string]bool{}
	for query, f := range p.filters {
		want := keep(f)
		values, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		narrows := false
		for name := range values {
			tried[name] = true
			enum, _ := parameters[name]["enum"].([]any)
			narrows = narrows || len(enum) != 1 || parameters[name]["flag"] == true
		}
		if len(want) == 0 || (narrows && len(want) == len(whole)) {
			t.Errorf("%s?%s keeps %d of %d rows: the filter is not proven", path, query, len(want), len(whole))
		}
		if got := read(l.reader, "&"+query); !slices.Equal(names(got), names(want)) {
			t.Errorf("%s?%s lists %v, want %v", path, query, names(got), names(want))
		}
	}
	for query, want := range p.apart {
		values, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		for name := range values {
			tried[name] = true
		}
		if got := names(read(l.reader, "&"+query)); !slices.Equal(got, want) {
			t.Errorf("%s?%s lists %v, want %v", path, query, got, want)
		}
	}
	for name := range parameters {
		if name != "after" && name != "limit" && !tried[name] {
			t.Errorf("%s: no query tries %s", path, name)
		}
	}
	for name, c := range l.others {
		sees := p.sees[name]
		if p.get != nil {
			sees = func(r row) bool {
				status, body := c.do(http.MethodGet, p.get(r), nil)
				if status != http.StatusOK && (status != http.StatusNotFound || body["code"] != kernel.CodeNotFound) {
					t.Errorf("GET %s answers %s %d %v", p.get(r), name, status, body)
				}
				return status == http.StatusOK
			}
		}
		if sees == nil {
			sees = func(row) bool { return false }
		}
		want := keep(sees)
		if got := read(c, ""); !slices.Equal(names(got), names(want)) {
			t.Errorf("%s lists %s %v, want %v", path, name, names(got), names(want))
		}
		if strings.HasPrefix(name, "another") && len(want) != 0 {
			t.Errorf("%s: %s reads %v", path, name, names(want))
		}
	}
	refused := 0
	for name, schema := range parameters {
		bad, reaches := "%01", true
		switch {
		case name == "limit":
			bad, reaches = "201", false
		case schema["flag"] == true:
			bad, reaches = "false", false
		}
		status, body := l.reader.do(http.MethodGet, path+"?"+name+"="+bad, nil)
		if where := refusedMember(body); status != http.StatusUnprocessableEntity || body["code"] != kernel.CodeSchemaInvalid || where != "/"+name {
			t.Errorf("%s?%s=%s: %d %v at %q", path, name, bad, status, body, where)
		}
		if reaches {
			refused++
		}
	}
	if status, body := l.reader.do(http.MethodGet, path+"?nonsense=1", nil); status != http.StatusUnprocessableEntity || refusedMember(body) != "/nonsense" {
		t.Errorf("%s?nonsense=1: %d %v", path, status, body)
	}
	if n := l.recorded(p.command, "read") - readBefore; n != reads {
		t.Errorf("%s: %d reads, and the audit trail holds %d of them", path, reads, n)
	}
	if n := l.recorded(p.command, "rejected") - refusedBefore; n != refused {
		t.Errorf("%s: %d queries refused by the context, and the audit trail holds %d of them", path, refused, n)
	}
	if got := l.probe.unmet(p.route); !slices.Equal(got, slices.Sorted(slices.Values(p.unmet))) {
		t.Errorf("%s: no row holds %v, the test expects that of %v", path, got, p.unmet)
	}
}

// unpaged proves of a read that answers everything at once what prove proves of a list but its rows: it answers the
// reader each of the queries as the document says, refuses each parameter that is not valid, unknown (after and limit
// among them) or repeated at its name, and records every read and every query the context refused in the audit trail. A
// parameter that is repeated, once per object, is refused by the context when it names one twice. unmet names the
// members of the schema no answer holds.
func (l *listProof) unpaged(t *testing.T, route, command string, unmet []string, queries ...string) {
	t.Helper()
	read, refused := l.recorded(command, "read"), l.recorded(command, "rejected")
	for _, query := range queries {
		status, body := l.reader.do(http.MethodGet, route+query, nil)
		if status != http.StatusOK {
			t.Fatalf("GET %s%s: %d %v", route, query, status, body)
		}
		l.probe.record(route, body)
	}
	refuse := func(query, member string) {
		t.Helper()
		if status, body := l.reader.do(http.MethodGet, route+query, nil); status != http.StatusUnprocessableEntity ||
			body["code"] != kernel.CodeSchemaInvalid || refusedMember(body) != member {
			t.Errorf("%s%s: %d %v", route, query, status, body)
		}
	}
	asked := 0 // the refused queries that reach the context
	for name, schema := range l.parameters(route) {
		refuse("?"+name+"=%01", "/"+name)
		refuse("?"+name+"=a&"+name+"=a", "/"+name)
		if asked++; schema["type"] == "array" {
			asked++
		}
	}
	for _, name := range []string{"after", "limit", "nonsense"} {
		refuse("?"+name+"=1", "/"+name)
	}
	if n := l.recorded(command, "read") - read; n != len(queries) {
		t.Errorf("%s: %d reads, and the audit trail holds %d of them", route, len(queries), n)
	}
	if n := l.recorded(command, "rejected") - refused; n != asked {
		t.Errorf("%s: %d queries refused by the context, and the audit trail holds %d of them", route, asked, n)
	}
	if got := l.probe.unmet(route); !slices.Equal(got, slices.Sorted(slices.Values(unmet))) {
		t.Errorf("%s: no answer holds %v, the test expects that of %v", route, got, unmet)
	}
}

// recorded counts the reader's entries of command (<bc>/<command>) with outcome in the context's audit trail.
func (l *listProof) recorded(command, outcome string) int {
	l.w.t.Helper()
	bc, name, _ := strings.Cut(command, "/")
	for n, after := 0, ""; ; {
		path := apiRoot + "/" + bc + "/audit?actor_id=proof.reader&limit=200&command=" + name + "&outcome=" + outcome + after
		status, body := l.reader.do(http.MethodGet, path, nil)
		if status != http.StatusOK {
			l.w.t.Fatalf("GET %s: %d %v", path, status, body)
		}
		n += len(body["entries"].([]any))
		next, _ := body["next"].(string)
		if next == "" {
			return n
		}
		after = "&after=" + url.QueryEscape(next)
	}
}

// parameters returns the schemas of the query parameters of a list route; a flag's has "flag".
func (l *listProof) parameters(route string) map[string]map[string]any {
	out := map[string]map[string]any{}
	list, _ := contractPaths()[route].(map[string]any)["get"].(map[string]any)["parameters"].([]any)
	for _, v := range list {
		if v := v.(map[string]any); v["in"] == "query" {
			schema := maps.Clone(v["schema"].(map[string]any))
			if values, _ := schema["enum"].([]any); len(values) == 1 && values[0] == "true" {
				schema["flag"] = true
			}
			out[v["name"].(string)] = schema
		}
	}
	return out
}

// refusedMember is the member a rejection names.
func refusedMember(body map[string]any) string {
	errs, _ := body["field_errors"].([]any)
	if len(errs) != 1 {
		return fmt.Sprint(errs)
	}
	return errs[0].(map[string]any)["path"].(string)
}
