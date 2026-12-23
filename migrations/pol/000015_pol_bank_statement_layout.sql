-- POL (S8-03): the kind bank_statement_layout (对账单版式): how the table a bank exports of an account is read. STL's
-- bank_statement.import names the revision it reads a file with and holds it with ConfigGuard v1. Life cycle and guard
-- (000002, 000006) take the kind as an argument: neither needs anything new. The data is validated by package api and the
-- domain.
--
-- No table is added: config_root and config_revision keep the row level security of 000001 and the grants of
-- deploy/postgres/10_app_grants.sql.
--
-- The kind list of config_root is a CHECK constraint. As 000013 does, this file adds its kind to whatever list the
-- constraint holds when it runs. A later migration that restates the list must name bank_statement_layout.

DO $$
DECLARE
    v_def   text;
    v_kinds text[];
BEGIN
    SELECT pg_catalog.pg_get_constraintdef(c.oid) INTO v_def
    FROM pg_catalog.pg_constraint c
    WHERE c.conrelid = 'brant_pol.config_root'::regclass AND c.conname = 'config_root_kind_check';
    IF v_def IS NULL THEN
        RAISE EXCEPTION 'brant_pol.config_root: constraint config_root_kind_check is missing';
    END IF;
    SELECT pg_catalog.array_agg(m[1] ORDER BY ord) INTO v_kinds
    FROM pg_catalog.regexp_matches(v_def, '''([a-z_]+)''', 'g') WITH ORDINALITY AS t(m, ord);
    IF v_kinds IS NULL OR pg_catalog.cardinality(v_kinds) < 25 THEN
        RAISE EXCEPTION 'brant_pol.config_root: config_root_kind_check does not list the kinds: %', v_def;
    END IF;
    IF 'bank_statement_layout' = ANY (v_kinds) THEN
        RETURN;
    END IF;
    v_kinds := v_kinds || 'bank_statement_layout'::text;
    ALTER TABLE brant_pol.config_root DROP CONSTRAINT config_root_kind_check;
    EXECUTE 'ALTER TABLE brant_pol.config_root ADD CONSTRAINT config_root_kind_check CHECK (kind IN ('
        || (SELECT pg_catalog.string_agg(pg_catalog.quote_literal(k), ', ' ORDER BY ord) FROM pg_catalog.unnest(v_kinds) WITH ORDINALITY AS u(k, ord))
        || '))';
END
$$;
