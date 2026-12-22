-- ICO: two companies of one group in one trade (tactical model ICO-AGG-Counterpart, ICO-AGG-InternalAgreement,
-- ICO-AGG-InternalOrder, ICO-AGG-InternalSettlement, SM-ICO-*, ICO-INV-001..009; Context Map R97-R103; WBS S8-02).
--
-- Every row is one company's: FORCE RLS on tenant and company. What two companies share each holds as its own copy.
-- What one says to the other is a sealed message, in outgoing_message of the company that says it and in
-- incoming_message of the company that received it, with one content and one SHA-256. The worker carries it in two
-- transactions, each bound to one company; nothing in this schema reads another company's rows, and it has no SECURITY
-- DEFINER function.
--
-- The messages about an object, in the order of position, are what it is; both companies derive it from them with the
-- same code. The rows of agreement, internal_order and internal_settlement are what lists and filters read of it, written
-- in the transaction that adds a message.
--
-- counterpart is the lock root of everything a company shares with that counterpart. external_order is one row per
-- external order whose lines internal orders take: a transaction that changes what they hold locks it first, then the
-- counterparts in the order of their IDs, so two internal orders never take the same open quantity.
--
-- References to other contexts are plain IDs: no foreign key crosses a schema. action_result and audit_event are ICO's
-- command ledger (internal/foundation/action).

CREATE SCHEMA brant_ico;

-- This company's registration of another company of its tenant, and the channel to it: how many messages it sealed for
-- it and how many it received. their_state and their_side are what the other company's own registration last said.
CREATE TABLE brant_ico.counterpart (
    tenant_id              text        NOT NULL CHECK (tenant_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    company_id             text        NOT NULL CHECK (company_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    counterpart_company_id text        NOT NULL CHECK (counterpart_company_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    row_version            bigint      NOT NULL CHECK (row_version > 0),
    version                bigint      NOT NULL CHECK (version > 0),
    state                  text        NOT NULL CHECK (state IN ('open', 'closed')),
    party_id               text        NOT NULL CHECK (party_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    side                   text        NOT NULL CHECK (side IN ('sells', 'buys', 'both')),
    their_state            text        CHECK (their_state IN ('open', 'closed')),
    their_side             text        CHECK (their_side IN ('sells', 'buys', 'both')),
    sent                   bigint      NOT NULL CHECK (sent >= 0),
    received               bigint      NOT NULL CHECK (received >= 0),
    updated_at             timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, counterpart_company_id),
    CHECK (counterpart_company_id <> company_id),
    CHECK ((their_state IS NULL) = (their_side IS NULL))
);

CREATE TABLE brant_ico.counterpart_version (
    tenant_id              text        NOT NULL,
    company_id             text        NOT NULL,
    counterpart_company_id text        NOT NULL,
    version                bigint      NOT NULL CHECK (version > 0),
    state                  text        NOT NULL CHECK (state IN ('open', 'closed')),
    party_id               text        NOT NULL,
    party_version          bigint      NOT NULL CHECK (party_version > 0),
    side                   text        NOT NULL CHECK (side IN ('sells', 'buys', 'both')),
    evidence_ids           text[]      NOT NULL CHECK (cardinality(evidence_ids) <= 20),
    reason                 text        CHECK (char_length(reason) BETWEEN 1 AND 1000),
    by_kind                text        NOT NULL CHECK (by_kind = 'human'),
    by_id                  text        NOT NULL,
    epoch                  bigint      NOT NULL CHECK (epoch > 0),
    at                     timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, counterpart_company_id, version),
    FOREIGN KEY (tenant_id, company_id, counterpart_company_id)
        REFERENCES brant_ico.counterpart (tenant_id, company_id, counterpart_company_id),
    CHECK ((state = 'open') = (cardinality(evidence_ids) > 0) AND (state = 'closed') = (reason IS NOT NULL))
);

-- What this company says. kept is what it keeps to itself of a statement (its own cost where the agreement does not
-- disclose it): it is in no content. A message is sealed until the channel delivered it or the other company refused
-- it; a refused one is offered again and holds up those after it.
CREATE TABLE brant_ico.outgoing_message (
    tenant_id              text        NOT NULL,
    company_id             text        NOT NULL,
    message_id             text        NOT NULL CHECK (message_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    counterpart_company_id text        NOT NULL,
    sequence               bigint      NOT NULL CHECK (sequence > 0),
    position               bigint      NOT NULL CHECK (position >= sequence),
    kind                   text        NOT NULL CHECK (kind ~ '^[a-z_]+\.[a-z_]+$'),
    object_id              text        NOT NULL,
    content                text        NOT NULL,
    content_sha256         text        NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    kept                   jsonb,
    sealed_by_kind         text        NOT NULL CHECK (sealed_by_kind IN ('human', 'system')),
    sealed_by_id           text        NOT NULL,
    sealed_at              timestamptz NOT NULL,
    row_version            bigint      NOT NULL CHECK (row_version > 0),
    state                  text        NOT NULL CHECK (state IN ('sealed', 'delivered', 'refused')),
    attempts               bigint      NOT NULL CHECK (attempts >= 0),
    refusal_code           text,
    refusal_reason         text,
    updated_at             timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, message_id),
    UNIQUE (tenant_id, company_id, counterpart_company_id, sequence),
    FOREIGN KEY (tenant_id, company_id, counterpart_company_id)
        REFERENCES brant_ico.counterpart (tenant_id, company_id, counterpart_company_id),
    CHECK ((state = 'refused') = (refusal_code IS NOT NULL) AND (refusal_code IS NULL) = (refusal_reason IS NULL))
);

CREATE INDEX outgoing_message_object ON brant_ico.outgoing_message (tenant_id, company_id, object_id, position);
CREATE INDEX outgoing_message_waiting ON brant_ico.outgoing_message (tenant_id, company_id, counterpart_company_id, sequence)
    WHERE state <> 'delivered';

-- What this company received, as the other sealed it.
CREATE TABLE brant_ico.incoming_message (
    tenant_id              text        NOT NULL,
    company_id             text        NOT NULL,
    message_id             text        NOT NULL CHECK (message_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    counterpart_company_id text        NOT NULL,
    sequence               bigint      NOT NULL CHECK (sequence > 0),
    position               bigint      NOT NULL CHECK (position >= sequence),
    kind                   text        NOT NULL CHECK (kind ~ '^[a-z_]+\.[a-z_]+$'),
    object_id              text        NOT NULL,
    content                text        NOT NULL,
    content_sha256         text        NOT NULL CHECK (content_sha256 = encode(sha256(convert_to(content, 'UTF8')), 'hex')),
    sealed_by_kind         text        NOT NULL CHECK (sealed_by_kind IN ('human', 'system')),
    sealed_by_id           text        NOT NULL,
    sealed_at              timestamptz NOT NULL,
    received_at            timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, message_id),
    UNIQUE (tenant_id, company_id, counterpart_company_id, sequence),
    FOREIGN KEY (tenant_id, company_id, counterpart_company_id)
        REFERENCES brant_ico.counterpart (tenant_id, company_id, counterpart_company_id)
);

CREATE INDEX incoming_message_object ON brant_ico.incoming_message (tenant_id, company_id, object_id, position);

CREATE TABLE brant_ico.agreement (
    tenant_id              text        NOT NULL,
    company_id             text        NOT NULL,
    agreement_id           text        NOT NULL CHECK (agreement_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    counterpart_company_id text        NOT NULL,
    side                   text        NOT NULL CHECK (side IN ('sells', 'buys')),
    row_version            bigint      NOT NULL CHECK (row_version > 0),
    state                  text        NOT NULL CHECK (state IN ('proposed', 'signed', 'declined', 'ended')),
    version                bigint      NOT NULL CHECK (version > 0),
    number                 text        NOT NULL,
    currency               text        NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    price_rule             text        NOT NULL CHECK (price_rule IN ('resale_minus', 'cost_plus', 'stated')),
    valid_from             timestamptz NOT NULL,
    valid_until            timestamptz NOT NULL,
    ends_at                timestamptz,
    updated_at             timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, agreement_id),
    FOREIGN KEY (tenant_id, company_id, counterpart_company_id)
        REFERENCES brant_ico.counterpart (tenant_id, company_id, counterpart_company_id),
    CHECK ((state = 'ended') = (ends_at IS NOT NULL))
);

-- order_id is this company's own export order: the buyer's external order, or the order the seller bound. version is the
-- latest, current_version the one in force and waiting_version the latest while it waits (0: none). seller_binding and
-- buyer_binding are what each company said last of its own documents.
CREATE TABLE brant_ico.internal_order (
    tenant_id              text          NOT NULL,
    company_id             text          NOT NULL,
    internal_order_id      text          NOT NULL CHECK (internal_order_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    counterpart_company_id text          NOT NULL,
    side                   text          NOT NULL CHECK (side IN ('sells', 'buys')),
    row_version            bigint        NOT NULL CHECK (row_version > 0),
    state                  text          NOT NULL CHECK (state IN ('placed', 'accepted', 'declined', 'cancelled')),
    agreement_id           text          NOT NULL,
    external_order_id      text          NOT NULL,
    order_id               text,
    currency               text          NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    minor_units            smallint      NOT NULL CHECK (minor_units BETWEEN 0 AND 4),
    total_minor            numeric(32,0) NOT NULL CHECK (total_minor >= 0),
    version                bigint        NOT NULL CHECK (version > 0),
    current_version        bigint        NOT NULL CHECK (current_version BETWEEN 0 AND version),
    waiting_version        bigint        NOT NULL CHECK (waiting_version IN (0, version)),
    seller_binding         text          CHECK (seller_binding IN ('bound', 'deviating')),
    buyer_binding          text          CHECK (buyer_binding IN ('bound', 'deviating')),
    updated_at             timestamptz   NOT NULL,
    PRIMARY KEY (tenant_id, company_id, internal_order_id),
    FOREIGN KEY (tenant_id, company_id, agreement_id) REFERENCES brant_ico.agreement (tenant_id, company_id, agreement_id),
    FOREIGN KEY (tenant_id, company_id, counterpart_company_id)
        REFERENCES brant_ico.counterpart (tenant_id, company_id, counterpart_company_id),
    CHECK (side = 'sells' OR order_id = external_order_id),
    CHECK ((state = 'placed') <= (waiting_version > 0) AND (current_version > 0) = (state IN ('accepted', 'cancelled')))
);

CREATE INDEX internal_order_external ON brant_ico.internal_order (tenant_id, company_id, external_order_id);
CREATE INDEX internal_order_own ON brant_ico.internal_order (tenant_id, company_id, order_id);

CREATE TABLE brant_ico.external_order (
    tenant_id  text   NOT NULL,
    company_id text   NOT NULL,
    order_id   text   NOT NULL CHECK (order_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    -- FOR UPDATE needs an UPDATE privilege. The trigger refuses every change of the row.
    lock_token bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (tenant_id, company_id, order_id)
);

-- This company's own documents of an internal order: the party they are compared with, and what their owners read of
-- them last (internalorder.Facts), which is this company's own and in no message.
CREATE TABLE brant_ico.binding (
    tenant_id         text        NOT NULL,
    company_id        text        NOT NULL,
    internal_order_id text        NOT NULL,
    row_version       bigint      NOT NULL CHECK (row_version > 0),
    party_id          text        NOT NULL,
    facts             jsonb       NOT NULL CHECK (jsonb_typeof(facts) = 'object'),
    updated_at        timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, internal_order_id),
    FOREIGN KEY (tenant_id, company_id, internal_order_id)
        REFERENCES brant_ico.internal_order (tenant_id, company_id, internal_order_id)
);

CREATE TABLE brant_ico.bound_document (
    tenant_id         text    NOT NULL,
    company_id        text    NOT NULL,
    internal_order_id text    NOT NULL,
    kind              text    NOT NULL CHECK (kind IN ('order', 'commitment')),
    document_id       text    NOT NULL CHECK (document_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    standing          boolean NOT NULL,
    PRIMARY KEY (tenant_id, company_id, internal_order_id, kind, document_id),
    FOREIGN KEY (tenant_id, company_id, internal_order_id)
        REFERENCES brant_ico.internal_order (tenant_id, company_id, internal_order_id)
);

-- ICO-INV-006: a document belongs to one internal order.
CREATE UNIQUE INDEX bound_document_once ON brant_ico.bound_document (tenant_id, company_id, kind, document_id) WHERE standing;

-- The settlement of an internal order, from its first acceptance, and what the group earned on it by the two latest
-- statements. A figure that is not known is NULL and open names why; the margin is NULL then.
CREATE TABLE brant_ico.internal_settlement (
    tenant_id               text          NOT NULL,
    company_id              text          NOT NULL,
    internal_order_id       text          NOT NULL,
    accepted_at             timestamptz   NOT NULL,
    state                   text          NOT NULL CHECK (state IN ('awaiting', 'matched', 'differing')),
    internal_sale_minor     numeric(32,0),
    internal_purchase_minor numeric(32,0),
    differences             integer       NOT NULL CHECK (differences >= 0),
    accepted_until          timestamptz,
    group_currency          text          NOT NULL CHECK (group_currency ~ '^[A-Z]{3}$'),
    group_minor_units       smallint      NOT NULL CHECK (group_minor_units BETWEEN 0 AND 4),
    revenue_minor           numeric(32,0),
    buyer_costs_minor       numeric(32,0),
    seller_costs_minor      numeric(32,0),
    held_minor              numeric(32,0),
    unrealised_minor        numeric(32,0),
    margin_minor            numeric(32,0),
    open                    text[]        NOT NULL,
    updated_at              timestamptz   NOT NULL,
    PRIMARY KEY (tenant_id, company_id, internal_order_id),
    FOREIGN KEY (tenant_id, company_id, internal_order_id)
        REFERENCES brant_ico.internal_order (tenant_id, company_id, internal_order_id),
    CHECK ((state = 'differing') = (differences > 0)),
    CHECK ((margin_minor IS NULL) = (cardinality(open) > 0)),
    CHECK (margin_minor = revenue_minor - buyer_costs_minor - seller_costs_minor + held_minor - unrealised_minor)
);

-- The pages of the lists: the rows of one company that changed last first, and its position (time, ID).
CREATE INDEX outgoing_message_listing ON brant_ico.outgoing_message (tenant_id, company_id, updated_at DESC, message_id DESC);
CREATE INDEX incoming_message_listing ON brant_ico.incoming_message (tenant_id, company_id, received_at DESC, message_id DESC);
CREATE INDEX agreement_listing ON brant_ico.agreement (tenant_id, company_id, updated_at DESC, agreement_id DESC);
CREATE INDEX internal_order_listing ON brant_ico.internal_order (tenant_id, company_id, updated_at DESC, internal_order_id DESC);
CREATE INDEX internal_settlement_listing ON brant_ico.internal_settlement (tenant_id, company_id, updated_at DESC, internal_order_id DESC);

-- A row keeps what it records: only the columns its trigger names change (TG_ARGV, NULL without one), a version moves by
-- one, and nothing is deleted.
CREATE FUNCTION brant_ico.guard_mutation() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    mutable text[] := coalesce(TG_ARGV, '{}');
    before  jsonb := to_jsonb(OLD);
    after   jsonb;
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_ico: % is not deleted', TG_TABLE_NAME;
    END IF;
    after := to_jsonb(NEW);
    IF (before - mutable) <> (after - mutable) THEN
        RAISE EXCEPTION 'brant_ico: % keeps what it records', TG_TABLE_NAME;
    END IF;
    IF before ? 'row_version' AND (after ->> 'row_version')::bigint <> (before ->> 'row_version')::bigint + 1 THEN
        RAISE EXCEPTION 'brant_ico: a version of % moves by one', TG_TABLE_NAME;
    END IF;
    RETURN NEW;
END
$$;

REVOKE ALL ON FUNCTION brant_ico.guard_mutation() FROM PUBLIC;

CREATE TRIGGER counterpart_mutation BEFORE UPDATE OR DELETE ON brant_ico.counterpart
    FOR EACH ROW EXECUTE FUNCTION brant_ico.guard_mutation('row_version', 'version', 'state', 'party_id', 'side',
        'their_state', 'their_side', 'sent', 'received', 'updated_at');
CREATE TRIGGER counterpart_version_mutation BEFORE UPDATE OR DELETE ON brant_ico.counterpart_version
    FOR EACH ROW EXECUTE FUNCTION brant_ico.guard_mutation();
CREATE TRIGGER outgoing_message_mutation BEFORE UPDATE OR DELETE ON brant_ico.outgoing_message
    FOR EACH ROW EXECUTE FUNCTION brant_ico.guard_mutation('row_version', 'state', 'attempts', 'refusal_code',
        'refusal_reason', 'updated_at');
CREATE TRIGGER incoming_message_mutation BEFORE UPDATE OR DELETE ON brant_ico.incoming_message
    FOR EACH ROW EXECUTE FUNCTION brant_ico.guard_mutation();
CREATE TRIGGER agreement_mutation BEFORE UPDATE OR DELETE ON brant_ico.agreement
    FOR EACH ROW EXECUTE FUNCTION brant_ico.guard_mutation('row_version', 'state', 'version', 'number', 'currency',
        'price_rule', 'valid_from', 'valid_until', 'ends_at', 'updated_at');
CREATE TRIGGER internal_order_mutation BEFORE UPDATE OR DELETE ON brant_ico.internal_order
    FOR EACH ROW EXECUTE FUNCTION brant_ico.guard_mutation('row_version', 'state', 'order_id', 'total_minor', 'version',
        'current_version', 'waiting_version', 'seller_binding', 'buyer_binding', 'updated_at');
CREATE TRIGGER external_order_mutation BEFORE UPDATE OR DELETE ON brant_ico.external_order
    FOR EACH ROW EXECUTE FUNCTION brant_ico.guard_mutation();
CREATE TRIGGER binding_mutation BEFORE UPDATE OR DELETE ON brant_ico.binding
    FOR EACH ROW EXECUTE FUNCTION brant_ico.guard_mutation('row_version', 'party_id', 'facts', 'updated_at');
CREATE TRIGGER bound_document_mutation BEFORE UPDATE OR DELETE ON brant_ico.bound_document
    FOR EACH ROW EXECUTE FUNCTION brant_ico.guard_mutation('standing');
CREATE TRIGGER internal_settlement_mutation BEFORE UPDATE OR DELETE ON brant_ico.internal_settlement
    FOR EACH ROW EXECUTE FUNCTION brant_ico.guard_mutation('state', 'internal_sale_minor', 'internal_purchase_minor',
        'differences', 'accepted_until', 'revenue_minor', 'buyer_costs_minor', 'seller_costs_minor', 'held_minor',
        'unrealised_minor', 'margin_minor', 'open', 'updated_at');

CREATE TABLE brant_ico.action_result (
    tenant_id       text        NOT NULL,
    company_id      text        NOT NULL,
    command         text        NOT NULL CHECK (command ~ '^[a-z][a-z0-9_]*\.[a-z][a-z0-9_.]*$'),
    idempotency_key text        NOT NULL CHECK (idempotency_key ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    request_hash    text        NOT NULL CHECK (request_hash ~ '^[0-9a-f]{64}$'),
    action_id       text        NOT NULL,
    object_id       text        NOT NULL,
    row_version     bigint      NOT NULL CHECK (row_version > 0),
    status          text        NOT NULL,
    actor_kind      text        NOT NULL CHECK (actor_kind IN ('human', 'ai', 'system')),
    actor_id        text        NOT NULL,
    authority_epoch bigint      NOT NULL CHECK (authority_epoch > 0),
    correlation_id  text        NOT NULL,
    recorded_at     timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, command, idempotency_key),
    UNIQUE (tenant_id, company_id, action_id)
);

CREATE TABLE brant_ico.audit_event (
    seq             bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id       text        NOT NULL,
    company_id      text        NOT NULL,
    event_id        text        NOT NULL UNIQUE,
    actor_kind      text        NOT NULL CHECK (actor_kind IN ('human', 'ai', 'system')),
    actor_id        text        NOT NULL,
    command         text        NOT NULL,
    object_id       text,
    outcome         text        NOT NULL CHECK (outcome IN ('succeeded', 'replayed', 'rejected', 'read')),
    code            text,
    correlation_id  text        NOT NULL,
    recorded_at     timestamptz NOT NULL,
    reason          text,
    authority_epoch bigint,
    CHECK ((outcome = 'rejected') = (code IS NOT NULL))
);

-- The page of the audit trail and its filters by object, actor and correlation, as in every context.
CREATE INDEX audit_event_listing
    ON brant_ico.audit_event (tenant_id, company_id, recorded_at DESC, seq DESC);
CREATE INDEX audit_event_of_object
    ON brant_ico.audit_event (tenant_id, company_id, object_id, recorded_at DESC, seq DESC) WHERE object_id IS NOT NULL;
CREATE INDEX audit_event_of_actor
    ON brant_ico.audit_event (tenant_id, company_id, actor_id, recorded_at DESC, seq DESC);
CREATE INDEX audit_event_of_correlation
    ON brant_ico.audit_event (tenant_id, company_id, correlation_id);

ALTER TABLE brant_ico.action_result ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.action_result FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.audit_event ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.audit_event FORCE ROW LEVEL SECURITY;
CREATE POLICY action_result_scope ON brant_ico.action_result
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
CREATE POLICY audit_event_scope ON brant_ico.audit_event
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_ico.counterpart ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.counterpart FORCE ROW LEVEL SECURITY;
CREATE POLICY counterpart_scope ON brant_ico.counterpart
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_ico.counterpart_version ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.counterpart_version FORCE ROW LEVEL SECURITY;
CREATE POLICY counterpart_version_scope ON brant_ico.counterpart_version
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_ico.outgoing_message ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.outgoing_message FORCE ROW LEVEL SECURITY;
CREATE POLICY outgoing_message_scope ON brant_ico.outgoing_message
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_ico.incoming_message ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.incoming_message FORCE ROW LEVEL SECURITY;
CREATE POLICY incoming_message_scope ON brant_ico.incoming_message
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_ico.agreement ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.agreement FORCE ROW LEVEL SECURITY;
CREATE POLICY agreement_scope ON brant_ico.agreement
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_ico.internal_order ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.internal_order FORCE ROW LEVEL SECURITY;
CREATE POLICY internal_order_scope ON brant_ico.internal_order
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_ico.external_order ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.external_order FORCE ROW LEVEL SECURITY;
CREATE POLICY external_order_scope ON brant_ico.external_order
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_ico.binding ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.binding FORCE ROW LEVEL SECURITY;
CREATE POLICY binding_scope ON brant_ico.binding
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_ico.bound_document ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.bound_document FORCE ROW LEVEL SECURITY;
CREATE POLICY bound_document_scope ON brant_ico.bound_document
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_ico.internal_settlement ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.internal_settlement FORCE ROW LEVEL SECURITY;
CREATE POLICY internal_settlement_scope ON brant_ico.internal_settlement
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
