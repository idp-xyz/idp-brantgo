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
// The subject carries the document profile MFG states of the order the operation serves (S7-03,
// design 5.4, which names subcontract orders beside purchase commitments): MFG reads it from TRD's
// OrderProfile v1, so garments a subcontractor made for an apparel order take apparel checks and
// are judged at release like a purchase commitment line.
//
// A subject that states no profile says why, and is never taken for generic when apparel checks
// are offered: ProfileCode is DEPENDENCY_NOT_SUPPORTED and QLT refuses the checks with the reason.
// There are two such subjects. A subcontract issued without a demand commitment names its order
// unverified (S6), so TRD may have no such order: the subcontract serves no sales order, MFG says
// so, and the subject states no profile for MFG's reason. Its release is decided by QLT-INV-001 as
// before S7-03; it cannot ship a line of an apparel order, because FUL requires a release to be of
// the order line it ships. And an MFG composed without its port to TRD states nothing at all
// (MFGProfileReason).
type MFG struct{ Subjects mfgapi.Queries }

// MFGProfileReason says why a subcontract operation of an MFG without TRD's OrderProfile v1 states
// no document profile.
const MFGProfileReason = "MFG's InspectionSubject v1 states no document profile of the order the subcontract operation serves: MFG is composed without TRD's OrderProfile v1"

// MFGNoOrderReason says why a subcontract operation whose order TRD does not have states no
// document profile; MFG's own reason follows it.
const MFGNoOrderReason = "The subcontract operation serves no sales order TRD has, so it has no document profile"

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
		subject := application.Subject{Ref: r, Revision: s.Revision, Hash: s.Hash, Status: s.Status, Code: s.Code,
			SupplierID: s.FactoryID, OrderID: s.OrderID, OrderRevision: s.OrderRevision, OrderHash: s.OrderHash,
			OrderLineID: s.OrderLineID, SkuID: s.SkuID, SpecRevision: s.SpecRevision, UnitID: s.UnitID,
			UnitRevision: s.UnitRevision, Quantity: s.Quantity}
		switch {
		case s.ProfileCode != "":
			subject.ProfileCode, subject.ProfileReason = api.CodeDependencyNotSupported, MFGNoOrderReason+" ("+s.ProfileReason+")"
		case s.DocumentProfile != "":
			subject.DocumentProfile = s.DocumentProfile
		default:
			subject.ProfileCode, subject.ProfileReason = api.CodeDependencyNotSupported, MFGProfileReason
		}
		out[r] = subject
	}
	return out, nil
}
