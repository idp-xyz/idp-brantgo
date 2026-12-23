// Package tenantexit takes a tenant out of Brant (WBS S8-04): it closes the tenant, exports everything the database holds
// of it, checks an export and erases the tenant. brant-admin tenant is its command, ops/runbook-tenant-exit.md the order in
// which people use it.
//
//	Close         ends the tenant's grants and waits until its events are published     close.go
//	Reopen        gives the grants back, until the erasure begins                       close.go
//	Export        writes every row and file of the tenant into a directory              export.go
//	Verify        checks an export by itself                                            verify.go
//	Compare       checks an export against the database and records it for the erasure  verify.go
//	Erase         deletes every row of a closed tenant whose export was compared        erase.go
//
// All of it runs as the owner role of the schemas (brant_migrator) on one connection: row security is forced on that role
// too, so it works in one company at a time, and only the owner can suspend the triggers that forbid deletion. The tables
// come from the catalogue of the database (catalog.go), never from a list.
package tenantexit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-brant/internal/foundation/database"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Exit works on the exits of tenants. It is one connection and not safe for concurrent use.
type Exit struct {
	conn *pgx.Conn
	say  func(format string, args ...any)
}

// Open connects as the owner role of the schemas and refuses any other: the application role may not delete, and a
// superuser or a role that bypasses row security would not notice a condition that is missing. say is told what happens.
func Open(ctx context.Context, dsn string, say func(format string, args ...any)) (*Exit, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.RuntimeParams["application_name"] = "brant-admin tenant"
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	x := &Exit{conn: conn, say: say}
	if err = x.check(ctx); err != nil {
		return nil, errors.Join(err, conn.Close(ctx))
	}
	return x, nil
}

// Disconnect ends the connection, and with it every lock.
func (x *Exit) Disconnect(ctx context.Context) { _ = x.conn.Close(ctx) }

func (x *Exit) check(ctx context.Context) error {
	if err := database.CheckServer(ctx, x.conn); err != nil {
		return err
	}
	var role string
	var unbound, owner bool
	err := x.conn.QueryRow(ctx, `SELECT r.rolname, r.rolsuper OR r.rolbypassrls, coalesce(c.relowner = r.oid, false)
		FROM pg_catalog.pg_roles r LEFT JOIN pg_catalog.pg_class c ON c.oid = to_regclass('brant_auth.tenant_exit')
		WHERE r.rolname = current_user`).Scan(&role, &unbound, &owner)
	if err != nil {
		return err
	}
	if unbound || !owner {
		return fmt.Errorf("role %s is not the owner of a migrated Brant database that row security binds: use %s", role, database.MigratorRole)
	}
	_, err = x.conn.Exec(ctx, `SELECT set_config('statement_timeout', '0', false), set_config('lock_timeout', '0', false)`)
	return err
}

// The states of an exit (migrations/auth, brant_auth.tenant_exit).
const (
	Closing  = "closing"
	Closed   = "closed"
	Reopened = "reopened"
	Erasing  = "erasing"
	Erased   = "erased"
)

// Record is the record of an exit, a row of brant_auth.tenant_exit. As JSON it is what brant-admin tenant status prints and
// what Erase repeats an erasure from after a restore.
type Record struct {
	Tenant         string           `json:"tenant"`
	ClosingAt      time.Time        `json:"closing_at"`
	State          string           `json:"state"`
	ClosedBy       string           `json:"closed_by"`
	CloseReason    string           `json:"close_reason"`
	WaitingDays    int              `json:"waiting_days"`
	Epochs         map[string]int64 `json:"epochs"`
	ClosedAt       *time.Time       `json:"closed_at"`
	ErasableFrom   *time.Time       `json:"erasable_from"`
	LeftOpen       map[string]int64 `json:"left_open"`
	ManifestSHA256 *string          `json:"manifest_sha256"`
	ExportedRows   map[string]int64 `json:"exported_rows"`
	VerifiedAt     *time.Time       `json:"verified_at"`
	VerifiedBy     *string          `json:"verified_by"`
	ReopenedAt     *time.Time       `json:"reopened_at"`
	ReopenedBy     *string          `json:"reopened_by"`
	ReopenReason   *string          `json:"reopen_reason"`
	ErasingAt      *time.Time       `json:"erasing_at"`
	ErasedBy       *string          `json:"erased_by"`
	EraseReason    *string          `json:"erase_reason"`
	ErasedRows     map[string]int64 `json:"erased_rows"`
	ErasedAt       *time.Time       `json:"erased_at"`
}

// Status returns the tenant's latest exit, nil when it never had one.
func (x *Exit) Status(ctx context.Context, tenant string) (*Record, error) {
	if !kernel.ValidIdentifier(tenant) {
		return nil, fmt.Errorf("%q is not a tenant ID", tenant)
	}
	var raw []byte
	err := x.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT to_jsonb(e) FROM brant_auth.tenant_exit e WHERE tenant = $1 ORDER BY closing_at DESC LIMIT 1`,
			tenant).Scan(&raw)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r Record
	if err = json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// asTenant runs fn in a transaction that sees the tenant's exit records and, once enter has named a company, its rows.
func (x *Exit) asTenant(ctx context.Context, tenant string, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, x.conn, func(tx pgx.Tx) error {
		if err := enter(ctx, tx, kernel.Scope{Tenant: kernel.TenantID(tenant)}); err != nil {
			return err
		}
		return fn(tx)
	})
}

// enter binds the transaction to one company of the tenant.
func enter(ctx context.Context, tx pgx.Tx, scope kernel.Scope) error {
	_, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('app.company_id', $2, true)`,
		string(scope.Tenant), string(scope.Company))
	return err
}

// hold keeps other commands off the tenant until the connection ends: closing, reopening, recording and erasing exclude
// everything, exports only those.
func (x *Exit) hold(ctx context.Context, tenant string, shared bool) error {
	lock := `SELECT pg_try_advisory_lock(hashtextextended('brant tenant exit ' || $1, 0))`
	if shared {
		lock = `SELECT pg_try_advisory_lock_shared(hashtextextended('brant tenant exit ' || $1, 0))`
	}
	var held bool
	if err := x.conn.QueryRow(ctx, lock, tenant).Scan(&held); err != nil {
		return err
	}
	if !held {
		return fmt.Errorf("another brant-admin tenant command is at work on %s: wait until it has ended", tenant)
	}
	return nil
}

// A lock is asked for shorter than PostgreSQL's deadlock_timeout (1 s): whoever waits behind the request waits no longer
// than that, and no session of another tenant is ever chosen as the victim of a deadlock with this one. The request is
// repeated until the lock was free, for patience at the most.
const (
	lockWait = 300 * time.Millisecond
	patience = 10 * time.Minute
)

// locking runs fn in a transaction whose lock requests end after lockWait, again and again while something is in use.
func (x *Exit) locking(ctx context.Context, tenant, what string, fn func(pgx.Tx) error) error {
	for started, told := time.Now(), false; ; {
		err := x.asTenant(ctx, tenant, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT set_config('lock_timeout', $1, true)`, fmt.Sprint(lockWait.Milliseconds())); err != nil {
				return err
			}
			return fn(tx)
		})
		switch sqlState(err) {
		case "55P03", "57014", "40P01": // lock_not_available, query_canceled (statement_timeout), deadlock_detected
		default:
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Since(started) > patience {
			return fmt.Errorf("%s was in use for %s, nothing of it was changed: run the command again: %w", what, patience, err)
		}
		if !told {
			x.say("waiting for %s: other transactions use it", what)
			told = true
		}
		if err = pause(ctx, 500*time.Millisecond); err != nil {
			return err
		}
	}
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func sqlState(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code
	}
	return ""
}

// companiesIn returns the companies of tenant that have rows in t. A policy shows one company and is forced on the owner as
// well; the owner lifts the force in a transaction that rolls back. Nobody else ever sees the table without it, and the
// table is locked for the milliseconds of one index lookup per company.
func (x *Exit) companiesIn(ctx context.Context, t table, tenant string) (found []string, err error) {
	if by, ok := byScope[t.Name]; ok {
		return x.collect(ctx, x.conn, by.companies, tenant)
	}
	rollback := errors.New("rollback")
	err = x.locking(ctx, tenant, t.Name, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `ALTER TABLE `+t.sql()+` NO FORCE ROW LEVEL SECURITY`); err != nil {
			return err
		}
		var err error
		if found, err = x.collect(ctx, tx, `WITH RECURSIVE c(company_id) AS (
				(SELECT company_id FROM `+t.sql()+` WHERE tenant_id = $1 ORDER BY company_id LIMIT 1)
				UNION ALL
				SELECT (SELECT t.company_id FROM `+t.sql()+` t WHERE t.tenant_id = $1 AND t.company_id > c.company_id
					ORDER BY t.company_id LIMIT 1) FROM c WHERE c.company_id IS NOT NULL
			) SELECT company_id FROM c WHERE company_id IS NOT NULL`, tenant); err != nil {
			return err
		}
		return rollback
	})
	if errors.Is(err, rollback) {
		err = nil
	}
	if state := sqlState(err); state == "42P01" || state == "3F000" {
		return nil, nil // the table was dropped since the catalogue was read
	}
	return found, err
}

func (x *Exit) collect(ctx context.Context, q querier, sql string, args ...any) ([]string, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// spread asks every table which companies of tenant have rows in it.
func (x *Exit) spread(ctx context.Context, all []table, tenant string) (map[string][]string, error) {
	in := map[string][]string{}
	for _, t := range all {
		companies, err := x.companiesIn(ctx, t, tenant)
		if err != nil {
			return nil, err
		}
		for _, c := range companies {
			if !kernel.ValidIdentifier(c) {
				return nil, fmt.Errorf("%s holds rows of %s for the company %q, which is not a company ID", t.Name, tenant, c)
			}
		}
		if len(companies) > 0 {
			in[t.Name] = companies
		}
	}
	return in, nil
}

// union returns the companies of a spread in order.
func union(spread map[string][]string) []string {
	var all []string
	for _, companies := range spread {
		all = append(all, companies...)
	}
	slices.Sort(all)
	return slices.Compact(all)
}

func scopeOf(tenant, company string) kernel.Scope {
	return kernel.Scope{Tenant: kernel.TenantID(tenant), Company: kernel.CompanyID(company)}
}
