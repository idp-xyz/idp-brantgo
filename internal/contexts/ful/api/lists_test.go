package api

import (
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The page of shipment reviews takes what its contract says and refuses the rest at its member.
func TestShipmentReviewListQuery(t *testing.T) {
	cursor := kernel.ListCursor{At: time.Unix(1, 0), ID: "shr.1"}.String()
	for path, qs := range map[string][]ShipmentReviewListQuery{
		"": {{}, {Status: ReviewOpen}, {Status: ReviewSettled, Cause: CauseOrderAmended, OrderID: "order.1", After: cursor, Limit: kernel.MaxListPage},
			{Status: ReviewSuperseded, Cause: CauseOrderCancelled}, {Cause: CauseOrderRemainderClosed}},
		"/status":   {{Status: "closed"}, {Status: "OPEN"}},
		"/cause":    {{Cause: "order_activated"}},
		"/order_id": {{OrderID: "a b"}},
		"/after":    {{After: "x"}},
		"/limit":    {{Limit: -1}, {Limit: kernel.MaxListPage + 1}},
	} {
		for _, q := range qs {
			got := ""
			if err := q.Validate(); err != nil {
				rej, ok := kernel.AsRejection(err)
				if !ok || rej.Code != kernel.CodeSchemaInvalid {
					t.Fatalf("%+v: %v", q, err)
				}
				got = rej.Fields[0].Path
			}
			if got != path {
				t.Errorf("%+v is refused at %q, want %q", q, got, path)
			}
		}
	}
}
