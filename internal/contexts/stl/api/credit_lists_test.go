package api

import (
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The closed contract of the credit and order result list queries (credit_lists.go, ui-reads-d): a query that names
// nothing is valid, and so is one that names every filter well; every filter that is set is of its closed set or form
// and is refused at the member it names; a period is of UTC timestamps, refused at /until when it holds nothing; the
// paging is refused at after or limit.
func TestCreditListQueriesRefuseWhatTheyDoNotAccept(t *testing.T) {
	const at, later = "2026-12-01T00:00:00Z", "2026-12-02T00:00:00.000001Z"
	for name, c := range map[string]struct {
		q    interface{ Validate() error }
		want string
	}{
		"no filter: customers":    {CustomerCreditListQuery{}, ""},
		"no filter: requests":     {LimitRequestListQuery{}, ""},
		"no filter: reservations": {ReservationListQuery{}, ""},
		"no filter: decisions":    {DecisionListQuery{}, ""},
		"no filter: results":      {OrderResultListQuery{}, ""},
		"every filter: customers": {CustomerCreditListQuery{PartyID: "customer.1", LimitStatus: LimitStatusNone, RequestPending: true, Search: "cust",
			Limit: kernel.MaxListPage}, ""},
		"every filter: requests": {LimitRequestListQuery{PartyID: "customer.1", Status: RequestRejected, From: at, Until: later, Search: "limit",
			Limit: 1}, ""},
		"every filter: reservations": {ReservationListQuery{PartyID: "customer.1", OrderID: "order.1", Status: ReservationReleased, From: at,
			Until: later, Search: "res"}, ""},
		"every filter: decisions": {DecisionListQuery{PartyID: "customer.1", OrderID: "order.1", Status: DecisionReleased, From: at, Until: later,
			Search: "dec"}, ""},
		"every filter: results": {OrderResultListQuery{OrderID: "order.1", Status: ResultSettled, From: at, Until: later, Search: "order"}, ""},

		"customer party":        {CustomerCreditListQuery{PartyID: "a b"}, "/party_id"},
		"customer limit status": {CustomerCreditListQuery{LimitStatus: "expired"}, "/limit_status"},
		"customer limit, case":  {CustomerCreditListQuery{LimitStatus: "IN_FORCE"}, "/limit_status"},
		"customer search":       {CustomerCreditListQuery{Search: "\t"}, "/q"},
		"customer after":        {CustomerCreditListQuery{After: "x"}, "/after"},
		"customer limit":        {CustomerCreditListQuery{Limit: kernel.MaxListPage + 1}, "/limit"},

		"request party":         {LimitRequestListQuery{PartyID: "-c"}, "/party_id"},
		"request status":        {LimitRequestListQuery{Status: "decided"}, "/status"},
		"request from, a date":  {LimitRequestListQuery{From: "2026-12-01"}, "/from"},
		"request until, offset": {LimitRequestListQuery{Until: "2026-12-01T00:00:00+08:00"}, "/until"},
		"request empty period":  {LimitRequestListQuery{From: at, Until: at}, "/until"},
		"request period back":   {LimitRequestListQuery{From: later, Until: at}, "/until"},
		"request search":        {LimitRequestListQuery{Search: " "}, "/q"},
		"request limit below":   {LimitRequestListQuery{Limit: -1}, "/limit"},

		"reservation party":       {ReservationListQuery{PartyID: "c/1"}, "/party_id"},
		"reservation order":       {ReservationListQuery{OrderID: "o 1"}, "/order_id"},
		"reservation state":       {ReservationListQuery{Status: StateExpired}, "/status"},
		"reservation from":        {ReservationListQuery{From: "soon"}, "/from"},
		"reservation empty":       {ReservationListQuery{From: later, Until: later}, "/until"},
		"reservation after":       {ReservationListQuery{After: "x"}, "/after"},
		"reservation limit above": {ReservationListQuery{Limit: kernel.MaxListPage + 1}, "/limit"},

		"decision party":  {DecisionListQuery{PartyID: "c 1"}, "/party_id"},
		"decision order":  {DecisionListQuery{OrderID: "-o"}, "/order_id"},
		"decision state":  {DecisionListQuery{Status: StateExpired}, "/status"},
		"decision until":  {DecisionListQuery{Until: "2026-12-01"}, "/until"},
		"decision search": {DecisionListQuery{Search: "\n"}, "/q"},

		"result order":       {OrderResultListQuery{OrderID: "o/1"}, "/order_id"},
		"result status":      {OrderResultListQuery{Status: "closed"}, "/status"},
		"result reopened":    {OrderResultListQuery{Status: "reopened"}, "/status"},
		"result from":        {OrderResultListQuery{From: "2026-12-01"}, "/from"},
		"result empty":       {OrderResultListQuery{From: at, Until: at}, "/until"},
		"result search":      {OrderResultListQuery{Search: "\t"}, "/q"},
		"result after":       {OrderResultListQuery{After: "x"}, "/after"},
		"result limit above": {OrderResultListQuery{Limit: kernel.MaxListPage + 1}, "/limit"},
	} {
		if got := pathOf(c.q.Validate()); got != c.want {
			t.Errorf("%s: refused at %q, want %q", name, got, c.want)
		}
	}
	// A filter is checked before the paging, as on every STL list: the first refusal names the filter.
	if got := pathOf((DecisionListQuery{Status: "x", After: "x"}).Validate()); got != "/status" {
		t.Errorf("a bad status and a bad after: refused at %q", got)
	}
}

// The closed sets are the stored states and nothing derived: expired is a state a read judges, not a status a row
// stores, and a reopened result is open. The limit status names the two answers of the limit in force.
func TestCreditListStatusesAreTheStoredOnes(t *testing.T) {
	for name, c := range map[string]struct{ got, want []string }{
		"limit requests": {LimitRequestStatuses, []string{"requested", "published", "rejected"}},
		"reservations":   {ReservationStatuses, []string{"reserved", "consumed", "released"}},
		"decisions":      {DecisionStatuses, []string{"open", "released", "rejected"}},
		"order results":  {OrderResultStatuses, []string{"open", "reviewed", "settled"}},
		"limit statuses": {LimitStatuses, []string{"in_force", "none"}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: %v, want %v", name, c.got, c.want)
		}
	}
	from, until := (OrderResultListQuery{From: "2026-12-01T08:00:00.123456Z", Until: "2026-12-31T00:00:00Z"}).Period()
	if from == nil || until == nil || !from.Equal(time.Date(2026, 12, 1, 8, 0, 0, 123456000, time.UTC)) ||
		!until.Equal(time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("a closing period bounds %v, %v", from, until)
	}
	for _, q := range []interface {
		Period() (*time.Time, *time.Time)
	}{LimitRequestListQuery{}, ReservationListQuery{}, DecisionListQuery{},
		OrderResultListQuery{}} {
		if from, until := q.Period(); from != nil || until != nil {
			t.Errorf("%T without a period bounds %v, %v", q, from, until)
		}
	}
}
