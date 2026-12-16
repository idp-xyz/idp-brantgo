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
//     a row whose question was answered with a refusal (a subject whose owner is switched off or
//     not wired, a caller EVD refuses), is restricted: listed with nothing but what identifies it
//     when the query has no filter, and not listed at all when it has one (listquery.Scan). A
//     question that could not be asked at all — the other context failed or timed out — fails the
//     list, filtered or not: a failure to ask is not a refusal, and a worklist must not look
//     finished because another context was down.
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

// decided reports whether err is an answer of the context that was asked — a refusal, or the
// subjects' owner not being wired into the process — rather than a failure to ask it.
func decided(err error) bool {
	_, rejection := kernel.AsRejection(err)
	return rejection || errors.Is(err, ErrSubjectsNotWired)
}

// readableSubjects asks, between QLT's transactions, which of the subjects refs the caller reads
// where they live (subjectReadable for the subjects of a page), each once. The subjects of a kind
// are asked together, so that an owner that refuses (manufacturing switched off) leaves only its
// own subjects not readable; when the owner refuses a batch, its subjects are asked one by one.
// silent remembers, for the length of one list read, the kinds whose owner refused everything —
// three subjects one after the other — so that the rounds that follow do not ask it again; none
// says that every kind is silent. A question that could not be asked — the owner failed, timed
// out — is an error: a failure to ask is not a refusal, and the list fails.
func (s Service) readableSubjects(ctx context.Context, refs []api.SubjectRef, silent map[string]bool) (readable map[api.SubjectRef]bool, none bool, err error) {
	byKind := map[string][]api.SubjectRef{}
	for _, r := range refs {
		if !silent[r.Kind] && !slices.Contains(byKind[r.Kind], r) {
			byKind[r.Kind] = append(byKind[r.Kind], r)
		}
	}
	readable = map[api.SubjectRef]bool{}
	for kind, asked := range byKind {
		for chunk := range slices.Chunk(asked, api.MaxLookup) {
			got, err := s.Upstream.Subjects.ResolveSubjects(ctx, chunk)
			if err == nil {
				for ref := range got {
					readable[ref] = true
				}
				continue
			}
			if !decided(err) {
				return nil, false, err
			}
			answered := false
			for n, ref := range chunk {
				one, err := s.Upstream.Subjects.ResolveSubjects(ctx, []api.SubjectRef{ref})
				if err != nil && !decided(err) {
					return nil, false, err
				}
				if answered = answered || err == nil; err == nil {
					if _, ok := one[ref]; ok {
						readable[ref] = true
					}
				}
				if n == 2 && !answered {
					break
				}
			}
			if !answered {
				silent[kind] = true
				break
			}
		}
	}
	return readable, len(silent) == len(api.SubjectKinds), nil
}

// readableSources asks EVD which of the sources ids the caller reads, with their content hashes
// (sources for the sources of a page), each once. A caller EVD refuses (no evd.read) reads none:
// refused says so — every inspection cites its standard, so that refusal decides for all of them.
// A question that could not be asked is an error.
func (s Service) readableSources(ctx context.Context, ids []string) (found map[string]string, refused bool, err error) {
	slices.Sort(ids)
	found = map[string]string{}
	for chunk := range slices.Chunk(slices.Compact(ids), api.MaxLookup) {
		got, err := s.sources(ctx, chunk)
		if err != nil && !decided(err) {
			return nil, false, err
		}
		if err != nil {
			return map[string]string{}, true, nil
		}
		for id, hash := range got {
			found[id] = hash
		}
	}
	return found, false, nil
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
	silent := map[string]bool{} // the kinds of subject whose owner does not answer during this read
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
		Judge: func(ctx context.Context, rows []inspectionRow) ([]bool, bool, error) {
			var refs []api.SubjectRef
			var sourceIDs []string
			for _, r := range rows {
				refs, sourceIDs = append(refs, subjectOfRow(r.SubjectKind, r.SubjectID, r.SubjectLineID)), append(sourceIDs, r.cited...)
			}
			full := make([]bool, len(rows))
			found, refused, err := s.readableSources(ctx, sourceIDs)
			if err != nil || refused {
				return full, refused, err // EVD refuses the caller: nothing an inspection cites is readable, the subjects need not be asked
			}
			subjects, none, err := s.readableSubjects(ctx, refs, silent)
			if err != nil {
				return nil, false, err
			}
			for i, r := range rows {
				full[i] = r.loaded && subjects[subjectOfRow(r.SubjectKind, r.SubjectID, r.SubjectLineID)] &&
					inspection.Readable(r.cited, found, "/id") == nil && found[r.standard] == r.sha256
			}
			return full, none, nil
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
	silent := map[string]bool{} // the kinds of subject whose owner does not answer during this read
	rows, next, err := listquery.Run(ctx, s.Ledger, listquery.Read[postgres.ReleaseListRow]{Command: api.CommandListReleases,
		Size: kernel.ListSize(q.Limit), After: pos, Filtered: q != (api.ReleaseListQuery{After: q.After, Limit: q.Limit}),
		List: func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight, ids []string) ([]postgres.ReleaseListRow, error) {
			by := f
			by.IDs = ids
			return postgres.ListReleases(ctx, exec, scope(ctx), by, sight)
		},
		Judge: func(ctx context.Context, rows []postgres.ReleaseListRow) ([]bool, bool, error) {
			refs := make([]api.SubjectRef, len(rows))
			for i, r := range rows {
				refs[i] = subject(r)
			}
			subjects, none, err := s.readableSubjects(ctx, refs, silent)
			full := make([]bool, len(rows))
			for i, r := range rows {
				full[i] = subjects[subject(r)]
			}
			return full, none, err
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
