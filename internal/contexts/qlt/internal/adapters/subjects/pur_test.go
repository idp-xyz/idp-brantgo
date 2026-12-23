package subjects

import (
	"context"
	"testing"

	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

type lines struct {
	asked []purapi.CommitmentLineRef
	have  map[purapi.CommitmentLineRef]purapi.CommitmentLine
}

// ListInspectionSubjects answers one commitment with the lines, and that others follow.
func (l *lines) ListInspectionSubjects(_ context.Context, q purapi.InspectionSubjectQuery) (purapi.InspectionSubjectPage, error) {
	c := purapi.SubjectCommitment{At: kernel.ListCursor{ID: "c.1"}}
	for _, x := range l.have {
		c.Lines = append(c.Lines, x)
	}
	return purapi.InspectionSubjectPage{Commitments: []purapi.SubjectCommitment{c}, More: q.Limit == 1}, nil
}

func (l *lines) ResolveCommitmentLines(_ context.Context, refs []purapi.CommitmentLineRef) (map[purapi.CommitmentLineRef]purapi.CommitmentLine, error) {
	l.asked = refs
	out := map[purapi.CommitmentLineRef]purapi.CommitmentLine{}
	for _, r := range refs {
		if v, ok := l.have[r]; ok {
			out[r] = v
		}
	}
	return out, nil
}

// QLT's subject is the PUR commitment line as InspectionSubject v1 states it (R24): the quantity is
// what was bought, the content hash the committed draft's; other subject kinds are never asked.
func TestPURSubjectsMapCommitmentLines(t *testing.T) {
	ref := purapi.CommitmentLineRef{CommitmentID: "commitment.1", OrderLineID: "L1"}
	l := &lines{have: map[purapi.CommitmentLineRef]purapi.CommitmentLine{ref: {Ref: ref, Status: "issued", RowVersion: 3, DraftHash: "h",
		OrderID: "order.1", OrderRevision: 2, OrderHash: "o", SupplierID: "supplier.1", SkuID: "sku.1", SpecRevision: 1, UnitID: "PCS",
		UnitRevision: 1, AllocatedQuantity: "120", PurchaseQuantity: "130"}}}
	want := api.SubjectRef{Kind: api.SubjectCommitmentLine, ID: "commitment.1", LineID: "L1"}
	got, err := PUR{Lines: l}.ResolveSubjects(context.Background(), []api.SubjectRef{want, {Kind: "other", ID: "x", LineID: "L1"},
		{Kind: api.SubjectCommitmentLine, ID: "commitment.none", LineID: "L1"}})
	if err != nil || len(got) != 1 || len(l.asked) != 2 {
		t.Fatalf("%v, %v, asked %v", got, err, l.asked)
	}
	s := got[want]
	if s.Ref != want || s.Revision != 3 || s.Hash != "h" || s.Status != "issued" || s.Code != "" || s.OrderID != "order.1" || s.OrderRevision != 2 ||
		s.OrderHash != "o" || s.OrderLineID != "L1" || s.SupplierID != "supplier.1" || s.SkuID != "sku.1" || s.UnitID != "PCS" || s.Quantity != "130" {
		t.Fatalf("%+v", s)
	}
	work, more, err := PUR{Lines: l}.ListSubjects(context.Background(), "", "", nil, 1)
	if err != nil || !more || len(work) != 1 || work[0].At.ID != "c.1" || len(work[0].Lines) != 1 || work[0].Lines[0] != s || len(work[0].Dates) != 1 {
		t.Fatalf("the worklist %+v, %v, %v", work, more, err)
	}
	if got, err := (PUR{Lines: &lines{}}).ResolveSubjects(context.Background(), []api.SubjectRef{{Kind: "other"}}); err != nil || len(got) != 0 {
		t.Fatalf("%v, %v", got, err)
	}
}

// S7-03, design 5.4: the subject carries the document profile PUR states of its order, and none
// when PUR states none — QLT takes apparel checks only on a subject stated as apparel.
func TestPURSubjectsCarryTheOrdersDocumentProfile(t *testing.T) {
	apparel := purapi.CommitmentLineRef{CommitmentID: "commitment.a", OrderLineID: "L1"}
	unknown := purapi.CommitmentLineRef{CommitmentID: "commitment.u", OrderLineID: "L1"}
	l := &lines{have: map[purapi.CommitmentLineRef]purapi.CommitmentLine{
		apparel: {Ref: apparel, Status: "issued", PurchaseQuantity: "1", DocumentProfile: "apparel"},
		unknown: {Ref: unknown, Status: "issued", PurchaseQuantity: "1"}}}
	got, err := PUR{Lines: l}.ResolveSubjects(context.Background(), []api.SubjectRef{
		{Kind: api.SubjectCommitmentLine, ID: "commitment.a", LineID: "L1"}, {Kind: api.SubjectCommitmentLine, ID: "commitment.u", LineID: "L1"}})
	if err != nil || len(got) != 2 {
		t.Fatalf("%v, %v", got, err)
	}
	if a, u := got[api.SubjectRef{Kind: api.SubjectCommitmentLine, ID: "commitment.a", LineID: "L1"}],
		got[api.SubjectRef{Kind: api.SubjectCommitmentLine, ID: "commitment.u", LineID: "L1"}]; a.DocumentProfile != "apparel" || u.DocumentProfile != "" {
		t.Fatalf("%q, %q", a.DocumentProfile, u.DocumentProfile)
	}
}

// Review point 8 (S7-03): a profile PUR could not read from TRD is not passed off as a profile.
// Whatever code PUR carries, QLT's subject says REFERENCE_INVALID with PUR's reason and no profile
// name, so QLT refuses apparel checks for what happened and not as a profile mismatch.
func TestPURSubjectsSayWhenTheProfileWasNotReadable(t *testing.T) {
	hidden := purapi.CommitmentLineRef{CommitmentID: "commitment.h", OrderLineID: "L1"}
	refused := purapi.CommitmentLineRef{CommitmentID: "commitment.r", OrderLineID: "L1"}
	l := &lines{have: map[purapi.CommitmentLineRef]purapi.CommitmentLine{
		hidden:  {Ref: hidden, Status: "issued", PurchaseQuantity: "1", ProfileCode: "REFERENCE_INVALID", ProfileReason: "TRD shows the caller no order order.h"},
		refused: {Ref: refused, Status: "issued", PurchaseQuantity: "1", DocumentProfile: "apparel", ProfileCode: "PERMISSION_DENIED", ProfileReason: "TRD refused the lookup of order order.r (PERMISSION_DENIED)"}}}
	got, err := PUR{Lines: l}.ResolveSubjects(context.Background(), []api.SubjectRef{
		{Kind: api.SubjectCommitmentLine, ID: "commitment.h", LineID: "L1"}, {Kind: api.SubjectCommitmentLine, ID: "commitment.r", LineID: "L1"}})
	if err != nil || len(got) != 2 {
		t.Fatalf("%v, %v", got, err)
	}
	h := got[api.SubjectRef{Kind: api.SubjectCommitmentLine, ID: "commitment.h", LineID: "L1"}]
	if h.DocumentProfile != "" || h.ProfileCode != "REFERENCE_INVALID" || h.ProfileReason != "TRD shows the caller no order order.h" {
		t.Fatalf("%+v", h)
	}
	r := got[api.SubjectRef{Kind: api.SubjectCommitmentLine, ID: "commitment.r", LineID: "L1"}]
	if r.DocumentProfile != "" || r.ProfileCode != "REFERENCE_INVALID" || r.ProfileReason != "TRD refused the lookup of order order.r (PERMISSION_DENIED)" {
		t.Fatalf("%+v", r)
	}
}

type subcontracts struct {
	mfgapi.Queries
	profile, code, reason string
}

func (s subcontracts) ResolveInspectionSubject(context.Context, string, string) (mfgapi.InspectionSubject, error) {
	return mfgapi.InspectionSubject{SubcontractID: "sub.1", OperationID: "op.1", Status: "issued", Revision: 1, OrderID: "order.1", Quantity: "1",
		DocumentProfile: s.profile, ProfileCode: s.code, ProfileReason: s.reason}, nil
}

// S7-03 unit C, gap 1 (design 5.4, which names subcontract orders beside purchase commitments): the
// subject of a subcontract operation carries the document profile MFG states of its order, so QLT
// takes apparel checks on it and judges its release like a purchase commitment line.
func TestMFGSubjectsCarryTheOrdersDocumentProfile(t *testing.T) {
	ref := api.SubjectRef{Kind: api.SubjectSubcontractOperation, ID: "sub.1", LineID: "op.1"}
	for _, profile := range []string{"apparel", "generic"} {
		got, err := MFG{Subjects: subcontracts{profile: profile}}.ResolveSubjects(context.Background(), []api.SubjectRef{ref})
		if err != nil || len(got) != 1 {
			t.Fatalf("%v, %v", got, err)
		}
		if s := got[ref]; s.DocumentProfile != profile || s.ProfileCode != "" || s.ProfileReason != "" || s.OrderID != "order.1" {
			t.Fatalf("%s: %+v", profile, s)
		}
	}
}

// A subcontract operation whose profile could not be learned is never a blank that reads as
// generic. An MFG composed without TRD's OrderProfile v1 (the review's point 5 of S7-03) says
// DEPENDENCY_NOT_SUPPORTED with the reason. A subcontract that names an order TRD does not have says
// REFERENCE_INVALID with MFG's reason, like a PUR line (the review of unit C, point 1): QLT then
// grants no release on it, so nothing is released before anyone can say whether the order is
// apparel. No profile name passes even if one were carried beside the code.
func TestMFGSubjectsSayThatTheyStateNoDocumentProfile(t *testing.T) {
	ref := api.SubjectRef{Kind: api.SubjectSubcontractOperation, ID: "sub.1", LineID: "op.1"}
	got, err := MFG{Subjects: subcontracts{}}.ResolveSubjects(context.Background(), []api.SubjectRef{ref})
	if err != nil || len(got) != 1 {
		t.Fatalf("%v, %v", got, err)
	}
	if s := got[ref]; s.DocumentProfile != "" || s.ProfileCode != api.CodeDependencyNotSupported || s.ProfileReason != MFGProfileReason ||
		s.OrderID != "order.1" {
		t.Fatalf("%+v", s)
	}
	got, err = MFG{Subjects: subcontracts{profile: "apparel", code: "REFERENCE_INVALID", reason: "TRD has no order order.1"}}.ResolveSubjects(
		context.Background(), []api.SubjectRef{ref})
	if err != nil || len(got) != 1 {
		t.Fatalf("%v, %v", got, err)
	}
	if s := got[ref]; s.DocumentProfile != "" || s.ProfileCode != "REFERENCE_INVALID" || s.ProfileReason != "TRD has no order order.1" {
		t.Fatalf("%+v", s)
	}
}
