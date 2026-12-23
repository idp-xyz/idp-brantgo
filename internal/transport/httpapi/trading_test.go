package httpapi

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"go.idp.xyz/idp-bento-go/application"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Every TRD command answers the closed receipt or a receipt that embeds it, so receiptOf never
// fails on a command's answer.
func TestEveryTRDCommandAnswersAReceipt(t *testing.T) {
	commands := reflect.TypeFor[trdapi.Commands]()
	receipt := reflect.TypeFor[trdapi.Receipt]()
	for i := range commands.NumMethod() {
		m := commands.Method(i)
		r := m.Type.Out(0)
		if r == receipt {
			continue
		}
		f, ok := r.FieldByName("Receipt")
		if !ok || !f.Anonymous || f.Type != receipt {
			t.Errorf("%s answers %s, which does not embed trdapi.Receipt", m.Name, r)
		}
	}
	if n := len(trdCommands(struct{ TRD }{}).commands); n != commands.NumMethod() {
		t.Errorf("%d TRD commands are routed, trd/api has %d", n, commands.NumMethod())
	}
}

func TestReceiptOfUnwrapsTheEmbeddedReceipt(t *testing.T) {
	freeze := func(_ context.Context, c trdapi.Freeze) (trdapi.FreezeReceipt, error) {
		return trdapi.FreezeReceipt{Receipt: trdapi.Receipt{ObjectID: c.QuoteID, RowVersion: 2, Status: trdapi.StatusFrozen}, BusinessHash: "h"}, nil
	}
	r, err := receiptOf[trdapi.Receipt](freeze)(context.Background(), trdapi.Freeze{QuoteID: "quote.1"})
	if err != nil || r != (trdapi.Receipt{ObjectID: "quote.1", RowVersion: 2, Status: trdapi.StatusFrozen}) {
		t.Fatalf("%+v, %v", r, err)
	}
}

// quote.save_draft accepts delivery_tolerance over HTTP although the api member is json:"-" and
// ai:"-" for the Q01 tool schema (S7-03, ADR-BR-EXT-007): the transport names the member by its
// field, and a request that omits it leaves it nil, so its request hash is what it was.
func TestQuoteSaveDraftCarriesTheDeliveryTolerance(t *testing.T) {
	route := trdCommands(struct{ TRD }{}).commands[trdapi.CommandSaveDraft]
	built, err := route.build("k1", []byte(`{"quote_id":"quote.1","expected_version":0,"data":{"document_profile":"apparel",
		"delivery_tolerance":{"short_pct":"0.03","over_pct":"0.03","per_line_short_pct":"0.05","per_line_over_pct":"0.05"}}}`), 1000)
	if err != nil {
		t.Fatal(err)
	}
	got := built.(trdapi.SaveDraft)
	want := trdapi.DeliveryTolerance{ShortPct: "0.03", OverPct: "0.03", PerLineShortPct: "0.05", PerLineOverPct: "0.05"}
	if got.Data.DeliveryTolerance == nil || *got.Data.DeliveryTolerance != want || got.Data.DocumentProfile != "apparel" {
		t.Fatalf("command %+v", got.Data)
	}
	built, err = route.build("k2", []byte(`{"quote_id":"quote.1","expected_version":0,"data":{}}`), 1000)
	if err != nil || built.(trdapi.SaveDraft).Data.DeliveryTolerance != nil {
		t.Fatalf("a draft without a tolerance: %+v %v", built, err)
	}
	if _, err = route.build("k3", []byte(`{"quote_id":"quote.1","expected_version":0,"data":{"delivery_tolerance":{"extra_pct":"0.1"}}}`), 1000); err == nil {
		t.Fatal("an unknown tolerance member is accepted")
	}
}

// checkingTRD answers the check of an opening order with the problem it is given.
type checkingTRD struct {
	TRD
	asked []trdapi.RecordOpeningOrder
}

func (c *checkingTRD) CheckOpeningOrder(_ context.Context, cmd trdapi.RecordOpeningOrder) (trdapi.OpeningOrderCheck, error) {
	c.asked = append(c.asked, cmd)
	return trdapi.OpeningOrderCheck{OrderID: cmd.OrderID, Problems: []trdapi.OpeningProblem{{Code: kernel.CodeSchemaInvalid, Path: "/args/lines", Reason: "1 to 500 lines"}}}, nil
}

// The check route takes the command's own body and answers its problems with 200; a body that is not the
// command's form, a command without a check and an unknown context are refused, and nothing is asked.
func TestCheckRouteAnswersTheProblemsOfACommand(t *testing.T) {
	trd := &checkingTRD{}
	h, err := New(Config{
		EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: trd, PUR: struct{ PUR }{},
		Verifier: tokens{"Bearer human": alice, "Bearer ai": agentAI}, Clock: application.Clock(fixedClock{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	const route = "/api/brant/v1/trd/commands/" + trdapi.CommandRecordOpeningOrder
	body := `{"contract":"` + trdapi.Contract + `","command":"order.opening.record","idempotency_key":"k1","args":{"order_id":"order.old.1","old_number":"SO 17"}}`
	a := call(t, h, http.MethodPost, route+"/check", "Bearer human", body)
	problems, _ := a.body["problems"].([]any)
	if a.status != http.StatusOK || a.body["ok"] != true || a.body["order_id"] != "order.old.1" || len(problems) != 1 ||
		problems[0].(map[string]any)["path"] != "/args/lines" {
		t.Fatalf("check %d %v", a.status, a.body)
	}
	if len(trd.asked) != 1 || trd.asked[0].OldNumber != "SO 17" || trd.asked[0].IdempotencyKey != "k1" {
		t.Fatalf("asked %+v", trd.asked)
	}
	for name, c := range map[string]struct {
		path, token, body, code string
		status                  int
	}{
		"unknown member": {route + "/check", "Bearer human", strings.Replace(body, `"old_number"`, `"number"`, 1), kernel.CodeSchemaInvalid, http.StatusUnprocessableEntity},
		"no check":       {"/api/brant/v1/trd/commands/order.cancel/check", "Bearer human", body, kernel.CodeNotFound, http.StatusNotFound},
		"no context":     {"/api/brant/v1/xyz/commands/order.opening.record/check", "Bearer human", body, kernel.CodeNotFound, http.StatusNotFound},
		"AI actor":       {route + "/check", "Bearer ai", body, kernel.CodePermissionDenied, http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			if a := call(t, h, http.MethodPost, c.path, c.token, c.body); a.status != c.status || a.body["code"] != c.code {
				t.Fatalf("%d %v", a.status, a.body)
			}
		})
	}
	if len(trd.asked) != 1 {
		t.Fatalf("a refused body was checked: %+v", trd.asked)
	}
}

// An order view of an opening order leaves the members of a quote out; one of a quote states them.
func TestOrderViewLeavesTheQuoteOfAnOpeningOrderOut(t *testing.T) {
	opening := string(okView(trdapi.OrderView{OrderID: "order.1", Origin: trdapi.OriginOpening}))
	if strings.Contains(opening, "business_revision") || strings.Contains(opening, "acceptance") || strings.Contains(opening, "quote_id") {
		t.Fatalf("opening order %s", opening)
	}
	quoted := string(okView(trdapi.OrderView{OrderID: "order.1", QuoteID: "quote.1", BusinessRevision: 1, AcceptanceVersion: 2}))
	if !strings.Contains(quoted, `"business_revision":1`) || !strings.Contains(quoted, `"acceptance_version":2`) || strings.Contains(quoted, "origin") {
		t.Fatalf("order of a quote %s", quoted)
	}
}
