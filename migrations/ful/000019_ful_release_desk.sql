-- FUL (the release desk, S8, 2026-12-22): how every guard of a commercial release answered, and what waits for its release.
--
-- An evaluation keeps the verdict of every guard in the order they are judged: [{guard, verdict, code, reason}, ...], verdict
-- passed, refused (with the code and the reason of its first refusal) or not_asked. The outcome, the first unmet guard, its
-- code and its reason stay as they are. An evaluation recorded before has no gates: nothing is guessed for it.
ALTER TABLE brant_ful.commercial_release_evaluation ADD COLUMN gates jsonb CHECK (jsonb_typeof(gates) = 'array');

-- The prepared shipments whose release is not granted (shipment.list with awaiting_release): the prepared ones are few among
-- all, and are read in the order of the list; the release of each is found by its key (tenant, company, shipment, scope).
-- The document sets that wait to be handed over (shipment_document_set.list with awaiting_handover) need no index of their
-- own: the page sorts the company's sets as before, and the key of the release and shipment_document_one_issued (000004)
-- decide each.
CREATE INDEX shipment_prepared
    ON brant_ful.shipment (tenant_id, company_id, prepared_at DESC, shipment_id DESC) WHERE status = 'prepared';
