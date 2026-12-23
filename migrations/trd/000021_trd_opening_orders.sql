-- TRD: an open order of the system a company comes from becomes an order of this one (F11, baseline 11.2; WBS S8-03, S8-04).
--
-- An opening order is recorded by one person (order.opening.record) and decided by another (order.opening.decide). It has
-- no quote, no formal document and no acceptance here, so none is stored for it: slot 'opening' tells it from an order
-- that converts a quote, and the CHECKs hold each kind to its own columns, all of them and no others.
--
--   - quote_root.kind. Every order command locks a root first, and the root carries the owner, the team and the object
--     control an order is seen and fenced by. An opening order gets a root of kind opening_order, never a quote: it has no
--     revision, and its ID, opening/<order_id>, holds a '/', which no identifier does, so no quote command or read names it.
--   - sales_order.opening_*. What the old system knows the order by. One old order stands once: its customer and number
--     (whatever its case) name at most one order that was not cancelled, whichever cutoff it is brought in at.
--   - sales_order_commit_evidence. What made an opening order active: order.opening.decide, on an approved review.
--
-- The guards of an order that converts a quote are what they were, statement for statement.

ALTER TABLE brant_trd.quote_root
    ADD COLUMN kind text NOT NULL DEFAULT 'quote' CHECK (kind IN ('quote', 'opening_order')),
    DROP CONSTRAINT quote_root_last_revision_check,
    DROP CONSTRAINT quote_root_quote_id_check,
    ADD CONSTRAINT quote_root_kind_content CHECK (CASE kind
        WHEN 'quote' THEN last_revision > 0 AND quote_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'
        ELSE last_revision = 0 AND quote_id ~ '^opening/[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$' END);
ALTER TABLE brant_trd.quote_revision ADD CONSTRAINT quote_revision_of_quote CHECK (position('/' IN quote_id) = 0);

ALTER TABLE brant_trd.sales_order
    ALTER COLUMN revision DROP NOT NULL,
    ALTER COLUMN business_hash DROP NOT NULL,
    ALTER COLUMN number DROP NOT NULL,
    ALTER COLUMN document_sha256 DROP NOT NULL,
    ALTER COLUMN acceptance_id DROP NOT NULL,
    ALTER COLUMN acceptance_version DROP NOT NULL,
    ALTER COLUMN arrival_at DROP NOT NULL,
    ALTER COLUMN arrival_basis DROP NOT NULL,
    ALTER COLUMN expires_at DROP NOT NULL,
    ADD COLUMN opening_number text CHECK (char_length(opening_number) BETWEEN 1 AND 100 AND opening_number = btrim(opening_number)),
    ADD COLUMN opening_customer_id text CHECK (opening_customer_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    ADD COLUMN opening_contract_date date,
    ADD COLUMN opening_cutoff_at timestamptz,
    DROP CONSTRAINT sales_order_slot_check,
    ADD CONSTRAINT sales_order_slot_check CHECK (slot IN ('full_v1', 'multi_order', 'opening')),
    ADD CONSTRAINT sales_order_source CHECK (CASE slot
        WHEN 'opening' THEN num_nonnulls(revision, business_hash, number, document_sha256, acceptance_id, acceptance_version, arrival_at,
                arrival_basis, expires_at) = 0
            AND num_nulls(opening_number, opening_customer_id, opening_contract_date, opening_cutoff_at) = 0
            AND quote_id = 'opening/' || order_id AND prepared_by_kind = 'human'
        ELSE num_nulls(revision, business_hash, number, document_sha256, acceptance_id, acceptance_version, arrival_at, arrival_basis,
                expires_at) = 0
            AND num_nonnulls(opening_number, opening_customer_id, opening_contract_date, opening_cutoff_at) = 0 END);
CREATE UNIQUE INDEX sales_order_opening_once ON brant_trd.sales_order (tenant_id, company_id, opening_customer_id, upper(opening_number))
    WHERE slot = 'opening' AND status NOT IN ('cancelled', 'closed_unfulfilled');
CREATE INDEX sales_order_opening ON brant_trd.sales_order (tenant_id, company_id, opening_customer_id) WHERE slot = 'opening';

ALTER TABLE brant_trd.sales_order_commit_evidence
    ALTER COLUMN quote_id DROP NOT NULL,
    ALTER COLUMN revision DROP NOT NULL,
    ALTER COLUMN business_hash DROP NOT NULL,
    ALTER COLUMN approval_id DROP NOT NULL,
    ALTER COLUMN acceptance_id DROP NOT NULL,
    ALTER COLUMN acceptance_version DROP NOT NULL,
    ALTER COLUMN arrival_at DROP NOT NULL,
    ALTER COLUMN expires_at DROP NOT NULL,
    ALTER COLUMN cost_snapshot_id DROP NOT NULL,
    DROP CONSTRAINT sales_order_commit_evidence_command_check,
    ADD CONSTRAINT sales_order_commit_evidence_command_check CHECK (CASE command
        WHEN 'order.activate' THEN num_nulls(quote_id, revision, business_hash, approval_id, acceptance_id, acceptance_version, arrival_at,
            expires_at, cost_snapshot_id) = 0
        WHEN 'order.opening.decide' THEN num_nonnulls(quote_id, revision, business_hash, approval_id, acceptance_id, acceptance_version,
            arrival_at, expires_at, cost_snapshot_id) = 0
        ELSE false END);

-- The order guard as trd/000017 left it, with the opening branch of INSERT.
CREATE OR REPLACE FUNCTION brant_trd.guard_sales_order() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    mutable constant text[] := ARRAY['status', 'row_version', 'activated_review_id', 'updated_at', 'order_revision', 'order_hash'];
    v_same  boolean;
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_trd.sales_order: orders are never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_OP = 'INSERT' THEN
        -- An opening order has no quote and no acceptance (the table's CHECK): it stands on a root of its own kind.
        IF NEW.slot = 'opening' THEN
            IF NEW.status <> 'draft' OR NEW.row_version <> 1 OR NEW.order_revision <> 1 OR NEW.order_hash <> NEW.snapshot_hash
                    OR NEW.order_number IS NOT NULL
                    OR NOT EXISTS (SELECT 1 FROM brant_trd.quote_root q WHERE q.tenant_id = NEW.tenant_id AND q.company_id = NEW.company_id
                        AND q.quote_id = NEW.quote_id AND q.kind = 'opening_order' AND q.document_profile = NEW.document_profile) THEN
                RAISE EXCEPTION 'brant_trd.sales_order: an opening order is recorded a draft on a root of its own'
                    USING ERRCODE = 'integrity_constraint_violation';
            END IF;
            RETURN NEW;
        END IF;
        IF NEW.status <> 'draft' OR NEW.row_version <> 1 OR NEW.order_revision <> 1 OR NEW.order_hash <> NEW.snapshot_hash
                OR NEW.order_number IS NOT NULL
                OR NOT EXISTS (SELECT 1 FROM brant_trd.quote_document d WHERE d.tenant_id = NEW.tenant_id AND d.company_id = NEW.company_id
                    AND d.quote_id = NEW.quote_id AND d.revision = NEW.revision AND d.business_hash = NEW.business_hash
                    AND d.number = NEW.number AND d.content_sha256 = NEW.document_sha256)
                OR NOT EXISTS (SELECT 1 FROM brant_trd.acceptance a WHERE a.tenant_id = NEW.tenant_id AND a.company_id = NEW.company_id
                    AND a.acceptance_id = NEW.acceptance_id AND a.quote_id = NEW.quote_id AND a.revision = NEW.revision
                    AND a.business_hash = NEW.business_hash AND a.effectivity = 'valid' AND a.effectivity_version = NEW.acceptance_version
                    AND a.arrival_at = NEW.arrival_at AND a.arrival_basis = NEW.arrival_basis AND a.expires_at = NEW.expires_at) THEN
            RAISE EXCEPTION 'brant_trd.sales_order: an order is prepared a draft, binding the formal document and a valid acceptance of the revision'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        IF NEW.slot = 'full_v1' THEN
            IF NOT EXISTS (SELECT 1 FROM brant_trd.quote_conversion_slot s WHERE s.tenant_id = NEW.tenant_id
                    AND s.company_id = NEW.company_id AND s.quote_id = NEW.quote_id AND s.slot = NEW.slot AND s.order_id = NEW.order_id
                    AND s.revision = NEW.revision AND s.business_hash = NEW.business_hash)
                    OR EXISTS (SELECT 1 FROM brant_trd.quote_order_consumption c WHERE c.tenant_id = NEW.tenant_id
                        AND c.company_id = NEW.company_id AND c.quote_id = NEW.quote_id) THEN
                RAISE EXCEPTION 'brant_trd.sales_order: a full_v1 order is prepared for its conversion slot, and not after a partial order'
                    USING ERRCODE = 'integrity_constraint_violation';
            END IF;
        ELSIF NEW.slot = 'multi_order' THEN
            IF EXISTS (SELECT 1 FROM brant_trd.quote_conversion_slot s WHERE s.tenant_id = NEW.tenant_id
                    AND s.company_id = NEW.company_id AND s.quote_id = NEW.quote_id)
                    OR NOT EXISTS (SELECT 1 FROM brant_trd.quote_order_consumption c WHERE c.tenant_id = NEW.tenant_id
                        AND c.company_id = NEW.company_id AND c.order_id = NEW.order_id AND c.quote_id = NEW.quote_id
                        AND c.business_revision = NEW.revision)
                    OR EXISTS (SELECT 1 FROM brant_trd.quote_order_consumption c WHERE c.tenant_id = NEW.tenant_id
                        AND c.company_id = NEW.company_id AND c.order_id = NEW.order_id
                        AND (c.quote_id <> NEW.quote_id OR c.business_revision <> NEW.revision)) THEN
                RAISE EXCEPTION 'brant_trd.sales_order: a multi_order order binds its consumption rows and no full_v1 slot'
                    USING ERRCODE = 'integrity_constraint_violation';
            END IF;
        ELSE
            RAISE EXCEPTION 'brant_trd.sales_order: slot % is not a conversion', NEW.slot
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    -- S7-12: the order's own number is set once, by a statement that changes nothing else and
    -- moves no version (order.document.generate moves none); no other statement changes it, since
    -- it is not among the mutable columns below.
    IF NEW.order_number IS DISTINCT FROM OLD.order_number THEN
        IF OLD.order_number IS NOT NULL OR OLD.status NOT IN ('draft', 'active')
                OR (to_jsonb(OLD) - 'order_number') IS DISTINCT FROM (to_jsonb(NEW) - 'order_number') THEN
            RAISE EXCEPTION 'brant_trd.sales_order: order % takes its number once, while it is a draft or active, in a statement of its own',
                OLD.order_id USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF (to_jsonb(OLD) - mutable) IS DISTINCT FROM (to_jsonb(NEW) - mutable) OR NEW.row_version <> OLD.row_version + 1 THEN
        RAISE EXCEPTION 'brant_trd.sales_order: order % keeps its identity, binding and snapshot; its row version moves by one',
            OLD.order_id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    v_same := NEW.order_revision = OLD.order_revision AND NEW.order_hash = OLD.order_hash;
    IF v_same AND OLD.status = 'draft' AND NEW.status = 'draft' AND NEW.activated_review_id IS NULL THEN
        RETURN NEW;
    END IF;
    IF v_same AND OLD.status = 'draft' AND NEW.status = 'active' AND NEW.order_number IS NOT NULL
            AND EXISTS (SELECT 1 FROM brant_trd.sales_order_commit_evidence e
            JOIN brant_trd.sales_order_review r ON r.tenant_id = e.tenant_id AND r.company_id = e.company_id AND r.order_id = e.order_id
                AND r.review_id = e.review_id
            WHERE e.tenant_id = NEW.tenant_id AND e.company_id = NEW.company_id AND e.order_id = NEW.order_id
                AND e.order_revision = NEW.order_revision AND e.order_hash = NEW.order_hash AND e.review_id = NEW.activated_review_id
                AND e.row_version = NEW.row_version AND r.status = 'approved') THEN
        RETURN NEW;
    END IF;
    IF v_same AND OLD.status = 'draft' AND NEW.status IN ('cancelled', 'closed_unfulfilled') AND NEW.activated_review_id IS NULL
            AND EXISTS (SELECT 1 FROM brant_trd.sales_order_closure c WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id
                AND c.order_id = NEW.order_id AND c.status = NEW.status AND c.row_version = NEW.row_version) THEN
        RETURN NEW;
    END IF;
    IF OLD.status = 'active' AND NEW.status = 'active' AND NEW.activated_review_id = OLD.activated_review_id
            AND (v_same OR (NEW.order_revision = OLD.order_revision + 1
                AND EXISTS (SELECT 1 FROM brant_trd.sales_order_revision r WHERE r.tenant_id = NEW.tenant_id AND r.company_id = NEW.company_id
                    AND r.order_id = NEW.order_id AND r.order_revision = NEW.order_revision AND r.order_hash = NEW.order_hash
                    AND r.previous_hash = OLD.order_hash AND r.row_version = NEW.row_version)
                AND EXISTS (SELECT 1 FROM brant_trd.sales_order_amendment_commit e WHERE e.tenant_id = NEW.tenant_id
                    AND e.company_id = NEW.company_id AND e.order_id = NEW.order_id AND e.order_revision = NEW.order_revision
                    AND e.row_version = NEW.row_version))) THEN
        RETURN NEW;
    END IF;
    IF v_same AND OLD.status = 'active' AND NEW.status IN ('cancelled', 'closed') AND NEW.activated_review_id = OLD.activated_review_id
            AND EXISTS (SELECT 1 FROM brant_trd.sales_order_end e WHERE e.tenant_id = NEW.tenant_id AND e.company_id = NEW.company_id
                AND e.order_id = NEW.order_id AND e.status = NEW.status AND e.row_version = NEW.row_version
                AND e.order_revision = NEW.order_revision AND e.order_hash = NEW.order_hash) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_trd.sales_order: order % is %; it does not become % here', OLD.order_id, OLD.status, NEW.status
        USING ERRCODE = 'integrity_constraint_violation';
END$$;

-- The commit evidence guard as trd/000005 left it, with the evidence of order.opening.decide.
CREATE OR REPLACE FUNCTION brant_trd.guard_sales_order_commit_evidence() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'brant_trd.sales_order_commit_evidence: commit evidence never changes' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NEW.command = 'order.opening.decide' THEN
        IF NOT EXISTS (SELECT 1 FROM brant_trd.sales_order o
                JOIN brant_trd.sales_order_review r ON r.tenant_id = o.tenant_id AND r.company_id = o.company_id AND r.order_id = o.order_id
                WHERE o.tenant_id = NEW.tenant_id AND o.company_id = NEW.company_id AND o.order_id = NEW.order_id AND o.slot = 'opening'
                    AND o.status = 'draft' AND o.order_revision = NEW.order_revision AND o.order_hash = NEW.order_hash
                    AND r.review_id = NEW.review_id AND r.status = 'approved' AND r.order_revision = NEW.order_revision
                    AND r.order_hash = NEW.order_hash) THEN
            RAISE EXCEPTION 'brant_trd.sales_order_commit_evidence: an opening order''s commit evidence binds the draft and an approved review of it'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM brant_trd.sales_order o
            JOIN brant_trd.sales_order_review r ON r.tenant_id = o.tenant_id AND r.company_id = o.company_id AND r.order_id = o.order_id
            JOIN brant_trd.acceptance a ON a.tenant_id = o.tenant_id AND a.company_id = o.company_id AND a.acceptance_id = o.acceptance_id
            WHERE o.tenant_id = NEW.tenant_id AND o.company_id = NEW.company_id AND o.order_id = NEW.order_id AND o.status = 'draft'
                AND o.order_revision = NEW.order_revision AND o.order_hash = NEW.order_hash AND o.quote_id = NEW.quote_id
                AND o.revision = NEW.revision AND o.business_hash = NEW.business_hash AND o.acceptance_id = NEW.acceptance_id
                AND o.arrival_at = NEW.arrival_at AND o.expires_at = NEW.expires_at
                AND r.review_id = NEW.review_id AND r.status = 'approved' AND r.order_revision = NEW.order_revision
                AND r.order_hash = NEW.order_hash AND a.effectivity = 'valid' AND a.effectivity_version = NEW.acceptance_version) THEN
        RAISE EXCEPTION 'brant_trd.sales_order_commit_evidence: commit evidence binds the draft order, an approved review of it and its valid acceptance'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;

-- OrderGuard v1 as trd/000016 left it. The root of an opening order is no quote: quote_id is NULL for it, like revision
-- and business_hash.
CREATE OR REPLACE FUNCTION brant_trd.guard_order_active_v1(p_order_id text, p_order_revision bigint, p_order_hash text)
RETURNS TABLE (known boolean, status text, order_revision bigint, order_hash text, quote_id text, revision bigint, business_hash text,
    review_id text, approval_revoked boolean, code text, document_profile text, tolerance_short_pct text, tolerance_over_pct text,
    tolerance_line_short_pct text, tolerance_line_over_pct text)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
DECLARE
    v_tenant  text := pg_catalog.current_setting('app.tenant_id', true);
    v_company text := pg_catalog.current_setting('app.company_id', true);
    v_order   record;
    v_revoked boolean;
BEGIN
    IF p_order_id IS NULL OR p_order_revision IS NULL OR p_order_hash IS NULL THEN
        RAISE EXCEPTION 'brant_trd.guard_order_active_v1: order_id, order_revision and order_hash are required'
            USING ERRCODE = 'null_value_not_allowed';
    END IF;
    SELECT o.status, o.order_revision, o.order_hash, CASE WHEN o.slot <> 'opening' THEN o.quote_id END AS quote_id, o.revision, o.business_hash, o.activated_review_id,
           o.document_profile, o.tolerance_short_pct, o.tolerance_over_pct, o.tolerance_line_short_pct, o.tolerance_line_over_pct
        INTO v_order
    FROM brant_trd.sales_order o
    WHERE o.tenant_id = v_tenant AND o.company_id = v_company AND o.order_id = p_order_id
    FOR SHARE;
    IF NOT FOUND THEN
        RETURN QUERY SELECT false, NULL::text, NULL::bigint, NULL::text, NULL::text, NULL::bigint, NULL::text, NULL::text, false,
            'REFERENCE_INVALID'::text, NULL::text, NULL::text, NULL::text, NULL::text, NULL::text;
        RETURN;
    END IF;
    v_revoked := EXISTS (SELECT 1 FROM brant_trd.sales_order_review r WHERE r.tenant_id = v_tenant AND r.company_id = v_company
        AND r.order_id = p_order_id AND r.review_id = v_order.activated_review_id AND r.status = 'revoked');
    RETURN QUERY SELECT true, v_order.status, v_order.order_revision, v_order.order_hash, v_order.quote_id, v_order.revision,
        v_order.business_hash, v_order.activated_review_id, v_revoked,
        CASE
            WHEN v_order.order_revision <> p_order_revision OR v_order.order_hash <> p_order_hash THEN 'REFERENCE_STALE'
            WHEN v_order.status <> 'active' THEN 'ORDER_NOT_ACTIVE'
            WHEN v_revoked THEN 'ORDER_APPROVAL_REVOKED'
        END::text,
        v_order.document_profile,
        v_order.tolerance_short_pct::text, v_order.tolerance_over_pct::text, v_order.tolerance_line_short_pct::text,
        v_order.tolerance_line_over_pct::text;
END
$$;
