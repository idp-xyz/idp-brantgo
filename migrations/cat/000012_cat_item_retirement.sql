-- CAT: a style can be retired (item.retire; apparel plugin design 5.1, NB-08).
--
-- A retired style is closed for new business and never changes again. Its confirmed revision stays
-- what it was: a quote frozen on it, and the order, inspection, packing and shipment that follow,
-- read the revision they bound. What ends is that the style holds SKUs: SkuStyleProfile v1 does not
-- count it any more, so its SKUs belong on documents of the generic profile again unless another
-- style in use holds them.

ALTER TABLE brant_cat.item
    ADD COLUMN retired_by_kind     text,
    ADD COLUMN retired_by_id       text,
    ADD COLUMN retire_epoch        bigint,
    ADD COLUMN retired_at          timestamptz,
    ADD COLUMN retire_reason       text,
    ADD COLUMN retire_evidence_ids text[],
    ADD CONSTRAINT item_retirement CHECK (
        (retired_at IS NULL AND retired_by_kind IS NULL AND retired_by_id IS NULL AND retire_epoch IS NULL
            AND retire_reason IS NULL AND retire_evidence_ids IS NULL)
        OR (retired_at IS NOT NULL AND retired_by_kind IS NOT NULL AND retired_by_kind = 'human' AND retired_by_id IS NOT NULL
            AND retire_epoch IS NOT NULL AND retire_epoch > 0
            AND retire_reason IS NOT NULL AND char_length(retire_reason) BETWEEN 1 AND 1000
            AND retire_evidence_ids IS NOT NULL AND cardinality(retire_evidence_ids) BETWEEN 1 AND 200));

-- As in 000005, and a retired style is final. Every command that writes a revision of a style
-- writes its root, so none of them touches a retired style's revisions either.
CREATE OR REPLACE FUNCTION brant_cat.guard_item() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_cat.item: styles are never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.retired_at IS NOT NULL THEN
        RAISE EXCEPTION 'brant_cat.item: a retired style never changes' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF (NEW.tenant_id, NEW.company_id, NEW.item_id, NEW.document_profile, NEW.style_code, NEW.owner_actor_id, NEW.owner_team_id, NEW.created_at)
            IS DISTINCT FROM
       (OLD.tenant_id, OLD.company_id, OLD.item_id, OLD.document_profile, OLD.style_code, OLD.owner_actor_id, OLD.owner_team_id, OLD.created_at)
        OR NEW.root_version <= OLD.root_version OR NEW.last_revision < OLD.last_revision OR NEW.current_revision < OLD.current_revision THEN
        RAISE EXCEPTION 'brant_cat.item: identity, profile and style code are fixed; versions only grow'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;

-- SkuStyleProfile v1 (000009) counts the styles in use only, and says apart how many retired styles
-- held the SKU in the confirmed revision they were retired with: a caller that refuses the SKU can
-- say why, and sample.save_draft opens no approval for it. The answer grows by one column at the
-- end, so a caller that names the earlier columns is unchanged; the return type grows, so the
-- function is dropped and created again, as 000008 did for SampleGuard v1. It still takes no lock
-- and applies no data scope. The grant is in deploy/postgres/10_app_grants.sql.
DROP FUNCTION brant_cat.sku_style_profile_v1(text[]);

CREATE FUNCTION brant_cat.sku_style_profile_v1(p_sku_ids text[])
    RETURNS TABLE (sku_id text, apparel_styles bigint, other_styles bigint, retired_styles bigint)
    LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_tenant  text := pg_catalog.current_setting('app.tenant_id', true);
    v_company text := pg_catalog.current_setting('app.company_id', true);
BEGIN
    IF p_sku_ids IS NULL THEN
        RAISE EXCEPTION 'brant_cat.sku_style_profile_v1: sku_ids is required' USING ERRCODE = 'null_value_not_allowed';
    END IF;
    RETURN QUERY
    SELECT a.id,
           count(DISTINCT i.item_id) FILTER (WHERE i.retired_at IS NULL AND i.document_profile = 'apparel'),
           count(DISTINCT i.item_id) FILTER (WHERE i.retired_at IS NULL AND i.document_profile <> 'apparel'),
           count(DISTINCT i.item_id) FILTER (WHERE i.retired_at IS NOT NULL)
    FROM (SELECT DISTINCT u.id FROM pg_catalog.unnest(p_sku_ids) AS u(id) WHERE u.id IS NOT NULL) a
    LEFT JOIN brant_cat.item_sku_variant v
        ON v.tenant_id = v_tenant AND v.company_id = v_company AND v.sku_id = a.id
    LEFT JOIN brant_cat.item_revision r
        ON r.tenant_id = v.tenant_id AND r.company_id = v.company_id AND r.item_id = v.item_id AND r.revision = v.revision
       AND r.status = 'confirmed'
    LEFT JOIN brant_cat.item i
        ON i.tenant_id = r.tenant_id AND i.company_id = r.company_id AND i.item_id = r.item_id AND i.current_revision = r.revision
    GROUP BY a.id
    ORDER BY a.id;
END
$$;

REVOKE ALL ON FUNCTION brant_cat.sku_style_profile_v1(text[]) FROM PUBLIC;

-- StyleRetired v1: whether style p_item_id is retired; NULL when the company has no such style. CST
-- asks it with its own executor, inside its own transaction after its own root is locked, before it
-- saves or verifies a cost BOM of the style. Like SkuStyleProfile v1 it takes no lock and applies no
-- data scope: a BOM saved while the style is being retired is one saved before, and no estimate
-- reads a retired style.
CREATE FUNCTION brant_cat.style_retired_v1(p_item_id text) RETURNS boolean
    LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF p_item_id IS NULL THEN
        RAISE EXCEPTION 'brant_cat.style_retired_v1: item_id is required' USING ERRCODE = 'null_value_not_allowed';
    END IF;
    RETURN (SELECT i.retired_at IS NOT NULL
            FROM brant_cat.item i
            WHERE i.tenant_id = pg_catalog.current_setting('app.tenant_id', true)
              AND i.company_id = pg_catalog.current_setting('app.company_id', true)
              AND i.item_id = p_item_id);
END
$$;

REVOKE ALL ON FUNCTION brant_cat.style_retired_v1(text) FROM PUBLIC;
