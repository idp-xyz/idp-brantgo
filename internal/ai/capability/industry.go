package capability

import (
	"context"
	"fmt"
	"slices"

	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
)

// The capabilities of an industry task profile (WBS S7-04; apparel design 7.2; task.profile.v1 and
// action.provider.v1). They are the platform's: a plugin declares a profile and its actions, and
// this file decides what an agent of the profile is offered.
//
// Apparel (task.profile.apparel.q01@0.1.0) is the Q01 catalogue with three differences, and the Q01
// catalogue itself is not touched by them (its tool list and its bundle hash stay what they were):
//
//	rfq.save_draft           v3  same arguments; the platform marks the draft apparel (the document
//	                             profile is never a tool argument: the api type hides it from JSON)
//	quote.save_draft         v2  same arguments; the platform marks the draft apparel
//	cost_scenario.save_draft v2  also offers Data.CostBOMRef and Data.SourcingMode, which the Q01
//	                             schema leaves out (ai:"-")
//
// A writing capability is in the profile's registry only when the profile's allowed actions list
// it; reads are the platform's and stay. An allowed action that is a human-only command, or that
// the platform has no capability for, refuses the whole profile at start.
//
// An action the plugin declares (action.provider.v1) that the platform cannot execute as a task
// action is not offered, and Unbound lists it. Three are unbound today:
//
//   - item.save_draft and sample.save_draft are CAT's, and CAT is no target of a task's action
//     ledger: TSK reconciles EVD, INQ, SUP, CST and TRD (Context Map R18, R66 to R69), and an action
//     that cannot be reconciled is not a task action.
//   - cost_bom.save_draft is CST's, which is a target, but its api type has a member named Scope
//     (CostBOMSurcharge.Scope: per_color, per_style, per_order). The registry refuses any input type
//     with a member of a platform-owned name (AI-INV-004, checkInput), and that rule is not relaxed
//     for one command here.

// ApparelVersions are the versions of the capabilities the apparel profile changes.
const (
	ApparelSaveRfqVersion      = 3
	ApparelSaveQuoteVersion    = 2
	ApparelSaveScenarioVersion = 2
)

// Industry is the capability registry of an industry task profile and the plugin actions the
// platform does not bind.
type Industry struct {
	Registry *Registry
	// Unbound are the commands the plugin's action.provider.v1 declares that no capability executes.
	Unbound []string
}

// Apparel returns the capabilities of the apparel task profile over targets t, for registration reg
// of the apparel plugin (its task profile and its declared actions).
func Apparel(t Q01Targets, reg plugin.Registration) (Industry, error) {
	if reg.TaskProfile == nil || reg.TaskProfile.DocumentProfile() != plugin.ProfileApparel {
		return Industry{}, fmt.Errorf("%w: %s registers no apparel task profile", ErrInvalid, reg.Manifest.ID)
	}
	profile := reg.TaskProfile.TaskProfile()
	base, err := Q01(t)
	if err != nil {
		return Industry{}, err
	}
	apparel := string(plugin.ProfileApparel)
	var caps []Capability
	bound := map[string]bool{}
	add := func(c Capability, err error) error {
		if err != nil {
			return err
		}
		caps = append(caps, c)
		bound[c.Command] = true
		return nil
	}
	for _, c := range base {
		switch {
		case c.SideEffect == Read:
			err = add(c, nil)
		case !slices.Contains(profile.AllowedActions, c.Command):
			// A writing command the profile does not allow is not the profile's.
		case c.Command == inqapi.CommandSaveRfq:
			v, verr := Versioned(c, nil, ApparelSaveRfqVersion)
			err = add(Also(v, verr, func(_ context.Context, cmd inqapi.SaveRfq) (inqapi.SaveRfq, error) {
				cmd.DocumentProfile = apparel
				return cmd, nil
			}))
		case c.Command == trdapi.CommandSaveDraft:
			v, verr := Versioned(c, nil, ApparelSaveQuoteVersion)
			err = add(Also(v, verr, func(_ context.Context, cmd trdapi.SaveDraft) (trdapi.SaveDraft, error) {
				cmd.Data.DocumentProfile = apparel
				return cmd, nil
			}))
		case c.Command == cstapi.CommandSaveScenario:
			err = add(Offering(c, nil, ApparelSaveScenarioVersion, "ScenarioData.CostBOMRef", "ScenarioData.SourcingMode"))
		default:
			err = add(c, nil)
		}
		if err != nil {
			return Industry{}, err
		}
	}
	for _, action := range profile.AllowedActions {
		switch {
		case IsHumanOnly(action):
			return Industry{}, fmt.Errorf("%w: task profile %s allows %s, a human-only command (X-INV-002)", ErrInvalid, profile.Ref(), action)
		case !bound[action]:
			return Industry{}, fmt.Errorf("%w: task profile %s allows %s, which the platform has no capability for", ErrInvalid, profile.Ref(), action)
		}
	}
	out := Industry{}
	if reg.Actions != nil {
		for _, a := range reg.Actions.Actions() {
			if IsHumanOnly(a.Command) {
				return Industry{}, fmt.Errorf("%w: %s declares %s, a human-only command (X-INV-002)", ErrInvalid, reg.Manifest.ID, a.Command)
			}
			if !bound[a.Command] {
				out.Unbound = append(out.Unbound, a.Command)
			}
		}
	}
	if out.Registry, err = NewRegistry(caps...); err != nil {
		return Industry{}, err
	}
	return out, nil
}

// Union returns a registry of every capability of the registries, the first one's where several
// have a command: what a delegation may name and an approval grant may bind, whatever the task
// profile (the side-effect class, the approval need and the object of a command are the same in
// every profile; only its schema and its preparation differ).
func Union(registries ...*Registry) (*Registry, error) {
	var caps []Capability
	seen := map[string]bool{}
	for _, r := range registries {
		for _, c := range r.Capabilities() {
			if seen[c.Command] {
				continue
			}
			seen[c.Command] = true
			caps = append(caps, c)
		}
	}
	return NewRegistry(caps...)
}
