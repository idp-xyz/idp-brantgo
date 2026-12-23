package tenantexit

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// MinWaitingDays is the shortest time a closing can name between the closing and the erasure; an erasure before that needs
// a reason of its own.
const MinWaitingDays = 30

// CloseRequest is what an operator says to close a tenant.
type CloseRequest struct {
	Tenant, Operator, Reason string
	WaitingDays              int           // from the closing to the erasure, at least MinWaitingDays
	Wait                     time.Duration // how long the events of the tenant may take to be published
}

// settling is how long a closing waits for mails and model calls that are under way after the last event is published. A
// mail worker sends a released mail within seconds; one that does not run would never.
const settling = time.Minute

// underWay counts what a closing stops or leaves as it is, per company.
var underWay = []struct{ name, sql string }{
	{mailsToSend, `SELECT count(*) FROM brant_evd.outgoing_mail WHERE tenant_id = $1 AND company_id = $2 AND status IN ('released', 'sending')`},
	{modelCalls, `SELECT count(*) FROM brant_ai.model_call WHERE tenant_id = $1 AND company_id = $2 AND state = 'reserved'`},
	{"open_tasks", `SELECT count(*) FROM brant_tsk.business_task WHERE tenant_id = $1 AND company_id = $2
		AND lifecycle NOT IN ('completed', 'closed_unfulfilled', 'cancelled', 'failed')`},
	{"open_proposals", `SELECT count(*) FROM brant_ai.proposal WHERE tenant_id = $1 AND company_id = $2 AND status IN ('pending', 'sending')`},
	{"dead_letters", `SELECT count(*) FROM brant_msg.dead_letter WHERE tenant_id = $1 AND company_id = $2 AND state = 'dead'`},
}

const (
	mailsToSend = "mails_to_send"
	modelCalls  = "open_model_calls"
)

// Close closes a tenant. People and AI actors lose their grants at once, so every token they hold is refused from then on.
// The system actors keep theirs until the tenant's last event is published and consumed and what was being sent is settled;
// then theirs end too, and with them what runs for the tenant: tasks, agents, mail. Nothing is deleted.
//
// When events are left after r.Wait, or the command breaks off, the tenant stays in Closing and Close goes on from there.
func (x *Exit) Close(ctx context.Context, r CloseRequest) (*Record, error) {
	switch {
	case !kernel.ValidIdentifier(r.Operator):
		return nil, errors.New("-operator must name who closes the tenant, an identifier like zhang.san")
	case r.Reason == "":
		return nil, errors.New("-reason must say why the tenant is closed")
	case r.WaitingDays < MinWaitingDays:
		return nil, fmt.Errorf("the waiting time is at least %d days; an earlier erasure states its reason when it is made", MinWaitingDays)
	}
	if err := x.hold(ctx, r.Tenant, false); err != nil {
		return nil, err
	}
	rec, err := x.Status(ctx, r.Tenant)
	if err != nil {
		return nil, err
	}
	switch {
	case rec != nil && rec.State == Closed:
		return nil, fmt.Errorf("%s was closed at %s by %s", r.Tenant, rec.ClosedAt.Format(time.RFC3339), rec.ClosedBy)
	case rec != nil && rec.State == Erasing:
		return nil, fmt.Errorf("%s is being erased", r.Tenant)
	case rec == nil || rec.State != Closing:
		companies, err := x.companiesIn(ctx, authorityScope, r.Tenant)
		if err != nil {
			return nil, err
		}
		if len(companies) == 0 {
			return nil, fmt.Errorf("this database has no tenant %s", r.Tenant)
		}
		if err = x.asTenant(ctx, r.Tenant, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO brant_auth.tenant_exit (tenant, closing_at, state, closed_by, close_reason, waiting_days, epochs)
				VALUES ($1, now(), 'closing', $2, $3, $4, '{}')`, r.Tenant, r.Operator, r.Reason, r.WaitingDays)
			return err
		}); err != nil {
			return nil, err
		}
	}
	// No company can be added from here on (authorization.Provision), so this list is complete.
	companies, err := x.companiesIn(ctx, authorityScope, r.Tenant)
	if err != nil {
		return nil, err
	}
	if err = x.endPeople(ctx, r.Tenant, companies); err != nil {
		return nil, err
	}
	for started, told := time.Now(), -1; ; {
		events, sending, err := x.busy(ctx, r.Tenant, companies)
		if err != nil {
			return nil, err
		}
		waited := time.Since(started)
		if events == 0 && (sending == 0 || waited >= settling) {
			closed, err := x.finishClosing(ctx, r.Tenant, companies)
			if err != nil {
				return nil, err
			}
			if closed {
				return x.Status(ctx, r.Tenant)
			}
		}
		if waited >= r.Wait && events > 0 {
			return nil, fmt.Errorf("%d events of %s are still in the outbox after %s: is the relay (brant-worker) running? "+
				"People and AI are out; run the same command again to finish the closing", events, r.Tenant, r.Wait)
		}
		if tens := int(waited / (10 * time.Second)); tens > told {
			x.say("waiting: %d events to publish, %d mails and model calls under way", events, sending)
			told = tens
		}
		if err = pause(ctx, time.Second); err != nil {
			return nil, err
		}
	}
}

var authorityScope = table{Name: "brant_auth.authority_scope"}

// endPeople ends the grants of people and AI actors in every company and records each company's epoch before that.
func (x *Exit) endPeople(ctx context.Context, tenant string, companies []string) error {
	return x.locking(ctx, tenant, "the authority rows of "+tenant, func(tx pgx.Tx) error {
		before := map[string]int64{}
		var ended int64
		for _, company := range companies {
			epoch, n, err := x.suspend(ctx, tx, scopeOf(tenant, company), kernel.ActorHuman, kernel.ActorAI)
			if err != nil {
				return err
			}
			if before[company] = epoch; n > 0 {
				before[company]--
			}
			ended += n
		}
		// A company that is in the record keeps the epoch it has there: this is a closing that goes on.
		_, err := tx.Exec(ctx, `UPDATE brant_auth.tenant_exit SET epochs = $2 || epochs WHERE tenant = $1 AND state = 'closing'`, tenant, before)
		if err == nil {
			x.say("ended %d grants of people and AI actors in %d companies", ended, len(companies))
		}
		return err
	})
}

func (x *Exit) suspend(ctx context.Context, tx pgx.Tx, scope kernel.Scope, kinds ...kernel.ActorKind) (epoch, ended int64, err error) {
	if err = enter(ctx, tx, scope); err != nil {
		return 0, 0, err
	}
	var now time.Time
	if err = tx.QueryRow(ctx, `SELECT now()`).Scan(&now); err != nil {
		return 0, 0, err
	}
	return authorization.Grants{}.Suspend(ctx, tx, scope, kinds, now)
}

// busy counts the tenant's events the relay has not published, and the mails and model calls that are under way.
func (x *Exit) busy(ctx context.Context, tenant string, companies []string) (events, sending int64, err error) {
	err = x.asTenant(ctx, tenant, func(tx pgx.Tx) error {
		if events, err = pending(ctx, tx, tenant); err != nil {
			return err
		}
		open, err := leftOpen(ctx, tx, tenant, companies)
		sending = open[mailsToSend] + open[modelCalls]
		return err
	})
	return events, sending, err
}

func pending(ctx context.Context, tx pgx.Tx, tenant string) (n int64, err error) {
	err = tx.QueryRow(ctx, `SELECT count(*) FROM bento.outbox WHERE status IN ('PENDING', 'LEASED') AND starts_with(scope, $1 || '/')`,
		tenant).Scan(&n)
	return n, err
}

func leftOpen(ctx context.Context, tx pgx.Tx, tenant string, companies []string) (map[string]int64, error) {
	open := map[string]int64{}
	for _, company := range companies {
		if err := enter(ctx, tx, scopeOf(tenant, company)); err != nil {
			return nil, err
		}
		for _, u := range underWay {
			var n int64
			if err := tx.QueryRow(ctx, u.sql, tenant, company).Scan(&n); err != nil {
				return nil, err
			}
			open[u.name] += n
		}
	}
	return open, nil
}

// finishClosing ends every grant that is left and closes the tenant, unless an event came up since: it holds the guard row
// of every company, so no command of the tenant is under way when it looks.
func (x *Exit) finishClosing(ctx context.Context, tenant string, companies []string) (closed bool, err error) {
	busy := errors.New("an event is pending")
	err = x.locking(ctx, tenant, "the authority rows of "+tenant, func(tx pgx.Tx) error {
		for _, company := range companies {
			if _, _, err := x.suspend(ctx, tx, scopeOf(tenant, company), kernel.ActorHuman, kernel.ActorAI, kernel.ActorSystem); err != nil {
				return err
			}
		}
		if n, err := pending(ctx, tx, tenant); err != nil {
			return err
		} else if n > 0 {
			return busy
		}
		open, err := leftOpen(ctx, tx, tenant, companies)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE brant_auth.tenant_exit SET state = 'closed', closed_at = now(), left_open = $2,
			erasable_from = now() + make_interval(days => waiting_days) WHERE tenant = $1 AND state = 'closing'`, tenant, open)
		return err
	})
	if errors.Is(err, busy) {
		return false, nil
	}
	return err == nil, err
}

// Reopen gives a tenant back the grants its closing ended, as long as its erasure has not begun.
func (x *Exit) Reopen(ctx context.Context, tenant, operator, reason string) (*Record, error) {
	if !kernel.ValidIdentifier(operator) || reason == "" {
		return nil, errors.New("-operator must name who reopens the tenant and -reason say why")
	}
	if err := x.hold(ctx, tenant, false); err != nil {
		return nil, err
	}
	rec, err := x.Status(ctx, tenant)
	if err != nil {
		return nil, err
	}
	if rec == nil || !slices.Contains([]string{Closing, Closed}, rec.State) {
		return nil, fmt.Errorf("%s cannot be reopened: it is %s", tenant, rec.state())
	}
	err = x.locking(ctx, tenant, "the authority rows of "+tenant, func(tx pgx.Tx) error {
		var now time.Time
		if err := tx.QueryRow(ctx, `SELECT now()`).Scan(&now); err != nil {
			return err
		}
		var back int64
		for _, company := range slices.Sorted(maps.Keys(rec.Epochs)) {
			scope := scopeOf(tenant, company)
			if err := enter(ctx, tx, scope); err != nil {
				return err
			}
			_, n, err := authorization.Grants{}.Resume(ctx, tx, scope, rec.Epochs[company], now)
			if err != nil {
				return err
			}
			back += n
		}
		_, err := tx.Exec(ctx, `UPDATE brant_auth.tenant_exit SET state = 'reopened', reopened_at = now(), reopened_by = $2, reopen_reason = $3
			WHERE tenant = $1 AND state IN ('closing', 'closed')`, tenant, operator, reason)
		if err == nil {
			x.say("%d grants are active again in %d companies", back, len(rec.Epochs))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return x.Status(ctx, tenant)
}

// state says where the tenant stands; a tenant without a current exit is open.
func (r *Record) state() string {
	if r == nil || r.State == Reopened {
		return "open"
	}
	return r.State
}
