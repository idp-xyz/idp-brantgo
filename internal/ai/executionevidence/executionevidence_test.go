package executionevidence

import (
	"errors"
	"strings"
	"testing"
	"time"

	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

func profile() ModelProfile {
	return ModelProfile{ProfileID: "p.v1", Provider: "openaicompat", Model: "m", MaxOutputTokens: 1024, Currency: "USD", MinorUnits: 2,
		InputPerMTok: "4", OutputPerMTok: "20", ReservePerCall: "0.85"}
}

func bundle() Bundle {
	return Bundle{BundleID: "q01.agent", Application: Application, TaskProfile: "q01.v1", Goals: []string{"quote_ready@1", "order_active@1"},
		Model: profile(), PromptSHA256: SHA256Hex([]byte("prompt")), Canonicalization: Canonicalization,
		Tools: []ToolRef{
			{Command: "rfq.save_draft", Context: "inq", Contract: "brant.inq/0.1.0", Version: 1, SideEffect: "draft", Approval: "none", SchemaSHA256: SHA256Hex([]byte("a"))},
			{Command: "evd.source", Context: "evd", Contract: "brant.evd/0.1.0", Version: 1, SideEffect: "draft", Approval: "none", SchemaSHA256: SHA256Hex([]byte("b"))},
		},
		DefaultBudget: BudgetSpec{MaxModelCalls: 40, MaxRetries: 3, Currency: "USD", MinorUnits: 2, MaxCost: "3.00"}}
}

// Baseline 17.3: a bundle's hash covers everything an execution depends on that may change under it
// — the prompt template, a tool's schema, the model, the default budget — and does not depend on
// the order its goals and tools are listed in.
func TestBundleHashCoversWhatTheExecutionDependsOn(t *testing.T) {
	base, err := bundle().Ref()
	if err != nil {
		t.Fatal(err)
	}
	reordered := bundle()
	reordered.Goals[0], reordered.Goals[1] = reordered.Goals[1], reordered.Goals[0]
	reordered.Tools[0], reordered.Tools[1] = reordered.Tools[1], reordered.Tools[0]
	if r, _ := reordered.Ref(); r != base {
		t.Fatalf("order changed the hash: %v vs %v", r, base)
	}
	changes := map[string]func(*Bundle){
		"prompt":  func(b *Bundle) { b.PromptSHA256 = SHA256Hex([]byte("prompt 2")) },
		"schema":  func(b *Bundle) { b.Tools[0].SchemaSHA256 = SHA256Hex([]byte("c")) },
		"version": func(b *Bundle) { b.Tools[1].Version = 2 },
		"model":   func(b *Bundle) { b.Model.Model = "m2" },
		"price":   func(b *Bundle) { b.Model.OutputPerMTok = "21" },
		"budget":  func(b *Bundle) { b.DefaultBudget.MaxRetries = 2 },
		"goal":    func(b *Bundle) { b.Goals = []string{"quote_ready@2", "order_active@1"} },
		"app":     func(b *Bundle) { b.Application = "brant.ai.execution/0.2.0" },
	}
	for name, change := range changes {
		b := bundle()
		change(&b)
		r, err := b.Ref()
		if err != nil || r == base || r.BundleID != base.BundleID {
			t.Errorf("%s: %v %v", name, r, err)
		}
	}
	invalid := map[string]func(*Bundle){
		"id":       func(b *Bundle) { b.BundleID = "" },
		"goal":     func(b *Bundle) { b.Goals = []string{"quote_ready"} },
		"no goals": func(b *Bundle) { b.Goals = nil },
		"prompt":   func(b *Bundle) { b.PromptSHA256 = "x" },
		"tools":    func(b *Bundle) { b.Tools = nil },
		"tool":     func(b *Bundle) { b.Tools[0].SchemaSHA256 = "" },
		"provider": func(b *Bundle) { b.Model.Provider = "Open AI" },
		"price":    func(b *Bundle) { b.Model.InputPerMTok = "-1" },
		"float":    func(b *Bundle) { b.Model.InputPerMTok = "1e3" },
		"budget":   func(b *Bundle) { b.DefaultBudget.MaxModelCalls = 0 },
		"cost":     func(b *Bundle) { b.DefaultBudget.MaxCost = "3.001" },
	}
	for name, change := range invalid {
		b := bundle()
		change(&b)
		if _, err := b.Ref(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Baseline 17.4 and the money rule: a call's cost is exact until one HALF_UP rounding to the
// budget's minor units; a free profile costs zero in any currency, a priced one only in its own.
func TestCostIsExactUntilOneRounding(t *testing.T) {
	usd := kernel.MustCurrency("USD", 2)
	p := profile()
	cases := []struct {
		in, out int64
		want    string
	}{
		{0, 0, "0"},
		{85_000, 25_000, "84"}, // 0.34 + 0.50
		{1_249, 0, "0"},        // 0.004996 → 0.00
		{1_250, 0, "1"},        // 0.005 → 0.01 (HALF_UP)
		{0, 250, "1"},          // 0.005 → 0.01
		{1_000_000, 1_000_000, "2400"},
	}
	for _, c := range cases {
		m, err := p.Cost(usd, c.in, c.out)
		if err != nil || m.MinorString() != c.want || m.Currency() != usd {
			t.Errorf("%d/%d: %v %v, want %s", c.in, c.out, m, err, c.want)
		}
	}
	if r, err := p.Reservation(usd); err != nil || r.MinorString() != "85" {
		t.Fatalf("reservation %v %v", r, err)
	}
	cny := kernel.MustCurrency("CNY", 2)
	if _, err := p.Cost(cny, 1, 1); !errors.Is(err, ErrCurrency) {
		t.Fatalf("another currency: %v", err)
	}
	if _, err := p.Cost(usd, -1, 0); err == nil {
		t.Fatal("negative tokens")
	}
	free := p
	free.InputPerMTok, free.OutputPerMTok, free.ReservePerCall = "0", "0", "0.00"
	if m, err := free.Cost(cny, 1_000_000, 1_000_000); err != nil || !m.IsZero() || m.Currency() != cny || !free.Free() {
		t.Fatalf("free %v %v", m, err)
	}
}

// A task's own budget wins over the runner's default (task.create budget, baseline 17.4); without a
// cost cap the default's currency records the cost.
func TestLimitsOfATask(t *testing.T) {
	def, err := bundle().DefaultBudget.Limits("runner")
	if err != nil || def.MaxModelCalls != 40 || def.MaxCost == nil || def.MaxCost.MinorString() != "300" || def.Source != "runner" {
		t.Fatalf("default %+v %v", def, err)
	}
	if l, err := LimitsOf(nil, def); err != nil || l.Source != "runner" {
		t.Fatalf("%+v %v", l, err)
	}
	l, err := LimitsOf(&tskapi.Budget{MaxModelCalls: 5, MaxRetries: 1, MaxCost: &tskapi.CostCap{Currency: "CNY", MinorUnits: 2, Amount: "20.50"}}, def)
	if err != nil || l.MaxModelCalls != 5 || l.MaxRetries != 1 || l.MaxCost.String() != "20.50 CNY" || l.Currency.Code() != "CNY" || l.Source != "task" {
		t.Fatalf("%+v %v", l, err)
	}
	l, err = LimitsOf(&tskapi.Budget{MaxModelCalls: 5}, def)
	if err != nil || l.MaxCost != nil || l.Currency.Code() != "USD" {
		t.Fatalf("%+v %v", l, err)
	}
	if _, err = LimitsOf(&tskapi.Budget{MaxModelCalls: 0}, def); err == nil {
		t.Fatal("a budget without model calls")
	}
}

// AI-INV-003: a budget raised in TSK counts from the next reservation on, once: the limits are
// totals, so raising to them again, or by a turn that still holds the earlier ones, changes nothing.
func TestLimitsFollowARaise(t *testing.T) {
	recorded, err := bundle().DefaultBudget.Limits("runner")
	if err != nil {
		t.Fatal(err)
	}
	of := func(calls, retries int, currency, amount string) Limits {
		t.Helper()
		b := &tskapi.Budget{MaxModelCalls: calls, MaxRetries: retries}
		if amount != "" {
			b.MaxCost = &tskapi.CostCap{Currency: currency, MinorUnits: 2, Amount: amount}
		}
		l, err := LimitsOf(b, recorded)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	raised, changed := recorded.Raised(of(60, 3, "USD", "9.00"))
	if !changed || raised.MaxModelCalls != 60 || raised.MaxRetries != 3 || raised.MaxCost.String() != "9.00 USD" || raised.Source != "task" {
		t.Fatalf("%+v", raised)
	}
	for name, by := range map[string]Limits{"the same totals": of(60, 3, "USD", "9.00"), "the earlier ones": of(40, 3, "USD", "3.00"),
		"no cap": of(60, 3, "", ""), "a cap in another currency": of(60, 3, "CNY", "90.00")} {
		if again, changed := raised.Raised(by); changed || again != raised {
			t.Errorf("%s: %+v", name, again)
		}
	}
	// Stated and read back, a budget is the same limits; the runner's default stays the runner's.
	back, err := LimitsOf(recorded.Budget(), recorded)
	if err != nil {
		t.Fatal(err)
	}
	if same, changed := recorded.Raised(back); changed || same.Source != "runner" {
		t.Fatalf("%+v", same)
	}
}

func TestReservationsAndOutcomesAreChecked(t *testing.T) {
	p := profile()
	ref := Ref{BundleID: "q01.agent", SHA256: SHA256Hex([]byte("b"))}
	ok := Reservation{TaskID: "t.1", TaskVersion: 1, Kind: KindModel, Bundle: ref, Profile: &p, PromptSHA: SHA256Hex([]byte("p"))}
	if err := ok.check(); err != nil {
		t.Fatal(err)
	}
	bad := []Reservation{
		{TaskID: "", TaskVersion: 1, Kind: KindModel, Bundle: ref, Profile: &p, PromptSHA: ok.PromptSHA},
		{TaskID: "t.1", TaskVersion: 0, Kind: KindModel, Bundle: ref, Profile: &p, PromptSHA: ok.PromptSHA},
		{TaskID: "t.1", TaskVersion: 1, Kind: KindModel, Bundle: ref, PromptSHA: ok.PromptSHA},
		{TaskID: "t.1", TaskVersion: 1, Kind: KindModel, Bundle: ref, Profile: &p},
		{TaskID: "t.1", TaskVersion: 1, Kind: KindTool, Bundle: ref},
		{TaskID: "t.1", TaskVersion: 1, Kind: KindTool, Bundle: ref, Profile: &p, ToolCommand: "x.y"},
		{TaskID: "t.1", TaskVersion: 1, Kind: "other", Bundle: ref, ToolCommand: "x.y"},
		{TaskID: "t.1", TaskVersion: 1, Kind: KindTool, Bundle: Ref{BundleID: "b"}, ToolCommand: "x.y"},
		// Only a model call has a deadline for its settlement, and it lies after the reservation.
		{TaskID: "t.1", TaskVersion: 1, Kind: KindTool, Bundle: ref, ToolCommand: "x.y", SettleWithin: time.Minute},
		{TaskID: "t.1", TaskVersion: 1, Kind: KindModel, Bundle: ref, Profile: &p, PromptSHA: ok.PromptSHA, SettleWithin: -time.Second},
		{TaskID: "t.1", TaskVersion: 1, Kind: KindModel, Bundle: ref, Profile: &p, PromptSHA: ok.PromptSHA, SettleWithin: MaxSettleWithin + time.Second},
	}
	for i, r := range bad {
		if err := r.check(); !errors.Is(err, ErrInvalid) {
			t.Errorf("reservation %d: %v", i, err)
		}
	}
	zero, _ := kernel.NewMoney(kernel.MustCurrency("USD", 2), 0)
	neg, _ := kernel.NewMoney(kernel.MustCurrency("USD", 2), -1)
	outcomes := map[string]Outcome{
		"known without cost":   {State: StateSucceeded},
		"unknown with cost":    {State: StateUnknown, Cost: &zero},
		"failed without code":  {State: StateFailed, Cost: &zero},
		"reserved":             {State: StateReserved, Cost: &zero},
		"negative":             {State: StateSucceeded, Cost: &neg},
		"unavailable, no code": {State: StateUnavailable, Cost: &zero},
		// An unknown outcome names why it is unknown, and only an unknown outcome does; the cause of
		// the rows that were recorded before the ledger kept it is never written by a settlement.
		"unknown without a cause":      {State: StateUnknown},
		"unknown, cause not recorded":  {State: StateUnknown, UnknownCause: CauseNotRecorded},
		"unknown, a cause of its own":  {State: StateUnknown, UnknownCause: "lost"},
		"unknown, interrupted":         {State: StateUnknown, UnknownCause: CauseInterrupted}, // SettleInterrupted's, not a settlement's
		"a known outcome with a cause": {State: StateUnavailable, Code: "TOOL_UNAVAILABLE", Cost: &zero, UnknownCause: CauseTimeout},
		// S4 G3: where and why a call was refused is a refused call's only; the path is a plain
		// pointer, the reason at most 200 characters.
		"a refusal's path on a success":  {State: StateSucceeded, Cost: &zero, RefusalPath: "/args/id"},
		"a refusal's reason on a wait":   {State: StateWaiting, Code: CodeWaitingApproval, Cost: &zero, RefusalReason: "x"},
		"a path with a made-up name":     {State: StateFailed, Code: "SCHEMA_INVALID", Cost: &zero, RefusalPath: `/args/Unit Price "x"`},
		"a path that is not a pointer":   {State: StateFailed, Code: "SCHEMA_INVALID", Cost: &zero, RefusalPath: "args/id"},
		"a reason beyond 200 characters": {State: StateFailed, Code: "SCHEMA_INVALID", Cost: &zero, RefusalReason: strings.Repeat("r", 201)},
	}
	for name, o := range outcomes {
		if err := o.check(); err == nil || !strings.Contains(err.Error(), "outcome") {
			t.Errorf("%s: %v", name, err)
		}
	}
	refused := Outcome{State: StateFailed, Code: "REFERENCE_INVALID", Cost: &zero, RefusalPath: "/args/data/lines/0/sku_ref/sku_id",
		RefusalReason: strings.Repeat("理", 200)}
	if err := refused.check(); err != nil || !RefusalPathOK("/") || !RefusalPathOK("/args/a~1b/0") || RefusalPathOK("") {
		t.Fatalf("a refused call's outcome: %v", err)
	}
	if CallID("t.1", 1) == CallID("t.1", 2) || CallID("t.1", 1) == CallID("t.2", 1) || !kernel.ValidIdentifier(CallID("t.1", 1)) {
		t.Fatal("call IDs")
	}
	for _, cause := range []string{CauseTimeout, CauseStop, CauseIncompleteAnswer} {
		if err := (Outcome{State: StateUnknown, Code: "TOOL_UNAVAILABLE", UnknownCause: cause}).check(); err != nil {
			t.Errorf("unknown for %s: %v", cause, err)
		}
	}
}

// Owner decision 2026-12-10 (RuleUnknownCharge): a call of unknown outcome is charged its
// reservation by assumption, and the three parts of a task's cost are never mixed. Only a call in
// state unknown has an assumed charge: one still reserved is open, one of a known outcome has its
// cost.
func TestAnUnknownCallIsChargedItsReservationByAssumption(t *testing.T) {
	usd := kernel.MustCurrency("USD", 2)
	money := func(minor int64) kernel.Money {
		m, err := kernel.NewMoney(usd, minor)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	three, one := money(3), money(1)
	for state, want := range map[string]bool{StateUnknown: true, StateReserved: false, StateSucceeded: false, StateFailed: false,
		StateUnavailable: false, StateWaiting: false} {
		c := Call{State: state, Reserved: three}
		switch state {
		case StateUnknown:
			c.UnknownCause, c.ChargeBasis, c.ChargeRule = CauseTimeout, ChargeAssumedReservation, RuleUnknownCharge
		case StateReserved:
		default:
			c.Cost = &one
		}
		charge, ok := c.AssumedCharge()
		if ok != want || (ok && charge.MinorString() != "3") {
			t.Errorf("%s: assumed charge %v, %t", state, charge, ok)
		}
	}
	s := Spend{Settled: money(5), Assumed: money(3), Open: money(2)}
	if s.Total().MinorString() != "10" {
		t.Fatalf("total %s", s.Total())
	}
	if !kernel.ValidIdentifier(RuleUnknownCharge) {
		t.Fatal("the rule's identifier")
	}
}

// ADR-BR-EXT-006 (WBS S7-04): a bundle's plugins are part of its hash, in ID order whatever order
// they are listed in; and a bundle that names no plugin has the canonical JSON it had before the
// member existed, so the hash of a bundle recorded before does not move.
func TestBundleHashCoversItsPluginsAndOnlyWhenItNamesOne(t *testing.T) {
	base, err := bundle().Ref()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := bundle().Canonical()
	if err != nil || strings.Contains(string(raw), "plugins") {
		t.Fatalf("a bundle without a plugin writes no plugins member: %s, %v", raw, err)
	}
	empty := bundle()
	empty.Plugins = []PluginRef{}
	if r, _ := empty.Ref(); r != base {
		t.Fatalf("an empty plugin list changed the hash: %v vs %v", r, base)
	}
	apparel := PluginRef{ID: "industry.apparel", Version: "0.1.0", ContractVersion: "trade-extension.v1", ManifestSHA256: SHA256Hex([]byte("m1"))}
	other := PluginRef{ID: "industry.other", Version: "0.3.0", ContractVersion: "trade-extension.v1", ManifestSHA256: SHA256Hex([]byte("m2"))}
	with := bundle()
	with.Plugins = []PluginRef{other, apparel}
	one, err := with.Ref()
	if err != nil || one == base {
		t.Fatalf("plugins are not in the hash: %v, %v", one, err)
	}
	raw, _ = with.Canonical()
	if !strings.HasSuffix(string(raw), `"plugins":[{"id":"industry.apparel","version":"0.1.0","contract_version":"trade-extension.v1","manifest_sha256":"`+
		apparel.ManifestSHA256+`"},{"id":"industry.other","version":"0.3.0","contract_version":"trade-extension.v1","manifest_sha256":"`+other.ManifestSHA256+`"}]}`) {
		t.Fatalf("canonical plugins: %s", raw)
	}
	with.Plugins = []PluginRef{apparel, other}
	if r, _ := with.Ref(); r != one {
		t.Fatalf("the order of the plugins changed the hash: %v vs %v", r, one)
	}
	if p, ok := with.Plugin("industry.apparel"); !ok || p != apparel {
		t.Fatalf("Plugin = %+v, %v", p, ok)
	}
	// APP-T09: every member of the fingerprint moves the hash, the version first of all.
	for name, change := range map[string]func(*PluginRef){
		"version":  func(p *PluginRef) { p.Version = "0.2.0" },
		"contract": func(p *PluginRef) { p.ContractVersion = "trade-extension.v2" },
		"manifest": func(p *PluginRef) { p.ManifestSHA256 = SHA256Hex([]byte("m3")) },
	} {
		b := bundle()
		p := apparel
		change(&p)
		b.Plugins = []PluginRef{p, other}
		if r, err := b.Ref(); err != nil || r == one {
			t.Errorf("%s: %v, %v", name, r, err)
		}
	}
	for name, plugins := range map[string][]PluginRef{
		"twice":    {apparel, apparel},
		"id":       {{ID: "", Version: "0.1.0", ContractVersion: "c", ManifestSHA256: apparel.ManifestSHA256}},
		"version":  {{ID: "p", Version: "0 1", ContractVersion: "c", ManifestSHA256: apparel.ManifestSHA256}},
		"contract": {{ID: "p", Version: "0.1.0", ContractVersion: "", ManifestSHA256: apparel.ManifestSHA256}},
		"hash":     {{ID: "p", Version: "0.1.0", ContractVersion: "c", ManifestSHA256: "abc"}},
	} {
		b := bundle()
		b.Plugins = plugins
		if _, err := b.Ref(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for doc, want := range map[string]string{string(raw): string(raw[strings.Index(string(raw), `"plugins":`)+len(`"plugins":`) : len(raw)-1])} {
		if got, err := pluginsJSON([]byte(doc)); err != nil || got != want {
			t.Fatalf("pluginsJSON = %s, %v", got, err)
		}
	}
	plain, _ := bundle().Canonical()
	if got, err := pluginsJSON(plain); err != nil || got != "[]" {
		t.Fatalf("pluginsJSON of a bundle without a plugin = %s, %v", got, err)
	}
}
