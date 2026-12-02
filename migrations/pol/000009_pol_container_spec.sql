-- POL (S7-03, apparel design 5.4, APP-D06): the kind container_spec. One configuration is what the
-- company plans a full container load of one type with: container_type (20GP, 40GP or 40HQ), its
-- net volume in CBM and its payload in KG, as decimal strings in the revision's data. The numbers
-- are company configuration, versioned and published like every kind, never constants in code;
-- FUL's packing check names the revision it used (ConfigRef v1) and re-checks it with ConfigGuard v1.
-- Life cycle, ConfigGuard v1 (000002) and ConfigAt v1 (000006) take the kind as an argument and
-- need nothing new. The data is validated by package api and the domain.
--
-- No table is added: config_root and config_revision keep the row level security of 000001 and the
-- grants of deploy/postgres/10_app_grants.sql.
--
-- The kind list of config_root is a CHECK constraint. This file adds its kind to whatever list the
-- constraint holds when it runs, instead of restating the list, so it keeps a kind another
-- migration of the same wave added before it. A later migration that restates the list must name
-- container_spec.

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
    IF v_kinds IS NULL OR pg_catalog.cardinality(v_kinds) < 23 THEN
        RAISE EXCEPTION 'brant_pol.config_root: config_root_kind_check does not list the kinds: %', v_def;
    END IF;
    IF 'container_spec' = ANY (v_kinds) THEN
        RETURN;
    END IF;
    v_kinds := v_kinds || 'container_spec'::text;
    ALTER TABLE brant_pol.config_root DROP CONSTRAINT config_root_kind_check;
    EXECUTE 'ALTER TABLE brant_pol.config_root ADD CONSTRAINT config_root_kind_check CHECK (kind IN ('
        || (SELECT pg_catalog.string_agg(pg_catalog.quote_literal(k), ', ' ORDER BY ord) FROM pg_catalog.unnest(v_kinds) WITH ORDINALITY AS u(k, ord))
        || '))';
END
$$;
