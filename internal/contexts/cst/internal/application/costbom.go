package application

import (
	"context"
	"errors"
	"strconv"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	"go.idp.xyz/idp-brant/internal/contexts/cst/api"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/domain/costbom"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/domain/scenario"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// CommandGetCostBOM is the audited read of a cost BOM (design 8.2), on cst.read.
const CommandGetCostBOM = "cost_bom.get"

// costBOMRules are the cost BOM commands. verify, withdraw and substitution.decide are human only.
// save_draft and substitution.request admit an AI actor at the gateway; HTTP still refuses one.
func costBOMRules() []authorization.Rule {
	return []authorization.Rule{
		{Command: CommandGetCostBOM, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: api.CommandSaveCostBOM, Permission: api.CommandSaveCostBOM, ActorKinds: humanOrAgent},
		authorization.HumanOnly(api.CommandVerifyCostBOM, api.CommandVerifyCostBOM),
		authorization.HumanOnly(api.CommandWithdrawCostBOM, api.CommandWithdrawCostBOM),
		{Command: api.CommandRequestSubstitution, Permission: api.CommandRequestSubstitution, ActorKinds: humanOrAgent},
		authorization.HumanOnly(api.CommandDecideSubstitution, api.CommandDecideSubstitution),
	}
}

func costBOMCommand(command string) bool {
	switch command {
	case api.CommandSaveCostBOM, api.CommandVerifyCostBOM, api.CommandWithdrawCostBOM, api.CommandRequestSubstitution, api.CommandDecideSubstitution:
		return true
	default:
		return false
	}
}

func costBOMRequest(cmd api.Command) (name, key string, args any) {
	switch c := cmd.(type) {
	case api.SaveCostBOM:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandSaveCostBOM, key, c
	case api.VerifyCostBOM:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandVerifyCostBOM, key, c
	case api.WithdrawCostBOM:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandWithdrawCostBOM, key, c
	case api.RequestSubstitution:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandRequestSubstitution, key, c
	case api.DecideSubstitution:
		key, c.IdempotencyKey, c.ExpectedVersion = c.IdempotencyKey, "", 0
		return api.CommandDecideSubstitution, key, c
	}
	return "", "", nil
}

type bomCommand struct {
	s    Service
	id   string
	bom  *costbom.BOM
	from int64
	run  func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error)
}

func (h *bomCommand) Lock(ctx context.Context, exec bentopg.Executor) error {
	var err error
	h.bom, h.from = nil, 0
	h.bom, err = postgres.LoadBOM(ctx, exec, scope(ctx), h.id, postgres.ForUpdate)
	if h.bom != nil {
		h.from = h.bom.RootVersion
	}
	return err
}

func (h *bomCommand) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	return h.run(ctx, exec, d)
}

func (h *bomCommand) visible(d authorization.Decision) bool {
	return h.bom != nil && d.Sees(h.bom.OwnerActor, h.bom.OwnerTeam)
}

func (h *bomCommand) save(ctx context.Context, exec bentopg.Executor, created bool, status string, events ...action.Event) (action.Outcome, error) {
	if err := postgres.SaveBOM(ctx, exec, scope(ctx), h.bom, created, h.from, h.s.Clock.Now()); err != nil {
		return action.Outcome{}, bomConflict(err)
	}
	return action.Outcome{ObjectID: h.bom.ID, RowVersion: h.bom.RootVersion, Status: status, Events: events}, nil
}

func bomConflict(err error) error {
	if errors.Is(err, postgres.ErrConflict) {
		return kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	}
	return err
}

// styleInUse refuses a cost BOM draft of a retired style, which takes no new one: REFERENCE_INVALID at
// path. It asks CAT's StyleRetired v1 inside the command's transaction, after the BOM's root. A BOM
// of one SKU specification names no style, and a style CAT does not have is the estimate's to refuse.
func styleInUse(ctx context.Context, exec bentopg.Executor, itemID, path string) error {
	if itemID == "" {
		return nil
	}
	var retired *bool
	if err := exec.QueryRow(ctx, catapi.StyleRetiredSQL, itemID).Scan(&retired); err != nil {
		return err
	}
	if retired != nil && *retired {
		return kernel.Reject(kernel.CodeReferenceInvalid, path, "The style is retired and takes no new cost BOM")
	}
	return nil
}

// SaveCostBOM saves the draft. The apparel plugin does not have to be active.
func (s Service) SaveCostBOM(ctx context.Context, cmd api.SaveCostBOM) (api.Receipt, error) {
	content, err := bomContent(cmd.Data)
	if err != nil {
		return api.Receipt{}, err
	}
	h := &bomCommand{s: s, id: cmd.BomID}
	h.run = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		created := h.bom == nil
		if created {
			if cmd.ExpectedVersion != 0 {
				return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/id", "")
			}
			h.bom = costbom.New(cmd.BomID, d.Actor.ID, d.Team)
		} else if err := costbom.Check(h.bom, h.visible(d), cmd.ExpectedVersion); err != nil {
			return action.Outcome{}, err
		}
		if err := styleInUse(ctx, exec, content.ItemID, "/args/data/item_id"); err != nil {
			return action.Outcome{}, err
		}
		r, err := h.bom.Save(content, d.Actor, d.Epoch, s.Clock.Now())
		if err != nil {
			return action.Outcome{}, err
		}
		return h.save(ctx, exec, created, string(r.Status))
	}
	return s.run(ctx, action.Command{Name: api.CommandSaveCostBOM, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.BomID},
		cmd, cmd.Validate(), h)
}

// VerifyCostBOM freezes the draft hash. The drafter is refused.
func (s Service) VerifyCostBOM(ctx context.Context, cmd api.VerifyCostBOM) (api.Receipt, error) {
	h := &bomCommand{s: s, id: cmd.BomID}
	h.run = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		if err := costbom.Check(h.bom, h.visible(d), cmd.ExpectedVersion); err != nil {
			return action.Outcome{}, err
		}
		if err := styleInUse(ctx, exec, h.bom.ItemID, "/args/id"); err != nil {
			return action.Outcome{}, err
		}
		r, err := h.bom.Verify(cmd.Revision, d.Actor, d.Epoch, s.Clock.Now())
		if err != nil {
			return action.Outcome{}, err
		}
		event := action.Event{Type: api.EventCostBOMVerified, AggregateType: "CostBOM", AggregateID: h.bom.ID, AggregateVersion: h.bom.RootVersion,
			Fields: map[string]any{"bom_id": h.bom.ID, "revision": r.Number, "content_sha256": r.Hash, "document_profile": h.bom.Profile}}
		return h.save(ctx, exec, false, string(r.Status), event)
	}
	return s.run(ctx, action.Command{Name: api.CommandVerifyCostBOM, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.BomID},
		cmd, cmd.Validate(), h)
}

// WithdrawCostBOM withdraws a sealed revision.
func (s Service) WithdrawCostBOM(ctx context.Context, cmd api.WithdrawCostBOM) (api.Receipt, error) {
	h := &bomCommand{s: s, id: cmd.BomID}
	h.run = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		if err := costbom.Check(h.bom, h.visible(d), cmd.ExpectedVersion); err != nil {
			return action.Outcome{}, err
		}
		r, err := h.bom.Withdraw(cmd.Revision, d.Actor, d.Epoch, s.Clock.Now(), cmd.Reason)
		if err != nil {
			return action.Outcome{}, err
		}
		event := action.Event{Type: api.EventCostBOMWithdrawn, AggregateType: "CostBOM", AggregateID: h.bom.ID, AggregateVersion: h.bom.RootVersion,
			Fields: map[string]any{"bom_id": h.bom.ID, "revision": r.Number}}
		return h.save(ctx, exec, false, string(h.bom.Status), event)
	}
	return s.run(ctx, action.Command{Name: api.CommandWithdrawCostBOM, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.BomID, Reason: cmd.Reason},
		cmd, cmd.Validate(), h)
}

// RequestSubstitution records a substitution against the verified revision. It does not change that revision.
func (s Service) RequestSubstitution(ctx context.Context, cmd api.RequestSubstitution) (api.Receipt, error) {
	qty, err := canonDecimal(cmd.ApplicableQuantity, kernel.QuantityFormat)
	if err != nil {
		return api.Receipt{}, kernel.Reject(kernel.CodeSchemaInvalid, "/args/applicable_quantity", "")
	}
	minor, err := canonMinor(cmd.CostDeltaMinor, cmd.Currency, cmd.MinorUnits)
	if err != nil {
		return api.Receipt{}, kernel.Reject(kernel.CodeSchemaInvalid, "/args/cost_delta_minor", "")
	}
	delta, err := parseMinor(minor)
	if err != nil {
		return api.Receipt{}, kernel.Reject(kernel.CodeSchemaInvalid, "/args/cost_delta_minor", "")
	}
	row := postgres.SubstitutionRow{ID: cmd.SubstitutionID, BomID: cmd.BomID, LineID: cmd.OriginalLineID, FromCode: cmd.OriginalMaterialCode,
		ToCode: cmd.SubstituteMaterialCode, Quantity: qty, SpecRevision: cmd.TargetSpecRevision, CostDeltaMinor: delta,
		Currency: cmd.Currency, MinorUnits: cmd.MinorUnits, LeadDays: cmd.LeadDaysDelta, SampleImpact: cmd.SampleImpact, Reason: cmd.Reason,
		Measured: cmd.SubstituteMeasured, EvidenceID: cmd.SubstituteEvidenceID}
	if r := cmd.SubstituteSupply; r != nil {
		row.Supply = costbom.SupplyRef{Kind: r.Kind, ID: r.ID, Revision: r.Revision}
	}
	h := &bomCommand{s: s, id: cmd.BomID}
	// The evidence a measured substitute rests on and the condition that prices it are read in EVD
	// and SUP before the transaction: the requester reads them, or the request does not name them
	// (REFERENCE_INVALID).
	var readable map[string]bool
	var price substitutePrice
	prepare := func(ctx context.Context) (err error) {
		if cmd.SubstituteEvidenceID != "" {
			if readable, err = s.sources(ctx, []string{cmd.SubstituteEvidenceID}); err != nil {
				return err
			}
		}
		price, err = s.substitutePrice(ctx, row.Substitution())
		return err
	}
	h.run = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		if err := costbom.Check(h.bom, h.visible(d), cmd.ExpectedVersion); err != nil {
			return action.Outcome{}, err
		}
		if cmd.SubstituteEvidenceID != "" && !readable[cmd.SubstituteEvidenceID] {
			return action.Outcome{}, kernel.Reject(kernel.CodeReferenceInvalid, "/args/substitute_evidence_id", "Source is not accessible")
		}
		active := h.bom.Active()
		if active == nil || active.Status != costbom.StatusVerified || !lineMatches(active, cmd.OriginalLineID, cmd.OriginalMaterialCode) {
			return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/bom_id", "")
		}
		if err := price.check(active, "/args/substitute_supply"); err != nil {
			return action.Outcome{}, err
		}
		h.bom.RootVersion++
		if err := postgres.SaveBOM(ctx, exec, scope(ctx), h.bom, false, h.from, s.Clock.Now()); err != nil {
			return action.Outcome{}, bomConflict(err)
		}
		if err := postgres.InsertSubstitution(ctx, exec, scope(ctx), row, d.Actor, kernel.Instant(s.Clock.Now())); err != nil {
			return action.Outcome{}, err
		}
		return action.Outcome{ObjectID: h.bom.ID, RowVersion: h.bom.RootVersion, Status: "requested"}, nil
	}
	return s.run(ctx, action.Command{Name: api.CommandRequestSubstitution, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.BomID},
		cmd, cmd.Validate(), &preparedBOM{bomCommand: h, prepare: prepare})
}

// substitutePrice is what the supply condition a substitution names answers, read before the
// transaction; without a condition it is empty and check admits the substitution as it is.
type substitutePrice struct {
	of      costbom.Substitution
	supply  map[scenario.Ref]scenario.Supply
	configs map[scenario.Ref]scenario.Config
}

func (s Service) substitutePrice(ctx context.Context, of costbom.Substitution) (substitutePrice, error) {
	p := substitutePrice{of: of}
	if of.Supply == nil {
		return p, nil
	}
	now := s.Clock.Now()
	var err error
	if p.supply, err = s.resolveSupply(ctx, []scenario.Ref{{Kind: of.Supply.Kind, ID: of.Supply.ID, Revision: of.Supply.Revision}}, now); err != nil {
		return p, err
	}
	p.configs, err = s.priceConfigs(ctx, p.supply, now)
	return p, err
}

// check requires the condition to be in force (SUP's code) and to price the substitute as an
// estimate will read it on the line of r: one flat line for the material, in the line's unit.
func (p substitutePrice) check(r *costbom.Revision, path string) error {
	if p.of.Supply == nil {
		return nil
	}
	if sc, ok := p.supply[scenario.Ref{Kind: p.of.Supply.Kind, ID: p.of.Supply.ID, Revision: p.of.Supply.Revision}]; ok {
		if err := sc.Check(path); err != nil {
			if rej, ok := kernel.AsRejection(err); ok {
				err = kernel.RejectAs(rej.Code, rej.Category, path, "The supply condition that prices the substitute is not in force; name one that is")
			}
			return err
		}
	}
	for _, l := range r.Lines {
		if l.LineID == p.of.LineID {
			_, err := conditionLine(p.of.Apply(l), p.supply, p.configs, path)
			return err
		}
	}
	return nil
}

// DecideSubstitution approves or rejects. Approval appends a verified revision and does not rewrite the old one.
// The supply condition the request names is read again before the transaction: it must still price
// the substitute when the approval adopts it.
func (s Service) DecideSubstitution(ctx context.Context, cmd api.DecideSubstitution) (api.Receipt, error) {
	h := &bomCommand{s: s, id: cmd.BomID}
	var price substitutePrice
	prepare := func(ctx context.Context) error {
		if cmd.Decision != api.DecisionApprove {
			return nil
		}
		var row *postgres.SubstitutionRow
		err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) (err error) {
			row, err = postgres.LoadSubstitution(ctx, exec, scope(ctx), cmd.SubstitutionID)
			return err
		})
		if err != nil || row == nil {
			return err // the command refuses the missing request itself
		}
		price, err = s.substitutePrice(ctx, row.Substitution())
		return err
	}
	h.run = func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
		if err := costbom.Check(h.bom, h.visible(d), cmd.ExpectedVersion); err != nil {
			return action.Outcome{}, err
		}
		row, err := postgres.LoadSubstitution(ctx, exec, scope(ctx), cmd.SubstitutionID)
		if err != nil {
			return action.Outcome{}, err
		}
		if row == nil || row.BomID != cmd.BomID || row.Status != "requested" {
			return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/substitution_id", "")
		}
		if d.Actor.Kind != kernel.ActorHuman || d.Actor.ID == row.RequestedByID {
			return action.Outcome{}, kernel.Reject(kernel.CodePermissionDenied, "/", "")
		}
		var decided int64
		status := "rejected"
		if cmd.Decision == api.DecisionApprove {
			if active := h.bom.Active(); active != nil {
				if err := price.check(active, "/args/substitution_id"); err != nil {
					return action.Outcome{}, err
				}
			}
			rev, err := h.bom.ApproveSubstitution(row.Substitution(), d.Actor, d.Epoch, s.Clock.Now())
			if err != nil {
				return action.Outcome{}, err
			}
			decided = rev.Number
			status = "approved"
		} else {
			h.bom.RootVersion++
		}
		if err := postgres.SaveBOM(ctx, exec, scope(ctx), h.bom, false, h.from, s.Clock.Now()); err != nil {
			return action.Outcome{}, bomConflict(err)
		}
		if err := postgres.DecideSubstitution(ctx, exec, scope(ctx), cmd.SubstitutionID, status, d.Actor, d.Epoch, decided, kernel.Instant(s.Clock.Now())); err != nil {
			return action.Outcome{}, bomConflict(err)
		}
		event := action.Event{Type: api.EventCostBOMSubstitution, AggregateType: "CostBOM", AggregateID: h.bom.ID, AggregateVersion: h.bom.RootVersion,
			Fields: map[string]any{"bom_id": h.bom.ID, "substitution_id": cmd.SubstitutionID, "decision": cmd.Decision, "revision": decided}}
		return action.Outcome{ObjectID: h.bom.ID, RowVersion: h.bom.RootVersion, Status: status, Events: []action.Event{event}}, nil
	}
	return s.run(ctx, action.Command{Name: api.CommandDecideSubstitution, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.BomID},
		cmd, cmd.Validate(), &preparedBOM{bomCommand: h, prepare: prepare})
}

// preparedBOM is a cost BOM command that reads another context before its transaction.
type preparedBOM struct {
	*bomCommand
	prepare func(ctx context.Context) error
}

func (p *preparedBOM) Prepare(ctx context.Context) error { return p.prepare(ctx) }

func lineMatches(r *costbom.Revision, lineID, material string) bool {
	for _, l := range r.Lines {
		if l.LineID == lineID && l.MaterialCode == material {
			return true
		}
	}
	return false
}

func bomContent(d api.CostBOMData) (costbom.Content, error) {
	profile := d.DocumentProfile
	if profile == "" {
		profile = "generic"
	}
	c := costbom.Content{Profile: profile, BaseSize: d.BaseSizeCode, ItemID: d.ItemID, SkuID: d.SkuID, SpecRevision: d.SpecRevision}
	for _, l := range d.Lines {
		line := costbom.Line{LineID: l.LineID, MaterialKind: l.MaterialKind, MaterialCode: l.MaterialCode, Unit: l.Unit,
			GradingMode: l.GradingMode, Measured: l.Measured, FormulaBasis: l.FormulaBasis}
		var err error
		if line.ConsumptionPerUnit, err = canonDecimal(l.ConsumptionPerUnit, kernel.QuantityFormat); err != nil {
			return costbom.Content{}, kernel.Reject(kernel.CodeSchemaInvalid, "/args/data/lines", "")
		}
		if line.WastageRatio, err = canonDecimal(l.WastageRatio, kernel.PriceFormat); err != nil {
			return costbom.Content{}, kernel.Reject(kernel.CodeSchemaInvalid, "/args/data/lines", "")
		}
		if line.ShrinkageFactor, err = canonDecimal(l.ShrinkageFactor, kernel.PriceFormat); err != nil {
			return costbom.Content{}, kernel.Reject(kernel.CodeSchemaInvalid, "/args/data/lines", "")
		}
		if line.FabricWidthCM, err = canonDecimal(l.FabricWidthCM, kernel.QuantityFormat); err != nil {
			return costbom.Content{}, kernel.Reject(kernel.CodeSchemaInvalid, "/args/data/lines", "")
		}
		if line.FabricGSM, err = canonDecimal(l.FabricGSM, kernel.QuantityFormat); err != nil {
			return costbom.Content{}, kernel.Reject(kernel.CodeSchemaInvalid, "/args/data/lines", "")
		}
		if l.Supply != nil {
			line.Supply = &costbom.SupplyRef{Kind: l.Supply.Kind, ID: l.Supply.ID, Revision: l.Supply.Revision}
		}
		for _, g := range l.Grades {
			grade := costbom.Grade{SizeCode: g.SizeCode, Currency: g.Currency, MinorUnits: g.MinorUnits}
			if grade.ConsumptionPerUnit, err = canonDecimal(g.ConsumptionPerUnit, kernel.QuantityFormat); err != nil {
				return costbom.Content{}, kernel.Reject(kernel.CodeSchemaInvalid, "/args/data/lines", "")
			}
			if g.SizeCMDeltaMinor != "" {
				if grade.SizeCMDeltaMinor, err = canonMinor(g.SizeCMDeltaMinor, g.Currency, g.MinorUnits); err != nil {
					return costbom.Content{}, kernel.Reject(kernel.CodeSchemaInvalid, "/args/data/lines", "")
				}
			}
			line.Grades = append(line.Grades, grade)
		}
		c.Lines = append(c.Lines, line)
	}
	for _, s := range d.Surcharges {
		item := costbom.Surcharge{SurchargeID: s.SurchargeID, Kind: s.Kind, Scope: s.Scope, ColorCode: s.ColorCode,
			MaterialCode: s.MaterialCode, MCQUnit: s.MCQUnit, Currency: s.Currency, MinorUnits: s.MinorUnits,
			Allocation: s.Allocation, FeeCategory: s.FeeCategory}
		var err error
		if item.MCQThreshold, err = canonDecimal(s.MCQThreshold, kernel.QuantityFormat); err != nil {
			return costbom.Content{}, kernel.Reject(kernel.CodeSchemaInvalid, "/args/data/surcharges", "")
		}
		if s.AmountMinor != "" {
			if item.AmountMinor, err = canonMinor(s.AmountMinor, s.Currency, s.MinorUnits); err != nil {
				return costbom.Content{}, kernel.Reject(kernel.CodeSchemaInvalid, "/args/data/surcharges", "")
			}
		}
		c.Surcharges = append(c.Surcharges, item)
	}
	return c, nil
}

func canonDecimal(s string, f kernel.DecimalFormat) (string, error) {
	if s == "" {
		return "", nil
	}
	d, err := kernel.ParseDecimal(s, f)
	if err != nil {
		return "", err
	}
	return d.String(), nil
}

func canonMinor(minor, currency string, units int) (string, error) {
	c, err := kernel.NewCurrency(currency, units)
	if err != nil {
		return "", err
	}
	m, err := kernel.ParseMinor(c, minor)
	if err != nil {
		return "", err
	}
	return m.MinorString(), nil
}

func parseMinor(s string) (int64, error) {
	return strconv.ParseInt(s, 10, 64)
}

// GetCostBOM returns a cost BOM the caller sees with every revision and the substitutions requested
// of it, audited (design 8.2). A BOM of another company, or one the caller's data scope does not
// reach, is NOT_FOUND.
func (s Service) GetCostBOM(ctx context.Context, id string) (api.CostBOMView, error) {
	var v api.CostBOMView
	err := s.Ledger.Read(ctx, CommandGetCostBOM, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		b, err := postgres.LoadBOM(ctx, exec, scope(ctx), id, postgres.NoLock)
		if err != nil {
			return err
		}
		if b == nil || !d.Sees(b.OwnerActor, b.OwnerTeam) {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		subs, err := postgres.LoadSubstitutions(ctx, exec, scope(ctx), id)
		if err != nil {
			return err
		}
		v = costBOMView(b, subs)
		return nil
	})
	return v, err
}

func costBOMView(b *costbom.BOM, subs []postgres.SubstitutionRecord) api.CostBOMView {
	v := api.CostBOMView{BomID: b.ID, DocumentProfile: b.Profile, BaseSizeCode: b.BaseSize, ItemID: b.ItemID, SkuID: b.SkuID,
		SpecRevision: b.SpecRevision, Status: string(b.Status), RootVersion: b.RootVersion, ActiveRevision: b.ActiveRevision,
		LastRevision: b.LastRevision, Revisions: []api.CostBOMRevisionView{}, Substitutions: []api.SubstitutionView{}}
	for _, r := range b.Revisions {
		rev := api.CostBOMRevisionView{Revision: r.Number, Status: string(r.Status), ContentSHA256: r.Hash, Lines: []api.CostBOMLine{},
			Surcharges: []api.CostBOMSurcharge{}, Contributors: append([]string{}, r.Contributors...), SavedBy: r.SavedBy, SavedAt: r.SavedAt,
			VerifiedAt: r.VerifiedAt, SupersededAt: r.SupersededAt}
		if r.VerifiedBy.ID != "" {
			by := r.VerifiedBy
			rev.VerifiedBy = &by
		}
		if e := r.End; e != nil {
			by := e.By
			rev.WithdrawnBy, rev.WithdrawnAt, rev.WithdrawReason = &by, e.At, e.Reason
		}
		for _, l := range r.Lines {
			line := api.CostBOMLine{LineID: l.LineID, MaterialKind: l.MaterialKind, MaterialCode: l.MaterialCode, Unit: l.Unit,
				GradingMode: l.GradingMode, ConsumptionPerUnit: l.ConsumptionPerUnit, WastageRatio: l.WastageRatio, ShrinkageFactor: l.ShrinkageFactor,
				FabricWidthCM: l.FabricWidthCM, FabricGSM: l.FabricGSM, Measured: l.Measured, FormulaBasis: l.FormulaBasis}
			if l.Supply != nil {
				line.Supply = &api.SupplyRef{Kind: l.Supply.Kind, ID: l.Supply.ID, Revision: l.Supply.Revision}
			}
			for _, g := range l.Grades {
				line.Grades = append(line.Grades, api.SizeGrade{SizeCode: g.SizeCode, ConsumptionPerUnit: g.ConsumptionPerUnit,
					SizeCMDeltaMinor: g.SizeCMDeltaMinor, Currency: g.Currency, MinorUnits: g.MinorUnits})
			}
			rev.Lines = append(rev.Lines, line)
		}
		for _, c := range r.Surcharges {
			rev.Surcharges = append(rev.Surcharges, api.CostBOMSurcharge{SurchargeID: c.SurchargeID, Kind: c.Kind, Scope: c.Scope, ColorCode: c.ColorCode,
				MaterialCode: c.MaterialCode, MCQThreshold: c.MCQThreshold, MCQUnit: c.MCQUnit, AmountMinor: c.AmountMinor, Currency: c.Currency,
				MinorUnits: c.MinorUnits, Allocation: c.Allocation, FeeCategory: c.FeeCategory})
		}
		// What CostBOMGuard v1 answers of the revision (cst/000007): the latest approved substitution
		// with sample impact that produced it or an earlier revision.
		for _, x := range subs {
			if x.Status == "approved" && x.SampleImpact && x.DecidedRevision > 0 && x.DecidedRevision <= r.Number && x.DecidedAt.After(rev.SampleRequiredFrom) {
				rev.SampleRequiredFrom = x.DecidedAt
			}
		}
		v.Revisions = append(v.Revisions, rev)
	}
	for _, x := range subs {
		v.Substitutions = append(v.Substitutions, substitutionView(x))
	}
	return v
}

// substitutionView is a stored substitution as the reads show it.
func substitutionView(x postgres.SubstitutionRecord) api.SubstitutionView {
	sub := api.SubstitutionView{SubstitutionID: x.ID, OriginalLineID: x.LineID, OriginalMaterialCode: x.FromCode, SubstituteMaterialCode: x.ToCode,
		ApplicableQuantity: x.Quantity, TargetSpecRevision: x.SpecRevision, CostDeltaMinor: strconv.FormatInt(x.CostDeltaMinor, 10),
		Currency: x.Currency, MinorUnits: x.MinorUnits, LeadDaysDelta: x.LeadDays, SampleImpact: x.SampleImpact, SubstituteMeasured: x.Measured,
		SubstituteEvidenceID: x.EvidenceID, Reason: x.Reason, Status: x.Status,
		RequestedBy: kernel.ActorRef{Kind: kernel.ActorKind(x.RequestedByKind), ID: x.RequestedByID}, RequestedAt: x.RequestedAt,
		DecidedAt: x.DecidedAt, DecidedRevision: x.DecidedRevision}
	if x.DecidedByID != "" {
		sub.DecidedBy = &kernel.ActorRef{Kind: kernel.ActorHuman, ID: x.DecidedByID}
	}
	if r := x.Substitution().Supply; r != nil {
		sub.SubstituteSupply = &api.SupplyRef{Kind: r.Kind, ID: r.ID, Revision: r.Revision}
	}
	return sub
}
