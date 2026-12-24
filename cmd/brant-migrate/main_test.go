package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestManifestOrdersDirectories(t *testing.T) {
	root := filepath.Join(t.TempDir(), "migrations")
	manifest := filepath.Join(root, "manifest", "contexts.txt")
	write(t, manifest, "# order\nauth\n\nevd\n")
	dirs, err := readManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "auth") + "," + filepath.Join(root, "evd"); strings.Join(dirs, ",") != want {
		t.Fatalf("dirs = %v, want %s", dirs, want)
	}
	for _, bad := range []string{"auth\nauth\n", "../auth\n", "a.b\n", "# nothing\n", "two words\n"} {
		write(t, manifest, bad)
		if _, err := readManifest(manifest); err == nil {
			t.Errorf("manifest %q must be rejected", bad)
		}
	}
}

func TestMigrationFilesAreContiguousAndCarryTheirDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "evd")
	write(t, filepath.Join(dir, "000001_evd_sources.sql"), "SELECT 1;\r\n")
	items, err := loadDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "brant:000001_evd_sources" || items[0].SQL != "SELECT 1;\n" || items[0].Checksum != checksum("SELECT 1;\n") {
		t.Fatalf("items = %+v", items)
	}
	write(t, filepath.Join(dir, "000003_evd_files.sql"), "SELECT 3;")
	if _, err := loadDirectory(dir); err == nil {
		t.Fatal("a gap in the numbering must be rejected")
	}
	other := filepath.Join(t.TempDir(), "pty")
	write(t, filepath.Join(other, "000001_evd_sources.sql"), "SELECT 1;")
	if _, err := loadDirectory(other); err == nil {
		t.Fatal("a file named for another directory must be rejected")
	}
	empty := filepath.Join(t.TempDir(), "cat")
	write(t, filepath.Join(empty, "000001_cat_items.sql"), " \n")
	if _, err := loadDirectory(empty); err == nil {
		t.Fatal("an empty migration must be rejected")
	}
}

func TestRepositoryManifestLoads(t *testing.T) {
	dirs, err := readManifest(filepath.Join("..", "..", "migrations", "manifest", "contexts.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, d := range dirs {
		items, err := loadDirectory(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range items {
			ids = append(ids, m.ID)
		}
	}
	want := []string{
		"brant:000001_auth_authority_guard", "brant:000002_auth_data_scope", "brant:000003_auth_roles",
		"brant:000004_auth_platform_audit", "brant:000005_auth_display_name", "brant:000006_auth_tenant_exit",
		"brant:000001_msg_dead_letter",
		"brant:000002_msg_dead_letter_listing",
		"brant:000001_ref_screening_lists", "brant:000002_ref_country_programmes", "brant:000003_ref_programme_regions",
		"brant:000004_ref_read_lists",
		"brant:000001_ext_plugin_activations",
		"brant:000002_ext_audit_listing",
		"brant:000001_evd_sources", "brant:000002_evd_business_files", "brant:000003_evd_file_extracts",
		"brant:000004_evd_formal_files", "brant:000005_evd_shipment_files", "brant:000006_evd_mail",
		"brant:000007_evd_read_lists", "brant:000008_evd_statement_files", "brant:000009_evd_opening_order_files",
		"brant:000001_pty_parties", "brant:000002_pty_party_screening", "brant:000003_pty_profiles",
		"brant:000004_pty_profile_guards", "brant:000005_pty_party_guard", "brant:000006_pty_address_country",
		"brant:000007_pty_s5r_roles_payers", "brant:000008_pty_listing", "brant:000009_pty_contact_emails",
		"brant:000010_pty_audit_listing",
		"brant:000001_cat_skus", "brant:000002_cat_item_code_mappings", "brant:000003_cat_sku_guard",
		"brant:000004_cat_declaration_profiles", "brant:000005_cat_items_apparel_matrix",
		"brant:000006_cat_sample_approvals", "brant:000007_cat_sku_listing", "brant:000008_cat_sample_guard_approved_at",
		"brant:000009_cat_sku_style_profile", "brant:000010_cat_item_sample_listing",
		"brant:000011_cat_read_lists", "brant:000012_cat_item_retirement",
		"brant:000013_cat_color_fastness_grade",
		"brant:000001_pol_configuration", "brant:000002_pol_config_guard", "brant:000003_pol_legal_terms",
		"brant:000004_pol_order_document_template", "brant:000005_pol_s5_kinds", "brant:000006_pol_config_at",
		"brant:000007_pol_sales_price", "brant:000008_pol_config_listing", "brant:000009_pol_container_spec",
		"brant:000010_pol_number_period", "brant:000011_pol_number_listing",
		"brant:000012_pol_config_history", "brant:000013_pol_gl_posting_profile",
		"brant:000014_pol_audit_listing", "brant:000015_pol_bank_statement_layout",
		"brant:000016_pol_purchase_order_document_template",
		"brant:000001_inq_customer_rfqs", "brant:000002_inq_rfq_guard", "brant:000003_inq_rfq_line_locators",
		"brant:000004_inq_opportunity_ref", "brant:000005_inq_document_profile", "brant:000006_inq_rfq_listing",
		"brant:000007_inq_document_profile_fixed", "brant:000008_inq_rfq_number",
		"brant:000009_inq_audit_listing",
		"brant:000010_inq_rfq_of_opportunity",
		"brant:000011_inq_settled_questions",
		"brant:000001_sup_supply_conditions", "brant:000002_sup_supply_condition_guard", "brant:000003_sup_listing", "brant:000004_sup_supplier_rfq_number",
		"brant:000005_sup_read_lists", "brant:000006_sup_terms_of_an_agreement",
		"brant:000001_cst_costing_contexts", "brant:000002_cst_cost_scenarios", "brant:000003_cst_cost_snapshots",
		"brant:000004_cst_cost_boms", "brant:000005_cst_bom_substitutions", "brant:000006_cst_apparel_estimate",
		"brant:000007_cst_bom_sample_requirement", "brant:000008_cst_listing",
		"brant:000009_cst_read_lists", "brant:000010_cst_substitute_supply",
		"brant:000001_trd_quote_roots", "brant:000002_trd_quote_reviews", "brant:000003_trd_quote_formalization",
		"brant:000004_trd_customer_acceptance", "brant:000005_trd_sales_orders", "brant:000006_trd_order_amendments",
		"brant:000007_trd_order_documents", "brant:000008_trd_order_state", "brant:000009_trd_control_manual",
		"brant:000010_trd_cost_source_holds", "brant:000011_trd_quote_order_ledger",
		"brant:000012_trd_amendment_cap", "brant:000013_trd_document_profile", "brant:000014_trd_listing",
		"brant:000015_trd_plugin_snapshot", "brant:000016_trd_delivery_tolerance", "brant:000017_trd_order_numbers",
		"brant:000018_trd_read_lists", "brant:000019_trd_quote_revision_refs", "brant:000020_trd_order_documents_that_say_where_to_pay",
		"brant:000021_trd_opening_orders", "brant:000022_trd_order_documents_in_words",
		"brant:000001_pur_purchase_drafts", "brant:000002_pur_purchase_commitments", "brant:000003_pur_supplier_deliveries",
		"brant:000004_pur_commitment_changes", "brant:000005_pur_allocation_reviews", "brant:000006_pur_commitment_dispositions",
		"brant:000007_pur_supplier_delivery_guard_v2", "brant:000008_pur_change_delivery_numbers", "brant:000009_pur_listing",
		"brant:000010_pur_audit_listing", "brant:000011_pur_commitment_guard",
		"brant:000012_pur_commitment_documents",
		"brant:000001_qlt_quality", "brant:000002_qlt_rerelease_concession", "brant:000003_qlt_mfg_subject",
		"brant:000004_qlt_apparel_inspection_params", "brant:000005_qlt_inspection_number", "brant:000006_qlt_listing",
		"brant:000007_qlt_audit_listing", "brant:000008_qlt_color_fastness_requirement",
		"brant:000001_stl_customer_credit", "brant:000002_stl_funds_applications", "brant:000003_stl_payment_plan_review",
		"brant:000004_stl_settlement_statements", "brant:000005_stl_credit_notes_reversal", "brant:000006_stl_charges_order_results",
		"brant:000007_stl_opening_balances", "brant:000008_stl_credit_payers", "brant:000009_stl_settlement_results",
		"brant:000010_stl_claim_remedy_settlement", "brant:000011_stl_over_shipment_credit",
		"brant:000012_stl_settlement_numbers", "brant:000013_stl_document_listing", "brant:000014_stl_credit_result_listing",
		"brant:000015_stl_gl_export",
		"brant:000016_stl_consolidation_allocation",
		"brant:000017_stl_read_lists", "brant:000018_stl_credit_insurance", "brant:000019_stl_fx_forwards",
		"brant:000020_stl_letters_of_credit", "brant:000021_stl_credit_insurance_guard_v2",
		"brant:000022_stl_opening_document_of_a_party", "brant:000023_stl_bank_statements", "brant:000024_stl_what_settles_a_claim",
		"brant:000025_stl_supplied_material",
		"brant:000001_cnx_trade_compliance", "brant:000002_cnx_export_licences", "brant:000003_cnx_invoices_tax_refunds",
		"brant:000004_cnx_declarations_bundles", "brant:000005_cnx_certificates", "brant:000006_cnx_opening_refund_material",
		"brant:000007_cnx_refund_methods", "brant:000008_cnx_s5r_compliance_licences", "brant:000009_cnx_s5r_customs_tax",
		"brant:000010_cnx_interop_receipts", "brant:000011_cnx_declaration_number", "brant:000012_cnx_document_listing",
		"brant:000013_cnx_compliance_tax_listing",
		"brant:000014_cnx_audit_listing",
		"brant:000001_stk_inventory", "brant:000002_stk_movement_number", "brant:000003_stk_movement_listing",
		"brant:000004_stk_read_lists", "brant:000005_stk_stock_availability_v2",
		"brant:000001_mfg_core", "brant:000002_mfg_subcontract_number", "brant:000003_mfg_subcontract_listing",
		"brant:000004_mfg_read_lists", "brant:000005_mfg_handovers_of_subcontract",
		"brant:000001_ful_shipments", "brant:000002_ful_milestones_export_lots", "brant:000003_ful_commercial_release",
		"brant:000004_ful_booking_documents", "brant:000005_ful_insurance", "brant:000006_ful_shipment_reviews",
		"brant:000007_ful_documents_release_current_revision", "brant:000008_ful_release_consumption", "brant:000009_ful_s5r_documents",
		"brant:000010_ful_commitment_shipped", "brant:000011_ful_stock_route", "brant:000012_ful_document_profile",
		"brant:000013_ful_packing_assortment_and_carton", "brant:000014_ful_delivery_tolerance", "brant:000015_ful_shipment_number",
		"brant:000016_ful_shipment_listing", "brant:000017_ful_container_consolidation",
		"brant:000018_ful_audit_listing", "brant:000019_ful_release_desk", "brant:000020_ful_invoices_that_say_where_to_pay",
		"brant:000021_ful_shipment_documents_in_words",
		"brant:000001_clm_claims", "brant:000002_clm_claim_number", "brant:000003_clm_claim_listing",
		"brant:000004_clm_audit_listing",
		"brant:000001_crm_core",
		"brant:000002_crm_read_lists",
		"brant:000003_crm_follow_up_recorder",
		"brant:000001_ico_intercompany",
		"brant:000002_ico_what_waits",
		"brant:000001_tsk_tasks", "brant:000002_tsk_action_executions", "brant:000003_tsk_goal_verifications",
		"brant:000004_tsk_barrier_reconciliation", "brant:000005_tsk_source_file", "brant:000006_tsk_resume_arrival", "brant:000007_tsk_task_listing",
		"brant:000008_tsk_audit_listing", "brant:000009_tsk_clerk_tasks", "brant:000010_tsk_budget_raise", "brant:000011_tsk_request_declined",
		"brant:000001_ai_delegations", "brant:000002_ai_model_calls", "brant:000003_ai_model_call_waiting",
		"brant:000004_ai_model_call_refusal", "brant:000005_ai_proposal", "brant:000006_ai_bundle_plugins",
		"brant:000007_ai_model_call_unknown_charge",
		"brant:000008_ai_read_lists", "brant:000009_ai_budget_raise", "brant:000010_ai_proposal_decline",
		"brant:000011_ai_bundle_service", "brant:000012_ai_model_call_correction",
	}
	if got := strings.Join(ids, " "); got != strings.Join(want, " ") {
		t.Fatalf("migration order = %s", got)
	}
	framework, err := frameworkMigrations()
	if err != nil || len(framework) == 0 || !strings.HasPrefix(framework[0].ID, "framework:") || len(framework[0].Checksum) != 64 {
		t.Fatalf("framework migrations = %+v, %v", framework, err)
	}
}
