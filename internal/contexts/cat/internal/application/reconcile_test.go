package application

import (
	"encoding/json"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/cat/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The document each command is hashed as. A stored command replays, and is reconciled, only while
// this document stays as it was when it ran: the key and the expected version are not in it, and a
// member added later appears only when it is stated.
func TestRequestIsTheLedgerIdentityOfEveryCommand(t *testing.T) {
	measured := api.MeasuredValue{Value: "150", Unit: "cm", Measured: true, SourceEvidenceID: "src.1"}
	for _, c := range []struct {
		cmd      api.Command
		name     string
		document string
	}{
		{api.SaveSku{IdempotencyKey: "k1", SkuID: "sku.1", ExpectedVersion: 4, Name: "ST01 red S", BaseUnit: "PCS"}, "sku.save_draft",
			`{"ID":"sku.1","Name":"ST01 red S","BaseUnit":"PCS"}`},
		{api.ConfirmSku{IdempotencyKey: "k1", SkuID: "sku.1", ExpectedVersion: 4, EvidenceIDs: []string{"src.1"}}, "sku.confirm",
			`{"ID":"sku.1","Evidence":["src.1"]}`},
		{api.ReviseSpec{IdempotencyKey: "k1", SkuID: "sku.1", ExpectedVersion: 4, Reason: "new fabric"}, "sku.revise_spec",
			`{"ID":"sku.1","Reason":"new fabric"}`},
		{api.DeactivateSku{IdempotencyKey: "k1", SkuID: "sku.1", ExpectedVersion: 4, Reason: "sold out"}, "sku.deactivate",
			`{"ID":"sku.1","Reason":"sold out"}`},
		{api.SaveItemCodeMapping{IdempotencyKey: "k1", MappingID: "map.1", ExpectedVersion: 4, PartyID: "customer.1", PartyRole: "customer",
			ExternalCode: "A-1", SkuID: "sku.1", SpecRevision: 2}, "item_code_mapping.save_draft",
			`{"IdempotencyKey":"","MappingID":"map.1","ExpectedVersion":0,"PartyID":"customer.1","PartyRole":"customer","ExternalCode":"A-1","SkuID":"sku.1","SpecRevision":2}`},
		{api.PublishItemCodeMapping{IdempotencyKey: "k1", MappingID: "map.1", ExpectedVersion: 4, Revision: 2, EvidenceIDs: []string{"src.1"}, Reason: "checked"},
			"item_code_mapping.publish",
			`{"IdempotencyKey":"","MappingID":"map.1","ExpectedVersion":0,"Revision":2,"EvidenceIDs":["src.1"],"Reason":"checked"}`},
		{api.SaveDeclarationProfile{IdempotencyKey: "k1", ProfileID: "decl.1", ExpectedVersion: 4, SkuID: "sku.1", SpecRevision: 2, CodeTableVersion: "CN-2026",
			Commodity: api.CommodityClassification{Code: "610910", Basis: "knitted"}, DeclarationName: "T-shirt"}, "declaration_profile.save_draft",
			`{"IdempotencyKey":"","ProfileID":"decl.1","ExpectedVersion":0,"SkuID":"sku.1","SpecRevision":2,"CodeTableVersion":"CN-2026",` +
				`"Commodity":{"Code":"610910","Basis":"knitted","SourceIDs":null},"DeclarationName":"T-shirt","Elements":null,"LegalUnits":null,` +
				`"Origin":{"Country":"","Criterion":"","Basis":"","SourceIDs":null},"ExportControl":{"Status":"","ListReference":"","Basis":"","SourceIDs":null}}`},
		{api.VerifyDeclarationProfile{IdempotencyKey: "k1", ProfileID: "decl.1", ExpectedVersion: 4, Revision: 2, EvidenceIDs: []string{"src.1"}, Reason: "checked"},
			"declaration_profile.verify",
			`{"IdempotencyKey":"","ProfileID":"decl.1","ExpectedVersion":0,"Revision":2,"EvidenceIDs":["src.1"],"Reason":"checked"}`},
		{api.SaveItem{IdempotencyKey: "k1", ItemID: "style.1", ExpectedVersion: 4, DocumentProfile: "apparel", StyleCode: "ST01", FabricComposition: "100% cotton",
			FabricSpec: "jersey", FabricWidth: measured, DyeLotPolicy: "same_lot_per_color", SizeChartEvidenceID: "src.2",
			Variants: []api.ItemVariant{{ColorCode: "RED", SizeCode: "S", SkuID: "sku.1", SpecRevision: 2}}}, "item.save_draft",
			`{"IdempotencyKey":"","ItemID":"style.1","ExpectedVersion":0,"DocumentProfile":"apparel","StyleCode":"ST01","FabricComposition":"100% cotton",` +
				`"FabricSpec":"jersey","FabricWidth":{"Value":"150","Unit":"cm","Measured":true,"SourceEvidenceID":"src.1"},` +
				`"FabricGSM":{"Value":"","Unit":"","Measured":false,"SourceEvidenceID":""},"WarpShrinkage":{"Value":"","Unit":"","Measured":false,"SourceEvidenceID":""},` +
				`"WeftShrinkage":{"Value":"","Unit":"","Measured":false,"SourceEvidenceID":""},"DyeLotPolicy":"same_lot_per_color","SizeChartEvidenceID":"src.2",` +
				`"Variants":[{"ColorCode":"RED","SizeCode":"S","SkuID":"sku.1","SpecRevision":2}]}`},
		{api.SaveItem{IdempotencyKey: "k1", ItemID: "style.1", ExpectedVersion: 4, DocumentProfile: "apparel", StyleCode: "ST01", FabricComposition: "100% cotton",
			FabricWidth: measured, DyeLotPolicy: "same_lot_per_color", ColorFastnessGradeMin: "3-4"}, "item.save_draft",
			`{"IdempotencyKey":"","ItemID":"style.1","ExpectedVersion":0,"DocumentProfile":"apparel","StyleCode":"ST01","FabricComposition":"100% cotton",` +
				`"FabricSpec":"","FabricWidth":{"Value":"150","Unit":"cm","Measured":true,"SourceEvidenceID":"src.1"},` +
				`"FabricGSM":{"Value":"","Unit":"","Measured":false,"SourceEvidenceID":""},"WarpShrinkage":{"Value":"","Unit":"","Measured":false,"SourceEvidenceID":""},` +
				`"WeftShrinkage":{"Value":"","Unit":"","Measured":false,"SourceEvidenceID":""},"DyeLotPolicy":"same_lot_per_color","ColorFastnessGradeMin":"3-4",` +
				`"SizeChartEvidenceID":"","Variants":null}`},
		{api.ConfirmItem{IdempotencyKey: "k1", ItemID: "style.1", ExpectedVersion: 4, Revision: 2, EvidenceIDs: []string{"src.1"}}, "item.confirm",
			`{"IdempotencyKey":"","ItemID":"style.1","ExpectedVersion":0,"Revision":2,"EvidenceIDs":["src.1"]}`},
		{api.RetireItem{IdempotencyKey: "k1", ItemID: "style.1", ExpectedVersion: 4, Reason: "out of the collection", EvidenceIDs: []string{"src.1"}}, "item.retire",
			`{"IdempotencyKey":"","ItemID":"style.1","ExpectedVersion":0,"Reason":"out of the collection","EvidenceIDs":["src.1"]}`},
		{api.SaveSample{IdempotencyKey: "k1", SampleApprovalID: "sample.1", ExpectedVersion: 4, SkuID: "sku.1", SpecRevision: 2, SampleStage: "pp",
			EvidenceIDs: []string{"src.1"}}, "sample.save_draft",
			`{"IdempotencyKey":"","SampleApprovalID":"sample.1","ExpectedVersion":0,"SkuID":"sku.1","SpecRevision":2,"SampleStage":"pp","TechPackSHA256":"","EvidenceIDs":["src.1"]}`},
		{api.ApproveSample{IdempotencyKey: "k1", SampleApprovalID: "sample.1", ExpectedVersion: 4, Revision: 2, EvidenceIDs: []string{"src.1"}}, "sample.approve",
			`{"IdempotencyKey":"","SampleApprovalID":"sample.1","ExpectedVersion":0,"Revision":2,"EvidenceIDs":["src.1"]}`},
		{api.RevokeSample{IdempotencyKey: "k1", SampleApprovalID: "sample.1", ExpectedVersion: 4, Reason: "colour off"}, "sample.revoke",
			`{"IdempotencyKey":"","SampleApprovalID":"sample.1","ExpectedVersion":0,"Reason":"colour off"}`},
	} {
		name, key, args := request(c.cmd)
		document, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		if name != c.name || key != "k1" || string(document) != c.document {
			t.Errorf("%T: %s %q\n got %s\nwant %s", c.cmd, name, key, document, c.document)
		}
		if hash, err := action.RequestHash(args); err != nil || !kernel.ValidRequestHash(hash) {
			t.Errorf("%T: hash %q %v", c.cmd, hash, err)
		}
	}
	if name, _, _ := request(nil); name != "" {
		t.Fatalf("no command is %q", name)
	}
}
