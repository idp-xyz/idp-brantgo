package httpapi

import (
	"go.idp.xyz/idp-brant/internal/ai/approvalgrant"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	"go.idp.xyz/idp-brant/internal/ai/proposal"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	stkapi "go.idp.xyz/idp-brant/internal/contexts/stk/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	"go.idp.xyz/idp-brant/internal/foundation/accounts"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
	refapi "go.idp.xyz/idp-brant/internal/reference/api"
)

// The reads the web workbench still lacked (S7-06, second half; owner 2026-12-22), a block for each context. CRM's are
// in crm.go. listRoutes states their filters.
const (
	evdSources = "/api/brant/v1/evd/sources"
	evdFiles   = "/api/brant/v1/evd/files"

	supLogisticsOffers = "/api/brant/v1/sup/logistics_offers"

	cstMeasurements = "/api/brant/v1/cst/measurements"
	cstAttestations = "/api/brant/v1/cst/source_attestations"

	catProfiles = "/api/brant/v1/cat/declaration_profiles"
	catMappings = "/api/brant/v1/cat/item_code_mappings"

	refScreeningLists = "/api/brant/v1/ref/screening_lists"
	refProgrammeLists = "/api/brant/v1/ref/country_programme_lists"

	stkModule       = "/api/brant/v1/stk/module"
	stkBalances     = "/api/brant/v1/stk/balances"
	stkReservations = "/api/brant/v1/stk/reservations"

	mfgModule = "/api/brant/v1/mfg/module"
	mfgPlans  = "/api/brant/v1/mfg/collaboration_plans"

	stlOrderAccounts   = "/api/brant/v1/stl/order_accounts"
	stlPlanReviews     = "/api/brant/v1/stl/payment_plan_reviews"
	stlReceivableAging = "/api/brant/v1/stl/receivable_aging"
	stlPayableAging    = "/api/brant/v1/stl/payable_aging"
	stlMarginSummary   = "/api/brant/v1/stl/margin_summary"

	authAccounts = "/api/brant/v1/auth/accounts"
	authRoles    = "/api/brant/v1/auth/roles"

	msgDeadLetters = "/api/brant/v1/msg/dead_letters"
)

func (s *server) workbenchRoutes(mux routeMux) {
	c := s.cfg
	mux.Handle("GET "+evdSources, listOf(s, evdSources, func(p map[string]string, limit int) evdapi.SourceListQuery {
		return evdapi.SourceListQuery{Kind: p["kind"], Provider: p["provider"], FileID: p["file_id"], From: p["from"], Until: p["until"],
			Search: p["q"], After: p["after"], Limit: limit}
	}, c.EVD.ListSources))
	mux.Handle("GET "+evdFiles, listOf(s, evdFiles, func(p map[string]string, limit int) evdapi.FileListQuery {
		return evdapi.FileListQuery{MimeType: p["mime_type"], Origin: p["origin"], From: p["from"], Until: p["until"], Search: p["q"],
			After: p["after"], Limit: limit}
	}, c.EVD.ListFiles))

	mux.Handle("GET "+supLogisticsOffers, listOf(s, supLogisticsOffers, func(p map[string]string, limit int) supapi.LogisticsOfferQuery {
		return supapi.LogisticsOfferQuery{SupplierID: p["supplier_id"], Status: p["status"], Search: p["q"], After: p["after"], Limit: limit}
	}, c.SUP.ListLogisticsOffers))

	mux.Handle("GET "+cstMeasurements, listOf(s, cstMeasurements, func(p map[string]string, limit int) cstapi.MeasurementListQuery {
		return cstapi.MeasurementListQuery{Status: p["status"], Kind: p["kind"], LineID: p["line_id"], Search: p["q"], After: p["after"], Limit: limit}
	}, c.CST.ListMeasurements))
	mux.Handle("GET "+cstAttestations, listOf(s, cstAttestations, func(p map[string]string, limit int) cstapi.AttestationListQuery {
		return cstapi.AttestationListQuery{SourceID: p["source_id"], Verdict: p["verdict"], After: p["after"], Limit: limit}
	}, c.CST.ListAttestations))

	mux.Handle("GET "+catProfiles, listOf(s, catProfiles, func(p map[string]string, limit int) catapi.DeclarationProfileQuery {
		return catapi.DeclarationProfileQuery{SkuID: p["sku_id"], Status: p["status"], Search: p["q"], After: p["after"], Limit: limit}
	}, c.CAT.PageDeclarationProfiles))
	mux.Handle("GET "+catMappings, listOf(s, catMappings, func(p map[string]string, limit int) catapi.ItemCodeMappingQuery {
		return catapi.ItemCodeMappingQuery{PartyID: p["party_id"], SkuID: p["sku_id"], Status: p["status"], Search: p["q"], After: p["after"],
			Limit: limit}
	}, c.CAT.ListItemCodeMappings))

	lists := func(p map[string]string, limit int) refapi.ListQuery {
		return refapi.ListQuery{Search: p["q"], After: p["after"], Limit: limit}
	}
	mux.Handle("GET "+refScreeningLists, listOf(s, refScreeningLists, lists, c.REF.ListScreeningLists))
	mux.Handle("GET "+refProgrammeLists, listOf(s, refProgrammeLists, lists, c.REF.ListProgrammeLists))

	if c.STK != nil {
		mux.Handle("GET "+stkModule, one(s, stkModule, c.STK.GetSetting))
		mux.Handle("GET "+stkBalances, listOf(s, stkBalances, func(p map[string]string, limit int) stkapi.BalanceListQuery {
			return stkapi.BalanceListQuery{SkuID: p["sku_id"], LocationID: p["location_id"], BatchID: p["batch_id"], CustodyKind: p["custody_kind"],
				Available: p["available"] != "", Search: p["q"], After: p["after"], Limit: limit}
		}, c.STK.ListBalances))
		mux.Handle("GET "+stkReservations, listOf(s, stkReservations, func(p map[string]string, limit int) stkapi.ReservationListQuery {
			return stkapi.ReservationListQuery{Status: p["status"], SkuID: p["sku_id"], OrderID: p["order_id"], Search: p["q"], After: p["after"],
				Limit: limit}
		}, c.STK.ListReservations))
		mux.Handle("GET "+stkReservations+"/{id}", s.authenticated(read(s, c.STK.GetReservation, okView[stkapi.ReservationView])))
	}

	if c.MFG != nil {
		mux.Handle("GET "+mfgModule, one(s, mfgModule, c.MFG.GetSetting))
		mux.Handle("GET "+mfgPlans, listOf(s, mfgPlans, func(p map[string]string, limit int) mfgapi.PlanListQuery {
			return mfgapi.PlanListQuery{Status: p["status"], OrderID: p["order_id"], FactoryID: p["factory_id"], Search: p["q"], After: p["after"],
				Limit: limit}
		}, c.MFG.ListPlans))
	}

	if c.STL != nil {
		mux.Handle("GET "+stlOrderAccounts, listOf(s, stlOrderAccounts, func(p map[string]string, limit int) stlapi.OrderAccountListQuery {
			return stlapi.OrderAccountListQuery{PartyID: p["party_id"], OrderID: p["order_id"], Status: p["status"], Open: p["open"] != "",
				Search: p["q"], After: p["after"], Limit: limit}
		}, c.STL.ListOrderAccounts))
		mux.Handle("GET "+stlPlanReviews, listOf(s, stlPlanReviews, func(p map[string]string, limit int) stlapi.PaymentPlanReviewListQuery {
			return stlapi.PaymentPlanReviewListQuery{Status: p["status"], OrderID: p["order_id"], After: p["after"], Limit: limit}
		}, c.STL.PagePaymentPlanReviews))
		aging := func(p map[string]string, _ int) stlapi.AgingQuery {
			return stlapi.AgingQuery{AsOf: p["as_of"], CounterpartyID: p["counterparty_id"]}
		}
		mux.Handle("GET "+stlReceivableAging, listOf(s, stlReceivableAging, aging, c.STL.ReceivableAging))
		mux.Handle("GET "+stlPayableAging, listOf(s, stlPayableAging, aging, c.STL.PayableAging))
		mux.Handle("GET "+stlMarginSummary, listOf(s, stlMarginSummary, func(p map[string]string, _ int) stlapi.MarginSummaryQuery {
			return stlapi.MarginSummaryQuery{From: p["from"], Until: p["until"], CustomerID: p["customer_id"]}
		}, c.STL.MarginSummary))
	}

	if c.AI != nil {
		mux.Handle("GET "+aiDelegations, listOf(s, aiDelegations, func(p map[string]string, limit int) policy.DelegationListQuery {
			return policy.DelegationListQuery{TaskID: p["task_id"], AgentID: p["agent_id"], InitiatorID: p["initiator_id"], State: p["state"],
				After: p["after"], Limit: limit}
		}, c.AI.ListDelegations))
		mux.Handle("GET "+aiGrants, listOf(s, aiGrants, func(p map[string]string, limit int) approvalgrant.GrantListQuery {
			return approvalgrant.GrantListQuery{DelegationID: p["delegation_id"], TaskID: p["task_id"], State: p["state"], After: p["after"],
				Limit: limit}
		}, c.AI.ListApprovalGrants))
		mux.Handle("GET "+aiProposals, listOf(s, aiProposals, func(p map[string]string, limit int) proposal.ListQuery {
			return proposal.ListQuery{TaskID: p["task_id"], DelegationID: p["delegation_id"], Status: p["status"], Command: p["command"],
				After: p["after"], Limit: limit}
		}, c.AI.ListProposals))
		mux.Handle("GET "+aiAgents, one(s, aiAgents, c.AI.Agents))
		mux.Handle("GET "+aiBudgets, s.authenticated(s.taskBudgets))
		mux.Handle("GET "+aiCapabilities, one(s, aiCapabilities, c.AI.Capabilities))
		mux.Handle("GET "+aiServed, listOf(s, aiServed, func(p map[string]string, limit int) executionevidence.ServedQuery {
			return executionevidence.ServedQuery{Newest: p["newest"] != "", After: p["after"], Limit: limit}
		}, c.AI.ServedBundles))
	}

	if c.Accounts != nil {
		mux.Handle("GET "+authAccounts, listOf(s, authAccounts, func(p map[string]string, limit int) accounts.Query {
			return accounts.Query{Kind: p["kind"], Active: p["active"], Role: p["role"], Search: p["q"], After: p["after"], Limit: limit}
		}, c.Accounts.Accounts))
		mux.Handle("GET "+authAccounts+"/{id}", s.authenticated(read(s, c.Accounts.Account, okView[accounts.Account])))
		mux.Handle("GET "+authRoles, one(s, authRoles, c.Accounts.Roles))
	}

	if c.DeadLetters != nil {
		mux.Handle("GET "+msgDeadLetters, listOf(s, msgDeadLetters, func(p map[string]string, limit int) messaging.LetterQuery {
			return messaging.LetterQuery{Source: p["source"], Type: p["type"], Replayed: p["replayed"] != "", After: p["after"], Limit: limit}
		}, c.DeadLetters.List))
	}
}

var workbenchReads = []readRoute{
	{evdSources, "evd.source.list", "evd",
		"A page of the sources the caller may read (a file extract only with its file), most recently registered first: the first 200 characters of the text (excerpt), its SHA-256, for an email the channel and who it claims to come from, for a file extract the file, who registered it first (for what a message brought, who the message belongs to) and how often it was registered; file_id keeps the extracts of one file, from (included) and until (excluded) bound the registration, q keeps those whose ID, author claim or external message ID contains the text (?kind=, ?provider=, ?file_id=, ?q=, ?from=, ?until=, ?after=, ?limit=)", nil, false},
	{evdFiles, "evd.file.list", "evd",
		"A page of the business files the caller sees, most recently registered first, without their bytes: origin is registered for a file someone registered or a message brought and formal for a document the platform filed: a formal document of TRD, or one language of an invoice or packing list version FUL issued, which then says its kind, number and what it is of (quote revision, order revision, document set, version, language and shipment; absent or 0 for what it does not have) and belongs to the owner of the quote or document set; superseded says that a newer version is registered, superseded_by_file_id names it when the caller sees it; from (included) and until (excluded) bound the registration, q keeps those whose ID, name or formal number contains the text (?mime_type=, ?origin=, ?q=, ?from=, ?until=, ?after=, ?limit=)", nil, false},
	{supLogisticsOffers, "sup.logistics_offer.list", "sup",
		"A page of the logistics offers the caller sees, most recently changed first, with the facts of the latest revision: the forwarder, its service, mode, origin and destination, when it holds and the currencies of its charges; q keeps those whose ID, service code, origin or destination contains the text (?supplier_id=, ?status=, ?q=, ?after=, ?limit=)", nil, false},
	{cstMeasurements, "cst.measurement.list", "cst",
		"A page of the packing measurements the caller sees, most recently changed first, with the facts of the latest revision: its kind, when it was observed, packages, volume, gross weight and the RFQ lines whose goods it holds (it names no SKU); line_id keeps those that hold goods of the line, q those whose ID contains the text (?status=, ?kind=, ?line_id=, ?q=, ?after=, ?limit=)", nil, false},
	{cstAttestations, "cst.source_attestation.list", "cst",
		"A page of the source attestations, most recently attested first: who judged which source and what the verdict is; source_id keeps one source's (?source_id=, ?verdict=, ?after=, ?limit=)", nil, false},
	{catProfiles, "cat.declaration_profile.page", "cat",
		"A page of the company's declaration profiles, most recently changed first: the SKU specification and code table each is for, its draft and its verified revision (the one in force; 0 for none) and what the latest revision declares; status is the latest revision's, q keeps those whose ID, commodity code or declaration name contains the text (?sku_id=, ?status=, ?q=, ?after=, ?limit=)", nil, false},
	{catMappings, "cat.item_code_mapping.list", "cat",
		"A page of the company's item code mappings, most recently changed first: the party and its code, the draft and the active revision (the one in force; 0 for none), the SKU specification the latest revision maps to (sku) and the one in force (active_sku, absent for none); status is the latest revision's, sku_id keeps those either maps to, q those whose ID or external code contains the text (?party_id=, ?sku_id=, ?status=, ?q=, ?after=, ?limit=)", nil, false},
	{refScreeningLists, "ref.screening_list.list", "ref",
		"A page of the screening lists the company imported, most recently imported first, each as its current version, the latest imported: import_seq counts the versions imported, source_name says whose list it is; q keeps those whose code or source name contains the text (?q=, ?after=, ?limit=)", nil, false},
	{refProgrammeLists, "ref.country_programme_list.list", "ref",
		"A page of the country programme lists the company imported, most recently imported first, each as its current version, the latest imported, with the measures its programmes impose: import_seq counts the versions imported, source_name says whose list it is; q keeps those whose code or source name contains the text (?q=, ?after=, ?limit=)", nil, false},
	{stkModule, "stk.setting.get", "stk",
		"Whether the company has the optional stock module on, who last set that and when, and the row_version the next stk.module.configure expects (false and 0 for a company that never set it)", nil, false},
	{stkBalances, "stk.stock_balance.list", "stk",
		"A page of the stock balances the caller sees, most recently changed first: on hand, reserved and available, the unit and the currency of the cost; available keeps those with something available, q those whose SKU, location or batch ID contains the text (?sku_id=, ?location_id=, ?batch_id=, ?custody_kind=, ?available=true, ?q=, ?after=, ?limit=)", nil, false},
	{stkReservations, "stk.stock_reservation.list", "stk",
		"A page of the stock reservations the caller sees, most recently placed, taken from or released first: the balance each holds stock of, the order line it is for, its quantity and what remains of it; q keeps those whose ID contains the text (?status=, ?sku_id=, ?order_id=, ?q=, ?after=, ?limit=)", nil, false},
	{stkReservations + "/{id}", "stk.stock_reservation.get", "stk",
		"A stock reservation the caller sees: the balance it holds stock of, the order line it is for, its quantity, what remains of it and its status", []string{"id"}, false},
	{mfgModule, "mfg.setting.get", "mfg",
		"Whether the company has the optional manufacturing module on, who last set that and when, and the row_version the next mfg.module.configure expects (false and 0 for a company that never set it)", nil, false},
	{mfgPlans, "mfg.collaboration_plan.list", "mfg",
		"A page of the collaboration plans the caller sees, most recently opened first (a plan stores no time of a later change): the factory, how many operations and material responsibilities it holds and the orders the subcontracts under it serve, of those the caller sees; order_id keeps the plans under which such a subcontract serves the order, q those whose ID or note contains the text (?status=, ?order_id=, ?factory_id=, ?q=, ?after=, ?limit=)", nil, false},
	{stlOrderAccounts, "stl.order_account.list", "stl",
		"A page of the order accounts the caller sees, as GET /stl/order_accounts/{id} decides it, most recently opened, moved to another order revision or reviewed first (what is applied to an account does not change its place): the customer, the order revision the account holds with its payment stages, what stands applied and is open on each and their sums (a payment plan review may leave more on a stage than its due: its open amount is then below zero); open keeps those with a stage that still has something open, q those whose order ID contains the text (?party_id=, ?order_id=, ?status=, ?open=true, ?q=, ?after=, ?limit=)", nil, false},
	{stlPlanReviews, "stl.payment_plan_review.page", "stl",
		"A page of the payment plan reviews of the order accounts the caller sees, most recently opened first: the order and its customer, the order revision the review is of and the one before, who is responsible, its status, how many items it has and who opened and settled it; account_version is what payment_plan_review.settle expects, and the items are in GET /stl/order_accounts/{id}/payment_plan_reviews (?status=, ?order_id=, ?after=, ?limit=)", nil, false},
	{stlReceivableAging, "stl.receivable.aging", "stl",
		"How old the open receivables the caller sees are, by currency and customer: what is open, of it not yet due, due 1 to 30 days ago, 31 to 60, 61 to 90 and more than 90, in calendar days of the company (time_zone, of its company profile: an amount due on the day of as_of is not past due), and beside it what was received from the customer and is applied to nothing (unapplied_minor) and what confirmed credit notes still give (unapplied_credit_minor), neither taken off what is open. Every amount is the exact sum of the open amounts, available amounts and rests the single reads show. as_of is a UTC timestamp, now when absent: an earlier one shows what was recorded by then, a later one ages what stands now (?as_of=, ?counterparty_id=)", nil, false},
	{stlPayableAging, "stl.payable.aging", "stl",
		"How old the open payables of purchase statements the caller sees are, by currency and supplier, as the receivables' aging says it, and beside it what was paid to the supplier and is applied to nothing (unapplied_minor); charges are not among them (?as_of=, ?counterparty_id=)", nil, false},
	{stlMarginSummary, "stl.order_result.summary", "stl",
		"What the orders TRD shows the caller earned that are settled now and were last closed in the period (from included, until excluded), added up from the confirmed figures their closing snapshots store, by analysis currency and by the month of closing in the company's calendar (time_zone), latest month first: the number of orders, net sales, credits, purchase cost (write_off_cost_minor: of it, for goods written off), direct charges, result, and the margin of the sums in percent of net sales less credits (absent when nothing was sold); customer_id keeps the orders whose order account names the customer (?from=, ?until=, ?customer_id=)", nil, false},
	{aiDelegations, "ai.delegation.list", "ai",
		"A page of the delegations the caller sees, as GET /ai/delegations/{id} decides it, most recently granted first (a revocation does not change its place): each as that read states it, and state, what it was at checked_at: active, expired (its status stays active, as recorded, and it allows nothing any more) or revoked (?task_id=, ?agent_id=, ?initiator_id=, ?state=, ?after=, ?limit=)", nil, false},
	{aiGrants, "ai.approval_grant.page", "ai",
		"A page of the approval grants the caller sees, as GET /ai/approval_grants/{id} decides it, most recently issued first (a use or a revocation does not change its place): each as that read states it, and state, what it was at checked_at: issued, expired (its status stays issued, as recorded, and nothing can use it any more), used or revoked (?delegation_id=, ?task_id=, ?state=, ?after=, ?limit=)", nil, false},
	{aiProposals, "ai.proposal.list", "ai",
		"A page of the requests AI agents proposed that the caller sees, as GET /ai/proposals/{id} decides it, most recently proposed first (a request proposed again keeps its place): each as that read states it without the arguments, which a person reads there before approving (?task_id=, ?delegation_id=, ?status=, ?command=, ?after=, ?limit=)", nil, false},
	{aiAgents, "ai.agent.list", "ai",
		"The active AI accounts of the company in the order of their IDs: those a delegation can name as agent_id. What each may do is in GET /auth/accounts", nil, false},
	{aiBudgets, "ai.task_budget.list", "ai",
		"What each of up to 50 tasks has used of its budget, for the tasks the caller sees in TSK, in the order of their IDs: the limits and whether the task or the runner set them, the model calls, tool calls, retries, calls of unknown outcome and calls a person corrected (ai.model_call.correct) so far, and the cost as settled (known, or stated by a correction), assumed (the reservations of the calls of unknown outcome that nobody corrected), open (the reservations of calls not settled) and their total, which counts against max_cost (absent when the budget caps no cost); a task the caller does not see, or that made no call yet, is absent (?task_id=, repeated)", nil, false},
	{aiCapabilities, "ai.capability.list", "ai",
		"What an AI agent can be let do in the company, one plain sentence each: command is what ai.delegation.grant takes among its capabilities and ai.approval_grant.issue as its command; side_effect is the least autonomy a delegation of it needs (read changes nothing, draft and submit write); needs_approval_grant says that a person approves every single request of it besides; permission is what the person who delegates it must hold. Without plugin_id it is for the tasks of a bundle that names no plugin; with it for those of a bundle of that industry plugin, listed only while the company has the plugin active (or draining): a command both offer is there twice", nil, false},
	{aiServed, "ai.execution_bundle.list", "ai",
		"A page of the bundles the agent runners served the company with, the one first served last on top: bundle_id and sha256 are what task.create takes as the execution_bundle of an AI task of this agent_id, model is the model the bundle names and plugins are its industry plugins (absent for the platform's own task profile). A runner says which bundles it serves when it starts and every minute it runs: first_served_at and last_served_at are when it did so first and last, so one last served minutes ago is of a runner that stopped or that serves another bundle now. newest marks, of an agent's bundles of one bundle_id, the one served last, the one a new task names, and ?newest=true keeps only these. The bundle's whole content is in GET /ai/execution_bundles/{id}/{sha256} (?newest=true, ?after=, ?limit=)", nil, false},
	{authAccounts, "auth.account.list", "auth",
		"A page of the company's accounts, people, AI agents and system actors, most recently changed first, for a person who holds auth.read: what its colleagues call it, whether it is active (an inactive account allows nothing, whatever roles and permissions it still states), its data scope and team, the roles it holds now and since when, and its permissions, which its commands are checked against; a template a release of the product changed reaches an account when its roles are assigned again. role keeps the accounts that hold the role of this code now, q those whose ID or name contains the text. Who lacks auth.read reads its own permissions (GET /auth/permissions) (?kind=, ?active=, ?role=, ?q=, ?after=, ?limit=)", nil, false},
	{authAccounts + "/{id}", "auth.account.get", "auth",
		"One account of the company by the ID of its actor, as GET /auth/accounts lists it, with its roles and permissions, for a person who holds auth.read", []string{"id"}, false},
	{authRoles, "auth.role.list", "auth",
		"The roles an account of the company can hold, for a person who holds auth.read: the product's role templates with their duties and permissions, the company's own roles with the templates each merges and the permissions these give together, and the pairs of templates no role and no account may hold together, with the rule", nil, false},
	{msgDeadLetters, "msg.dead_letter.list", "msg",
		"A page of the dead letters of the company, the latest given up first, for a person who may replay them: without replayed those that wait for a replay, with it those already replayed. source and event_id are what the replay takes and subject is the object the event is about; failure_code is why the relay gave up at dead_at, after so many attempts of which so many failed. The event's payload and the text of an error are not shown (?source=, ?type=, ?replayed=true, ?after=, ?limit=)", nil, false},
}
