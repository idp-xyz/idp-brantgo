-- TRD (S8, gaps of the read models): the customer and the RFQ a quote revision cites are plain columns with ordinary
-- indexes. quote.list by customer or RFQ and quote.rfq_coverage read them. Until now they compared members of the stored
-- document, and the indexes on those expressions (quote_revision_customer and quote_revision_rfq, 000014) never served
-- the application role: under row level security only a leakproof comparison becomes an index condition, and the JSON
-- operator is not one, so each of the three reads went through every quote of the company.
--
-- The database makes both columns from data, for the rows there are as for those to come; no command writes them.

DROP INDEX brant_trd.quote_revision_customer;
DROP INDEX brant_trd.quote_revision_rfq;

ALTER TABLE brant_trd.quote_revision
    ADD COLUMN customer_party_id text GENERATED ALWAYS AS (data::jsonb #>> '{customer_ref,party_id}') STORED,
    ADD COLUMN rfq_id            text GENERATED ALWAYS AS (data::jsonb #>> '{rfq_ref,rfq_id}') STORED;

CREATE INDEX quote_revision_of_customer
    ON brant_trd.quote_revision (tenant_id, company_id, customer_party_id);

CREATE INDEX quote_revision_of_rfq
    ON brant_trd.quote_revision (tenant_id, company_id, rfq_id);

-- As 000011, but for the comparison of the old and the new row: a BEFORE trigger sees the new row before its generated
-- columns are computed, so the two are left out. They follow data, which is compared.
CREATE OR REPLACE FUNCTION brant_trd.guard_quote_revision() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    free    constant text[] := ARRAY['status', 'customer_party_id', 'rfq_id'];
    same    boolean;
    slotted boolean;
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_trd.quote_revision: revisions are never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'working' THEN
            RAISE EXCEPTION 'brant_trd.quote_revision: a revision is created working' USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF (NEW.tenant_id, NEW.company_id, NEW.quote_id, NEW.revision, NEW.base_revision)
            IS DISTINCT FROM (OLD.tenant_id, OLD.company_id, OLD.quote_id, OLD.revision, OLD.base_revision) THEN
        RAISE EXCEPTION 'brant_trd.quote_revision: identity is fixed' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.status = 'working' AND NEW.status IN ('working', 'frozen', 'discarded') THEN
        RETURN NEW;
    END IF;
    same := (to_jsonb(OLD) - free) = (to_jsonb(NEW) - free);
    slotted := EXISTS (SELECT 1 FROM brant_trd.quote_conversion_slot s WHERE s.tenant_id = NEW.tenant_id AND s.company_id = NEW.company_id
        AND s.quote_id = NEW.quote_id)
        OR EXISTS (SELECT 1 FROM brant_trd.quote_order_consumption c WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id
            AND c.quote_id = NEW.quote_id);
    IF same AND (OLD.status, NEW.status) IN (('frozen', 'pending_approval'), ('pending_approval', 'frozen')) THEN
        RETURN NEW;
    END IF;
    IF same AND OLD.status = 'pending_approval' AND NEW.status = 'active' AND EXISTS (SELECT 1 FROM brant_trd.quote_commit_evidence e
            WHERE e.tenant_id = NEW.tenant_id AND e.company_id = NEW.company_id AND e.quote_id = NEW.quote_id AND e.revision = NEW.revision
            AND e.business_hash = NEW.business_hash) THEN
        RETURN NEW;
    END IF;
    IF same AND OLD.status = 'active' AND NEW.status = 'superseded' AND NOT slotted AND EXISTS (SELECT 1
            FROM brant_trd.quote_commit_evidence e WHERE e.tenant_id = NEW.tenant_id AND e.company_id = NEW.company_id
            AND e.quote_id = NEW.quote_id AND e.replaced_revision = NEW.revision) THEN
        RETURN NEW;
    END IF;
    IF same AND ((OLD.status IN ('frozen', 'pending_approval') AND NEW.status = 'withdrawn')
                 OR (OLD.status = 'active' AND NEW.status = 'cancelled' AND NOT slotted))
            AND EXISTS (SELECT 1 FROM brant_trd.quote_revision_closure c WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id
                AND c.quote_id = NEW.quote_id AND c.revision = NEW.revision AND c.status = NEW.status) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_trd.quote_revision: revision % is %; its content and business hash do not change and it does not become %',
        OLD.revision, OLD.status, NEW.status USING ERRCODE = 'integrity_constraint_violation';
END $$;
