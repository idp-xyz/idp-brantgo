-- POL (S7-10, owner decision 2026-12-02): every document number is formed by the numbering of the
-- platform library (go.idp.xyz/idp-platform-go). The library decides the period a counter belongs
-- to from the sequence's template and names it with a period key: '2026' for a sequence that resets
-- annually, '202612' monthly, '2026Q4' quarterly, '20261202' daily, '' for one that never resets.
-- So a counter is the counter of (tenant, company, document_type, period), where it was the
-- counter of a year (000001, POL-INV-005).
--
-- Nothing that exists changes its meaning. The column year becomes the column period in place: a
-- type change from integer to text and a rename, no UPDATE. Every counter so far is a yearly one,
-- and the library's key of a year is its four digits, which is what year::text is for the years
-- 2000 to 9999 the old CHECK admitted. The counter of 2026 at 9 is the counter of period '2026' at
-- 9, and the next number of that year is the tenth. An issued number keeps every value it has; its
-- year becomes its period the same way. The type change rewrites the tables without firing row
-- triggers, so issued_number stays the table nothing ever updated (issued_number_immutable).
--
-- The uniqueness of a counter value and the reference from an issued number to its counter move
-- from the year to the period. guard_counter is restated for the renamed column: a counter still
-- only counts up and is never deleted. Row level security, the policies, the other triggers and the
-- column grants of deploy/postgres/10_app_grants.sql (last_value, updated_at) are untouched.
--
-- The period is the library's key and POL does not parse it; the CHECK bounds what is stored.
--
-- The closed list of document types on number_counter becomes a CHECK of the form of a type code.
-- The list is what package api admits in a number_sequence (its documentTypes), which is the only
-- way a document type reaches a counter: the counter row is created by number.issue from a
-- published revision, and issued_number, which never had a list, references both. Numbering one
-- more document type then needs no migration of POL (the owner wants every business document
-- numbered); restoring the list is one constraint.

ALTER TABLE brant_pol.issued_number
    DROP CONSTRAINT issued_number_tenant_id_company_id_document_type_year_fkey,
    DROP CONSTRAINT issued_number_tenant_id_company_id_document_type_year_seque_key;

ALTER TABLE brant_pol.number_counter
    DROP CONSTRAINT number_counter_pkey,
    DROP CONSTRAINT number_counter_year_check,
    DROP CONSTRAINT number_counter_document_type_check;

ALTER TABLE brant_pol.number_counter ALTER COLUMN year TYPE text USING year::text;
ALTER TABLE brant_pol.number_counter RENAME COLUMN year TO period;
ALTER TABLE brant_pol.number_counter
    ADD CONSTRAINT number_counter_pkey PRIMARY KEY (tenant_id, company_id, document_type, period),
    ADD CONSTRAINT number_counter_period_check CHECK (period ~ '^[0-9A-Z]{0,16}$'),
    ADD CONSTRAINT number_counter_document_type_check CHECK (document_type ~ '^[a-z][a-z0-9_]{0,39}$');

ALTER TABLE brant_pol.issued_number ALTER COLUMN year TYPE text USING year::text;
ALTER TABLE brant_pol.issued_number RENAME COLUMN year TO period;
ALTER TABLE brant_pol.issued_number
    ADD CONSTRAINT issued_number_counter_value_key UNIQUE (tenant_id, company_id, document_type, period, sequence_value),
    ADD CONSTRAINT issued_number_counter_fkey FOREIGN KEY (tenant_id, company_id, document_type, period)
        REFERENCES brant_pol.number_counter (tenant_id, company_id, document_type, period);

COMMENT ON COLUMN brant_pol.number_counter.period IS
    'The period key of the numbering library (idp-platform-go numbering.Template.PeriodKey): a year, a year and a quarter, month or day, or empty for a counter that never resets.';

-- A counter only counts up and is never deleted.
CREATE OR REPLACE FUNCTION brant_pol.guard_counter() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' OR (NEW.tenant_id, NEW.company_id, NEW.document_type, NEW.period)
            IS DISTINCT FROM (OLD.tenant_id, OLD.company_id, OLD.document_type, OLD.period)
            OR NEW.last_value <= OLD.last_value THEN
        RAISE EXCEPTION 'brant_pol.number_counter: a counter only counts up' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
