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
// A subject whose profile could not be learned says why and is never taken for generic.
//
// A subcontract issued without a demand commitment names its order unverified (S6), and order IDs
// are the client's to choose, so TRD may not have the order — yet. MFG says so, and the subject
// carries REFERENCE_INVALID with MFG's reason, as a PUR line does: QLT takes no apparel checks on it
// and grants no release on it. A release granted while nobody could say whether the order is
// apparel would be a release nothing judged; it would stand when the order is later prepared as an
// apparel order under that ID, and FUL would ship on it (FUL matches the order line, the
// specification, the unit and the supplier, not how the release was judged). Once TRD has the order
// the subject states its profile and is released by that profile's rules.
//
// An MFG composed without its port to TRD states nothing at all: DEPENDENCY_NOT_SUPPORTED with
// MFGProfileReason. QLT refuses apparel checks on such a subject and does not judge its release,
// as for a subject that names no order.
type MFG struct{ Subjects mfgapi.Queries }

// MFGProfileReason says why a subcontract operation of an MFG without TRD's OrderProfile v1 states
// no document profile.
const MFGProfileReason = "MFG's InspectionSubject v1 states no document profile of the order the subcontract operation serves: MFG is composed without TRD's OrderProfile v1"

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
			subject.ProfileCode, subject.ProfileReason = kernel.CodeReferenceInvalid, s.ProfileReason
		case s.DocumentProfile != "":
			subject.DocumentProfile = s.DocumentProfile
		default:
			subject.ProfileCode, subject.ProfileReason = api.CodeDependencyNotSupported, MFGProfileReason
		}
		out[r] = subject
	}
	return out, nil
}
