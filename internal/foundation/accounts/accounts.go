// Package accounts answers a person who administers or audits a company who has an account in it, what
// each account may do and since when it holds which role, and which roles there are (S7-06; permission
// auth.read, role templates administrator and compliance). It reads the tables of
// foundation/authorization (brant_auth) and changes nothing: the operator changes grants and roles
// (cmd/brant-admin), and a caller without auth.read reads its own grant (authorization.Own).
//
// These reads belong to no bounded context. They are recorded in an audit trail of the platform's own,
// brant_auth.audit_event (NewLedger), as is the list of the dead letters (foundation/messaging).
package accounts

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

const (
	// CommandList, CommandGet, CommandRoles and CommandAudit are the reads of this package; the audit
	// trail records all but the last by these names.
	CommandList  = "auth.account.list"
	CommandGet   = "auth.account.get"
	CommandRoles = "auth.role.list"
	CommandAudit = "auth.audit"
	// PermissionRead reads the accounts and roles of a company and the platform's audit trail.
	PermissionRead = "auth.read"
)

// Rules are the authorization rules of the reads: people who hold auth.read.
func Rules() []authorization.Rule {
	return []authorization.Rule{authorization.HumanOnly(CommandList, PermissionRead), authorization.HumanOnly(CommandGet, PermissionRead),
		authorization.HumanOnly(CommandRoles, PermissionRead), authorization.HumanOnly(CommandAudit, PermissionRead)}
}

// NewLedger returns the ledger of the platform's own audited reads, under rules, on db, a transaction
// owner of its own. It records in brant_auth.audit_event and runs no command.
func NewLedger(db *bentopg.DB, rules ...authorization.Rule) (*action.Ledger, error) {
	policy, err := authorization.NewPolicy(rules...)
	if err != nil {
		return nil, err
	}
	outbox, err := bentooutbox.NewStore(db)
	if err != nil {
		return nil, err
	}
	return &action.Ledger{DB: db, Schema: "brant_auth", Source: "idp-brant.auth", Authorizer: authorization.Authorizer{Policy: policy},
		Outbox: outbox, Clock: bento.SystemClock{}, ReplayRead: CommandList,
		Visible: func(context.Context, bentopg.Executor, authorization.Decision, string, string) (bool, error) {
			return false, nil
		}}, nil
}

// Directory reads the accounts and roles of the company of the Principal in its context. An account is
// a fact of the company and has no owner, so every reader sees every account.
type Directory struct {
	Ledger *action.Ledger
}

// Kinds and Activity are the values the filters kind and active of a Query may name.
var (
	Kinds    = []string{string(kernel.ActorHuman), string(kernel.ActorAI), string(kernel.ActorSystem)}
	Activity = []string{"true", "false"}
)

// Query asks for a page of accounts: of one kind, active or not (Activity), which hold a role now
// (the code of a template or of a company role), whose ID or name contains Search. After is the Next of the
// page before, Limit 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type Query struct {
	Kind   string
	Active string
	Role   string
	Search string
	After  string
	Limit  int
}

// Validate checks the closed contract. A role no account holds, or that does not exist, keeps nothing.
func (q Query) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.Kind, "/kind", kernel.OneOf(Kinds...)),
		kernel.Filter(q.Active, "/active", kernel.OneOf(Activity...)), kernel.Filter(q.Role, "/role", kernel.ValidIdentifier),
		kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// Account is an actor's grant in the company: whether it is active (an inactive one allows nothing,
// whatever roles and permissions it still states), the part of the company's records the actor sees,
// the roles it holds now, the permissions its commands are checked against, and when the grant last
// changed. Name is what its colleagues call it, empty when the operator gave none; a change of it is no
// change of the grant. The permissions are those its roles gave when they were assigned, or those the operator
// granted without a role; a template a release of the product changes reaches an account when its roles
// are assigned again (brant-admin assign).
type Account struct {
	Actor       kernel.ActorRef
	Name        string
	Active      bool
	DataScope   string `enum:"own,team,company"`
	Team        string
	Roles       []HeldRole
	Permissions []string
	ChangedAt   time.Time
}

// HeldRole is a role an account holds, a template or a company role, and since when.
type HeldRole struct {
	Code  string
	Name  string
	Since time.Time
}

// Page is a page of a Query, most recently changed account first. Next is the After of the following
// page, empty on the last.
type Page struct {
	Accounts []Account
	Next     string
}

const rolesOf = `SELECT a.actor_id, a.role_code, coalesce(r.name, ''), a.assigned_at
	FROM brant_auth.actor_role a
	LEFT JOIN brant_auth.role r ON r.tenant_id = a.tenant_id AND r.company_id = a.company_id AND r.role_code = a.role_code
	WHERE a.tenant_id = $1 AND a.company_id = $2 AND a.actor_id = ANY($3::text[]) AND a.removed_epoch IS NULL
	ORDER BY a.actor_id, a.role_code`

// Accounts returns a page of the company's accounts.
func (d Directory) Accounts(ctx context.Context, q Query) (Page, error) {
	rows, next, err := listquery.Page(ctx, d.Ledger, CommandList, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]Account, error) {
			scope, _ := bento.ScopeFromContext(ctx)
			var w listquery.Where
			w.Scope("g", scope)
			w.Is("g.actor_kind", q.Kind)
			if q.Active != "" {
				w.Add("g.active = " + w.Arg(q.Active == "true"))
			}
			if q.Role != "" {
				w.Add(`EXISTS (SELECT FROM brant_auth.actor_role a WHERE a.tenant_id = g.tenant_id AND a.company_id = g.company_id
					AND a.actor_id = g.actor_id AND a.role_code = ` + w.Arg(q.Role) + ` AND a.removed_epoch IS NULL)`)
			}
			w.Contains(q.Search, "g.actor_id", "g.display_name")
			return load(ctx, exec, scope, &w, sight)
		}, func(a Account) kernel.ListCursor { return kernel.ListCursor{At: a.ChangedAt, ID: a.Actor.ID} })
	return Page{Accounts: rows, Next: next}, err
}

// Account returns the account of actor id in the company as Accounts lists it; NOT_FOUND when the
// company has none.
func (d Directory) Account(ctx context.Context, id string) (Account, error) {
	var out Account
	err := d.Ledger.Read(ctx, CommandGet, id, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		scope, _ := bento.ScopeFromContext(ctx)
		var w listquery.Where
		w.Scope("g", scope)
		w.Add("g.actor_id = " + w.Arg(id))
		found, err := load(ctx, exec, scope, &w, listquery.Sight{Limit: 1})
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		out = found[0]
		return nil
	})
	return out, err
}

// load returns the accounts w keeps that follow the page boundary of sight, with the roles they hold.
func load(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, w *listquery.Where, sight listquery.Sight) ([]Account, error) {
	page, err := listquery.Rows(ctx, exec, w, sight, `g.actor_kind, g.actor_id, coalesce(g.display_name, ''), g.active, g.data_scope, coalesce(g.team_id, ''),
		g.permissions, g.changed_at`, "brant_auth.actor_grant g", "g.changed_at", "g.actor_id", func(row pgx.CollectableRow) (Account, error) {
		var a Account
		err := row.Scan(&a.Actor.Kind, &a.Actor.ID, &a.Name, &a.Active, &a.DataScope, &a.Team, &a.Permissions, listquery.At(&a.ChangedAt))
		return a, err
	})
	if err != nil || len(page) == 0 {
		return page, err
	}
	return page, holdRoles(ctx, exec, scope, page)
}

// holdRoles fills in the roles each of page holds.
func holdRoles(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, page []Account) error {
	ids := make([]string, len(page))
	for i, a := range page {
		ids[i] = a.Actor.ID
	}
	rows, err := exec.Query(ctx, rolesOf, string(scope.Tenant), string(scope.Company), ids)
	if err != nil {
		return err
	}
	var actor string
	var r HeldRole
	_, err = pgx.ForEachRow(rows, []any{&actor, &r.Code, &r.Name, listquery.At(&r.Since)}, func() error {
		if t, ok := authorization.TemplateByCode(r.Code); ok {
			r.Name = t.Name
		}
		i := slices.Index(ids, actor)
		page[i].Roles = append(page[i].Roles, r)
		return nil
	})
	return err
}

// Roles are the roles an account of the company can hold: the product's role templates, the company's
// own roles, each of which merges templates, and the pairs of templates no role and no account may
// hold together (separation of duties, BC-D02).
type Roles struct {
	Templates             []Template
	CompanyRoles          []CompanyRole
	ForbiddenCombinations []ForbiddenCombination
}

// Template is a role template: what one job does and the permissions it gives.
type Template struct {
	Code        string
	Name        string
	Duties      string
	Permissions []string
}

// CompanyRole is a role the company defined: the templates it merges and the permissions they give
// together.
type CompanyRole struct {
	Code        string
	Name        string
	Templates   []string
	Permissions []string
	DefinedAt   time.Time
}

// ForbiddenCombination is a pair of templates that may not be held together, and the rule that says so.
type ForbiddenCombination struct {
	Templates []string
	Rule      string
}

// Roles returns the role templates and the company's roles, each in the order of the codes.
func (d Directory) Roles(ctx context.Context) (Roles, error) {
	var out Roles
	err := d.Ledger.Read(ctx, CommandRoles, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		scope, _ := bento.ScopeFromContext(ctx)
		rows, err := exec.Query(ctx, `SELECT role_code, name, templates, defined_at FROM brant_auth.role
			WHERE tenant_id = $1 AND company_id = $2 ORDER BY role_code`, string(scope.Tenant), string(scope.Company))
		if err != nil {
			return err
		}
		out = Roles{}
		out.CompanyRoles, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (CompanyRole, error) {
			var r CompanyRole
			err := row.Scan(&r.Code, &r.Name, &r.Templates, listquery.At(&r.DefinedAt))
			if err == nil {
				r.Permissions, err = authorization.PermissionsOf(r.Templates)
			}
			return r, err
		})
		return err
	})
	if err != nil {
		return Roles{}, err
	}
	for _, t := range authorization.Templates() {
		out.Templates = append(out.Templates, Template{Code: t.Code, Name: t.Name, Duties: t.Duties, Permissions: slices.Sorted(slices.Values(t.Permissions))})
	}
	slices.SortFunc(out.Templates, func(a, b Template) int { return strings.Compare(a.Code, b.Code) })
	for _, f := range authorization.ForbiddenCombinations() {
		out.ForbiddenCombinations = append(out.ForbiddenCombinations, ForbiddenCombination{Templates: []string{f.A, f.B}, Rule: f.Rule})
	}
	return out, nil
}

// AuditPage returns a page of the platform's audit trail, most recently recorded first.
func (d Directory) AuditPage(ctx context.Context, q kernel.AuditQuery) (kernel.AuditPage, error) {
	return d.Ledger.AuditPage(ctx, CommandAudit, q)
}

// ActiveAgents returns the IDs of the active AI accounts of scope in order, read through exec: those a
// delegation can name. Its caller authorizes and records the read.
func ActiveAgents(ctx context.Context, exec bentopg.Executor, scope kernel.Scope) ([]string, error) {
	rows, err := exec.Query(ctx, `SELECT actor_id FROM brant_auth.actor_grant
		WHERE tenant_id = $1 AND company_id = $2 AND actor_kind = 'ai' AND active ORDER BY actor_id`, string(scope.Tenant), string(scope.Company))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
