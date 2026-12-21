package orders

import (
	"context"
	"errors"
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
