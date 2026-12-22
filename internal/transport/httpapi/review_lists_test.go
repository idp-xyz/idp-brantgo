package httpapi

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-bento-go/application"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// reviewedPUR and reviewedFUL record the query their review lists and PUR's order coverage are asked.
type reviewedPUR struct {
	PUR
	asked []any
}

func (f *reviewedPUR) ListAllocationReviews(_ context.Context, q purapi.AllocationReviewListQuery) (purapi.AllocationReviewPage, error) {
	f.asked = append(f.asked, q)
	return purapi.AllocationReviewPage{AllocationReviews: []purapi.AllocationReviewSummary{
		{ReviewID: "alr.2", OrderID: "order.1", OrderRevision: 2, Cause: "order_amended", Status: "open", RowVersion: 1, ResponsibleRole: "purchaser",
			ItemCount: 0, OpenedAt: time.Date(2026, 12, 22, 1, 2, 3, 0, time.UTC)},
		{ReviewID: "alr.1", OrderID: "order.1", OrderRevision: 1, Status: "settled", SettledBy: &kernel.ActorRef{Kind: kernel.ActorHuman, ID: "u1"}},
	}, Next: "next.1"}, nil
}

func (f *reviewedPUR) OrderCoverage(_ context.Context, q purapi.OrderCoverageQuery) (purapi.OrderCoverage, error) {
	if err := q.Validate(); err != nil {
		return purapi.OrderCoverage{}, err
	}
	f.asked = append(f.asked, q)
	return purapi.OrderCoverage{Orders: []purapi.CoveredOrder{{OrderID: "order.1", OrderRevision: 2, LineCount: 3, PartlyLines: 2, UnallocatedLines: 1}}}, nil
}

type reviewedFUL struct {
	FUL
	asked []any
}

func (f *reviewedFUL) ListReviews(_ context.Context, q fulapi.ShipmentReviewListQuery) (fulapi.ShipmentReviewPage, error) {
	f.asked = append(f.asked, q)
	return fulapi.ShipmentReviewPage{}, nil
}

// The reads of the page 供需分配 and of the workbench's review queues (owner 2026-12-22): each needs a token, refuses a
// malformed query before the context is asked, hands every filter to the member it names, and writes what the context
// answers — a number that is zero included, for a client counts on it. order_coverage takes order_id once per order,
// in the order they are named, and nothing else: a value its query string cannot carry is refused, not left out.
func TestReviewListAndCoverageRoutes(t *testing.T) {
	pur, ful := &reviewedPUR{}, &reviewedFUL{}
	h, err := New(Config{EVD: struct{ EVD }{}, PTY: struct{ PTY }{}, CAT: struct{ CAT }{}, INQ: &fakeINQ{}, POL: struct{ POL }{}, REF: struct{ REF }{},
		SUP: struct{ SUP }{}, CST: struct{ CST }{}, TRD: struct{ TRD }{}, PUR: pur, FUL: ful, Verifier: tokens{"Bearer good": alice},
		Clock: application.Clock(fixedClock{})})
	if err != nil {
		t.Fatal(err)
	}
	const page = "&after=a&limit=7"
	for _, r := range []struct {
		route, query string
		malformed    []string
		want         any
	}{
		{purReviews, "status=open&cause=order_amended&order_id=o.1" + page, []string{"commitment_id=c.1", "q=x", "status=open&status=settled",
			"cause=", "limit=0", "limit=201", "after=a&after=b"},
			purapi.AllocationReviewListQuery{Status: "open", Cause: "order_amended", OrderID: "o.1", After: "a", Limit: 7}},
		{fulReviews, "status=settled&cause=order_cancelled&order_id=o.1" + page, []string{"shipment_id=s.1", "q=x", "order_id=o.1&order_id=o.2",
			"status=", "limit=x"},
			fulapi.ShipmentReviewListQuery{Status: "settled", Cause: "order_cancelled", OrderID: "o.1", After: "a", Limit: 7}},
		{purCoverage, "order_id=o.2&order_id=o.1", []string{"", "order_id=", "order_id=o.1&order_id=o.1", "order_id=o.1&limit=5", "after=a", "order=o.1",
			"order_id=o.1&order_id=%zz", "order_id=o.1;order_id=o.2", "order_id=a+b", strings.Repeat("order_id=o&", purapi.MaxCoverageOrders+1)},
			purapi.OrderCoverageQuery{OrderIDs: []string{"o.2", "o.1"}}},
	} {
		if a := call(t, h, "GET", r.route+"?"+r.query, "", ""); a.status != 401 {
			t.Errorf("%s without a token: %d", r.route, a.status)
		}
		for _, query := range r.malformed {
			if a := call(t, h, "GET", r.route+"?"+query, "Bearer good", ""); a.status != 422 || a.body["code"] != "SCHEMA_INVALID" {
				t.Errorf("%s?%s: %d %v", r.route, query, a.status, a.body)
			}
		}
		if len(pur.asked)+len(ful.asked) != 0 {
			t.Fatalf("%s: the context was asked a malformed query: %v %v", r.route, pur.asked, ful.asked)
		}
		a := call(t, h, "GET", r.route+"?"+r.query, "Bearer good", "")
		if asked := slices.Concat(pur.asked, ful.asked); a.status != 200 || a.body["ok"] != true || len(asked) != 1 || !reflect.DeepEqual(asked[0], r.want) {
			t.Errorf("%s?%s: %d %v; asked %+v, want %+v", r.route, r.query, a.status, a.body, asked, r.want)
		}
		pur.asked, ful.asked = nil, nil
		switch r.route {
		case purReviews:
			list, _ := a.body["allocation_reviews"].([]any)
			if len(list) != 2 || a.body["next"] != "next.1" {
				t.Fatalf("a page of reviews is written %v", a.body)
			}
			first, second := list[0].(map[string]any), list[1].(map[string]any)
			if first["item_count"] != float64(0) || first["opened_at"] != "2026-12-22T01:02:03.000000Z" || first["settled_by"] != nil || first["superseded_by"] != nil ||
				second["settled_by"].(map[string]any)["id"] != "u1" {
				t.Errorf("the reviews are written %v", list)
			}
		case fulReviews:
			if len(a.body) != 1 {
				t.Errorf("a page without an entry is written %v", a.body)
			}
		case purCoverage:
			list, _ := a.body["orders"].([]any)
			if len(list) != 1 {
				t.Fatalf("the coverage is written %v", a.body)
			}
			if o := list[0].(map[string]any); o["allocated_lines"] != float64(0) || o["partly_lines"] != float64(2) || o["excess_lines"] != float64(0) || o["code"] != nil {
				t.Errorf("a covered order is written %v", o)
			}
		}
	}
}

// The order snapshot's answer has its structure in the contract (owner 2026-12-22): a page that reserves credit for an
// amendment reads from it the order revision and hash the amendment would make, which no other read states.
func TestOrderSnapshotStatesWhatAnAmendmentProposes(t *testing.T) {
	raw, err := OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]struct {
			Get struct {
				Responses map[string]struct {
					Content map[string]struct {
						Schema struct {
							Properties map[string]struct {
								Items struct {
									Properties map[string]struct {
										Properties map[string]any `json:"properties"`
									} `json:"properties"`
								} `json:"items"`
							} `json:"properties"`
						} `json:"schema"`
					} `json:"content"`
				} `json:"responses"`
			} `json:"get"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	proposed := doc.Paths["/api/brant/v1/trd/orders/{id}/snapshot"].Get.Responses["200"].Content["application/json"].Schema.Properties["proposed"].Items.Properties
	for _, member := range []string{"amendment_id", "amendment_hash", "amendment_status", "credit_portion_minor", "stages", "code"} {
		if _, ok := proposed[member]; !ok {
			t.Errorf("a proposed revision states no %s: %v", member, proposed)
		}
	}
	for _, member := range []string{"order_id", "order_revision", "order_hash"} {
		if proposed["binding"].Properties[member] == nil {
			t.Errorf("a proposed revision's binding states no %s: %v", member, proposed["binding"])
		}
	}
}
