package orders

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/application"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// snapshots answers OrderSnapshotLookups only.
type snapshots struct{}

func (snapshots) ResolveOrderSnapshots(context.Context, []string) (map[string]trdapi.OrderSnapshotFact, error) {
	return map[string]trdapi.OrderSnapshotFact{}, nil
}

// sets answers OrderSightSetLookups as well, with set or err.
type sets struct {
	snapshots
	set trdapi.ReadableOrderSet
	err error
}

func (s sets) ReadableOrderSet(context.Context) (trdapi.ReadableOrderSet, error) { return s.set, s.err }

// STL's port gives order_result.list (ui-reads-d) every order the caller reads as TRD's OrderSightSetLookups answer
// it — all of the company's, or the orders named — and TRD's refusal as it is. Lookups that publish no such set are a
// failure, never an empty set or a fallback: nobody decided which orders the caller reads.
func TestReadableOrderSetIsTRDs(t *testing.T) {
	ctx := context.Background()
	got, err := TRD{Lookups: sets{set: trdapi.ReadableOrderSet{All: true}}}.ReadableOrderSet(ctx)
	if err != nil || !got.All || got.OrderIDs != nil {
		t.Errorf("every order: %+v %v", got, err)
	}
	got, err = TRD{Lookups: sets{set: trdapi.ReadableOrderSet{OrderIDs: []string{"order.1", "order.2"}}}}.ReadableOrderSet(ctx)
	if err != nil || got.All || !slices.Equal(got.OrderIDs, []string{"order.1", "order.2"}) {
		t.Errorf("two orders: %+v %v", got, err)
	}
	refused := kernel.Reject(kernel.CodePermissionDenied, "/", "")
	if _, err = (TRD{Lookups: sets{err: refused}}).ReadableOrderSet(ctx); !errors.Is(err, refused) {
		t.Errorf("TRD's refusal: %v", err)
	}
	if got, err = (TRD{Lookups: snapshots{}}).ReadableOrderSet(ctx); !errors.Is(err, ErrNoOrderSightSet) || got.All ||
		len(got.OrderIDs) != 0 {
		t.Errorf("lookups without the set: %+v %v", got, err)
	}
	var _ application.OrderSightSet = TRD{}
}

// NB-07: the port carries what the costing says the company supplies to the factory itself, line by line, and names
// the lines that have no costing cost where that leaves the question open.
func TestWhatTheCompanySuppliesIsTheCostingsPerLine(t *testing.T) {
	line := func(id, cost, supplied string) trdapi.OrderLine {
		return trdapi.OrderLine{LineID: id, CostMinor: cost, SuppliedMinor: supplied}
	}
	for name, c := range map[string]struct {
		fact trdapi.OrderSnapshotFact
		want *application.OrderSupplied
	}{
		"a generic order":           {trdapi.OrderSnapshotFact{DocumentProfile: "generic", Lines: []trdapi.OrderLine{line("L1", "500", "")}}, nil},
		"a generic one not costed":  {trdapi.OrderSnapshotFact{DocumentProfile: "generic", Lines: []trdapi.OrderLine{line("L1", "", "")}}, nil},
		"a full package":            {trdapi.OrderSnapshotFact{DocumentProfile: "apparel", Lines: []trdapi.OrderLine{line("L1", "500", ""), line("L2", "", "")}}, nil},
		"an opening apparel order":  {trdapi.OrderSnapshotFact{DocumentProfile: "apparel", Origin: trdapi.OriginOpening, Lines: []trdapi.OrderLine{line("L1", "", "")}}, nil},
		"a costing not shown":       {trdapi.OrderSnapshotFact{DocumentProfile: "apparel", Lines: []trdapi.OrderLine{line("L1", "", "")}}, &application.OrderSupplied{Unpriced: []string{"L1"}}},
		"cut, make and trim":        {trdapi.OrderSnapshotFact{DocumentProfile: "apparel", Lines: []trdapi.OrderLine{line("L1", "500", "200"), line("L2", "300", "120")}}, &application.OrderSupplied{LinesMinor: []string{"200", "120"}}},
		"with a line added by hand": {trdapi.OrderSnapshotFact{DocumentProfile: "apparel", Lines: []trdapi.OrderLine{line("L1", "500", "200"), line("L2", "", "")}}, &application.OrderSupplied{LinesMinor: []string{"200"}, Unpriced: []string{"L2"}}},
	} {
		if got := orderOf(c.fact).Supplied; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}
