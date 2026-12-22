package application

import (
	"errors"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/consolidation"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// SM-FUL-CONSOLIDATION: consolidation.plan is human or AI, as packing.plan is; the other three are in
// humanOnlyCommands. Each runs under its own permission; the reads need ful.read.
func TestConsolidationRules(t *testing.T) {
	policy, err := authorization.NewPolicy(Rules()...)
	if err != nil {
		t.Fatal(err)
	}
	scope := kernel.Scope{Tenant: "tenant.1", Company: "company.A"}
	for _, command := range consolidationCmds {
		for kind, ok := range map[kernel.ActorKind]bool{kernel.ActorHuman: true, kernel.ActorAI: command == api.CommandPlanConsolidation,
			kernel.ActorSystem: false} {
			p := identity.Principal{Actor: kernel.ActorRef{Kind: kind, ID: "actor.1"}, Scope: scope}
			if _, err := policy.Admit(p, command); (err == nil) != ok {
				t.Errorf("%s by %s: %v", command, kind, err)
			}
		}
		if r, err := policy.Rule(command); err != nil || r.Permission != command {
			t.Errorf("%s: %+v %v", command, r, err)
		}
	}
	for _, command := range []string{api.CommandGetConsolidation, api.CommandListConsolidations} {
		if r, err := policy.Rule(command); err != nil || r.Permission != api.PermissionRead {
			t.Errorf("%s: %+v %v", command, r, err)
		}
	}
}

// The request hash covers the business arguments only; the domain's codes, states, causes and
// dispositions are the contract's.
func TestConsolidationRequests(t *testing.T) {
	a := api.PlanConsolidation{IdempotencyKey: "k1", ConsolidationID: "ccn.1", ContainerType: api.Container40HQ, ShipmentIDs: []string{"s.1", "s.2"}}
	b := a
	b.IdempotencyKey, b.ExpectedVersion = "k2", 3
	if requestHash(a) != requestHash(b) || len(requestHash(a)) != 64 {
		t.Fatal("neither the key nor the expected version is part of the request")
	}
	b.ShipmentIDs = []string{"s.1", "s.3"}
	if requestHash(a) == requestHash(b) {
		t.Fatal("the shipments are")
	}
	for i, cmd := range []api.Command{api.PlanConsolidation{IdempotencyKey: "k"}, api.RecordConsolidationLoaded{IdempotencyKey: "k"},
		api.CancelConsolidation{IdempotencyKey: "k"}, api.SettleConsolidationReview{IdempotencyKey: "k"}} {
		if name, key, _ := request(cmd); name != consolidationCmds[i] || key != "k" {
			t.Errorf("%T: %s %s", cmd, name, key)
		}
	}
	for code, category := range consolidation.Codes {
		if c, ok := api.Category(code); !ok || c != category {
			t.Errorf("%s: %v %v", code, c, ok)
		}
	}
	for domain, contract := range map[string]string{
		consolidation.Planned: api.ConsolidationPlanned, consolidation.Loaded: api.ConsolidationLoaded, consolidation.Cancelled: api.ConsolidationCancelled,
		consolidation.ReviewOpen: api.ReviewOpen, consolidation.ReviewSettled: api.ReviewSettled, consolidation.ReviewClosed: api.ReviewClosed,
		consolidation.CauseOrderAmended: api.CauseOrderAmended, consolidation.CauseOrderCancelled: api.CauseOrderCancelled,
		consolidation.CauseOrderRemainderClosed: api.CauseOrderRemainderClosed, consolidation.CauseShipmentCancelled: api.CauseShipmentCancelled,
		consolidation.CausePackingRecordedAgain: api.CausePackingRecordedAgain,
		consolidation.Replanned:                 api.ConsolidationReplanned, consolidation.Unaffected: api.ConsolidationUnaffected} {
		if domain != contract {
			t.Errorf("%s is %s in the contract", domain, contract)
		}
	}
}

// A load beyond the container is CONTAINER_CAPACITY_EXCEEDED with both utilisations and by how much it is
// too large; another refusal passes as it is. A specification that is not in force says what to do.
func TestConsolidationRefusals(t *testing.T) {
	q := func(s string) kernel.Decimal {
		d, err := kernel.ParseDecimal(s, kernel.QuantityFormat)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	o := &consolidation.Overload{Path: "/args/container_type", Container: shipment.ContainerSpec{Type: api.Container40HQ, NetVolume: q("68"), Payload: q("26500")},
		Load: consolidation.Load{Volume: q("68.001"), Gross: q("13250"), Cartons: 900}}
	rej, ok := kernel.AsRejection(overloaded(o))
	if !ok || rej.Code != api.CodeContainerCapacityExceeded || rej.Fields[0] != (kernel.FieldError{Path: "/args/container_type",
		Reason: "900 cartons take 68.001 CBM, 100.00 % of the 68 CBM a 40HQ takes, and weigh 13250 KG gross, 50.00 % of its 26500 KG payload: 0.001 CBM too much"}) {
		t.Fatalf("%+v", rej)
	}
	o.Load.Gross = q("26500.5")
	if rej, _ = kernel.AsRejection(overloaded(o)); rej.Fields[0].Reason !=
		"900 cartons take 68.001 CBM, 100.00 % of the 68 CBM a 40HQ takes, and weigh 26500.5 KG gross, 100.00 % of its 26500 KG payload: 0.001 CBM and 0.5 KG too much" {
		t.Fatalf("%+v", rej)
	}
	other := kernel.Reject(kernel.CodeInvalidState, "/args/shipment_ids/0", "")
	if err := overloaded(other); !errors.Is(err, other) {
		t.Fatal(err)
	}
	rej, _ = kernel.AsRejection(notInForce(shipment.Reject(shipment.CodeReferenceStale, "/x", ""), atContainerSpec, nameSpecInForce))
	if rej.Code != shipment.CodeReferenceStale || rej.Fields[0] != (kernel.FieldError{Path: atContainerSpec,
		Reason: "The container specification is not in force: name the revision that is"}) {
		t.Fatalf("%+v", rej)
	}
	if failure := errors.New("the database is gone"); !errors.Is(notInForce(failure, atContainerSpec, ""), failure) || notInForce(nil, "", "") != nil {
		t.Fatal("what is no refusal passes")
	}
}
