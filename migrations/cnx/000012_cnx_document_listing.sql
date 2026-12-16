-- CNX (the workbench's page 报关, owner 2026-12-15): the order and the filters of declaration_case.list,
-- document_bundle.list and certificate.list, which until now returned every object of the company at once. Each
-- returns the company's objects a page at a time, most recently changed first; the page boundary is the pair
-- (updated_at, ID). No column changes: each of these rows already stores updated_at, which its commands set with
-- every version, confirmation, submission and receipt of a case, every check and reconciliation of a bundle, every
-- revision of a certificate. Indexes only.
--
-- Found through earlier indexes: a case's shipment (declaration_case_shipment, 000004), export lot (its unique key
-- with the attempt) and formal number (declaration_case_number, 000011); a bundle's export lot (its unique key); a
-- certificate's kind and issuer's number (its unique key) and the object its revisions name
-- (certificate_revision_object, 000005).

CREATE INDEX declaration_case_listing
    ON brant_cnx.declaration_case (tenant_id, company_id, updated_at DESC, declaration_id DESC);

CREATE INDEX declaration_case_order
    ON brant_cnx.declaration_case (tenant_id, company_id, order_id);

CREATE INDEX document_bundle_listing
    ON brant_cnx.document_bundle (tenant_id, company_id, updated_at DESC, bundle_id DESC);

CREATE INDEX document_bundle_order
    ON brant_cnx.document_bundle (tenant_id, company_id, order_id);

CREATE INDEX certificate_result_listing
    ON brant_cnx.certificate_result (tenant_id, company_id, updated_at DESC, certificate_id DESC);
