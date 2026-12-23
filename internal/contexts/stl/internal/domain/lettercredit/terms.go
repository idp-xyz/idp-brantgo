package lettercredit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"strconv"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// How a letter of credit is available (UCP 600 article 6 b).
const (
	SightPayment    = "sight_payment"
	Negotiation     = "negotiation"
	Acceptance      = "acceptance"
	DeferredPayment = "deferred_payment"
)

// Whether partial shipments and transhipment are allowed.
const (
	Allowed    = "allowed"
	Prohibited = "prohibited"
)

// SilentPresentationDays is how many calendar days after the shipment documents may be presented when the letter of credit
// states no period (UCP 600 article 14 c).
const SilentPresentationDays = 21

// DocumentInsurancePolicy is the required document only a seller who insures the goods can present.
const DocumentInsurancePolicy = "insurance_policy"

// Bank is a bank as the letter of credit names it.
type Bank struct {
	Name string `json:"name"`
	BIC  string `json:"bic"`
}

// RequiredDocument is a document the letter of credit asks for: its kind, how many originals and copies, and the wording.
type RequiredDocument struct {
	Kind      string `json:"kind"`
	Originals int    `json:"originals"`
	Copies    int    `json:"copies"`
	Wording   string `json:"wording"`
}

// Cover is the part of the letter of credit's amount that pays for one order.
type Cover struct {
	OrderID     string `json:"order_id"`
	AmountMinor string `json:"amount_minor"`
}

// Terms are what a letter of credit states, as the bank advised or amended it. Amounts are integers in minor units of
// Currency, dates are calendar dates (YYYY-MM-DD, "" for none) and ports are text or UN/LOCODEs. PresentationDays holds the
// days in force: the stated ones, or SilentPresentationDays when PresentationStated is false.
type Terms struct {
	Number             string             `json:"number"`
	Form               string             `json:"form"`
	IssuingBank        Bank               `json:"issuing_bank"`
	AdvisingBank       Bank               `json:"advising_bank"`
	ApplicantID        string             `json:"applicant_id"`
	Currency           string             `json:"currency"`
	MinorUnits         int                `json:"minor_units"`
	AmountMinor        string             `json:"amount_minor"`
	TolerancePlus      int                `json:"tolerance_plus_percent"`
	ToleranceMinus     int                `json:"tolerance_minus_percent"`
	AvailableBy        string             `json:"available_by"`
	TenorDays          int                `json:"tenor_days,omitempty"`
	TenorFrom          string             `json:"tenor_from,omitempty"`
	IssuedOn           string             `json:"issued_on"`
	LatestShipment     string             `json:"latest_shipment_on,omitempty"`
	ExpiresOn          string             `json:"expires_on"`
	ExpiryPlace        string             `json:"expiry_place"`
	PresentationDays   int                `json:"presentation_days"`
	PresentationStated bool               `json:"presentation_days_stated"`
	PartialShipments   string             `json:"partial_shipments"`
	Transhipment       string             `json:"transhipment"`
	PortOfLoading      string             `json:"port_of_loading,omitempty"`
	PortOfDischarge    string             `json:"port_of_discharge,omitempty"`
	Incoterm           string             `json:"incoterm,omitempty"`
	Goods              string             `json:"goods_description"`
	Documents          []RequiredDocument `json:"documents"`
	Conditions         []string           `json:"additional_conditions"`
	Orders             []Cover            `json:"orders"`
}

// Money is minor units of currency code as terms and documents keep them; they were checked when they were recorded.
func Money(code string, units int, minor string) kernel.Money {
	m, err := kernel.ParseMinor(kernel.MustCurrency(code, units), minor)
	if err != nil {
		panic("stl: amount of a letter of credit: " + err.Error())
	}
	return m
}

func (t Terms) money(minor string) kernel.Money { return Money(t.Currency, t.MinorUnits, minor) }

// Amount is what the letter of credit is for.
func (t Terms) Amount() kernel.Money { return t.money(t.AmountMinor) }

// Most is what may be drawn under the letter of credit at most: its amount with the plus tolerance, a fraction of a minor
// unit left out.
func (t Terms) Most() kernel.Money {
	most := new(big.Int).Mul(t.Amount().Minor(), big.NewInt(int64(100+t.TolerancePlus)))
	return t.money(most.Quo(most, big.NewInt(100)).String())
}

// Left is what is left of its amount once drawn is drawn, and what may still be drawn with the plus tolerance; neither is less
// than nothing.
func (t Terms) Left(drawn kernel.Money) (left, drawable kernel.Money, err error) {
	if left, err = t.Amount().Sub(drawn); err != nil {
		return left, drawable, err
	}
	if drawable, err = t.Most().Sub(drawn); err != nil {
		return left, drawable, err
	}
	for _, m := range []*kernel.Money{&left, &drawable} {
		if m.Sign() < 0 {
			*m = t.money("0")
		}
	}
	return left, drawable, nil
}

// Least is its amount less the minus tolerance, a fraction of a minor unit counted whole: what the whole goods come to at
// least.
func (t Terms) Least() kernel.Money {
	least := new(big.Int).Mul(t.Amount().Minor(), big.NewInt(int64(100-t.ToleranceMinus)))
	return t.money(least.Quo(least.Add(least, big.NewInt(99)), big.NewInt(100)).String())
}

// Covered is the amount that pays for order orderID; ok is false when the letter of credit does not cover it.
func (t Terms) Covered(orderID string) (kernel.Money, bool) {
	for _, o := range t.Orders {
		if o.OrderID == orderID {
			return t.money(o.AmountMinor), true
		}
	}
	return kernel.Money{}, false
}

// usance reports whether drafts or an undertaking mature after a tenor.
func (t Terms) usance() bool { return t.AvailableBy == Acceptance || t.AvailableBy == DeferredPayment }

// check refuses terms that contradict themselves: orders covered for more than the letter of credit is for (STL-INV-019), an
// expiry before the issue, a tenor where there is none or none where there has to be one.
func (t Terms) check() error {
	const at = "/args/terms"
	covered := t.money("0")
	for _, o := range t.Orders {
		covered, _ = covered.Add(t.money(o.AmountMinor))
	}
	tenor := t.TenorDays > 0 && t.TenorFrom != ""
	switch {
	case t.Amount().Sign() <= 0:
		return kernel.Reject(kernel.CodeInvalidKnownValue, at+"/amount_minor", "A letter of credit is for an amount above zero")
	case covered.Minor().Cmp(t.Amount().Minor()) > 0:
		return kernel.Reject(kernel.CodeInvalidKnownValue, at+"/orders", "The orders are covered for "+covered.String()+", the letter of credit is for "+
			t.Amount().String())
	case t.ExpiresOn < t.IssuedOn:
		return kernel.Reject(kernel.CodeInvalidKnownValue, at+"/expires_on", "The letter of credit expires before it is issued")
	case t.usance() && !tenor:
		return kernel.Reject(kernel.CodeInvalidKnownValue, at+"/tenor_days", "Available by "+t.AvailableBy+": state the tenor and what it counts from")
	case !tenor && (t.TenorDays != 0 || t.TenorFrom != ""):
		return kernel.Reject(kernel.CodeInvalidKnownValue, at+"/tenor_days", "A tenor has days and what they count from")
	case tenor && t.AvailableBy == SightPayment:
		return kernel.Reject(kernel.CodeInvalidKnownValue, at+"/tenor_days", "Sight payment has no tenor")
	}
	return nil
}

// hash is the SHA-256 of the terms' JSON.
func (t Terms) hash() string {
	b, err := json.Marshal(t)
	if err != nil {
		panic("stl: encode a letter of credit's terms: " + err.Error()) // strings and numbers always encode
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// UNLocation reports whether s has the form of a UN/LOCODE: two letters and three of A–Z or 2–9.
func UNLocation(s string) bool {
	if len(s) != 5 {
		return false
	}
	for i := range len(s) {
		if upper := s[i] >= 'A' && s[i] <= 'Z'; !upper && (i < 2 || s[i] < '2' || s[i] > '9') {
			return false
		}
	}
	return true
}

func day(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic("stl: calendar date " + strconv.Quote(s))
	}
	return d
}

// AddDays returns the calendar date n days after date.
func AddDays(date string, n int) string { return day(date).AddDate(0, 0, n).Format(time.DateOnly) }

// Happened refuses at path a day on which something happened, recorded at at, that has not begun anywhere yet (UTC+14).
func Happened(date, path string, at time.Time) error {
	if date > at.UTC().Add(14*time.Hour).Format(time.DateOnly) {
		return kernel.Reject(kernel.CodeInvalidKnownValue, path, "The day is in the future")
	}
	return nil
}

// DaysBetween returns how many calendar days until comes after from.
func DaysBetween(from, until string) int { return int(day(until).Sub(day(from)).Hours() / 24) }
