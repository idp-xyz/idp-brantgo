-- A person says no to a request an AI agent proposed (ai.proposal.decline; internal/ai/approvalgrant).
--
-- A request that needs an approval grant made the task wait, and a person could only leave it waiting.
-- A pending proposal can now be declined: who, under which authority epoch, when (settled_at) and why.
-- Declined is final: nothing is sent for it, no grant is issued for it, and the agent does not propose
-- it again (the gateway refuses the request; proposed again under the same ID it stays as it is).
ALTER TABLE brant_ai.proposal
    ADD COLUMN declined_by_id text   CHECK (declined_by_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    ADD COLUMN declined_epoch bigint CHECK (declined_epoch > 0),
    ADD COLUMN decline_reason text   CHECK (char_length(decline_reason) BETWEEN 1 AND 500),
    DROP CONSTRAINT proposal_status_check,
    ADD CONSTRAINT proposal_status_check CHECK (status IN ('pending', 'sending', 'sent', 'refused', 'void', 'declined')),
    DROP CONSTRAINT proposal_check,
    ADD CONSTRAINT proposal_check CHECK (CASE status
        WHEN 'pending' THEN settled_at IS NULL AND outcome_code IS NULL AND outcome_path IS NULL AND action_id IS NULL
        WHEN 'sending' THEN claimed_at IS NOT NULL AND grant_id IS NOT NULL AND sends > 0
            AND settled_at IS NULL AND outcome_code IS NULL AND outcome_path IS NULL AND action_id IS NULL
        WHEN 'sent' THEN settled_at IS NOT NULL AND action_id IS NOT NULL AND outcome_code IS NULL AND outcome_path IS NULL
        WHEN 'declined' THEN settled_at IS NOT NULL AND outcome_code IS NULL AND outcome_path IS NULL AND action_id IS NULL
        ELSE settled_at IS NOT NULL AND outcome_code IS NOT NULL END),
    ADD CONSTRAINT proposal_declined CHECK (num_nulls(declined_by_id, declined_epoch, decline_reason) =
        CASE status WHEN 'declined' THEN 0 ELSE 3 END);

-- The steps of migration 000005, and one more: pending -> declined, a person's.
CREATE OR REPLACE FUNCTION brant_ai.guard_proposal() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    claimed constant text[] := ARRAY['status', 'row_version', 'sends', 'claimed_at', 'grant_id'];
    released constant text[] := ARRAY['status', 'row_version', 'claimed_at', 'grant_id'];
    settled constant text[] := ARRAY['status', 'row_version', 'settled_at', 'outcome_code', 'outcome_path', 'action_id'];
    declined constant text[] := ARRAY['status', 'row_version', 'settled_at', 'declined_by_id', 'declined_epoch', 'decline_reason'];
    rearmed constant text[] := ARRAY['status', 'row_version', 'attempts', 'sends', 'claimed_at', 'grant_id', 'settled_at', 'outcome_code',
        'outcome_path', 'action_id', 'delegation_id', 'initiator_id', 'owner_team_id'];
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_ai.proposal: proposals are kept, never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'pending' OR NEW.row_version <> 1 OR NEW.attempts <> 1 OR NEW.sends <> 0 THEN
            RAISE EXCEPTION 'brant_ai.proposal: a proposal is made pending at version 1, attempt 1, sent 0 times' USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.row_version = OLD.row_version + 1 THEN
        IF OLD.status = 'pending' AND NEW.status = 'sending' AND NEW.sends = OLD.sends + 1
                AND (to_jsonb(OLD) - claimed) = (to_jsonb(NEW) - claimed) THEN
            RETURN NEW;
        END IF;
        IF OLD.status = 'sending' AND NEW.status = 'sending' AND NEW.sends = OLD.sends + 1 AND NEW.claimed_at > OLD.claimed_at
                AND (to_jsonb(OLD) - claimed) = (to_jsonb(NEW) - claimed) THEN
            RETURN NEW;
        END IF;
        IF OLD.status = 'sending' AND NEW.status = 'pending' AND (to_jsonb(OLD) - released) = (to_jsonb(NEW) - released) THEN
            RETURN NEW;
        END IF;
        IF OLD.status = 'sending' AND NEW.status IN ('sent', 'refused', 'void') AND (to_jsonb(OLD) - settled) = (to_jsonb(NEW) - settled) THEN
            RETURN NEW;
        END IF;
        IF OLD.status = 'pending' AND NEW.status IN ('sent', 'void') AND (to_jsonb(OLD) - settled) = (to_jsonb(NEW) - settled) THEN
            RETURN NEW;
        END IF;
        IF OLD.status = 'pending' AND NEW.status = 'declined' AND (to_jsonb(OLD) - declined) = (to_jsonb(NEW) - declined) THEN
            RETURN NEW;
        END IF;
        IF OLD.status IN ('refused', 'void') AND NEW.status = 'pending' AND NEW.attempts = OLD.attempts + 1 AND NEW.sends = 0
                AND (to_jsonb(OLD) - rearmed) = (to_jsonb(NEW) - rearmed) THEN
            RETURN NEW;
        END IF;
    END IF;
    RAISE EXCEPTION 'brant_ai.proposal: proposal % is % and does not go to % this way; its request never changes', OLD.proposal_id, OLD.status,
        NEW.status USING ERRCODE = 'integrity_constraint_violation';
END
$$;
