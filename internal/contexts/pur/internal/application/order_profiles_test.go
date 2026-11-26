package application

import (
	"context"
	"errors"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// profiles answers OrderProfile v1 with what a test says TRD has, and counts the orders asked.
type profiles struct {
	orders map[string]string
	err    error
	asked  map[string]int
}

func (p profiles) OrderProfile(_ context.Context, _ bentopg.Executor, id string) (string, bool, error) {
	p.asked[id]++
	profile, known := p.orders[id]
	return profile, known, p.err
}

// Review point 8 (S7-03, design 5.4): InspectionSubject v1 states the document profile TRD's
// OrderProfile v1 gives the order — the order's, whoever asks, each order asked once — and says so
// when TRD has no such order (REFERENCE_INVALID with the reason). An error is returned, never
// turned into a profile; a PUR composed without the port states none.
func TestOrderProfilesSayWhatTRDAnswered(t *testing.T) {
	ref := func(id string) api.CommitmentLineRef {
		return api.CommitmentLineRef{CommitmentID: id, OrderLineID: "L1"}
	}
	lines := func() map[api.CommitmentLineRef]api.CommitmentLine {
		return map[api.CommitmentLineRef]api.CommitmentLine{
			ref("c.apparel"):  {Ref: ref("c.apparel"), OrderID: "order.apparel"},
			ref("c.apparel2"): {Ref: ref("c.apparel2"), OrderID: "order.apparel"},
			ref("c.generic"):  {Ref: ref("c.generic"), OrderID: "order.generic"},
			ref("c.gone"):     {Ref: ref("c.gone"), OrderID: "order.gone"},
		}
	}
	p := profiles{orders: map[string]string{"order.apparel": "apparel", "order.generic": "generic"}, asked: map[string]int{}}
	got := lines()
	if err := (Service{Upstream: Upstream{Profiles: p}}).orderProfiles(context.Background(), nil, got); err != nil {
		t.Fatal(err)
	}
	if a, a2, g := got[ref("c.apparel")], got[ref("c.apparel2")], got[ref("c.generic")]; a.DocumentProfile != "apparel" || a.ProfileCode != "" ||
		a2.DocumentProfile != "apparel" || g.DocumentProfile != "generic" || g.ProfileCode != "" || g.ProfileReason != "" {
		t.Fatalf("stated profiles: %+v %+v %+v", a, a2, g)
	}
	if h := got[ref("c.gone")]; h.DocumentProfile != "" || h.ProfileCode != kernel.CodeReferenceInvalid || h.ProfileReason != "TRD has no order order.gone" {
		t.Fatalf("an order TRD does not have: %+v", h)
	}
	if p.asked["order.apparel"] != 1 || len(p.asked) != 3 {
		t.Fatalf("each order is asked once: %v", p.asked)
	}

	down := errors.New("connection reset")
	if err := (Service{Upstream: Upstream{Profiles: profiles{err: down, asked: map[string]int{}}}}).orderProfiles(context.Background(), nil, lines()); !errors.Is(err, down) {
		t.Fatalf("an error: %v", err)
	}
	got = lines()
	if err := (Service{}).orderProfiles(context.Background(), nil, got); err != nil {
		t.Fatal(err)
	}
	for r, l := range got {
		if l.DocumentProfile != "" || l.ProfileCode != "" {
			t.Fatalf("%v without the port: %+v", r, l)
		}
	}
}
