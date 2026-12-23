package httpapi

import (
	"net/http"
	"net/url"
	"strconv"

	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// STL is what the transport needs from the settlement context (S5: customer credit, then funds,
// applications and order accounts).
type STL interface {
	stlapi.Commands
	stlapi.FundCommands
	stlapi.Queries
	stlapi.FundQueries
	stlapi.ReviewCommands
	stlapi.ReviewQueries
	stlapi.SettlementCommands
	stlapi.SettlementQueries
	stlapi.CreditNoteCommands
	stlapi.CreditNoteQueries
	stlapi.ResultCommands
	stlapi.ResultQueries
	stlapi.OpeningCommands
	stlapi.OpeningQueries
	stlapi.PayerCommands
	stlapi.PayableCommands
	stlapi.PayableQueries
	stlapi.ListQueries
	stlapi.CreditListQueries
	stlapi.ResultListQueries
	stlapi.GLExportCommands
	stlapi.GLExportQueries
	stlapi.WorkbenchQueries
	stlapi.InsuranceCommands
	stlapi.InsuranceQueries
	stlapi.ForwardCommands
	stlapi.ForwardQueries
	stlapi.LetterCommands
	stlapi.LetterQueries
	stlapi.PresentationCommands
	stlapi.PresentationQueries
	stlapi.BankCommands
	stlapi.BankQueries
	stlapi.Reconciler
	stlapi.Auditor
}

func stlCommands(c STL) *commandSet {
	// STL's commands name their objects (request_id, reservation_id, decision_id, fund_record_id,
	// order_id, application_id), so no member is renamed to id.
	return &commandSet{bc: "stl", contract: stlapi.Contract, auditor: c, audit: c.AuditPage, reconcile: reconciler(c.Reconcile),
		commands: map[string]commandFunc{
			stlapi.CommandRequestLimit:      reflected("", "", receiptOf[stlapi.Receipt](c.RequestCreditLimit)),
			stlapi.CommandPublishLimit:      reflected("", "", receiptOf[stlapi.Receipt](c.PublishCreditLimit)),
			stlapi.CommandReserve:           reflected("", "", receiptOf[stlapi.Receipt](c.ReserveCredit)),
			stlapi.CommandDecideException:   reflected("", "", receiptOf[stlapi.Receipt](c.DecideCreditException)),
			stlapi.CommandRelease:           reflected("", "", receiptOf[stlapi.Receipt](c.ReleaseCredit)),
			stlapi.CommandConsume:           reflected("", "", receiptOf[stlapi.Receipt](c.ConsumeCredit)),
			stlapi.CommandRecordFund:        reflected("", "", receiptOf[stlapi.Receipt](c.RecordFund)),
			stlapi.CommandResolveDifference: reflected("", "", receiptOf[stlapi.Receipt](c.ResolveFundDifference)),
			stlapi.CommandOpenOrderAccount:  reflected("", "", receiptOf[stlapi.Receipt](c.OpenOrderAccount)),
			stlapi.CommandApply:             reflected("", "", receiptOf[stlapi.Receipt](c.Apply)),
			stlapi.CommandUnapply:           reflected("", "", receiptOf[stlapi.Receipt](c.Unapply)),
			stlapi.CommandOpenReview:        reflected("", "", receiptOf[stlapi.Receipt](c.OpenPaymentPlanReview)),
			stlapi.CommandSettleReview:      reflected("", "", receiptOf[stlapi.Receipt](c.SettlePaymentPlanReview)),
			stlapi.CommandConfirmSettlement: reflected("", "", receiptOf[stlapi.Receipt](c.ConfirmSettlement)),
			stlapi.CommandRequestCreditNote: reflected("", "", receiptOf[stlapi.Receipt](c.RequestCreditNote)),
			stlapi.CommandConfirmCredit:     reflected("", "", receiptOf[stlapi.Receipt](c.ConfirmCredit)),
			stlapi.CommandReverseSettlement: reflected("", "", receiptOf[stlapi.Receipt](c.ReverseSettlement)),
			stlapi.CommandRecordCharge:      reflected("", "", receiptOf[stlapi.Receipt](c.RecordCharge)),
			stlapi.CommandConfirmCharge:     reflected("", "", receiptOf[stlapi.Receipt](c.ConfirmCharge)),
			stlapi.CommandAllocateCharge:    reflected("", "", receiptOf[stlapi.Receipt](c.AllocateCharge)),
			stlapi.CommandReviewOrderResult: reflected("", "", receiptOf[stlapi.Receipt](c.ReviewOrderResult)),
			stlapi.CommandCloseOrderResult:  reflected("", "", receiptOf[stlapi.Receipt](c.CloseOrderResult)),
			stlapi.CommandReopenOrderResult: reflected("", "", receiptOf[stlapi.Receipt](c.ReopenOrderResult)),
			stlapi.CommandRecordOpening:     reflected("", "", receiptOf[stlapi.Receipt](c.RecordOpening)),
			stlapi.CommandVerifyPayer:       reflected("", "", receiptOf[stlapi.Receipt](c.VerifyPayer)),
			// S5R-D20, S5R-D22 (R8).
			stlapi.CommandRequestPayableAdjustment: reflected("", "", receiptOf[stlapi.Receipt](c.RequestPayableAdjustment)),
			stlapi.CommandConfirmPayableAdjustment: reflected("", "", receiptOf[stlapi.Receipt](c.ConfirmPayableAdjustment)),
			stlapi.CommandReverseFund:              reflected("", "", receiptOf[stlapi.Receipt](c.ReverseFund)),
			// Posting vouchers for the external ledger (S7-08).
			stlapi.CommandPrepareGLExport: reflected("", "", receiptOf[stlapi.Receipt](c.PrepareGLExport)),
			stlapi.CommandDiscardGLExport: reflected("", "", receiptOf[stlapi.Receipt](c.DiscardGLExport)),
			stlapi.CommandReleaseGLExport: reflected("", "", receiptOf[stlapi.Receipt](c.ReleaseGLExport)),
			stlapi.CommandRecordGLPosted:  reflected("", "", receiptOf[stlapi.Receipt](c.RecordGLPosted)),
			// Export credit insurance and forward exchange contracts (S8-01).
			stlapi.CommandRecordInsurancePolicy: reflected("", "", receiptOf[stlapi.Receipt](c.RecordInsurancePolicy)),
			stlapi.CommandEndInsurancePolicy:    reflected("", "", receiptOf[stlapi.Receipt](c.EndInsurancePolicy)),
			stlapi.CommandRecordBuyerLimit:      reflected("", "", receiptOf[stlapi.Receipt](c.RecordBuyerLimit)),
			stlapi.CommandEndBuyerLimit:         reflected("", "", receiptOf[stlapi.Receipt](c.EndBuyerLimit)),
			stlapi.CommandOpenDeclaration:       reflected("", "", receiptOf[stlapi.Receipt](c.OpenDeclaration)),
			stlapi.CommandRecordDeclaration:     reflected("", "", receiptOf[stlapi.Receipt](c.RecordDeclaration)),
			stlapi.CommandCorrectDeclaration:    reflected("", "", receiptOf[stlapi.Receipt](c.CorrectDeclaration)),
			stlapi.CommandDismissDeclaration:    reflected("", "", receiptOf[stlapi.Receipt](c.DismissDeclaration)),
			stlapi.CommandRecordFXForward:       reflected("", "", receiptOf[stlapi.Receipt](c.RecordFXForward)),
			stlapi.CommandAssignForwardOrders:   reflected("", "", receiptOf[stlapi.Receipt](c.AssignForwardOrders)),
			stlapi.CommandCloseOutFXForward:     reflected("", "", receiptOf[stlapi.Receipt](c.CloseOutFXForward)),
			// Letters of credit and the documents presented under them or as a collection (S8-01).
			stlapi.CommandRecordLetterOfCredit:   reflected("", "", receiptOf[stlapi.Receipt](c.RecordLetterOfCredit)),
			stlapi.CommandReviewLetterOfCredit:   reflected("", "", receiptOf[stlapi.Receipt](c.ReviewLetterOfCredit)),
			stlapi.CommandRequestLetterAmendment: reflected("", "", receiptOf[stlapi.Receipt](c.RequestLetterAmendment)),
			stlapi.CommandRecordLetterAmendment:  reflected("", "", receiptOf[stlapi.Receipt](c.RecordLetterAmendment)),
			stlapi.CommandAcceptLetterOfCredit:   reflected("", "", receiptOf[stlapi.Receipt](c.AcceptLetterOfCredit)),
			stlapi.CommandRejectLetterAmendment:  reflected("", "", receiptOf[stlapi.Receipt](c.RejectLetterAmendment)),
			stlapi.CommandCloseLetterOfCredit:    reflected("", "", receiptOf[stlapi.Receipt](c.CloseLetterOfCredit)),
			stlapi.CommandPreparePresentation:    reflected("", "", receiptOf[stlapi.Receipt](c.PreparePresentation)),
			stlapi.CommandPresent:                reflected("", "", receiptOf[stlapi.Receipt](c.Present)),
			stlapi.CommandRecordResponse:         reflected("", "", receiptOf[stlapi.Receipt](c.RecordResponse)),
			stlapi.CommandResolveDiscrepancy:     reflected("", "", receiptOf[stlapi.Receipt](c.ResolveDiscrepancy)),
			stlapi.CommandRecordUndertaking:      reflected("", "", receiptOf[stlapi.Receipt](c.RecordUndertaking)),
			stlapi.CommandCancelPresentation:     reflected("", "", receiptOf[stlapi.Receipt](c.CancelPresentation)),
			// Bank statements (S8-03).
			stlapi.CommandImportBankStatement:  reflected("", "", receiptOf[stlapi.Receipt](c.ImportBankStatement)),
			stlapi.CommandMatchBankLine:        reflected("", "", receiptOf[stlapi.Receipt](c.MatchBankLine)),
			stlapi.CommandSetAsideBankLine:     reflected("", "", receiptOf[stlapi.Receipt](c.SetAsideBankLine)),
			stlapi.CommandReopenBankLine:       reflected("", "", receiptOf[stlapi.Receipt](c.ReopenBankLine)),
			stlapi.CommandDiscardBankStatement: reflected("", "", receiptOf[stlapi.Receipt](c.DiscardBankStatement)),
		}}
}

// The lists of STL's documents (the workbench's pages 对账结算, 收款与核销 and 费用与应付).
const (
	stlStatements  = "/api/brant/v1/stl/settlement_statements"
	stlReceivables = "/api/brant/v1/stl/receivables"
	stlPayables    = "/api/brant/v1/stl/payables"
	stlFundRecords = "/api/brant/v1/stl/fund_records"
	stlCreditNotes = "/api/brant/v1/stl/credit_notes"
	stlCharges     = "/api/brant/v1/stl/charges"
	stlOpenings    = "/api/brant/v1/stl/opening_balances"
)

// The lists of the pages 客户信用 and 订单损益 (ui-reads-d).
const (
	stlCustomerCredits = "/api/brant/v1/stl/customer_credits"
	stlLimitRequests   = "/api/brant/v1/stl/credit_limit_requests"
	stlReservations    = "/api/brant/v1/stl/credit_reservations"
	stlDecisions       = "/api/brant/v1/stl/credit_decisions"
	stlOrderResults    = "/api/brant/v1/stl/order_results"
)

// The batches of posting vouchers for the external ledger (S7-08), and the file of one.
const (
	stlGLExports    = "/api/brant/v1/stl/gl_exports"
	stlGLExportFile = stlGLExports + "/{id}/file"
)

// The letters of credit and the presentations of documents (S8-01).
const (
	stlLetters       = "/api/brant/v1/stl/letters_of_credit"
	stlPresentations = "/api/brant/v1/stl/presentations"
)

// stlRoutes registers STL's audited reads.
func (s *server) stlRoutes(mux routeMux) {
	mux.Handle("GET "+stlStatements, s.authenticated(s.listStatements))
	mux.Handle("GET "+stlReceivables, listOf(s, stlReceivables, balanceQuery, s.cfg.STL.ListReceivables))
	mux.Handle("GET "+stlPayables, listOf(s, stlPayables, balanceQuery, s.cfg.STL.ListPayables))
	mux.Handle("GET "+stlFundRecords, listOf(s, stlFundRecords, func(p map[string]string, limit int) stlapi.FundRecordListQuery {
		return stlapi.FundRecordListQuery{Direction: p["direction"], Kind: p["kind"], Status: p["status"], CounterpartyID: p["counterparty_id"],
			Currency: p["currency"], Number: p["number"], ClaimID: p["claim_id"], From: p["from"], Until: p["until"], Search: p["q"], After: p["after"], Limit: limit}
	}, s.cfg.STL.ListFundRecords))
	mux.Handle("GET "+stlCreditNotes, s.authenticated(s.listCreditNotes))
	mux.Handle("GET "+stlCharges, s.authenticated(s.listCharges))
	mux.Handle("GET /api/brant/v1/stl/customers/{id}/credit", s.authenticated(read(s, s.cfg.STL.GetCustomerCredit, okView[stlapi.CustomerCreditView])))
	mux.Handle("GET /api/brant/v1/stl/credit_reservations/{id}", s.authenticated(read(s, s.cfg.STL.GetReservation, okView[stlapi.ReservationView])))
	mux.Handle("GET /api/brant/v1/stl/credit_decisions/{id}", s.authenticated(read(s, s.cfg.STL.GetDecision, okView[stlapi.DecisionView])))
	mux.Handle("GET /api/brant/v1/stl/fund_records/{id}", s.authenticated(read(s, s.cfg.STL.GetFundRecord, okView[stlapi.FundRecordView])))
	mux.Handle("GET /api/brant/v1/stl/order_accounts/{id}", s.authenticated(read(s, s.cfg.STL.GetOrderAccount, okView[stlapi.OrderAccountView])))
	mux.Handle("GET /api/brant/v1/stl/applications/{id}", s.authenticated(read(s, s.cfg.STL.GetApplication, okView[stlapi.ApplicationView])))
	mux.Handle("GET /api/brant/v1/stl/order_accounts/{id}/payment_plan_reviews", s.authenticated(read(s, s.cfg.STL.ListPaymentPlanReviews,
		okView[stlapi.PaymentPlanReviewsView])))
	mux.Handle("GET /api/brant/v1/stl/settlement_statements/{id}", s.authenticated(read(s, s.cfg.STL.GetStatement, okView[stlapi.StatementView])))
	mux.Handle("GET /api/brant/v1/stl/receivables/{id}", s.authenticated(read(s, s.cfg.STL.GetReceivable, okView[stlapi.BalanceView])))
	mux.Handle("GET /api/brant/v1/stl/payables/{id}", s.authenticated(read(s, s.cfg.STL.GetPayable, okView[stlapi.BalanceView])))
	mux.Handle("GET /api/brant/v1/stl/payable_adjustments/{id}", s.authenticated(read(s, s.cfg.STL.GetPayableAdjustment,
		okView[stlapi.PayableAdjustmentDetail])))
	mux.Handle("GET /api/brant/v1/stl/orders/{id}/settlement", s.authenticated(read(s, s.cfg.STL.GetOrderSettlement,
		okView[stlapi.OrderSettlementView])))
	mux.Handle("GET /api/brant/v1/stl/credit_notes/{id}", s.authenticated(read(s, s.cfg.STL.GetCreditNote, okView[stlapi.CreditNoteView])))
	mux.Handle("GET /api/brant/v1/stl/charges/{id}", s.authenticated(read(s, s.cfg.STL.GetCharge, okView[stlapi.ChargeView])))
	mux.Handle("GET /api/brant/v1/stl/orders/{id}/result", s.authenticated(read(s, s.cfg.STL.GetOrderResult, okView[stlapi.OrderResultView])))
	mux.Handle("GET "+stlOpenings, s.authenticated(s.openingBalances))
	mux.Handle("GET /api/brant/v1/stl/opening_balances/{id}", s.authenticated(read(s, s.cfg.STL.GetOpening, okView[stlapi.OpeningView])))
	// The pages 客户信用 and 订单损益 (ui-reads-d).
	mux.Handle("GET "+stlCustomerCredits, s.authenticated(s.listCustomerCredits))
	mux.Handle("GET "+stlLimitRequests, s.authenticated(s.listLimitRequests))
	mux.Handle("GET "+stlLimitRequests+"/{id}", s.authenticated(read(s, s.cfg.STL.GetLimitRequest, okView[stlapi.LimitRequestDetail])))
	mux.Handle("GET "+stlReservations, s.authenticated(s.listReservations))
	mux.Handle("GET "+stlDecisions, s.authenticated(s.listDecisions))
	mux.Handle("GET "+stlOrderResults, listOf(s, stlOrderResults, func(p map[string]string, limit int) stlapi.OrderResultListQuery {
		return stlapi.OrderResultListQuery{OrderID: p["order_id"], CustomerID: p["customer_id"], Status: p["status"], From: p["from"], Until: p["until"], Search: p["q"],
			Figures: p["figures"] != "", After: p["after"], Limit: limit}
	}, s.cfg.STL.ListOrderResults))
	// Posting vouchers for the external ledger (S7-08).
	mux.Handle("GET "+stlGLExports, s.authenticated(s.listGLExports))
	mux.Handle("GET "+stlGLExports+"/{id}", s.authenticated(read(s, s.cfg.STL.GetGLExport, okView[stlapi.GLExportView])))
	mux.Handle("GET "+stlGLExportFile, s.authenticated(s.glExportFile))
	s.stlInsuranceRoutes(mux)
	s.stlBankRoutes(mux)
	// Letters of credit and presentations (S8-01).
	mux.Handle("GET "+stlLetters, listOf(s, stlLetters, func(p map[string]string, limit int) stlapi.LetterListQuery {
		return stlapi.LetterListQuery{Status: p["status"], CustomerID: p["customer_id"], OrderID: p["order_id"], ExpiresBefore: p["expires_before"],
			LatestShipmentBefore: p["latest_shipment_before"], Amendment: p["amendment"], Waiting: p["waiting"] != "", Search: p["q"], After: p["after"],
			Limit: limit}
	}, s.cfg.STL.ListLettersOfCredit))
	mux.Handle("GET "+stlLetters+"/{id}", s.authenticated(read(s, s.cfg.STL.GetLetterOfCredit, okView[stlapi.LetterView])))
	mux.Handle("GET "+stlPresentations, listOf(s, stlPresentations, func(p map[string]string, limit int) stlapi.PresentationListQuery {
		return stlapi.PresentationListQuery{Status: p["status"], OrderID: p["order_id"], ShipmentID: p["shipment_id"], LetterOfCreditID: p["letter_of_credit_id"],
			LastDayBefore: p["last_day_before"], Discrepancy: p["discrepancy"], Search: p["q"], After: p["after"], Limit: limit}
	}, s.cfg.STL.ListPresentations))
	mux.Handle("GET "+stlPresentations+"/{id}", s.authenticated(read(s, s.cfg.STL.GetPresentation, okView[stlapi.PresentationView])))
}

func (s *server) listGLExports(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[stlGLExports].params(r)
	if err == nil {
		var page stlapi.GLExportPage
		if page, err = s.cfg.STL.ListGLExports(r.Context(), stlapi.GLExportListQuery{Status: p["status"], From: p["from"], Until: p["until"],
			Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// glExportFile answers GET /api/brant/v1/stl/gl_exports/{id}/file?format= with the bytes of the file, their SHA-256 in
// the header X-Content-SHA256; a refusal is JSON as everywhere.
func (s *server) glExportFile(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 1 || len(q["format"]) != 1 {
		s.fail(w, r, kernel.Reject(kernel.CodeSchemaInvalid, "/format", "the read takes one parameter, format"))
		return
	}
	f, err := s.cfg.STL.GetGLExportFile(r.Context(), r.PathValue("id"), q.Get("format"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.MediaType)
	h.Set("Content-Length", strconv.Itoa(len(f.Content)))
	h.Set("Content-Disposition", `attachment; filename="`+f.FileName+`"`)
	h.Set("X-Content-SHA256", f.SHA256)
	_, _ = w.Write(f.Content) // the status is sent; a broken connection is the client's to retry
}

func (s *server) listCustomerCredits(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[stlCustomerCredits].params(r)
	var pending bool
	if err == nil {
		pending, err = flag(p, "request_pending")
	}
	if err == nil {
		var page stlapi.CustomerCreditPage
		if page, err = s.cfg.STL.ListCustomerCredits(r.Context(), stlapi.CustomerCreditListQuery{PartyID: p["party_id"], LimitStatus: p["limit_status"],
			RequestPending: pending, Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listLimitRequests(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[stlLimitRequests].params(r)
	if err == nil {
		var page stlapi.LimitRequestPage
		if page, err = s.cfg.STL.ListLimitRequests(r.Context(), stlapi.LimitRequestListQuery{PartyID: p["party_id"], Status: p["status"],
			From: p["from"], Until: p["until"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listReservations(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[stlReservations].params(r)
	if err == nil {
		var page stlapi.ReservationPage
		if page, err = s.cfg.STL.ListReservations(r.Context(), stlapi.ReservationListQuery{PartyID: p["party_id"], OrderID: p["order_id"],
			Status: p["status"], From: p["from"], Until: p["until"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listDecisions(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[stlDecisions].params(r)
	if err == nil {
		var page stlapi.DecisionPage
		if page, err = s.cfg.STL.ListDecisions(r.Context(), stlapi.DecisionListQuery{PartyID: p["party_id"], OrderID: p["order_id"],
			Status: p["status"], From: p["from"], Until: p["until"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// openingBalances answers GET /api/brant/v1/stl/opening_balances[?cutoff_at=<timestamp>][&after=][&limit=] (C10): a
// list read, paged since stl-read-followups, whose query is checked as every list's.
func (s *server) openingBalances(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[stlOpenings].params(r)
	if err == nil {
		var v stlapi.OpeningsView
		if v, err = s.cfg.STL.Openings(r.Context(), stlapi.OpeningListQuery{CutoffAt: p["cutoff_at"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(v))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listStatements(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[stlStatements].params(r)
	if err == nil {
		var page stlapi.StatementPage
		if page, err = s.cfg.STL.ListStatements(r.Context(), stlapi.StatementListQuery{Kind: p["kind"], Status: p["status"],
			CounterpartyID: p["counterparty_id"], OrderID: p["order_id"], CommitmentID: p["commitment_id"], Number: p["number"], From: p["from"],
			Until: p["until"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// balanceQuery is the query of the list of receivables and of the list of payables.
func balanceQuery(p map[string]string, limit int) stlapi.BalanceListQuery {
	return stlapi.BalanceListQuery{Status: p["status"], Open: p["open"] != "", Currency: p["currency"], CounterpartyID: p["counterparty_id"],
		OrderID: p["order_id"], CommitmentID: p["commitment_id"], Number: p["number"], DueFrom: p["due_from"], DueUntil: p["due_until"],
		Search: p["q"], After: p["after"], Limit: limit}
}

func (s *server) listCreditNotes(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[stlCreditNotes].params(r)
	if err == nil {
		var page stlapi.CreditNotePage
		if page, err = s.cfg.STL.ListCreditNotes(r.Context(), stlapi.CreditNoteListQuery{Kind: p["kind"], Status: p["status"],
			StatementID: p["statement_id"], OrderID: p["order_id"], CounterpartyID: p["counterparty_id"], Number: p["number"], ClaimID: p["claim_id"], From: p["from"],
			Until: p["until"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

func (s *server) listCharges(w http.ResponseWriter, r *http.Request) {
	p, limit, err := listRoutes[stlCharges].params(r)
	if err == nil {
		var page stlapi.ChargePage
		if page, err = s.cfg.STL.ListCharges(r.Context(), stlapi.ChargeListQuery{Status: p["status"], SourceKind: p["source_kind"],
			SourcePartyID: p["source_party_id"], OrderID: p["order_id"], CostComponent: p["cost_component"], Number: p["number"], From: p["from"],
			Until: p["until"], Search: p["q"], After: p["after"], Limit: limit}); err == nil {
			writeJSON(w, http.StatusOK, okView(page))
			return
		}
	}
	s.fail(w, r, err)
}

// stlReads are STL's reads in the OpenAPI document.
var stlReads = []readRoute{
	{stlStatements, "stl.settlement_statement.list", "stl",
		"A page of the settlement statements the caller sees — those whose owner (who confirmed it) is within the caller's data scope — most recently changed first (a statement changes when a credit note or payable adjustment of it is requested or decided and when it is reversed), each with its formal number (absent for an opening statement and one confirmed before statements were numbered), kind (sales, purchase), status, counterparty, a sales statement's order, a purchase statement's orders and purchase commitments, currency, net, tax and amount in minor units, who confirmed it and when; not what is applied and open on it, which the read by ID derives. kind, status and counterparty_id keep those statements, order_id the sales statements of the order and the purchase statements with a line of it, commitment_id the purchase statements with a line of the commitment (never a sales statement, though a sales line records the commitment its goods came from), number the statement with this number, from (included) and until (excluded) bound the confirmation, q keeps those whose ID or number contains the text (?kind=, ?status=, ?counterparty_id=, ?order_id=, ?commitment_id=, ?number=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{stlReceivables, "stl.receivable.list", "stl",
		"A page of the receivables — the sales statements — the caller sees, most recently changed first, each with its statement's formal number, status (confirmed, or reversed: nothing is due), customer, order, currency, amount and its installments as stored (payment stage, amount, due instant); not what is applied and open, which the read by ID derives. status, counterparty_id, order_id, number and currency (an ISO code) narrow, open=true keeps those on which something is still unpaid (the read by ID answers an open amount above zero), due_from (included) and due_until (excluded) keep those with an installment due in the period, paid or not, q keeps those whose ID or number contains the text (?status=, ?counterparty_id=, ?order_id=, ?number=, ?currency=, ?open=true, ?due_from=, ?due_until=, ?q=, ?after=, ?limit=)", nil, false},
	{stlPayables, "stl.payable.list", "stl",
		"A page of the payables — the purchase statements — the caller sees, most recently changed first, each with its statement's formal number, status (confirmed, or reversed: nothing is due), supplier, the orders and purchase commitments of its lines, currency, amount and its installment as stored (amount, due instant); not what is applied, adjusted and open, which the read by ID derives. status, counterparty_id, number and currency (an ISO code) narrow, open=true keeps those on which something is still unpaid (the read by ID answers an open amount above zero), order_id and commitment_id keep those with a line of the order or the commitment, due_from (included) and due_until (excluded) those with an installment due in the period, paid or not, q those whose ID or number contains the text (?status=, ?counterparty_id=, ?order_id=, ?commitment_id=, ?number=, ?currency=, ?open=true, ?due_from=, ?due_until=, ?q=, ?after=, ?limit=)", nil, false},
	{stlFundRecords, "stl.fund_record.list", "stl",
		"A page of the fund records the caller sees — those whose owner (who recorded it) is within the caller's data scope — most recently changed first (a record changes when a difference is resolved, its payer verified or it is reversed), each with its formal number (a receipt voucher's when direction is in, a payment voucher's when out; absent for an opening prepayment's record and one from before fund records were numbered), kind, direction, status, counterparty, currency, the amount on the bank account with what was remitted and the stated bank charges, bank account, the bank's reference, value date, who recorded it and when; not what is applied, drawn and available, which the read by ID derives. direction (in, out), kind, status, counterparty_id and currency (an ISO code) narrow, number keeps the record with this number, claim_id those refunds that settle a remedy of one claim, from (included) and until (excluded) bound the value date, q keeps those whose ID, number or bank reference contains the text (?direction=, ?kind=, ?status=, ?counterparty_id=, ?currency=, ?number=, ?claim_id=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{stlCreditNotes, "stl.credit_note.list", "stl",
		"A page of the credit notes the caller sees — those whose owner (who requested it) is within the caller's data scope — most recently changed first (a credit note changes when it is decided), each with its formal number (absent while requested, when rejected and for one confirmed before credit notes were numbered), kind (price_allowance, return, claim), status, statement, order, the statement's customer, currency, amount, basis, who requested and decided it and when; not what is applied from it and its rest, which the read by ID derives. kind, status, statement_id, order_id and counterparty_id narrow, number keeps the credit note with this number, claim_id those that settle a remedy of one claim, from (included) and until (excluded) bound the request, q keeps those whose ID or number contains the text (?kind=, ?status=, ?statement_id=, ?order_id=, ?counterparty_id=, ?number=, ?claim_id=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{stlCharges, "stl.charge.list", "stl",
		"A page of the charges the caller sees — those whose owner (who recorded it) is within the caller's data scope — most recently changed first (a charge changes when it is billed, confirmed or allocated), each with its formal number (absent while estimated or pending and for one confirmed before charges were numbered), status, source (kind, party, the issuer's reference), fee category, currency, estimate and amount, cost component, the days it occurred on and is analysed on, the orders and shipments it benefits, who recorded, billed and confirmed it and when; not what is paid and open on it, which the read by ID derives. status, source_kind, source_party_id and cost_component narrow, order_id keeps the charges that benefit the order, number the charge with this number, from (included) and until (excluded) bound the day it occurred on (YYYY-MM-DD), q keeps those whose ID, number or source reference contains the text (?status=, ?source_kind=, ?source_party_id=, ?order_id=, ?cost_component=, ?number=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/stl/customers/{id}/credit", "stl.customer_credit.get", "stl",
		"A customer's credit: the limit version in force, every version, the limit requests, reservations and credit decisions the caller sees, and the exposure of the live reservations now", []string{"id"}, false},
	{"/api/brant/v1/stl/credit_reservations/{id}", "stl.credit_reservation.get", "stl",
		"A credit reservation of an order revision: its state now (reserved, expired, consumed or released), amounts, basis and history", []string{"id"}, false},
	{"/api/brant/v1/stl/credit_decisions/{id}", "stl.credit_decision.get", "stl",
		"A credit decision: its state now (open, released, rejected or expired), reasons, amounts, approvals and the reservation it allowed", []string{"id"}, false},
	{"/api/brant/v1/stl/fund_records/{id}", "stl.fund_record.get", "stl",
		"A fund record (FundRecordRef v1): kind, bank account, reference and evidence, remitted, received, stated charges, the difference resolved and unexplained, what is applied, drawn and still available, its commercial allocations (not 出口收汇核销), the line of a bank statement it was made from, whose file is evidence of it (statement_line), and the lines it is matched with now (statement_lines)", []string{"id"}, false},
	{"/api/brant/v1/stl/order_accounts/{id}", "stl.order_account.get", "stl",
		"An order's account: the payment stages of the revision it holds with what is applied and open on each, the applications, and the payment condition per scope (shipment, documents) now", []string{"id"}, false},
	{"/api/brant/v1/stl/applications/{id}", "stl.application.get", "stl",
		"An application of a receipt to an order payment stage: amount, state (applied or unapplied) and who applied and unapplied it", []string{"id"}, false},
	{"/api/brant/v1/stl/order_accounts/{id}/payment_plan_reviews", "stl.payment_plan_review.list", "stl",
		"An order account's payment plan reviews, latest order revision first: the revision each moved the account from and to, its state (open, settled or superseded), responsible role, items (stage removed, stage over-applied, credit portion changed) and their dispositions", []string{"id"}, false},
	{"/api/brant/v1/stl/settlement_statements/{id}", "stl.settlement_statement.get", "stl",
		"A settlement statement (sales: confirmed FUL shipment lines of one order; purchase: verified PUR supplier delivery lines of one supplier): its lines with the source each settles, its installments with what is applied and open, and the applications on it", []string{"id"}, false},
	{"/api/brant/v1/stl/receivables/{id}", "stl.receivable.get", "stl",
		"The business receivable of a sales statement: amount, applied and open, the installments by payment stage with their due instants and overdue days, and the applications on it (moved prepayments name the stage application they replace)", []string{"id"}, false},
	{"/api/brant/v1/stl/payables/{id}", "stl.payable.get", "stl",
		"The business payable of a purchase statement: amount, applied and open, its installment and the payments applied to it", []string{"id"}, false},
	{"/api/brant/v1/stl/payable_adjustments/{id}", "stl.payable_adjustment.get", "stl",
		"A payable adjustment (price_allowance, under_invoiced) of a purchase statement's payable: its formal number (absent while requested, when rejected and for one confirmed before adjustments were numbered), state (requested, confirmed, rejected), amount with its net and tax parts, the CNX purchase invoice that evidences it, basis, evidence, who requested and decided it and why, whether it counts (confirmed on a standing statement), and the statement it adjusts — ID, formal number, status, supplier. The caller reads it exactly when the payable's read shows it: the statement's owner and the adjustment's requester within the caller's data scope; otherwise NOT_FOUND, as one that does not exist", []string{"id"}, false},
	{"/api/brant/v1/stl/orders/{id}/settlement", "stl.order_settlement.get", "stl",
		"An order's settlement position: each payment stage of the order account's revision with what stands prepaid, settled and paid on it, the order's receivables (settled, applied, open, overdue; a reversed statement counts nothing), net sales less effective credit notes, the purchase statement lines of the order with their payables, and its cross-currency applications with their business settlement FX differences. It is the order account's position and is read by a caller who reads the account (GET /stl/order_accounts/{id}); to any other it is NOT_FOUND, as an order without an account. order_revision, currency and the stages with their amount and paid_minor are the account's, as its read shows them. A stage's settled_minor and unsettled_minor count every standing sales statement of the order, its prepaid_minor and the position's prepaid_minor every standing stage application and the fund record or credit note it comes from: a sum that counts a document the caller does not see is withheld — absent, never zero — and sums_withheld is true. receivables, purchase_lines, payables and fx_differences are those the caller sees, each as its own read shows it; settled_minor, applied_minor, open_minor, overdue_minor, credited_minor and net_sales_minor add up the receivables listed", []string{"id"}, false},
	{"/api/brant/v1/stl/credit_notes/{id}", "stl.credit_note.get", "stl",
		"A credit note (CreditNoteRef v1) of a sales statement's receivable: kind (price allowance, return, claim), state (requested, confirmed, rejected), amount, what stands applied from it and its rest, whether it counts against the statement's sales, basis, evidence, requester and decider; it changes no shipped quantity, refunds nothing and adjusts no tax-refund material", []string{"id"}, false},
	{"/api/brant/v1/stl/charges/{id}", "stl.charge.get", "stl",
		"A charge: its source, the orders or shipments it benefits, POL fee category, currency and conversion basis, its estimate and amount, its state (estimated, pending, confirmed) with who recorded, billed and confirmed it, and every allocation (basis, data basis, weights and shares by the largest remainder) with the one that counts; one split by what a loaded container consolidation measured names the consolidation, its version and the measure", []string{"id"}, false},
	{"/api/brant/v1/stl/orders/{id}/result", "stl.order_result.get", "stl",
		"An order's operating result in its analysis currency, derived now from its sources: forecast, executing and confirmed result (by shipment batch) with their sources and gaps, the business settlement FX difference and the net cash; the close conditions (fulfilment, receivables, payables, purchase costs, direct charges; claims not_enabled); the result's state, every immutable closing snapshot, review and reopening. Not legal profit or FX accounting", []string{"id"}, false},
	{stlOpenings, "stl.opening_balance.list", "stl",
		"A page of the opening items the caller sees — those whose owner (who recorded it) is within the caller's data scope — (receivables, payables, customer and supplier prepayments recorded at a cutoff), most recently changed first (an item changes when it is reversed), each with its source document, what was settled before the cutoff, what was open at it, what was applied since and what is open now. The first page (a request without after) also holds totals: those of the standing ones among all the items the query selects, not only the page's, per cutoff, kind and currency, oldest cutoff first (CN-AT16); a later page holds no totals. cutoff_at keeps the items of that cutoff (the instant exactly). The list is paged because nothing bounds how many items a cutoff holds — one per source document of the books it replaced; the first page derives every item it adds up, since STL stores no balance, so it takes longer the more items the query selects, and a later page derives only its own (?cutoff_at=, ?after=, ?limit=)", nil, false},
	{"/api/brant/v1/stl/opening_balances/{id}", "stl.opening_balance.get", "stl",
		"An opening item: its kind, cutoff, source document (amount, issued), party and order reference, what was settled before the cutoff and open at it, what was applied since and is open now, with its opening statement's receivable or payable or its opening fund record", []string{"id"}, false},
	// The pages 客户信用 and 订单损益 (owner 2026-12-21, ui-reads-d).
	{stlCustomerCredits, "stl.customer_credit.list", "stl",
		"A page of the customers' credit — every customer whose credit a command made, to every holder of stl.read, as GET /stl/customers/{id}/credit answers it — the customer whose latest limit version was published most recently first, then the customers without a limit version, each by customer ID descending (limit versions are shown to every reader; not ordered by the last change of the customer's credit, which moves with commands on reservations and decisions the reader may not see), each with its row version, how many limit versions were published and when the latest was, the limit version in force at the page's checked_at (absent when none is: the credit policy's default limit applies) and whether a limit request the caller sees awaits its decision; not the exposure, which the read by ID derives from every live reservation and open receivable and STL never stores. party_id narrows to one customer, limit_status keeps those with a limit in force now (in_force) or none (none), request_pending=true those with a limit request the caller sees awaiting its decision, q those whose customer ID contains the text (?party_id=, ?limit_status=, ?request_pending=, ?q=, ?after=, ?limit=)", nil, false},
	{stlLimitRequests, "stl.credit_limit_request.list", "stl",
		"A page of the credit limit requests the caller sees — those whose owner (who requested it) is within the caller's data scope, as the customer's credit lists them — most recently decided or requested first (an approval that does not yet decide it, the first of two above the top tier, moves its version and approvals but not its place), each as GET /stl/credit_limit_requests/{id} answers it: customer, state (requested, published, rejected), version, currency and amount with its sources, validity, credit policy, reason, who requested it and when, the approvals, who decided it, when and why, and the limit version it published. party_id and status narrow, from (included) and until (excluded) bound the request, q keeps those whose ID contains the text (?party_id=, ?status=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{stlLimitRequests + "/{id}", "stl.credit_limit_request.get", "stl",
		"A credit limit request as the customer's credit lists it, with its customer: state, version, currency and amount with its sources and their evidence, validity, credit policy, reason, who requested it and when, the approvals, who decided it, when and why, and the limit version it published. NOT_FOUND, as one that does not exist, when its owner (who requested it) is outside the caller's data scope", []string{"id"}, false},
	{stlReservations, "stl.credit_reservation.list", "stl",
		"A page of the credit reservations the caller sees — those whose owner (who reserved it; for one carried over, the owner of the reservation it carries) is within the caller's data scope — most recently released, consumed or reserved first, each as GET /stl/credit_reservations/{id} answers it, its state judged at its checked_at (reserved at or after its expiry is expired). party_id, order_id (every revision of the order) and status (the stored one: reserved, consumed, released) narrow, from (included) and until (excluded) bound when it was reserved, q keeps those whose ID contains the text (?party_id=, ?order_id=, ?status=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{stlDecisions, "stl.credit_decision.list", "stl",
		"A page of the credit decisions — the credit exceptions — the caller sees, those whose owner (who reserved the credit that opened it) is within the caller's data scope, most recently decided or opened first (an approval that does not yet decide it, the first of two above the top tier, moves its version and approvals but not its place), each as GET /stl/credit_decisions/{id} answers it with its approvals and the reservation it allowed, its state judged at its checked_at (an open or released decision no reservation used is expired at or after its expiry). party_id, order_id (every revision of the order) and status (the stored one: open, released, rejected) narrow, from (included) and until (excluded) bound when it was opened, q keeps those whose ID contains the text (?party_id=, ?order_id=, ?status=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{stlOrderResults, "stl.order_result.list", "stl",
		"A page of the order results whose orders TRD shows the caller — exactly the results GET /stl/orders/{id}/result answers it: TRD's sight of the order (its quote's owner within the caller's data scope), not STL's data scope. The orders the caller reads are asked of TRD first and only their results are read: no other result is read, counted or named in a cursor. Most recently reviewed, closed or reopened first, then the results never reviewed (made open, at version 0, by a charge of their order), each by order ID descending. Each entry holds the customer the order's account names (absent for an order without an account), its state (open, reviewed, settled; a reopened result is open with a last closing that is reopened), version, when it was last reviewed, closed or reopened (absent for a result never reviewed), last review, and last closing with the confirmed figures its snapshot stores in the result currency (net sales, credits, purchase cost, direct charges, result, margin), whether it closed a cancelled order's result, who closed it, when and why; not the live close conditions, which the read by ID derives from TRD, FUL, PUR and STL. figures=true adds the live figures of each result as the read by ID derives them now (forecast, executing, confirmed: net sales, credits, purchase cost, direct charges, result, margin and gaps, without what each counts), or figures_refused with the code the read by ID refuses with now; a page then holds at most 50 results. order_id, customer_id (the customer the order's account names, as in GET /stl/margin_summary) and status narrow, from (included) and until (excluded) bound the last closing (a result never closed is then left out), q keeps those whose order ID contains the text (?order_id=, ?customer_id=, ?status=, ?from=, ?until=, ?q=, ?figures=true, ?after=, ?limit=)", nil, false},
	// Posting vouchers for the external ledger (S7-08).
	{stlGLExports, "stl.gl_export.list", "stl",
		"A page of the batches of posting vouchers for the company's external general ledger, most recently prepared first, for a caller with company data scope (another caller's page is empty): each with its state (prepared, released, posted, discarded), version, posting profile and that profile's target system and book currency, its period, how many vouchers it holds and how many have their number in the ledger, and who prepared, discarded and released it and when. status narrows, from (included) and until (excluded) keep the batches whose period overlaps theirs, q those whose ID contains the text, or with a voucher whose source ID, document number or number in the ledger does (?status=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{stlGLExports + "/{id}", "stl.gl_export.get", "stl",
		"A batch of posting vouchers: what the list states, its rates, what its vouchers debit and credit in each currency and in the book currency, waiting_facts (what STL recorded, from the first period a standing batch covers until this batch's until, that no standing batch holds), its files with their SHA-256, and every voucher: the fact it posts (source, source_id, source_seq, source_number, event), its dates and summary, the voucher it reverses with that one's number in the ledger, its own number in the ledger with who recorded it, and its lines (side, account, posting role, amount in the fact's currency and in the book currency, both below zero on a reverse voucher, and the auxiliary customer, supplier and order; missing names those the account takes that the fact does not state). Brant is not the statutory ledger: a voucher is an instruction the company's accountant posts there", []string{"id"}, false},
	{stlGLExportFile, "stl.gl_export.file", "stl",
		"A file of a released batch, as an attachment, the same bytes on every download, their SHA-256 in the header X-Content-SHA256: format json or csv is STL's standard file of any batch, kingdee and yonyou the voucher-import layout of a batch whose posting profile is for that ledger (INVALID_KNOWN_VALUE at /format for another; NOT VERIFIED against a real import: a company tries it with its own software first). INVALID_STATE for a batch that is not released", []string{"id"}, false},
	// Export credit insurance and forward exchange contracts (S8-01).
	{stlPolicies, "stl.credit_insurance_policy.list", "stl",
		"A page of the company's export credit insurance policies (出口信用保险保单), to every holder of stl.read, most recently changed first: each with its number, insurer (a party or a name), currency, its state at the page's checked_at (not_yet_valid, in_force, expired, ended), from when the insurer ended an ended one, and the terms it is judged by then: its period, the insured percentages for commercial and political risk, the maximum liability, within how many days of the shipment a shipment is declared and within how many days of the due date non-payment is reported. state narrows, ending_before keeps those whose cover by these terms ends before it, q those whose ID, number or insurer contains the text (?state=, ?ending_before=, ?q=, ?after=, ?limit=)", nil, false},
	{stlPolicies + "/{id}", "stl.credit_insurance_policy.get", "stl",
		"An export credit insurance policy: what the list states, every version (terms, or with none the insurer's end) with from when it applies, its reason, evidence and who recorded it when, and the buyer limits under it with their states", []string{"id"}, false},
	{stlBuyerLimits, "stl.insured_buyer_limit.list", "stl",
		"A page of the buyer limits (买方信用限额) the insurer approved under the company's policies, to every holder of stl.read, most recently changed first: each with its policy, customer and currency, its state at the page's checked_at, from when the insurer ended an ended one, and the terms it is judged by then: its period, the approved amount, the longest payment term in days, the payment modes and conditions as the approval states them, and the approval number. policy_id, party_id and state narrow, ending_before keeps those whose cover by these terms ends before it, q those whose ID, customer or approval number contains the text (?policy_id=, ?party_id=, ?state=, ?ending_before=, ?q=, ?after=, ?limit=)", nil, false},
	{stlBuyerLimits + "/{id}", "stl.insured_buyer_limit.get", "stl",
		"An insured buyer limit: what the list states, the state of its policy, what its shipments left on credit that no payment has covered yet (open_minor), and what may still leave (remaining_minor, absent when the limit or its policy is not in force); every version, the customer's credit limits that rest on it, and, when the limit's owner (who recorded it) is within the caller's data scope, every shipment that left under it with what it left on credit and what of that is open", []string{"id"}, false},
	{stlDeclarations, "stl.insurance_declaration.list", "stl",
		"A page of the shipments to be declared to the credit insurer (出运申报) the caller sees (those of a buyer limit whose owner, who recorded it, is within the caller's data scope), most recently changed first: each with its state at the page's checked_at (open, overdue once the last day to declare is over, declared, dismissed), order, customer, buyer limit and policy, what the shipment left on credit, the day it left, the last day to declare it, and what was declared last. Days are dates in the company's time zone. state, party_id and order_id narrow, due_before keeps those whose last day to declare is before it, q those whose shipment, order or declaration number contains the text (?state=, ?party_id=, ?order_id=, ?due_before=, ?q=, ?after=, ?limit=)", nil, false},
	{stlDeclarations + "/{id}", "stl.insurance_declaration.get", "stl",
		"The declaration of a shipment, by the shipment's ID: what the list states, the versions of the buyer limit and the policy the goods left under, every version of what was declared, who dismissed it and why, what of its amount on credit is unpaid, and the installments on credit of the sales statement that settles the shipment that are past due and unpaid, each with the last day to report its non-payment to the insurer (报损; the report itself is made outside Brant)", []string{"id"}, false},
	{stlForwards, "stl.fx_forward.list", "stl",
		"A page of the forward exchange contracts (远期结汇合约) the caller sees (those whose owner, who recorded it, is within the caller's data scope), most recently changed first (a delivery does not change a contract): each with its number, bank (a bank account of the company or a name), what it sells and buys, its rate in units of the bought currency for one of the sold, its trade date and delivery window, its state at the page's checked_at (pending, deliverable, lapsed, delivered, closed_out) and what is left of it. state, bank_account_id and sold_currency narrow, deliver_before keeps those whose last day of delivery is before it, q those whose ID, number or bank name contains the text (?state=, ?bank_account_id=, ?sold_currency=, ?deliver_before=, ?q=, ?after=, ?limit=)", nil, false},
	{stlForwards + "/{id}", "stl.fx_forward.get", "stl",
		"A forward exchange contract with what it brought: what the list states, every list of the orders it hedged, its deliveries (the conversions that name it, reversed ones included) and close-outs, and for each hedged order and each order whose receipts were delivered under it what was converted, for how much, and the exchange difference against the order's analysis rate, by the rule and to the cent of the order's result; each delivery states its part of these differences. reference_rate_id with reference_rate_revision, a published fx_rate revision from the sold into the bought currency, adds the same against that rate (REFERENCE_INVALID, FX_SCOPE_MISMATCH at /reference_rate_id). gap names why an order states no difference: TRD does not show it to the caller (not_shown), or it is in other currencies (other_currency)", []string{"id"}, false},
	// Letters of credit and presentations (S8-01).
	{stlLetters, "stl.letter_of_credit.list", "stl",
		"A page of the letters of credit the caller sees — those whose recorder is within the caller's data scope, and those of which the caller sees the account of every order they cover — the last changed first: each with its state (received, accepted, closed), version, the terms that count (the accepted ones, or as received while none are: number, applicant, issuing bank, amount, latest shipment and expiry, the days for presenting documents and whether the letter of credit states them), what was drawn under it, what that leaves of its amount (remaining_minor) and what may still be drawn with the plus tolerance (drawable_minor), whether an amendment is requested or waits for our decision, the revision we neither accepted nor refused (waiting_revision) and whether it was reviewed (waiting_reviewed), how many open findings have to be amended and whether an order it covers has changed since its last review. status, customer_id (the applicant), order_id and amendment narrow, waiting keeps those that wait for us: an amendment that came, or the terms as received while no amendment of them is asked for, expires_before and latest_shipment_before (dates, excluded) those that expire or have their latest shipment before the day — by the expiry where the terms state no latest shipment date —, q those whose ID or number contains the text (?status=, ?customer_id=, ?order_id=, ?amendment=, ?waiting=true, ?expires_before=, ?latest_shipment_before=, ?q=, ?after=, ?limit=)", nil, false},
	{stlLetters + "/{id}", "stl.letter_of_credit.get", "stl",
		"A letter of credit with its history: every revision of its terms (as issued and as each amendment leaves them) with who recorded, accepted or rejected it, what it covers each order for and what was drawn, the findings of the reviews and of persons with what became of them, the reviews with the order revisions they compared, the amendments asked for, the presentations under it the caller sees, and how it was closed. differences are what the terms that stand differ in from the orders as they are now, as a review would find them: the read changes nothing. The goods description, the wording of documents, the additional conditions and transhipment are for a person to compare. Notices: bank_holidays_not_applied, a last day is a calendar day and UCP 600 article 29 is not applied. NOT VERIFIED: no bank and no expert on UCP 600 has checked the comparison", []string{"id"}, false},
	{stlPresentations, "stl.presentation.list", "stl",
		"A page of the presentations of documents the caller sees — those whose preparer is within the caller's data scope, and those of which the caller sees the order's account — the last changed first: each with its state (prepared, presented, honoured, accepted, deferred, refused, cancelled), version, instrument (letter_of_credit, documents_against_payment, documents_against_acceptance), letter of credit, order, shipment, the amount it draws, the last day to present (a calendar day: UCP 600 article 29 is not applied), when it was presented and the bank's reference, when an accepted draft or a deferred payment falls due, and how many of its discrepancies are open. status, order_id, shipment_id and letter_of_credit_id narrow, last_day_before (a date, excluded) keeps the prepared ones that have to be presented before the day, discrepancy=open those that stand, neither refused nor cancelled, with one that is not settled, q those whose ID or bank reference contains the text (?status=, ?order_id=, ?shipment_id=, ?letter_of_credit_id=, ?last_day_before=, ?discrepancy=, ?q=, ?after=, ?limit=)", nil, false},
	{stlPresentations + "/{id}", "stl.presentation.get", "stl",
		"A presentation of a shipment's documents under a letter of credit or as a collection: what the list states, the revision of the terms it was prepared under, the bill of lading's on-board date and the days it counts from, its documents (a version the shipment's document set issued, with the version issued now, or an EVD source), its discrepancies with who raised each and how it was settled, checks (what data cannot prove, for a person to compare, and a drawing that is less or more than the order's payment stages leave for it: never said to comply), the bank's answers, its undertaking, and the order's payment stages it is to be paid under with what is applied to them. A presentation moves no money: what the bank pays is a fund record applied to the stage or the receivable. Notices: bank_holidays_not_applied under a letter of credit, as its own read states it; a collection has no last day. NOT VERIFIED: no bank and no expert on UCP 600 or URC 522 has checked these rules", []string{"id"}, false},
	// Bank statements (S8-03).
	{stlBankStatements, "stl.bank_statement.list", "stl",
		"A page of the company's bank statements (银行对账单), to a caller with company data scope and to nobody else, the last changed first (a decision on a line changes its statement): each with its state (open while a line of it is open, done when none is, discarded), bank account, currency, format, file (EVD), number (absent for a table), first and last day, opening and closing balance (absent when the file states none), how many lines it has and how many are open, who imported it and when. previous_statement_id is the statement of the account before it, gap_minor its opening balance less the closing balance of that one: 0 when it begins where that one ends, absent when nothing compares. A gap is a fact, not an error: a statement between them is missing. bank_account_id and state narrow, gap=found keeps those with a gap, from and until (dates, included) those with a day in that period, q those whose ID or number contains the text (?bank_account_id=, ?state=, ?gap=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{stlBankStatements + "/{id}", "stl.bank_statement.get", "stl",
		"A bank statement with its lines in the order of the file: what the list states, the layout a table was read with, whether the file names its account (account_stated), the file's SHA-256, the closing balance of the statement before, who discarded it and why, and every line as the list of lines states it with every decision on it. NOT VERIFIED: no bank's own file was at hand", []string{"id"}, false},
	{stlBankLines, "stl.bank_statement_line.list", "stl",
		"A page of the lines of the company's bank statements, to a caller with company data scope and to nobody else, the last changed first; state=open is the worklist. Each states what the bank says — booking and value date, direction, amount, the balance after it, the bank's and the owner's reference, the other party with the last characters of its account, the text — and where it stands (open, matched, set_aside, discarded with its statement): the fund records it is matched with, or the category and the note it is set aside with, or, for an open line, up to five proposals of fund records that may have recorded it, those with its bank reference first, then those of its amount valued within five days. Nothing is matched without a person. record_reference is the bank reference a fund record made from the line has to state, absent when the person states one. row_version is the version a command on the line expects. bank_account_id, statement_id, state and direction narrow, from and until (dates, included) bound the value date, q keeps those whose statement ID, references, counterparty or text contains the text (?bank_account_id=, ?statement_id=, ?state=, ?direction=, ?from=, ?until=, ?q=, ?after=, ?limit=)", nil, false},
	{stlBankReconciliation, "stl.bank_reconciliation.get", "stl",
		"What of a bank account agrees in a period of at most 366 days, each side by its value date (a fund record's is its day in the company's time zone), to a caller with company data scope: open_lines are on the account and not recorded, open_records are standing fund records no line is matched with (a conversion counts on each of its two accounts), at most 500 of either (lines_cut, records_cut: there are more), and totals, for each currency and direction, count and add up all lines with what of them is matched, set aside and open, and all fund records with what of them no line is matched with. All three parameters are required (?bank_account_id=, ?from=, ?until=, dates, included)", nil, false},
}
