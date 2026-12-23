// Package pty assembles the PTY bounded context (trading parties with their addresses and service
// roles, contacts, company trading profiles and party screening).
// Code outside PTY uses it through package api; everything under internal/ is private to PTY.
package pty

import (
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/contexts/pty/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pty/internal/application"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	refapi "go.idp.xyz/idp-brant/internal/reference/api"
)

// Module is PTY wired to PostgreSQL through its own IDP-Bento-Go transaction owner.
type Module struct {
	application.Service
}

var (
	_ api.Commands          = (*Module)(nil)
	_ api.Queries           = (*Module)(nil)
	_ api.ScreeningCommands = (*Module)(nil)
	_ api.ScreeningQueries  = (*Module)(nil)
	_ api.ProfileCommands   = (*Module)(nil)
	_ api.ProfileQueries    = (*Module)(nil)
	_ api.Auditor           = (*Module)(nil)
	_ api.Reconciler        = (*Module)(nil)
)

// New wires PTY to db, a transaction owner that belongs to PTY alone, to EVD's queries for the
// evidence of confirmations and verifications, to POL's queries for the screening_regulation and the
// settlement terms of trading profiles (R60) and to the screening lists of reference data.
func New(db *bentopg.DB, sources evdapi.Queries, configs polapi.Queries, lists refapi.Queries) (*Module, error) {
	if sources == nil || configs == nil || lists == nil {
		return nil, errors.New("pty: module needs EVD's and POL's queries and the screening lists")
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
	return &Module{application.Service{Clock: clock, Sources: sources, Configs: configs, Lists: lists, Ledger: &action.Ledger{
		DB: db, Schema: postgres.Schema, Source: api.Source, Authorizer: authorization.Authorizer{Policy: policy},
		Outbox: outbox, Clock: clock, ReplayRead: application.CommandGetParty, Visible: application.Visible,
	}}}, nil
}
