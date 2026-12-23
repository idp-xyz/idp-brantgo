package httpapi

import (
	"context"
	"reflect"
	"testing"

	"go.idp.xyz/idp-bento-go/application"
	icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

type fakeICO struct {
	ICO
	asked []icoapi.PlacementQuery
}

func (f *fakeICO) GetPlacement(_ context.Context, q icoapi.PlacementQuery) (icoapi.PlacementView, error) {
	f.asked = append(f.asked, q)
	if q.OrderID == "order.none" {
		return icoapi.PlacementView{}, kernel.Reject(kernel.CodeNotFound, "/id", "")
	}
	return icoapi.PlacementView{OrderID: q.OrderID, OrderStatus: "active", Refusal: &icoapi.Refusal{Code: icoapi.CodeAgreementNotInForce, Path: "/args/agreement_id", Reason: "ended"},
		Lines: []icoapi.PlacementLineView{{LineID: "L1", Quantity: "10", HeldElsewhere: "4", Open: "6"}}}, nil
}

// What an internal order can take of an export order is asked by the order's ID, with an agreement, an internal order or
// neither: another parameter, a repeated one or a query that does not parse is refused before ICO is asked. That nothing can
// be placed is part of the answer.
func TestThePlacementReadTakesAnAgreementOrAnInternalOrder(t *testing.T) {
	ico := &fakeICO{}
	h, err := New(Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: struct{ PUR }{}, ICO: ico, Verifier: tokens{"Bearer good": alice}, Clock: application.Clock(fixedClock{})})
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/brant/v1/ico/orders/order.1/placement"
	for _, query := range []string{"agreement=a.1", "agreement_id=a.1&agreement_id=a.2", "internal_order_id=i.1&internal_order_id=i.1", "agreement_id=", "limit=1", "x=%zz"} {
		if a := call(t, h, "GET", path+"?"+query, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" || len(ico.asked) != 0 {
			t.Errorf("?%s: %d %v; ICO was asked %v", query, a.status, a.body, ico.asked)
		}
	}
	for query, want := range map[string]icoapi.PlacementQuery{"": {OrderID: "order.1"}, "?agreement_id=a.1": {OrderID: "order.1", AgreementID: "a.1"},
		"?internal_order_id=i.1&agreement_id=a.1": {OrderID: "order.1", AgreementID: "a.1", InternalOrderID: "i.1"}} {
		ico.asked = nil
		a := call(t, h, "GET", path+query, "Bearer good", "")
		refusal := map[string]any{"code": "AGREEMENT_NOT_IN_FORCE", "path": "/args/agreement_id", "reason": "ended"}
		if a.status != 200 || a.body["ok"] != true || !reflect.DeepEqual(a.body["refusal"], refusal) || !reflect.DeepEqual(ico.asked, []icoapi.PlacementQuery{want}) {
			t.Errorf("%s: %d %v; ICO was asked %v", query, a.status, a.body, ico.asked)
		}
	}
	if a := call(t, h, "GET", "/api/brant/v1/ico/orders/order.none/placement", "Bearer good", ""); a.status != 404 {
		t.Errorf("an order ICO does not show: %d %v", a.status, a.body)
	}
}
