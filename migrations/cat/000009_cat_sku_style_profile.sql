-- CAT: SkuStyleProfile v1 — whether a SKU is a cell of an apparel style (WBS S7-03 unit C; apparel
-- plugin design 5.1 rule 1, ADR-BR-EXT-003).
--
-- A document carries one document profile and every line inherits it. A line of an apparel document
-- whose SKU is no cell of a confirmed apparel style, and a line of a generic document whose SKU is a
-- cell of one, mixes profiles inside the document: the first cannot be costed or validated as
-- apparel, the second sells an apparel style's SKU without the sample approval, the cost BOM and
-- the validation an apparel document gets. INQ (rfq.save_draft, rfq.confirm_scope) and TRD (the
-- freeze and the activation of a generic quote) ask this function with their own executor, inside
-- their own transaction after their own root is locked, and refuse such a line with
-- DOCUMENT_PROFILE_MISMATCH.
--
-- For each SKU asked it answers one row: how many styles hold the SKU as a cell of their current
-- confirmed revision, apart by profile (apparel_styles, other_styles). A SKU in no style answers
-- 0 and 0, and so does one that does not exist: whether the SKU exists is SkuRef's and SkuGuard's
-- to say. Like TRD's order_profile_v1 it takes no lock and applies no data scope: whether a SKU is
-- apparel must not depend on who asks — a caller whose data scope does not reach the style must
-- not be able to sell its SKUs on a generic document for that reason. A style confirmed while the
-- asking transaction runs is not seen by it; the quote's freeze asks again.
--
-- SECURITY DEFINER, fixed search_path, qualified names; FORCE ROW LEVEL SECURITY still confines the
-- rows to app.tenant_id and app.company_id, and the predicates repeat it. brant_app alone may
-- execute it (deploy/postgres/10_app_grants.sql).
CREATE FUNCTION brant_cat.sku_style_profile_v1(p_sku_ids text[])
    RETURNS TABLE (sku_id text, apparel_styles bigint, other_styles bigint)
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
           count(DISTINCT i.item_id) FILTER (WHERE i.document_profile = 'apparel'),
           count(DISTINCT i.item_id) FILTER (WHERE i.document_profile <> 'apparel')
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
