//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// item.list and sample_approval.list (S7-06 read models, unit F): a page of the company's styles
// and sample approvals, most recently changed first. A style and a sample approval belong to the
// company: item.get and sample_approval.get show them to every holder of cat.read whatever the
// data scope, and each list shows a caller exactly what its read by ID does not hide — every one of
// the company's to a team-scope and an own-scope actor, none of another company's. A style is found
// by its style code or its ID; a refused query is audited.
func TestStyleAndSampleListsShowWhatTheReadByIDShows(t *testing.T) {
	w := newScenWorld(t)
	w.apparelBasis() // the confirmed apparel style item.st01 (ST01) whose red M cell is apparelSKU
	human := func(company, id string, ds authorization.DataScope, team string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: allPermissions, DataScope: ds, Team: team})
	}
	lead := w.author
	eve := human("company.A", "cat.eve", authorization.DataScopeCompany, "east")
	ann := human("company.A", "cat.ann", authorization.DataScopeTeam, "east")
	solo := human("company.A", "cat.solo", "own", "west")
	outside := human("company.B", "cat.outside", authorization.DataScopeCompany, "")
	callers := []listCaller{{"the author", lead}, {"the east owner", eve}, {"a team-scope actor", ann}, {"an own-scope actor", solo}, {"another company", outside}}

	style := func(ctx context.Context, id, code, profile, sku string, expected int64) catapi.Receipt {
		t.Helper()
		param := func(value, unit string) catapi.MeasuredValue {
			return catapi.MeasuredValue{Value: value, Unit: unit, Measured: true, SourceEvidenceID: "src.1"}
		}
		r, err := w.c.CAT.SaveItem(ctx, catapi.SaveItem{IdempotencyKey: w.key(), ItemID: id, ExpectedVersion: expected, DocumentProfile: profile,
			StyleCode: code, FabricComposition: "涤纶梭织 50%_混", FabricWidth: param("148", catapi.UnitCentimetre), FabricGSM: param("120", catapi.UnitGSM),
			WarpShrinkage: param("1", catapi.UnitPercent), WeftShrinkage: param("1", catapi.UnitPercent), DyeLotPolicy: catapi.DyeLotNone,
			Variants: []catapi.ItemVariant{{ColorCode: "navy", SizeCode: "L", SkuID: sku, SpecRevision: 1}}})
		w.must(err)
		return r
	}
	// eve drafts a generic style; another company keeps a style under the same code.
	w.sku(w.author, "sku.jacket", true, "src.1")
	style(eve, "item.jk02", "JK-02", "", "sku.jacket", 0)
	w.source(outside, "src.1", "另一家公司的资料")
	w.sku(outside, "sku.b", true, "src.1")
	style(outside, "item.b", "ST01", catapi.ProfileApparel, "sku.b", 0)

	items := func(q catapi.ItemQuery) func(context.Context) []string {
		return func(ctx context.Context) []string {
			t.Helper()
			p, err := w.c.CAT.ListItems(ctx, q)
			w.must(err)
			ids := []string{}
			for _, r := range p.Items {
				ids = append(ids, r.ItemID)
			}
			return ids
		}
	}
	allItems := items(catapi.ItemQuery{})
	sameSight(t, "style", callers, []string{"item.st01", "item.jk02", "item.b"}, allItems,
		func(ctx context.Context, id string) error { _, err := w.c.CAT.GetItem(ctx, id); return err })
	for _, c := range callers[:4] {
		if got := allItems(c.ctx); !slices.Equal(got, []string{"item.jk02", "item.st01"}) {
			t.Fatalf("%s lists the styles %v", c.name, got)
		}
	}
	if got := allItems(outside); !slices.Equal(got, []string{"item.b"}) {
		t.Fatalf("another company lists the styles %v", got)
	}
	for _, c := range []struct {
		q    catapi.ItemQuery
		want []string
	}{
		{catapi.ItemQuery{Status: "confirmed"}, []string{"item.st01"}},
		{catapi.ItemQuery{Status: "draft"}, []string{"item.jk02"}},
		{catapi.ItemQuery{DocumentProfile: catapi.ProfileApparel}, []string{"item.st01"}},
		{catapi.ItemQuery{DocumentProfile: catapi.ProfileGeneric}, []string{"item.jk02"}},
		{catapi.ItemQuery{Search: "st0"}, []string{"item.st01"}},                // the style code, any case
		{catapi.ItemQuery{Search: "jk-0"}, []string{"item.jk02"}},               // the style code, not the ID
		{catapi.ItemQuery{Search: "ITEM."}, []string{"item.jk02", "item.st01"}}, // the ID
		{catapi.ItemQuery{Search: "%"}, []string{}},                             // a percent sign is text
		{catapi.ItemQuery{Search: "涤纶"}, []string{}},                            // the composition is not searched
		{catapi.ItemQuery{Search: "st0", DocumentProfile: catapi.ProfileGeneric}, []string{}},
	} {
		if got := items(c.q)(solo); !slices.Equal(got, c.want) {
			t.Fatalf("styles %+v: %v, want %v", c.q, got, c.want)
		}
	}
	page, err := w.c.CAT.ListItems(ann, catapi.ItemQuery{Limit: 1})
	w.must(err)
	rest, err := w.c.CAT.ListItems(ann, catapi.ItemQuery{Limit: 1, After: page.Next})
	w.must(err)
	if page.Next == "" || rest.Next != "" || len(rest.Items) != 1 {
		t.Fatalf("style pages %+v then %+v", page, rest)
	}
	if i := rest.Items[0]; i.ItemID != "item.st01" || i.DocumentProfile != catapi.ProfileApparel || i.StyleCode != "ST01" || i.Status != "confirmed" ||
		i.RootVersion != 2 || i.LastRevision != 1 || i.CurrentRevision != 1 || i.FabricComposition != "棉针织" || i.OwnerActorID != "editor" || i.UpdatedAt.IsZero() {
		t.Fatalf("the confirmed style %+v", i)
	}
	if i := page.Items[0]; i.ItemID != "item.jk02" || i.DocumentProfile != catapi.ProfileGeneric || i.StyleCode != "JK-02" || i.Status != "draft" ||
		i.RootVersion != 1 || i.LastRevision != 1 || i.CurrentRevision != 0 || i.OwnerActorID != "cat.eve" {
		t.Fatalf("the draft style %+v", i)
	}
	// A new draft of the confirmed style: the list shows the draft and still names the confirmed revision.
	style(lead, "item.st01", "ST01", catapi.ProfileApparel, apparelSKU, 2)
	page, err = w.c.CAT.ListItems(lead, catapi.ItemQuery{Limit: 1})
	w.must(err)
	if i := page.Items[0]; i.ItemID != "item.st01" || i.Status != "draft" || i.LastRevision != 2 || i.CurrentRevision != 1 || !strings.HasPrefix(i.FabricComposition, "涤纶") {
		t.Fatalf("the redrafted style %+v", i)
	}

	// Sample approvals: the pre-production sample approved, a fit sample drafted by eve, a proto
	// sample approved and revoked; another company's approval of its own SKU.
	w.approvedSample("sample.pp", apparelSKU, 1, catapi.StagePPSample)
	draft := func(ctx context.Context, id, sku, stage string) {
		t.Helper()
		_, err := w.c.CAT.SaveSample(ctx, catapi.SaveSample{IdempotencyKey: w.key(), SampleApprovalID: id, SkuID: sku, SpecRevision: 1, SampleStage: stage,
			TechPackSHA256: strings.Repeat("ab", 32), EvidenceIDs: []string{"src.1"}})
		w.must(err)
	}
	draft(eve, "sample.fit", apparelSKU, catapi.StageFit)
	proto := w.approvedSample("sample.proto", "sku.jacket", 1, catapi.StageProto)
	_, err = w.c.CAT.RevokeSample(w.reviewer, catapi.RevokeSample{IdempotencyKey: w.key(), SampleApprovalID: "sample.proto",
		ExpectedVersion: proto.RowVersion, Reason: "面料改了"})
	w.must(err)
	draft(outside, "sample.b", "sku.b", catapi.StagePPSample)

	samples := func(q catapi.SampleApprovalQuery) func(context.Context) []string {
		return func(ctx context.Context) []string {
			t.Helper()
			p, err := w.c.CAT.ListSampleApprovals(ctx, q)
			w.must(err)
			ids := []string{}
			for _, r := range p.SampleApprovals {
				ids = append(ids, r.SampleApprovalID)
			}
			return ids
		}
	}
	allSamples := samples(catapi.SampleApprovalQuery{})
	sameSight(t, "sample approval", callers, []string{"sample.pp", "sample.fit", "sample.proto", "sample.b"}, allSamples,
		func(ctx context.Context, id string) error { _, err := w.c.CAT.GetSampleApproval(ctx, id); return err })
	for _, c := range callers[:4] {
		if got := allSamples(c.ctx); !slices.Equal(got, []string{"sample.proto", "sample.fit", "sample.pp"}) {
			t.Fatalf("%s lists the sample approvals %v", c.name, got)
		}
	}
	if got := allSamples(outside); !slices.Equal(got, []string{"sample.b"}) {
		t.Fatalf("another company lists the sample approvals %v", got)
	}
	for _, c := range []struct {
		q    catapi.SampleApprovalQuery
		want []string
	}{
		{catapi.SampleApprovalQuery{SkuID: apparelSKU}, []string{"sample.fit", "sample.pp"}},
		{catapi.SampleApprovalQuery{SkuID: "sku.b"}, []string{}}, // another company's SKU
		{catapi.SampleApprovalQuery{Status: "approved"}, []string{"sample.pp"}},
		{catapi.SampleApprovalQuery{Status: "draft"}, []string{"sample.fit"}},
		{catapi.SampleApprovalQuery{Status: "revoked"}, []string{"sample.proto"}},
		{catapi.SampleApprovalQuery{Stage: catapi.StageFit}, []string{"sample.fit"}},
		{catapi.SampleApprovalQuery{Stage: catapi.StageShipment}, []string{}},
		{catapi.SampleApprovalQuery{SkuID: apparelSKU, Stage: catapi.StagePPSample, Status: "approved"}, []string{"sample.pp"}},
	} {
		if got := samples(c.q)(ann); !slices.Equal(got, c.want) {
			t.Fatalf("sample approvals %+v: %v, want %v", c.q, got, c.want)
		}
	}
	sp, err := w.c.CAT.ListSampleApprovals(solo, catapi.SampleApprovalQuery{Limit: 2})
	w.must(err)
	sr, err := w.c.CAT.ListSampleApprovals(solo, catapi.SampleApprovalQuery{Limit: 2, After: sp.Next})
	w.must(err)
	if sp.Next == "" || sr.Next != "" || len(sr.SampleApprovals) != 1 {
		t.Fatalf("sample approval pages %+v then %+v", sp, sr)
	}
	// The specification revision an approval binds and its instant are stated while it is approved, as
	// SampleGuard v1 answers them.
	guarded := w.sampleGuard("company.A", catapi.SampleRef{SkuID: apparelSKU, SpecRevision: 1, Stage: catapi.StagePPSample})
	if a := sr.SampleApprovals[0]; a.SampleApprovalID != "sample.pp" || a.SkuID != apparelSKU || a.SampleStage != catapi.StagePPSample || a.Status != "approved" ||
		a.RootVersion != 2 || a.LastRevision != 1 || a.CurrentRevision != 1 || a.SpecRevision != 1 || a.OwnerActorID != "editor" || a.UpdatedAt.IsZero() ||
		a.ApprovedSpecRevision != guarded.ApprovedSpec || a.ApprovedAt.IsZero() || !a.ApprovedAt.Equal(guarded.ApprovedAt) {
		t.Fatalf("the approved sample %+v, SampleGuard %+v", a, guarded)
	}
	if a := sp.SampleApprovals[0]; a.SampleApprovalID != "sample.proto" || a.Status != "revoked" || a.SkuID != "sku.jacket" || a.SampleStage != catapi.StageProto ||
		a.CurrentRevision != 1 || a.ApprovedSpecRevision != 0 || !a.ApprovedAt.IsZero() {
		t.Fatalf("the revoked sample %+v", a)
	}
	if a := sp.SampleApprovals[1]; a.SampleApprovalID != "sample.fit" || a.Status != "draft" || a.CurrentRevision != 0 || a.OwnerActorID != "cat.eve" ||
		a.SpecRevision != 1 || a.ApprovedSpecRevision != 0 || !a.ApprovedAt.IsZero() {
		t.Fatalf("the draft sample %+v", a)
	}

	// Refusals.
	for _, bad := range []catapi.ItemQuery{{Status: "superseded"}, {DocumentProfile: "footwear"}, {Search: " "}, {Search: "a\nb"}, {After: "x"},
		{Limit: kernel.MaxListPage + 1}} {
		_, err = w.c.CAT.ListItems(lead, bad)
		w.want(err, kernel.CodeSchemaInvalid)
	}
	for _, bad := range []catapi.SampleApprovalQuery{{SkuID: "a b"}, {Status: "superseded"}, {Stage: "final"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}} {
		_, err = w.c.CAT.ListSampleApprovals(lead, bad)
		w.want(err, kernel.CodeSchemaInvalid)
	}
	none := w.actor("cat.none")
	_, err = w.c.CAT.ListItems(none, catapi.ItemQuery{})
	w.want(err, kernel.CodePermissionDenied)
	_, err = w.c.CAT.ListSampleApprovals(none, catapi.SampleApprovalQuery{})
	w.want(err, kernel.CodePermissionDenied)
	_, err = w.c.CAT.GetItem(none, "item.st01")
	w.want(err, kernel.CodePermissionDenied)
	trail, err := w.c.CAT.Audit(lead)
	w.must(err)
	refused, read := map[string]int{}, map[string]int{}
	for _, e := range trail {
		switch {
		case e.Code == kernel.CodeSchemaInvalid:
			refused[e.Command]++
		case e.Outcome == "read":
			read[e.Command]++
		}
	}
	for command, n := range map[string]int{"item.list": 6, "sample_approval.list": 5} {
		if refused[command] != n || read[command] == 0 {
			t.Errorf("%s: %d refused queries and %d reads in the audit trail, want %d refused", command, refused[command], read[command], n)
		}
	}
}
