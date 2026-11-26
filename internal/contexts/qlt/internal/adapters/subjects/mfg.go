package subjects

import (
	"context"

	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/application"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// MFG answers QLT's subjects of kind mfg_subcontract_operation from MFG's InspectionSubject v1
// (Context Map R25). A subcontract MFG does not show the caller is absent. A cancelled subcontract
// is present with Code INVALID_STATE, so QLT treats it as stale. A progress claim is not a subject.
//
// The subject states no document profile (S7-03, design 5.4): MFG's InspectionSubject v1 names the
// order a subcontract operation serves and not that order's profile; MFG's only upstream is PUR
// (R23), which publishes no profile by order, and the subject names no purchase commitment line PUR
// could be asked about (a subcontract's demand commitment is optional and is not part of the
// subject). So ProfileCode is DEPENDENCY_NOT_SUPPORTED with MFGProfileReason, and QLT refuses
// apparel checks on a subcontract operation with that reason instead of taking it for generic.
type MFG struct{ Subjects mfgapi.Queries }

// MFGProfileReason says why a subcontract operation states no document profile.
const MFGProfileReason = "MFG's InspectionSubject v1 does not state the document profile of the order a subcontract operation serves"

// ResolveSubjects asks MFG for the subcontract operations among refs.
func (m MFG) ResolveSubjects(ctx context.Context, refs []api.SubjectRef) (map[api.SubjectRef]application.Subject, error) {
	out := map[api.SubjectRef]application.Subject{}
	if m.Subjects == nil {
		return nil, application.ErrSubjectsNotWired
	}
	for _, r := range refs {
		if r.Kind != api.SubjectSubcontractOperation {
			continue
		}
		s, err := m.Subjects.ResolveInspectionSubject(ctx, r.ID, r.LineID)
		if err != nil {
			if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodeNotFound {
				continue
			}
			return nil, err
		}
		out[r] = application.Subject{Ref: r, Revision: s.Revision, Hash: s.Hash, Status: s.Status, Code: s.Code,
			SupplierID: s.FactoryID, OrderID: s.OrderID, OrderRevision: s.OrderRevision, OrderHash: s.OrderHash,
			OrderLineID: s.OrderLineID, SkuID: s.SkuID, SpecRevision: s.SpecRevision, UnitID: s.UnitID,
			UnitRevision: s.UnitRevision, Quantity: s.Quantity, ProfileCode: api.CodeDependencyNotSupported, ProfileReason: MFGProfileReason}
	}
	return out, nil
}
