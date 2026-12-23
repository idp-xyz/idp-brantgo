-- CRM: who recorded a follow-up, the day its next step is due, and why an opportunity was lost or abandoned.
--
-- follow_up.record stores the actor who sent it and, with a next step, the day that step is due. opportunity.advance
-- stores the reason it was given with the stage lost or abandoned. The three are null on what was stored before this
-- file and stay so: the audit trail names who recorded a follow-up on an opportunity, not which follow-up it was.
--
-- For the operator: additive. The binary before it names none of the columns and keeps running on the schema after it;
-- the binary with it does not run on the schema before it.

ALTER TABLE brant_crm.follow_up
    ADD COLUMN recorded_by_id text CHECK (recorded_by_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    ADD COLUMN due_on         date,
    ADD CONSTRAINT follow_up_due_step CHECK (due_on IS NULL OR next_step <> '');

ALTER TABLE brant_crm.opportunity
    ADD COLUMN close_reason text CHECK (char_length(close_reason) BETWEEN 1 AND 1000),
    ADD CONSTRAINT opportunity_close_reason CHECK (close_reason IS NULL OR stage IN ('lost', 'abandoned'));

-- As 000001, and the reason is stored with the stage it explains and never changes after it.
CREATE OR REPLACE FUNCTION brant_crm.guard_opportunity() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.lead_id IS DISTINCT FROM OLD.lead_id
        OR NEW.customer_id IS DISTINCT FROM OLD.customer_id
        OR NEW.title IS DISTINCT FROM OLD.title
        OR NEW.expected_amount_minor IS DISTINCT FROM OLD.expected_amount_minor
        OR NEW.currency IS DISTINCT FROM OLD.currency
        OR NEW.owner_actor_id IS DISTINCT FROM OLD.owner_actor_id
        OR NEW.owner_team_id IS DISTINCT FROM OLD.owner_team_id
        OR (NEW.close_reason IS DISTINCT FROM OLD.close_reason AND NEW.stage = OLD.stage)
        OR NEW.row_version <= OLD.row_version THEN
        RAISE EXCEPTION 'brant_crm.opportunity: only the stage, with its reason, and the row version change'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
