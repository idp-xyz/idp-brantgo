package httpapi

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-bento-go/application"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// namer answers what a page's IDs are called, as each context's contract admits the query, and records what it is asked.
type namer struct {
	PTY
	asked []string
}

func (f *namer) ListNames(_ context.Context, q ptyapi.NameQuery) (ptyapi.Names, error) {
	if err := q.Validate(); err != nil {
		return ptyapi.Names{}, err
	}
	f.asked = append(f.asked, q.IDs...)
	return ptyapi.Names{Parties: []ptyapi.PartyName{{PartyID: "p.1", Name: "Acme Trading GmbH", Status: "confirmed"}, {PartyID: "p.2", Status: "draft"}}}, nil
}

type skuNamer struct {
	CAT
	asked *[]string
}

func (f skuNamer) ListNames(_ context.Context, q catapi.NameQuery) (catapi.Names, error) {
	if err := q.Validate(); err != nil {
		return catapi.Names{}, err
	}
	*f.asked = append(*f.asked, q.IDs...)
	return catapi.Names{Items: []catapi.ItemName{{ItemID: "item.1", StyleCode: "ST-01", Status: "draft"}}}, nil
}

type numberer struct {
	POL
	asked *[]string
}

func (f numberer) ListDocumentNumbers(_ context.Context, q polapi.DocumentNumberQuery) (polapi.DocumentNumbers, error) {
	if _, err := q.Documents(); err != nil {
		return polapi.DocumentNumbers{}, err
	}
	*f.asked = append(*f.asked, q.Refs...)
	return polapi.DocumentNumbers{Numbers: []polapi.DocumentNumber{{DocumentType: "quote", BusinessRef: "quote.1:2", Number: "QT-2026-0001",
		IssuedAt: time.Date(2026, 12, 22, 1, 2, 3, 0, time.UTC)}}}, nil
}

type coverer struct {
	TRD
	asked *[]string
}

func (f coverer) RfqCoverage(_ context.Context, q trdapi.RfqCoverageQuery) (trdapi.RfqCoverage, error) {
	if err := q.Validate(); err != nil {
		return trdapi.RfqCoverage{}, err
	}
	*f.asked = append(*f.asked, q.RfqIDs...)
	return trdapi.RfqCoverage{}, nil
}

// The reads a page asks for many IDs at once: each needs a token, takes its one parameter once per ID and nothing else,
// refuses a query string it cannot read rather than answering a part of it, hands the IDs over in the order they are
// named, and writes what the context answers: a list without an entry, and a name a draft does not have yet, are absent.
func TestReadsAskedForManyIDsAtOnce(t *testing.T) {
	names := &namer{}
	h, err := New(Config{EVD: struct{ EVD }{}, PTY: names, CAT: skuNamer{asked: &names.asked}, INQ: &fakeINQ{}, POL: numberer{asked: &names.asked},
		REF: struct{ REF }{}, SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: coverer{asked: &names.asked}, PUR: struct{ PUR }{},
		Verifier: tokens{"Bearer good": alice}, Clock: application.Clock(fixedClock{})})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		route, parameter string
		ids              []string
		max              int
		want             map[string]any
	}{
		{ptyNames, "id", []string{"p.2", "p.1", "c.9"}, kernel.MaxAsked, map[string]any{"ok": true, "parties": []any{
			map[string]any{"party_id": "p.1", "name": "Acme Trading GmbH", "status": "confirmed"}, map[string]any{"party_id": "p.2", "status": "draft"}}}},
		{catNames, "id", []string{"item.1", "sku.9"}, kernel.MaxAsked, map[string]any{"ok": true, "items": []any{
			map[string]any{"item_id": "item.1", "style_code": "ST-01", "status": "draft"}}}},
		{polNumbers, "ref", []string{"quote:quote.1:2", "order:order.1"}, kernel.MaxAsked, map[string]any{"ok": true, "numbers": []any{
			map[string]any{"document_type": "quote", "business_ref": "quote.1:2", "number": "QT-2026-0001", "issued_at": "2026-12-22T01:02:03.000000Z"}}}},
		{trdCoverage, "rfq_id", []string{"rfq.2", "rfq.1"}, trdapi.MaxCoverageRfqs, map[string]any{"ok": true}},
	} {
		query := func(ids ...string) string {
			return r.route + "?" + r.parameter + "=" + strings.Join(ids, "&"+r.parameter+"=")
		}
		many := make([]string, r.max+1)
		for i := range many {
			many[i] = r.ids[0] + "." + strconv.Itoa(i)
		}
		if a := call(t, h, "GET", query(r.ids...), "", ""); a.status != 401 {
			t.Errorf("%s without a token: %d", r.route, a.status)
		}
		for _, target := range []string{r.route, query(""), query(r.ids[0], r.ids[0]), query(r.ids[0], "%zz"), query("a+b"), query(many...),
			query(r.ids[0]) + ";" + r.parameter + "=" + r.ids[1], query(r.ids[0]) + "&limit=5", r.route + "?after=a"} {
			if a := call(t, h, "GET", target, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" {
				t.Errorf("%.120s: %d %v", target, a.status, a.body)
			}
		}
		if len(names.asked) != 0 {
			t.Fatalf("%s: a malformed query was answered: %v", r.route, names.asked)
		}
		a := call(t, h, "GET", query(r.ids...), "Bearer good", "")
		if a.status != 200 || !reflect.DeepEqual(a.body, r.want) || !slices.Equal(names.asked, r.ids) {
			t.Errorf("%s: %d %v, want %v; asked for %v", r.route, a.status, a.body, r.want, names.asked)
		}
		names.asked = nil
		if a = call(t, h, "GET", query(many[:r.max]...), "Bearer good", ""); a.status != 200 || len(names.asked) != r.max {
			t.Errorf("%s: %d for as many as one request takes, %d asked: %v", r.route, a.status, len(names.asked), a.body)
		}
		names.asked = nil
	}
}
