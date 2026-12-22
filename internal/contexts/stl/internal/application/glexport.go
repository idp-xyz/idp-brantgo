package application

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/glfile"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/glexport"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The batches of posting vouchers for the external ledger (WBS S7-08; tactical model STL-AGG-GLExportBatch,
// SM-STL-GL-EXPORT, STL-INV-016, STL-INV-017; api/glexport.go; the rules are domain package glexport's). A batch is of the whole
// company: only a caller with company data scope prepares, sees or moves one.
//
// gl_export.prepare reads POL's posting profile and rates before STL's transaction (R33). In it, after the batch's root,
// POL's ConfigGuard v1 re-checks the profile, the facts of the period are collected, and the batches of the vouchers they
// reverse are locked FOR SHARE. Of two batches prepared at once the second waits where both insert a voucher of one fact
// (unique index gl_voucher_fact), the ledger then runs it once more, and it collects what the first left.

// prepareGLExport runs gl_export.prepare.
type prepareGLExport struct {
	s        Service
	cmd      api.PrepareGLExport
	profile  glexport.Profile
	accounts glexport.Accounts
	rates    []glexport.Rate
	refusal  error // what POL's profile or a rate is refused for; Apply gives it unless the batch is there already
	batch    *glexport.Batch
	replay   bool
}

func (h *prepareGLExport) Prepare(ctx context.Context) error {
	err := h.read(ctx)
	if _, refused := kernel.AsRejection(err); refused {
		h.refusal, err = err, nil
	}
	return err
}

// read asks POL for the posting profile, in force now, and for the rates.
func (h *prepareGLExport) read(ctx context.Context) error {
	const path = "/args/posting_profile"
	ref := polRef(h.cmd.PostingProfile)
	found, err := h.s.resolveConfigs(ctx, h.s.Clock.Now(), map[string]polapi.ConfigRef{path: ref})
	if err != nil {
		return err
	}
	if err = found[path].Check(path); err != nil {
		return err
	}
	p := found[path].Data.GLPostingProfile
	if p == nil {
		return kernel.Reject(kernel.CodeReferenceInvalid, path, "Not a posting profile")
	}
	h.profile = glexport.Profile{ID: ref.ConfigID, Revision: ref.Revision, Hash: found[path].ContentHash, TargetSystem: p.TargetSystem,
		VoucherWord: p.VoucherWord}
	if h.profile.Zone, err = time.LoadLocation(p.TimeZone); err != nil {
		return err
	}
	if h.profile.Book, err = h.s.currencyOf(ctx, p.BookCurrency, path); err != nil {
		return err
	}
	h.accounts = glexport.Accounts{Roles: map[string]glexport.Account{}, Expenses: map[string]glexport.Account{}, Banks: map[string]string{}}
	for _, a := range p.Accounts {
		h.accounts.Roles[a.Role] = glexport.Account{Code: a.Code, Dimensions: a.Dimensions}
	}
	for _, a := range p.ChargeExpenses {
		h.accounts.Expenses[a.FeeCategoryID] = glexport.Account{Code: a.Code, Dimensions: a.Dimensions}
	}
	for _, a := range p.BankAccounts {
		h.accounts.Banks[a.BankAccountID] = a.Code
	}
	h.rates, err = h.s.bookingRates(ctx, h.cmd, h.profile.Book)
	return err
}

// currencyOf returns currency code with the minor units POL defines now; POL's refusal is at path.
func (s Service) currencyOf(ctx context.Context, code, path string) (kernel.Currency, error) {
	x, err := s.Upstream.Configs.LookupFX(ctx, polapi.FXQuery{FromCurrency: code, ToCurrency: code, Purpose: polapi.PurposeGLBooking, At: s.Clock.Now()})
	if rej, refused := kernel.AsRejection(err); refused {
		return kernel.Currency{}, kernel.RejectAs(rej.Code, rej.Category, path, "POL has no currency "+code+" in force")
	}
	return x.Value.From(), err
}

// bookingRates reads the rates cmd names, by currency. Each is the revision of its fx_rate that applies at the period's
// last instant (ConfigAt v1: by its validity, whenever it was published), of purpose gl_booking and into the book
// currency; one for a currency.
func (s Service) bookingRates(ctx context.Context, cmd api.PrepareGLExport, book kernel.Currency) ([]glexport.Rate, error) {
	_, until := cmd.Period()
	var out []glexport.Rate
	for i, ref := range cmd.Rates {
		path := "/args/rates/" + strconv.Itoa(i)
		r, err := s.Upstream.Configs.ConfigAt(ctx, polapi.ConfigAtQuery{Kind: ref.Kind, ConfigID: ref.ConfigID, At: until.Add(-time.Microsecond)})
		if err != nil {
			return nil, err
		}
		if err = r.Check(path); err != nil {
			return nil, err
		}
		fx := r.Data.FXRate
		switch {
		case r.Ref.Revision != ref.Revision:
			return nil, api.Reject(api.CodeReferenceStale, path, "Revision "+strconv.FormatInt(r.Ref.Revision, 10)+" of "+ref.ConfigID+
				" applies at the period's last instant")
		case fx == nil || fx.Purpose != polapi.PurposeGLBooking || fx.ToCurrency != book.Code():
			return nil, fr.Reject(fr.CodeFXScopeMismatch, path, "Not a rate of purpose gl_booking into "+book.Code())
		case slices.ContainsFunc(out, func(o glexport.Rate) bool { return o.Value.From().Code() == fx.FromCurrency }):
			return nil, kernel.Reject(kernel.CodeInvalidKnownValue, path, "Another rate states "+fx.FromCurrency+" already")
		}
		from, err := s.currencyOf(ctx, fx.FromCurrency, path)
		if err != nil {
			return nil, err
		}
		value, err := kernel.ParseExchangeRate(from, book, fx.Rate)
		if err != nil {
			return nil, err
		}
		out = append(out, glexport.Rate{ID: ref.ConfigID, Revision: ref.Revision, Hash: r.ContentHash, Value: value})
	}
	slices.SortFunc(out, func(a, b glexport.Rate) int { return cmp.Compare(a.Value.From().Code(), b.Value.From().Code()) })
	return out, nil
}

func (h *prepareGLExport) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.replay = false
	h.batch, err = postgres.LoadGLExport(ctx, exec, scope(ctx), h.cmd.BatchID, true)
	return err
}

// same reports whether b was prepared with the members of the command.
func (h *prepareGLExport) same(b *glexport.Batch) bool {
	c := h.cmd
	from, until := c.Period()
	return b.Profile.ID == c.PostingProfile.ConfigID && b.Profile.Revision == c.PostingProfile.Revision && b.From.Equal(from) && b.Until.Equal(until) &&
		len(b.Rates) == len(c.Rates) && !slices.ContainsFunc(b.Rates, func(r glexport.Rate) bool {
		return !slices.Contains(c.Rates, api.ConfigRef{Kind: api.KindFXRate, ConfigID: r.ID, Revision: r.Revision})
	})
}

func (h *prepareGLExport) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	c, sc, now := h.cmd, scope(ctx), kernel.Instant(h.s.Clock.Now())
	from, until := c.Period()
	switch {
	case d.DataScope != authorization.DataScopeCompany:
		return action.Outcome{}, kernel.Reject(kernel.CodePermissionDenied, "/", "A batch holds the whole company's facts: it takes company data scope")
	case h.batch != nil && !h.same(h.batch):
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidState, "/args/batch_id", "Another batch has this ID")
	case h.batch != nil:
		h.replay = true
		return glOutcome(h.batch), nil
	case until.After(now):
		return action.Outcome{}, kernel.Reject(kernel.CodeInvalidKnownValue, "/args/until", "The period is not over")
	case h.refusal != nil:
		return action.Outcome{}, h.refusal
	}
	if err := guardConfig(ctx, exec, polRef(c.PostingProfile), h.profile.Hash, now, "/args/posting_profile"); err != nil {
		return action.Outcome{}, err
	}
	facts, err := postgres.LoadGLFacts(ctx, exec, sc, from, until, h.profile.Zone, glexport.MaxVouchers+1)
	if err != nil {
		return action.Outcome{}, err
	}
	var undone []glexport.Key
	for _, f := range facts {
		if f.Key.Event == glexport.EventReversed {
			undone = append(undone, f.Key)
		}
	}
	exported, err := postgres.ExportedVouchers(ctx, exec, sc, h.profile.ID, h.profile.Book, undone)
	if err != nil {
		return action.Outcome{}, err
	}
	b, err := glexport.Prepare(c.BatchID, h.profile, h.accounts, h.rates, from, until, facts, exported, fundAct(d, now, ""))
	if err != nil {
		return action.Outcome{}, err
	}
	if err = postgres.InsertGLExport(ctx, exec, sc, b); err != nil {
		return action.Outcome{}, err
	}
	out := glOutcome(b)
	out.Events = glEvent(b, api.EventGLExportPrepared, map[string]any{"target_system": b.Profile.TargetSystem, "from": kernel.FormatTimestamp(b.From),
		"until": kernel.FormatTimestamp(b.Until), "vouchers": len(b.Vouchers), "content_sha256": b.ContentHash})
	return out, nil
}

func glOutcome(b *glexport.Batch) action.Outcome {
	return action.Outcome{ObjectID: b.ID, RowVersion: b.Version, Status: b.Status}
}

// glEvent is the Outbox event of batch b at its version.
func glEvent(b *glexport.Batch, typ string, fields map[string]any) []action.Event {
	fields["batch_id"] = b.ID
	return []action.Event{{Type: typ, AggregateType: "GLExportBatch", AggregateID: b.ID, AggregateVersion: b.Version, Fields: fields}}
}

// PrepareGLExport runs gl_export.prepare.
func (s Service) PrepareGLExport(ctx context.Context, cmd api.PrepareGLExport) (api.Receipt, error) {
	h := &prepareGLExport{s: s, cmd: cmd}
	res, err := s.run(ctx, action.Command{Name: api.CommandPrepareGLExport, IdempotencyKey: cmd.IdempotencyKey, ObjectID: cmd.BatchID}, cmd,
		cmd.Validate(), h)
	res.Replayed = res.Replayed || h.replay
	return res, err
}

// glChange is what a command changed on a batch: its event, and what it writes besides the batch.
type glChange struct {
	event  string
	fields map[string]any
	write  func() error
}

// moveGLExport runs a command on a batch that is there. move changes the batch as the command does; it answers nil when
// the batch already is as the command asks.
type moveGLExport struct {
	s       Service
	batchID string
	version int64
	reason  string
	move    func(ctx context.Context, exec bentopg.Executor, b *glexport.Batch, by fr.Act) (*glChange, error)
	batch   *glexport.Batch
	replay  bool
}

func (h *moveGLExport) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	h.replay = false
	h.batch, err = postgres.LoadGLExport(ctx, exec, scope(ctx), h.batchID, true)
	return err
}

func (h *moveGLExport) Apply(ctx context.Context, exec bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	b := h.batch
	if b == nil || d.DataScope != authorization.DataScopeCompany {
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/batch_id", "")
	}
	from := b.Version
	change, err := h.move(ctx, exec, b, fundAct(d, kernel.Instant(h.s.Clock.Now()), h.reason))
	switch {
	case err == nil && change == nil:
		h.replay = true
		return glOutcome(b), nil
	case from != h.version:
		return action.Outcome{}, kernel.Reject(kernel.CodeVersionConflict, "/args/expected_version", "")
	case err != nil:
		return action.Outcome{}, err
	}
	if err = postgres.SaveGLExport(ctx, exec, scope(ctx), b, from); err != nil {
		return action.Outcome{}, err
	}
	if change.write != nil {
		if err = change.write(); err != nil {
			return action.Outcome{}, err
		}
	}
	out := glOutcome(b)
	out.Events = glEvent(b, change.event, change.fields)
	return out, nil
}

func (s Service) moveGLExport(ctx context.Context, name, key string, cmd api.Command, valid error, h *moveGLExport) (api.Receipt, error) {
	h.s = s
	res, err := s.run(ctx, action.Command{Name: name, IdempotencyKey: key, ObjectID: h.batchID, Reason: h.reason}, cmd, valid, h)
	res.Replayed = res.Replayed || h.replay
	return res, err
}

// DiscardGLExport runs gl_export.discard. A voucher that a standing batch reverses stays: that batch goes first.
func (s Service) DiscardGLExport(ctx context.Context, cmd api.DiscardGLExport) (api.Receipt, error) {
	return s.moveGLExport(ctx, api.CommandDiscardGLExport, cmd.IdempotencyKey, cmd, cmd.Validate(), &moveGLExport{batchID: cmd.BatchID,
		version: cmd.ExpectedVersion, reason: cmd.Reason,
		move: func(ctx context.Context, exec bentopg.Executor, b *glexport.Batch, by fr.Act) (*glChange, error) {
			if err := b.Discard(by); err != nil {
				return nil, err
			}
			reverse, err := postgres.ReverseVoucherOf(ctx, exec, scope(ctx), b.ID)
			if err != nil {
				return nil, err
			}
			if reverse != "" {
				return nil, kernel.Reject(kernel.CodeInvalidState, "/args/batch_id", "Voucher "+reverse+" reverses one of this batch; discard its batch first")
			}
			return &glChange{event: api.EventGLExportDiscarded, fields: map[string]any{"reason": by.Reason}}, nil
		}})
}

// ReleaseGLExport runs gl_export.release and writes the batch's files with it.
func (s Service) ReleaseGLExport(ctx context.Context, cmd api.ReleaseGLExport) (api.Receipt, error) {
	return s.moveGLExport(ctx, api.CommandReleaseGLExport, cmd.IdempotencyKey, cmd, cmd.Validate(), &moveGLExport{batchID: cmd.BatchID,
		version: cmd.ExpectedVersion,
		move: func(ctx context.Context, exec bentopg.Executor, b *glexport.Batch, by fr.Act) (*glChange, error) {
			if err := b.Release(by); err != nil {
				return nil, err
			}
			open, err := postgres.OpenOriginalOf(ctx, exec, scope(ctx), b.ID)
			if err != nil {
				return nil, err
			}
			if open != "" {
				return nil, kernel.Reject(kernel.CodeInvalidState, "/args/batch_id", "The batch reverses voucher "+open+"; release its batch first")
			}
			files, err := glfile.Render(b)
			if err != nil {
				return nil, err
			}
			return &glChange{event: api.EventGLExportReleased, fields: map[string]any{"target_system": b.Profile.TargetSystem, "vouchers": len(b.Vouchers),
				"content_sha256": b.ContentHash}, write: func() error { return postgres.InsertGLFiles(ctx, exec, scope(ctx), b.ID, files) }}, nil
		}})
}

// RecordGLPosted runs gl_export.record_posted. Numbers the batch has already change nothing, whatever its version.
func (s Service) RecordGLPosted(ctx context.Context, cmd api.RecordGLPosted) (api.Receipt, error) {
	return s.moveGLExport(ctx, api.CommandRecordGLPosted, cmd.IdempotencyKey, cmd, cmd.Validate(), &moveGLExport{batchID: cmd.BatchID,
		version: cmd.ExpectedVersion,
		move: func(ctx context.Context, exec bentopg.Executor, b *glexport.Batch, by fr.Act) (*glChange, error) {
			in := make([]glexport.Numbered, len(cmd.Vouchers))
			for i, v := range cmd.Vouchers {
				in[i] = glexport.Numbered{VoucherID: v.VoucherID, Number: v.ExternalNumber, On: v.PostedOn}
			}
			numbered, err := b.RecordPosted(in, by)
			if err != nil || len(numbered) == 0 {
				return nil, err
			}
			list := make([]map[string]any, len(numbered))
			for i, v := range numbered {
				list[i] = map[string]any{"voucher_id": v.ID, "external_number": v.Posted.Number, "posted_on": v.Posted.On}
			}
			return &glChange{event: api.EventGLExportNumbered, fields: map[string]any{"status": b.Status, "vouchers": list},
				write: func() error { return postgres.InsertGLNumbers(ctx, exec, scope(ctx), numbered, by) }}, nil
		}})
}

// glSummary shows a batch with how many vouchers it holds and how many the ledger numbered.
func glSummary(b *glexport.Batch, vouchers, numbered int) api.GLExportSummary {
	v := api.GLExportSummary{BatchID: b.ID, Status: b.Status, Version: b.Version, PostingProfile: api.ConfigRef{Kind: api.KindGLPostingProfile,
		ConfigID: b.Profile.ID, Revision: b.Profile.Revision}, TargetSystem: b.Profile.TargetSystem, BookCurrency: b.Profile.Book.Code(),
		BookMinorUnits: b.Profile.Book.MinorUnits(), From: b.From, Until: b.Until, VoucherCount: vouchers, NumberedCount: numbered,
		PreparedBy: b.Prepared.By, PreparedAt: b.Prepared.At}
	if a := b.Discarded; a != nil {
		v.DiscardedBy, v.DiscardedAt = &a.By, a.At
	}
	if a := b.Released; a != nil {
		v.ReleasedBy, v.ReleasedAt = &a.By, a.At
	}
	if a := b.Posted; a != nil {
		v.PostedAt = a.At
	}
	return v
}

// ListGLExports returns a page of the batches (gl_export.list); empty without company data scope.
func (s Service) ListGLExports(ctx context.Context, q api.GLExportListQuery) (api.GLExportPage, error) {
	out := api.GLExportPage{}
	f := postgres.GLExportFilter{Status: q.Status, Search: q.Search}
	f.From, f.Until = q.Period()
	next, err := listed(ctx, s, api.CommandListGLExports, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.GLExportListRow, error) {
			if sight.DataScope != string(authorization.DataScopeCompany) {
				return nil, nil
			}
			return postgres.ListGLExports(ctx, exec, scope(ctx), f, sight)
		}, func(r postgres.GLExportListRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.Prepared.At, ID: r.ID}
		},
		func(_ context.Context, _ bentopg.Executor, page []postgres.GLExportListRow) error {
			out.Exports = []api.GLExportSummary{}
			for i := range page {
				out.Exports = append(out.Exports, glSummary(&page[i].Batch, page[i].VoucherCount, page[i].NumberedCount))
			}
			return nil
		})
	if err != nil {
		return api.GLExportPage{}, err
	}
	out.Next = next
	return out, nil
}

// readGLExport runs the audited read command of batch id; NOT_FOUND without company data scope.
func (s Service) readGLExport(ctx context.Context, command, id string, fn func(ctx context.Context, exec bentopg.Executor, b *glexport.Batch) error) error {
	return s.read(ctx, command, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		if d.DataScope != authorization.DataScopeCompany {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		b, err := postgres.LoadGLExport(ctx, exec, scope(ctx), id, false)
		if err != nil {
			return err
		}
		if b == nil {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		return fn(ctx, exec, b)
	})
}

// GetGLExport returns a batch (gl_export.get).
func (s Service) GetGLExport(ctx context.Context, batchID string) (api.GLExportView, error) {
	var v api.GLExportView
	err := s.readGLExport(ctx, api.CommandGetGLExport, batchID, func(ctx context.Context, exec bentopg.Executor, b *glexport.Batch) error {
		v = api.GLExportView{GLExportSummary: glSummary(b, len(b.Vouchers), b.PostedCount()), Rates: []api.GLRateView{}, Totals: []api.GLTotalView{},
			ContentSHA256: b.ContentHash, Files: []api.GLFileView{}, Vouchers: make([]api.GLVoucherView, len(b.Vouchers)),
			CheckedAt: kernel.Instant(s.Clock.Now())}
		if b.Discarded != nil {
			v.DiscardReason = b.Discarded.Reason
		}
		for _, r := range b.Rates {
			v.Rates = append(v.Rates, api.GLRateView{FXRate: api.ConfigRef{Kind: api.KindFXRate, ConfigID: r.ID, Revision: r.Revision}, FXRateHash: r.Hash,
				FromCurrency: r.Value.From().Code(), Rate: r.Value.Rate().String()})
		}
		totals, err := glexport.Totals(b.Vouchers)
		if err != nil {
			return err
		}
		for _, t := range totals {
			c := t.Debit.Currency()
			v.Totals = append(v.Totals, api.GLTotalView{Currency: c.Code(), MinorUnits: c.MinorUnits(), DebitMinor: t.Debit.MinorString(),
				CreditMinor: t.Credit.MinorString(), BookDebitMinor: t.BookDebit.MinorString(), BookCreditMinor: t.BookCredit.MinorString()})
		}
		for i := range b.Vouchers {
			v.Vouchers[i] = glVoucherView(&b.Vouchers[i])
		}
		files, err := postgres.ListGLFiles(ctx, exec, scope(ctx), b.ID)
		if err != nil {
			return err
		}
		for _, f := range files {
			v.Files = append(v.Files, api.GLFileView{Format: f.Format, FileName: f.Name, Size: f.Size, SHA256: f.SHA256})
		}
		v.WaitingFacts, err = postgres.CountWaitingFacts(ctx, exec, scope(ctx), b.Until)
		return err
	})
	return v, err
}

func glVoucherView(v *glexport.Voucher) api.GLVoucherView {
	out := api.GLVoucherView{VoucherID: v.ID, Seq: v.Seq, Source: v.Key.Source, SourceID: v.Key.ID, SourceSeq: v.Key.Seq, SourceNumber: v.Number,
		Event: v.Key.Event, VoucherDate: v.Date, BusinessDate: v.BusinessDate, Summary: v.Summary, Reverses: v.Reverses,
		Lines: make([]api.GLLineView, len(v.Lines))}
	if p := v.ReversesPosted; p != nil {
		out.ReversesNumber, out.ReversesPostedOn = p.Number, p.On
	}
	if p := v.Posted; p != nil {
		out.ExternalNumber, out.PostedOn, out.NumberedBy, out.NumberedAt = p.Number, p.On, &p.By.By, p.By.At
	}
	for i, l := range v.Lines {
		out.Lines[i] = api.GLLineView{Seq: l.Seq, Side: l.Side, Role: l.Role, Account: l.Account, Currency: l.Amount.Currency().Code(),
			MinorUnits: l.Amount.Currency().MinorUnits(), AmountMinor: l.Amount.MinorString(), BookAmountMinor: l.Book.MinorString(), CustomerID: l.Customer,
			SupplierID: l.Supplier, OrderID: l.Order, Missing: l.Missing}
	}
	return out
}

// GetGLExportFile returns a file of a released batch (gl_export.file).
func (s Service) GetGLExportFile(ctx context.Context, batchID, format string) (api.GLExportFile, error) {
	var out api.GLExportFile
	err := s.readGLExport(ctx, api.CommandGetGLExportFile, batchID, func(ctx context.Context, exec bentopg.Executor, b *glexport.Batch) error {
		if !slices.Contains(api.GLFormats, format) {
			return kernel.Reject(kernel.CodeSchemaInvalid, "/format", "")
		}
		f, err := postgres.GLFile(ctx, exec, scope(ctx), batchID, format)
		switch {
		case err != nil:
			return err
		case b.Released == nil:
			return kernel.Reject(kernel.CodeInvalidState, "/id", "The batch is "+b.Status+": only a released batch has files")
		case f == nil:
			return kernel.Reject(kernel.CodeInvalidKnownValue, "/format", "The batch is for target system "+b.Profile.TargetSystem)
		}
		out = api.GLExportFile{FileName: f.Name, MediaType: f.MediaType, SHA256: f.SHA256, Content: f.Content}
		return nil
	})
	return out, err
}
