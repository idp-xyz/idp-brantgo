package plugin

import (
	"fmt"
	"slices"
	"sync"
)

// Registration is one plugin compiled into the process.
type Registration struct {
	Manifest   PluginManifest
	Cost       CostProvider
	Quote      QuoteValidator
	Packing    PackingValidator
	Inspection InspectionValidator
	// The AI industry contracts (WBS S7-04; ai.go). Each is optional; one that is set must be a
	// capability the manifest declares, belong to this plugin and validate.
	Semantics   SemanticsProvider
	Context     ContextProvider
	TaskProfile TaskProfiler
	Actions     ActionProvider
	Outcome     OutcomeChecker
	// Bridges are the optional bridges of the manifest this process loaded (apparel.crm.bridge
	// only while CRM is composed). A bridge that is not loaded is absent, never forced on.
	Bridges []string
}

// Registry is the process-local plugin table. It rejects a duplicate plugin, a duplicate check
// identifier, and a second CostProvider for one document profile.
type Registry struct {
	mu      sync.Mutex
	plugins map[string]Registration
	checks  map[string]string
	costBy  map[DocumentProfile]string
	// boundBy is the plugin bound to each validating extension point of a profile, keyed by the
	// point's name and the profile: one quote, one packing and one inspection validator each.
	boundBy map[string]string
	// required are the outcome checks each profile's plugin registered as required, in the order
	// its task profile lists them. Registration decides what is required; an answer never does.
	required map[DocumentProfile][]string
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{plugins: map[string]Registration{}, checks: map[string]string{}, costBy: map[DocumentProfile]string{},
		boundBy: map[string]string{}, required: map[DocumentProfile][]string{}}
}

// Register adds reg. The manifest must validate.
func (r *Registry) Register(reg Registration) error {
	if err := reg.Manifest.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	id := reg.Manifest.ID
	if _, ok := r.plugins[id]; ok {
		return fmt.Errorf("plugin: %s is already registered", id)
	}
	for _, check := range reg.Manifest.Checks {
		if owner, ok := r.checks[check]; ok {
			return fmt.Errorf("plugin: check %s is already registered by %s", check, owner)
		}
	}
	if reg.Cost != nil {
		profile := reg.Cost.DocumentProfile()
		if reg.Cost.PluginID() != id {
			return fmt.Errorf("plugin: cost provider %s is not %s", reg.Cost.PluginID(), id)
		}
		if _, ok := r.costBy[profile]; ok {
			return CostConflict()
		}
	}
	// One validator of each kind per document profile, as for cost providers: with two, which one
	// judged a document would depend on registration order, so the second is refused.
	points := reg.validators()
	for _, key := range points {
		if owner, ok := r.boundBy[key]; ok {
			return fmt.Errorf("plugin: %s is already bound by %s", key, owner)
		}
	}
	profile, checks, err := reg.aiContracts()
	if err != nil {
		return err
	}
	for _, check := range checks {
		if owner, ok := r.checks["outcome:"+check]; ok {
			return fmt.Errorf("plugin: outcome check %s is already registered by %s", check, owner)
		}
	}
	for _, key := range points {
		r.boundBy[key] = id
	}
	for _, check := range checks {
		r.checks["outcome:"+check] = id
	}
	if len(checks) > 0 {
		r.required[profile] = checks
	}
	for _, check := range reg.Manifest.Checks {
		r.checks[check] = id
	}
	if reg.Cost != nil {
		r.costBy[reg.Cost.DocumentProfile()] = id
	}
	r.plugins[id] = reg
	return nil
}

// Get returns the registration of id.
func (r *Registry) Get(id string) (Registration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	reg, ok := r.plugins[id]
	return reg, ok
}

// All returns the registrations in an unspecified order.
func (r *Registry) All() []Registration {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Registration, 0, len(r.plugins))
	for _, reg := range r.plugins {
		out = append(out, reg)
	}
	return out
}

// validators names the validating extension points reg binds, as "<point> of <profile>".
func (reg Registration) validators() []string {
	var out []string
	if reg.Quote != nil {
		out = append(out, "quote.validate.v1 of "+string(reg.Quote.DocumentProfile()))
	}
	if reg.Packing != nil {
		out = append(out, "packing.validate.v1 of "+string(reg.Packing.DocumentProfile()))
	}
	if reg.Inspection != nil {
		out = append(out, "inspection.validate.v1 of "+string(reg.Inspection.DocumentProfile()))
	}
	for capability, p := range reg.aiProviders() {
		out = append(out, capability+" of "+string(p.DocumentProfile()))
	}
	slices.Sort(out)
	return out
}

// aiProvider is what the five AI contract ports share.
type aiProvider interface {
	PluginID() string
	DocumentProfile() DocumentProfile
}

// aiProviders returns the AI contracts reg implements by capability.
func (reg Registration) aiProviders() map[string]aiProvider {
	out := map[string]aiProvider{}
	if reg.Semantics != nil {
		out[CapabilitySemantics] = reg.Semantics
	}
	if reg.Context != nil {
		out[CapabilityContext] = reg.Context
	}
	if reg.TaskProfile != nil {
		out[CapabilityTaskProfile] = reg.TaskProfile
	}
	if reg.Actions != nil {
		out[CapabilityAction] = reg.Actions
	}
	if reg.Outcome != nil {
		out[CapabilityOutcome] = reg.Outcome
	}
	return out
}

// aiContracts checks the AI contracts of reg and returns the profile and the outcome checks its
// task profile registers as required. Every provider belongs to the plugin and to the manifest's
// document profile; the semantics name only whitelisted conversion functions; the task profile is
// the one the manifest names; an action is a draft; and a plugin that registers required checks
// implements outcome.check.v1, or nobody could answer them. action.provider.v1 is not a capability
// the appendix B manifest lists by default (baseline 5.1): a plugin that implements it declares it.
func (reg Registration) aiContracts() (DocumentProfile, []string, error) {
	m := reg.Manifest
	for capability, p := range reg.aiProviders() {
		switch {
		case p.PluginID() != m.ID:
			return "", nil, fmt.Errorf("plugin: %s of %s is not %s", capability, p.PluginID(), m.ID)
		case p.DocumentProfile() != m.Profile():
			return "", nil, fmt.Errorf("plugin: %s of %s is bound to %s, the manifest to %s", capability, m.ID, p.DocumentProfile(), m.Profile())
		case capability != CapabilityAction && !slices.Contains(m.Capabilities, capability):
			return "", nil, fmt.Errorf("plugin: %s implements %s, which its manifest does not declare", m.ID, capability)
		}
	}
	if reg.Semantics != nil {
		if err := reg.Semantics.Semantics().Validate(); err != nil {
			return "", nil, err
		}
	}
	if reg.Actions != nil {
		if err := validActions(reg.Actions.Actions()); err != nil {
			return "", nil, err
		}
	}
	if reg.TaskProfile == nil {
		return m.Profile(), nil, nil
	}
	p := reg.TaskProfile.TaskProfile()
	if err := p.Validate(); err != nil {
		return "", nil, err
	}
	if p.Ref() != m.TaskProfileRef {
		return "", nil, fmt.Errorf("plugin: %s registers task profile %s, its manifest names %s", m.ID, p.Ref(), m.TaskProfileRef)
	}
	if reg.Outcome == nil {
		return "", nil, fmt.Errorf("plugin: %s requires checks and implements no %s", m.ID, CapabilityOutcome)
	}
	return m.Profile(), slices.Clone(p.RequiredChecks), nil
}

// RequiredChecks returns the outcome checks the plugin of profile registered as required, in the
// order registered; nil when no plugin registered any. It is the platform's record: an answer of
// outcome.check.v1 that calls a check not required does not change it.
func (r *Registry) RequiredChecks(profile DocumentProfile) []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.required[profile])
}

// IndustryFor returns the registration whose task profile is bound to profile, or false: the
// plugin an AI task of the profile runs with.
func (r *Registry) IndustryFor(profile DocumentProfile) (Registration, bool) {
	if r == nil {
		return Registration{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, reg := range r.plugins {
		if reg.TaskProfile != nil && reg.TaskProfile.DocumentProfile() == profile {
			return reg, true
		}
	}
	return Registration{}, false
}

// OutcomeCheckerFor returns the registration whose outcome checker is bound to profile, or false:
// the caller then answers the profile's required checks unknown, never satisfied.
func (r *Registry) OutcomeCheckerFor(profile DocumentProfile) (Registration, bool) {
	if r == nil {
		return Registration{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, reg := range r.plugins {
		if reg.Outcome != nil && reg.Outcome.DocumentProfile() == profile {
			return reg, true
		}
	}
	return Registration{}, false
}
