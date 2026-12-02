package httpapi

import (
	"context"
	"reflect"
	"testing"

	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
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
