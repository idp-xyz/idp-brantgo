package executionevidence

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Serve records that a runner serves the caller, the AI agent it acts as, with b in the caller's scope now: b itself
// (PutBundle) and beside it when a runner said so first and last (migrations/ai/000011). A person who creates an AI
// task reads there which bundle to name (ListServed). It says nothing of the runner's deployment: no endpoint, no key.
func (l Ledger) Serve(ctx context.Context, b Bundle) error {
	ref, err := l.PutBundle(ctx, b)
	if err != nil {
		return err
	}
	return l.within(ctx, func(ctx context.Context, exec bentopg.Executor, p identity.Principal) error {
		_, err := exec.Exec(ctx, `INSERT INTO brant_ai.bundle_service AS s (tenant_id, company_id, agent_id, bundle_id, sha256, first_served_at,
			last_served_at) VALUES ($1, $2, $3, $4, $5, $6, $6) ON CONFLICT (tenant_id, company_id, agent_id, bundle_id, sha256)
			DO UPDATE SET last_served_at = EXCLUDED.last_served_at WHERE s.last_served_at < EXCLUDED.last_served_at`, string(p.Scope.Tenant),
			string(p.Scope.Company), p.Actor.ID, ref.BundleID, ref.SHA256, kernel.Instant(l.Clock.Now()))
		return err
	})
}

// ServedQuery asks for a page of the bundles runners served the company with, the one first served last on top. Newest
// keeps of each agent and bundle ID the one served last: what a new task of that agent names. After is the Next of the
// page before, Limit 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type ServedQuery struct {
	Newest bool
	After  string
	Limit  int
}

// Validate checks the closed contract.
func (q ServedQuery) Validate() error { return kernel.CheckList(q.After, q.Limit) }

// ServedPlugin is an industry plugin a bundle's task profile runs with.
type ServedPlugin struct {
	PluginID string
	Version  string
}

// ServedBundle is a bundle a runner served the company with as one of its agents: its ID and hash, as task.create
// takes them, the model it names, its industry plugins (none for the platform's own task profile), when a runner said
// first and last that it serves it, and whether it is the newest: of this agent's bundles of this ID the one served last.
type ServedBundle struct {
	BundleID      string
	SHA256        string
	AgentID       string
	Model         string
	Plugins       []ServedPlugin
	FirstServedAt time.Time
	LastServedAt  time.Time
	Newest        bool
}

// ServedPage is a page of a ServedQuery. Next is the After of the following page, empty on the last.
type ServedPage struct {
	Bundles []ServedBundle
	Next    string
}

const newestServed = `NOT EXISTS (SELECT 1 FROM brant_ai.bundle_service n WHERE (n.tenant_id, n.company_id, n.agent_id, n.bundle_id) =
	(s.tenant_id, s.company_id, s.agent_id, s.bundle_id) AND (n.last_served_at, n.seq) > (s.last_served_at, s.seq))`

// ListServed returns a page of the bundles runners served the caller's company with, read through ledger as command.
func ListServed(ctx context.Context, ledger *action.Ledger, command string, q ServedQuery) (ServedPage, error) {
	type entry struct {
		ServedBundle
		seq string
	}
	rows, next, err := listquery.Page(ctx, ledger, command, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]entry, error) {
			p, err := identity.FromContext(ctx)
			if err != nil {
				return nil, err
			}
			var w listquery.Where
			w.Scope("s", p.Scope)
			if q.Newest {
				w.Add(newestServed)
			}
			return listquery.Rows(ctx, exec, &w, sight, `s.bundle_id, s.sha256, s.agent_id, b.content->'model'->>'model', b.plugins_json::text,
				s.first_served_at, s.last_served_at, `+newestServed+`, s.seq::text`,
				`brant_ai.bundle_service s JOIN brant_ai.execution_bundle b USING (tenant_id, company_id, bundle_id, sha256)`,
				"s.first_served_at", "s.seq::text", func(row pgx.CollectableRow) (entry, error) {
					var e entry
					var plugins string
					if err := row.Scan(&e.BundleID, &e.SHA256, &e.AgentID, &e.Model, &plugins, listquery.At(&e.FirstServedAt),
						listquery.At(&e.LastServedAt), &e.Newest, &e.seq); err != nil {
						return entry{}, err
					}
					var refs []PluginRef
					if err := json.Unmarshal([]byte(plugins), &refs); err != nil {
						return entry{}, err
					}
					for _, r := range refs {
						e.Plugins = append(e.Plugins, ServedPlugin{PluginID: r.ID, Version: r.Version})
					}
					return e, nil
				})
		}, func(e entry) kernel.ListCursor { return kernel.ListCursor{At: e.FirstServedAt, ID: e.seq} })
	if err != nil {
		return ServedPage{}, err
	}
	out := ServedPage{Next: next}
	for _, e := range rows {
		out.Bundles = append(out.Bundles, e.ServedBundle)
	}
	return out, nil
}
