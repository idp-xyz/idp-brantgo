package tenantexit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// EraseRequest names the tenant to erase and what allows it.
type EraseRequest struct {
	Tenant, Operator string
	ManifestSHA256   string // of the export that Compare recorded
	EarlyReason      string // why the erasure does not wait until the record's erasable_from
	// Repeat is the record of a finished erasure. After a restore has brought the tenant back it stands in for the export,
	// the waiting time and the closing, which the restored database may not know.
	Repeat *Record
	// Confirm is the tenant's ID once more. Without it Erase says what it would erase and changes nothing.
	Confirm string
}

// Erase deletes every row of a tenant and leaves its record. The tenant is closed, its export was compared with the database
// and is named by its hash, and the waiting time is over or a reason is given.
//
// It works through one schema after the other, each in a transaction of its own. Triggers forbid the deletion of most rows
// for everybody; the transaction switches them off for itself under SHARE ROW EXCLUSIVE locks: until it commits, other
// tenants read these tables and wait with writing, so that no row of theirs is ever without its guard. A run that broke
// off is repeated with the same command.
func (x *Exit) Erase(ctx context.Context, r EraseRequest) (*Record, error) {
	switch {
	case !kernel.ValidIdentifier(r.Operator):
		return nil, errors.New("-operator must name who erases the tenant, an identifier like zhang.san")
	case r.Confirm != "" && r.Confirm != r.Tenant:
		return nil, fmt.Errorf("-confirm names %q and -tenant %q: nothing was erased", r.Confirm, r.Tenant)
	}
	if err := x.hold(ctx, r.Tenant, false); err != nil {
		return nil, err
	}
	rec, err := x.Status(ctx, r.Tenant)
	if err != nil {
		return nil, err
	}
	reason := ""
	if r.Repeat == nil {
		if reason, err = x.mayErase(ctx, r, rec); err != nil {
			return nil, err
		}
	}
	all, _, err := tables(ctx, x.conn)
	if err != nil {
		return nil, err
	}
	spread, err := x.spread(ctx, all, r.Tenant)
	if err != nil {
		return nil, err
	}
	rows, err := x.count(ctx, all, r.Tenant, spread)
	if err != nil {
		return nil, err
	}
	if r.Repeat != nil {
		reason, err = x.mayRepeat(ctx, r, rec, all, spread)
	} else {
		err = rec.covers(rows)
	}
	if err != nil {
		return nil, err
	}
	var total int64
	for _, name := range slices.Sorted(maps.Keys(rows)) {
		x.say("%s: %d rows", name, rows[name])
		total += rows[name]
	}
	if r.Confirm == "" {
		x.say("%d rows of %s in %d tables would be erased. Nothing was changed: add -confirm %[2]s", total, r.Tenant, len(rows))
		return rec, nil
	}
	if r.Repeat != nil && rec.state() != Erasing {
		if err = x.restoreRecord(ctx, *r.Repeat); err != nil {
			return nil, err
		}
	}
	if err = x.asTenant(ctx, r.Tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE brant_auth.tenant_exit SET state = 'erasing', erasing_at = now(), erased_by = $2,
			erase_reason = nullif($3, ''), erased_rows = '{}' WHERE tenant = $1 AND state = 'closed'`, r.Tenant, r.Operator, reason)
		return err
	}); err != nil {
		return nil, err
	}
	var held []table
	for _, t := range all {
		if len(spread[t.Name]) > 0 {
			held = append(held, t)
		}
	}
	if err = x.dropHelpers(ctx, r.Tenant); err != nil {
		return nil, err
	}
	if err = x.createHelpers(ctx, r.Tenant, held, rows); err != nil {
		return nil, err
	}
	for len(held) > 0 {
		n := slices.IndexFunc(held, func(t table) bool { return t.schema() != held[0].schema() })
		if n < 0 {
			n = len(held)
		}
		if err = x.eraseSchema(ctx, r.Tenant, held[:n], spread); err != nil {
			return nil, err
		}
		held = held[n:]
	}
	if err = x.dropHelpers(ctx, r.Tenant); err != nil {
		return nil, err
	}
	if spread, err = x.spread(ctx, all, r.Tenant); err != nil {
		return nil, err
	}
	if len(spread) > 0 {
		return nil, fmt.Errorf("rows of %s are still in %s: run the command again", r.Tenant, strings.Join(slices.Sorted(maps.Keys(spread)), ", "))
	}
	x.say("no table holds a row of %s", r.Tenant)
	if rec, err = x.Status(ctx, r.Tenant); err != nil {
		return nil, err
	}
	for _, t := range all {
		if rec.ErasedRows[t.Name] > 0 {
			// Frees the space of the deleted rows and takes them out of the statistics, which hold samples of the values.
			if _, err = x.conn.Exec(ctx, `VACUUM (ANALYZE) `+t.sql()); err != nil {
				return nil, err
			}
		}
	}
	if err = x.asTenant(ctx, r.Tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE brant_auth.tenant_exit SET state = 'erased', erased_at = now() WHERE tenant = $1 AND state = 'erasing'`, r.Tenant)
		return err
	}); err != nil {
		return nil, err
	}
	return x.Status(ctx, r.Tenant)
}

// count counts the tenant's rows in every table that has any.
func (x *Exit) count(ctx context.Context, all []table, tenant string, spread map[string][]string) (map[string]int64, error) {
	rows := map[string]int64{}
	err := x.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		for _, t := range all {
			for _, company := range spread[t.Name] {
				scope := scopeOf(tenant, company)
				if err := enter(ctx, tx, scope); err != nil {
					return err
				}
				var n int64
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM `+t.sql()+` t WHERE `+t.rows(scope)).Scan(&n); err != nil {
					return err
				}
				rows[t.Name] += n
			}
		}
		return nil
	})
	return rows, err
}

// mayErase decides whether the tenant may be erased and returns the reason to record, if one was needed.
func (x *Exit) mayErase(ctx context.Context, r EraseRequest, rec *Record) (reason string, err error) {
	if state := rec.state(); state != Closed && state != Erasing {
		return "", fmt.Errorf("%s is %s: only a closed tenant is erased (brant-admin tenant close)", r.Tenant, state)
	}
	if rec.ManifestSHA256 == nil {
		return "", fmt.Errorf("no export of %s was compared with the database since it was closed (brant-admin tenant verify-export -compare)", r.Tenant)
	}
	if r.ManifestSHA256 != *rec.ManifestSHA256 {
		return "", fmt.Errorf("-manifest-sha256 %q is not the export of %s that was compared with the database at %s", r.ManifestSHA256, r.Tenant,
			rec.VerifiedAt.Format(time.RFC3339))
	}
	if rec.State == Erasing {
		return "", nil
	}
	var early bool
	if err = x.conn.QueryRow(ctx, `SELECT now() < $1`, *rec.ErasableFrom).Scan(&early); err != nil || !early {
		return "", err
	}
	if r.EarlyReason == "" {
		return "", fmt.Errorf("%s may be erased from %s on, %d days after its closing: an earlier erasure needs -early-reason", r.Tenant,
			rec.ErasableFrom.Format(time.RFC3339), rec.WaitingDays)
	}
	return r.EarlyReason, nil
}

// covers refuses rows that the recorded export does not have. A run that goes on finds fewer.
func (r *Record) covers(rows map[string]int64) error {
	var more []string
	for _, name := range slices.Sorted(maps.Keys(rows)) {
		if rows[name] > r.ExportedRows[name] {
			more = append(more, fmt.Sprintf("%s has %d rows, the export %d", name, rows[name], r.ExportedRows[name]))
		}
	}
	if len(more) == 0 {
		return nil
	}
	return fmt.Errorf("the database holds rows of %s that are not in the export:\n  %s\nexport the tenant again", r.Tenant, strings.Join(more, "\n  "))
}

// mayRepeat decides whether the erasure that r.Repeat records may be repeated: the restored rows are older than the closing
// it records. Newer ones belong to a tenant that uses the name again, or to one that went on working after the restore.
func (x *Exit) mayRepeat(ctx context.Context, r EraseRequest, rec *Record, all []table, spread map[string][]string) (reason string, err error) {
	done := r.Repeat
	switch {
	case done.Tenant != r.Tenant || done.State != Erased || done.ClosedAt == nil || done.ErasedAt == nil || done.ErasedBy == nil:
		return "", fmt.Errorf("-record is not the record of a finished erasure of %s", r.Tenant)
	case r.ManifestSHA256 != "" || r.EarlyReason != "":
		return "", errors.New("-record stands in for -manifest-sha256 and -early-reason: leave them out")
	case len(spread) == 0 && rec.state() != Erasing:
		return "", fmt.Errorf("this database holds nothing of %s", r.Tenant)
	case (rec.state() == Closing || rec.state() == Closed || rec.state() == Erasing) && !rec.ClosingAt.Equal(done.ClosingAt):
		return "", fmt.Errorf("%s is %s since %s, which is another exit than the one -record names", r.Tenant, rec.state(), rec.ClosingAt.Format(time.RFC3339))
	}
	var latest time.Time
	if err = x.asTenant(ctx, r.Tenant, func(tx pgx.Tx) error {
		for _, t := range all {
			column := ""
			switch {
			case strings.HasSuffix(t.Name, ".audit_event"):
				column = "recorded_at"
			case t.Name == "brant_auth.actor_grant":
				column = "changed_at"
			default:
				continue
			}
			for _, company := range spread[t.Name] {
				scope := scopeOf(r.Tenant, company)
				if err := enter(ctx, tx, scope); err != nil {
					return err
				}
				var at time.Time
				if err := tx.QueryRow(ctx, `SELECT max(`+column+`) FROM `+t.sql()+` t WHERE `+t.rows(scope)).Scan(&at); err != nil {
					return err
				}
				if at.After(latest) {
					latest = at
				}
			}
		}
		return nil
	}); err != nil {
		return "", err
	}
	if latest.After(*done.ClosedAt) {
		return "", fmt.Errorf("%s was active at %s, after the closing at %s that -record names: this is not the tenant that was erased", r.Tenant,
			latest.Format(time.RFC3339), done.ClosedAt.Format(time.RFC3339))
	}
	return fmt.Sprintf("repeats, after a restore, the erasure that %s finished at %s", *done.ErasedBy, done.ErasedAt.Format(time.RFC3339)), nil
}

// restoreRecord brings the record of an exit back as it was before the erasure began.
func (x *Exit) restoreRecord(ctx context.Context, r Record) error {
	r.State, r.ErasingAt, r.ErasedBy, r.EraseReason, r.ErasedRows, r.ErasedAt = Closed, nil, nil, nil, nil, nil
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return x.asTenant(ctx, r.Tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO brant_auth.tenant_exit SELECT * FROM jsonb_populate_record(NULL::brant_auth.tenant_exit, $1::jsonb)
			ON CONFLICT (tenant, closing_at) DO UPDATE SET state = EXCLUDED.state, closed_at = EXCLUDED.closed_at,
			erasable_from = EXCLUDED.erasable_from, left_open = EXCLUDED.left_open, manifest_sha256 = EXCLUDED.manifest_sha256,
			exported_rows = EXCLUDED.exported_rows, verified_at = EXCLUDED.verified_at, verified_by = EXCLUDED.verified_by`, string(raw))
		return err
	})
}

// eraseSchema deletes the tenant's rows from tables of one schema in one transaction.
func (x *Exit) eraseSchema(ctx context.Context, tenant string, of []table, spread map[string][]string) error {
	var guarded []table
	for _, t := range of {
		if len(t.Guards) > 0 {
			guarded = append(guarded, t)
		}
	}
	var locked time.Time
	var total int64
	err := x.locking(ctx, tenant, "the tables of "+of[0].schema(), func(tx pgx.Tx) error {
		if err := lock(ctx, tx, guarded); err != nil {
			return err
		}
		locked, total = time.Now(), 0
		erased := map[string]int64{}
		if err := guards(ctx, tx, guarded, "DISABLE"); err != nil {
			return err
		}
		for _, group := range deletionOrder(of) {
			for _, company := range union(only(spread, group)) {
				deleted, err := x.delete(ctx, tx, group, scopeOf(tenant, company))
				if err != nil {
					return err
				}
				for i, n := range deleted {
					erased[group[i].Name] += n
					total += n
				}
			}
		}
		// Checks what a constraint deferred; ALTER TABLE refuses a table with checks that are still to come.
		if _, err := tx.Exec(ctx, `SET CONSTRAINTS ALL IMMEDIATE`); err != nil {
			return err
		}
		if err := guards(ctx, tx, guarded, "ENABLE"); err != nil {
			return err
		}
		if err := enter(ctx, tx, scopeOf(tenant, "")); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE brant_auth.tenant_exit SET erased_rows = erased_rows || $2 WHERE tenant = $1 AND state = 'erasing'`, tenant, erased)
		return err
	})
	if err != nil {
		return fmt.Errorf("%s: %w", of[0].schema(), err)
	}
	x.say("%s: erased %d rows of %d tables; %d of them were locked for writing for %s", of[0].schema(), total, len(of), len(guarded),
		time.Since(locked).Round(time.Millisecond))
	return nil
}

// For every deleted row PostgreSQL looks for rows that refer to it. Where no index finds them it reads all rows of the
// company, also those the transaction has just deleted: with 40,000 rows on both sides that took 24 s, under the locks. So
// an erasure gives such a foreign key an index for as long as it runs, when many looks at many rows are ahead. It is built
// and dropped without keeping anyone from writing; one that a broken run left behind is dropped by the next.
func helpersOf(tenant string) string {
	sum := sha256.Sum256([]byte(tenant))
	return "tenant_erasure_" + hex.EncodeToString(sum[:8]) + "_"
}

var manyReads = int64(100_000_000) // about 1.5 s

func (x *Exit) createHelpers(ctx context.Context, tenant string, held []table, rows map[string]int64) error {
	n := 0
	for _, t := range held {
		for _, r := range t.References {
			if !r.Unindexed || rows[t.Name]*rows[r.Table] < manyReads {
				continue
			}
			columns := make([]string, len(r.Columns))
			for i, c := range r.Columns {
				columns[i] = quote(c)
			}
			n++
			x.say("building an index on %s (%s) for the time of the erasure", t.Name, strings.Join(r.Columns, ", "))
			if _, err := x.conn.Exec(ctx, fmt.Sprintf(`CREATE INDEX CONCURRENTLY %s%d ON %s (%s)`, helpersOf(tenant), n, t.sql(),
				strings.Join(columns, ", "))); err != nil {
				return err
			}
		}
	}
	return nil
}

func (x *Exit) dropHelpers(ctx context.Context, tenant string) error {
	left, err := x.collect(ctx, x.conn, `SELECT format('%I.%I', n.nspname, c.relname) FROM pg_catalog.pg_class c
		JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind = 'i' AND starts_with(c.relname, $1)`, helpersOf(tenant))
	for _, name := range left {
		if err == nil {
			_, err = x.conn.Exec(ctx, `DROP INDEX CONCURRENTLY IF EXISTS `+name)
		}
	}
	return err
}

// lock takes the lock that switching triggers needs on all tables in one statement, which ends in less than the
// deadlock_timeout of 1 s, however many tables it waits for.
func lock(ctx context.Context, tx pgx.Tx, all []table) error {
	if len(all) == 0 {
		return nil
	}
	names := make([]string, len(all))
	for i, t := range all {
		names[i] = t.sql()
	}
	for _, sql := range []string{`SET LOCAL statement_timeout = 800`,
		`LOCK TABLE ` + strings.Join(names, ", ") + ` IN SHARE ROW EXCLUSIVE MODE`, `SET LOCAL statement_timeout = 0`} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}

// guards switches the triggers that forbid deletion off or on.
func guards(ctx context.Context, tx pgx.Tx, all []table, action string) error {
	for _, t := range all {
		change := make([]string, len(t.Guards))
		for i, g := range t.Guards {
			change[i] = action + " TRIGGER " + quote(g)
		}
		if _, err := tx.Exec(ctx, `ALTER TABLE `+t.sql()+` `+strings.Join(change, ", ")); err != nil {
			return err
		}
	}
	return nil
}

// delete deletes one company's rows from the tables of a group in one statement and returns how many each had.
func (x *Exit) delete(ctx context.Context, tx pgx.Tx, group []table, scope kernel.Scope) ([]int64, error) {
	if err := enter(ctx, tx, scope); err != nil {
		return nil, err
	}
	deletes, counts := make([]string, len(group)), make([]string, len(group))
	for i, t := range group {
		deletes[i] = fmt.Sprintf(`d%d AS (DELETE FROM %s t WHERE %s RETURNING 1)`, i, t.sql(), t.rows(scope))
		counts[i] = fmt.Sprintf(`(SELECT count(*) FROM d%d)`, i)
	}
	var deleted []int64
	err := tx.QueryRow(ctx, `WITH `+strings.Join(deletes, ", ")+` SELECT ARRAY[`+strings.Join(counts, ", ")+`]`).Scan(&deleted)
	return deleted, err
}

// deletionOrder returns the tables in groups, those that refer to a table before the table itself. Tables that refer to
// one another are one group: one statement deletes from all of them, and PostgreSQL checks the references at its end.
func deletionOrder(all []table) [][]table {
	refers := map[string]map[string]bool{} // table -> every table it refers to, also through others
	for _, t := range all {
		refers[t.Name] = map[string]bool{}
		for next := []table{t}; len(next) > 0; next = next[1:] {
			for _, r := range next[0].References {
				i := slices.IndexFunc(all, func(t table) bool { return t.Name == r.Table })
				if i >= 0 && !refers[t.Name][r.Table] {
					refers[t.Name][r.Table] = true
					next = append(next, all[i])
				}
			}
		}
	}
	var groups [][]table
	for rest := slices.Clone(all); len(rest) > 0; {
		for _, t := range rest {
			together := func(u table) bool { return u.Name == t.Name || (refers[u.Name][t.Name] && refers[t.Name][u.Name]) }
			if slices.ContainsFunc(rest, func(u table) bool { return refers[u.Name][t.Name] && !together(u) }) {
				continue
			}
			var group []table
			for _, u := range rest {
				if together(u) {
					group = append(group, u)
				}
			}
			groups = append(groups, group)
			rest = slices.DeleteFunc(rest, together)
			break
		}
	}
	return groups
}

// only returns the part of a spread that concerns the tables of group.
func only(spread map[string][]string, group []table) map[string][]string {
	part := map[string][]string{}
	for _, t := range group {
		part[t.Name] = spread[t.Name]
	}
	return part
}
