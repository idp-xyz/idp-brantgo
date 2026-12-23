//go:build integration

package bootstrap_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-bento-go/eventing"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Export credit insurance (WBS S8-01, CN-M06; tactical model STL-AGG-CreditInsurancePolicy, STL-AGG-InsuredBuyerLimit,
// STL-AGG-InsuranceDeclaration, SM-STL-INSURANCE-DECLARATION; STL-INV-024, STL-INV-025; Context Map R30, R45) on PostgreSQL
// 16. Python V0.50 has no STL. stl_credit_insurance_http_integration_test.go runs a whole order over HTTP.
//
// The world is R8's (stand-ins for TRD's orders and FUL's shipped goods; the statements, the receipts and what is applied are
// STL's) with company.A's profile in Asia/Shanghai and a credit policy without a default limit. officer.1 (credit_officer)
// records policies and buyer limits and what was declared, manager.1 (credit_manager) ends them, publishes credit limits and
// dismisses declarations, sales.1 (sales_clerk) requests and reserves credit; FUL is a downstream stand-in that calls the
// guard in its own transaction. A policy is valid from an hour ago for 365 days, a shipment under it is declared within 10
// days and non-payment reported within 60.

type insuredWorld struct {
	*r8World
	d           *downstream
	sales       context.Context
	credit      polapi.ConfigRef
	from, until time.Time
	notice      string
}

func newInsuredWorld(t *testing.T) *insuredWorld {
	t.Helper()
	w := &insuredWorld{r8World: newR8World(t)}
	w.d = newDownstream(w.world)
	win := newWindow()
	w.from, w.until = win.from, win.from.AddDate(1, 0, 0)
	w.company(w.editor, w.reviewer, win)
	w.credit = w.configure(w.editor, w.reviewer, polapi.KindCreditPolicy, "credit.usd", 0, win.from, time.Time{}, e2Policy(), true)
	w.sales = w.assign("sales.1", "sales_clerk")
	w.notice = w.source(w.editor, "insurer.1", "合成：短期出口信用保险保单、买方信用限额批复与通知")
	return w
}

func stamp(t time.Time) string { return kernel.FormatTimestamp(t) }

func (w *insuredWorld) policyCmd(id string, version int64) stlapi.RecordInsurancePolicy {
	c := stlapi.RecordInsurancePolicy{IdempotencyKey: w.key(), PolicyID: id, ExpectedVersion: version, PolicyNumber: "SCH-" + id,
		Insurer: stlapi.Insurer{Name: "合成信用保险公司"}, Currency: stlRef(w.usd), ValidFrom: stamp(w.from), ValidUntil: stamp(w.until),
		CommercialPercent: "90", PoliticalPercent: "95.5", MaximumLiability: "5000000.00", DeclareWithinDays: ptr(10), ReportWithinDays: ptr(60),
		EvidenceIDs: []string{w.notice}}
	if version > 0 {
		c.Reason = "保单条款变更（合成）"
	}
	return c
}

// buyerLimitCmd states buyer limit id of customer.1 under policy.1: approved, at most 30 days, open account.
func (w *insuredWorld) buyerLimitCmd(id string, version int64, approved string) stlapi.RecordBuyerLimit {
	c := stlapi.RecordBuyerLimit{IdempotencyKey: w.key(), InsuredLimitID: id, ExpectedVersion: version, PolicyID: "policy.1", PartyID: "customer.1",
		Currency: stlRef(w.usd), ApprovedAmount: approved, MaxTermDays: ptr(30), PaymentModes: []string{stlapi.ModeOpenAccount}, ValidFrom: stamp(w.from),
		ValidUntil: stamp(w.until), ApprovalNumber: "BL-" + id, EvidenceIDs: []string{w.notice}}
	if version > 0 {
		c.Reason = "保险人重新批复（合成）"
	}
	return c
}

func (w *insuredWorld) endLimitCmd(id string, version int64, from time.Time) stlapi.EndBuyerLimit {
	return stlapi.EndBuyerLimit{IdempotencyKey: w.key(), InsuredLimitID: id, ExpectedVersion: version, EndedFrom: stamp(from), Reason: "保险人撤销限额（合成）",
		EvidenceIDs: []string{w.notice}}
}

// insured records policy.1 and buyer limit buyer.1 of customer.1 for approved.
func (w *insuredWorld) insured(approved string) {
	w.t.Helper()
	w.must2(w.stl.RecordInsurancePolicy(w.officer, w.policyCmd("policy.1", 0)))
	w.must2(w.stl.RecordBuyerLimit(w.officer, w.buyerLimitCmd("buyer.1", 0, approved)))
}

func (w *insuredWorld) creditLimitCmd(id, amount, insuredLimit string) stlapi.RequestCreditLimit {
	return stlapi.RequestCreditLimit{IdempotencyKey: w.key(), RequestID: id, PartyID: "customer.1", Currency: stlRef(w.usd),
		Sources: []stlapi.LimitSource{{Source: stlapi.SourceSinosureBuyerLimit, Amount: amount, EvidenceIDs: []string{w.notice},
			InsuredLimitID: insuredLimit}},
		ValidFrom: stamp(w.from), ValidUntil: stamp(w.until), CreditPolicy: stlRef(w.credit), Reason: creditReason}
}

func (w *insuredWorld) publishLimit(id string, version int64) (stlapi.LimitReceipt, error) {
	return w.stl.PublishCreditLimit(w.manager, stlapi.PublishCreditLimit{IdempotencyKey: w.key(), RequestID: id, ExpectedVersion: version,
		Decision: stlapi.DecisionPublish, CreditPolicy: stlRef(w.credit), Reason: creditReason})
}

// creditLimit is a credit limit of customer.1 for amount in force, resting on insuredLimit ("" on none).
func (w *insuredWorld) creditLimit(id, amount, insuredLimit string) {
	w.t.Helper()
	w.must2(w.stl.RequestCreditLimit(w.sales, w.creditLimitCmd(id, amount, insuredLimit)))
	r, err := w.publishLimit(id, 1)
	w.must(err)
	if r.Status != stlapi.RequestPublished {
		w.t.Fatalf("credit limit %+v", r)
	}
}

func creditStage(id string, days int, minor string) stl.OrderStage {
	return stl.OrderStage{StageID: id, Trigger: "after_shipment", Days: days, Percent: "0", AmountMinor: minor, OnCredit: true}
}

// draft gives TRD's stand-in a draft order of customer.1 in currency on stages.
func (w *insuredWorld) draft(id string, currency polapi.ConfigRef, portionMinor string, stages ...stl.OrderStage) stl.Order {
	o := stl.Order{Binding: stl.OrderBinding{OrderID: id, OrderRevision: 1, OrderHash: orderHashOf(id, 1)}, Status: stl.OrderDraft,
		CustomerID: "customer.1", Currency: stl.CurrencyRef{ID: currency.ConfigID, Revision: currency.Revision}, Stages: stages,
		CreditPortionMinor: portionMinor}
	w.orders.put(o)
	return o
}

func (w *insuredWorld) reserveCmd(o stl.Order) stlapi.ReserveCredit {
	return stlapi.ReserveCredit{IdempotencyKey: w.key(), ReservationID: "res." + o.Binding.OrderID, OrderID: o.Binding.OrderID,
		OrderRevision: o.Binding.OrderRevision, OrderHash: o.Binding.OrderHash, CreditPolicy: stlRef(w.credit)}
}

// live makes draft order o an active one with its account open.
func (w *insuredWorld) live(o stl.Order) stl.Order {
	w.t.Helper()
	w.orders.setStatus(o.Binding.OrderID, stl.OrderActive)
	w.must2(w.stl.OpenOrderAccount(w.system, w.openCmd(o)))
	return o
}

// onCredit is an active USD order of customer.1 on stages whose credit portion is reserved.
func (w *insuredWorld) onCredit(id, portionMinor string, stages ...stl.OrderStage) stl.Order {
	w.t.Helper()
	o := w.draft(id, w.usd, portionMinor, stages...)
	r, err := w.stl.ReserveCredit(w.sales, w.reserveCmd(o))
	w.must(err)
	if r.Status != stlapi.ReservationReserved {
		w.t.Fatalf("reservation %+v", r)
	}
	return w.live(o)
}

// insuranceGuard asks CreditInsuranceGuard v2, which FUL calls.
func (d *downstream) insuranceGuard(scope kernel.Scope, q stlapi.CreditInsuranceQuery) (stlapi.CreditInsuranceVerdict, error) {
	var v stlapi.CreditInsuranceVerdict
	err := d.in(scope, func(ctx context.Context, exec bentopg.Executor) error {
		var err error
		v, err = stlapi.ScanCreditInsuranceV2(q, exec.QueryRow(ctx, stlapi.CreditInsuranceGuardSQLV2, stlapi.CreditInsuranceArgs(q)...).Scan)
		return err
	})
	return v, err
}

// asks is what FUL asks of shipment id of o: before is what its other confirmed shipments are worth, minor what this one is.
func asks(o stl.Order, id, before, minor string) stlapi.CreditInsuranceQuery {
	return stlapi.CreditInsuranceQuery{OrderID: o.Binding.OrderID, OrderRevision: o.Binding.OrderRevision, ShipmentID: id, BeforeMinor: before,
		AmountMinor: minor, At: time.Now()}
}

func leaving(q stlapi.CreditInsuranceQuery) stlapi.CreditInsuranceQuery {
	q.Confirm = true
	return q
}

func (w *insuredWorld) guard(q stlapi.CreditInsuranceQuery) stlapi.CreditInsuranceVerdict {
	w.t.Helper()
	v, err := w.d.insuranceGuard(w.d.scope, q)
	w.must(err)
	return v
}

// leaves has shipment id of o leave now, and FUL show its goods to STL.
func (w *insuredWorld) leaves(o stl.Order, id, before, minor string) stlapi.CreditInsuranceVerdict {
	w.t.Helper()
	v := w.guard(leaving(asks(o, id, before, minor)))
	if !v.Satisfied() {
		w.t.Fatalf("%s does not leave: %s", id, v.Reason())
	}
	w.ful.shipped(o, id, "10", minor, v.Query.At)
	return v
}

// blocked requires v to block with status, and its reason to say why.
func blocked(t *testing.T, what string, v stlapi.CreditInsuranceVerdict, status string, why ...string) {
	t.Helper()
	if v.Status != status || v.Satisfied() || v.Code != stlapi.CodeCommercialReleaseBlocked {
		t.Fatalf("%s: %+v, want %s", what, v, status)
	}
	for _, s := range why {
		if !strings.Contains(v.Reason(), s) {
			t.Fatalf("%s: %q does not say %q", what, v.Reason(), s)
		}
	}
}

func (w *insuredWorld) buyerLimit(id string) stlapi.BuyerLimitView {
	w.t.Helper()
	v, err := w.stl.GetBuyerLimit(w.officer, id)
	w.must(err)
	return v
}

// STL-INV-024: a policy is what the insurer issued. The credit officer records it on evidence, once per number, with the
// command replayed under its key; terms take effect when recorded or later, a renewal leaves the present terms alone until it
// starts; the insurer's end is the credit manager's to record, may lie in the past and is lifted only by new terms. A sales
// clerk, the officer for an end, and an AI agent whatever its grant are refused; so is what names an unknown insurer, unknown
// evidence, a percent above 100 or terms that would rewrite what stood. The database keeps every version.
func TestAnInsurancePolicyIsRecordedRenewedAndEnded(t *testing.T) {
	w := newInsuredWorld(t)
	agent := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.insurance"), Permissions: []string{
		stlapi.CommandRecordInsurancePolicy, stlapi.CommandEndInsurancePolicy, stlapi.CommandRecordBuyerLimit, stlapi.CommandEndBuyerLimit,
		stlapi.CommandRecordDeclaration, stlapi.CommandCorrectDeclaration, stlapi.CommandDismissDeclaration, stlapi.CommandOpenDeclaration, "stl.read",
		"evd.read", "pol.read", "pty.read"}, DataScope: "company"})
	cmd := w.policyCmd("policy.1", 0)
	for who, ctx := range map[string]context.Context{"a sales clerk": w.sales, "a credit manager": w.manager, "an AI agent": agent} {
		if _, err := w.stl.RecordInsurancePolicy(ctx, cmd); code(err) != kernel.CodePermissionDenied {
			t.Fatalf("%s records a policy: %v", who, err)
		}
	}
	r, err := w.stl.RecordInsurancePolicy(w.officer, cmd)
	w.must(err)
	again, err := w.stl.RecordInsurancePolicy(w.officer, cmd)
	w.must(err)
	if r.ObjectID != "policy.1" || r.RowVersion != 1 || r.Status != stlapi.InsuranceRecorded || r.Replayed || !again.Replayed || again.ActionID != r.ActionID {
		t.Fatalf("recorded %+v, again %+v", r, again)
	}
	cmd.MaximumLiability = "1.00"
	_, err = w.stl.RecordInsurancePolicy(w.officer, cmd)
	w.want(err, kernel.CodeIdempotencyPayloadConflict)

	for _, c := range []struct {
		what       string
		code, path string
		change     func(*stlapi.RecordInsurancePolicy)
	}{
		{"a number of another policy", stlapi.CodeBusinessKeyConflict, "/args/policy_number", func(c *stlapi.RecordInsurancePolicy) { c.PolicyNumber = "SCH-policy.1" }},
		{"an insurer PTY does not know", kernel.CodeReferenceInvalid, "/args/insurer/party_id", func(c *stlapi.RecordInsurancePolicy) {
			c.Insurer = stlapi.Insurer{PartyID: "party.none"}
		}},
		{"unknown evidence", kernel.CodeReferenceInvalid, "/args/evidence_ids/0", func(c *stlapi.RecordInsurancePolicy) { c.EvidenceIDs = []string{"none"} }},
		{"more than the whole loss", kernel.CodeInvalidKnownValue, "/args/commercial_percent", func(c *stlapi.RecordInsurancePolicy) { c.CommercialPercent = "100.000001" }},
		{"terms from before their recording", kernel.CodeInvalidKnownValue, "/args/effective_from", func(c *stlapi.RecordInsurancePolicy) {
			c.EffectiveFrom = stamp(time.Now().Add(-time.Minute))
		}},
		{"terms that are over", kernel.CodeInvalidKnownValue, "/args/valid_until", func(c *stlapi.RecordInsurancePolicy) {
			c.ValidFrom, c.ValidUntil = stamp(w.from.AddDate(-1, 0, 0)), stamp(time.Now().Add(-time.Minute))
		}},
		{"a new policy at a version", kernel.CodeNotFound, "/args/policy_id", func(c *stlapi.RecordInsurancePolicy) { c.ExpectedVersion, c.Reason = 1, "续保" }},
	} {
		x := w.policyCmd("policy.x", 0)
		c.change(&x)
		_, err = w.stl.RecordInsurancePolicy(w.officer, x)
		wantRefused(t, c.what, err, c.code, c.path)
	}
	for _, c := range []struct {
		what       string
		code, path string
		change     func(*stlapi.RecordInsurancePolicy)
	}{
		{"another number", kernel.CodeInvalidState, "/args/policy_number", func(c *stlapi.RecordInsurancePolicy) { c.PolicyNumber = "SCH-2" }},
		{"another insurer", kernel.CodeInvalidState, "/args/insurer", func(c *stlapi.RecordInsurancePolicy) { c.Insurer = stlapi.Insurer{PartyID: "agent.9"} }},
		{"another currency", kernel.CodeInvalidState, "/args/currency", func(c *stlapi.RecordInsurancePolicy) { c.Currency = stlRef(w.cny) }},
		{"an old version", kernel.CodeVersionConflict, "/args/expected_version", func(c *stlapi.RecordInsurancePolicy) { c.ExpectedVersion = 2 }},
		{"the ID as a new policy", kernel.CodeVersionConflict, "/args/expected_version", func(c *stlapi.RecordInsurancePolicy) { c.ExpectedVersion, c.Reason = 0, "" }},
	} {
		x := w.policyCmd("policy.1", 1)
		c.change(&x)
		_, err = w.stl.RecordInsurancePolicy(w.officer, x)
		wantRefused(t, c.what, err, c.code, c.path)
	}

	// The renewal starts when the first year is over; until then the first year's terms stand.
	renewal := w.policyCmd("policy.1", 1)
	renewal.ValidFrom, renewal.ValidUntil, renewal.CommercialPercent = stamp(w.until), stamp(w.until.AddDate(1, 0, 0)), "85"
	r, err = w.stl.RecordInsurancePolicy(w.officer, renewal)
	w.must(err)
	v, err := w.stl.GetInsurancePolicy(w.officer, "policy.1")
	w.must(err)
	if r.RowVersion != 2 || v.State != stlapi.InsuranceInForce || v.Terms.CommercialPercent != "90" || v.Terms.PoliticalPercent != "95.5" || len(v.Versions) != 2 ||
		!v.Versions[1].EffectiveFrom.Equal(w.until) || v.Versions[1].Terms.CommercialPercent != "85" || v.Versions[1].Reason == "" ||
		v.Versions[0].RecordedBy.ID != "officer.1" || v.Terms.MaximumLiabilityMinor != "500000000" || v.InsurerName == "" || v.MinorUnits != 2 {
		t.Fatalf("with its renewal %+v", v)
	}
	w.stl.Clock = laterClock{366 * 24 * time.Hour}
	if v, err = w.stl.GetInsurancePolicy(w.officer, "policy.1"); err != nil || v.State != stlapi.InsuranceInForce || v.Terms.CommercialPercent != "85" {
		t.Fatalf("a year later %+v %v", v, err)
	}
	w.stl.Clock = laterClock{}

	// The insurer ends the policy in its first year: the renewal ends with it.
	end := stlapi.EndInsurancePolicy{IdempotencyKey: w.key(), PolicyID: "policy.1", ExpectedVersion: 2, EndedFrom: stamp(time.Now()),
		Reason: "保险人解除保单（合成）", EvidenceIDs: []string{w.notice}}
	for who, ctx := range map[string]context.Context{"the credit officer": w.officer, "an AI agent": agent} {
		if _, err := w.stl.EndInsurancePolicy(ctx, end); code(err) != kernel.CodePermissionDenied {
			t.Fatalf("%s ends a policy: %v", who, err)
		}
	}
	early := end
	early.IdempotencyKey, early.EndedFrom = w.key(), stamp(w.from.Add(-time.Second))
	_, err = w.stl.EndInsurancePolicy(w.manager, early)
	wantRefused(t, "an end before any terms are valid", err, kernel.CodeInvalidKnownValue, "/args/ended_from")
	r, err = w.stl.EndInsurancePolicy(w.manager, end)
	w.must(err)
	for _, ahead := range []time.Duration{0, 366 * 24 * time.Hour} {
		w.stl.Clock = laterClock{ahead}
		if v, err = w.stl.GetInsurancePolicy(w.officer, "policy.1"); err != nil || r.RowVersion != 3 || r.Status != stlapi.InsuranceEnded ||
			v.State != stlapi.InsuranceEnded || v.EndedFrom.IsZero() {
			t.Fatalf("ended %+v, read %s later %+v %v", r, ahead, v, err)
		}
	}
	w.stl.Clock = laterClock{}
	end.IdempotencyKey, end.ExpectedVersion = w.key(), 3
	_, err = w.stl.EndInsurancePolicy(w.manager, end)
	wantRefused(t, "a second end", err, kernel.CodeInvalidState, "/args/policy_id")
	anew := w.policyCmd("policy.1", 3)
	w.must2(w.stl.RecordInsurancePolicy(w.officer, anew))
	if v, err = w.stl.GetInsurancePolicy(w.sales, "policy.1"); err != nil || v.State != stlapi.InsuranceInForce || len(v.Versions) != 4 || v.Versions[2].Terms != nil {
		t.Fatalf("recorded anew %+v %v", v, err)
	}

	if err = w.exec("company.A", `UPDATE brant_stl.credit_insurance_policy_version SET commercial_percent = 100`); err == nil {
		t.Fatal("a version changed")
	}
	if err = w.exec("company.A", `UPDATE brant_stl.credit_insurance_policy SET row_version = row_version + 1`); err == nil {
		t.Fatal("a version without its entry committed")
	}
	if err = w.exec("company.A", `DELETE FROM brant_stl.credit_insurance_policy_version`); err == nil {
		t.Fatal("a version was deleted")
	}
	if n := w.count("company.B", "brant_stl.credit_insurance_policy_version"); n != 0 {
		t.Fatalf("company.B sees %d versions", n)
	}
	_, err = w.stl.GetInsurancePolicy(w.officer, "policy.none")
	w.want(err, kernel.CodeNotFound)
	for typ, n := range map[string]int{stlapi.EventInsurancePolicyRecorded: 3, stlapi.EventInsurancePolicyEnded: 1} {
		if got := w.eventCount(typ, "policy_id", "policy.1"); got != n {
			t.Errorf("%d events %s, want %d", got, typ, n)
		}
	}
}

// eventCount counts STL's Outbox events of type typ whose member key is id.
func (w *insuredWorld) eventCount(typ, key, id string) int {
	n := 0
	for _, e := range w.events("company.A", stlapi.Source) {
		if e.Type == typ && e.Payload[key] == id {
			n++
		}
	}
	return n
}

// STL-INV-024: the insurer's limit for a buyer is recorded under a policy that stands, for a customer PTY confirmed, once
// for each payment mode of a policy, customer and currency; whom it is for, its policy and its currency never change; the
// credit manager records its end. The lists narrow by state, customer, end and text, and page.
func TestBuyerLimitsAreRecordedUnderAPolicyThatStands(t *testing.T) {
	w := newInsuredWorld(t)
	_, err := w.stl.RecordBuyerLimit(w.officer, w.buyerLimitCmd("buyer.1", 0, "1000.00"))
	wantRefused(t, "under no policy", err, kernel.CodeReferenceInvalid, "/args/policy_id")
	w.insured("1000.00")
	for _, c := range []struct {
		what       string
		id         string
		version    int64
		code, path string
		change     func(*stlapi.RecordBuyerLimit)
	}{
		{"a customer PTY does not know", "buyer.x", 0, kernel.CodeReferenceInvalid, "/args/party_id", func(c *stlapi.RecordBuyerLimit) { c.PartyID = "party.none" }},
		{"a second limit for open account", "buyer.x", 0, stlapi.CodeBusinessKeyConflict, "/args/payment_modes", func(*stlapi.RecordBuyerLimit) {}},
		{"nothing", "buyer.x", 0, kernel.CodeInvalidKnownValue, "/args/approved_amount", func(c *stlapi.RecordBuyerLimit) { c.ApprovedAmount = "0" }},
		{"a third of a cent", "buyer.x", 0, kernel.CodeInvalidKnownValue, "/args/approved_amount", func(c *stlapi.RecordBuyerLimit) { c.ApprovedAmount = "1.001" }},
		{"another customer", "buyer.1", 1, kernel.CodeInvalidState, "/args/party_id", func(c *stlapi.RecordBuyerLimit) { c.PartyID = "customer.2" }},
		{"another currency", "buyer.1", 1, kernel.CodeInvalidState, "/args/currency", func(c *stlapi.RecordBuyerLimit) { c.Currency = stlRef(w.cny) }},
		{"an old version", "buyer.1", 2, kernel.CodeVersionConflict, "/args/expected_version", func(*stlapi.RecordBuyerLimit) {}},
	} {
		x := w.buyerLimitCmd(c.id, c.version, "500.00")
		c.change(&x)
		_, err = w.stl.RecordBuyerLimit(w.officer, x)
		wantRefused(t, c.what, err, c.code, c.path)
	}
	// Another mode, another currency and another customer are other limits.
	documents := w.buyerLimitCmd("buyer.docs", 0, "800.00")
	documents.PaymentModes = []string{stlapi.ModeDocumentsAgainstAcceptance, stlapi.ModeDocumentsAgainstPayment}
	documents.Conditions = "须取得承兑汇票（合成）"
	w.must2(w.stl.RecordBuyerLimit(w.officer, documents))
	inCNY := w.buyerLimitCmd("buyer.cny", 0, "7000.00")
	inCNY.Currency = stlRef(w.cny)
	w.must2(w.stl.RecordBuyerLimit(w.officer, inCNY))
	second := w.buyerLimitCmd("buyer.2", 0, "300.00")
	second.PartyID, second.ValidUntil = "customer.2", stamp(w.from.AddDate(0, 1, 0))
	w.must2(w.stl.RecordBuyerLimit(w.officer, second))

	_, err = w.stl.EndBuyerLimit(w.officer, w.endLimitCmd("buyer.docs", 1, time.Now()))
	w.want(err, kernel.CodePermissionDenied)
	r, err := w.stl.EndBuyerLimit(w.manager, w.endLimitCmd("buyer.docs", 1, time.Now()))
	w.must(err)
	if r.Status != stlapi.InsuranceEnded || r.RowVersion != 2 || r.ObjectID != "buyer.docs" {
		t.Fatalf("ended %+v", r)
	}
	v := w.buyerLimit("buyer.docs")
	if v.State != stlapi.InsuranceEnded || v.PolicyState != stlapi.InsuranceInForce || v.EndedFrom.IsZero() || v.RemainingMinor != "" || v.OpenMinor != "0" ||
		v.Terms.ApprovedMinor != "80000" || v.Terms.Conditions != documents.Conditions || !slices.Equal(v.Terms.PaymentModes, documents.PaymentModes) ||
		len(v.Versions) != 2 || v.Versions[1].Terms != nil || v.Versions[1].RecordedBy.ID != "manager.1" || v.PolicyNumber != "SCH-policy.1" {
		t.Fatalf("ended limit %+v", v)
	}
	if v = w.buyerLimit("buyer.1"); v.State != stlapi.InsuranceInForce || v.RemainingMinor != "100000" || v.OpenMinor != "0" || v.Terms.MaxTermDays != 30 {
		t.Fatalf("limit %+v", v)
	}

	ids := func(q stlapi.BuyerLimitListQuery) string {
		t.Helper()
		var out []string
		for {
			p, err := w.stl.ListBuyerLimits(w.sales, q)
			w.must(err)
			for _, l := range p.BuyerLimits {
				out = append(out, l.InsuredLimitID)
			}
			if q.After = p.Next; q.After == "" {
				return strings.Join(out, " ")
			}
		}
	}
	for _, c := range []struct {
		q    stlapi.BuyerLimitListQuery
		want string
	}{
		{stlapi.BuyerLimitListQuery{Limit: 1}, "buyer.docs buyer.2 buyer.cny buyer.1"},
		{stlapi.BuyerLimitListQuery{PartyID: "customer.1", State: stlapi.InsuranceInForce}, "buyer.cny buyer.1"},
		{stlapi.BuyerLimitListQuery{State: stlapi.InsuranceEnded}, "buyer.docs"},
		{stlapi.BuyerLimitListQuery{EndingBefore: stamp(w.from.AddDate(0, 2, 0))}, "buyer.2"},
		{stlapi.BuyerLimitListQuery{Search: "BL-buyer.c"}, "buyer.cny"},
		{stlapi.BuyerLimitListQuery{PolicyID: "policy.none"}, ""},
		{stlapi.BuyerLimitListQuery{State: stlapi.InsuranceExpired}, ""},
	} {
		if got := ids(c.q); got != c.want {
			t.Errorf("%+v: %q, want %q", c.q, got, c.want)
		}
	}
	policies, err := w.stl.ListInsurancePolicies(w.sales, stlapi.InsurancePolicyListQuery{State: stlapi.InsuranceInForce, Search: "sch-POLICY"})
	w.must(err)
	p, err := w.stl.GetInsurancePolicy(w.sales, "policy.1")
	w.must(err)
	if len(policies.Policies) != 1 || policies.Policies[0].PolicyID != "policy.1" || len(p.BuyerLimits) != 4 {
		t.Fatalf("policies %+v, limits of the policy %d", policies, len(p.BuyerLimits))
	}
	outside := w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: actorRef("human", "officer.b"), Permissions: []string{"stl.read"}, DataScope: "company"})
	other, err := w.stl.ListBuyerLimits(outside, stlapi.BuyerLimitListQuery{})
	w.must(err)
	_, err = w.stl.GetBuyerLimit(outside, "buyer.1")
	if len(other.BuyerLimits) != 0 || code(err) != kernel.CodeNotFound {
		t.Fatalf("company.B sees %+v, %v", other, err)
	}

	// Under a policy that ended, no terms are recorded until the policy has some.
	w.must2(w.stl.EndInsurancePolicy(w.manager, stlapi.EndInsurancePolicy{IdempotencyKey: w.key(), PolicyID: "policy.1", ExpectedVersion: 1,
		EndedFrom: now(), Reason: "保险人解除保单（合成）", EvidenceIDs: []string{w.notice}}))
	_, err = w.stl.RecordBuyerLimit(w.officer, w.buyerLimitCmd("buyer.1", 1, "900.00"))
	wantRefused(t, "under an ended policy", err, kernel.CodeInvalidState, "/args/policy_id")
	if v = w.buyerLimit("buyer.1"); v.State != stlapi.InsuranceInForce || v.PolicyState != stlapi.InsuranceEnded || v.RemainingMinor != "" {
		t.Fatalf("limit under an ended policy %+v", v)
	}
}

// STL-INV-024: a credit limit whose Sinosure amount names a buyer limit asks for no more, no longer and in no other currency
// than the insurer approved for that customer, when it is requested and again when it is published: an end recorded between
// the two refuses the approval. The customer's credit and the buyer limit then name each other. A credit limit that names
// none is requested and published as before, whatever its amount.
func TestACreditLimitRestsOnTheInsurersLimit(t *testing.T) {
	w := newInsuredWorld(t)
	w.insured("1000.00")
	second := w.buyerLimitCmd("buyer.2", 0, "9000.00")
	second.PartyID = "customer.2"
	w.must2(w.stl.RecordBuyerLimit(w.officer, second))
	inCNY := w.buyerLimitCmd("buyer.cny", 0, "7000.00")
	inCNY.Currency = stlRef(w.cny)
	w.must2(w.stl.RecordBuyerLimit(w.officer, inCNY))
	for _, c := range []struct {
		what          string
		amount, limit string
		code, path    string
		change        func(*stlapi.RequestCreditLimit)
	}{
		{"a cent more", "1000.01", "buyer.1", kernel.CodeInvalidKnownValue, "/args/sources/0/amount", nil},
		{"a microsecond longer", "1000.00", "buyer.1", kernel.CodeInvalidKnownValue, "/args/valid_until", func(c *stlapi.RequestCreditLimit) {
			c.ValidUntil = stamp(w.until.Add(time.Microsecond))
		}},
		{"another customer's", "1000.00", "buyer.2", kernel.CodeReferenceInvalid, "/args/sources/0/insured_limit_id", nil},
		{"in another currency", "1000.00", "buyer.cny", stlapi.CodeFXScopeMismatch, "/args/sources/0/insured_limit_id", nil},
		{"one nobody recorded", "1000.00", "buyer.none", kernel.CodeReferenceInvalid, "/args/sources/0/insured_limit_id", nil},
	} {
		x := w.creditLimitCmd("limit.x", c.amount, c.limit)
		if c.change != nil {
			c.change(&x)
		}
		_, err := w.stl.RequestCreditLimit(w.sales, x)
		wantRefused(t, c.what, err, c.code, c.path)
	}

	// The insurer revokes the limit between the request and the approval; its new terms let it through.
	w.must2(w.stl.RequestCreditLimit(w.sales, w.creditLimitCmd("limit.1", "1000.00", "buyer.1")))
	w.must2(w.stl.EndBuyerLimit(w.manager, w.endLimitCmd("buyer.1", 1, time.Now())))
	_, err := w.publishLimit("limit.1", 1)
	wantRefused(t, "revoked before the approval", err, kernel.CodeInvalidState, "/args/request_id")
	w.must2(w.stl.RecordBuyerLimit(w.officer, w.buyerLimitCmd("buyer.1", 2, "999.99")))
	_, err = w.publishLimit("limit.1", 1)
	wantRefused(t, "reduced before the approval", err, kernel.CodeInvalidKnownValue, "/args/request_id")
	w.must2(w.stl.RecordBuyerLimit(w.officer, w.buyerLimitCmd("buyer.1", 3, "1000.00")))
	r, err := w.publishLimit("limit.1", 1)
	w.must(err)
	if r.Status != stlapi.RequestPublished || r.LimitVersion != 1 {
		t.Fatalf("published %+v", r)
	}
	c, err := w.stl.GetCustomerCredit(w.sales, "customer.1")
	w.must(err)
	if c.LimitInForce == nil || c.LimitInForce.InsuredLimitID != "buyer.1" || c.InsuredLimit == nil || c.InsuredLimit.InsuredLimitID != "buyer.1" ||
		c.InsuredLimit.RemainingMinor != "100000" || c.InsuredLimit.State != stlapi.InsuranceInForce || c.Requests[0].Sources[0].InsuredLimitID != "buyer.1" {
		t.Fatalf("customer credit %+v, insured %+v", c.LimitInForce, c.InsuredLimit)
	}
	if v := w.buyerLimit("buyer.1"); len(v.CreditLimits) != 1 || v.CreditLimits[0].RequestID != "limit.1" || !v.CreditLimits[0].InForce {
		t.Fatalf("credit limits of buyer.1 %+v", v.CreditLimits)
	}

	// A typed Sinosure amount without the buyer limit stays what it was.
	w.creditLimit("limit.typed", "4000.00", "")
	if c, err = w.stl.GetCustomerCredit(w.sales, "customer.1"); err != nil || c.LimitInForce.AmountMinor != "400000" || c.LimitInForce.InsuredLimitID != "" ||
		c.InsuredLimit != nil {
		t.Fatalf("typed %+v %+v %v", c.LimitInForce, c.InsuredLimit, err)
	}
}

// STL-INV-025: what a shipment leaves on credit is what settlement then schedules of the same goods, to the cent. An order
// of 1,000.00 is 20 % on confirmation, 50 % 30 days and 30 % 20 days after shipment and leaves in three parts of 333.33,
// 333.33 and 333.34, the last with 5.00 beyond the plan: each part leaves on credit the sum of the installments its statement
// has on the stages after shipment. The limit covers exactly what leaves (805.00): one cent less approved, and the last part
// does not leave; a payment of that cent lets it. What is paid is no longer open, however the payment is applied.
func TestWhatLeavesOnInsuredCreditIsWhatSettlementSchedules(t *testing.T) {
	w := newInsuredWorld(t)
	w.insured("805.00")
	w.creditLimit("limit.1", "805.00", "buyer.1")
	o := w.onCredit("order.1", "80000", payStage("P1", "order_confirmed", "20000"), creditStage("P2", 30, "50000"), creditStage("P3", 20, "30000"))
	shipped := int64(0)
	for i, minor := range []int64{33333, 33333, 33834} {
		id, statement := fmt.Sprintf("shipment.%d", i+1), fmt.Sprintf("statement.%d", i+1)
		if i == 2 {
			// The insurer reduces the limit by a cent; the figures say so, and the cent the customer pays frees it.
			w.must2(w.stl.RecordBuyerLimit(w.officer, w.buyerLimitCmd("buyer.1", 1, "804.99")))
			blocked(t, "a cent more than approved", w.guard(asks(o, id, fmt.Sprint(shipped), fmt.Sprint(minor))), stlapi.InsuranceLimitUsedUp, "covers 804.99 USD", "466.66 USD is open", "338.34 USD more")
			w.usdReceipt("fund.cent", "0.01")
			w.must2(w.applyTo("app.cent", "fund.cent", "statement.1", "P2", "0.01"))
		}
		v := w.leaves(o, id, fmt.Sprint(shipped), fmt.Sprint(minor))
		if v.Status != stlapi.CreditWithinInsuredLimit || v.LimitVersion == 0 || v.PolicyVersion != 1 {
			t.Fatalf("%s: %+v", id, v)
		}
		w.settle(statement, id)
		credit := int64(0)
		for _, x := range w.receivable(statement).Installments {
			if x.StageID != "P1" {
				credit += minorOf(t, x.AmountMinor)
			}
		}
		if fmt.Sprint(credit) != v.OnCredit.MinorString() || v.Share.String() != v.OnCredit.String() {
			t.Fatalf("%s leaves %s on credit, its statement schedules %d", id, v.OnCredit.MinorString(), credit)
		}
		shipped += minor
	}
	v := w.buyerLimit("buyer.1")
	if v.OpenMinor != "80499" || v.RemainingMinor != "0" || len(v.Shipments) != 3 {
		t.Fatalf("all left %+v", v.BuyerLimitStandingView)
	}
	// The first part is paid, then the third stage: the payments cover the earliest goods first.
	w.usdReceipt("fund.rest", "804.99")
	w.must2(w.applyTo("app.1", "fund.rest", "statement.1", "P2", "133.32"))
	w.must2(w.applyTo("app.3", "fund.rest", "statement.3", "P3", "300.00"))
	if v = w.buyerLimit("buyer.1"); v.OpenMinor != "37167" || v.RemainingMinor != "43332" {
		t.Fatalf("partly paid %+v", v.BuyerLimitStandingView)
	}
	open := map[string]string{}
	for _, s := range v.Shipments {
		open[s.ShipmentID] = s.OnCreditMinor + "/" + s.OpenMinor
	}
	if open["shipment.1"] != "13333/0" || open["shipment.2"] != "33333/3333" || open["shipment.3"] != "33834/33834" {
		t.Fatalf("open by shipment %v", open)
	}
	w.must2(w.applyTo("app.2", "fund.rest", "statement.2", "P2", "333.33"))
	w.must2(w.applyTo("app.3.2", "fund.rest", "statement.3", "P2", "33.34"))
	w.must2(w.applyTo("app.3.over", "fund.rest", "statement.3", "", "5.00"))
	if v = w.buyerLimit("buyer.1"); v.OpenMinor != "0" || v.RemainingMinor != "80499" {
		t.Fatalf("paid %+v", v.BuyerLimitStandingView)
	}
}

// STL-INV-025: every answer of CreditInsuranceGuard, asked as FUL asks (v2, which answers what v1 answers but for the ways
// of payment: TestTheInsurerCoversTheWayOfPaymentItApproved). An order on no buyer limit answers not_insured
// however it is asked, so its release reads nothing more. An insured one is asked for its amounts; the longest term of its
// stages on credit is the insurer's longest at most, and a day more is refused with the stage; policy and limit are in force
// at that instant; a customer's credit limit that rests on no insurer any more is the company's own risk. The credit
// manager's release of an excess over the company's limit does not widen the insurer's.
func TestCreditInsuranceGuardAnswersForEachOrder(t *testing.T) {
	w := newInsuredWorld(t)
	w.creditLimit("limit.own", "5000.00", "")
	own := w.onCredit("order.own", "100000", creditStage("P1", 90, "100000"))
	prepaid := w.live(w.draft("order.prepaid", w.usd, "0", payStage("P1", "before_shipment", "100000")))
	for _, q := range []stlapi.CreditInsuranceQuery{asks(own, "s.own", "", ""), asks(own, "s.own", "0", "100000"), leaving(asks(own, "s.own", "0", "100000")),
		asks(prepaid, "s.prepaid", "", ""), {OrderID: "order.none", OrderRevision: 1, ShipmentID: "s.none", At: time.Now()}} {
		if v := w.guard(q); v.Status != stlapi.CreditNotInsured || !v.Satisfied() || v.Insured() || v.InsuredLimitID != "" {
			t.Fatalf("%s: %+v", q.OrderID, v)
		}
	}
	if n := w.count("company.A", "brant_stl.insured_shipment"); n != 0 {
		t.Fatalf("%d shipments on no insured limit", n)
	}

	w.insured("1000.00")
	w.creditLimit("limit.1", "1000.00", "buyer.1")
	if v := w.guard(asks(own, "s.own", "0", "100000")); v.Status != stlapi.CreditNotInsured {
		t.Fatalf("an order reserved before the customer was insured: %+v", v)
	}
	w.orders.setStatus("order.own", "cancelled")
	w.must2(w.stl.ReleaseCredit(w.officer, stlapi.ReleaseCredit{IdempotencyKey: w.key(), ReservationID: "res.order.own", ExpectedVersion: 1,
		Reason: "订单已取消，释放占用"}))
	o := w.onCredit("order.1", "100000", creditStage("P1", 30, "100000"))
	if v := w.guard(asks(o, "s.1", "", "")); v.Status != stlapi.InsuranceAmountsRequired || !v.Insured() || v.Satisfied() || v.InsuredLimitID != "buyer.1" {
		t.Fatalf("without amounts %+v", v)
	}
	if v := w.guard(asks(o, "s.1", "0", "0")); v.Status != stlapi.CreditNothingOnCredit || !v.Satisfied() {
		t.Fatalf("goods worth nothing %+v", v)
	}
	unknown := asks(o, "s.1", "0", "100000")
	unknown.OrderRevision = 2
	blocked(t, "a revision STL has not", w.guard(unknown), stlapi.InsuranceNoAccount, "order.1", "revision 2")
	if v, err := w.d.insuranceGuard(w.scope("company.B"), asks(o, "s.1", "0", "100000")); err != nil || v.Status != stlapi.CreditNotInsured {
		t.Fatalf("company.B: %+v %v", v, err)
	}
	if v := w.guard(asks(o, "s.1", "0", "100000")); v.Status != stlapi.CreditWithinInsuredLimit || v.Share.MinorString() != "100000" ||
		v.Open.MinorString() != "0" || v.Evidence() != "within_limit/buyer.1@1/policy.1@1/modes=open_account/open=0/share=100000/approved=100000/USD" {
		t.Fatalf("30 days %+v %s", v, v.Evidence())
	}

	// The insurer shortens the term by a day.
	shorter := w.buyerLimitCmd("buyer.1", 1, "1000.00")
	shorter.MaxTermDays = ptr(29)
	w.must2(w.stl.RecordBuyerLimit(w.officer, shorter))
	blocked(t, "a day too long", w.guard(asks(o, "s.1", "0", "100000")), stlapi.InsuranceTermTooLong, "stage P1 gives 30 days", "terms up to 29")
	w.must2(w.stl.RecordBuyerLimit(w.officer, w.buyerLimitCmd("buyer.1", 2, "1000.00")))

	// The limit, then the policy, is not in force at the instant asked.
	at := asks(o, "s.1", "0", "100000")
	at.At = w.until
	blocked(t, "when the policy expires", w.guard(at), stlapi.InsurancePolicyNotInForce, "policy.1 is expired")
	w.must2(w.stl.EndBuyerLimit(w.manager, w.endLimitCmd("buyer.1", 3, time.Now())))
	blocked(t, "revoked", w.guard(leaving(asks(o, "s.1", "0", "100000"))), stlapi.InsuranceLimitNotInForce, "buyer.1 is ended", "new terms")
	at.At = w.from.Add(time.Minute)
	blocked(t, "before the terms applied", w.guard(at), stlapi.InsurancePolicyNotInForce, "not_yet_valid")
	if n := w.count("company.A", "brant_stl.insured_shipment"); n != 0 {
		t.Fatalf("%d shipments left while blocked", n)
	}
	w.must2(w.stl.RecordBuyerLimit(w.officer, w.buyerLimitCmd("buyer.1", 4, "1000.00")))
	w.leaves(o, "s.1", "0", "60000")

	// The company releases another order over its own limit; the insurer's stays.
	b := w.draft("order.2", w.usd, "40001", creditStage("P1", 30, "40001"))
	x, err := w.stl.ReserveCredit(w.sales, w.reserveCmd(b))
	w.must(err)
	if x.Status != stlapi.StatusDecisionOpened {
		t.Fatalf("over the limit %+v", x)
	}
	w.must2(w.stl.DecideCreditException(w.manager, stlapi.DecideCreditException{IdempotencyKey: w.key(), DecisionID: x.DecisionID, ExpectedVersion: 1,
		Decision: stlapi.DecisionRelease, CreditPolicy: stlRef(w.credit), Reason: creditReason}))
	w.must2(w.stl.ReserveCredit(w.sales, w.reserveCmd(b)))
	w.live(b)
	blocked(t, "released by the credit manager", w.guard(asks(b, "s.2", "0", "40001")), stlapi.InsuranceLimitUsedUp, "600.00 USD is open", "400.01 USD more")
	if v := w.guard(asks(b, "s.2", "0", "40000")); v.Status != stlapi.CreditWithinInsuredLimit {
		t.Fatalf("exactly the approved amount %+v", v)
	}

	// Another credit limit of the customer, on nobody's insurance, is the company's own risk.
	w.creditLimit("limit.2", "5000.00", "")
	if v := w.guard(asks(b, "s.2", "0", "40001")); v.Status != stlapi.CreditOwnRisk || !v.Satisfied() || !v.Insured() || v.Evidence() != "own_risk/buyer.1" {
		t.Fatalf("own risk %+v %s", v, v.Evidence())
	}

	for what, args := range map[string][]any{
		"one amount alone":                   {"order.1", int64(1), "s.1", nil, "1", false, time.Now()},
		"a negative amount":                  {"order.1", int64(1), "s.1", "0", "-1", false, time.Now()},
		"a part of a cent":                   {"order.1", int64(1), "s.1", "0", "1.5", false, time.Now()},
		"no shipment":                        {"order.1", int64(1), nil, "0", "1", false, time.Now()},
		"no word on whether the goods leave": {"order.1", int64(1), "s.1", "0", "1", nil, time.Now()},
	} {
		if err := w.d.in(w.d.scope, func(ctx context.Context, exec bentopg.Executor) error {
			_, err := exec.Exec(ctx, stlapi.CreditInsuranceGuardSQLV2, args...)
			return err
		}); err == nil {
			t.Errorf("%s is answered", what)
		}
	}
	for _, function := range []string{stlapi.CreditInsuranceGuardFunction, stlapi.CreditInsuranceGuardFunctionV2} {
		var definer, executable, public bool
		var config []string
		w.must(w.d.app.QueryRow(context.Background(), `SELECT p.prosecdef, p.proconfig, has_function_privilege('brant_app', p.oid, 'EXECUTE'),
			has_function_privilege('public', p.oid, 'EXECUTE') FROM pg_proc p
			WHERE p.oid = ($1 || '(text, bigint, text, numeric, numeric, boolean, timestamptz)')::regprocedure`, function).
			Scan(&definer, &config, &executable, &public))
		if !definer || len(config) != 1 || config[0] != "search_path=pg_catalog, pg_temp" || !executable || public {
			t.Fatalf("%s: security definer %v, config %v, brant_app %v, public %v", function, definer, config, executable, public)
		}
	}
}

// STL-INV-025, CreditInsuranceGuard v2: the insurer covers the ways of payment it approved. Its limit is for open account;
// the order of 500.00 is on open account for 200.00 and against acceptance (D/A) for 300.00, so no part of it leaves and
// nothing is written, until the stage against acceptance is paid in full — not a cent less, and not for goods beyond the plan,
// which fall due with it — or the insurer approves that way too. A limit for acceptance alone does not cover an open account.
// v1 stays as it was: it does not ask.
func TestTheInsurerCoversTheWayOfPaymentItApproved(t *testing.T) {
	w := newInsuredWorld(t)
	w.insured("1000.00")
	w.creditLimit("limit.1", "1000.00", "buyer.1")
	accepted := creditStage("P2", 30, "30000")
	accepted.Instrument = stlapi.InstrumentDocumentsAgainstAcceptance
	o := w.onCredit("order.1", "50000", creditStage("P1", 30, "20000"), accepted)
	approves := func(version int64, modes ...string) {
		t.Helper()
		c := w.buyerLimitCmd("buyer.1", version, "1000.00")
		c.PaymentModes = modes
		w.must2(w.stl.RecordBuyerLimit(w.officer, c))
	}
	refused := func(what string, v stlapi.CreditInsuranceVerdict, stage, mode, approved string) {
		t.Helper()
		blocked(t, what, v, stlapi.InsuranceModeNotApproved, "Payment stage "+stage+" is on "+strings.ReplaceAll(mode, "_", " ")+";",
			"buyer limit buyer.1 covers "+strings.NewReplacer("_", " ", ",", ", ").Replace(approved)+":")
		if want := fmt.Sprintf("mode_not_approved/buyer.1@%d/%s/mode=%s/approved=%s", v.LimitVersion, stage, mode, approved); v.Evidence() != want {
			t.Fatalf("%s: the evidence is %s, want %s", what, v.Evidence(), want)
		}
	}
	const onAcceptance = stlapi.ModeDocumentsAgainstAcceptance
	refused("the whole order", w.guard(leaving(asks(o, "s.1", "0", "50000"))), "P2", onAcceptance, stlapi.ModeOpenAccount)
	refused("goods worth the first stage", w.guard(leaving(asks(o, "s.1", "0", "20000"))), "P2", onAcceptance, stlapi.ModeOpenAccount)
	if n := w.count("company.A", "brant_stl.insured_shipment"); n != 0 {
		t.Fatalf("%d shipments left on a way of payment the insurer did not approve", n)
	}
	q := asks(o, "s.1", "0", "50000")
	var before stlapi.CreditInsuranceVerdict
	w.must(w.d.in(w.d.scope, func(ctx context.Context, exec bentopg.Executor) (err error) {
		before, err = stlapi.ScanCreditInsurance(q, exec.QueryRow(ctx, stlapi.CreditInsuranceGuardSQL, stlapi.CreditInsuranceArgs(q)...).Scan)
		return err
	}))
	if before.Status != stlapi.CreditWithinInsuredLimit || before.CreditModes != nil || before.Evidence() != "within_limit/buyer.1@1/policy.1@1/open=0/share=50000/approved=100000/USD" {
		t.Fatalf("v1 %+v %s", before, before.Evidence())
	}

	w.usdReceipt("fund.1", "300.00")
	w.must2(w.apply("app.1", "fund.1", "order.1", "P2", "299.99"))
	refused("a cent of the stage unpaid", w.guard(q), "P2", onAcceptance, stlapi.ModeOpenAccount)
	w.must2(w.apply("app.2", "fund.1", "order.1", "P2", "0.01"))
	if v := w.guard(q); v.Status != stlapi.CreditWithinInsuredLimit || v.OnCredit.String() != "200.00 USD" ||
		v.Evidence() != "within_limit/buyer.1@1/policy.1@1/modes=open_account/open=0/share=20000/approved=100000/USD" {
		t.Fatalf("the stage against acceptance is paid: %+v %s", v, v.Evidence())
	}
	refused("a cent beyond the plan", w.guard(asks(o, "s.1", "0", "50001")), "P2", onAcceptance, stlapi.ModeOpenAccount)

	approves(1, stlapi.ModeOpenAccount, onAcceptance)
	if v := w.leaves(o, "s.1", "0", "50001"); v.OnCredit.String() != "200.01 USD" || v.Evidence() !=
		"within_limit/buyer.1@2/policy.1@1/modes=documents_against_acceptance,open_account/open=0/share=20001/approved=100000/USD" {
		t.Fatalf("both approved: %+v %s", v, v.Evidence())
	}
	if n := w.count("company.A", "brant_stl.insured_shipment"); n != 1 {
		t.Fatalf("%d shipments left under the limit, want 1", n)
	}
	// All is paid, the cent beyond the plan as an installment of no stage. An amendment then takes it into the last stage and
	// adds 100.00 on open account: the stage against acceptance stands paid in full, so the goods added ask for the open
	// account alone.
	w.settle("statement.1", "s.1")
	w.usdReceipt("fund.2", "200.01")
	w.must2(w.applyTo("app.3", "fund.2", "statement.1", "P1", "200.00"))
	w.must2(w.applyTo("app.4", "fund.2", "statement.1", "", "0.01"))
	approves(2, stlapi.ModeOpenAccount)
	accepted.AmountMinor = "30001"
	amended := o
	amended.Status, amended.Binding.OrderRevision, amended.Binding.OrderHash = stl.OrderActive, 2, orderHashOf("order.1", 2)
	amended.Stages, amended.CreditPortionMinor = []stl.OrderStage{creditStage("P1", 30, "30000"), accepted}, "60001"
	w.orders.put(amended)
	reserve := w.reserveCmd(amended)
	reserve.ReservationID += ".2"
	w.must2(w.stl.ReserveCredit(w.sales, reserve))
	w.must2(w.stl.OpenPaymentPlanReview(w.system, stlapi.OpenPaymentPlanReview{IdempotencyKey: w.key(), OrderID: "order.1", OrderRevision: 2,
		OrderHash: amended.Binding.OrderHash}))
	if v := w.guard(asks(amended, "s.1b", "50001", "10000")); v.Evidence() != "within_limit/buyer.1@3/policy.1@1/modes=open_account/open=0/share=10000/approved=100000/USD" {
		t.Fatalf("goods an amendment adds: %+v %s", v, v.Evidence())
	}
	approves(3, onAcceptance)
	open := w.onCredit("order.2", "10000", creditStage("P1", 30, "10000"))
	refused("an open account", w.guard(asks(open, "s.2", "0", "10000")), "P1", stlapi.ModeOpenAccount, onAcceptance)
	approves(4, stlapi.ModeDocumentsAgainstPayment, stlapi.ModeLetterOfCredit)
	refused("ways that hold the documents", w.guard(asks(open, "s.2", "0", "10000")), "P1", stlapi.ModeOpenAccount, "documents_against_payment,letter_of_credit")
}

// A stage paid by letter of credit or against payment (D/P) is held by its documents, not by the insurer's word: it is not
// compared with the payment modes. Where the company's credit policy does not take documents for security, its amount
// counts under the insurer's limit as before; the stage on open account beside it is compared.
func TestStagesHeldByTheirDocumentsAreNotComparedWithTheInsurersModes(t *testing.T) {
	w := newInsuredWorld(t)
	w.insured("1000.00")
	w.creditLimit("limit.1", "1000.00", "buyer.1")
	open := e2Policy()
	open.CreditPolicy.DocumentsSecured = false
	w.credit = w.configure(w.editor, w.reviewer, polapi.KindCreditPolicy, "credit.open", 0, w.from, time.Time{}, open, true)
	held := func(id, instrument, minor string) stl.OrderStage {
		s := creditStage(id, 0, minor)
		s.ReleaseControl, s.Instrument = "documents", instrument
		return s
	}
	for i, instrument := range []string{stlapi.InstrumentLetterOfCredit, stlapi.InstrumentDocumentsAgainstPayment} {
		id := fmt.Sprintf("order.%d", i+1)
		o := w.onCredit(id, "20000", held("P1", instrument, "20000"))
		if v := w.guard(asks(o, "s."+id, "0", "20000")); v.Status != stlapi.CreditWithinInsuredLimit || v.OnCredit.String() != "200.00 USD" ||
			v.Evidence() != "within_limit/buyer.1@1/policy.1@1/open=0/share=20000/approved=100000/USD" {
			t.Fatalf("%s: %+v %s", instrument, v, v.Evidence())
		}
	}
	o := w.onCredit("order.3", "30000", held("P1", stlapi.InstrumentDocumentsAgainstPayment, "20000"), creditStage("P2", 30, "10000"))
	if v := w.guard(asks(o, "s.3", "0", "30000")); !strings.Contains(v.Evidence(), "/modes=open_account/") {
		t.Fatalf("beside an open account: %+v %s", v, v.Evidence())
	}
	c := w.buyerLimitCmd("buyer.1", 1, "1000.00")
	c.PaymentModes = []string{stlapi.ModeDocumentsAgainstPayment}
	w.must2(w.stl.RecordBuyerLimit(w.officer, c))
	blocked(t, "the open account beside it", w.guard(asks(o, "s.3", "0", "30000")), stlapi.InsuranceModeNotApproved, "stage P2 is on open account")
}

// STL-INV-025 for an order in another currency than the insurer's limit and for stages held by documents: the order of CNY
// 7,000.00 leaves CNY 2,000.00 on credit, USD 280.90 at the credit rate it was reserved at (0.140449, HALF_UP once); its stage
// against documents, secured by them, is no credit. The rate stays the order's when POL publishes another.
func TestInsuredCreditInAnotherCurrencyAndAgainstDocuments(t *testing.T) {
	w := newInsuredWorld(t)
	w.insured("280.90")
	w.creditLimit("limit.1", "280.90", "buyer.1")
	rate := w.fxRate("cny.usd.credit", "CNY", "USD", "0.140449", polapi.PurposeCredit)
	o := w.draft("order.cny", w.cny, "200000", stl.OrderStage{StageID: "P1", Trigger: "after_shipment", Percent: "0", AmountMinor: "500000",
		ReleaseControl: "documents"}, creditStage("P2", 30, "200000"))
	cmd := w.reserveCmd(o)
	cmd.FXRate = ptr(stlRef(rate))
	r, err := w.stl.ReserveCredit(w.sales, cmd)
	w.must(err)
	if r.Status != stlapi.ReservationReserved || r.SecuredMinor != "500000" {
		t.Fatalf("reservation %+v", r)
	}
	w.live(o)
	if v := w.guard(asks(o, "s.1", "0", "500000")); v.Status != stlapi.CreditNothingOnCredit {
		t.Fatalf("against documents %+v", v)
	}
	v := w.leaves(o, "s.1", "0", "700000")
	if v.OnCredit.String() != "2000.00 CNY" || v.Share.String() != "280.90 USD" || v.Approved.String() != "280.90 USD" {
		t.Fatalf("converted %+v", v)
	}
	l := w.buyerLimit("buyer.1")
	if l.OpenMinor != "28090" || l.RemainingMinor != "0" || len(l.Shipments) != 1 || l.Shipments[0].OpenMinor != "200000" || l.Shipments[0].LimitOpenMinor != "28090" ||
		l.Shipments[0].Currency != "CNY" {
		t.Fatalf("limit %+v %+v", l.BuyerLimitStandingView, l.Shipments)
	}
	secured := w.onCredit("order.docs", "0", stl.OrderStage{StageID: "P1", Trigger: "after_shipment", Percent: "0", AmountMinor: "90000", ReleaseControl: "documents"})
	if v := w.guard(asks(secured, "s.2", "0", "90000")); v.Status != stlapi.CreditNotInsured {
		t.Fatalf("an order all against documents %+v", v)
	}
}

// Two shipments of two orders take the last of a buyer limit one after the other: the second waits for the first's
// transaction and is then judged with it, so it does not leave. An end of the limit recorded while a shipment is judged
// waits for it too: what left before stays, what comes after is blocked. A reservation that names the limit does not wait
// for a shipment: the shipment may next ask for the credit of the same order (OverShipmentCreditGuard v1).
func TestShipmentsTakeTheLastOfABuyerLimitInTurn(t *testing.T) {
	w := newInsuredWorld(t)
	w.insured("1000.00")
	w.creditLimit("limit.1", "1000.00", "buyer.1")
	a := w.onCredit("order.a", "40000", creditStage("P1", 30, "40000"))
	b := w.onCredit("order.b", "60000", creditStage("P1", 30, "60000"))
	w.leaves(b, "s.b1", "0", "60000")
	over := asks(a, "s.a", "0", "40000")

	type answer struct {
		v   stlapi.CreditInsuranceVerdict
		err error
	}
	second := make(chan answer, 1)
	var first stlapi.CreditInsuranceVerdict
	w.must(w.d.in(w.d.scope, func(ctx context.Context, exec bentopg.Executor) (err error) {
		var pid int32
		if err = exec.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
			return err
		}
		q := leaving(over)
		if first, err = stlapi.ScanCreditInsuranceV2(q, exec.QueryRow(ctx, stlapi.CreditInsuranceGuardSQLV2, stlapi.CreditInsuranceArgs(q)...).Scan); err != nil {
			return err
		}
		go func() {
			v, err := w.d.insuranceGuard(w.d.scope, leaving(asks(b, "s.b2", "60000", "1")))
			second <- answer{v, err}
		}()
		await(t, "the second shipment waits on the first", func() bool { return w.d.blocks(pid) }, second)
		return nil
	}))
	if got := <-second; got.err != nil || first.Status != stlapi.CreditWithinInsuredLimit || got.v.Status != stlapi.InsuranceLimitUsedUp ||
		got.v.Open.MinorString() != "100000" {
		t.Fatalf("first %+v, second %+v %v", first, got.v, got.err)
	}

	ended := make(chan error, 1)
	w.usdReceipt("fund.1", "600.00")
	w.must2(w.apply("app.1", "fund.1", "order.b", "P1", "600.00"))
	amended := a
	amended.Status, amended.Binding.OrderRevision, amended.Binding.OrderHash = stl.OrderActive, 2, orderHashOf("order.a", 2)
	w.orders.put(amended)
	carry := w.reserveCmd(amended)
	carry.ReservationID += ".2"
	w.must(w.d.in(w.d.scope, func(ctx context.Context, exec bentopg.Executor) error {
		var pid int32
		if err := exec.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
			return err
		}
		q := leaving(asks(b, "s.b3", "60000", "1"))
		v, err := stlapi.ScanCreditInsuranceV2(q, exec.QueryRow(ctx, stlapi.CreditInsuranceGuardSQLV2, stlapi.CreditInsuranceArgs(q)...).Scan)
		if err != nil || !v.Satisfied() {
			return fmt.Errorf("the last cent: %+v %w", v, err)
		}
		soon, cancel := context.WithTimeout(w.sales, 10*time.Second)
		defer cancel()
		if r, err := w.stl.ReserveCredit(soon, carry); err != nil || r.Status != stlapi.ReservationReserved {
			return fmt.Errorf("the credit of an amended order meanwhile: %+v %w", r, err)
		}
		go func() {
			_, err := w.stl.EndBuyerLimit(w.manager, w.endLimitCmd("buyer.1", 1, time.Now()))
			ended <- err
		}()
		await(t, "the end waits on the shipment", func() bool { return w.d.blocks(pid) }, ended)
		return nil
	}))
	w.must(<-ended)
	blocked(t, "after the end", w.guard(asks(b, "s.b4", "60001", "1")), stlapi.InsuranceLimitNotInForce, "ended")
	if v := w.buyerLimit("buyer.1"); v.OpenMinor != "40001" || len(v.Shipments) != 3 {
		t.Fatalf("what left stands %+v", v)
	}
}

// confirmation is FUL's ShipmentConfirmed of shipment id of o, as FUL's command ledger writes it.
func confirmation(scope kernel.Scope, o stl.Order, id string) eventing.Envelope {
	at := kernel.Instant(time.Now())
	body, err := json.Marshal(map[string]any{"tenant_id": string(scope.Tenant), "company_id": string(scope.Company), "aggregate_type": "Shipment",
		"aggregate_id": id, "aggregate_version": 2, "actor_kind": "human", "actor_id": "merch.1", "authority_epoch": 1, "action_id": action.NewID("act", at),
		"shipment_id": id, "order_id": o.Binding.OrderID, "order_revision": o.Binding.OrderRevision, "order_hash": o.Binding.OrderHash,
		"route": fulapi.RouteSupplierDirect, "lines": []any{}, "release_id": "release.1", "confirmed_at": kernel.FormatTimestamp(at)})
	if err != nil {
		panic(err)
	}
	return eventing.Envelope{SpecVersion: eventing.SpecVersionV1, ID: eventing.EventID(action.NewID("evt", at)), Source: fulapi.Source,
		Type: fulapi.EventShipmentConfirmed, Version: 1, Scope: scope.String(), Subject: id, PartitionKey: scope.String() + "/Shipment:" + id, OccurredAt: at,
		RecordedAt: at, CorrelationID: "corr.stl.insurance", ContentType: eventing.JSONContentType, Payload: body}
}

func (w *insuredWorld) declaration(ctx context.Context, id string) stlapi.DeclarationView {
	w.t.Helper()
	v, err := w.stl.GetDeclaration(ctx, id)
	w.must(err)
	return v
}

// STL-INV-025, SM-STL-INSURANCE-DECLARATION, R30: the consumer of FUL's ShipmentConfirmed opens the declaration of a
// shipment that left on insured credit, once however often the confirmation comes, and nothing for one that did not; until
// the operator grants it the delivery is retried, and none is opened while POL does not have the company's time zone. The last
// day to declare is counted in that time zone; the day after it the declaration is overdue, by the clock. It is declared, late
// or not, not before the shipment nor in the future; corrected for a reason; or dismissed, by who did not record the limit,
// for good.
func TestEachInsuredShipmentIsDeclaredOrDismissed(t *testing.T) {
	w := newInsuredWorld(t)
	w.insured("1000.00")
	w.creditLimit("limit.1", "1000.00", "buyer.1")
	o := w.onCredit("order.1", "90000", creditStage("P1", 30, "90000"))
	w.leaves(o, "s.1", "0", "30000")
	w.leaves(o, "s.2", "30000", "30000")
	scope := w.scope("company.A")
	first, uninsured := confirmation(scope, o, "s.1"), confirmation(scope, o, "s.none")
	broken := confirmation(scope, o, "s.2")
	broken.Payload = json.RawMessage(strings.Replace(string(broken.Payload), `"aggregate_id":"s.2"`, `"aggregate_id":"s.9"`, 1))

	ev := newOrderEvents(t, w.stl.Subscriptions()...)
	relay := ev.relay(50)
	ev.enqueue(first)
	ev.once(relay)
	if s := ev.status(first.ID); s == "PUBLISHED" {
		t.Fatal("opened without the consumer's grant")
	}
	system := w.provision(bootstrap.Grant{Scope: scope, Actor: actorRef("system", "inbox.stl.insurance_declaration"),
		Permissions: []string{stlapi.CommandOpenDeclaration, "stl.read"}, DataScope: "company"})
	ev.enqueue(uninsured, broken)
	ev.drain(relay)
	ev.published(first, uninsured)
	if s := ev.status(broken.ID); s == "PUBLISHED" || len(ev.alerts.of(broken.ID)) != 1 {
		t.Fatalf("a confirmation of no one shipment: %s, %d alerts", s, len(ev.alerts.of(broken.ID)))
	}
	redelivered := first
	redelivered.ID = eventing.EventID(action.NewID("evt", time.Now()))
	w.must(ev.dispatcher.Publish(context.Background(), first))
	w.must(ev.dispatcher.Publish(context.Background(), redelivered))
	if n := w.eventCount(stlapi.EventDeclarationOpened, "shipment_id", "s.1"); n != 1 || w.count("company.A", "brant_stl.insurance_declaration") != 1 {
		t.Fatalf("opened %d times, %d declarations", n, w.count("company.A", "brant_stl.insurance_declaration"))
	}
	_, err := w.stl.OpenDeclaration(w.officer, stlapi.OpenDeclaration{IdempotencyKey: w.key(), ShipmentID: "s.2"})
	w.want(err, kernel.CodePermissionDenied)
	_, err = w.stl.OpenDeclaration(system, stlapi.OpenDeclaration{IdempotencyKey: w.key(), ShipmentID: "s.none"})
	wantRefused(t, "a shipment on no insured credit", err, kernel.CodeNotFound, "/args/shipment_id")
	w.stl.Clock = laterClock{-24 * time.Hour} // before company.A's profile
	_, err = w.stl.OpenDeclaration(system, stlapi.OpenDeclaration{IdempotencyKey: w.key(), ShipmentID: "s.2"})
	wantRefused(t, "a company without a time zone", err, kernel.CodeReferenceInvalid, "/args/shipment_id")
	w.stl.Clock = laterClock{}
	w.must2(w.stl.OpenDeclaration(system, stlapi.OpenDeclaration{IdempotencyKey: w.key(), ShipmentID: "s.2"}))

	zone := time.FixedZone("Asia/Shanghai", 8*3600)
	today := time.Now().In(zone)
	v := w.declaration(w.officer, "s.1")
	if v.State != stlapi.DeclarationOpen || v.RowVersion != 1 || v.OnCreditMinor != "30000" || v.Currency != "USD" || v.ShippedOn != today.Format(time.DateOnly) ||
		v.DeclareBy != today.AddDate(0, 0, 10).Format(time.DateOnly) || v.TimeZone != "Asia/Shanghai" || v.OrderID != "order.1" || v.InsuredLimitID != "buyer.1" ||
		v.PolicyNumber != "SCH-policy.1" || v.LimitVersion != 1 || v.PolicyVersion != 1 || v.OpenMinor != "30000" || len(v.Overdue) != 0 || v.PartyID != "customer.1" {
		t.Fatalf("opened %+v", v)
	}
	midnight := time.Date(today.Year(), today.Month(), today.Day()+11, 0, 0, 0, 0, zone)
	w.stl.Clock = laterClock{time.Until(midnight) - time.Minute}
	if v = w.declaration(w.officer, "s.1"); v.State != stlapi.DeclarationOpen {
		t.Fatalf("on the last day %s", v.State)
	}
	w.stl.Clock = laterClock{time.Until(midnight) + time.Second}
	if v = w.declaration(w.officer, "s.1"); v.State != stlapi.DeclarationOverdue {
		t.Fatalf("the day after %s", v.State)
	}
	overdue, err := w.stl.ListDeclarations(w.officer, stlapi.DeclarationListQuery{State: stlapi.DeclarationOverdue})
	w.must(err)
	open, err := w.stl.ListDeclarations(w.officer, stlapi.DeclarationListQuery{State: stlapi.DeclarationOpen})
	w.must(err)
	if len(overdue.Declarations) != 2 || len(open.Declarations) != 0 {
		t.Fatalf("overdue %d, open %d", len(overdue.Declarations), len(open.Declarations))
	}
	w.stl.Clock = laterClock{}

	declare := func(id string, version int64, on time.Time) stlapi.RecordDeclaration {
		return stlapi.RecordDeclaration{IdempotencyKey: w.key(), ShipmentID: id, ExpectedVersion: version, DeclaredOn: on.Format(time.DateOnly),
			DeclarationNumber: "DEC-" + id, Amount: "300.00", EvidenceIDs: []string{w.notice}}
	}
	for what, ctx := range map[string]context.Context{"a sales clerk": w.sales, "a credit manager": w.manager, "the consumer": system} {
		if _, err := w.stl.RecordDeclaration(ctx, declare("s.1", 1, today)); code(err) != kernel.CodePermissionDenied {
			t.Fatalf("%s declares: %v", what, err)
		}
	}
	_, err = w.stl.RecordDeclaration(w.officer, declare("s.1", 1, today.AddDate(0, 0, 1)))
	wantRefused(t, "declared tomorrow", err, kernel.CodeInvalidKnownValue, "/args/declared_on")
	_, err = w.stl.RecordDeclaration(w.officer, declare("s.1", 1, today.AddDate(0, 0, -1)))
	wantRefused(t, "declared before it left", err, kernel.CodeInvalidKnownValue, "/args/declared_on")
	_, err = w.stl.RecordDeclaration(w.officer, declare("s.1", 2, today))
	wantRefused(t, "at another version", err, kernel.CodeVersionConflict, "/args/expected_version")
	_, err = w.stl.RecordDeclaration(w.officer, declare("s.none", 1, today))
	wantRefused(t, "of no shipment", err, kernel.CodeNotFound, "/args/shipment_id")
	cmd := declare("s.1", 1, today)
	r, err := w.stl.RecordDeclaration(w.officer, cmd)
	w.must(err)
	again, err := w.stl.RecordDeclaration(w.officer, cmd)
	w.must(err)
	if r.Status != stlapi.DeclarationDeclared || r.RowVersion != 2 || !again.Replayed {
		t.Fatalf("declared %+v, again %+v", r, again)
	}
	x := declare("s.1", 2, today)
	_, err = w.stl.RecordDeclaration(w.officer, x)
	wantRefused(t, "declared twice", err, kernel.CodeInvalidState, "/args/shipment_id")
	correct := stlapi.CorrectDeclaration{IdempotencyKey: w.key(), ShipmentID: "s.1", ExpectedVersion: 2, DeclaredOn: today.Format(time.DateOnly),
		DeclarationNumber: "DEC-s.1-A", Amount: "299.99", Reason: "申报金额更正（合成）", EvidenceIDs: []string{w.notice}}
	w.must2(w.stl.CorrectDeclaration(w.officer, correct))
	v = w.declaration(w.officer, "s.1")
	if v.State != stlapi.DeclarationDeclared || v.RowVersion != 3 || v.DeclarationNumber != "DEC-s.1-A" || v.DeclaredMinor != "29999" || v.OnCreditMinor != "30000" ||
		len(v.Versions) != 2 || v.Versions[0].AmountMinor != "30000" || v.Versions[1].Reason == "" {
		t.Fatalf("corrected %+v", v)
	}

	dismiss := func(id string, version int64) stlapi.DismissDeclaration {
		return stlapi.DismissDeclaration{IdempotencyKey: w.key(), ShipmentID: id, ExpectedVersion: version, Reason: "保险人书面确认该票无需申报（合成）",
			EvidenceIDs: []string{w.notice}}
	}
	_, err = w.stl.DismissDeclaration(w.manager, dismiss("s.1", 3))
	wantRefused(t, "one declared already", err, kernel.CodeInvalidState, "/args/shipment_id")
	_, err = w.stl.DismissDeclaration(w.officer, dismiss("s.2", 1))
	w.want(err, kernel.CodePermissionDenied)
	recorder := w.assign("officer.1", "credit_officer", "credit_manager")
	_, err = w.stl.DismissDeclaration(recorder, dismiss("s.2", 1))
	if code(err) != stlapi.CodeIndependentReviewRequired {
		t.Fatalf("who recorded the limit dismisses: %v", err)
	}
	if r, err = w.stl.DismissDeclaration(w.manager, dismiss("s.2", 1)); err != nil || r.Status != stlapi.DeclarationDismissed {
		t.Fatalf("dismissed %+v %v", r, err)
	}
	_, err = w.stl.RecordDeclaration(w.officer, declare("s.2", 2, today))
	wantRefused(t, "a dismissed one", err, kernel.CodeInvalidState, "/args/shipment_id")
	if v = w.declaration(w.officer, "s.2"); v.State != stlapi.DeclarationDismissed || v.DismissedBy == nil || v.DismissedBy.ID != "manager.1" || v.DismissReason == "" ||
		len(v.DismissEvidenceIDs) != 1 {
		t.Fatalf("dismissed %+v", v)
	}
	if err = w.exec("company.A", `UPDATE brant_stl.insurance_declaration SET status = 'open', row_version = row_version + 1 WHERE shipment_id = 's.2'`); err == nil {
		t.Fatal("a dismissed declaration was reopened")
	}
	if err = w.exec("company.A", `UPDATE brant_stl.insured_shipment SET on_credit_minor = 1`); err == nil {
		t.Fatal("what a shipment left on credit changed")
	}

	// Who sees only their own records sees the declarations of their own buyer limits.
	elsewhere := w.provision(bootstrap.Grant{Scope: scope, Actor: actorRef("human", "reader.own"), Permissions: []string{"stl.read"}, DataScope: "own"})
	_, err = w.stl.GetDeclaration(elsewhere, "s.1")
	w.want(err, kernel.CodeNotFound)
	page, err := w.stl.ListDeclarations(elsewhere, stlapi.DeclarationListQuery{})
	w.must(err)
	l, err := w.stl.GetBuyerLimit(elsewhere, "buyer.1")
	w.must(err)
	if len(page.Declarations) != 0 || len(l.Shipments) != 0 || l.OpenMinor != "60000" {
		t.Fatalf("own scope: %d declarations, %d shipments, open %s", len(page.Declarations), len(l.Shipments), l.OpenMinor)
	}
	all, err := w.stl.ListDeclarations(w.sales, stlapi.DeclarationListQuery{PartyID: "customer.1", OrderID: "order.1", Search: "dec-S.1", DueBefore: today.AddDate(0, 0, 11).Format(time.DateOnly)})
	w.must(err)
	if len(all.Declarations) != 1 || all.Declarations[0].ShipmentID != "s.1" {
		t.Fatalf("listed %+v", all)
	}
}

// An insured receivable past its due date shows by when non-payment is to be reported: 60 days after the day it fell due,
// in the company's time zone, until it is paid. The shipment left 40 days ago on 30 days.
func TestAnOverdueInsuredReceivableShowsTheLastDayToReportIt(t *testing.T) {
	w := newInsuredWorld(t)
	w.insured("1000.00")
	w.creditLimit("limit.1", "1000.00", "buyer.1")
	o := w.onCredit("order.1", "80000", payStage("P1", "before_shipment", "20000"), creditStage("P2", 30, "80000"))
	w.leaves(o, "s.1", "0", "100000")
	left := time.Now().AddDate(0, 0, -40)
	w.ful.shipped(o, "s.1", "100", "100000", left)
	system := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("system", "inbox.stl.insurance_declaration"),
		Permissions: []string{stlapi.CommandOpenDeclaration, "stl.read"}, DataScope: "company"})
	w.must2(w.stl.OpenDeclaration(system, stlapi.OpenDeclaration{IdempotencyKey: w.key(), ShipmentID: "s.1"}))
	if v := w.declaration(w.officer, "s.1"); len(v.Overdue) != 0 || v.OpenMinor != "80000" {
		t.Fatalf("not settled yet %+v", v)
	}
	w.settle("statement.1", "s.1")
	v := w.declaration(w.officer, "s.1")
	if len(v.Overdue) != 1 {
		t.Fatalf("overdue %+v", v.Overdue)
	}
	x, zone := v.Overdue[0], time.FixedZone("Asia/Shanghai", 8*3600)
	if x.StatementID != "statement.1" || x.StageID != "P2" || x.AmountMinor != "80000" || x.OpenMinor != "80000" ||
		x.ReportBy != x.DueAt.In(zone).AddDate(0, 0, 60).Format(time.DateOnly) || !x.DueAt.Before(time.Now().AddDate(0, 0, -9)) {
		t.Fatalf("overdue %+v", x)
	}
	w.usdReceipt("fund.1", "800.00")
	w.must2(w.applyTo("app.1", "fund.1", "statement.1", "P2", "799.99"))
	if v = w.declaration(w.officer, "s.1"); len(v.Overdue) != 1 || v.Overdue[0].OpenMinor != "1" || v.OpenMinor != "1" {
		t.Fatalf("all but a cent %+v", v)
	}
	w.must2(w.applyTo("app.2", "fund.1", "statement.1", "P2", "0.01"))
	if v = w.declaration(w.officer, "s.1"); len(v.Overdue) != 0 || v.OpenMinor != "0" {
		t.Fatalf("paid %+v", v)
	}
}

// The lists of policies, buyer limits and declarations over HTTP against their reads by ID (list_proof_integration_test.go).
// Every reader of the company sees each policy and buyer limit; a declaration is its buyer limit's owner's. policy.1 (olive's)
// runs a year and has a declaration within 10 days, policy.2 (tess's) and policy.3 (wes's) within 20 and 30; policy.4 is to
// come, policy.5 ended, policy.6 expired. One order leaves in three shipments, each under the buyer limit the customer's
// credit limit rested on then: the first is declared, the second dismissed, the third open.
func TestInsuranceListsShowWhatTheReadsByIDShow(t *testing.T) {
	w := newInsuredWorld(t)
	olive, tess, wes := finance(w.world, "olive", "east"), finance(w.world, "tess", "east"), finance(w.world, "wes", "west")
	policy := func(by context.Context, id string, within int, change func(*stlapi.RecordInsurancePolicy)) {
		t.Helper()
		cmd := w.policyCmd(id, 0)
		cmd.DeclareWithinDays = ptr(within)
		change(&cmd)
		w.must2(w.stl.RecordInsurancePolicy(by, cmd))
	}
	limit := func(by context.Context, id, policy, customer string, change func(*stlapi.RecordBuyerLimit)) {
		t.Helper()
		cmd := w.buyerLimitCmd(id, 0, "1000.00")
		cmd.PolicyID, cmd.PartyID = policy, customer
		change(&cmd)
		w.must2(w.stl.RecordBuyerLimit(by, cmd))
	}
	sixty := stamp(time.Now().AddDate(0, 0, 60))
	policy(olive, "policy.1", 10, func(*stlapi.RecordInsurancePolicy) {})
	policy(tess, "policy.2", 20, func(c *stlapi.RecordInsurancePolicy) { c.ValidUntil = sixty })
	policy(wes, "policy.3", 30, func(c *stlapi.RecordInsurancePolicy) { c.Insurer = stlapi.Insurer{PartyID: "customer.2"} })
	policy(olive, "policy.4", 10, func(c *stlapi.RecordInsurancePolicy) { c.ValidFrom = stamp(time.Now().AddDate(0, 0, 30)) })
	policy(tess, "policy.5", 10, func(*stlapi.RecordInsurancePolicy) {})
	w.must2(w.stl.EndInsurancePolicy(olive, stlapi.EndInsurancePolicy{IdempotencyKey: w.key(), PolicyID: "policy.5", ExpectedVersion: 1,
		EndedFrom: stamp(time.Now()), Reason: "保险人终止保单（合成）", EvidenceIDs: []string{w.notice}}))
	expiry := time.Now().Add(time.Second)
	policy(wes, "policy.6", 10, func(c *stlapi.RecordInsurancePolicy) { c.ValidUntil = stamp(expiry) })

	limit(olive, "buyer.1", "policy.1", "customer.1", func(c *stlapi.RecordBuyerLimit) { c.Conditions = "合成：逾期即停止出运" })
	limit(tess, "buyer.2", "policy.2", "customer.1", func(c *stlapi.RecordBuyerLimit) { c.ValidUntil = sixty })
	limit(wes, "buyer.3", "policy.3", "customer.1", func(*stlapi.RecordBuyerLimit) {})
	limit(olive, "buyer.4", "policy.1", "customer.2", func(*stlapi.RecordBuyerLimit) {})
	w.must2(w.stl.EndBuyerLimit(tess, w.endLimitCmd("buyer.4", 1, time.Now())))

	system := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("system", "inbox.stl.insurance_declaration"),
		Permissions: []string{stlapi.CommandOpenDeclaration, "stl.read"}, DataScope: "company"})
	w.creditLimit("limit.1", "1000.00", "buyer.1")
	o := w.onCredit("order.1", "90000", creditStage("P1", 30, "90000"))
	for i, under := range []string{"buyer.1", "buyer.2", "buyer.3"} {
		if i > 0 {
			cmd := w.creditLimitCmd("limit."+under, "1000.00", under)
			cmd.ValidUntil = sixty // no longer than buyer.2
			w.must2(w.stl.RequestCreditLimit(w.sales, cmd))
			_, err := w.publishLimit("limit."+under, 1)
			w.must(err)
		}
		id := fmt.Sprintf("s.%d", i+1)
		w.leaves(o, id, fmt.Sprint(i*30000), "30000")
		w.must2(w.stl.OpenDeclaration(system, stlapi.OpenDeclaration{IdempotencyKey: w.key(), ShipmentID: id}))
	}
	w.must2(w.stl.RecordDeclaration(olive, stlapi.RecordDeclaration{IdempotencyKey: w.key(), ShipmentID: "s.1", ExpectedVersion: 1,
		DeclaredOn: time.Now().In(time.FixedZone("Asia/Shanghai", 8*3600)).Format(time.DateOnly), DeclarationNumber: "DEC-0042", Amount: "300.00",
		EvidenceIDs: []string{w.notice}}))
	w.must2(w.stl.DismissDeclaration(olive, stlapi.DismissDeclaration{IdempotencyKey: w.key(), ShipmentID: "s.2", ExpectedVersion: 1,
		Reason: "保险人书面确认该票无需申报（合成）", EvidenceIDs: []string{w.notice}}))
	time.Sleep(time.Until(expiry))

	l := newListProof(t, w.world, "east", "olive", "tess", stlapi.PermissionRead, stlapi.PermissionAudit)
	soon := stamp(time.Now().AddDate(0, 0, 90))
	ending := func(r row) bool { return r["terms"].(row)["valid_until"].(string) < soon }
	const insurance = apiRoot + "/stl/"
	l.prove(t, provedList{route: insurance + "credit_insurance_policies", rows: "policies", id: by("policy_id"), at: "updated_at",
		command: "stl/" + stlapi.CommandListInsurancePolicies, get: under(insurance+"credit_insurance_policies", "policy_id"),
		filters: map[string]func(row) bool{
			"state=in_force":                       is("state", "in_force"),
			"state=not_yet_valid":                  is("policy_id", "policy.4"),
			"state=ended":                          is("policy_id", "policy.5"),
			"state=expired":                        is("policy_id", "policy.6"),
			"ending_before=" + soon:                ending,
			"q=sch-POLICY.2":                       is("policy_id", "policy.2"),
			"q=customer.2":                         is("insurer_party_id", "customer.2"),
			"state=in_force&ending_before=" + soon: is("policy_id", "policy.2"),
		}})
	l.prove(t, provedList{route: insurance + "insured_buyer_limits", rows: "buyer_limits", id: by("insured_limit_id"), at: "updated_at",
		command: "stl/" + stlapi.CommandListBuyerLimits, get: under(insurance+"insured_buyer_limits", "insured_limit_id"),
		filters: map[string]func(row) bool{
			"policy_id=policy.1":    is("policy_id", "policy.1"),
			"party_id=customer.2":   is("insured_limit_id", "buyer.4"),
			"state=in_force":        is("state", "in_force"),
			"state=ended":           is("insured_limit_id", "buyer.4"),
			"ending_before=" + soon: is("insured_limit_id", "buyer.2"),
			"q=bl-buyer.3":          is("insured_limit_id", "buyer.3"),
		}})
	due := time.Now().In(time.FixedZone("Asia/Shanghai", 8*3600)).AddDate(0, 0, 15).Format(time.DateOnly)
	l.prove(t, provedList{route: insurance + "insurance_declarations", rows: "declarations", id: by("shipment_id"), at: "updated_at",
		command: "stl/" + stlapi.CommandListDeclarations, get: under(insurance+"insurance_declarations", "shipment_id"),
		filters: map[string]func(row) bool{
			"state=open":                     is("shipment_id", "s.3"),
			"state=declared":                 is("shipment_id", "s.1"),
			"state=dismissed":                is("shipment_id", "s.2"),
			"due_before=" + due:              is("shipment_id", "s.1"),
			"q=dec-0042":                     is("shipment_id", "s.1"),
			"party_id=customer.1&state=open": is("shipment_id", "s.3"),
			"order_id=order.1&state=open":    is("shipment_id", "s.3"),
		}})
}
