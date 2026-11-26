package postgres

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Plugin snapshots of a quote's revisions and the approvals of their findings
// (migrations/trd/000015_trd_plugin_snapshot.sql), loaded with the root after its approvals and
// written in its transaction: a snapshot after the revision it is of, an approval's part after
// the approval. Both are inserted once and never change.

// storedSnapshot is the part of a snapshot document the row's columns do not repeat.
type storedSnapshot struct {
	Policy   quote.PluginPolicy    `json:"policy"`
	Basis    *quote.PluginBasis    `json:"cost_basis"`
	Findings []quote.PluginFinding `json:"findings"`
}

func loadPlugins(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q *quote.Quote) error {
	t, c := string(scope.Tenant), string(scope.Company)
	rows, err := exec.Query(ctx, `SELECT revision, stage, plugin_id, plugin_version, contract_version, manifest_sha256, business_hash,
		verdict, document, snapshot_sha256, recorded_by_kind, recorded_by_id, authority_epoch, recorded_at, root_version
		FROM brant_trd.quote_plugin_snapshot WHERE tenant_id = $1 AND company_id = $2 AND quote_id = $3
		ORDER BY root_version, revision, stage`, t, c, q.ID)
	if err != nil {
		return err
	}
	q.Plugins, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*quote.PluginSnapshot, error) {
		var s quote.PluginSnapshot
		var kind, document string
		if err := row.Scan(&s.Revision, &s.Stage, &s.PluginID, &s.PluginVersion, &s.ContractVersion, &s.ManifestSHA256, &s.BusinessHash,
			&s.Verdict, &document, &s.SHA256, &kind, &s.Recorded.By.ID, &s.Recorded.Epoch, &s.Recorded.At, &s.RootVersion); err != nil {
			return nil, err
		}
		var content storedSnapshot
		if err := json.Unmarshal([]byte(document), &content); err != nil {
			return nil, err
		}
		s.Document, s.Policy, s.Basis, s.Findings = []byte(document), content.Policy, content.Basis, content.Findings
		s.Recorded.By.Kind, s.Recorded.At = kernel.ActorKind(kind), kernel.Instant(s.Recorded.At)
		return &s, nil
	})
	if err != nil {
		return err
	}
	acks, err := exec.Query(ctx, `SELECT approval_id, snapshot_sha256, rule_ids FROM brant_trd.quote_plugin_approval
		WHERE tenant_id = $1 AND company_id = $2 AND quote_id = $3`, t, c, q.ID)
	if err != nil {
		return err
	}
	defer acks.Close()
	for acks.Next() {
		var id string
		var ack quote.PluginAck
		if err := acks.Scan(&id, &ack.SnapshotSHA256, &ack.RuleIDs); err != nil {
			return err
		}
		if a := q.Approval(id); a != nil {
			a.Plugin = &ack
		}
	}
	return acks.Err()
}

func writePlugin(ctx context.Context, exec bentopg.Executor, t, c, id string, s *quote.PluginSnapshot) error {
	_, err := exec.Exec(ctx, `INSERT INTO brant_trd.quote_plugin_snapshot (tenant_id, company_id, quote_id, revision, stage, plugin_id,
		plugin_version, contract_version, manifest_sha256, business_hash, verdict, document, snapshot_sha256, recorded_by_kind,
		recorded_by_id, authority_epoch, recorded_at, root_version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)`,
		t, c, id, s.Revision, s.Stage, s.PluginID, s.PluginVersion, s.ContractVersion, s.ManifestSHA256, s.BusinessHash, s.Verdict,
		string(s.Document), s.SHA256, string(s.Recorded.By.Kind), s.Recorded.By.ID, s.Recorded.Epoch, s.Recorded.At, s.RootVersion)
	return err
}

func writePluginAck(ctx context.Context, exec bentopg.Executor, t, c, id string, a *quote.Approval) error {
	_, err := exec.Exec(ctx, `INSERT INTO brant_trd.quote_plugin_approval (tenant_id, company_id, quote_id, approval_id, revision,
		snapshot_sha256, rule_ids) VALUES ($1, $2, $3, $4, $5, $6, $7)`, t, c, id, a.ID, a.Revision, a.Plugin.SnapshotSHA256, a.Plugin.RuleIDs)
	return err
}
