package api

import (
	"context"
	"time"
)

// OrderFigures v1 (S8-02, Context Map R101 STL→ICO): what an order's confirmed result (OrderResultView, live) rests
// on, for the comparison of two companies' settlement of one trade and for the group's margin view. The amounts are
// those of the confirmed result in its currency, and beside them every line of the statements that stand: the sales
// statements of the order and its lines of the purchase statements. Nothing is derived by another rule than the
// result's: a reversed statement, a requested credit note and an estimated charge do not count, and what does not
// convert or has no cost is named in Gaps, not guessed; FXGaps names the receipts whose exchange difference is not
// known, which the result does not rest on. The result counts no export tax refund (CNX has it).
//
// It needs no permission beyond an active grant; an order TRD does not show the caller, or a draft, answers false.
// Ask before opening your own transaction. Nothing is locked: the figures are what stood at AsOf.

// OrderFigures are the confirmed figures of order OrderID at AsOf. NetSalesMinor to FXDifferenceMinor are in Currency
// (the order's analysis currency); FXDifferenceMinor is listed apart, is not in ResultMinor and is "" while FXGaps
// names any.
type OrderFigures struct {
	OrderID            string
	OrderRevision      int64
	OrderStatus        string
	AsOf               time.Time
	Currency           string
	MinorUnits         int
	NetSalesMinor      string
	CreditsMinor       string
	CostOfSalesMinor   string // of the goods sold, without the write-offs
	WriteOffsMinor     string
	DirectChargesMinor string
	ResultMinor        string
	FXDifferenceMinor  string
	Lines              []OrderFigureLine
	Sales              []StatementEntry
	Purchases          []StatementEntry
	Gaps               []string
	FXGaps             []string
}

// OrderFigureLine is what of an order line stands on sales statements and its cost of sales in Currency.
type OrderFigureLine struct {
	OrderLineID      string
	SoldQuantity     string
	CostOfSalesMinor string
}

// StatementEntry is a line of a standing statement: of a sales statement a shipment line, of a purchase statement a
// supplier delivery line (SourceID and SourceLineID). NetMinor and AmountMinor (with tax) are in Currency, the
// statement's. CreditedMinor — effective credit notes, or payable adjustments — and PaidMinor — money applied to the
// statement — are the line's part of the statement's by the lines' amounts, by the largest remainder. CostMinor is a
// purchase line's cost in the result's currency, "" when it does not convert.
type StatementEntry struct {
	StatementID     string
	StatementNumber string
	Seq             int
	CounterpartyID  string
	SourceID        string
	SourceLineID    string
	OrderLineID     string
	CommitmentID    string
	Quantity        string
	Currency        string
	MinorUnits      int
	NetMinor        string
	AmountMinor     string
	CreditedMinor   string
	PaidMinor       string
	CostMinor       string
}

// OrderFigureLookups answers ICO before its transaction.
type OrderFigureLookups interface {
	// ResolveOrderFigures answers one order; ok is false for an order the caller does not see and for a draft.
	ResolveOrderFigures(ctx context.Context, orderID string) (figures OrderFigures, ok bool, err error)
}
