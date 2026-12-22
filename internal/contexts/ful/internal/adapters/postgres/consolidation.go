package postgres

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/consolidation"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Container consolidations (S7-05; brant_ful.container_consolidation with its members and reviews,
// migration 000017). Every write moves the consolidation's row version by one and is ErrConflict when the
// stored version is another than the one it moves from.

// storedAct is an act a row may leave out.
type storedAct struct {
	kind, id *string
	epoch    *int64
	at       *time.Time
}

func (a storedAct) act() *shipment.Act {
	if a.kind == nil || a.id == nil || a.epoch == nil || a.at == nil {
		return nil
	}
	return &shipment.Act{By: kernel.ActorRef{Kind: kernel.ActorKind(*a.kind), ID: *a.id}, Epoch: *a.epoch, At: kernel.Instant(*a.at)}
}

// LoadConsolidation returns consolidation id with its members and reviews, or nil; lock locks its row.
func LoadConsolidation(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string, lock Lock) (*consolidation.Consolidation, error) {
	t, c := scope2(scope)
	x := &consolidation.Consolidation{ID: id}
	var planned, revised, recorded, cancelled storedAct
	var volume, payload, number, seal, reason string
	var loadedAt *time.Time
	var evidence []string
	err := exec.QueryRow(ctx, `SELECT status, row_version, customer_id, document_profile, container_type, container_spec_id, container_spec_revision,
		container_spec_hash, trim_scale(net_volume_cbm)::text, trim_scale(payload_kg)::text, coalesce(note, ''), request_hash, planned_by_kind,
		planned_by_id, plan_epoch, planned_at, revised_by_kind, revised_by_id, revise_epoch, revised_at, coalesce(container_no, ''),
		coalesce(seal_no, ''), loaded_at, load_evidence_ids, load_recorded_by_kind, load_recorded_by_id, load_record_epoch, load_recorded_at,
		cancelled_by_kind, cancelled_by_id, cancel_epoch, cancelled_at, coalesce(cancel_reason, '')
		FROM brant_ful.container_consolidation WHERE tenant_id = $1 AND company_id = $2 AND consolidation_id = $3`+string(lock), t, c, id).
		Scan(&x.Status, &x.RowVersion, &x.CustomerID, &x.DocumentProfile, &x.Container.Type, &x.Container.ID, &x.Container.Revision, &x.Container.Hash,
			&volume, &payload, &x.Note, &x.RequestHash, &planned.kind, &planned.id, &planned.epoch, &planned.at, &revised.kind, &revised.id,
			&revised.epoch, &revised.at, &number, &seal, &loadedAt, &evidence, &recorded.kind, &recorded.id, &recorded.epoch, &recorded.at,
			&cancelled.kind, &cancelled.id, &cancelled.epoch, &cancelled.at, &reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if x.Container.NetVolume, err = quantity(volume); err != nil {
		return nil, err
	}
	if x.Container.Payload, err = quantity(payload); err != nil {
		return nil, err
	}
	x.Planned, x.Replanned = *planned.act(), revised.act()
	if by := recorded.act(); by != nil && loadedAt != nil {
		x.Loading = &consolidation.Loading{ContainerNo: number, SealNo: seal, LoadedAt: kernel.Instant(*loadedAt), Evidence: evidence, Recorded: *by}
	}
	if by := cancelled.act(); by != nil {
		x.Cancellation = &shipment.Cancellation{Reason: reason, Cancelled: *by}
	}
	if x.Members, err = consolidationMembers(ctx, exec, scope, id); err != nil {
		return nil, err
	}
	x.Reviews, err = consolidationReviews(ctx, exec, scope, id)
	return x, err
}

func consolidationMembers(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string) ([]consolidation.Member, error) {
	t, c := scope2(scope)
	rows, err := exec.Query(ctx, `SELECT shipment_id, joined_version, coalesce(left_version, 0), packing_seq, trim_scale(volume_cbm)::text,
		trim_scale(gross_weight_kg)::text, trim_scale(net_weight_kg)::text, carton_count, trim_scale(coalesce(pieces, 0))::text, coalesce(unit_id, '')
		FROM brant_ful.container_consolidation_member WHERE tenant_id = $1 AND company_id = $2 AND consolidation_id = $3
		ORDER BY joined_version, shipment_id COLLATE "C"`, t, c, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (consolidation.Member, error) {
		var m consolidation.Member
		var seq, cartons *int64
		var volume, gross, net *string
		var pieces, unit string
		err := row.Scan(&m.ShipmentID, &m.Joined, &m.Left, &seq, &volume, &gross, &net, &cartons, &pieces, &unit)
		if err != nil || seq == nil {
			return m, err
		}
		p := &consolidation.Packing{Kind: shipment.KindActual, Seq: *seq, Load: consolidation.Load{Cartons: *cartons, UnitID: unit}}
		for _, q := range []struct {
			text string
			to   *kernel.Decimal
		}{{*volume, &p.Load.Volume}, {*gross, &p.Load.Gross}, {*net, &p.Load.Net}, {pieces, &p.Load.Pieces}} {
			if *q.to, err = quantity(q.text); err != nil {
				return m, err
			}
		}
		m.Measured = p
		return m, nil
	})
}

func consolidationReviews(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string) ([]consolidation.Review, error) {
	t, c := scope2(scope)
	rows, err := exec.Query(ctx, `SELECT r.review_no, r.shipment_id, s.order_id, r.order_revision, r.cause, r.status, r.opened_by_kind, r.opened_by_id,
		r.open_epoch, r.opened_at, coalesce(r.disposition, ''), coalesce(r.reason, ''), r.settled_by_kind, r.settled_by_id, r.settle_epoch, r.settled_at
		FROM brant_ful.container_consolidation_review r
		JOIN brant_ful.shipment s ON s.tenant_id = r.tenant_id AND s.company_id = r.company_id AND s.shipment_id = r.shipment_id
		WHERE r.tenant_id = $1 AND r.company_id = $2 AND r.consolidation_id = $3 ORDER BY r.review_no`, t, c, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (consolidation.Review, error) {
		var r consolidation.Review
		var opened, settled storedAct
		err := row.Scan(&r.No, &r.ShipmentID, &r.OrderID, &r.OrderRevision, &r.Cause, &r.Status, &opened.kind, &opened.id, &opened.epoch, &opened.at,
			&r.Disposition, &r.Reason, &settled.kind, &settled.id, &settled.epoch, &settled.at)
		if err != nil {
			return r, err
		}
		r.Opened, r.Settled = *opened.act(), settled.act()
		return r, nil
	})
}

// StandingConsolidations returns, for each of shipments ids that is in a standing consolidation, that
// consolidation's ID. It locks nothing.
func StandingConsolidations(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ids []string) (map[string]string, error) {
	t, c := scope2(scope)
	rows, err := exec.Query(ctx, `SELECT shipment_id, consolidation_id FROM brant_ful.container_consolidation_member
		WHERE tenant_id = $1 AND company_id = $2 AND shipment_id = ANY ($3) AND left_version IS NULL`, t, c, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var shipmentID, id string
		if err = rows.Scan(&shipmentID, &id); err != nil {
			return nil, err
		}
		out[shipmentID] = id
	}
	return out, rows.Err()
}

// LoadStanding returns the standing consolidation shipment id is in, or nil; lock locks its row. A caller
// that locks it holds the shipment locked already, so that the shipment joins no other meanwhile.
func LoadStanding(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string, lock Lock) (*consolidation.Consolidation, error) {
	of, err := StandingConsolidations(ctx, exec, scope, []string{id})
	if err != nil || of[id] == "" {
		return nil, err
	}
	x, err := LoadConsolidation(ctx, exec, scope, of[id], lock)
	if err != nil || !x.Holds(id) { // it left while the lock was waited for
		return nil, err
	}
	return x, nil
}

// Owner is who owns a shipment: the actor and the team, "" for none.
type Owner struct{ Actor, Team string }

// ConsolidationOwners returns the owners of every shipment that is or was a member of consolidation id;
// none for an unknown consolidation.
func ConsolidationOwners(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string) ([]Owner, error) {
	t, c := scope2(scope)
	rows, err := exec.Query(ctx, `SELECT DISTINCT s.owner_actor_id, coalesce(s.owner_team_id, '')
		FROM brant_ful.container_consolidation_member m
		JOIN brant_ful.shipment s ON s.tenant_id = m.tenant_id AND s.company_id = m.company_id AND s.shipment_id = m.shipment_id
		WHERE m.tenant_id = $1 AND m.company_id = $2 AND m.consolidation_id = $3`, t, c, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Owner])
}

// InsertConsolidation stores new consolidation x with its members.
func InsertConsolidation(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, x *consolidation.Consolidation) error {
	t, c := scope2(scope)
	k := x.Container
	if _, err := exec.Exec(ctx, `INSERT INTO brant_ful.container_consolidation (tenant_id, company_id, consolidation_id, status, row_version,
		customer_id, document_profile, container_type, container_spec_id, container_spec_revision, container_spec_hash, net_volume_cbm, payload_kg,
		note, request_hash, planned_by_kind, planned_by_id, plan_epoch, planned_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::numeric, $13::numeric, $14, $15, $16, $17, $18, $19)`,
		t, c, x.ID, x.Status, x.RowVersion, x.CustomerID, x.DocumentProfile, k.Type, k.ID, k.Revision, k.Hash, Text(k.NetVolume), Text(k.Payload),
		nullable(x.Note), x.RequestHash, string(x.Planned.By.Kind), x.Planned.By.ID, x.Planned.Epoch, x.Planned.At); err != nil {
		return err
	}
	return joinMembers(ctx, exec, scope, x)
}

// joinMembers stores the members x took in at its row version, in shipment ID order: of two plans with
// shipments in common the second waits for the first at the same shipment, never the first for the second.
func joinMembers(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, x *consolidation.Consolidation) error {
	var ids []string
	for _, m := range x.Members {
		if m.Joined == x.RowVersion {
			ids = append(ids, m.ShipmentID)
		}
	}
	slices.Sort(ids)
	t, c := scope2(scope)
	for _, id := range ids {
		if _, err := exec.Exec(ctx, `INSERT INTO brant_ful.container_consolidation_member (tenant_id, company_id, consolidation_id, shipment_id,
			joined_version) VALUES ($1, $2, $3, $4, $5)`, t, c, x.ID, id, x.RowVersion); err != nil {
			return err
		}
	}
	return nil
}

// moveConsolidation writes set, whose arguments from $5 on are args, to the row of x, which moved to its
// row version $4 from the one before.
func moveConsolidation(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, x *consolidation.Consolidation, set string, args ...any) error {
	t, c := scope2(scope)
	tag, err := exec.Exec(ctx, `UPDATE brant_ful.container_consolidation SET row_version = $4`+set+`
		WHERE tenant_id = $1 AND company_id = $2 AND consolidation_id = $3 AND row_version = $4 - 1`, append([]any{t, c, x.ID, x.RowVersion}, args...)...)
	if err == nil && tag.RowsAffected() != 1 {
		err = ErrConflict
	}
	return err
}

// ReviseConsolidation stores what a plan again made of x: its container and the members it took in and
// let go.
func ReviseConsolidation(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, x *consolidation.Consolidation) error {
	k, by := x.Container, x.Replanned
	if err := moveConsolidation(ctx, exec, scope, x, `, customer_id = $5, document_profile = $6, container_type = $7, container_spec_id = $8,
		container_spec_revision = $9, container_spec_hash = $10, net_volume_cbm = $11::numeric, payload_kg = $12::numeric, note = $13,
		revised_by_kind = $14, revised_by_id = $15, revise_epoch = $16, revised_at = $17`, x.CustomerID, x.DocumentProfile, k.Type, k.ID, k.Revision,
		k.Hash, Text(k.NetVolume), Text(k.Payload), nullable(x.Note), string(by.By.Kind), by.By.ID, by.Epoch, by.At); err != nil {
		return err
	}
	if err := leaveMembers(ctx, exec, scope, x); err != nil {
		return err
	}
	return joinMembers(ctx, exec, scope, x)
}

// leaveMembers marks the members x let go at its row version.
func leaveMembers(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, x *consolidation.Consolidation) error {
	var ids []string
	for _, m := range x.Members {
		if m.Left == x.RowVersion {
			ids = append(ids, m.ShipmentID)
		}
	}
	t, c := scope2(scope)
	_, err := exec.Exec(ctx, `UPDATE brant_ful.container_consolidation_member SET left_version = $4
		WHERE tenant_id = $1 AND company_id = $2 AND consolidation_id = $3 AND left_version IS NULL AND shipment_id = ANY ($5)`,
		t, c, x.ID, x.RowVersion, strs(ids))
	return err
}

// RecordLoading stores the loading of x and what was measured of its members.
func RecordLoading(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, x *consolidation.Consolidation) error {
	l := x.Loading
	if err := moveConsolidation(ctx, exec, scope, x, `, status = $5, container_no = $6, seal_no = $7, loaded_at = $8, load_evidence_ids = $9,
		load_recorded_by_kind = $10, load_recorded_by_id = $11, load_record_epoch = $12, load_recorded_at = $13`, x.Status, l.ContainerNo, l.SealNo,
		l.LoadedAt, l.Evidence, string(l.Recorded.By.Kind), l.Recorded.By.ID, l.Recorded.Epoch, l.Recorded.At); err != nil {
		return err
	}
	t, c := scope2(scope)
	for _, m := range x.Current() {
		load := m.Measured.Load
		var pieces *string
		if load.UnitID != "" {
			q := Text(load.Pieces)
			pieces = &q
		}
		if _, err := exec.Exec(ctx, `UPDATE brant_ful.container_consolidation_member SET packing_seq = $5, volume_cbm = $6::numeric,
			gross_weight_kg = $7::numeric, net_weight_kg = $8::numeric, carton_count = $9, pieces = $10::numeric, unit_id = $11
			WHERE tenant_id = $1 AND company_id = $2 AND consolidation_id = $3 AND shipment_id = $4 AND left_version IS NULL`,
			t, c, x.ID, m.ShipmentID, m.Measured.Seq, Text(load.Volume), Text(load.Gross), Text(load.Net), load.Cartons, pieces,
			nullable(load.UnitID)); err != nil {
			return err
		}
	}
	return nil
}

// CancelConsolidation stores the cancellation of x: every member leaves and every open review is closed.
func CancelConsolidation(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, x *consolidation.Consolidation) error {
	by := x.Cancellation.Cancelled
	if err := moveConsolidation(ctx, exec, scope, x, `, status = $5, cancelled_by_kind = $6, cancelled_by_id = $7, cancel_epoch = $8,
		cancelled_at = $9, cancel_reason = $10`, x.Status, string(by.By.Kind), by.By.ID, by.Epoch, by.At, x.Cancellation.Reason); err != nil {
		return err
	}
	if err := leaveMembers(ctx, exec, scope, x); err != nil {
		return err
	}
	t, c := scope2(scope)
	_, err := exec.Exec(ctx, `UPDATE brant_ful.container_consolidation_review SET status = $4 WHERE tenant_id = $1 AND company_id = $2
		AND consolidation_id = $3 AND status = 'open'`, t, c, x.ID, consolidation.ReviewClosed)
	return err
}

// OpenConsolidationReview stores the review x opened last.
func OpenConsolidationReview(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, x *consolidation.Consolidation) error {
	if err := moveConsolidation(ctx, exec, scope, x, ""); err != nil {
		return err
	}
	r := x.Reviews[len(x.Reviews)-1]
	t, c := scope2(scope)
	_, err := exec.Exec(ctx, `INSERT INTO brant_ful.container_consolidation_review (tenant_id, company_id, consolidation_id, review_no, shipment_id,
		joined_version, cause, order_revision, status, opened_by_kind, opened_by_id, open_epoch, opened_at)
		SELECT m.tenant_id, m.company_id, m.consolidation_id, $5, m.shipment_id, m.joined_version, $6, $7, $8, $9, $10, $11, $12
		FROM brant_ful.container_consolidation_member m
		WHERE m.tenant_id = $1 AND m.company_id = $2 AND m.consolidation_id = $3 AND m.shipment_id = $4 AND m.left_version IS NULL`,
		t, c, x.ID, r.ShipmentID, r.No, r.Cause, r.OrderRevision, r.Status, string(r.Opened.By.Kind), r.Opened.By.ID, r.Opened.Epoch, r.Opened.At)
	return err
}

// SettleConsolidationReviews stores the settlement of x's open reviews.
func SettleConsolidationReviews(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, x *consolidation.Consolidation, disposition, reason string,
	by shipment.Act) error {
	if err := moveConsolidation(ctx, exec, scope, x, ""); err != nil {
		return err
	}
	t, c := scope2(scope)
	_, err := exec.Exec(ctx, `UPDATE brant_ful.container_consolidation_review SET status = $4, disposition = $5, reason = $6, settled_by_kind = $7,
		settled_by_id = $8, settle_epoch = $9, settled_at = $10 WHERE tenant_id = $1 AND company_id = $2 AND consolidation_id = $3 AND status = 'open'`,
		t, c, x.ID, consolidation.ReviewSettled, disposition, reason, string(by.By.Kind), by.By.ID, by.Epoch, by.At)
	return err
}

// ConsolidationFilter narrows a list of consolidations; an empty member does not narrow.
type ConsolidationFilter struct {
	Status, CustomerID, OrderID, ShipmentID, Search string
	ReviewOpen                                      bool
}

// ConsolidationListRow is one consolidation of a list.
type ConsolidationListRow struct {
	ID, Status, CustomerID, Profile, ContainerType, ContainerNo, SealNo, PlannedKind, PlannedID string
	RowVersion, Shipments                                                                       int64
	OrderIDs                                                                                    []string
	ReviewOpen                                                                                  bool
	PlannedAt, LoadedAt, CancelledAt                                                            time.Time
}

// ListConsolidations returns the consolidations of the scope the caller sees, in (planned_at,
// consolidation_id) descending order, without locks. The caller sees one when it sees the owner of every
// shipment that is or was in it.
func ListConsolidations(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f ConsolidationFilter, s listquery.Sight) ([]ConsolidationListRow,
	error) {
	const (
		members = ` FROM brant_ful.container_consolidation_member m JOIN brant_ful.shipment s ON s.tenant_id = m.tenant_id
			AND s.company_id = m.company_id AND s.shipment_id = m.shipment_id
			WHERE m.tenant_id = c.tenant_id AND m.company_id = c.company_id AND m.consolidation_id = c.consolidation_id`
		current = members + ` AND (m.left_version IS NULL OR (c.status = 'cancelled' AND m.left_version = c.row_version))`
		open    = `EXISTS (SELECT 1 FROM brant_ful.container_consolidation_review r WHERE r.tenant_id = c.tenant_id AND r.company_id = c.company_id
			AND r.consolidation_id = c.consolidation_id AND r.status = 'open')`
	)
	var w listquery.Where
	w.Scope("c", scope)
	if f.Status != "" {
		w.Add("c.status = " + w.Arg(f.Status))
	}
	if f.CustomerID != "" {
		w.Add("c.customer_id = " + w.Arg(f.CustomerID))
	}
	if f.OrderID != "" {
		w.Add("EXISTS (SELECT 1" + current + " AND s.order_id = " + w.Arg(f.OrderID) + ")")
	}
	if f.ShipmentID != "" {
		w.Add("EXISTS (SELECT 1" + current + " AND m.shipment_id = " + w.Arg(f.ShipmentID) + ")")
	}
	if f.ReviewOpen {
		w.Add(open)
	}
	if f.Search != "" {
		w.Contains(f.Search, "c.consolidation_id", "c.container_no", "c.seal_no")
	}
	if sees := w.SeesClause(s, "s.owner_actor_id", "s.owner_team_id"); sees != "" {
		w.Add("NOT EXISTS (SELECT 1" + members + " AND (" + sees + ") IS NOT TRUE)")
	}
	w.After(s, "c.planned_at", "c.consolidation_id")
	rows, err := exec.Query(ctx, `SELECT c.consolidation_id, c.status, c.row_version, c.customer_id, c.document_profile, c.container_type,
		coalesce(c.container_no, ''), coalesce(c.seal_no, ''), (SELECT count(*)`+current+`), ARRAY(SELECT DISTINCT s.order_id`+current+` ORDER BY 1), `+
		open+`, c.planned_by_kind, c.planned_by_id, c.planned_at, c.loaded_at, c.cancelled_at
		FROM brant_ful.container_consolidation c WHERE `+w.SQL()+` ORDER BY c.planned_at DESC, c.consolidation_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ConsolidationListRow, error) {
		var r ConsolidationListRow
		var loaded, cancelled *time.Time
		err := row.Scan(&r.ID, &r.Status, &r.RowVersion, &r.CustomerID, &r.Profile, &r.ContainerType, &r.ContainerNo, &r.SealNo, &r.Shipments, &r.OrderIDs,
			&r.ReviewOpen, &r.PlannedKind, &r.PlannedID, &r.PlannedAt, &loaded, &cancelled)
		r.PlannedAt = kernel.Instant(r.PlannedAt)
		if loaded != nil {
			r.LoadedAt = kernel.Instant(*loaded)
		}
		if cancelled != nil {
			r.CancelledAt = kernel.Instant(*cancelled)
		}
		return r, err
	})
}
