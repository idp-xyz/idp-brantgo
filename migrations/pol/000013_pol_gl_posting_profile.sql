-- POL (S7-08): the kind gl_posting_profile (科目映射) and the exchange rate purpose gl_booking. A posting
-- profile gives each posting role of STL's rules, each fee category and each of the company's bank
-- accounts an account of the company's external general ledger, with the auxiliary dimensions the
-- account takes; a gl_booking rate states a posting voucher in the ledger's book currency. STL's
-- gl_export.prepare names the revisions it uses: the profile by ConfigGuard v1, the rates by ConfigAt v1.
-- Life cycle, ConfigGuard v1 (000002) and ConfigAt v1 (000006) take the kind as an argument, and the
-- purpose of a rate is in the revision's data: neither needs anything new. The data is validated by
-- package api and the domain.
--
-- No table is added: config_root and config_revision keep the row level security of 000001 and the
-- grants of deploy/postgres/10_app_grants.sql.
--
-- The kind list of config_root is a CHECK constraint. As 000009 does, this file adds its kind to
-- whatever list the constraint holds when it runs. A later migration that restates the list must name
-- gl_posting_profile.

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
    IF v_kinds IS NULL OR pg_catalog.cardinality(v_kinds) < 24 THEN
        RAISE EXCEPTION 'brant_pol.config_root: config_root_kind_check does not list the kinds: %', v_def;
    END IF;
    IF 'gl_posting_profile' = ANY (v_kinds) THEN
        RETURN;
    END IF;
    v_kinds := v_kinds || 'gl_posting_profile'::text;
    ALTER TABLE brant_pol.config_root DROP CONSTRAINT config_root_kind_check;
    EXECUTE 'ALTER TABLE brant_pol.config_root ADD CONSTRAINT config_root_kind_check CHECK (kind IN ('
        || (SELECT pg_catalog.string_agg(pg_catalog.quote_literal(k), ', ' ORDER BY ord) FROM pg_catalog.unnest(v_kinds) WITH ORDINALITY AS u(k, ord))
        || '))';
END
$$;
