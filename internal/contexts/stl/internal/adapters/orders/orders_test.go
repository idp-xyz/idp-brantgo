package orders

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"

	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
)

// snapshots answers OrderSnapshotLookups for the orders it holds, by status.
type snapshots struct {
	status map[string]string
	asked  [][]string
}

func (s *snapshots) ResolveOrderSnapshots(_ context.Context, ids []string) (map[string]trdapi.OrderSnapshotFact, error) {
	if err := trdapi.ValidateOrderIDs(ids); err != nil {
		return nil, err
	}
	s.asked = append(s.asked, ids)
	out := map[string]trdapi.OrderSnapshotFact{}
	for _, id := range ids {
		if st, ok := s.status[id]; ok {
			out[id] = trdapi.OrderSnapshotFact{Binding: trdapi.OrderBinding{OrderID: id, OrderRevision: 1}, Status: st}
		}
	}
	return out, nil
}

// sighted answers OrderSightLookups as well: the orders it holds whatever their state.
type sighted struct{ snapshots }

func (s *sighted) ReadableOrders(_ context.Context, ids []string) (map[string]bool, error) {
	if err := trdapi.ValidateOrderIDs(ids); err != nil {
		return nil, err
	}
	s.asked = append(s.asked, ids)
	out := map[string]bool{}
	for _, id := range ids {
		if _, ok := s.status[id]; ok {
			out[id] = true
		}
	}
	return out, nil
}

// STL's port asks TRD which orders the caller reads for a list read (order_result.list, ui-reads-d): through
// OrderSightLookups when TRD's lookups publish them, otherwise through OrderSnapshotLookups, where a draft is not
// readable; in batches of at most MaxOrderRefs, so that a page of 201 rows (a page of 200 and the row that says
// whether one follows) is asked in two.
func TestReadableOrdersAskTRDInBatches(t *testing.T) {
	ids := make([]string, 0, trdapi.MaxOrderRefs+1)
	status := map[string]string{}
	for i := range trdapi.MaxOrderRefs + 1 {
		id := fmt.Sprintf("order.%03d", i)
		ids = append(ids, id)
		switch i % 3 {
		case 0:
			status[id] = "active"
		case 1:
			status[id] = "draft"
		}
	}
	want := map[string]bool{}
	for id, st := range status {
		want[id] = true
		if st == "draft" {
			delete(want, id)
		}
	}
	snap := &snapshots{status: status}
	got, err := TRD{Lookups: snap}.ReadableOrders(context.Background(), ids)
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("through the snapshots: %d readable, %v; want %d", len(got), err, len(want))
	}
	if len(snap.asked) != 2 || len(snap.asked[0]) != trdapi.MaxOrderRefs || len(snap.asked[1]) != 1 {
		t.Errorf("the snapshots were asked %d times", len(snap.asked))
	}
	sight := &sighted{snapshots{status: status}}
	got, err = TRD{Lookups: sight}.ReadableOrders(context.Background(), ids)
	for id := range status {
		want[id] = true // the sight alone: a draft is readable (no result row is ever made for one)
	}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("through the sight: %d readable, %v; want %d", len(got), err, len(want))
	}
	if len(sight.asked) != 2 || !slices.Equal(slices.Concat(sight.asked...), ids) {
		t.Errorf("the sight was asked %d times", len(sight.asked))
	}
	if got, err := (TRD{Lookups: sight}).ReadableOrders(context.Background(), nil); err != nil || len(got) != 0 {
		t.Errorf("no order: %v %v", got, err)
	}
	if _, err := (TRD{Lookups: sight}).ReadableOrders(context.Background(), []string{"bad id"}); err == nil {
		t.Errorf("an ID TRD refuses: no error")
	}
}
