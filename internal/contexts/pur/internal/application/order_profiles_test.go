package application

import (
	"context"
	"errors"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// profileOrders answers ResolveOrders with what a test says TRD shows the caller.
type profileOrders struct {
	shown map[string]Order
	err   error
}

func (o profileOrders) ResolveOrders(context.Context, []string) (map[string]Order, error) {
	return o.shown, o.err
}

func (profileOrders) GuardOrder(context.Context, bentopg.Executor, OrderBinding) (OrderVerdict, error) {
	return OrderVerdict{}, errors.New("not asked")
}

// Review point 8 (S7-03, design 5.4): InspectionSubject v1 states the document profile TRD gives
// the order, and says so when TRD does not state it — an order TRD does not show the caller is
// REFERENCE_INVALID with the reason, a lookup TRD refused carries TRD's code on every line, and an
// error that is not a refusal is returned. Nothing TRD did not say is passed off as a profile, and
// no refusal is swallowed.
func TestOrderProfilesSayWhatTRDAnswered(t *testing.T) {
	ref := func(id string) api.CommitmentLineRef {
		return api.CommitmentLineRef{CommitmentID: id, OrderLineID: "L1"}
	}
	lines := func() map[api.CommitmentLineRef]api.CommitmentLine {
		return map[api.CommitmentLineRef]api.CommitmentLine{
			ref("c.apparel"): {Ref: ref("c.apparel"), OrderID: "order.apparel"},
			ref("c.generic"): {Ref: ref("c.generic"), OrderID: "order.generic"},
			ref("c.hidden"):  {Ref: ref("c.hidden"), OrderID: "order.hidden"},
		}
	}
	shown := map[string]Order{"order.apparel": {DocumentProfile: "apparel"}, "order.generic": {DocumentProfile: "generic"}}
	got := lines()
	if err := (Service{Upstream: Upstream{Orders: profileOrders{shown: shown}}}).orderProfiles(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	if a, g := got[ref("c.apparel")], got[ref("c.generic")]; a.DocumentProfile != "apparel" || a.ProfileCode != "" || g.DocumentProfile != "generic" ||
		g.ProfileCode != "" || g.ProfileReason != "" {
		t.Fatalf("stated profiles: %+v %+v", a, g)
	}
	if h := got[ref("c.hidden")]; h.DocumentProfile != "" || h.ProfileCode != kernel.CodeReferenceInvalid ||
		h.ProfileReason != "TRD shows the caller no order order.hidden" {
		t.Fatalf("an order TRD does not show: %+v", h)
	}

	got = lines()
	refused := kernel.Reject(kernel.CodePermissionDenied, "/", "")
	if err := (Service{Upstream: Upstream{Orders: profileOrders{err: refused}}}).orderProfiles(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	for r, l := range got {
		if l.DocumentProfile != "" || l.ProfileCode != kernel.CodePermissionDenied ||
			l.ProfileReason != "TRD refused the lookup of order "+l.OrderID+" (PERMISSION_DENIED)" {
			t.Fatalf("%v after a refused lookup: %+v", r, l)
		}
	}

	down := errors.New("connection reset")
	if err := (Service{Upstream: Upstream{Orders: profileOrders{err: down}}}).orderProfiles(context.Background(), lines()); !errors.Is(err, down) {
		t.Fatalf("an error that is no refusal: %v", err)
	}
}
