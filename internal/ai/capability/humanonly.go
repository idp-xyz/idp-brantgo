package capability

import "slices"

// humanOnly is the tactical model's humanOnlyCommands (docs/05_TACTICAL_DDD/02_IDP_Brant_Tactical_DDD_
// Candidate_V0.1.json, sorted), the single source of the commands only a human may issue
// (UL-INV-17, X-INV-002). TestHumanOnlyListIsTheTacticalModels keeps it in step with the archive.
var humanOnly = []string{
	"acceptance.invalidate", "acceptance.mark_disputed", "ai.approval_grant.issue", "ai.approval_grant.revoke",
	"ai.delegation.grant", "ai.delegation.revoke", "ai.model_call.correct", "ai.proposal.decline", "allocation_review.settle", "application.apply",
	"application.unapply", "bank_statement.discard", "bank_statement.import", "bank_statement.match_line",
	"bank_statement.reopen_line", "bank_statement.set_aside_line", "certificate.register", "channel_message.resend", "charge.confirm", "claim.close",
	"commercial_release.grant_exception", "config.discard_draft", "config.publish", "config.retire",
	"consolidation.cancel", "consolidation.record_loaded", "consolidation.settle_review",
	"contact.confirm", "cost_bom.substitution.decide", "cost_bom.verify", "cost_bom.withdraw",
	"cost_snapshot.freeze", "costing.attest_source", "costing_context.verify",
	"costing_context.withdraw", "counterpart.close", "counterpart.register",
	"credit.confirm", "credit_exception.decide", "credit_insurance.end_buyer_limit",
	"credit_insurance.end_policy", "credit_insurance.record_buyer_limit", "credit_insurance.record_policy", "credit_limit.publish",
	"declaration_case.confirm", "declaration_case.record_receipt", "declaration_case.record_submission",
	"declaration_profile.discard_draft", "declaration_profile.verify", "disposition.decide",
	"document_release.record", "export_license.register", "export_license.release",
	"external_reconciliation.resolve", "fund.record", "fund.resolve_difference", "fund.reverse",
	"fund.verify_payer", "fx_forward.assign_orders", "fx_forward.close_out", "fx_forward.record",
	"gl_export.discard", "gl_export.prepare", "gl_export.record_posted", "gl_export.release",
	"insurance_declaration.correct", "insurance_declaration.dismiss", "insurance_declaration.record",
	"internal_agreement.decline", "internal_agreement.end", "internal_agreement.propose", "internal_agreement.sign",
	"internal_order.accept", "internal_order.bind_commitments", "internal_order.bind_order", "internal_order.cancel",
	"internal_order.decline", "internal_order.place", "internal_settlement.accept_difference", "internal_settlement.state",
	"item.confirm", "item.retire", "item_code_mapping.publish", "letter_of_credit.accept", "letter_of_credit.close",
	"letter_of_credit.record", "letter_of_credit.record_amendment", "letter_of_credit.reject_amendment",
	"letter_of_credit.request_amendment", "letter_of_credit.review", "logistics_offer.verify", "logistics_offer.withdraw",
	"mail.cancel", "mail.dismiss", "mail.file", "mail.prepare", "mail.reconcile", "mail.send", "material.handover",
	"measurement.record_verified", "measurement.supersede", "measurement.withdraw", "mfg.module.configure",
	"object_control.release", "object_control.stop", "opening_balance.record", "order.activate",
	"order.amendment.apply", "order.amendment.decide", "order.amendment.submit", "order.amendment.withdraw",
	"order.approval.revoke", "order.cancel", "order.close", "order.close_remainder", "order.close_unfulfilled",
	"order.document.record_signed", "order.opening.decide", "order.opening.record", "order.prepare_partial", "order.review.decide", "order_result.close",
	"order_result.reopen", "party.confirm", "party.deactivate", "party_screening.block",
	"party_screening.decide", "payable_adjustment.confirm", "payable_adjustment.request",
	"payment_plan_review.settle", "plugin.disable", "plugin.enable", "plugin.enter_readonly",
	"presentation.cancel", "presentation.prepare", "presentation.present", "presentation.record_response",
	"presentation.record_undertaking", "presentation.resolve_discrepancy",
	"purchase.commitment.cancel", "purchase.commitment.change.apply",
	"purchase.commitment.change.decide", "purchase.commitment.decide", "purchase.commitment.dispose",
	"purchase.commitment.disposition.decide", "purchase.commitment.issue", "purchase.commitment.revoke",
	"purchase.draft.prepare", "purchase.draft.void", "purchase_invoice.verify", "purchase_terms.publish",
	"purchase_terms.retire", "quality_release.grant", "quality_release.revoke", "quote.activate",
	"quote.approval.revoke", "quote.cancel", "quote.freeze", "quote.replace", "quote.response.verify",
	"quote.review.decide", "quote.submit_review", "quote.withdraw", "remedy.decide", "rfq.cancel", "rfq.close",
	"rfq.confirm_scope", "sample.approve", "sample.revoke", "service_role.verify", "settlement.confirm", "settlement.reverse",
	"shipment.confirm", "shipment_document.issue", "shipment_document.record_signed", "shipment_review.settle",
	"sku.confirm", "sku.deactivate", "stk.module.configure", "stock.adjust", "stock.issue", "stock.receive",
	"subcontract_order.issue", "supplier_delivery.verify", "supplier_offer.verify", "supplier_offer.withdraw",
	"supplier_rfq.close", "supplier_rfq.record_issued", "task.cancel", "task.fail", "task.handoff",
	"task.raise_budget", "task.release", "task.take_control", "tax_refund_case.rebind_policy", "tax_refund_case.record_opening",
	"tax_refund_case.record_result", "trade_compliance.decide", "trading_profile.publish",
}

// IsHumanOnly reports whether command is one of the tactical model's humanOnlyCommands.
func IsHumanOnly(command string) bool {
	_, found := slices.BinarySearch(humanOnly, command)
	return found
}

// HumanOnlyCommands returns the tactical model's humanOnlyCommands in order.
func HumanOnlyCommands() []string { return slices.Clone(humanOnly) }
