//go:build integration

package bootstrap_test

import (
	"encoding/json"
	"net/http"
	"testing"

	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
)

// secondCustomer adds customer.2 with a contact, a trading profile, an inquiry of its own and that inquiry's frozen
// costing, and returns the fixture's quote for it.
func (q *trdWorld) secondCustomer() trdapi.QuoteData {
	q.t.Helper()
	q.staffParty(q.author, "customer.2", []string{ptyapi.RoleCustomer}, ptyapi.Address{AddressID: "hq", Role: ptyapi.AddressBuyer, Address: "合成买方地址二"})
	q.contact(q.author, "contact.2", "customer.2", true, "src.1")
	saved, err := q.saveProfile(q.author, "customer.2", 0, 1, terms(q.payment), terms(q.trade), ptyapi.PinnedContact{ContactID: "contact.2", RowVersion: 2})
	q.must(err)
	_, err = q.publishProfile(q.reviewer, "customer.2", saved.RowVersion, 1)
	q.must(err)
	rfq, snap := q.freezeBasisOf("customer.2", "contact.2", "two", "120", "")
	d := q.data()
	d.CustomerRef, d.ContactRef = &trdapi.PartyRef{PartyID: "customer.2", Revision: 1}, &trdapi.ContactRef{ContactID: "contact.2", RowVersion: 2}
	d.TradingProfileRef = &trdapi.TradingProfileRef{PartyID: "customer.2", Revision: 1}
	d.CustomerAddressRefs = []trdapi.AddressRoleRef{{PartyID: "customer.2", PartyRevision: 1, AddressID: "hq"}}
	d.RfqRef = &trdapi.RfqRef{RfqID: "rfq.two", RowVersion: rfq}
	d.CostSnapshotRef = &trdapi.CostSnapshotRef{SnapshotID: snap.SnapshotID, ResultHash: snap.ResultHash}
	return d
}

// trd/orders states each order's customer, the one the quote it is sealed from names, and lists one customer's orders
// (owner 2026-12-22): order.one of customer.1 is active, order.two of customer.2 waits for its review's decision and
// order.three of customer.1 is a draft of another team. order.old is an opening order of customer.1, which has no quote:
// it states its own customer, its number in the old system and the cutoff.
func TestOrderListOfACustomer(t *testing.T) {
	q := newOrderWorld(t)
	q.activeOrder("one")
	two := q.secondCustomer()
	editor := q.author
	q.author = creator(q.world, "trd.mate", "trade")
	a := q.acceptedOn("two", two)
	o, err := q.c.TRD.PrepareOrder(q.author, q.prepareCmd("order.two", a))
	q.must(err)
	_, err = q.c.TRD.RequestOrderReview(q.author, q.requestCmd(o.ObjectID, o.RowVersion, "review.two"))
	q.must(err)
	q.author = creator(q.world, "trd.east", "east")
	q.prepared("three")
	q.author = editor
	q.openingRecorded("old", "SO-2025/017 a")
	draftOfFirst := func(r row) bool { return r["customer_id"] == "customer.1" && r["status"] == "draft" }

	l := newListProof(t, q.world, "trade", "editor", "trd.mate", "trd.read", "trd.audit")
	const orders = apiRoot + "/trd/orders"
	number := oneOf(l.reader, orders, "orders", is("order_id", "order.one"))["order_number"].(string)
	l.prove(t, provedList{route: orders, rows: "orders", id: by("order_id"), at: "updated_at", command: "trd/order.list", get: under(orders, "order_id"),
		filters: map[string]func(row) bool{
			"customer_id=customer.1":              is("customer_id", "customer.1"),
			"customer_id=customer.2":              is("order_id", "order.two"),
			"customer_id=customer.1&status=draft": draftOfFirst,
			"old_number=so-2025%2F017%20A":        is("order_id", "order.old"),
			"status=active":                       is("order_id", "order.one"),
			"quote_id=three":                      is("order_id", "order.three"),
			"order_number=" + number:              is("order_id", "order.one"),
			"open_review=true":                    func(r row) bool { return r["order_id"] == "order.two" || r["origin"] == "opening" },
		}})
	for order, customer := range map[string]string{"order.one": "customer.1", "order.two": "customer.2", "order.three": "customer.1"} {
		_, view := l.reader.do(http.MethodGet, orders+"/"+order, nil)
		var sealed struct {
			Quote struct {
				Data struct {
					Customer struct {
						ID string `json:"party_id"`
					} `json:"customer_ref"`
				} `json:"data"`
			} `json:"source_quote_snapshot"`
		}
		q.must(json.Unmarshal([]byte(view["snapshot"].(string)), &sealed))
		if listed := oneOf(l.reader, orders, "orders", is("order_id", order))["customer_id"]; listed != customer || sealed.Quote.Data.Customer.ID != customer {
			t.Errorf("%s: listed for %v, its quote names %s", order, listed, sealed.Quote.Data.Customer.ID)
		}
	}
	if old := oneOf(l.reader, orders, "orders", is("order_id", "order.old")); old["customer_id"] != "customer.1" || old["old_number"] != "SO-2025/017 a" ||
		old["cutoff_at"] == nil || old["quote_id"] != nil {
		t.Errorf("the opening order's row: %v", old)
	}
	if _, body := l.reader.do(http.MethodGet, orders+"?customer_id=customer.none", nil); body["orders"] != nil {
		t.Errorf("orders of an unknown customer: %v", body)
	}
}
