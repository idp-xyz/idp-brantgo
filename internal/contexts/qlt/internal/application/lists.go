package application

import (
	"context"
	"errors"
	"slices"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/domain/inspection"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads (api/lists.go), audited under qlt.read. Each follows its read by ID:
//
//   - The owner within the caller's data scope decides in the query what the caller sees at all
//     (the read by ID's NOT_FOUND).
//   - What the read by ID asks before its transaction — whether the caller reads the subject where
//     it lives and, for an inspection, its standard and every source it cites in EVD — is asked for
//     the rows the list scans, between its own transactions. A row the read by ID would refuse, and
//     a row that cannot be judged because the question failed (a subject whose owner does not
//     answer: manufacturing switched off, a lookup that is not wired), is restricted: listed with
//     nothing but what identifies it when the query has no filter, and not listed at all when it
//     has one (listquery.Scan). A question that fails never fails the list: only the list's own
//     query does.
//   - The rows are scanned under the list's own permission and the page is read again by ID in
//     the audited read (listquery.Run).

// refuseList audits a list query that failed validation and returns the refusal.
func (s Service) refuseList(ctx context.Context, command string, validation error) error {
	if rej, ok := kernel.AsRejection(validation); ok {
		if aerr := s.Ledger.AuditRejected(ctx, command, "", rej.Code); aerr != nil {
			return errors.Join(validation, aerr)
		}
	}
	return validation
}

// readableSubjects asks, between QLT's transactions, which of the subjects refs the caller reads
// where they live (subjectReadable for the subjects of a page), each once. The subjects of a kind
// are asked together, so that an owner that does not answer (manufacturing switched off) leaves
// only its own subjects unjudged; when the owner refuses a batch, its subjects are asked one by
// one. A subject that could not be asked about is not readable.
func (s Service) readableSubjects(ctx context.Context, refs []api.SubjectRef) map[api.SubjectRef]bool {
	byKind := map[string][]api.SubjectRef{}
	for _, r := range refs {
		if !slices.Contains(byKind[r.Kind], r) {
			byKind[r.Kind] = append(byKind[r.Kind], r)
		}
	}
	out := map[api.SubjectRef]bool{}
	for _, asked := range byKind {
		for chunk := range slices.Chunk(asked, api.MaxLookup) {
			got, err := s.Upstream.Subjects.ResolveSubjects(ctx, chunk)
			if err != nil && len(chunk) > 1 {
				for _, ref := range chunk {
					if one, err := s.Upstream.Subjects.ResolveSubjects(ctx, []api.SubjectRef{ref}); err == nil {
						if _, ok := one[ref]; ok {
							out[ref] = true
						}
					}
				}
				continue
			}
			if err != nil {
				continue
			}
			for ref := range got {
				out[ref] = true
			}
		}
	}
	return out
}

// readableSources asks EVD which of the sources ids the caller reads, with their content hashes
// (sources for the sources of a page), each once. A caller EVD refuses outright (no evd.read) reads
// none, and neither does a question that fails: the inspections that cite them are not readable.
func (s Service) readableSources(ctx context.Context, ids []string) map[string]string {
	slices.Sort(ids)
	out := map[string]string{}
	for chunk := range slices.Chunk(slices.Compact(ids), api.MaxLookup) {
		found, err := s.sources(ctx, chunk)
		if err != nil {
			continue
		}
		for id, hash := range found {
			out[id] = hash
		}
	}
	return out
}

func version(n int64) *int64 { return &n }

func subjectOfRow(kind, id, line string) api.SubjectRef {
	return api.SubjectRef{Kind: kind, ID: id, LineID: line}
}

// inspectionRow is an inspection of a list with, while it is scanned, what it cites.
type inspectionRow struct {
	postgres.InspectionListRow
	loaded           bool
	standard, sha256 string
	cited            []string
}

// ListInspections returns a page of the inspections the caller sees, most recently recorded first,
// audited as inspection.list (api/lists.go). A query that fails validation is refused and audited.
//
// What inspection.get re-checks of one inspection is checked for the inspections the list scans.
// An inspection passes at the row version it had then: a disposition adds sources to what it cites,
// so one that changed before the audited read is restricted until the next read. The inspections of
// a round are loaded in two statements, and each distinct subject and source is asked about once.
func (s Service) ListInspections(ctx context.Context, q api.InspectionListQuery) (api.InspectionPage, error) {
	if err := q.Validate(); err != nil {
		return api.InspectionPage{}, s.refuseList(ctx, api.CommandListInspections, err)
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	f := postgres.InspectionFilter{Status: q.Status, Nonconforming: q.Nonconforming, SubjectKind: q.SubjectKind, SubjectID: q.SubjectID,
		SubjectLineID: q.SubjectLineID, SupplierID: q.SupplierID, OrderID: q.OrderID, Number: q.Number, Search: q.Search}
	f.From, f.Until = q.Period()
	rows, next, err := listquery.Run(ctx, s.Ledger, listquery.Read[inspectionRow]{Command: api.CommandListInspections,
		Size: kernel.ListSize(q.Limit), After: pos, Filtered: q != (api.InspectionListQuery{After: q.After, Limit: q.Limit}),
		List: func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight, ids []string) ([]inspectionRow, error) {
			by := f
			by.IDs = ids
			sc := scope(ctx)
			rows, err := postgres.ListInspections(ctx, exec, sc, by, sight)
			if err != nil {
				return nil, err
			}
			out := make([]inspectionRow, len(rows))
			for i, r := range rows {
				out[i].InspectionListRow = r
			}
			if ids != nil {
				return out, nil // the audited read compares row versions and judges nothing
			}
			load := make([]string, len(rows))
			for i, r := range rows {
				load[i] = r.ID
			}
			stored, err := postgres.LoadInspectionsCited(ctx, exec, sc, load)
			for n := range out {
				i := stored[out[n].ID]
				if i == nil || i.RowVersion != out[n].RowVersion {
					continue
				}
				cited := append([]string{i.Standard.ID}, i.Evidence...)
				if i.Disposition != nil {
					cited = append(cited, i.Disposition.Evidence...)
				}
				out[n].loaded, out[n].standard, out[n].sha256 = true, i.Standard.ID, i.Standard.SHA256
				out[n].cited = append(cited, i.Apparel.Sources()...)
			}
			return out, err
		},
		Judge: func(ctx context.Context, rows []inspectionRow) []bool {
			var refs []api.SubjectRef
			var sourceIDs []string
			for _, r := range rows {
				refs, sourceIDs = append(refs, subjectOfRow(r.SubjectKind, r.SubjectID, r.SubjectLineID)), append(sourceIDs, r.cited...)
			}
			subjects, found := s.readableSubjects(ctx, refs), s.readableSources(ctx, sourceIDs)
			full := make([]bool, len(rows))
			for i, r := range rows {
				full[i] = r.loaded && subjects[subjectOfRow(r.SubjectKind, r.SubjectID, r.SubjectLineID)] &&
					inspection.Readable(r.cited, found, "/id") == nil && found[r.standard] == r.sha256
			}
			return full
		},
		Same: func(judged, now inspectionRow) bool { return judged.RowVersion == now.RowVersion },
		Key:  func(r inspectionRow) kernel.ListCursor { return kernel.ListCursor{At: r.RecordedAt, ID: r.ID} },
	})
	if err != nil {
		return api.InspectionPage{}, err
	}
	out := api.InspectionPage{Inspections: []api.InspectionSummary{}, Next: next}
	for _, l := range rows {
		r := l.Row
		e := api.InspectionSummary{InspectionID: r.ID, Restricted: !l.Full, OwnerActorID: r.OwnerActor, RecordedAt: r.RecordedAt}
		if l.Full {
			e.Number, e.Status, e.RowVersion, e.SubjectKind, e.SubjectID, e.SubjectLineID = r.Number, r.Status, version(r.RowVersion), r.SubjectKind, r.SubjectID, r.SubjectLineID
			e.SupplierID, e.OrderID, e.OrderLineID, e.SkuID, e.UnitID = r.SupplierID, r.OrderID, r.OrderLineID, r.SkuID, r.UnitID
			e.InspectedQuantity, e.ConformingQuantity, e.NonconformingQuantity = r.Inspected, r.Conforming, r.Nonconforming
			e.SamplingMethod, e.InspectorKind, e.InspectorActorID, e.AgencyPartyID = r.SamplingMethod, r.InspectorKind, r.InspectorActor, r.AgencyParty
			e.InspectedAt, e.SupersedesInspectionID, e.SupersededByInspectionID = r.InspectedAt, r.Supersedes, r.SupersededBy
			e.DisposedAt, e.SupersededAt = r.DisposedAt, r.SupersededAt
		}
		out.Inspections = append(out.Inspections, e)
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
	f := postgres.ReleaseFilter{Status: q.Status, SubjectKind: q.SubjectKind, SubjectID: q.SubjectID, SubjectLineID: q.SubjectLineID,
		SupplierID: q.SupplierID, OrderID: q.OrderID, InspectionID: q.InspectionID, Search: q.Search}
	subject := func(r postgres.ReleaseListRow) api.SubjectRef {
		return subjectOfRow(r.SubjectKind, r.SubjectID, r.SubjectLineID)
	}
	rows, next, err := listquery.Run(ctx, s.Ledger, listquery.Read[postgres.ReleaseListRow]{Command: api.CommandListReleases,
		Size: kernel.ListSize(q.Limit), After: pos, Filtered: q != (api.ReleaseListQuery{After: q.After, Limit: q.Limit}),
		List: func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight, ids []string) ([]postgres.ReleaseListRow, error) {
			by := f
			by.IDs = ids
			return postgres.ListReleases(ctx, exec, scope(ctx), by, sight)
		},
		Judge: func(ctx context.Context, rows []postgres.ReleaseListRow) []bool {
			refs := make([]api.SubjectRef, len(rows))
			for i, r := range rows {
				refs[i] = subject(r)
			}
			subjects, full := s.readableSubjects(ctx, refs), make([]bool, len(rows))
			for i, r := range rows {
				full[i] = subjects[subject(r)]
			}
			return full
		},
		Same: func(judged, now postgres.ReleaseListRow) bool { return subject(judged) == subject(now) },
		Key:  func(r postgres.ReleaseListRow) kernel.ListCursor { return kernel.ListCursor{At: r.GrantedAt, ID: r.ID} },
	})
	if err != nil {
		return api.ReleasePage{}, err
	}
	out := api.ReleasePage{Releases: []api.ReleaseSummary{}, Next: next}
	for _, l := range rows {
		r := l.Row
		e := api.ReleaseSummary{ReleaseID: r.ID, Restricted: !l.Full, OwnerActorID: r.OwnerActor, GrantedAt: r.GrantedAt}
		if l.Full {
			e.Status, e.RowVersion, e.SubjectKind, e.SubjectID, e.SubjectLineID = r.Status, version(r.RowVersion), r.SubjectKind, r.SubjectID, r.SubjectLineID
			e.SupplierID, e.OrderID, e.OrderLineID, e.SkuID, e.UnitID = r.SupplierID, r.OrderID, r.OrderLineID, r.SkuID, r.UnitID
			e.Quantity, e.ConcessionQuantity, e.ValidFrom, e.ValidUntil = r.Quantity, r.Concession, r.ValidFrom, r.ValidUntil
			e.InspectionIDs, e.RevokedAt = r.InspectionIDs, r.RevokedAt
		}
		out.Releases = append(out.Releases, e)
	}
	return out, nil
}
