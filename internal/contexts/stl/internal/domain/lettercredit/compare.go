package lettercredit

import (
	"slices"
	"strconv"
	"strings"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// What a review finds between a letter of credit and the orders it covers. FindingOther is a person's.
const (
	FindingOrderEnded       = "order_ended"
	FindingApplicant        = "applicant"
	FindingCurrency         = "currency"
	FindingNoStage          = "no_stage"
	FindingAmountShort      = "amount_short"
	FindingAmountOver       = "amount_over"
	FindingLatestShipment   = "latest_shipment"
	FindingExpiry           = "expiry"
	FindingPresentationDays = "presentation_days"
	FindingDeliveryDate     = "delivery_date"
	FindingIncoterm         = "incoterm"
	FindingPortOfLoading    = "port_of_loading"
	FindingPortOfDischarge  = "port_of_discharge"
	FindingInsurance        = "insurance_document"
	FindingPartialShipments = "partial_shipments"
	FindingOther            = "other"
)

// Order is a covered order as the review compares it: what TRD states of its current revision and how FUL ships it. Needed is
// what its payment stages by letter of credit come to, in the order's currency, and Other what the order's other letters of
// credit give in it: the amounts accepted ones cover, and what was drawn under closed ones. ShipBy is the day the goods are
// promised to be handed over, "" when the promise is no such day; Promise says in words what it is. Place is the named place
// of the Incoterm. Shipments counts the order's shipments that stand.
type Order struct {
	ID         string
	Revision   int64
	Hash       string
	Status     string
	Ended      bool
	CustomerID string
	Needed     kernel.Money
	Other      kernel.Money
	Incoterm   string
	Place      string
	ShipBy     string
	Promise    string
	Shipments  int
}

// Difference is one difference between a letter of credit's terms and an order ("" when it is about the terms themselves):
// what the letter of credit states and what the order needs. MustAmend keeps the letter of credit from being accepted; a
// difference that does not is a note for a person.
type Difference struct {
	Code      string
	OrderID   string
	MustAmend bool
	Stated    string
	Expected  string
	Text      string
}

// loadsAt and dischargesAt are the Incoterms whose named place is where the goods are loaded, and those whose named place is
// where they arrive.
var (
	loadsAt      = []string{"FCA", "FAS", "FOB"}
	dischargesAt = []string{"CPT", "CIP", "CFR", "CIF", "DAP", "DPU", "DDP"}
	sellerInsure = []string{"CIP", "CIF"}
)

// Compare lists what terms t state otherwise than the orders they cover need, in the order the letter of credit names them. It
// judges data only: the goods description, the wording of documents and conditions, and transhipment are for a person.
func Compare(t Terms, orders []Order) []Difference {
	var out []Difference
	lastDay := ""
	for _, c := range t.Orders {
		i := slices.IndexFunc(orders, func(o Order) bool { return o.ID == c.OrderID })
		if i < 0 {
			continue // the caller refuses an order TRD does not show before it compares
		}
		o := orders[i]
		add := func(code string, must bool, stated, expected, text string) {
			out = append(out, Difference{Code: code, OrderID: o.ID, MustAmend: must, Stated: stated, Expected: expected, Text: text})
		}
		if o.Ended {
			add(FindingOrderEnded, true, "", o.Status, "The order has ended")
		}
		if t.ApplicantID != o.CustomerID {
			add(FindingApplicant, true, t.ApplicantID, o.CustomerID, "The applicant is not the order's customer")
		}
		if covered := t.money(c.AmountMinor); covered.Currency() != o.Needed.Currency() {
			add(FindingCurrency, true, t.Currency, o.Needed.Currency().Code(), "A letter of credit pays for an order in the order's currency only")
		} else {
			compareAmount(t, o, covered, add)
		}
		if o.ShipBy == "" {
			add(FindingDeliveryDate, false, t.LatestShipment, o.Promise, "The order promises no day the goods are handed over: compare it with the latest shipment date")
		} else {
			lastDay = max(lastDay, o.ShipBy)
			if t.LatestShipment != "" && o.ShipBy > t.LatestShipment {
				add(FindingLatestShipment, true, t.LatestShipment, o.ShipBy, "The goods are promised after the latest shipment date")
			}
			if o.ShipBy > t.ExpiresOn {
				add(FindingExpiry, true, t.ExpiresOn, o.ShipBy, "The goods are promised after the letter of credit expires")
			}
		}
		if t.Incoterm != "" && t.Incoterm != o.Incoterm {
			add(FindingIncoterm, true, t.Incoterm, o.Incoterm, "The letter of credit names another Incoterm")
		}
		switch {
		case slices.Contains(loadsAt, o.Incoterm):
			comparePort(FindingPortOfLoading, t.PortOfLoading, o.Place, add)
		case slices.Contains(dischargesAt, o.Incoterm):
			comparePort(FindingPortOfDischarge, t.PortOfDischarge, o.Place, add)
		}
		if !slices.Contains(sellerInsure, o.Incoterm) && slices.ContainsFunc(t.Documents, func(d RequiredDocument) bool { return d.Kind == DocumentInsurancePolicy }) {
			add(FindingInsurance, true, DocumentInsurancePolicy, o.Incoterm, "Under this Incoterm the customer insures: we have no insurance document to present")
		}
		if t.PartialShipments == Prohibited && o.Shipments > 1 {
			add(FindingPartialShipments, true, Prohibited, strconv.Itoa(o.Shipments)+" shipments", "The order goes in more than one shipment")
		}
	}
	if t.PartialShipments == Prohibited && len(t.Orders) > 1 {
		out = append(out, Difference{Code: FindingPartialShipments, MustAmend: true, Stated: Prohibited, Expected: strconv.Itoa(len(t.Orders)) + " orders",
			Text: "Each order has a shipment of its own, and one presentation holds the documents of one shipment"})
	}
	if t.LatestShipment != "" {
		lastDay = t.LatestShipment
	}
	switch {
	case lastDay == "":
	case lastDay <= t.ExpiresOn:
		if left := DaysBetween(lastDay, t.ExpiresOn); left < t.PresentationDays {
			out = append(out, Difference{Code: FindingPresentationDays, MustAmend: left == 0, Stated: strconv.Itoa(left), Expected: strconv.Itoa(t.PresentationDays),
				Text: "Days left to present documents after a shipment on " + lastDay + ", before the letter of credit expires on " + t.ExpiresOn})
		}
	case lastDay == t.LatestShipment:
		out = append(out, Difference{Code: FindingExpiry, MustAmend: true, Stated: t.ExpiresOn, Expected: lastDay,
			Text: "The letter of credit expires before its latest shipment date"})
	}
	return out
}

// compareAmount compares what the letters of credit give order o with what its stages by letter of credit need. The plus
// tolerance lets us draw more, but nobody owes it, so what only the tolerance reaches is a note: until it is amended the
// shipment stays blocked for the rest.
func compareAmount(t Terms, o Order, covered kernel.Money, add func(code string, must bool, stated, expected, text string)) {
	if o.Needed.Sign() <= 0 {
		add(FindingNoStage, true, covered.String(), "", "No payment stage of the order is paid by letter of credit")
		return
	}
	given, _ := covered.Add(o.Other)
	short, _ := o.Needed.Sub(given)
	switch {
	case short.Sign() > 0:
		most := covered.Decimal().Mul(kernel.DecimalFromInt(int64(100 + t.TolerancePlus)))
		must := most.Cmp(o.Needed.Decimal().Sub(o.Other.Decimal()).Mul(kernel.DecimalFromInt(100))) < 0
		text := "The letters of credit are " + short.String() + " short of what the order's payment stages need"
		if !must {
			text += ": only the plus tolerance reaches it"
		}
		add(FindingAmountShort, must, given.String(), o.Needed.String(), text)
	case short.Sign() < 0:
		add(FindingAmountOver, false, given.String(), o.Needed.String(), "The letters of credit cover "+short.Neg().String()+" more than the order needs")
	}
}

// comparePort compares a port of the letter of credit with the order's named place; anything but two UN/LOCODEs is for a person.
func comparePort(code, port, place string, add func(code string, must bool, stated, expected, text string)) {
	switch {
	case port == "":
	case !UNLocation(port) || !UNLocation(place):
		add(code, false, port, place, "Compare the port with the order's named place: they are not both UN/LOCODEs")
	case port != place:
		add(code, true, port, place, "The port is not the order's named place")
	}
}

// numbers lists finding numbers for a refusal.
func numbers(list []int) string {
	s := make([]string, len(list))
	for i, n := range list {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ", ")
}
