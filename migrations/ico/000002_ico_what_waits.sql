-- ICO: what waits, as columns the lists read (WBS S8-02). Until now a list said that an agreement is signed but
-- not that its next version waits for a signature, and that an internal order is accepted but not that the seller asked
-- to cancel it: only each object's own read did.
--
-- agreement.waiting_version is the latest version while it waits for a signature (0: none), to_sign whether it waits for
-- this company's; internal_order.cancel_requested is whether the seller's request to cancel waits for the buyer. All
-- three are derived from the messages, in the transaction that adds one (work.renew); the rows stored before this file
-- take them from the messages here.

ALTER TABLE brant_ico.agreement ADD COLUMN waiting_version bigint NOT NULL DEFAULT 0, ADD COLUMN to_sign boolean NOT NULL DEFAULT false;
ALTER TABLE brant_ico.internal_order ADD COLUMN cancel_requested boolean NOT NULL DEFAULT false;

-- The migrator owns the tables, and FORCE ROW LEVEL SECURITY would hide their rows from it. A row keeps its row version:
-- nothing about the object changed.
ALTER TABLE brant_ico.agreement NO FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.internal_order NO FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.outgoing_message NO FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.incoming_message NO FORCE ROW LEVEL SECURITY;
DROP TRIGGER agreement_mutation ON brant_ico.agreement;
DROP TRIGGER internal_order_mutation ON brant_ico.internal_order;

-- What a person of by_company said of one version, only while this file runs.
CREATE VIEW brant_ico.said_of_version AS
SELECT m.tenant_id, m.company_id, m.object_id, m.kind, (m.content::jsonb #>> '{body,version}')::bigint AS version, m.by_company, m.sealed_by_kind, m.sealed_by_id
FROM (SELECT tenant_id, company_id, object_id, kind, content, company_id AS by_company, sealed_by_kind, sealed_by_id FROM brant_ico.outgoing_message
    UNION ALL SELECT tenant_id, company_id, object_id, kind, content, counterpart_company_id, sealed_by_kind, sealed_by_id FROM brant_ico.incoming_message) m
WHERE m.kind IN ('internal_agreement.signed', 'internal_agreement.declined', 'internal_order.cancel_requested');

-- A version waits until one company declined it or both signed it, by two different people. A company that signed is asked
-- again only when both signatures are of one person.
UPDATE brant_ico.agreement a SET waiting_version = a.version,
    to_sign = (SELECT count(*) FILTER (WHERE s.by_company = a.company_id) = 0 OR count(*) > 1 FROM brant_ico.said_of_version s
        WHERE s.tenant_id = a.tenant_id AND s.company_id = a.company_id AND s.object_id = a.agreement_id AND s.version = a.version
            AND s.kind = 'internal_agreement.signed')
WHERE a.state IN ('proposed', 'signed')
    AND NOT EXISTS (SELECT 1 FROM brant_ico.said_of_version d WHERE d.tenant_id = a.tenant_id AND d.company_id = a.company_id AND d.object_id = a.agreement_id
        AND d.version = a.version AND d.kind = 'internal_agreement.declined')
    AND NOT EXISTS (SELECT 1 FROM brant_ico.said_of_version x JOIN brant_ico.said_of_version y ON y.tenant_id = x.tenant_id AND y.company_id = x.company_id AND y.object_id = x.object_id
            AND y.version = x.version AND y.kind = x.kind AND y.by_company <> x.by_company
            AND (y.sealed_by_kind, y.sealed_by_id) <> (x.sealed_by_kind, x.sealed_by_id)
        WHERE x.tenant_id = a.tenant_id AND x.company_id = a.company_id AND x.object_id = a.agreement_id AND x.version = a.version
            AND x.kind = 'internal_agreement.signed');

-- A request is of the version that was the latest when the seller asked; a later version answers it.
UPDATE brant_ico.internal_order o SET cancel_requested = true
WHERE o.state <> 'cancelled' AND EXISTS (SELECT 1 FROM brant_ico.said_of_version r WHERE r.tenant_id = o.tenant_id AND r.company_id = o.company_id
    AND r.object_id = o.internal_order_id AND r.version = o.version AND r.kind = 'internal_order.cancel_requested');

DROP VIEW brant_ico.said_of_version;

ALTER TABLE brant_ico.agreement ALTER COLUMN waiting_version DROP DEFAULT, ALTER COLUMN to_sign DROP DEFAULT,
    ADD CONSTRAINT agreement_waiting CHECK (waiting_version IN (0, version) AND (waiting_version > 0 OR (state <> 'proposed' AND NOT to_sign))
        AND (waiting_version = 0 OR state IN ('proposed', 'signed')));
ALTER TABLE brant_ico.internal_order ALTER COLUMN cancel_requested DROP DEFAULT,
    ADD CONSTRAINT internal_order_cancel_requested CHECK (NOT cancel_requested OR state <> 'cancelled');

CREATE TRIGGER agreement_mutation BEFORE UPDATE OR DELETE ON brant_ico.agreement
    FOR EACH ROW EXECUTE FUNCTION brant_ico.guard_mutation('row_version', 'state', 'version', 'number', 'currency',
        'price_rule', 'valid_from', 'valid_until', 'ends_at', 'waiting_version', 'to_sign', 'updated_at');
CREATE TRIGGER internal_order_mutation BEFORE UPDATE OR DELETE ON brant_ico.internal_order
    FOR EACH ROW EXECUTE FUNCTION brant_ico.guard_mutation('row_version', 'state', 'order_id', 'total_minor', 'version',
        'current_version', 'waiting_version', 'seller_binding', 'buyer_binding', 'cancel_requested', 'updated_at');
ALTER TABLE brant_ico.agreement FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.internal_order FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.outgoing_message FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_ico.incoming_message FORCE ROW LEVEL SECURITY;
