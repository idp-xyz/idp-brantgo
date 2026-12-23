package application

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/agreement"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/internalorder"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/registration"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/settlement"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Every command of a person is a person's alone, what the channel and the consumer do is the system's alone, and everyone
// reads with a permission: the group's margin and the audit trail each have their own (ICO-INV-009).
func TestRules(t *testing.T) {
	human, system := []kernel.ActorKind{kernel.ActorHuman}, []kernel.ActorKind{kernel.ActorSystem}
	everyone := []kernel.ActorKind{kernel.ActorHuman, kernel.ActorAI, kernel.ActorSystem}
	reads := map[string]string{api.CommandListGroupMargins: "ico.group_margin", api.CommandGetGroupMargin: "ico.group_margin", api.CommandGetOrderGroupMargin: "ico.group_margin",
		api.CommandAudit: "ico.audit"}
	for _, c := range []string{"counterpart", "internal_agreement", "internal_order", "internal_settlement", "channel_message"} {
		reads[c+".list"], reads[c+".get"] = "ico.read", "ico.read"
	}
	reads[api.CommandGetPlacement] = "ico.read"
	n := map[string]int{}
	for _, r := range Rules() {
		kinds, permission, what := human, r.Command, "human"
		switch {
		case reads[r.Command] != "":
			kinds, permission, what = everyone, reads[r.Command], "read"
		case r.Command == api.CommandReceiveMessage || r.Command == api.CommandSettleMessage || r.Command == api.CommandJudgeBinding:
			kinds, what = system, "system"
		}
		if n[what]++; r.Permission != permission || !slices.Equal(r.ActorKinds, kinds) {
			t.Errorf("%+v, want %s for %v", r, permission, kinds)
		}
	}
	if n["human"] != 15 || n["system"] != 3 || n["read"] != len(reads) {
		t.Errorf("rules %v", n)
	}
}

// The request hash of a command is of everything it says but its key and the version it expects: the same request again is
// known by it, another content under the key is not taken for it.
func TestTheRequestHashIsOfWhatACommandSays(t *testing.T) {
	names := map[string]bool{}
	for _, cmd := range []api.Command{api.RegisterCounterpart{}, api.CloseCounterpart{}, api.ProposeAgreement{}, api.SignAgreement{}, api.DeclineAgreement{},
		api.EndAgreement{}, api.PlaceOrder{}, api.AcceptOrder{}, api.DeclineOrder{}, api.CancelOrder{}, api.BindOrder{}, api.BindCommitments{}, api.StateSettlement{},
		api.AcceptDifference{}, api.ResendMessage{}} {
		hash := func(key string, expected int64, objectID string) string {
			c := reflect.New(reflect.TypeOf(cmd)).Elem()
			c.FieldByName("IdempotencyKey").SetString(key)
			c.FieldByName("ExpectedVersion").SetInt(expected)
			c.Field(1).SetString(objectID) // the object's ID, or the counterpart
			name, k, args := requestOf(c.Interface().(api.Command))
			if k != key {
				t.Errorf("%s: key %q", name, k)
			}
			names[name] = true
			h, err := action.RequestHash(args)
			if err != nil {
				t.Fatal(err)
			}
			return h
		}
		if hash("k1", 1, "a") != hash("k2", 2, "a") || hash("k1", 1, "a") == hash("k1", 1, "b") {
			t.Errorf("%T: the request hash", cmd)
		}
	}
	if len(names) != 15 || names[""] {
		t.Errorf("commands %v", names)
	}
}

// The closed sets of the contract are the domain's, value by value.
func TestTheContractsSetsAreTheDomains(t *testing.T) {
	tag := func(view any, member string) []string {
		f, _ := reflect.TypeOf(view).FieldByName(member)
		return strings.Split(f.Tag.Get("enum"), ",")
	}
	open := []string{settlement.OpenSellerNotStated, settlement.OpenBuyerNotStated, settlement.OpenNotDisclosed, settlement.OpenInternalDiffers, settlement.OpenSoldMore,
		settlement.OpenSellerGaps, settlement.OpenBuyerGaps}
	for name, c := range map[string][2][]string{
		"kinds of message":         {api.MessageKinds, slices.Concat(registration.Kinds, agreement.Kinds, internalorder.Kinds, settlement.Kinds)},
		"sides":                    {api.Sides, {registration.Sells, registration.Buys, registration.Both}},
		"states of a registration": {api.RegistrationStates, {registration.Open, registration.Closed}},
		"price rules":              {api.PriceRules, {agreement.ResaleMinus, agreement.CostPlus, agreement.Stated}},
		"states of an agreement":   {api.AgreementStates, {agreement.Proposed, agreement.Signed, agreement.Declined, agreement.Ended}},
		"states of an order":       {api.OrderStates, {internalorder.Placed, internalorder.Accepted, internalorder.Declined, internalorder.Cancelled}},
		"states of a settlement":   {api.SettlementStates, {settlement.Awaiting, settlement.Matched, settlement.Differing}},
		"differences":              {api.DifferenceKinds, {settlement.Goods, settlement.Credited, settlement.Paid}},
		"states of a message":      {api.MessageStates, {postgres.Sealed, postgres.Delivered, postgres.Refused, postgres.Received}},
		"states of a binding":      {tag(api.BindingView{}, "State"), {internalorder.StateBound, internalorder.StateDeviating}},
		"documents":                {tag(api.BoundDocumentView{}, "Kind"), {internalorder.DocumentOrder, internalorder.DocumentCommitment}},
		"points of a binding": {tag(api.BindingDifferenceView{}, "What"), {internalorder.WhatCounterparty, internalorder.WhatState, internalorder.WhatCurrency,
			internalorder.WhatLine, internalorder.WhatSku, internalorder.WhatUnit, internalorder.WhatQuantity, internalorder.WhatUnitPrice, internalorder.WhatAmount,
			internalorder.WhatTotal, internalorder.WhatSourceState, internalorder.WhatSourceQuantity, internalorder.WhatSourcePrice}},
		"what is open of an internal order": {tag(api.GroupMarginSummary{}, "Open"), open},
		"what is open of an external order": {tag(api.GroupMarginView{}, "Open"), append(open, settlement.OpenOtherOrderState, settlement.OpenCurrencies)},
	} {
		if !slices.Equal(c[0], c[1]) {
			t.Errorf("%s: the contract has %v, the domain %v", name, c[0], c[1])
		}
	}
	for _, c := range [][2]string{{api.CodeIndependentReviewNeeded, agreement.CodeIndependent}, {api.CodeQuantityBelowShipped, internalorder.CodeBelowShipped}} {
		if c[0] != c[1] {
			t.Errorf("the contract's code %s, the domain's %s", c[0], c[1])
		}
	}
}
