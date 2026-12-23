package application

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/agreement"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/internalorder"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/registration"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/seal"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/domain/settlement"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// work is one transaction on this company's copies: the registrations it locked, the objects it read and the messages
// it adds. save writes what changed, each row once.
type work struct {
	exec       bentopg.Executor
	scope      kernel.Scope
	by         kernel.ActorRef
	epoch      int64
	now        time.Time
	roots      map[string]*postgres.Counterpart
	said       map[string]bool // the counterparts whose registration changed
	history    []change
	agreements map[string]*agreementCopy
	orders     map[string]*orderCopy
	out, in    []postgres.Message
	events     []action.Event
}

// change is a change of the registration of company.
type change struct {
	company string
	postgres.Registration
}

// begin starts a work in the transaction of exec.
func (s Service) begin(ctx context.Context, exec bentopg.Executor) (*work, error) {
	p, err := identity.FromContext(ctx)
	return &work{exec: exec, scope: p.Scope, by: p.Actor, now: s.Clock.Now(), roots: map[string]*postgres.Counterpart{}, said: map[string]bool{},
		agreements: map[string]*agreementCopy{}, orders: map[string]*orderCopy{}}, err
}

// self is this company.
func (w *work) self() string { return string(w.scope.Company) }

// lock locks the registrations of companies, and first, when external names one, what internal orders hold of that
// external order, with the registrations of everyone it is ordered from.
func (w *work) lock(ctx context.Context, external string, companies ...string) error {
	if external != "" {
		if err := postgres.LockExternalOrder(ctx, w.exec, w.scope, external); err != nil {
			return err
		}
		sellers, err := postgres.CounterpartsOn(ctx, w.exec, w.scope, external)
		if err != nil {
			return err
		}
		companies = append(companies, sellers...)
	}
	var err error
	w.roots, err = postgres.LockCounterparts(ctx, w.exec, w.scope, companies)
	return err
}

// lockAgreement locks for a command on agreement id.
func (w *work) lockAgreement(ctx context.Context, id string) error {
	a, err := postgres.LoadAgreement(ctx, w.exec, w.scope, id)
	if err != nil || a == nil {
		return err
	}
	return w.lock(ctx, "", a.Counterpart)
}

// lockOrder locks for a command on internal order id, or a message about it, with the registrations of companies.
func (w *work) lockOrder(ctx context.Context, id string, companies ...string) error {
	o, err := postgres.LoadOrder(ctx, w.exec, w.scope, id)
	if err != nil {
		return err
	}
	external := ""
	if o != nil {
		companies = append(companies, o.Counterpart)
		if o.Side == registration.Buys {
			external = o.ExternalOrderID
		}
	}
	return w.lock(ctx, external, companies...)
}

// open refuses what this company says to root's company unless both have the other registered (ICO-INV-001).
func open(root *postgres.Counterpart, path string) error {
	switch {
	case root == nil:
		return api.Reject(api.CodeCounterpartNotOpen, path, "This company has not registered the other as its counterpart")
	case root.State != registration.Open:
		return api.Reject(api.CodeCounterpartNotOpen, path, "This company closed the registration of "+root.Company)
	case root.TheirState == "":
		return api.Reject(api.CodeCounterpartNotOpen, path, root.Company+" has not registered this company yet")
	case root.TheirState != registration.Open:
		return api.Reject(api.CodeCounterpartNotOpen, path, root.Company+" closed its registration of this company")
	}
	return nil
}

func staleVersion() error {
	return kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
}

func notFound(member string) error { return kernel.Reject(kernel.CodeNotFound, "/args/"+member, "") }

func refuse(path, reason string) error { return kernel.Reject(kernel.CodeInvalidState, path, reason) }

// messageOf is m as this company holds it, the next in the order it takes the messages of root's company and its own.
func messageOf(root *postgres.Counterpart, m seal.Message, content, sha string) postgres.Message {
	return postgres.Message{ID: m.ID, Counterpart: root.Company, Sequence: m.Sequence, Position: root.Sent + root.Received, Kind: m.Kind, ObjectID: m.ObjectID,
		Content: content, SHA256: sha, SealedByKind: m.By.Kind, SealedByID: m.By.ID, SealedAt: m.At}
}

// say seals act body of this company about object for company to and applies it to this company's copy. kept is what
// the company keeps to itself of it, nil for nothing.
func (w *work) say(ctx context.Context, to, kind, object string, body, kept any) error {
	root := w.roots[to]
	root.Sent++
	w.said[to] = true
	m, content, sha, err := seal.New(seal.Message{ID: action.NewID("icm", w.now), Tenant: string(w.scope.Tenant), From: w.self(), To: to, Sequence: root.Sent,
		Kind: kind, ObjectID: object, By: seal.Actor{Kind: string(w.by.Kind), ID: w.by.ID}, At: w.now}, body)
	if err != nil {
		return err
	}
	row := messageOf(root, m, content, sha)
	if kept != nil {
		if row.Kept, err = json.Marshal(kept); err != nil {
			return err
		}
	}
	w.out = append(w.out, row)
	w.raise(api.EventMessageSealed, row)
	return w.apply(ctx, m, to, row.Kept)
}

// raise publishes event about m.
func (w *work) raise(event string, m postgres.Message) {
	w.events = append(w.events, action.Event{Type: event, AggregateType: "CounterpartChannel", AggregateID: m.Counterpart, AggregateVersion: m.Sequence,
		Fields: map[string]any{"message_id": m.ID, "counterpart_company_id": m.Counterpart, "sequence": m.Sequence, "kind": m.Kind, "object_id": m.ObjectID,
			"content_sha256": m.SHA256}})
}

// apply applies act m, which this company said to company other or received from it, to this company's copy of its
// object, with what follows from it here.
func (w *work) apply(ctx context.Context, m seal.Message, other string, kept []byte) error {
	switch {
	case slices.Contains(registration.Kinds, m.Kind):
		if m.From == w.self() {
			return nil
		}
		return w.registered(ctx, m)
	case slices.Contains(agreement.Kinds, m.Kind):
		a, err := w.agreement(ctx, m.ObjectID)
		if err != nil {
			return err
		}
		if a == nil {
			a = &agreementCopy{row: postgres.Agreement{ID: m.ObjectID, Counterpart: other}}
			w.agreements[m.ObjectID] = a
		}
		if a.row.Counterpart != other {
			return refuse("/args/agreement_id", "The agreement is with another company")
		}
		if err = a.is.Apply(m); err != nil {
			return err
		}
		return a.renew(w.self())
	}
	o, err := w.order(ctx, m.ObjectID)
	if err != nil {
		return err
	}
	if o == nil {
		o = &orderCopy{row: postgres.Order{ID: m.ObjectID, Counterpart: other}}
		w.orders[m.ObjectID] = o
	}
	if o.row.Counterpart != other {
		return refuse("/args/internal_order_id", "The internal order is with another company")
	}
	if err = o.apply(m, kept); err != nil {
		return err
	}
	if err = w.renew(ctx, o); err != nil {
		return err
	}
	return w.follow(ctx, o, m.Kind)
}

// fold applies the messages about object id that this company holds, in its order. One that is not what was sealed
// stops it.
func (w *work) fold(ctx context.Context, id string, apply func(m seal.Message, kept []byte) error) error {
	stored, err := postgres.Messages(ctx, w.exec, w.scope, id)
	if err != nil {
		return err
	}
	for _, s := range stored {
		if seal.Hash([]byte(s.Content)) != s.SHA256 {
			return api.Reject(api.CodeMessageNotIntact, "/", "Message "+s.ID+" is not what was sealed")
		}
		m, err := seal.Open(s.Content)
		if err == nil {
			err = apply(m, s.Kept)
		}
		if err != nil {
			return fmt.Errorf("ico: stored message %s of %s: %v", s.ID, id, err) //nolint:errorlint // never a refusal of the caller's request
		}
	}
	return nil
}

// agreementCopy is this company's copy of an agreement: what its messages say, and the row lists read.
type agreementCopy struct {
	is      agreement.Agreement
	row     postgres.Agreement
	changed bool
}

func (a *agreementCopy) outcome() action.Outcome {
	return action.Outcome{ObjectID: a.row.ID, RowVersion: a.row.RowVersion, Status: a.row.State}
}

// agreement returns this company's copy of agreement id, nil when it has none.
func (w *work) agreement(ctx context.Context, id string) (*agreementCopy, error) {
	if a := w.agreements[id]; a != nil {
		return a, nil
	}
	row, err := postgres.LoadAgreement(ctx, w.exec, w.scope, id)
	if err != nil || row == nil {
		return nil, err
	}
	a := &agreementCopy{row: *row}
	w.agreements[id] = a
	return a, w.fold(ctx, id, func(m seal.Message, _ []byte) error { return a.is.Apply(m) })
}

// openAgreement returns agreement id for a command that says something of it at the row version expected.
func (w *work) openAgreement(ctx context.Context, id string, expected int64) (*agreementCopy, error) {
	a, err := w.agreement(ctx, id)
	switch {
	case err != nil:
		return nil, err
	case a == nil:
		return nil, notFound("agreement_id")
	case a.row.RowVersion != expected:
		return nil, staleVersion()
	}
	return a, open(w.roots[a.row.Counterpart], "/args/agreement_id")
}

// sideOf returns what company self does in a trade in which seller sells to buyer, one of them self and the other
// other.
func sideOf(self, other, seller, buyer string) (string, error) {
	switch {
	case self == seller && other == buyer:
		return registration.Sells, nil
	case self == buyer && other == seller:
		return registration.Buys, nil
	}
	return "", api.Reject(api.CodeMessageNotIntact, "/", "The message is not of a trade between the two companies")
}

// renew derives the row of a from what it is, for company self.
func (a *agreementCopy) renew(self string) (err error) {
	v := a.is.Latest()
	if a.row.Side, err = sideOf(self, a.row.Counterpart, v.Seller, v.Buyer); err != nil {
		return err
	}
	a.changed = true
	a.row.State, a.row.Version, a.row.Number, a.row.Currency, a.row.PriceRule = a.is.State(), v.Version, v.Number, v.Currency.Code, v.Price.Rule
	a.row.ValidFrom, a.row.ValidUntil = v.ValidFrom, v.ValidUntil
	a.row.Waiting, a.row.ToSign = 0, false
	if w := a.is.Waiting(); w != nil {
		a.row.Waiting, a.row.ToSign = w.Version, w.LacksSignatureOf(self)
	}
	if e := a.is.Ending(); e != nil {
		a.row.EndsAt = &e.EndsAt
	}
	return nil
}

// kept is what a company keeps to itself of its statement: the seller its result where the agreement does not disclose
// it, both what their results leave open.
type kept struct {
	Result *settlement.SellerResult `json:"result,omitempty"`
	Gaps   []string                 `json:"gaps,omitempty"`
}

// orderCopy is this company's copy of an internal order with its settlement: what its messages say, the row lists
// read, and this company's own documents. kept is of its own latest statement.
type orderCopy struct {
	is       internalorder.Order
	settled  settlement.Settlement
	row      postgres.Order
	kept     kept
	own      *ownDocuments
	changed  bool
	restated bool   // the settlement is another
	state    string // of the settlement, once it is saved
}

// ownDocuments are this company's documents of an internal order as it bound them.
type ownDocuments struct {
	row     postgres.Binding
	facts   internalorder.Facts
	changed bool
}

func (o *orderCopy) outcome() action.Outcome {
	return action.Outcome{ObjectID: o.row.ID, RowVersion: o.row.RowVersion, Status: o.row.State}
}

func (o *orderCopy) apply(m seal.Message, raw []byte) error {
	if !slices.Contains(settlement.Kinds, m.Kind) {
		return o.is.Apply(m)
	}
	if len(o.is.Versions) == 0 {
		return refuse("/args/internal_order_id", "The internal order was not placed")
	}
	if m.Kind == settlement.KindStated && m.From != o.row.Counterpart {
		o.kept = kept{}
		if raw != nil {
			if err := json.Unmarshal(raw, &o.kept); err != nil {
				return err
			}
		}
	}
	return o.settled.Apply(m, o.is.First().Seller, o.is.First().Buyer)
}

// order returns this company's copy of internal order id, nil when it has none.
func (w *work) order(ctx context.Context, id string) (*orderCopy, error) {
	if o := w.orders[id]; o != nil {
		return o, nil
	}
	row, err := postgres.LoadOrder(ctx, w.exec, w.scope, id)
	if err != nil || row == nil {
		return nil, err
	}
	o := &orderCopy{row: *row}
	w.orders[id] = o
	if err = w.fold(ctx, id, o.apply); err != nil {
		return nil, err
	}
	own, err := postgres.LoadBinding(ctx, w.exec, w.scope, id)
	if err != nil || own == nil {
		return o, err
	}
	o.own = &ownDocuments{row: *own}
	return o, json.Unmarshal(own.Facts, &o.own.facts)
}

// openOrder returns internal order id for a command that says something of it at the row version expected, by the
// company that does side in it, either for "".
func (w *work) openOrder(ctx context.Context, id string, expected int64, side string) (*orderCopy, error) {
	o, err := w.order(ctx, id)
	switch {
	case err != nil:
		return nil, err
	case o == nil:
		return nil, notFound("internal_order_id")
	case o.row.RowVersion != expected:
		return nil, staleVersion()
	case side == registration.Sells && o.row.Side != side:
		return nil, refuse("/args/internal_order_id", "The selling company does this, and this company buys")
	case side == registration.Buys && o.row.Side != side:
		return nil, refuse("/args/internal_order_id", "The buying company does this, and this company sells")
	}
	return o, open(w.roots[o.row.Counterpart], "/args/internal_order_id")
}

// terms returns the agreement's version internal order o is placed under, as this company holds it.
func (w *work) terms(ctx context.Context, o *orderCopy) (*agreement.Version, error) {
	c := o.is.First()
	a, err := w.agreement(ctx, c.AgreementID)
	if err != nil {
		return nil, err
	}
	if a == nil || a.row.Counterpart != o.row.Counterpart {
		return nil, api.Reject(api.CodeMessageNotIntact, "/", "The internal order is under an agreement the two companies do not have")
	}
	v := a.is.Version(c.AgreementVersion)
	if v == nil || v.SHA256 != c.TermsSHA256 || v.Seller != c.Seller || v.Buyer != c.Buyer {
		return nil, api.Reject(api.CodeMessageNotIntact, "/", "The internal order is under other terms than the agreement's version")
	}
	return v, nil
}

// renew derives the row of o from what it is.
func (w *work) renew(ctx context.Context, o *orderCopy) (err error) {
	first, latest := o.is.First(), o.is.Latest()
	if o.row.Side, err = sideOf(w.self(), o.row.Counterpart, first.Seller, first.Buyer); err != nil {
		return err
	}
	if _, err = w.terms(ctx, o); err != nil {
		return err
	}
	o.changed = true
	r := &o.row
	r.AgreementID, r.ExternalOrderID, r.Currency, r.MinorUnits = first.AgreementID, first.External.OrderID, first.Currency.Code, first.Currency.MinorUnits
	r.State, r.Version, r.Current, r.Waiting, r.TotalMinor, r.CancelRequested = o.is.State(), latest.Number, 0, 0, "0", o.is.Asked() != nil
	if v := o.is.Waiting(); v != nil {
		r.Waiting = v.Number
	}
	shown := latest
	if v := o.is.Current(); v != nil {
		r.Current, shown = v.Number, v
	}
	if shown.Content != nil {
		r.TotalMinor = shown.Content.TotalMinor
	}
	r.SellerBinding, r.BuyerBinding, r.OrderID = "", "", ""
	if o.is.Sold != nil {
		r.SellerBinding = o.is.Sold.State
		if r.Side == registration.Sells {
			r.OrderID = o.is.Sold.Documents[0].ID
		}
	}
	if o.is.Bought != nil {
		r.BuyerBinding = o.is.Bought.State
	}
	if r.Side == registration.Buys {
		r.OrderID = r.ExternalOrderID
	}
	if r.State == internalorder.Cancelled { // it holds no document
		r.SellerBinding, r.BuyerBinding = "", ""
	}
	return nil
}

// follow does what an act of kind on o entails in this company: its documents are judged against the version now in
// force, and those of the other internal orders on the same external order, whose goods o may have given back.
func (w *work) follow(ctx context.Context, o *orderCopy, kind string) error {
	if slices.Contains(settlement.Kinds, kind) {
		o.restated = true
		return nil
	}
	if kind == internalorder.KindBound {
		return nil
	}
	o.restated = o.restated || o.is.State() == internalorder.Accepted
	if err := w.judge(ctx, o); err != nil || o.row.Side != registration.Buys {
		return err
	}
	all, err := w.ordersOn(ctx, o.row.ExternalOrderID)
	if err != nil {
		return err
	}
	for _, s := range all {
		if s == o {
			continue
		}
		if err = w.judge(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

// save writes what the work changed: registrations first, then the messages, then the objects.
func (w *work) save(ctx context.Context) error {
	for company := range w.said {
		root := w.roots[company]
		root.UpdatedAt = w.now
		if err := postgres.SaveCounterpart(ctx, w.exec, w.scope, root); err != nil {
			return err
		}
	}
	for _, c := range w.history {
		if err := postgres.AddRegistration(ctx, w.exec, w.scope, c.company, c.Registration); err != nil {
			return err
		}
	}
	for _, m := range w.out {
		if err := postgres.AddOutgoing(ctx, w.exec, w.scope, m); err != nil {
			return err
		}
	}
	for _, m := range w.in {
		if err := postgres.AddIncoming(ctx, w.exec, w.scope, m, w.now); err != nil {
			return err
		}
	}
	for _, a := range w.agreements {
		if !a.changed {
			continue
		}
		a.row.UpdatedAt = w.now
		if err := postgres.SaveAgreement(ctx, w.exec, w.scope, &a.row); err != nil {
			return err
		}
	}
	for _, o := range w.orders {
		if err := w.saveOrder(ctx, o); err != nil {
			return err
		}
	}
	return nil
}

func (w *work) saveOrder(ctx context.Context, o *orderCopy) error {
	if o.changed {
		o.row.UpdatedAt = w.now
		if err := postgres.SaveOrder(ctx, w.exec, w.scope, &o.row); err != nil {
			return err
		}
	}
	if own := o.own; own != nil && own.changed {
		var err error
		if own.row.Facts, err = json.Marshal(own.facts); err != nil {
			return err
		}
		if err = postgres.SaveBinding(ctx, w.exec, w.scope, &own.row, w.now); err != nil {
			return err
		}
		refs := own.facts.Refs()
		if o.row.State == internalorder.Cancelled {
			refs = nil
		}
		if err = postgres.BindDocuments(ctx, w.exec, w.scope, o.row.ID, refs); err != nil {
			return err
		}
	}
	if !o.restated {
		return nil
	}
	s, err := w.settlementRow(ctx, o)
	if err != nil {
		return err
	}
	o.state = s.State
	return postgres.SaveSettlement(ctx, w.exec, w.scope, s)
}
