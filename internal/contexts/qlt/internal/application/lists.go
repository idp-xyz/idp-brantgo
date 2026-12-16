package application

import (
	"context"
	"errors"
	"slices"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/domain/inspection"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads (api/lists.go), audited under qlt.read. Each follows its read by ID in two steps:
// the owner within the caller's data scope decides in the query what is listed at all (the read by
// ID's NOT_FOUND), and what the read by ID asks before its transaction — whether the caller still
// reads the subject where it lives and, for an inspection, its standard and every source it cites
// in EVD — is asked for the objects of the page before the audited read: an object refused there,
// or one that was not asked about because it entered the page or changed in between, is listed
// restricted.

// refuseList audits a list query that failed validation and returns the refusal.
func (s Service) refuseList(ctx context.Context, command string, validation error) error {
	if rej, ok := kernel.AsRejection(validation); ok {
		if aerr := s.Ledger.AuditRejected(ctx, command, "", rej.Code); aerr != nil {
			return errors.Join(validation, aerr)
		}
	}
	return validation
}

// sightOf is d as a list query applies it.
func sightOf(d authorization.Decision, after *kernel.ListCursor, limit int) listquery.Sight {
	return listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: after, Limit: limit}
}

// readableSubjects asks, before QLT's read transaction, which of the subjects refs the caller reads
// where they live (subjectReadable for the subjects of a page).
func (s Service) readableSubjects(ctx context.Context, refs []api.SubjectRef) (map[api.SubjectRef]bool, error) {
	var asked []api.SubjectRef
	for _, r := range refs {
		if !slices.Contains(asked, r) {
			asked = append(asked, r)
		}
	}
	out := map[api.SubjectRef]bool{}
	for chunk := range slices.Chunk(asked, api.MaxLookup) {
		got, err := s.subjects(ctx, chunk, "/")
		if err != nil {
			return nil, err
		}
		for ref := range got {
			out[ref] = true
		}
	}
	return out, nil
}

// readableSources asks EVD which of the sources ids the caller reads, with their content hashes
// (sources for the sources of a page). A caller EVD refuses outright (no evd.read) reads none: the
// read by ID of every inspection refuses that caller, and the list lists them restricted.
func (s Service) readableSources(ctx context.Context, ids []string) (map[string]string, error) {
	slices.Sort(ids)
	out := map[string]string{}
	for chunk := range slices.Chunk(slices.Compact(ids), api.MaxLookup) {
		found, err := s.sources(ctx, chunk)
		if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodePermissionDenied {
			return map[string]string{}, nil
		}
		if err != nil {
			return nil, err
		}
		for id, hash := range found {
			out[id] = hash
		}
	}
	return out, nil
}

func version(n int64) *int64 { return &n }

// ListInspections returns a page of the inspections the caller sees, most recently recorded first,
// audited as inspection.list (api/lists.go). A query that fails validation is refused and audited.
//
// What inspection.get re-checks of one inspection is checked for the inspections of the page before
// the audited read. An inspection passes at the row version it had then: a disposition adds sources
// to what it cites, so one that changed in between is listed restricted until the next read.
func (s Service) ListInspections(ctx context.Context, q api.InspectionListQuery) (api.InspectionPage, error) {
	if err := q.Validate(); err != nil {
		return api.InspectionPage{}, s.refuseList(ctx, api.CommandListInspections, err)
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	f := postgres.InspectionFilter{Status: q.Status, Nonconforming: q.Nonconforming, SubjectKind: q.SubjectKind, SubjectID: q.SubjectID,
		SubjectLineID: q.SubjectLineID, SupplierID: q.SupplierID, OrderID: q.OrderID, Number: q.Number, Search: q.Search}
	f.From, f.Until = q.Period()
	type cited struct {
		version               int64
		subject               api.SubjectRef
		standard, standardSHA string
		sources               []string
	}
	page := map[string]cited{}
	var refs []api.SubjectRef
	var sourceIDs []string
	if err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		sc := scope(ctx)
		rows, err := postgres.ListInspections(ctx, exec, sc, f, sightOf(d, pos, size))
		if err != nil {
			return err
		}
		for _, r := range rows {
			i, err := postgres.LoadInspection(ctx, exec, sc, r.ID, postgres.NoLock)
			if err != nil {
				return err
			}
			if i == nil {
				continue
			}
			c := cited{version: i.RowVersion, subject: apiRef(i.Subject.Ref), standard: i.Standard.ID, standardSHA: i.Standard.SHA256, sources: append([]string{i.Standard.ID}, i.Evidence...)}
			if i.Disposition != nil {
				c.sources = append(c.sources, i.Disposition.Evidence...)
			}
			c.sources = append(c.sources, i.Apparel.Sources()...)
			page[r.ID], refs, sourceIDs = c, append(refs, c.subject), append(sourceIDs, c.sources...)
		}
		return nil
	}); err != nil {
		return api.InspectionPage{}, err
	}
	subjects, err := s.readableSubjects(ctx, refs)
	if err != nil {
		return api.InspectionPage{}, err
	}
	found, err := s.readableSources(ctx, sourceIDs)
	if err != nil {
		return api.InspectionPage{}, err
	}
	reads := func(id string, rowVersion int64) bool {
		c, asked := page[id]
		return asked && c.version == rowVersion && subjects[c.subject] && inspection.Readable(c.sources, found, "/id") == nil &&
			found[c.standard] == c.standardSHA
	}
	var out api.InspectionPage
	err = s.Ledger.Read(ctx, api.CommandListInspections, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListInspections(ctx, exec, scope(ctx), f, sightOf(d, pos, size+1))
		if err != nil {
			return err
		}
		out = api.InspectionPage{Inspections: []api.InspectionSummary{}}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].RecordedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			e := api.InspectionSummary{InspectionID: r.ID, Restricted: !reads(r.ID, r.RowVersion), OwnerActorID: r.OwnerActor, RecordedAt: r.RecordedAt}
			if !e.Restricted {
				e.Number, e.Status, e.RowVersion, e.SubjectKind, e.SubjectID, e.SubjectLineID = r.Number, r.Status, version(r.RowVersion), r.SubjectKind, r.SubjectID, r.SubjectLineID
				e.SupplierID, e.OrderID, e.OrderLineID, e.SkuID, e.UnitID = r.SupplierID, r.OrderID, r.OrderLineID, r.SkuID, r.UnitID
				e.InspectedQuantity, e.ConformingQuantity, e.NonconformingQuantity = r.Inspected, r.Conforming, r.Nonconforming
				e.SamplingMethod, e.InspectorKind, e.InspectorActorID, e.AgencyPartyID = r.SamplingMethod, r.InspectorKind, r.InspectorActor, r.AgencyParty
				e.InspectedAt, e.SupersedesInspectionID, e.SupersededByInspectionID = r.InspectedAt, r.Supersedes, r.SupersededBy
				e.DisposedAt, e.SupersededAt = r.DisposedAt, r.SupersededAt
			}
			out.Inspections = append(out.Inspections, e)
		}
		return nil
	})
	if err != nil {
		return api.InspectionPage{}, err
	}
	return out, nil
}

// ListReleases returns a page of the quality releases the caller sees, most recently granted first,
// audited as quality_release.list (api/lists.go). A query that fails validation is refused and
// audited. A release's subject never changes, so a release is judged by its subject.
func (s Service) ListReleases(ctx context.Context, q api.ReleaseListQuery) (api.ReleasePage, error) {
	if err := q.Validate(); err != nil {
		return api.ReleasePage{}, s.refuseList(ctx, api.CommandListReleases, err)
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	f := postgres.ReleaseFilter{Status: q.Status, SubjectKind: q.SubjectKind, SubjectID: q.SubjectID, SubjectLineID: q.SubjectLineID,
		SupplierID: q.SupplierID, OrderID: q.OrderID, InspectionID: q.InspectionID, Search: q.Search}
	var refs []api.SubjectRef
	if err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListReleases(ctx, exec, scope(ctx), f, sightOf(d, pos, size))
		for _, r := range rows {
			refs = append(refs, api.SubjectRef{Kind: r.SubjectKind, ID: r.SubjectID, LineID: r.SubjectLineID})
		}
		return err
	}); err != nil {
		return api.ReleasePage{}, err
	}
	subjects, err := s.readableSubjects(ctx, refs)
	if err != nil {
		return api.ReleasePage{}, err
	}
	var out api.ReleasePage
	err = s.Ledger.Read(ctx, api.CommandListReleases, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListReleases(ctx, exec, scope(ctx), f, sightOf(d, pos, size+1))
		if err != nil {
			return err
		}
		out = api.ReleasePage{Releases: []api.ReleaseSummary{}}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].GrantedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			e := api.ReleaseSummary{ReleaseID: r.ID, OwnerActorID: r.OwnerActor, GrantedAt: r.GrantedAt,
				Restricted: !subjects[api.SubjectRef{Kind: r.SubjectKind, ID: r.SubjectID, LineID: r.SubjectLineID}]}
			if !e.Restricted {
				e.Status, e.RowVersion, e.SubjectKind, e.SubjectID, e.SubjectLineID = r.Status, version(r.RowVersion), r.SubjectKind, r.SubjectID, r.SubjectLineID
				e.SupplierID, e.OrderID, e.OrderLineID, e.SkuID, e.UnitID = r.SupplierID, r.OrderID, r.OrderLineID, r.SkuID, r.UnitID
				e.Quantity, e.ConcessionQuantity, e.ValidFrom, e.ValidUntil = r.Quantity, r.Concession, r.ValidFrom, r.ValidUntil
				e.InspectionIDs, e.RevokedAt = r.InspectionIDs, r.RevokedAt
			}
			out.Releases = append(out.Releases, e)
		}
		return nil
	})
	if err != nil {
		return api.ReleasePage{}, err
	}
	return out, nil
}
