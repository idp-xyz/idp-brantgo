//go:build integration

package bootstrap_test

import (
	"context"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// goodsFlow is the fixture of the list reads of PUR, QLT and FUL and of their response schemas
// (the pages 采购, 供应商交货, 检验与放行 and 出运; owner 2026-12-15), on the composed process: TRD's
// order world (order.quote.1 active for 120 PCS on line L1, owned by the author, team trade) and,
// bought, inspected and shipped by three owners:
//
//	the author (company scope, team trade)   draft.a 40   c.a0 rejected, c.a issued and confirmed
//	                                          dl.a1 verified (30) with a correction pending, dl.a2 rejected
//	                                          sh.a 10 PCS packed and confirmed, sh.x 5 PCS cancelled
//	the buyer (company scope, team buy)      draft.b 40   c.b issued; dl.b1 awaiting verification
//	                                          insp.b0 superseded by insp.b (38 conforming, 2 disposed of), rel.b revoked
//	                                          sh.b 5 PCS prepared
//	east (company scope, team east)          draft.c 20   c.c requested; draft.v 20 voided
//	the inspector qc.1 (company scope)       insp.a (30 of c.a, all conforming), rel.a granted
//
// The buyer's and east's teammates have the team scope: they see their team's objects in PUR, QLT
// and FUL and do not read the order in TRD, whose quote is the author's.
type goodsFlow struct {
	*fulWorld
	px                                                  *purDeliver
	buyer, east, mate, buyMate, eastMate, solo, outside context.Context
	none                                                context.Context
	hash                                                map[string]string // draft ID -> draft hash
}

// goodsReaders are the permissions of the fixture's callers that only read.
var goodsReaders = []string{purapi.PermissionRead, qltapi.PermissionRead, fulapi.PermissionRead, "trd.read", "sup.read", "evd.read", "pur.audit",
	"qlt.audit", "ful.audit"}

// goodsOwners are the permissions of the fixture's owners besides the author: every permission of
// the harness, and the commands of QLT and FUL the fixture has them send.
var goodsOwners = append(append([]string{}, allPermissions...), qltapi.CommandRecordInspection, qltapi.CommandDecideDisposition,
	qltapi.CommandGrantRelease, qltapi.CommandRevokeRelease, qltapi.PermissionRead, fulapi.CommandPrepareShipment, fulapi.CommandCancelShipment,
	fulapi.PermissionRead, "qlt.audit", "ful.audit")

func newGoodsFlow(t *testing.T) *goodsFlow {
	t.Helper()
	w := &goodsFlow{fulWorld: newFulWorld(t), hash: map[string]string{}}
	w.px = newPurDeliver(w.scenWorld, func() *pur.Module { return w.c.PUR })
	human := func(company, id string, ds authorization.DataScope, team string, permissions []string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: permissions, DataScope: ds, Team: team})
	}
	w.buyer = human("company.A", "gf.buyer", authorization.DataScopeCompany, "buy", goodsOwners)
	w.east = human("company.A", "gf.east", authorization.DataScopeCompany, "east", goodsOwners)
	w.mate = human("company.A", "gf.mate", authorization.DataScopeTeam, "trade", goodsReaders)
	w.buyMate = human("company.A", "gf.buymate", authorization.DataScopeTeam, "buy", goodsReaders)
	w.eastMate = human("company.A", "gf.eastmate", authorization.DataScopeTeam, "east", goodsReaders)
	w.solo = human("company.A", "gf.solo", authorization.DataScopeOwn, "buy", goodsReaders)
	w.outside = human("company.B", "gf.outside", authorization.DataScopeCompany, "", goodsReaders)
	w.none = human("company.A", "gf.none", authorization.DataScopeCompany, "", []string{"trd.read", "evd.read"})
	author, buyer, east, pur := w.author, w.buyer, w.east, w.c.PUR

	// PUR: four drafts of the order's 120 PCS, the last voided; commitments in every stored state
	// but revoked and cancelled; deliveries verified, rejected and awaiting verification.
	offer := w.variant(func(l *supapi.ConditionLine) { l.MOQ.Quantity = "10" }) // offer.1 with an MOQ a part of the order meets
	draft := func(ctx context.Context, id, qty string) purapi.DraftReceipt {
		t.Helper()
		d, err := pur.PrepareDraft(ctx, purapi.PrepareDraft{IdempotencyKey: w.key(), DraftID: id, OrderID: w.order.ObjectID,
			Lines: []purapi.DraftLine{purLine(qty, purSource(offer))}, SelectionReason: purReason})
		w.must(err)
		w.hash[id] = d.DraftHash
		return d
	}
	a, b, c, v := draft(author, "draft.a", "40"), draft(buyer, "draft.b", "40"), draft(east, "draft.c", "20"), draft(east, "draft.v", "20")
	_, err := pur.VoidDraft(east, purapi.VoidDraft{IdempotencyKey: w.key(), DraftID: v.ObjectID, ExpectedVersion: 1, Reason: purVoidReason})
	w.must(err)
	_, err = w.px.p.request(author, "c.a0", a.ObjectID, a.DraftHash)
	w.must(err)
	_, err = w.px.p.reject(w.reviewer, "c.a0", 1, a.DraftHash)
	w.must(err)
	issue := func(ctx context.Context, id string, d purapi.DraftReceipt) {
		t.Helper()
		_, err := w.px.p.request(ctx, id, d.ObjectID, d.DraftHash)
		w.must(err)
		_, err = w.px.p.approve(w.reviewer, id, 1, d.DraftHash,
			purapi.Acknowledgement{OrderLineID: "L1", Kind: purapi.DeviationSourceDiffers, Reason: "合成：分批采购，起订量较低的报盘"})
		w.must(err)
		_, err = w.px.p.issue(ctx, id, 2)
		w.must(err)
	}
	issue(author, "c.a", a)
	_, err = w.px.p.confirm(author, "c.a", 3, "")
	w.must(err)
	issue(buyer, "c.b", b)
	_, err = w.px.p.request(east, "c.c", c.ObjectID, c.DraftHash)
	w.must(err)

	_, err = w.px.record(w.merch, "dl.a1", "c.a", "30")
	w.must(err)
	_, err = w.px.verify(author, "dl.a1", 1, "30")
	w.must(err)
	_, err = w.px.correct(w.merch, "dl.a1", "c.a", "32", 2)
	w.must(err)
	_, err = w.px.record(w.merch, "dl.a2", "c.a", "5")
	w.must(err)
	_, err = w.px.reject(author, "dl.a2", 1)
	w.must(err)
	_, err = w.px.record(w.merch, "dl.b1", "c.b", "40")
	w.must(err)
	return w
}

// inspected has ctx record inspection id of quantity of line L1 of commitment, conforming of them
// conforming, against standard and report (sources and files ctx reads), superseding supersedes
// and citing evidence.
func (w *goodsFlow) inspected(ctx context.Context, id, commitment, quantity, conforming, nonconforming, standard, report, supersedes string,
	evidence ...string) {
	w.t.Helper()
	cmd := qltapi.RecordInspection{IdempotencyKey: w.key(), InspectionID: id,
		Subject:           qltapi.SubjectRef{Kind: qltapi.SubjectCommitmentLine, ID: commitment, LineID: "L1"},
		InspectedQuantity: quantity, ConformingQuantity: conforming, NonconformingQuantity: nonconforming,
		Sampling: qltapi.Sampling{Method: qltapi.SamplingFull}, Standard: qltapi.StandardRef{SourceID: standard},
		Inspector: qltapi.Inspector{Kind: qltapi.InspectorInternal}, ReportFileID: report,
		InspectedAt: kernel.FormatTimestamp(time.Now().Add(-time.Hour)), EvidenceIDs: evidence}
	if supersedes != "" {
		cmd.SupersedesInspectionID, cmd.Reason = supersedes, "合成：复验，更正数量"
	}
	_, err := w.c.QLT.RecordInspection(ctx, cmd)
	w.must(err)
}

// withQuality adds QLT's objects to the fixture: the inspector's inspection and release of the
// author's commitment, and the buyer's of its own — an inspection superseded by a second one that
// found 2 PCS nonconforming and was disposed of, and a release granted and revoked — on a standard
// and a report the buyer registered, so that the buyer's team reads what they cite; and east's
// inspection insp.e and release rel.e of the author's commitment.
func (w *goodsFlow) withQuality() *goodsFlow {
	w.t.Helper()
	w.source(w.buyer, "standard.b", "合成检验标准（采购组）：AQL 2.5")
	_, err := w.file(w.buyer, "report.b", "inspection-b.txt", evdapi.MimeText, "合成验货报告（采购组）", "")
	w.must(err)
	w.source(w.buyer, "evidence.b", "合成：返工记录")
	subject := func(commitment string) qltapi.SubjectRef {
		return qltapi.SubjectRef{Kind: qltapi.SubjectCommitmentLine, ID: commitment, LineID: "L1"}
	}
	until := kernel.FormatTimestamp(time.Now().Add(30 * 24 * time.Hour))
	w.inspected(w.qc, "insp.a", "c.a", "30", "30", "0", "standard", "report", "")
	_, err = w.c.QLT.GrantRelease(w.qc, qltapi.GrantRelease{IdempotencyKey: w.key(), ReleaseID: "rel.a", Subject: subject("c.a"), Quantity: "30",
		ValidUntil: until})
	w.must(err)
	// insp.b0 cites, besides the buyer's standard, the world's evidence, which the buyer's team does not read.
	w.inspected(w.buyer, "insp.b0", "c.b", "40", "40", "0", "standard.b", "report.b", "", "evidence")
	w.inspected(w.buyer, "insp.b", "c.b", "40", "38", "2", "standard.b", "report.b", "insp.b0")
	_, err = w.c.QLT.DecideDisposition(w.buyer, qltapi.DecideDisposition{IdempotencyKey: w.key(), InspectionID: "insp.b", ExpectedVersion: 1,
		Items: []qltapi.DispositionItem{{Action: qltapi.DispositionRework, Quantity: "2"}}, Reason: "合成：返工后复验", EvidenceIDs: []string{"evidence.b"}})
	w.must(err)
	_, err = w.c.QLT.GrantRelease(w.buyer, qltapi.GrantRelease{IdempotencyKey: w.key(), ReleaseID: "rel.b", Subject: subject("c.b"), Quantity: "10",
		ValidUntil: until, EvidenceIDs: []string{"evidence.b"}})
	w.must(err)
	_, err = w.c.QLT.RevokeRelease(w.buyer, qltapi.RevokeRelease{IdempotencyKey: w.key(), ReleaseID: "rel.b", Reason: "合成：复验发现问题",
		EvidenceIDs: []string{"evidence.b"}})
	w.must(err)
	// East inspects and releases 10 PCS of the author's commitment on its own standard and report:
	// east's team reads what the inspection cites and not its subject.
	w.source(w.east, "standard.e", "合成检验标准（东区）")
	_, err = w.file(w.east, "report.e", "inspection-e.txt", evdapi.MimeText, "合成验货报告（东区）", "")
	w.must(err)
	w.inspected(w.east, "insp.e", "c.a", "10", "10", "0", "standard.e", "report.e", "")
	_, err = w.c.QLT.GrantRelease(w.east, qltapi.GrantRelease{IdempotencyKey: w.key(), ReleaseID: "rel.e", Subject: subject("c.a"), Quantity: "5",
		ValidUntil: until})
	w.must(err)
	return w
}

// withShipments adds FUL's shipments to a fixture that has QLT's objects: the merchandiser's sh.a
// (10 PCS of dl.a1 under rel.a, packed, released and confirmed) and sh.x (5 PCS, cancelled), the
// buyer's sh.b (5 PCS, prepared) and east's sh.c (3 PCS, prepared).
func (w *goodsFlow) withShipments() *goodsFlow {
	w.t.Helper()
	fl := w.c.FUL
	d := fulapi.DeliveryLineRef{DeliveryID: "dl.a1", LineID: "L1", Version: 1}
	prepare := func(ctx context.Context, id, qty string) {
		w.t.Helper()
		_, err := fl.PrepareShipment(ctx, w.prepareCmd(id, qty, d, "rel.a"))
		w.must(err)
	}
	prepare(w.merch, "sh.a", "10")
	_, err := fl.RecordPacking(w.merch, fulapi.RecordPacking{IdempotencyKey: w.key(), ShipmentID: "sh.a", ExpectedVersion: 1, EvidenceIDs: []string{"evidence"},
		Packages: []fulapi.Package{{Cartons: 1, CartonFrom: 1, Contents: []fulapi.PackageContent{{LineID: "S1", QuantityPerCarton: "10"}},
			GrossWeightKg: "8.25", NetWeightKg: "7.5", VolumeCbm: "0.04"}}})
	w.must(err)
	w.grantedOn(fl, "sh.a", fulapi.ScopeShipment)
	_, err = fl.ConfirmShipment(w.merch, w.confirmCmd("sh.a", 2))
	w.must(err)
	prepare(w.merch, "sh.x", "5")
	_, err = fl.CancelShipment(w.merch, fulapi.CancelShipment{IdempotencyKey: w.key(), ShipmentID: "sh.x", ExpectedVersion: 1, Reason: "合成：客户推迟出运"})
	w.must(err)
	prepare(w.buyer, "sh.b", "5")
	prepare(w.east, "sh.c", "3")
	return w
}

// goodsGrant is a grant of permissions to the human id of company.A with data scope ds in team.
func goodsGrant(w *world, id string, ds authorization.DataScope, team string, permissions []string) bootstrap.Grant {
	return bootstrap.Grant{Scope: w.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id}, Permissions: permissions,
		DataScope: ds, Team: team}
}
