-- SUP (F11, baseline 11.2): purchase terms of independent validity without a source offer.
--
-- An open order brought in from an old system (trd/000021) has no inquiry here, and a supplier offer
-- answers one. What its goods are bought at is an agreement the company has with the supplier already:
-- purchase terms of independent validity state it on the evidence of that agreement, without a source
-- offer. Terms of dependent validity stand and fall with their source offer and keep needing one.
-- Everything else of a sealed revision stays as it was.

ALTER TABLE brant_sup.condition_revision DROP CONSTRAINT condition_revision_check6;
ALTER TABLE brant_sup.condition_revision ADD CONSTRAINT condition_revision_check6
    CHECK (CASE WHEN status IN ('active', 'superseded', 'withdrawn', 'retired')
        THEN verified_by_kind = 'human' AND verified_by_id IS NOT NULL AND verify_epoch > 0 AND verified_at IS NOT NULL
             AND jsonb_typeof(verification_evidence) = 'array' AND verification_evidence <> '[]'::jsonb
             AND NOT (verified_by_id = ANY (contributors)) AND saved_by_id <> verified_by_id
             AND valid_from IS NOT NULL AND valid_until IS NOT NULL
             AND (kind <> 'purchase_terms' OR (validity_mode IS NOT NULL
                  AND (source_offer_id IS NOT NULL OR validity_mode = 'independent_validity')))
        ELSE verified_by_kind IS NULL AND verified_by_id IS NULL AND verify_epoch IS NULL AND verified_at IS NULL
             AND verification_evidence IS NULL END);
