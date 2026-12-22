-- FUL: container consolidations (tactical model FUL-AGG-ContainerConsolidation, SM-FUL-CONSOLIDATION,
-- SM-FUL-CONSOLIDATION-REVIEW, FUL-INV-008, FUL-INV-009; WBS S7-05).
--
-- A consolidation holds 2 to 50 prepared shipments of one customer and one document profile that go into
-- one full container, whose POL container_spec revision it names with its capacity. A plan replaces its
-- members while it is planned; loading it records the container and, with every member, what was measured
-- of it: the totals of the member's actual packing record, within the capacity, which never change. A
-- member is kept with the row version that took it in and the one that let it go; the partial unique index
-- lets a shipment into one standing consolidation, so the second of two plans racing for it is refused.
-- Cancelling lets every member go and closes the open reviews, and is refused once a member was
-- confirmed.
--
-- A review is opened when a member became stale through its order, was cancelled, or was packed again
-- after the loading. It is settled once, or closed with the consolidation. A member of a standing
-- consolidation is confirmed only while that is loaded and none of its reviews is open. Nothing is
-- deleted. The commands lock the consolidation after the shipments of it they lock or change.

CREATE TABLE brant_ful.container_consolidation (
    tenant_id               text          NOT NULL CHECK (tenant_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    company_id              text          NOT NULL CHECK (company_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    consolidation_id        text          NOT NULL CHECK (consolidation_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    status                  text          NOT NULL CHECK (status IN ('planned', 'loaded', 'cancelled')),
    row_version             bigint        NOT NULL CHECK (row_version > 0),
    customer_id             text          NOT NULL CHECK (customer_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    document_profile        text          NOT NULL CHECK (document_profile IN ('generic', 'apparel')),
    container_type          text          NOT NULL CHECK (container_type IN ('20GP', '40GP', '40HQ')),
    -- the POL container_spec revision the members were last planned with, and its capacity
    container_spec_id       text          NOT NULL CHECK (container_spec_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    container_spec_revision bigint        NOT NULL CHECK (container_spec_revision > 0),
    container_spec_hash     text          NOT NULL CHECK (container_spec_hash ~ '^[0-9a-f]{64}$'),
    net_volume_cbm          numeric(18,6) NOT NULL CHECK (net_volume_cbm > 0),
    payload_kg              numeric(18,6) NOT NULL CHECK (payload_kg > 0),
    note                    text          CHECK (char_length(note) BETWEEN 1 AND 1000),
    -- of the request that planned it first
    request_hash            text          NOT NULL CHECK (request_hash ~ '^[0-9a-f]{64}$'),
    planned_by_kind         text          NOT NULL CHECK (planned_by_kind IN ('human', 'ai')),
    planned_by_id           text          NOT NULL,
    plan_epoch              bigint        NOT NULL CHECK (plan_epoch > 0),
    planned_at              timestamptz   NOT NULL,
    revised_by_kind         text          CHECK (revised_by_kind IN ('human', 'ai')),
    revised_by_id           text,
    revise_epoch            bigint        CHECK (revise_epoch > 0),
    revised_at              timestamptz,
    container_no            text          CHECK (container_no ~ '^[A-Z]{4}[0-9]{7}$'),
    seal_no                 text          CHECK (char_length(seal_no) BETWEEN 1 AND 64),
    loaded_at               timestamptz,
    load_evidence_ids       text[]        CHECK (cardinality(load_evidence_ids) BETWEEN 1 AND 20),
    load_recorded_by_kind   text          CHECK (load_recorded_by_kind = 'human'),
    load_recorded_by_id     text,
    load_record_epoch       bigint        CHECK (load_record_epoch > 0),
    load_recorded_at        timestamptz,
    cancelled_by_kind       text          CHECK (cancelled_by_kind = 'human'),
    cancelled_by_id         text,
    cancel_epoch            bigint        CHECK (cancel_epoch > 0),
    cancelled_at            timestamptz,
    cancel_reason           text          CHECK (char_length(cancel_reason) BETWEEN 1 AND 1000),
    PRIMARY KEY (tenant_id, company_id, consolidation_id),
    CHECK (num_nulls(revised_by_kind, revised_by_id, revise_epoch, revised_at) IN (0, 4)),
    CHECK (num_nulls(container_no, seal_no, loaded_at, load_evidence_ids, load_recorded_by_kind, load_recorded_by_id, load_record_epoch,
                     load_recorded_at) IN (0, 8)),
    CHECK (loaded_at <= load_recorded_at),
    CHECK (num_nulls(cancelled_by_kind, cancelled_by_id, cancel_epoch, cancelled_at, cancel_reason) IN (0, 5)),
    CHECK (status = CASE WHEN cancelled_at IS NOT NULL THEN 'cancelled' WHEN loaded_at IS NOT NULL THEN 'loaded' ELSE 'planned' END)
);

CREATE INDEX container_consolidation_listing
    ON brant_ful.container_consolidation (tenant_id, company_id, planned_at DESC, consolidation_id DESC);

CREATE TABLE brant_ful.container_consolidation_member (
    tenant_id        text   NOT NULL,
    company_id       text   NOT NULL,
    consolidation_id text   NOT NULL,
    shipment_id      text   NOT NULL,
    -- the row versions of the consolidation that took the shipment in and let it go
    joined_version   bigint NOT NULL CHECK (joined_version > 0),
    left_version     bigint CHECK (left_version > joined_version),
    -- what was measured when the container was loaded: the totals of actual packing record packing_seq;
    -- the pieces only when every line of the shipment is in one unit
    packing_seq      bigint        CHECK (packing_seq > 0),
    volume_cbm       numeric(18,6) CHECK (volume_cbm > 0),
    gross_weight_kg  numeric(18,6) CHECK (gross_weight_kg > 0),
    net_weight_kg    numeric(18,6) CHECK (net_weight_kg > 0),
    carton_count     bigint        CHECK (carton_count > 0),
    pieces           numeric(18,6) CHECK (pieces > 0),
    unit_id          text,
    PRIMARY KEY (tenant_id, company_id, consolidation_id, shipment_id, joined_version),
    FOREIGN KEY (tenant_id, company_id, consolidation_id)
        REFERENCES brant_ful.container_consolidation (tenant_id, company_id, consolidation_id),
    FOREIGN KEY (tenant_id, company_id, shipment_id) REFERENCES brant_ful.shipment (tenant_id, company_id, shipment_id),
    CHECK (num_nulls(packing_seq, volume_cbm, gross_weight_kg, net_weight_kg, carton_count) IN (0, 5)),
    CHECK (num_nulls(pieces, unit_id) IN (0, 2)),
    CHECK (pieces IS NULL OR packing_seq IS NOT NULL)
);

-- A shipment is in one standing consolidation at most.
CREATE UNIQUE INDEX container_consolidation_member_standing
    ON brant_ful.container_consolidation_member (tenant_id, company_id, shipment_id) WHERE left_version IS NULL;
CREATE INDEX container_consolidation_member_shipment
    ON brant_ful.container_consolidation_member (tenant_id, company_id, shipment_id);

CREATE TABLE brant_ful.container_consolidation_review (
    tenant_id        text        NOT NULL,
    company_id       text        NOT NULL,
    consolidation_id text        NOT NULL,
    review_no        integer     NOT NULL CHECK (review_no > 0),
    -- the membership the review is about
    shipment_id      text        NOT NULL,
    joined_version   bigint      NOT NULL,
    cause            text        NOT NULL CHECK (cause IN ('order_amended', 'order_cancelled', 'order_remainder_closed', 'shipment_cancelled',
                                                           'packing_recorded_again')),
    -- the order's revision after an order change, the one the shipment binds otherwise
    order_revision   bigint      NOT NULL CHECK (order_revision > 0),
    status           text        NOT NULL CHECK (status IN ('open', 'settled', 'closed')),
    opened_by_kind   text        NOT NULL CHECK (opened_by_kind IN ('human', 'ai', 'system')),
    opened_by_id     text        NOT NULL,
    open_epoch       bigint      NOT NULL CHECK (open_epoch > 0),
    opened_at        timestamptz NOT NULL,
    disposition      text        CHECK (disposition IN ('replanned', 'unaffected')),
    reason           text        CHECK (char_length(reason) BETWEEN 1 AND 1000),
    settled_by_kind  text        CHECK (settled_by_kind = 'human'),
    settled_by_id    text,
    settle_epoch     bigint      CHECK (settle_epoch > 0),
    settled_at       timestamptz,
    PRIMARY KEY (tenant_id, company_id, consolidation_id, review_no),
    FOREIGN KEY (tenant_id, company_id, consolidation_id, shipment_id, joined_version)
        REFERENCES brant_ful.container_consolidation_member (tenant_id, company_id, consolidation_id, shipment_id, joined_version),
    CHECK (num_nulls(disposition, reason, settled_by_kind, settled_by_id, settle_epoch, settled_at) IN (0, 6)),
    CHECK ((status = 'settled') = (settled_at IS NOT NULL))
);

-- A consolidation is inserted planned at row version 1. Every change moves the version by one: a plan
-- again, a loading, a review opened or settled, and — unless a member was confirmed — its cancellation,
-- after which it never changes (SM-FUL-CONSOLIDATION).
CREATE FUNCTION brant_ful.guard_container_consolidation() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_plan   text[] := ARRAY['row_version', 'customer_id', 'document_profile', 'container_type', 'container_spec_id', 'container_spec_revision',
                             'container_spec_hash', 'net_volume_cbm', 'payload_kg', 'note', 'revised_by_kind', 'revised_by_id', 'revise_epoch',
                             'revised_at'];
    v_load   text[] := ARRAY['status', 'row_version', 'container_no', 'seal_no', 'loaded_at', 'load_evidence_ids', 'load_recorded_by_kind',
                             'load_recorded_by_id', 'load_record_epoch', 'load_recorded_at'];
    v_cancel text[] := ARRAY['status', 'row_version', 'cancelled_by_kind', 'cancelled_by_id', 'cancel_epoch', 'cancelled_at', 'cancel_reason'];
    v_may    text[];
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_ful.container_consolidation: consolidations are never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'planned' OR NEW.row_version <> 1 OR NEW.revised_at IS NOT NULL THEN
            RAISE EXCEPTION 'brant_ful.container_consolidation: a consolidation is inserted planned at row version 1'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    v_may := CASE OLD.status || ' ' || NEW.status
        WHEN 'planned planned' THEN v_plan
        WHEN 'planned loaded' THEN v_load
        WHEN 'loaded loaded' THEN ARRAY['row_version']
        WHEN 'planned cancelled' THEN v_cancel
        WHEN 'loaded cancelled' THEN v_cancel
    END;
    IF v_may IS NULL OR NEW.row_version <> OLD.row_version + 1 OR (to_jsonb(NEW) - v_may) IS DISTINCT FROM (to_jsonb(OLD) - v_may) THEN
        RAISE EXCEPTION 'brant_ful.container_consolidation: consolidation % does not change so (SM-FUL-CONSOLIDATION)', OLD.consolidation_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NEW.status = 'cancelled' AND EXISTS (SELECT 1 FROM brant_ful.container_consolidation_member m
            JOIN brant_ful.shipment s ON s.tenant_id = m.tenant_id AND s.company_id = m.company_id AND s.shipment_id = m.shipment_id
            WHERE m.tenant_id = NEW.tenant_id AND m.company_id = NEW.company_id AND m.consolidation_id = NEW.consolidation_id
                AND m.left_version IS NULL AND s.status = 'confirmed') THEN
        RAISE EXCEPTION 'brant_ful.container_consolidation: a shipment of consolidation % was confirmed', OLD.consolidation_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER container_consolidation_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_ful.container_consolidation
    FOR EACH ROW EXECUTE FUNCTION brant_ful.guard_container_consolidation();

-- A member is inserted, standing and not measured, by the plan that takes it in; it is measured once, when
-- the container is loaded, and leaves once, by the plan or the cancellation that lets it go.
CREATE FUNCTION brant_ful.guard_container_consolidation_member() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_measure text[] := ARRAY['packing_seq', 'volume_cbm', 'gross_weight_kg', 'net_weight_kg', 'carton_count', 'pieces', 'unit_id'];
    v_root    record;
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_ful.container_consolidation_member: members are never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    SELECT c.status, c.row_version INTO v_root FROM brant_ful.container_consolidation c
    WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id AND c.consolidation_id = NEW.consolidation_id;
    IF TG_OP = 'INSERT' THEN
        IF v_root.status = 'planned' AND NEW.joined_version = v_root.row_version AND NEW.left_version IS NULL AND NEW.packing_seq IS NULL THEN
            RETURN NEW;
        END IF;
    ELSIF OLD.left_version IS NULL THEN
        IF v_root.status = 'loaded' AND OLD.packing_seq IS NULL AND NEW.packing_seq IS NOT NULL
                AND (to_jsonb(NEW) - v_measure) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_measure) THEN
            RETURN NEW;
        END IF;
        IF v_root.status IN ('planned', 'cancelled') AND NEW.left_version = v_root.row_version
                AND (to_jsonb(NEW) - 'left_version') IS NOT DISTINCT FROM (to_jsonb(OLD) - 'left_version') THEN
            RETURN NEW;
        END IF;
    END IF;
    RAISE EXCEPTION 'brant_ful.container_consolidation_member: shipment % joins a planned consolidation, is measured once and leaves once',
        NEW.shipment_id USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER container_consolidation_member_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_ful.container_consolidation_member
    FOR EACH ROW EXECUTE FUNCTION brant_ful.guard_container_consolidation_member();

-- A review is inserted open, about a member that stands; it ends once, settled or closed
-- (SM-FUL-CONSOLIDATION-REVIEW).
CREATE FUNCTION brant_ful.guard_container_consolidation_review() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_end text[] := ARRAY['status', 'disposition', 'reason', 'settled_by_kind', 'settled_by_id', 'settle_epoch', 'settled_at'];
BEGIN
    IF TG_OP = 'INSERT' AND NEW.status = 'open' AND EXISTS (SELECT 1 FROM brant_ful.container_consolidation_member m
            WHERE m.tenant_id = NEW.tenant_id AND m.company_id = NEW.company_id AND m.consolidation_id = NEW.consolidation_id
                AND m.shipment_id = NEW.shipment_id AND m.joined_version = NEW.joined_version AND m.left_version IS NULL) THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.status = 'open' AND NEW.status <> 'open'
            AND (to_jsonb(NEW) - v_end) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_end) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_ful.container_consolidation_review: a review is opened of a standing member and ends once, settled or closed'
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER container_consolidation_review_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_ful.container_consolidation_review
    FOR EACH ROW EXECUTE FUNCTION brant_ful.guard_container_consolidation_review();

-- At commit: a standing consolidation holds 2 to 50 shipments of its customer and document profile; a
-- loaded one measured each of them, exactly as the actual packing record named states it, within the
-- container's capacity; a cancelled one holds none and has no open review.
CREATE FUNCTION brant_ful.check_container_consolidation() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_root     record;
    v_members  bigint;
    v_foreign  bigint;
    v_measured bigint;
    v_volume   numeric;
    v_gross    numeric;
    v_open     bigint;
    v_wrong    bigint := 0;
BEGIN
    SELECT c.* INTO v_root FROM brant_ful.container_consolidation c
    WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id AND c.consolidation_id = NEW.consolidation_id;
    SELECT count(*), count(*) FILTER (WHERE s.customer_id <> v_root.customer_id OR s.document_profile <> v_root.document_profile),
           count(m.packing_seq), sum(m.volume_cbm), sum(m.gross_weight_kg)
        INTO v_members, v_foreign, v_measured, v_volume, v_gross
    FROM brant_ful.container_consolidation_member m
    JOIN brant_ful.shipment s ON s.tenant_id = m.tenant_id AND s.company_id = m.company_id AND s.shipment_id = m.shipment_id
    WHERE m.tenant_id = NEW.tenant_id AND m.company_id = NEW.company_id AND m.consolidation_id = NEW.consolidation_id AND m.left_version IS NULL;
    SELECT count(*) INTO v_open FROM brant_ful.container_consolidation_review r
    WHERE r.tenant_id = NEW.tenant_id AND r.company_id = NEW.company_id AND r.consolidation_id = NEW.consolidation_id AND r.status = 'open';
    IF v_root.status = 'loaded' THEN
        SELECT count(*) INTO v_wrong
        FROM brant_ful.container_consolidation_member m
        CROSS JOIN LATERAL (SELECT sum(p.cartons) AS cartons, sum(p.cartons * p.volume_cbm) AS volume, sum(p.cartons * p.gross_weight_kg) AS gross,
                sum(p.cartons * p.net_weight_kg) AS net
            FROM brant_ful.shipment_package p WHERE p.tenant_id = m.tenant_id AND p.company_id = m.company_id
                AND p.shipment_id = m.shipment_id AND p.kind = 'actual' AND p.seq = m.packing_seq) k
        CROSS JOIN LATERAL (SELECT sum(l.quantity) AS pieces, min(l.unit_id) AS unit, count(DISTINCT l.unit_id) AS units
            FROM brant_ful.shipment_line l WHERE l.tenant_id = m.tenant_id AND l.company_id = m.company_id
                AND l.shipment_id = m.shipment_id) q
        WHERE m.tenant_id = NEW.tenant_id AND m.company_id = NEW.company_id AND m.consolidation_id = NEW.consolidation_id
            AND m.left_version IS NULL
            AND ((m.carton_count, m.volume_cbm, m.gross_weight_kg, m.net_weight_kg) IS DISTINCT FROM (k.cartons, k.volume, k.gross, k.net)
                OR (m.pieces, m.unit_id) IS DISTINCT FROM (CASE WHEN q.units = 1 THEN q.pieces END, CASE WHEN q.units = 1 THEN q.unit END));
    END IF;
    IF NOT (CASE v_root.status
            WHEN 'cancelled' THEN v_members = 0 AND v_open = 0
            WHEN 'planned' THEN v_members BETWEEN 2 AND 50 AND v_foreign = 0 AND v_measured = 0
            ELSE v_members BETWEEN 2 AND 50 AND v_foreign = 0 AND v_measured = v_members AND v_wrong = 0
                AND v_volume <= v_root.net_volume_cbm AND v_gross <= v_root.payload_kg
        END) THEN
        RAISE EXCEPTION 'brant_ful.container_consolidation: % consolidation % has % members (% of another customer or profile, % measured, % of them otherwise than packed), % CBM of %, % KG of % and % open reviews (FUL-INV-008)',
            v_root.status, v_root.consolidation_id, v_members, v_foreign, v_measured, v_wrong, v_volume, v_root.net_volume_cbm, v_gross,
            v_root.payload_kg, v_open USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER container_consolidation_at_commit AFTER INSERT OR UPDATE ON brant_ful.container_consolidation
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_ful.check_container_consolidation();
CREATE CONSTRAINT TRIGGER container_consolidation_member_at_commit AFTER INSERT OR UPDATE ON brant_ful.container_consolidation_member
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_ful.check_container_consolidation();
CREATE CONSTRAINT TRIGGER container_consolidation_review_at_commit AFTER INSERT ON brant_ful.container_consolidation_review
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_ful.check_container_consolidation();

-- A shipment of a standing consolidation is confirmed only while that is loaded and none of its reviews is
-- open (FUL-INV-009).
CREATE FUNCTION brant_ful.guard_consolidated_shipment() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM brant_ful.container_consolidation_member m
            JOIN brant_ful.container_consolidation c ON c.tenant_id = m.tenant_id AND c.company_id = m.company_id
                AND c.consolidation_id = m.consolidation_id
            WHERE m.tenant_id = NEW.tenant_id AND m.company_id = NEW.company_id AND m.shipment_id = NEW.shipment_id AND m.left_version IS NULL
                AND (c.status <> 'loaded' OR EXISTS (SELECT 1 FROM brant_ful.container_consolidation_review r
                    WHERE r.tenant_id = c.tenant_id AND r.company_id = c.company_id AND r.consolidation_id = c.consolidation_id
                        AND r.status = 'open'))) THEN
        RAISE EXCEPTION 'brant_ful.shipment: shipment % is in a consolidation that is not loaded or has an open review (FUL-INV-009)',
            NEW.shipment_id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER shipment_consolidated BEFORE UPDATE OF status ON brant_ful.shipment
    FOR EACH ROW WHEN (NEW.status = 'confirmed') EXECUTE FUNCTION brant_ful.guard_consolidated_shipment();

ALTER TABLE brant_ful.container_consolidation ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ful.container_consolidation FORCE ROW LEVEL SECURITY;
CREATE POLICY container_consolidation_scope ON brant_ful.container_consolidation
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_ful.container_consolidation_member ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ful.container_consolidation_member FORCE ROW LEVEL SECURITY;
CREATE POLICY container_consolidation_member_scope ON brant_ful.container_consolidation_member
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_ful.container_consolidation_review ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ful.container_consolidation_review FORCE ROW LEVEL SECURITY;
CREATE POLICY container_consolidation_review_scope ON brant_ful.container_consolidation_review
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
