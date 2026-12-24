package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/cst/api"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/domain/measurement"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/domain/scenario"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Members of stored content the lists narrow by and state. The indexes of 000008 are on exactly
// the first two expressions, for alias v or r of costing_context_revision and s of cost_scenario.
const (
	latestRfq       = `(v.data #>> '{rfq_ref,id}')`
	revisionRfq     = `(r.data #>> '{rfq_ref,id}')`
	scenarioContext = `(s.data #>> '{context_ref,context_id}')`
	// What an industry scenario states besides: how the garment is sourced and the cost BOM
	// revision it cites, with how many it cites for further styles. A generic scenario states none.
	scenarioSourcing = `coalesce(s.data ->> 'sourcing_mode', ''), coalesce(s.data #>> '{cost_bom_ref,bom_id}', ''),
		coalesce((s.data #>> '{cost_bom_ref,revision}')::bigint, 0),
		CASE WHEN jsonb_typeof(s.data -> 'further_cost_bom_refs') = 'array' THEN jsonb_array_length(s.data -> 'further_cost_bom_refs') ELSE 0 END`
)

// ContextListRow is one costing context of a list: the root and its latest revision.
type ContextListRow struct {
	ID, Status, RfqID, Kind, OwnerActor       string
	RootVersion, LastRevision, ActiveRevision int64
	Lines                                     int
	UpdatedAt                                 time.Time
}

// ListContexts returns the costing contexts of the scope the caller sees, in (updated_at,
// context_id) descending order (index costing_context_listing), without locks. rfq and status
// narrow by the latest revision when not empty. The revisions are joined to the roots the caller
// sees and never decide which roots those are: the joins of this file are outer joins.
func ListContexts(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, rfq, status string, s listquery.Sight) ([]ContextListRow, error) {
	var w listquery.Where
	w.Scope("c", scope)
	if rfq != "" {
		w.Add(latestRfq + " = " + w.Arg(rfq))
	}
	if status != "" {
		w.Add("v.status = " + w.Arg(status))
	}
	w.Sees(s, "c.owner_actor_id", "c.owner_team_id")
	w.After(s, "c.updated_at", "c.context_id")
	rows, err := exec.Query(ctx, `SELECT c.context_id, c.root_version, c.last_revision, coalesce(v.status, ''),
		coalesce((SELECT a.revision FROM brant_cst.costing_context_revision a WHERE a.tenant_id = c.tenant_id AND a.company_id = c.company_id
			AND a.context_id = c.context_id AND a.status = 'active'), 0),
		coalesce(`+latestRfq+`, ''), coalesce(v.data ->> 'context_kind', ''),
		CASE WHEN jsonb_typeof(v.data -> 'lines') = 'array' THEN jsonb_array_length(v.data -> 'lines') ELSE 0 END, c.owner_actor_id, c.updated_at
		FROM brant_cst.costing_context c
		LEFT JOIN brant_cst.costing_context_revision v ON v.tenant_id = c.tenant_id AND v.company_id = c.company_id
			AND v.context_id = c.context_id AND v.revision = c.last_revision
		WHERE `+w.SQL()+` ORDER BY c.updated_at DESC, c.context_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ContextListRow, error) {
		var r ContextListRow
		return r, row.Scan(&r.ID, &r.RootVersion, &r.LastRevision, &r.Status, &r.ActiveRevision, &r.RfqID, &r.Kind, &r.Lines, &r.OwnerActor, &r.UpdatedAt)
	})
}

// ScenarioListRow is one cost scenario of a list.
type ScenarioListRow struct {
	ID, Status, ContextID, RfqID, SourcingMode, BomID, SnapshotID, OwnerActor string
	RootVersion, ContextRevision, LastEvaluation, BomRevision                 int64
	FurtherBoms                                                               int
	UpdatedAt                                                                 time.Time
}

// ListScenarios returns the cost scenarios of the scope the caller sees, in (updated_at,
// scenario_id) descending order (index cost_scenario_listing), without locks. The costing context
// revision a scenario names is joined only when the caller sees that costing context, as
// costing_context.get decides it: otherwise the scenario has no RFQ here, in the entry and for
// the rfq filter alike. contextID, rfq and status narrow when not empty.
func ListScenarios(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, contextID, rfq, status string, s listquery.Sight) ([]ScenarioListRow, error) {
	var w listquery.Where
	w.Scope("s", scope)
	seen := ""
	if c := w.SeesClause(s, "c.owner_actor_id", "c.owner_team_id"); c != "" {
		seen = " AND " + c
	}
	if contextID != "" {
		w.Add(scenarioContext + " = " + w.Arg(contextID))
	}
	if rfq != "" {
		w.Add(revisionRfq + " = " + w.Arg(rfq))
	}
	if status != "" {
		w.Add("s.status = " + w.Arg(status))
	}
	w.Sees(s, "s.owner_actor_id", "s.owner_team_id")
	w.After(s, "s.updated_at", "s.scenario_id")
	rows, err := exec.Query(ctx, `SELECT s.scenario_id, s.root_version, s.status, coalesce(`+scenarioContext+`, ''),
		coalesce((s.data #>> '{context_ref,revision}')::bigint, 0), `+scenarioSourcing+`, coalesce(`+revisionRfq+`, ''), s.last_evaluation,
		coalesce((SELECT p.snapshot_id FROM brant_cst.cost_snapshot p WHERE p.tenant_id = s.tenant_id AND p.company_id = s.company_id
			AND p.scenario_id = s.scenario_id), ''), s.owner_actor_id, s.updated_at
		FROM brant_cst.cost_scenario s
		LEFT JOIN brant_cst.costing_context c ON c.tenant_id = s.tenant_id AND c.company_id = s.company_id
			AND c.context_id = `+scenarioContext+seen+`
		LEFT JOIN brant_cst.costing_context_revision r ON r.tenant_id = c.tenant_id AND r.company_id = c.company_id
			AND r.context_id = c.context_id AND r.revision = (s.data #>> '{context_ref,revision}')::bigint
		WHERE `+w.SQL()+` ORDER BY s.updated_at DESC, s.scenario_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ScenarioListRow, error) {
		var r ScenarioListRow
		return r, row.Scan(&r.ID, &r.RootVersion, &r.Status, &r.ContextID, &r.ContextRevision, &r.SourcingMode, &r.BomID, &r.BomRevision, &r.FurtherBoms,
			&r.RfqID, &r.LastEvaluation, &r.SnapshotID, &r.OwnerActor, &r.UpdatedAt)
	})
}

// SnapshotListRow is one cost snapshot of a list, without its document or component graph.
type SnapshotListRow struct {
	ID, ScenarioID, EvaluationID, ContextID, RfqID, ResultHash, Currency, TotalMinor string
	SourcingMode, BomID, Supersedes, SupersededBy, FrozenBy, OwnerActor              string
	ContextRevision, RfqRowVersion, BomRevision                                      int64
	FurtherBoms                                                                      int
	FrozenAt                                                                         time.Time
}

// ListSnapshots returns the cost snapshots of the scope the caller sees, in (frozen_at,
// snapshot_id) descending order (index cost_snapshot_listing), without locks: a snapshot never
// changes. A snapshot has the owner of its scenario, so the scenario it froze is read with it. The
// RFQ is the one its frozen costing context revision names, joined only when the caller sees that
// costing context, as in ListScenarios: otherwise the snapshot has no RFQ here, in the row and for
// the rfq filter alike. rfq and scenario narrow when not empty. What of a row its caller may read
// is the application's to decide (cost_snapshot.get re-checks every input of the evaluation).
func ListSnapshots(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, rfq, scenario string, s listquery.Sight) ([]SnapshotListRow, error) {
	var w listquery.Where
	w.Scope("p", scope)
	seen := ""
	if c := w.SeesClause(s, "c.owner_actor_id", "c.owner_team_id"); c != "" {
		seen = " AND " + c
	}
	if rfq != "" {
		w.Add(revisionRfq + " = " + w.Arg(rfq))
	}
	if scenario != "" {
		w.Add("p.scenario_id = " + w.Arg(scenario))
	}
	w.Sees(s, "p.owner_actor_id", "p.owner_team_id")
	w.After(s, "p.frozen_at", "p.snapshot_id")
	rows, err := exec.Query(ctx, `SELECT p.snapshot_id, p.scenario_id, p.evaluation_id, p.context_id, p.context_revision,
		coalesce(`+revisionRfq+`, ''), coalesce(r.rfq_row_version, 0), p.result_hash, p.currency, p.total_minor::text, `+scenarioSourcing+`,
		coalesce(p.supersedes_snapshot_id, ''),
		coalesce((SELECT n.snapshot_id FROM brant_cst.cost_snapshot n WHERE n.tenant_id = p.tenant_id AND n.company_id = p.company_id
			AND n.supersedes_snapshot_id = p.snapshot_id), ''), p.frozen_by_id, p.owner_actor_id, p.frozen_at
		FROM brant_cst.cost_snapshot p
		LEFT JOIN brant_cst.costing_context c ON c.tenant_id = p.tenant_id AND c.company_id = p.company_id
			AND c.context_id = p.context_id`+seen+`
		LEFT JOIN brant_cst.costing_context_revision r ON r.tenant_id = c.tenant_id AND r.company_id = c.company_id
			AND r.context_id = c.context_id AND r.revision = p.context_revision
		JOIN brant_cst.cost_scenario s ON s.tenant_id = p.tenant_id AND s.company_id = p.company_id AND s.scenario_id = p.scenario_id
		WHERE `+w.SQL()+` ORDER BY p.frozen_at DESC, p.snapshot_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (SnapshotListRow, error) {
		var r SnapshotListRow
		return r, row.Scan(&r.ID, &r.ScenarioID, &r.EvaluationID, &r.ContextID, &r.ContextRevision, &r.RfqID, &r.RfqRowVersion, &r.ResultHash,
			&r.Currency, &r.TotalMinor, &r.SourcingMode, &r.BomID, &r.BomRevision, &r.FurtherBoms, &r.Supersedes, &r.SupersededBy,
			&r.FrozenBy, &r.OwnerActor, &r.FrozenAt)
	})
}

// SnapshotInputs returns, for each of the snapshots ids, the inputs its frozen evaluation bound:
// what cost_snapshot.get re-checks before it shows the snapshot (LoadEvaluation's Inputs, read
// from the same normalized input, without the result document).
func SnapshotInputs(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ids []string) (map[string][]scenario.BoundInput, error) {
	out := map[string][]scenario.BoundInput{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := exec.Query(ctx, `SELECT p.snapshot_id, e.normalized_input FROM brant_cst.cost_snapshot p
		JOIN brant_cst.cost_evaluation e ON e.tenant_id = p.tenant_id AND e.company_id = p.company_id AND e.evaluation_id = p.evaluation_id
		WHERE p.tenant_id = $1 AND p.company_id = $2 AND p.snapshot_id = ANY($3)`, string(scope.Tenant), string(scope.Company), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, input string
		if err := rows.Scan(&id, &input); err != nil {
			return nil, err
		}
		var ni scenario.NormalizedInput
		if err := json.Unmarshal([]byte(input), &ni); err != nil {
			return nil, err
		}
		out[id] = ni.Inputs
	}
	return out, rows.Err()
}

// BOMListRow is one cost BOM of a list: its root.
type BOMListRow struct {
	ID, Status, Profile, BaseSize, ItemID, SkuID, OwnerActor string
	SpecRevision, RootVersion, ActiveRevision, LastRevision  int64
	UpdatedAt                                                time.Time
}

// ListBOMs returns the cost BOMs of the scope the caller sees, in (updated_at, bom_id) descending
// order (index cost_bom_listing), without locks. status, item, sku and profile narrow when not
// empty; search matches the ID.
func ListBOMs(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, status, item, sku, profile, search string, s listquery.Sight) ([]BOMListRow, error) {
	var w listquery.Where
	w.Scope("", scope)
	if status != "" {
		w.Add("status = " + w.Arg(status))
	}
	if item != "" {
		w.Add("item_id = " + w.Arg(item))
	}
	if sku != "" {
		w.Add("sku_id = " + w.Arg(sku))
	}
	if profile != "" {
		w.Add("document_profile = " + w.Arg(profile))
	}
	if search != "" {
		w.Contains(search, "bom_id")
	}
	w.Sees(s, "owner_actor_id", "owner_team_id")
	w.After(s, "updated_at", "bom_id")
	rows, err := exec.Query(ctx, `SELECT bom_id, status, document_profile, base_size_code, coalesce(item_id, ''), coalesce(sku_id, ''),
		coalesce(spec_revision, 0), root_version, coalesce(active_revision, 0), last_revision, owner_actor_id, updated_at
		FROM brant_cst.cost_bom WHERE `+w.SQL()+` ORDER BY updated_at DESC, bom_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (BOMListRow, error) {
		var r BOMListRow
		return r, row.Scan(&r.ID, &r.Status, &r.Profile, &r.BaseSize, &r.ItemID, &r.SkuID, &r.SpecRevision, &r.RootVersion, &r.ActiveRevision,
			&r.LastRevision, &r.OwnerActor, &r.UpdatedAt)
	})
}

// SubstitutionListRow is one substitution of a list with its cost BOM's style or SKU.
type SubstitutionListRow struct {
	SubstitutionRecord
	ItemID, SkuID string
}

// ListSubstitutions returns the substitutions requested of the cost BOMs of the scope the caller sees,
// in (requested_at, substitution_id) descending order, without locks. status and bom narrow when not
// empty (the BOM by cost_bom_substitution_bom, 000005).
func ListSubstitutions(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, status, bom string, s listquery.Sight) ([]SubstitutionListRow, error) {
	var w listquery.Where
	w.Scope("x", scope)
	if status != "" {
		w.Add("x.status = " + w.Arg(status))
	}
	if bom != "" {
		w.Add("x.bom_id = " + w.Arg(bom))
	}
	w.Sees(s, "b.owner_actor_id", "b.owner_team_id")
	w.After(s, "x.requested_at", "x.substitution_id")
	rows, err := exec.Query(ctx, `SELECT `+substitutionColumns+`, item_id, sku_id FROM (
		SELECT x.*, coalesce(b.item_id, '') AS item_id, coalesce(b.sku_id, '') AS sku_id FROM brant_cst.cost_bom_substitution x
		JOIN brant_cst.cost_bom b ON b.tenant_id = x.tenant_id AND b.company_id = x.company_id AND b.bom_id = x.bom_id
		WHERE `+w.SQL()+` ORDER BY x.requested_at DESC, x.substitution_id DESC LIMIT `+w.Arg(s.Limit)+`) page
		ORDER BY requested_at DESC, substitution_id DESC`, w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (SubstitutionListRow, error) {
		var r SubstitutionListRow
		var err error
		r.SubstitutionRecord, err = scanSubstitution(row, &r.ItemID, &r.SkuID)
		return r, err
	})
}

// ListMeasurements returns the measurements of the scope the caller sees, in (updated_at, measurement_id) descending
// order (index measurement_listing), without locks. The filters narrow by the latest revision, whose totals are those
// of the calculation rules (rules.Measurement).
func ListMeasurements(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.MeasurementListQuery, s listquery.Sight) ([]api.MeasurementSummary, error) {
	var w listquery.Where
	w.Scope("m", scope)
	w.Is("v.status", q.Status)
	w.Is("v.kind", q.Kind)
	if q.LineID != "" {
		w.Add(w.Arg(q.LineID) + " = ANY (v.line_ids)")
	}
	w.Contains(q.Search, "m.measurement_id")
	w.Sees(s, "m.owner_actor_id", "m.owner_team_id")
	return listquery.Rows(ctx, exec, &w, s, `m.measurement_id, m.root_version, m.last_revision, v.status,
		coalesce((SELECT a.revision FROM brant_cst.measurement_revision a WHERE a.tenant_id = m.tenant_id AND a.company_id = m.company_id
			AND a.measurement_id = m.measurement_id AND a.status = 'active'), 0), v.kind, v.observed_at, v.line_ids, v.data, v.recorded_by_kind,
		v.recorded_by_id, v.recorded_at, m.owner_actor_id, m.updated_at`,
		`brant_cst.measurement m JOIN brant_cst.measurement_revision v ON v.tenant_id = m.tenant_id AND v.company_id = m.company_id
			AND v.measurement_id = m.measurement_id AND v.revision = m.last_revision`, "m.updated_at", "m.measurement_id",
		func(row pgx.CollectableRow) (api.MeasurementSummary, error) {
			var x api.MeasurementSummary
			var data []byte
			if err := row.Scan(&x.MeasurementID, &x.RootVersion, &x.LastRevision, &x.Status, &x.ActiveRevision, &x.Kind, listquery.At(&x.ObservedAt),
				&x.LineIDs, &data, &x.RecordedBy.Kind, &x.RecordedBy.ID, listquery.At(&x.RecordedAt), &x.OwnerActorID, listquery.At(&x.UpdatedAt)); err != nil {
				return x, err
			}
			var d measurement.Data
			if err := json.Unmarshal(data, &d); err != nil {
				return x, err
			}
			m, err := d.Rules("/data")
			for _, p := range m.Packages {
				x.Packages += p.Count
			}
			x.VolumeM3, x.GrossKG = m.Volume().String(), m.GrossKG().String()
			return x, err
		})
}

// ListAttestations returns the source attestations of the scope the caller sees, in (attested_at, attestation_id)
// descending order (index source_attestation_listing), without locks: an attestation belongs to who recorded it.
func ListAttestations(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.AttestationListQuery, s listquery.Sight) ([]api.AttestationSummary, error) {
	var w listquery.Where
	w.Scope("", scope)
	w.Is("source_id", q.SourceID)
	w.Is("verdict", q.Verdict)
	w.Sees(s, "attested_by_id", "owner_team_id")
	return listquery.Rows(ctx, exec, &w, s, `attestation_id, source_id, verdict, reason, attested_by_kind, attested_by_id, attested_at`,
		`brant_cst.source_attestation`, "attested_at", "attestation_id", func(row pgx.CollectableRow) (api.AttestationSummary, error) {
			var a api.AttestationSummary
			err := row.Scan(&a.AttestationID, &a.SourceID, &a.Verdict, &a.Reason, &a.AttestedBy.Kind, &a.AttestedBy.ID, listquery.At(&a.AttestedAt))
			return a, err
		})
}
