package application

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/domain/inspection"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/domain/release"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The worklist asks PUR for workStep commitments at a time and stops after workSteps: a commitment stays confirmed when all of it is
// inspected, released and shipped, so most of those of a company that has traded for years wait for nothing.
const (
	workStep  = 50
	workSteps = 6
)

// ListSubjects returns a page of the purchase commitments that wait for quality, audited as inspection_subject.list
// (api/lists.go). PUR says, between QLT's transactions, which commitments there are and what each line buys now; QLT adds what
// its own records count of each line, as inspection_subject.get does. The audited read judges the page once more: what was
// inspected or released meanwhile is not in the answer.
func (s Service) ListSubjects(ctx context.Context, q api.SubjectListQuery) (api.SubjectPage, error) {
	if err := q.Validate(); err != nil {
		return api.SubjectPage{}, s.refuseList(ctx, api.CommandListSubjects, err)
	}
	if s.Upstream.Work == nil {
		return api.SubjectPage{}, s.refuseList(ctx, api.CommandListSubjects, api.Reject(api.CodeDependencyNotSupported, "/", ErrSubjectsNotWired.Error()))
	}
	after, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size, next := kernel.ListSize(q.Limit), ""
	var found []Work
	for step := 0; step < workSteps && len(found) < size; step++ {
		var work []Work
		more := false
		// The permission is asked before PUR is; the audited read below refuses the caller too, and records it.
		err := s.Ledger.Lookup(ctx, api.CommandListSubjects, func(context.Context, bentopg.Executor, authorization.Decision) error { return nil })
		if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodePermissionDenied {
			break
		}
		if err == nil {
			work, more, err = s.Upstream.Work.ListSubjects(ctx, q.SupplierID, q.OrderID, after, workStep)
		}
		if err == nil {
			err = s.Ledger.Lookup(ctx, api.CommandListSubjects, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
				standing, err := standingOf(ctx, exec, work)
				if err != nil {
					return err
				}
				for i, w := range work {
					if len(found) == size {
						work, more = work[:i], true
						break
					}
					if waiting(w, standing, q.Waiting) != nil {
						found = append(found, w)
					}
				}
				return nil
			})
		}
		if err != nil {
			return api.SubjectPage{}, err
		}
		if next = ""; !more || len(work) == 0 {
			break
		}
		after = &work[len(work)-1].At
		next = after.String()
	}
	out := api.SubjectPage{Subjects: []api.SubjectSummary{}, Next: next}
	err := s.Ledger.Read(ctx, api.CommandListSubjects, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		out.Subjects = out.Subjects[:0]
		standing, err := standingOf(ctx, exec, found)
		if err != nil {
			return err
		}
		for _, w := range found {
			if e := waiting(w, standing, q.Waiting); e != nil {
				out.Subjects = append(out.Subjects, *e)
			}
		}
		return nil
	})
	if err != nil {
		return api.SubjectPage{}, err
	}
	return out, nil
}

// standing is what QLT recorded of the lines of some commitments.
type standing struct {
	inspections map[inspection.SubjectRef][]*inspection.Inspection
	releases    map[inspection.SubjectRef][]*release.Release
}

func standingOf(ctx context.Context, exec bentopg.Executor, work []Work) (standing, error) {
	var out standing
	if len(work) == 0 {
		return out, nil
	}
	ids := make([]string, len(work))
	for i, w := range work {
		ids[i] = w.At.ID
	}
	var err error
	if out.inspections, err = postgres.LoadInspectionsOf(ctx, exec, scope(ctx), api.SubjectCommitmentLine, ids); err == nil {
		out.releases, err = postgres.LoadReleasesOf(ctx, exec, scope(ctx), api.SubjectCommitmentLine, ids)
	}
	return out, err
}

// waiting returns what of w waits (for the kind named, or for either), nil when nothing does.
func waiting(w Work, at standing, kind string) *api.SubjectSummary {
	e := &api.SubjectSummary{SubjectKind: api.SubjectCommitmentLine, SubjectID: w.At.ID, PONumber: w.PONumber, UpdatedAt: w.At.At}
	for n, p := range w.Lines {
		subject, err := subjectOf(p)
		if err != nil {
			continue // it buys nothing (any more)
		}
		is, rs, spec := at.inspections[subject.Ref], at.releases[subject.Ref], subject.Spec()
		covered, conforming, _ := inspection.Totals(is, spec)
		releasable := release.Releasable(is, rs, spec)
		inspect, let := covered.Cmp(subject.Quantity) < 0, releasable.Sign() > 0
		if (kind == api.WaitingInspection && !inspect) || (kind == api.WaitingRelease && !let) || (!inspect && !let) {
			continue
		}
		e.SupplierID, e.OrderID = p.SupplierID, p.OrderID
		if d := w.Dates[n]; d != "" && (e.SupplierDate == "" || d < e.SupplierDate) {
			e.SupplierDate = d
		}
		e.Lines = append(e.Lines, api.SubjectLine{SubjectLineID: p.Ref.LineID, SkuID: p.SkuID, UnitID: p.UnitID, Quantity: postgres.Text(subject.Quantity),
			Inspected: postgres.Text(covered), Conforming: postgres.Text(conforming), Conceded: postgres.Text(inspection.Concessions(is, spec)),
			Released: postgres.Text(release.Released(rs, is, spec)), Releasable: postgres.Text(releasable)})
	}
	if len(e.Lines) == 0 {
		return nil
	}
	return e
}
