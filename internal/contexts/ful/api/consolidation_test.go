package api

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func planConsolidation() PlanConsolidation {
	return PlanConsolidation{IdempotencyKey: "k1", ConsolidationID: "ccn.1", ContainerType: Container40HQ,
		ContainerSpecRef: ConfigRef{Kind: KindContainerSpec, ID: "container.40hq", Revision: 1}, ShipmentIDs: []string{"shipment.1", "shipment.2"}}
}

func TestPlanConsolidationContract(t *testing.T) {
	many := func(n int) []string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = "shipment." + strings.Repeat("x", i+1)
		}
		return ids
	}
	for _, x := range []struct {
		change func(*PlanConsolidation)
		want   string
	}{
		{func(*PlanConsolidation) {}, "OK"},
		{func(c *PlanConsolidation) { c.ExpectedVersion, c.Note = 3, "waits for the last order" }, "OK"},
		{func(c *PlanConsolidation) { c.ShipmentIDs = many(MaxConsolidated) }, "OK"},
		{func(c *PlanConsolidation) { c.IdempotencyKey = "" }, "SCHEMA_INVALID /idempotency_key"},
		{func(c *PlanConsolidation) { c.ConsolidationID = "a b" }, "SCHEMA_INVALID /args/consolidation_id"},
		{func(c *PlanConsolidation) { c.ExpectedVersion = -1 }, "SCHEMA_INVALID /args/expected_version"},
		{func(c *PlanConsolidation) { c.ContainerType = ContainerLCL }, "SCHEMA_INVALID /args/container_type"},
		{func(c *PlanConsolidation) { c.ContainerSpecRef.Kind = "credit_policy" }, "SCHEMA_INVALID /args/container_spec_ref/kind"},
		{func(c *PlanConsolidation) { c.ContainerSpecRef.Revision = 0 }, "SCHEMA_INVALID /args/container_spec_ref/revision"},
		{func(c *PlanConsolidation) { c.ShipmentIDs = c.ShipmentIDs[:1] }, "SCHEMA_INVALID /args/shipment_ids"},
		{func(c *PlanConsolidation) { c.ShipmentIDs = many(MaxConsolidated + 1) }, "SCHEMA_INVALID /args/shipment_ids"},
		{func(c *PlanConsolidation) { c.ShipmentIDs[1] = c.ShipmentIDs[0] }, "SCHEMA_INVALID /args/shipment_ids/1"},
		{func(c *PlanConsolidation) { c.Note = "a\tb" }, "SCHEMA_INVALID /args/note"},
	} {
		c := planConsolidation()
		x.change(&c)
		if got := outcome(c.Validate()); got != x.want {
			t.Errorf("%+v: %s, want %s", c, got, x.want)
		}
	}
}

func TestRecordConsolidationLoadedContract(t *testing.T) {
	for _, x := range []struct {
		change func(*RecordConsolidationLoaded)
		want   string
	}{
		{func(*RecordConsolidationLoaded) {}, "OK"},
		{func(c *RecordConsolidationLoaded) { c.ExpectedVersion = 0 }, "SCHEMA_INVALID /args/expected_version"},
		{func(c *RecordConsolidationLoaded) { c.ContainerNo = "CSQU305438" }, "SCHEMA_INVALID /args/container_no"},
		{func(c *RecordConsolidationLoaded) { c.ContainerNo = "CSQU3054384" }, "INVALID_KNOWN_VALUE /args/container_no"},
		{func(c *RecordConsolidationLoaded) { c.ContainerNo = "CSQU3045383" }, "INVALID_KNOWN_VALUE /args/container_no"},
		{func(c *RecordConsolidationLoaded) { c.SealNo = " " }, "SCHEMA_INVALID /args/seal_no"},
		{func(c *RecordConsolidationLoaded) { c.LoadedAt = "2026-12-22" }, "SCHEMA_INVALID /args/loaded_at"},
		{func(c *RecordConsolidationLoaded) { c.EvidenceIDs = nil }, "SCHEMA_INVALID /args/evidence_ids"},
		{func(c *RecordConsolidationLoaded) { c.EvidenceIDs = []string{"src.1", "src.1"} }, "SCHEMA_INVALID /args/evidence_ids/1"},
	} {
		c := RecordConsolidationLoaded{IdempotencyKey: "k1", ConsolidationID: "ccn.1", ExpectedVersion: 1, ContainerNo: "CSQU3054383", SealNo: "SL 1",
			LoadedAt: "2026-12-22T08:00:00Z", EvidenceIDs: []string{"src.1"}}
		x.change(&c)
		if got := outcome(c.Validate()); got != x.want {
			t.Errorf("%+v: %s, want %s", c, got, x.want)
		}
	}
	rej, _ := kernel.AsRejection(RecordConsolidationLoaded{IdempotencyKey: "k1", ConsolidationID: "ccn.1", ExpectedVersion: 1,
		ContainerNo: "CSQU3054384", SealNo: "S", LoadedAt: "2026-12-22T08:00:00Z", EvidenceIDs: []string{"src.1"}}.Validate())
	if want := "The check digit of CSQU305438 is 3, not 4: a letter or digit was mistyped"; rej.Fields[0].Reason != want {
		t.Fatal(rej.Fields[0].Reason)
	}
}

// ISO 6346, Annex A: the value of every letter, and a sum whose remainder is 10 has check digit 0.
func TestContainerCheckDigit(t *testing.T) {
	values := map[byte]int{'A': 10, 'B': 12, 'C': 13, 'D': 14, 'E': 15, 'F': 16, 'G': 17, 'H': 18, 'I': 19, 'J': 20, 'K': 21, 'L': 23, 'M': 24,
		'N': 25, 'O': 26, 'P': 27, 'Q': 28, 'R': 29, 'S': 30, 'T': 31, 'U': 32, 'V': 34, 'W': 35, 'X': 36, 'Y': 37, 'Z': 38}
	ten := false
	for letter, v := range values {
		for n := 0; n < 10; n++ {
			number := string([]byte{letter, 'A', 'A', 'U', '0', '0', '0', '0', '0', byte('0' + n)})
			remainder := (v + 10*2 + 10*4 + 32*8 + n*512) % 11
			ten = ten || remainder == 10
			if got := containerCheckDigit(number + "0"); got != remainder%10 {
				t.Errorf("%s: %d, want %d", number, got, remainder%10)
			}
		}
	}
	if !ten || containerCheckDigit("CSQU3054383") != 3 {
		t.Fatal("the standard's example")
	}
}

func TestConsolidationDecisionsContract(t *testing.T) {
	cancel := CancelConsolidation{IdempotencyKey: "k1", ConsolidationID: "ccn.1", ExpectedVersion: 1, Reason: "loaded by lorry"}
	settle := SettleConsolidationReview{IdempotencyKey: "k1", ConsolidationID: "ccn.1", ExpectedVersion: 2, Disposition: ConsolidationReplanned, Reason: "x"}
	noReason, noVersion, unknown := cancel, settle, settle
	noReason.Reason, noVersion.ExpectedVersion, unknown.Disposition = "", 0, "no_action"
	for want, err := range map[string]error{
		"OK":                                    settle.Validate(),
		"SCHEMA_INVALID /args/reason":           noReason.Validate(),
		"SCHEMA_INVALID /args/expected_version": noVersion.Validate(),
		"SCHEMA_INVALID /args/disposition":      unknown.Validate(),
	} {
		if outcome(err) != want {
			t.Errorf("%s, want %s", outcome(err), want)
		}
	}
	if err := cancel.Validate(); err != nil {
		t.Fatal(err)
	}
	for want, q := range map[string]ConsolidationListQuery{
		"OK":                          {Status: ConsolidationLoaded, CustomerID: "c", OrderID: "o", ShipmentID: "s", ReviewOpen: true, Search: "CSQU", Limit: 5},
		"SCHEMA_INVALID /status":      {Status: "open"},
		"SCHEMA_INVALID /customer_id": {CustomerID: "a b"},
		"SCHEMA_INVALID /order_id":    {OrderID: "a b"},
		"SCHEMA_INVALID /shipment_id": {ShipmentID: "a b"},
		"SCHEMA_INVALID /q":           {Search: "\x00"},
		"SCHEMA_INVALID /after":       {After: "x"},
	} {
		if got := outcome(q.Validate()); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}

// The closed sets the views state for the OpenAPI document are the contract's.
func TestConsolidationViewsStateTheirClosedSets(t *testing.T) {
	causes := []string{CauseOrderAmended, CauseOrderCancelled, CauseOrderRemainderClosed, CauseShipmentCancelled, CausePackingRecordedAgain}
	for _, c := range []struct {
		view   reflect.Type
		member string
		want   []string
	}{
		{reflect.TypeFor[ConsolidationView](), "Status", ConsolidationStatuses},
		{reflect.TypeFor[ConsolidationSummary](), "Status", ConsolidationStatuses},
		{reflect.TypeFor[ShipmentConsolidation](), "Status", []string{ConsolidationPlanned, ConsolidationLoaded}},
		{reflect.TypeFor[ConsolidationReviewView](), "Status", []string{ReviewOpen, ReviewSettled, ReviewClosed}},
		{reflect.TypeFor[ConsolidationReviewView](), "Cause", causes},
		{reflect.TypeFor[ConsolidationReviewView](), "Disposition", ConsolidationDispositions},
	} {
		f, _ := c.view.FieldByName(c.member)
		if got := strings.Split(f.Tag.Get("enum"), ","); !slices.Equal(got, c.want) {
			t.Errorf("%s.%s: %v", c.view.Name(), c.member, got)
		}
	}
}
