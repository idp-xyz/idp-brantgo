-- STL (the workbench's settlement pages, owner 2026-12-15): the order and the filters of settlement_statement.list,
-- receivable.list, payable.list, fund_record.list, credit_note.list and charge.list. Each returns the documents of
-- one company the caller sees, a page at a time, most recently changed first; the page boundary is the pair
-- (updated_at, ID). No column changes: every one of these rows already stores updated_at, which its commands set
-- when they change the row. Indexes only.
--
-- Found through earlier indexes: a statement's counterparty (settlement_statement_party, 000004), a sales
-- statement's order (settlement_statement_order) and a purchase statement's orders through its lines
-- (settlement_line_order), a credit note's statement and order (credit_note_statement, credit_note_order, 000005),
-- the orders a charge benefits (charge_beneficiary_order, 000006), and every formal number (000012). The
-- installments of a page's statements are read by their primary key.

CREATE INDEX settlement_statement_listing
    ON brant_stl.settlement_statement (tenant_id, company_id, updated_at DESC, statement_id DESC);

-- The purchase statements with a line of one purchase commitment.
CREATE INDEX settlement_line_commitment
    ON brant_stl.settlement_line (tenant_id, company_id, commitment_id) WHERE commitment_id IS NOT NULL;

-- The receivables and payables with an installment due in a period.
CREATE INDEX settlement_installment_due
    ON brant_stl.settlement_installment (tenant_id, company_id, due_at);

CREATE INDEX fund_record_listing
    ON brant_stl.fund_record (tenant_id, company_id, updated_at DESC, fund_record_id DESC);

CREATE INDEX fund_record_of_counterparty
    ON brant_stl.fund_record (tenant_id, company_id, counterparty_id) WHERE counterparty_id IS NOT NULL;

CREATE INDEX credit_note_listing
    ON brant_stl.credit_note (tenant_id, company_id, updated_at DESC, credit_note_id DESC);

CREATE INDEX charge_listing
    ON brant_stl.charge (tenant_id, company_id, updated_at DESC, charge_id DESC);

CREATE INDEX charge_of_source_party
    ON brant_stl.charge (tenant_id, company_id, source_party_id) WHERE source_party_id IS NOT NULL;
