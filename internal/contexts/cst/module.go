// Package cst assembles the CST bounded context (costing: costing contexts, measurement snapshots,
// the calculation rules, cost scenarios and their evaluations, frozen cost snapshots, source
// attestations and AdoptabilityGuard v1). Code outside CST uses it through package api; everything
// under internal/ is private to CST.
package cst

import (
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	"go.idp.xyz/idp-brant/internal/contexts/cst/api"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/application"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
)

// Module is CST wired to PostgreSQL through its own IDP-Bento-Go transaction owner.
type Module struct {
	application.Service
}

var (
	_ api.Commands         = (*Module)(nil)
	_ api.Queries          = (*Module)(nil)
	_ api.Lookups          = (*Module)(nil)
	_ api.Auditor          = (*Module)(nil)
	_ api.Reconciler       = (*Module)(nil)
	_ api.ActionReconciler = (*Module)(nil)

	_ api.ScenarioCommands  = (*Module)(nil)
	_ api.ScenarioQueries   = (*Module)(nil)
	_ api.EvaluationLookups = (*Module)(nil)

	_ api.SnapshotCommands   = (*Module)(nil)
	_ api.SnapshotQueries    = (*Module)(nil)
	_ api.SnapshotLookups    = (*Module)(nil)
	_ api.RfqSnapshotQueries = (*Module)(nil)

	// S5-16: the snapshot's components by cost category for FUL (R78).
	_ api.ComponentLookups = (*Module)(nil)

	_ api.CostBOMCommands = (*Module)(nil)

	// S7-06: the list reads of the workbench.
	_ api.ListQueries = (*Module)(nil)
)

// UsePlugins gives CST the registry of industry plugins and CAT's style cells (WBS S7-03). The
// composition root calls it once, before CST serves a command: CST asks the registry for the cost
// provider of an RFQ's document profile and never imports a plugin. Without it an industry
// costing is refused.
func (m *Module) UsePlugins(registry *plugin.Registry, styles catapi.StyleLookups) {
	if m != nil {
		m.Plugins, m.Upstream.Styles = registry, styles
	}
}

// New wires CST to db, a transaction owner that belongs to CST alone, and to the lookups of its
// upstream contexts EVD (SourceRef v1, R64: the sources cited evidence names), INQ (RfqRef v1,
// R08), CAT (SkuRef v1, R51), POL (ConfigRef v1, R10) and SUP (SupplyConditionRef v1, R09).
func New(db *bentopg.DB, sources evdapi.Queries, rfqs inqapi.RfqLookups, skus catapi.Queries, configs polapi.Queries, supply supapi.Queries) (*Module, error) {
	if sources == nil || rfqs == nil || skus == nil || configs == nil || supply == nil {
		return nil, errors.New("cst: module needs the lookups of EVD, INQ, CAT, POL and SUP")
	}
	policy, err := authorization.NewPolicy(application.Rules()...)
	if err != nil {
		return nil, err
	}
	outbox, err := bentooutbox.NewStore(db)
	if err != nil {
		return nil, err
	}
	clock := bento.SystemClock{}
	return &Module{application.Service{Clock: clock,
		Upstream: application.Upstream{Sources: sources, Rfqs: rfqs, Skus: skus, Configs: configs, Supply: supply},
		Ledger: &action.Ledger{
			DB: db, Schema: postgres.Schema, Source: api.Source, Authorizer: authorization.Authorizer{Policy: policy},
			Outbox: outbox, Clock: clock, ReplayRead: application.CommandGetContext, Visible: application.Visible,
		}}}, nil
}
