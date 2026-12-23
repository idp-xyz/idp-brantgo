package application

import (
	"cmp"
	"context"
	"slices"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	bs "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/bankstatement"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of bank statements (api/bankstatements.go): the whole company's, so a caller with another data scope sees none.

func minorOrNone(m *kernel.Money) string {
	if m == nil {
		return ""
	}
	return m.MinorString()
}

func bankStatementSummary(x *postgres.BankStatement) api.BankStatementSummary {
	v := api.BankStatementSummary{StatementID: x.ID, RowVersion: x.Version, State: api.BankStatementDone,
		BankAccount: api.ConfigRef{Kind: api.KindBankAccount, ConfigID: x.AccountID, Revision: x.AccountRevision}, Currency: x.Currency.Code(),
		MinorUnits: x.Currency.MinorUnits(), Format: x.Format, FileID: x.FileID, Number: x.Number, From: api.FormatDate(x.From),
		Until: api.FormatDate(x.Until), OpeningMinor: minorOrNone(x.Opening), ClosingMinor: minorOrNone(x.Closing), LineCount: x.LineCount,
		OpenLineCount: x.Open, GapMinor: minorOrNone(x.Gap(x.Before)), ImportedBy: x.Imported.By, ImportedAt: x.Imported.At, UpdatedAt: x.UpdatedAt}
	switch {
	case x.Status == bs.StatusDiscarded:
		v.State = api.BankStatementDiscarded
	case x.Open > 0:
		v.State = api.BankStatementOpen
	}
	if x.Before != nil {
		v.PreviousStatementID = x.Before.StatementID
	}
	return v
}

// ListBankStatements returns a page of the company's bank statements (bank_statement.list).
func (s Service) ListBankStatements(ctx context.Context, q api.BankStatementListQuery) (api.BankStatementPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListBankStatements, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.BankStatementSummary, error) {
			out := []api.BankStatementSummary{}
			if sight.DataScope != string(authorization.DataScopeCompany) {
				return out, nil
			}
			list, err := postgres.ListBankStatements(ctx, exec, scope(ctx), q, sight)
			for i := range list {
				out = append(out, bankStatementSummary(&list[i]))
			}
			return out, err
		}, func(x api.BankStatementSummary) kernel.ListCursor {
			return kernel.ListCursor{At: x.UpdatedAt, ID: x.StatementID}
		})
	return api.BankStatementPage{Statements: rows, CheckedAt: kernel.Instant(s.Clock.Now()), Next: next}, err
}

// GetBankStatement returns a statement with its lines (bank_statement.get).
func (s Service) GetBankStatement(ctx context.Context, statementID string) (api.BankStatementView, error) {
	var v api.BankStatementView
	err := s.read(ctx, api.CommandGetBankStatement, statementID, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		x, err := postgres.LoadBankStatement(ctx, exec, scope(ctx), statementID, false)
		if err != nil {
			return err
		}
		if x == nil || d.DataScope != authorization.DataScopeCompany {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		v = api.BankStatementView{BankStatementSummary: bankStatementSummary(x), AccountStated: x.AccountStated, FileSHA256: x.FileSHA256,
			TimeZone: x.Zone.String(), Lines: []api.BankLineView{}, CheckedAt: kernel.Instant(s.Clock.Now())}
		if x.LayoutID != "" {
			v.Layout = &api.ConfigRef{Kind: api.KindBankStatementLayout, ConfigID: x.LayoutID, Revision: x.LayoutRevision}
		}
		if x.Before != nil {
			v.PreviousClosingMinor = minorOrNone(x.Before.Closing)
		}
		if a := x.Discarded; a != nil {
			v.Discarded = &api.BankStatementDiscardView{Reason: a.Reason, DiscardedBy: a.By, DiscardedAt: a.At}
		}
		lines, err := postgres.BankLines(ctx, exec, scope(ctx), statementID)
		if err != nil {
			return err
		}
		rows, err := bankLines(ctx, exec, lines)
		for i, r := range rows {
			l := api.BankLineView{BankLineSummary: r, Decisions: []api.BankLineDecisionView{}}
			for _, c := range lines[i].Decisions {
				l.Decisions = append(l.Decisions, api.BankLineDecisionView{Version: c.Version, Decision: c.Kind, Category: c.Category, Note: c.By.Reason,
					Records: lineRecords(c.Records), ReversedFundRecordID: c.FundRecordID, DecidedBy: c.By.By, DecidedAt: c.By.At})
			}
			v.Lines = append(v.Lines, l)
		}
		return err
	})
	return v, err
}

// ListBankLines returns a page of the lines of the company's bank statements (bank_statement_line.list).
func (s Service) ListBankLines(ctx context.Context, q api.BankLineListQuery) (api.BankLinePage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListBankLines, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.BankLineSummary, error) {
			if sight.DataScope != string(authorization.DataScopeCompany) {
				return []api.BankLineSummary{}, nil
			}
			list, err := postgres.ListBankLines(ctx, exec, scope(ctx), q, sight)
			if err != nil {
				return nil, err
			}
			return bankLines(ctx, exec, list)
		}, func(x api.BankLineSummary) kernel.ListCursor {
			return kernel.ListCursor{At: x.UpdatedAt, ID: x.LineID}
		})
	return api.BankLinePage{Lines: rows, CheckedAt: kernel.Instant(s.Clock.Now()), Next: next}, err
}

// GetBankReconciliation returns what of a bank account agrees in a period (bank_reconciliation.get).
func (s Service) GetBankReconciliation(ctx context.Context, q api.BankReconciliationQuery) (api.BankReconciliationView, error) {
	if err := q.Validate(); err != nil {
		return api.BankReconciliationView{}, listquery.Refuse(ctx, s.Ledger, api.CommandGetBankReconciliation, err)
	}
	zone, err := s.companyZone(ctx, "/bank_account_id")
	if err != nil {
		return api.BankReconciliationView{}, err
	}
	from, _ := api.Date(q.From)
	until, _ := api.Date(q.Until)
	midnight := func(day time.Time) time.Time {
		return time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, zone)
	}
	begin, end := midnight(from), midnight(until.AddDate(0, 0, 1))
	v := api.BankReconciliationView{BankAccountID: q.BankAccountID, From: q.From, Until: q.Until, TimeZone: zone.String(),
		OpenRecords: []api.BankRecordView{}, CheckedAt: kernel.Instant(s.Clock.Now())}
	err = s.read(ctx, api.CommandGetBankReconciliation, q.BankAccountID, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		if d.DataScope != authorization.DataScopeCompany {
			return kernel.Reject(kernel.CodeNotFound, "/bank_account_id", "")
		}
		sc := scope(ctx)
		lines, err := postgres.BankLineTotals(ctx, exec, sc, q.BankAccountID, from, until)
		if err != nil {
			return err
		}
		records, err := postgres.BankMovementTotals(ctx, exec, sc, q.BankAccountID, begin, end)
		if err != nil {
			return err
		}
		v.Totals = bankTotals(lines, records)
		open, err := postgres.OpenBankLines(ctx, exec, sc, q.BankAccountID, from, until, api.MaxReconciliationRows+1)
		if err != nil {
			return err
		}
		if v.LinesCut = len(open) > api.MaxReconciliationRows; v.LinesCut {
			open = open[:api.MaxReconciliationRows]
		}
		if v.OpenLines, err = bankLines(ctx, exec, open); err != nil {
			return err
		}
		free, err := postgres.OpenBankMovements(ctx, exec, sc, q.BankAccountID, begin, end, api.MaxReconciliationRows+1)
		if v.RecordsCut = len(free) > api.MaxReconciliationRows; v.RecordsCut {
			free = free[:api.MaxReconciliationRows]
		}
		for i := range free {
			v.OpenRecords = append(v.OpenRecords, bankRecord(&free[i], zone))
		}
		return err
	})
	if err != nil {
		return api.BankReconciliationView{}, err
	}
	return v, nil
}

// bankTotals puts the two sides of an account together, by currency and direction.
func bankTotals(lines, records []postgres.BankTotal) []api.BankTotalView {
	at := map[[2]string]*api.BankTotalView{}
	side := func(t postgres.BankTotal) *api.BankTotalView {
		k := [2]string{t.Currency.Code(), t.Direction}
		if at[k] == nil {
			at[k] = &api.BankTotalView{Direction: t.Direction, Currency: t.Currency.Code(), MinorUnits: t.Currency.MinorUnits(), LinesMinor: "0",
				MatchedMinor: "0", SetAsideMinor: "0", OpenLinesMinor: "0", RecordsMinor: "0", OpenRecordsMinor: "0"}
		}
		return at[k]
	}
	for _, t := range lines {
		v := side(t)
		v.LineCount, v.LinesMinor, v.MatchedMinor, v.SetAsideMinor = t.Count, t.Total.MinorString(), t.Matched.MinorString(), t.SetAside.MinorString()
		v.OpenLineCount, v.OpenLinesMinor = t.OpenCount, t.Open.MinorString()
	}
	for _, t := range records {
		v := side(t)
		v.RecordCount, v.RecordsMinor, v.OpenRecordCount, v.OpenRecordsMinor = t.Count, t.Total.MinorString(), t.OpenCount, t.Open.MinorString()
	}
	out := make([]api.BankTotalView, 0, len(at))
	for _, v := range at {
		out = append(out, *v)
	}
	slices.SortFunc(out, func(a, b api.BankTotalView) int {
		return cmp.Or(cmp.Compare(a.Currency, b.Currency), cmp.Compare(a.Direction, b.Direction))
	})
	return out
}

func lineRecords(records []bs.Movement) []api.BankLineRecordView {
	out := []api.BankLineRecordView{}
	for _, m := range records {
		out = append(out, api.BankLineRecordView{FundRecordID: m.FundRecordID, Side: m.Side, AmountMinor: m.Amount.MinorString()})
	}
	return out
}

func bankRecord(m *postgres.BankMovement, zone *time.Location) api.BankRecordView {
	return api.BankRecordView{FundRecordID: m.FundRecordID, Number: m.Number, Kind: m.Kind, Side: m.Side, Direction: m.Direction,
		Currency: m.Amount.Currency().Code(), MinorUnits: m.Amount.Currency().MinorUnits(), AmountMinor: m.Amount.MinorString(),
		ValueDate: m.Valued.In(zone).Format(time.DateOnly), BankReference: m.Reference, CounterpartyID: m.CounterpartyID}
}

// bankLines states the lines with where each stands: what ended it, or what may have recorded it.
func bankLines(ctx context.Context, exec bentopg.Executor, lines []postgres.BankLine) ([]api.BankLineSummary, error) {
	proposals, err := proposedFor(ctx, exec, lines)
	if err != nil {
		return nil, err
	}
	out := make([]api.BankLineSummary, len(lines))
	for i := range lines {
		l := &lines[i]
		c := l.Statement.Currency
		out[i] = api.BankLineSummary{StatementID: l.Statement.ID, Line: l.No, LineID: l.ID, RowVersion: l.Version, State: l.State,
			BankAccountID: l.Statement.AccountID, Currency: c.Code(), MinorUnits: c.MinorUnits(), BookingDate: api.FormatDate(l.Booked),
			ValueDate: api.FormatDate(l.Value), Direction: l.Direction, AmountMinor: l.Amount.MinorString(), BalanceMinor: minorOrNone(l.Balance),
			BankReference: l.BankReference, OwnerReference: l.OwnerReference, RecordReference: l.RecordReference(), Counterparty: l.CounterpartyName,
			CounterpartyAccountEnd: l.CounterpartyEnd, Text: l.Text, Records: []api.BankLineRecordView{}, Proposals: proposals[l.ID], UpdatedAt: l.UpdatedAt}
		if l.State == bs.LineMatched || l.State == bs.LineSetAside {
			last := l.Decisions[len(l.Decisions)-1]
			out[i].Records, out[i].Category, out[i].Note = lineRecords(last.Records), last.Category, last.By.Reason
		}
	}
	return out, nil
}

// proposedFor finds what may have recorded each open line of lines, by the line's ID (bankstatement.Line.Propose).
func proposedFor(ctx context.Context, exec bentopg.Executor, lines []postgres.BankLine) (map[string][]api.BankProposalView, error) {
	var open []*postgres.BankLine
	var accounts, references, amounts []string
	var from, until time.Time
	for i := range lines {
		l := &lines[i]
		if l.State != bs.LineOpen {
			continue
		}
		if len(open) == 0 || l.Value.Before(from) {
			from = l.Value
		}
		if l.Value.After(until) {
			until = l.Value
		}
		open, accounts = append(open, l), append(accounts, l.Statement.AccountID)
		references, amounts = append(references, l.RecordReference()), append(amounts, l.Amount.MinorString())
	}
	if len(open) == 0 {
		return nil, nil
	}
	// A day of the company begins up to a day away from the same day in UTC.
	found, err := postgres.MovementsLike(ctx, exec, scope(ctx), unique(accounts), unique(references), unique(amounts),
		from.AddDate(0, 0, -bs.ProposalDays-1), until.AddDate(0, 0, bs.ProposalDays+2))
	if err != nil {
		return nil, err
	}
	type way struct {
		account, direction string
		currency           kernel.Currency
	}
	going := map[way][]*postgres.BankMovement{}
	for i := range found {
		m := &found[i]
		k := way{m.AccountID, m.Direction, m.Amount.Currency()}
		going[k] = append(going[k], m)
	}
	out := map[string][]api.BankProposalView{}
	for _, l := range open {
		candidates := going[way{l.Statement.AccountID, l.Direction, l.Statement.Currency}]
		asked := make([]bs.Proposal, len(candidates))
		for i, m := range candidates {
			asked[i] = bs.Proposal{FundRecordID: m.FundRecordID, Amount: m.Amount, ValueDate: l.Statement.Day(m.Valued), Reference: m.Reference}
		}
		for _, p := range l.Propose(asked) {
			i := slices.IndexFunc(candidates, func(m *postgres.BankMovement) bool { return m.FundRecordID == p.FundRecordID })
			out[l.ID] = append(out[l.ID], api.BankProposalView{BankRecordView: bankRecord(candidates[i], l.Statement.Zone), Basis: p.Basis})
		}
	}
	return out, nil
}

func unique(s []string) []string { return slices.Compact(slices.Sorted(slices.Values(s))) }
