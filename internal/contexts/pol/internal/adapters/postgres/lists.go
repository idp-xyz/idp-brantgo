package postgres

import (
	"context"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/config"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ConfigListRow is one configuration of a list: the root, its latest revision's status, its active
// revision and, for a bank account, the content and number of the revision the list shows.
type ConfigListRow struct {
	ID, Status                           string
	RootVersion, LastRevision, ActiveRev int64
	ValidFrom, ValidUntil                *time.Time
	UpdatedAt                            time.Time
	Account                              *config.BankAccount
	AccountRevision                      int64
}

// ListConfigs returns the configurations of kind in the scope, in (updated_at, config_id)
// descending order (index config_root_listing), without locks. search narrows to the IDs that
// contain it; active to the roots with an active revision. Of a bank account it also reads what the
// account is; without parties the revisions that are accounts of a party do not exist.
func ListConfigs(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, kind, search string, active, parties bool, s listquery.Sight) ([]ConfigListRow, error) {
	var w listquery.Where
	w.Scope("r", scope)
	w.Add("r.kind = " + w.Arg(kind))
	if search != "" {
		w.Contains(search, "r.config_id")
	}
	if active {
		w.Add("a.revision IS NOT NULL")
	}
	w.After(s, "r.updated_at", "r.config_id")
	account, columns, join := kind == string(config.KindBankAccount), "", ""
	if account {
		columns, join = ", b.revision, b.data", `CROSS JOIN LATERAL (SELECT b.revision, b.data FROM brant_pol.config_revision b
			WHERE b.tenant_id = r.tenant_id AND b.company_id = r.company_id AND b.kind = r.kind AND b.config_id = r.config_id
				AND (b.data->>'owner_kind' = 'company' OR `+w.Arg(parties)+`)
			ORDER BY b.status = 'active' DESC, b.revision DESC LIMIT 1) b `
	}
	rows, err := exec.Query(ctx, `SELECT r.config_id, r.root_version, r.last_revision, coalesce(v.status, ''), coalesce(a.revision, 0),
		a.valid_from, a.valid_until, r.updated_at`+columns+`
		FROM brant_pol.config_root r
		LEFT JOIN brant_pol.config_revision v ON v.tenant_id = r.tenant_id AND v.company_id = r.company_id AND v.kind = r.kind
			AND v.config_id = r.config_id AND v.revision = r.last_revision
		LEFT JOIN brant_pol.config_revision a ON a.tenant_id = r.tenant_id AND a.company_id = r.company_id AND a.kind = r.kind
			AND a.config_id = r.config_id AND a.status = 'active'
		`+join+`WHERE `+w.SQL()+` ORDER BY r.updated_at DESC, r.config_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ConfigListRow
	for rows.Next() {
		var r ConfigListRow
		var data []byte
		dest := []any{&r.ID, &r.RootVersion, &r.LastRevision, &r.Status, &r.ActiveRev, &r.ValidFrom, &r.ValidUntil, &r.UpdatedAt}
		if account {
			dest = append(dest, &r.AccountRevision, &data)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		if account {
			c := config.Content{Kind: config.KindBankAccount}
			if err := c.DecodeData(data); err != nil {
				return nil, err
			}
			r.Account = c.BankAccount
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
