package channel

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-bento-go/eventing"
	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/application"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// fakeChannel holds messages between two companies and writes down each call with the company and actor it ran as.
type fakeChannel struct {
	t       *testing.T
	waiting []string
	deliver map[string]error // what the addressee answers about a message
	settle  error
	calls   []string
}

func (f *fakeChannel) note(ctx context.Context, what string) {
	f.t.Helper()
	p, err := identity.FromContext(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	f.calls = append(f.calls, p.Scope.String()+" "+p.Actor.String()+" "+what)
}

func (f *fakeChannel) Waiting(ctx context.Context, to string) (*application.Parcel, error) {
	f.note(ctx, "waiting for "+to)
	if len(f.waiting) == 0 {
		return nil, nil
	}
	return &application.Parcel{MessageID: f.waiting[0], To: to}, nil
}

func (f *fakeChannel) Deliver(ctx context.Context, p application.Parcel) error {
	f.note(ctx, "deliver "+p.MessageID)
	return f.deliver[p.MessageID]
}

func (f *fakeChannel) Settle(ctx context.Context, p application.Parcel, refusal *kernel.Rejection) error {
	what := "delivered"
	if refusal != nil {
		what = refusal.Code
	}
	f.note(ctx, "settle "+p.MessageID+" "+what)
	if f.settle != nil {
		return f.settle
	}
	if refusal == nil {
		f.waiting = f.waiting[1:]
	}
	return nil
}

func sealed(scope, payload string) eventing.Envelope {
	return eventing.Envelope{ID: "evt-1", Source: api.Source, Type: api.EventMessageSealed, Scope: scope, Payload: []byte(payload)}
}

// The carrier works in the two companies of one tenant in turn, as system:ico.channel of each: it takes what waits in the
// one, gives it to the other and settles it in the first, in order, until nothing waits. A refusal is settled and holds up
// what follows. What is no answer of the other company — that something else changed first, a database that is away —
// settles nothing and is tried again.
func TestTheCarrierTakesWhatWaitsFromOneCompanyToTheOther(t *testing.T) {
	const from, to = "tenant.1/company.B system:ico.channel ", "tenant.1/company.A system:ico.channel "
	away := errors.New("connection refused")
	refusal := api.Reject(api.CodeCounterpartNotOpen, "/", "not open")
	for name, c := range map[string]struct {
		deliver map[string]error
		settle  error
		want    []string
		err     error
	}{
		"all of it": {want: []string{from + "waiting for company.A", to + "deliver m1", from + "settle m1 delivered", from + "waiting for company.A", to + "deliver m2",
			from + "settle m2 delivered", from + "waiting for company.A"}},
		"a refusal": {deliver: map[string]error{"m1": refusal}, want: []string{from + "waiting for company.A", to + "deliver m1", from + "settle m1 COUNTERPART_NOT_OPEN"}},
		"another change came first": {deliver: map[string]error{"m1": kernel.Reject(kernel.CodeVersionConflict, "/", "")}, err: kernel.Reject(kernel.CodeVersionConflict, "/", ""),
			want: []string{from + "waiting for company.A", to + "deliver m1"}},
		"the other company is away": {deliver: map[string]error{"m1": away}, err: away, want: []string{from + "waiting for company.A", to + "deliver m1"}},
		"it dies before it settled": {settle: away, err: away, want: []string{from + "waiting for company.A", to + "deliver m1", from + "settle m1 delivered"}},
	} {
		f := &fakeChannel{t: t, waiting: []string{"m1", "m2"}, deliver: c.deliver, settle: c.settle}
		carrier := Carrier(f)
		if carrier.Source != "idp-brant.ico" || carrier.Type != "idp-brant.ico.message_sealed.v1" || carrier.Name != "ico.channel" {
			t.Fatalf("%+v", carrier)
		}
		err := carrier.Carry(context.Background(), sealed("tenant.1/company.B", `{"counterpart_company_id": "company.A"}`))
		if (err == nil) != (c.err == nil) || err != nil && !strings.Contains(err.Error(), c.err.Error()) {
			t.Errorf("%s: %v, want %v", name, err, c.err)
		}
		if !slices.Equal(f.calls, c.want) {
			t.Errorf("%s:\n%s\nwant\n%s", name, strings.Join(f.calls, "\n"), strings.Join(c.want, "\n"))
		}
	}
}

// An event that does not say in which company and for which one something waits is carried nowhere.
func TestTheCarrierRefusesAnEventWithoutTwoCompanies(t *testing.T) {
	for name, e := range map[string]eventing.Envelope{
		"no scope":      sealed("", `{"counterpart_company_id": "company.A"}`),
		"no company":    sealed("tenant.1/company.B", `{}`),
		"not a name":    sealed("tenant.1/company.B", `{"counterpart_company_id": "tenant.2/company.A"}`),
		"not an object": sealed("tenant.1/company.B", `[]`),
	} {
		f := &fakeChannel{t: t}
		if err := Carrier(f).Carry(context.Background(), e); err == nil || len(f.calls) != 0 {
			t.Errorf("%s: %v, %v", name, err, f.calls)
		}
	}
}
