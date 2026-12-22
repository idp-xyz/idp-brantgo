package httpapi

import icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"

// ICO is what the transport needs from the intercompany context (S8-02). Nil leaves its commands and reads out.
type ICO interface {
	icoapi.Commands
	icoapi.Queries
	icoapi.ListQueries
	icoapi.Reconciler
	icoapi.Auditor
}

func icoCommands(c ICO) *commandSet {
	// ICO names its objects internal_order_id, agreement_id, counterpart_company_id and message_id: no member is renamed to id.
	return &commandSet{bc: "ico", contract: icoapi.Contract, auditor: c, audit: c.AuditPage, reconcile: reconciler(c.Reconcile), commands: map[string]commandFunc{
		icoapi.CommandRegisterCounterpart: reflected("", "", receiptOf[icoapi.Receipt](c.RegisterCounterpart)),
		icoapi.CommandCloseCounterpart:    reflected("", "", receiptOf[icoapi.Receipt](c.CloseCounterpart)),
		icoapi.CommandProposeAgreement:    reflected("", "", receiptOf[icoapi.Receipt](c.ProposeAgreement)),
		icoapi.CommandSignAgreement:       reflected("", "", receiptOf[icoapi.Receipt](c.SignAgreement)),
		icoapi.CommandDeclineAgreement:    reflected("", "", receiptOf[icoapi.Receipt](c.DeclineAgreement)),
		icoapi.CommandEndAgreement:        reflected("", "", receiptOf[icoapi.Receipt](c.EndAgreement)),
		icoapi.CommandPlaceOrder:          reflected("", "", receiptOf[icoapi.Receipt](c.PlaceOrder)),
		icoapi.CommandAcceptOrder:         reflected("", "", receiptOf[icoapi.Receipt](c.AcceptOrder)),
		icoapi.CommandDeclineOrder:        reflected("", "", receiptOf[icoapi.Receipt](c.DeclineOrder)),
		icoapi.CommandCancelOrder:         reflected("", "", receiptOf[icoapi.Receipt](c.CancelOrder)),
		icoapi.CommandBindOrder:           reflected("", "", receiptOf[icoapi.Receipt](c.BindOrder)),
		icoapi.CommandBindCommitments:     reflected("", "", receiptOf[icoapi.Receipt](c.BindCommitments)),
		icoapi.CommandStateSettlement:     reflected("", "", receiptOf[icoapi.Receipt](c.StateSettlement)),
		icoapi.CommandAcceptDifference:    reflected("", "", receiptOf[icoapi.Receipt](c.AcceptDifference)),
		icoapi.CommandResendMessage:       reflected("", "", receiptOf[icoapi.Receipt](c.ResendMessage)),
	}}
}

const (
	icoCounterparts = "/api/brant/v1/ico/counterparts"
	icoAgreements   = "/api/brant/v1/ico/internal_agreements"
	icoOrders       = "/api/brant/v1/ico/internal_orders"
	icoSettlements  = "/api/brant/v1/ico/internal_settlements"
	icoMessages     = "/api/brant/v1/ico/channel_messages"
	icoGroupMargins = "/api/brant/v1/ico/group_margins"
	icoOrderMargin  = "/api/brant/v1/ico/orders/{id}/group_margin"
)

func (s *server) icoRoutes(mux routeMux) {
	c := s.cfg.ICO
	mux.Handle("GET "+icoCounterparts, listOf(s, icoCounterparts, func(p map[string]string, limit int) icoapi.CounterpartListQuery {
		return icoapi.CounterpartListQuery{State: p["state"], After: p["after"], Limit: limit}
	}, c.ListCounterparts))
	mux.Handle("GET "+icoCounterparts+"/{id}", s.authenticated(read(s, c.GetCounterpart, okView[icoapi.CounterpartView])))
	mux.Handle("GET "+icoAgreements, listOf(s, icoAgreements, func(p map[string]string, limit int) icoapi.AgreementListQuery {
		return icoapi.AgreementListQuery{State: p["state"], CounterpartCompanyID: p["counterpart_company_id"], Side: p["side"], Search: p["q"], After: p["after"], Limit: limit}
	}, c.ListAgreements))
	mux.Handle("GET "+icoAgreements+"/{id}", s.authenticated(read(s, c.GetAgreement, okView[icoapi.AgreementView])))
	mux.Handle("GET "+icoOrders, listOf(s, icoOrders, func(p map[string]string, limit int) icoapi.InternalOrderListQuery {
		return icoapi.InternalOrderListQuery{State: p["state"], CounterpartCompanyID: p["counterpart_company_id"], Side: p["side"], OrderID: p["order_id"],
			Deviating: p["deviating"] != "", Search: p["q"], After: p["after"], Limit: limit}
	}, c.ListOrders))
	mux.Handle("GET "+icoOrders+"/{id}", s.authenticated(read(s, c.GetOrder, okView[icoapi.InternalOrderView])))
	mux.Handle("GET "+icoSettlements, listOf(s, icoSettlements, func(p map[string]string, limit int) icoapi.SettlementListQuery {
		return icoapi.SettlementListQuery{State: p["state"], CounterpartCompanyID: p["counterpart_company_id"], After: p["after"], Limit: limit}
	}, c.ListSettlements))
	mux.Handle("GET "+icoSettlements+"/{id}", s.authenticated(read(s, c.GetSettlement, okView[icoapi.SettlementView])))
	mux.Handle("GET "+icoMessages, listOf(s, icoMessages, func(p map[string]string, limit int) icoapi.MessageListQuery {
		return icoapi.MessageListQuery{State: p["state"], Kind: p["kind"], Direction: p["direction"], CounterpartCompanyID: p["counterpart_company_id"],
			ObjectID: p["object_id"], After: p["after"], Limit: limit}
	}, c.ListMessages))
	mux.Handle("GET "+icoMessages+"/{id}", s.authenticated(read(s, c.GetMessage, okView[icoapi.MessageView])))
	mux.Handle("GET "+icoGroupMargins, listOf(s, icoGroupMargins, func(p map[string]string, limit int) icoapi.GroupMarginListQuery {
		return icoapi.GroupMarginListQuery{CounterpartCompanyID: p["counterpart_company_id"], From: p["from"], Until: p["until"], After: p["after"], Limit: limit}
	}, c.ListGroupMargins))
	mux.Handle("GET "+icoGroupMargins+"/{id}", s.authenticated(read(s, c.GetGroupMargin, okView[icoapi.GroupMarginView])))
	mux.Handle("GET "+icoOrderMargin, s.authenticated(read(s, c.GetOrderGroupMargin, okView[icoapi.GroupMarginView])))
}

var icoReads = []readRoute{
	{icoCounterparts, "ico.counterpart.list", "ico",
		"A page of the companies of the group this company registered as counterparts, most recently changed first: the party that stands for each here, the side this company takes, what the other company's own registration of this one says as far as its messages arrived, whether both are open so that messages cross, and how many were sent, received and still wait. Every read of ICO needs company data scope: without it a list is empty and an object NOT_FOUND (?state=, ?after=, ?limit=)", nil, false},
	{icoCounterparts + "/{id}", "ico.counterpart.get", "ico",
		"A registration by the counterpart's company ID, with every change of it: who registered or closed it when, for which party, on what evidence or for what reason", []string{"id"}, false},
	{icoAgreements, "ico.internal_agreement.list", "ico",
		"A page of the agreements with companies of the group on the internal price, most recently changed first, each with the number, currency, price rule and time of its latest version; q keeps those whose ID or number contains the text (?state=, ?counterpart_company_id=, ?side=, ?q=, ?after=, ?limit=)", nil, false},
	{icoAgreements + "/{id}", "ico.internal_agreement.get", "ico",
		"An agreement: each version with its terms, the content_sha256 a company signs, who proposed, signed or declined it in which company and when, the version in force now, and the notices of its end", []string{"id"}, false},
	{icoOrders, "ico.internal_order.list", "ico",
		"A page of the internal orders with companies of the group, most recently changed first; order_id keeps those of one of this company's own export orders (the external order it buys for, or the one it bound), deviating those with a bound document that is no longer what the internal order says, in either company, q those whose ID contains the text (?state=, ?counterpart_company_id=, ?side=, ?order_id=, ?deviating=true, ?q=, ?after=, ?limit=)", nil, false},
	{icoOrders + "/{id}", "ico.internal_order.get", "ico",
		"An internal order, the same in both companies: each version with its lines, how each internal unit price was found, its total and answer, the request to cancel that waits, and what each company last said of its own bound documents, with every difference and both figures", []string{"id"}, false},
	{icoSettlements, "ico.internal_settlement.list", "ico",
		"A page of the settlements of accepted internal orders, most recently changed first: what the seller stated it has receivable and the buyer payable, less credits, whether the two latest statements match, how many differences there are and until when both companies accepted all of them (?state=, ?counterpart_company_id=, ?after=, ?limit=)", nil, false},
	{icoSettlements + "/{id}", "ico.internal_settlement.get", "ico",
		"The settlement of an internal order by its ID: each company's latest statement by shipment and line with quantity, amount, credits and payments, and every difference between the two with who accepted it, why and until when", []string{"id"}, false},
	{icoMessages, "ico.channel_message.list", "ico",
		"A page of the messages to and from the companies of the group, most recently changed first, without their contents; a refused one says why the other company did not take it and holds up those after it (?state=, ?kind=, ?direction=, ?counterpart_company_id=, ?object_id=, ?after=, ?limit=)", nil, false},
	{icoMessages + "/{id}", "ico.channel_message.get", "ico",
		"A message of the channel: who sealed it when, about what, its sequence and hash, and what became of it", []string{"id"}, false},
	{icoGroupMargins, "ico.group_margin.list", "ico",
		"A page of what the group earned on each accepted internal order, most recently changed first, and the totals of the whole query by group currency, for those first accepted from from (included) until until (excluded). Needs ico.group_margin. An order without a margin says why in open and is in no total. Management information, not a statutory consolidated account (?counterpart_company_id=, ?from=, ?until=, ?after=, ?limit=)", nil, false},
	{icoGroupMargins + "/{id}", "ico.group_margin.get", "ico",
		"What the group earned on an internal order: external revenue, each company's costs, the internal sale and purchase that cancel, the internal price and the unrealised profit of what is sold inside and not yet outside, by line, and the statements and exchange rates it rests on. What is not known or not disclosed is absent and named in open, never zero. Needs ico.group_margin. Management information, not a statutory consolidated account", []string{"id"}, false},
	{icoOrderMargin, "ico.group_margin.order", "ico",
		"The same for one of the buying company's external orders with all its internal orders, by the export order's ID. Needs ico.group_margin", []string{"id"}, false},
}
