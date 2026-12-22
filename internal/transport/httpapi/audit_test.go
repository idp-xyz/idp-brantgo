package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-bento-go/application"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// trailINQ and trailAccounts record the query the audit trail of INQ and that of the platform are asked.
type trailINQ struct {
	INQ
	asked []kernel.AuditQuery
}

func (f *trailINQ) AuditPage(_ context.Context, q kernel.AuditQuery) (kernel.AuditPage, error) {
	f.asked = append(f.asked, q)
	if q.After != "" {
		return kernel.AuditPage{}, nil
	}
	return kernel.AuditPage{Next: "next.1", Entries: []kernel.AuditEntry{
		{Seq: 8, Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "u1"}, Command: "rfq.confirm", ObjectID: "rfq.1", Outcome: "rejected",
			Code: "VERSION_CONFLICT", CorrelationID: "c.2", RecordedAt: time.Date(2026, 12, 22, 1, 2, 3, 4000, time.UTC), AuthorityEpoch: 3},
		{Seq: 7, Actor: kernel.ActorRef{Kind: kernel.ActorAI, ID: "agent.1"}, Command: "rfq.list", Outcome: "read", CorrelationID: "c.1",
			RecordedAt: time.Date(2026, 12, 22, 1, 2, 2, 0, time.UTC)}}}, nil
}

// accountReads is Accounts under a name that is not one of its methods', so that it can be embedded.
type accountReads Accounts

type trailAccounts struct {
	accountReads
	asked []kernel.AuditQuery
}

func (f *trailAccounts) AuditPage(_ context.Context, q kernel.AuditQuery) (kernel.AuditPage, error) {
	f.asked = append(f.asked, q)
	return kernel.AuditPage{}, nil
}

// The audit trail is read a page at a time: every filter reaches the member it names, a malformed query is refused before
// the trail is asked, next is there while a page follows, and a page without an entry says so with an empty list. auth is
// the trail of the platform's own reads; a context this process does not serve has none.
func TestAuditRoute(t *testing.T) {
	inq, own := &trailINQ{}, &trailAccounts{}
	cfg := Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: inq, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, Accounts: own,
		Verifier: tokens{"Bearer good": alice}, Clock: application.Clock(fixedClock{})}
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	const trail = "/api/brant/v1/inq/audit"
	if a := call(t, h, "GET", trail, "", ""); a.status != http.StatusUnauthorized {
		t.Errorf("without a token: %d", a.status)
	}
	for _, query := range []string{"actor=u1", "outcome=read&outcome=rejected", "object_id=", "limit=0", "limit=201", "limit=x", "after=a&after=b",
		"command=%zz", "bc=evd"} {
		if a := call(t, h, "GET", trail+"?"+query, "Bearer good", ""); a.status != http.StatusUnprocessableEntity || a.body["code"] != kernel.CodeSchemaInvalid {
			t.Errorf("?%s: %d %v", query, a.status, a.body)
		}
	}
	for _, bc := range []string{"stl", "msg", "INQ", "nothing"} {
		if a := call(t, h, "GET", "/api/brant/v1/"+bc+"/audit", "Bearer good", ""); a.status != http.StatusNotFound || a.body["code"] != kernel.CodeNotFound {
			t.Errorf("the trail of %s: %d %v", bc, a.status, a.body)
		}
	}
	if len(inq.asked)+len(own.asked) != 0 {
		t.Fatalf("a trail was asked a malformed query: %v %v", inq.asked, own.asked)
	}

	a := call(t, h, "GET", trail, "Bearer good", "")
	want := `{"entries":[{"actor":{"id":"u1","kind":"human"},"authority_epoch":3,"code":"VERSION_CONFLICT","command":"rfq.confirm","correlation_id":"c.2","object_id":"rfq.1",` +
		`"outcome":"rejected","recorded_at":"2026-12-22T01:02:03.000004Z","seq":8},{"actor":{"id":"agent.1","kind":"ai"},"command":"rfq.list","correlation_id":"c.1",` +
		`"outcome":"read","recorded_at":"2026-12-22T01:02:02.000000Z","seq":7}],"next":"next.1","ok":true}`
	if got, _ := json.Marshal(a.body); a.status != http.StatusOK || string(got) != want {
		t.Errorf("%d\n%s\nwant\n%s", a.status, got, want)
	}
	const all = "?actor_id=u1&object_id=rfq.1&command=rfq.confirm&outcome=rejected&correlation_id=c.2&from=2026-12-01T00:00:00Z&until=2027-01-01T00:00:00Z&after=next.1&limit=7"
	asked := kernel.AuditQuery{ActorID: "u1", ObjectID: "rfq.1", Command: "rfq.confirm", Outcome: "rejected", CorrelationID: "c.2",
		From: "2026-12-01T00:00:00Z", Until: "2027-01-01T00:00:00Z", After: "next.1", Limit: 7}
	for _, bc := range []string{"inq", "auth"} {
		a = call(t, h, "GET", "/api/brant/v1/"+bc+"/audit"+all, "Bearer good", "")
		if got, _ := json.Marshal(a.body); a.status != http.StatusOK || string(got) != `{"entries":[],"ok":true}` {
			t.Errorf("the last page of %s: %d %s", bc, a.status, got)
		}
	}
	if !reflect.DeepEqual(inq.asked, []kernel.AuditQuery{{}, asked}) || !reflect.DeepEqual(own.asked, []kernel.AuditQuery{asked}) {
		t.Errorf("the trails were asked %+v and %+v", inq.asked, own.asked)
	}

	cfg.Accounts = nil
	if h, err = New(cfg); err != nil {
		t.Fatal(err)
	}
	if a = call(t, h, "GET", "/api/brant/v1/auth/audit", "Bearer good", ""); a.status != http.StatusNotFound {
		t.Errorf("the platform's trail, not served: %d %v", a.status, a.body)
	}
}

// A read's summary names its query parameters (?name=), and the document states each of them: a client is generated from
// the parameters, not from the text.
func TestAReadStatesTheParametersItsSummaryNames(t *testing.T) {
	raw, err := OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Summary    string `json:"summary"`
			Parameters []struct {
				Name string `json:"name"`
				In   string `json:"in"`
			} `json:"parameters"`
		} `json:"paths"`
	}
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	named, parameter := 0, regexp.MustCompile(`[?&]([a-z_]+)=?`)
	for path, operations := range doc.Paths {
		get := operations["get"]
		var stated []string
		for _, p := range get.Parameters {
			if p.In == "query" {
				stated = append(stated, p.Name)
			}
		}
		for _, m := range parameter.FindAllStringSubmatch(get.Summary, -1) {
			named++
			if !slices.Contains(stated, m[1]) {
				t.Errorf("GET %s: its summary names ?%s=, its parameters are %v", path, m[1], stated)
			}
		}
	}
	if named < 300 {
		t.Fatalf("the summaries name %d parameters", named)
	}
}
