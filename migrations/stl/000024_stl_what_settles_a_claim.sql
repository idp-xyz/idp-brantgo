-- STL (S8 round 2): a credit note and a refund name the remedy of the claim they settle, and the lists of both find those of one
-- claim. The row is there since 000010, whose key begins with the claim; this is the way from the credit note or the refund to it.
-- At most one remedy is settled by one credit note or refund: each command cites one.
CREATE UNIQUE INDEX claim_remedy_settlement_by_settlement ON brant_stl.claim_remedy_settlement (tenant_id, company_id, kind, settlement_id);
