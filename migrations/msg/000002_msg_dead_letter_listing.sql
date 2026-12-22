-- foundation/messaging (S7-06, owner 2026-12-22): the order of dead_letter.list, the dead letters of one company in one
-- state, the latest given up first, a page at a time. The page boundary is the pair (time, digest of source and event
-- ID): the digest only orders those of one instant. No column changes.
CREATE INDEX dead_letter_listing
    ON brant_msg.dead_letter (tenant_id, company_id, state, dead_at DESC);
