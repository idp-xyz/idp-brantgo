package glexport

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

const dateLayout = "2006-01-02"

// Auxiliary dimensions an account takes: the customer or the supplier (a party) and the order.
const (
	DimensionCustomer = "customer"
	DimensionSupplier = "supplier"
	DimensionOrder    = "order"
)

// Account is an account of the company's ledger with the auxiliary dimensions it takes.
type Account struct {
	Code       string
	Dimensions []string
}

// Profile is the posting profile revision a batch posts with: the ledger, its book currency, the time zone in which an
// instant is a voucher date, and the voucher word.
type Profile struct {
	ID           string
	Revision     int64
	Hash         string
	TargetSystem string
	Book         kernel.Currency
	Zone         *time.Location
	VoucherWord  string
}

// Accounts are the accounts a posting profile gives the posting roles, the fee categories that have an expense account
// of their own, and the bank accounts.
type Accounts struct {
	Roles    map[string]Account
	Expenses map[string]Account
	Banks    map[string]string
}

// Rate states one foreign currency in the book currency: a POL fx_rate revision of purpose gl_booking.
type Rate struct {
	ID       string
	Revision int64
	Hash     string
	Value    kernel.ExchangeRate
}

// Voucher is one posting instruction. Number is the formal number of the document it posts ("" when that has none),
// Date the day STL recorded the fact, in the profile's time zone, and BusinessDate the calendar date the fact states
// for itself, Date when it states none. Reverses is the voucher a reverse voucher takes back, "" when no standing batch
// of the same posting profile exported it. Posted and ReversesPosted are the ledger's own vouchers of this one and of the
// one it reverses, nil until they are reported.
type Voucher struct {
	ID             string
	Seq            int
	Key            Key
	Number         string
	Date           string
	BusinessDate   string
	Summary        string
	Reverses       string
	Lines          []Line
	Posted         *Posted
	ReversesPosted *Posted
}

// Line is one line of a voucher: its amount in the fact's currency and the same in the book currency, both below zero
// on a reverse voucher. Missing names the dimensions its account takes that the fact does not state.
type Line struct {
	Seq      int
	Side     string
	Role     string
	Account  string
	Amount   kernel.Money
	Book     kernel.Money
	Customer string
	Supplier string
	Order    string
	Missing  []string
}

// name names the fact in a refusal.
func (f Fact) name() string { return f.Key.Source + " " + f.Key.ID }

// VoucherID names voucher seq of batchID.
func VoucherID(batchID string, seq int) string { return fmt.Sprintf("%s:%04d", batchID, seq) }

// Sort puts facts in the order STL recorded them.
func Sort(facts []Fact) {
	slices.SortFunc(facts, func(a, b Fact) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(slices.Index(sources, a.Key.Source), slices.Index(sources, b.Key.Source)),
			cmp.Compare(a.Key.ID, b.Key.ID), cmp.Compare(a.Key.Seq, b.Key.Seq))
	})
}

// Build returns the vouchers of facts, in their order. exported holds the vouchers that standing batches of the same
// posting profile exported for what these facts undo: a reverse voucher is that voucher in red, or the red form of
// what the rules post for the undone fact when there is none.
//
// A role, a bank account or a fee category without an account is GL_ACCOUNT_UNMAPPED, a currency without a rate
// FX_SCOPE_MISMATCH: one field for each, never a guess.
func Build(batchID string, p Profile, a Accounts, rates []Rate, facts []Fact, exported map[Key]Voucher) ([]Voucher, error) {
	itself, err := kernel.NewExchangeRate(p.Book, p.Book, kernel.DecimalFromInt(1))
	if err != nil {
		return nil, err
	}
	b := builder{Accounts: a, rates: map[string]kernel.ExchangeRate{p.Book.Code(): itself}, lacking: map[string]bool{}}
	for _, r := range rates {
		b.rates[r.Value.From().Code()] = r.Value
	}
	own := map[Key]int{}
	out := make([]Voucher, 0, len(facts))
	for _, f := range facts {
		v := Voucher{ID: VoucherID(batchID, len(out)+1), Seq: len(out) + 1, Key: f.Key, Number: f.Number, Date: f.At.In(p.Zone).Format(dateLayout),
			Summary: f.Posting.summary(cmp.Or(f.Number, f.Key.ID))}
		v.BusinessDate = cmp.Or(f.BusinessDate, v.Date)
		original, found := exported[f.Key.Recorded()]
		if i, here := own[f.Key.Recorded()]; here {
			original, found = out[i], true
		}
		if v.Lines = original.Lines; f.Key.Event == EventRecorded || !found {
			if v.Lines, err = b.lines(f); err != nil {
				return nil, err
			}
		}
		if f.Key.Event == EventRecorded {
			own[f.Key] = len(out)
		} else {
			v.Reverses, v.Summary, v.Lines = original.ID, "红字冲销 "+v.Summary, red(v.Lines)
		}
		out = append(out, v)
	}
	if err = b.refusal(); err != nil {
		return nil, err
	}
	for i := range out {
		if err = out[i].balanced(); err != nil {
			return nil, err
		}
	}
	_, err = Totals(out)
	return out, err
}

// builder posts facts with accounts and rates, and keeps what either lacks.
type builder struct {
	Accounts
	rates   map[string]kernel.ExchangeRate // by the currency they state in the book currency
	lacking map[string]bool
	refused []*kernel.Rejection
}

// lacks keeps r once for each thing that is missing.
func (b *builder) lacks(thing string, r *kernel.Rejection) {
	if !b.lacking[thing] {
		b.lacking[thing] = true
		b.refused = append(b.refused, r)
	}
}

// refusal returns everything the facts lack of one kind, the accounts first.
func (b *builder) refusal() error {
	var all *kernel.Rejection
	for _, r := range b.refused {
		switch {
		case all == nil || (r.Code == CodeAccountUnmapped && all.Code != r.Code):
			all = r
		case r.Code == all.Code:
			all.Fields = append(all.Fields, r.Fields...)
		}
	}
	if all == nil {
		return nil
	}
	return all
}

// account returns the ledger's account of e, or keeps that the profile names none.
func (b *builder) account(e entry, f Fact) (Account, bool) {
	thing := "role " + e.role
	a, ok := b.Roles[e.role]
	switch e.role {
	case RoleBank:
		thing = "bank account " + e.bank
		a.Code, ok = b.Banks[e.bank]
	case RoleChargeExpense:
		thing += " or fee category " + e.fee
		if own, has := b.Expenses[e.fee]; has {
			a, ok = own, true
		}
	}
	if !ok {
		b.lacks(thing, Reject(CodeAccountUnmapped, "/args/posting_profile", "The posting profile has no account for "+thing+"; "+f.name()+" posts to it"))
	}
	return a, ok
}

// lines returns what f records, the entries of one account, side, currency and set of dimensions together. An amount
// of zero posts no line.
func (b *builder) lines(f Fact) ([]Line, error) {
	var out []Line
	mapped := true
	for _, e := range f.Posting.entries() {
		if e.amount.IsZero() {
			continue
		}
		a, ok := b.account(e, f)
		if !ok {
			mapped = false
			continue
		}
		l := Line{Seq: len(out) + 1, Side: e.side, Role: e.role, Account: a.Code, Amount: e.amount}
		for _, d := range a.Dimensions {
			to, value := &l.Order, e.order
			switch d {
			case DimensionCustomer:
				to, value = &l.Customer, e.customer
			case DimensionSupplier:
				to, value = &l.Supplier, e.supplier
			}
			if *to = value; value == "" {
				l.Missing = append(l.Missing, d)
			}
		}
		if i := slices.IndexFunc(out, l.joins); i >= 0 {
			out[i].Amount = sum(out[i].Amount, l.Amount)
			continue
		}
		out = append(out, l)
	}
	if !mapped {
		return nil, nil
	}
	return out, b.book(out, f)
}

// joins reports whether l and o are one line.
func (l Line) joins(o Line) bool {
	return l.Side == o.Side && l.Role == o.Role && l.Account == o.Account && l.Amount.Currency() == o.Amount.Currency() &&
		l.Customer == o.Customer && l.Supplier == o.Supplier && l.Order == o.Order
}

// book states the lines in the book currency: the total of each currency is converted once, HALF_UP, and split over
// the lines of each side by the largest remainder, ties to the earlier line.
func (b *builder) book(lines []Line, f Fact) error {
	for _, c := range currencies(lines) {
		rate, ok := b.rates[c.Code()]
		if !ok {
			b.lacks(c.Code(), fundrecord.Reject(fundrecord.CodeFXScopeMismatch, "/args/rates", "No rate states "+c.Code()+
				" in the book currency; name an fx_rate of purpose gl_booking, "+f.name()+" needs it"))
			continue
		}
		for _, side := range []string{Debit, Credit} {
			var shares []kernel.Share
			total, err := kernel.NewMoney(c, 0)
			for _, l := range lines {
				if err == nil && l.Side == side && l.Amount.Currency() == c {
					total, err = total.Add(l.Amount)
					shares = append(shares, kernel.Share{ID: fmt.Sprintf("%06d", l.Seq), Weight: unsigned(l.Amount).Decimal()})
				}
			}
			if err != nil {
				return err
			}
			booked, err := rate.Convert(unsigned(total))
			if err != nil {
				return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/rates", "The rate cannot state "+total.String()+" of "+f.name()+
					" in the book currency: "+err.Error())
			}
			parts, err := booked.Allocate(shares)
			if err != nil {
				return err
			}
			for i := range lines {
				if l := &lines[i]; l.Side == side && l.Amount.Currency() == c {
					if l.Book, parts = parts[0], parts[1:]; l.Amount.Sign() < 0 {
						l.Book = l.Book.Neg()
					}
				}
			}
		}
	}
	return nil
}

func unsigned(m kernel.Money) kernel.Money {
	if m.Sign() < 0 {
		return m.Neg()
	}
	return m
}

// red returns lines with the opposite sign on the same accounts and sides (红字).
func red(lines []Line) []Line {
	out := slices.Clone(lines)
	for i := range out {
		out[i].Amount, out[i].Book = out[i].Amount.Neg(), out[i].Book.Neg()
	}
	return out
}

// Total is what lines debit and credit in one currency, and the same in the book currency.
type Total struct {
	Debit, Credit         kernel.Money
	BookDebit, BookCredit kernel.Money
}

// Totals returns what the vouchers debit and credit in each currency, by currency code.
func Totals(vouchers []Voucher) ([]Total, error) {
	var lines []Line
	for _, v := range vouchers {
		lines = append(lines, v.Lines...)
	}
	return totals(lines)
}

func totals(lines []Line) ([]Total, error) {
	var out []Total
	for _, c := range currencies(lines) {
		var t Total
		for _, x := range []struct {
			side         string
			amount, book *kernel.Money
		}{{Debit, &t.Debit, &t.BookDebit}, {Credit, &t.Credit, &t.BookCredit}} {
			var amounts, books []kernel.Money
			for _, l := range lines {
				if l.Side == x.side && l.Amount.Currency() == c {
					amounts, books = append(amounts, l.Amount), append(books, l.Book)
				}
			}
			var err error
			if *x.amount, err = kernel.Sum(c, amounts...); err != nil {
				return nil, err
			}
			if *x.book, err = kernel.Sum(lines[0].Book.Currency(), books...); err != nil {
				return nil, err
			}
		}
		out = append(out, t)
	}
	return out, nil
}

// currencies returns the currencies of lines, by code.
func currencies(lines []Line) []kernel.Currency {
	var out []kernel.Currency
	for _, l := range lines {
		if !slices.Contains(out, l.Amount.Currency()) {
			out = append(out, l.Amount.Currency())
		}
	}
	slices.SortFunc(out, func(a, b kernel.Currency) int { return cmp.Compare(a.Code(), b.Code()) })
	return out
}

// balanced holds STL-INV-016: a voucher debits what it credits in each currency, and in the book currency.
func (v *Voucher) balanced() error {
	all, err := totals(v.Lines)
	if err == nil && len(all) == 0 {
		err = fmt.Errorf("stl: %s %s posts no line", v.Key.Source, v.Key.ID)
	}
	for _, t := range all {
		if !t.Debit.Equal(t.Credit) || !t.BookDebit.Equal(t.BookCredit) {
			err = fmt.Errorf("stl: the voucher of %s %s debits %s (%s) and credits %s (%s)", v.Key.Source, v.Key.ID, t.Debit, t.BookDebit, t.Credit, t.BookCredit)
		}
	}
	return err
}

// ContentHash is the SHA-256 of what the vouchers instruct: all of them but the ledger's own numbers.
func ContentHash(vouchers []Voucher) (string, error) {
	type line struct {
		Side, Role, Account       string
		Currency, Amount          string
		BookCurrency, Book        string
		Customer, Supplier, Order string
		Missing                   []string
	}
	type voucher struct {
		ID                         string
		Key                        Key
		Number, Date, BusinessDate string
		Summary, Reverses          string
		Lines                      []line
	}
	content := make([]voucher, len(vouchers))
	for i, v := range vouchers {
		content[i] = voucher{v.ID, v.Key, v.Number, v.Date, v.BusinessDate, v.Summary, v.Reverses, make([]line, len(v.Lines))}
		for k, l := range v.Lines {
			content[i].Lines[k] = line{l.Side, l.Role, l.Account, l.Amount.Currency().Code(), l.Amount.Amount(), l.Book.Currency().Code(), l.Book.Amount(),
				l.Customer, l.Supplier, l.Order, l.Missing}
		}
	}
	raw, err := json.Marshal(content)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}
