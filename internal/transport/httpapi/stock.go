package httpapi

import (
	"net/http"

	stkapi "go.idp.xyz/idp-brant/internal/contexts/stk/api"
)

// STK is what the transport needs from the stock context. Nil leaves its commands and reads out.
type STK interface {
	stkapi.Commands
	stkapi.Queries
	stkapi.MovementQueries
	stkapi.ListQueries
	stkapi.Reconciler
	stkapi.Auditor
}

func stkCommands(c STK) *commandSet {
	return &commandSet{bc: "stk", contract: stkapi.Contract, auditor: c, audit: c.AuditPage, reconcile: reconciler(c.Reconcile),
		commands: map[string]commandFunc{
			stkapi.CommandConfigure: reflected("", "", receiptOf[stkapi.Receipt](c.ConfigureModule)),
			stkapi.CommandReceive:   reflected("", "", receiptOf[stkapi.Receipt](c.ReceiveStock)),
			stkapi.CommandIssue:     reflected("", "", receiptOf[stkapi.Receipt](c.IssueStock)),
			stkapi.CommandAdjust:    reflected("", "", receiptOf[stkapi.Receipt](c.AdjustStock)),
			stkapi.CommandPlace:     reflected("", "", receiptOf[stkapi.Receipt](c.PlaceReservation)),
			stkapi.CommandRelease:   reflected("", "", receiptOf[stkapi.Receipt](c.ReleaseReservation)),
		}}
}

// The reads of stock movements — goods receipts, goods issues and stock adjustments with their formal
// numbers among them — and of the balance a movement moved (S7-12 follow-up, ADR-BR-NUM-007).
const (
	stkMovements = "/api/brant/v1/stk/movements"
	stkBalance   = "/api/brant/v1/stk/balances/{sku_id}/{location_id}/{batch_id}/{custody_kind}"
)

// stkReads are STK's read routes in the OpenAPI document.
var stkReads = []readRoute{
	{stkMovements, "stk.stock_movement.list", "stk",
		"A page of the stock movements the caller sees — those whose owner (who recorded it) is within the caller's data scope; seeing a balance does not show its movements — most recent first by the movement's time, each with its formal number (a goods receipt, goods issue or stock adjustment; absent for one recorded before stock documents were numbered, and for a shipment issue or a handover, which take none); kind or document_type (stock_receipt, stock_issue, stock_adjustment) keep those kinds, number the movement with this number, sku_id, location_id, batch_id and custody_kind the balances they name, source_kind and source_id those that cite the source (a shipment: ful_shipment_line and its ID), from (included) and until (excluded) bound the movement's time, q keeps those whose ID or number contains the text (?kind=, ?document_type=, ?number=, ?sku_id=, ?location_id=, ?batch_id=, ?custody_kind=, ?source_kind=, ?source_id=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{stkMovements + "/{id}", "stk.stock_movement.get", "stk",
		"A stock movement whose owner (who recorded it) is within the caller's data scope: its formal number, kind, balance, quantity, source, reason, who recorded it and its time; and its cost: the FIFO cost layer an inbound movement opened with what remains of it now, or what an outbound movement took of each layer with each amount and their total, naming the inbound movement that opened a layer only when the caller sees that movement", []string{"id"}, false},
	{stkBalance, "stk.stock_balance.get", "stk",
		"A stock balance the caller sees: on hand, reserved and available now, in its unit, with the currency of its cost; not its movements", []string{"sku_id", "location_id", "batch_id", "custody_kind"}, false},
}

// stkRoutes registers STK's reads.
func (s *server) stkRoutes(mux routeMux) {
	mux.Handle("GET "+stkMovements, s.authenticated(s.listMovements))
	mux.Handle("GET "+stkMovements+"/{id}", s.authenticated(read(s, s.cfg.STK.GetMovement, okView[stkapi.MovementDetail])))
	mux.Handle("GET "+stkBalance, s.authenticated(s.stockBalance))
}

func (s *server) listMovements(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[stkMovements].params(r)
	if err == nil {
		var page stkapi.MovementPage
		if page, err = s.cfg.STK.ListMovementPage(r.Context(), stkapi.MovementListQuery{Kind: p["kind"], DocumentType: p["document_type"],
			Number: p["number"], SkuID: p["sku_id"], LocationID: p["location_id"], BatchID: p["batch_id"], CustodyKind: p["custody_kind"],
			SourceKind: p["source_kind"], SourceID: p["source_id"], From: p["from"], Until: p["until"], Search: p["q"], After: p["after"],
			Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// stockBalance answers GET /api/brant/v1/stk/balances/<sku_id>/<location_id>/<batch_id>/<custody_kind>.
func (s *server) stockBalance(w http.ResponseWriter, r *http.Request) {
	v, err := s.cfg.STK.GetBalance(r.Context(), stkapi.BalanceKey{SkuID: r.PathValue("sku_id"), LocationID: r.PathValue("location_id"),
		BatchID: r.PathValue("batch_id"), CustodyKind: r.PathValue("custody_kind")})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, okView(v))
}
