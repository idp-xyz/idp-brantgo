package api

import (
	"fmt"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// refusedAt is the member err refuses with SCHEMA_INVALID, "" for no error.
func refusedAt(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		return ""
	}
	rej, ok := kernel.AsRejection(err)
	if !ok || rej.Code != kernel.CodeSchemaInvalid {
		t.Fatalf("refused %v", err)
	}
	return rej.Fields[0].Path
}

// The reads of the page 供需分配 take what their contracts say and refuse the rest at its member.
func TestAllocationReadQueries(t *testing.T) {
	cursor := kernel.ListCursor{At: time.Unix(1, 0), ID: "alr.1"}.String()
	for path, qs := range map[string][]AllocationReviewListQuery{
		"": {{}, {Status: ReviewOpen}, {Status: ReviewSettled, Cause: CauseOrderAmended, OrderID: "order.1", After: cursor, Limit: kernel.MaxListPage},
			{Status: ReviewSuperseded, Cause: CauseOrderCancelled}, {Cause: CauseOrderRemainderClosed}},
		"/status":   {{Status: "closed"}, {Status: "OPEN"}},
		"/cause":    {{Cause: "order_activated"}},
		"/order_id": {{OrderID: "a b"}},
		"/after":    {{After: "x"}},
		"/limit":    {{Limit: -1}, {Limit: kernel.MaxListPage + 1}},
	} {
		for _, q := range qs {
			if got := refusedAt(t, q.Validate()); got != path {
				t.Errorf("%+v is refused at %q, want %q", q, got, path)
			}
		}
	}
	many := func(n int) []string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprintf("order.%d", i)
		}
		return ids
	}
	for _, c := range []struct {
		ids  []string
		path string
	}{
		{many(1), ""}, {many(MaxCoverageOrders), ""}, {nil, "/order_id"}, {many(MaxCoverageOrders + 1), "/order_id"}, {[]string{"order.1", "a b"}, "/order_id"},
		{[]string{"order.1", ""}, "/order_id"}, {[]string{"order.1", "order.2", "order.1"}, "/order_id"},
	} {
		if got := refusedAt(t, OrderCoverageQuery{OrderIDs: c.ids}.Validate()); got != c.path {
			t.Errorf("the coverage of %d orders %v is refused at %q, want %q", len(c.ids), c.ids, got, c.path)
		}
	}
}
