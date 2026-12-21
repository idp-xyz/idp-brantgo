package application

import (
	"context"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	"go.idp.xyz/idp-brant/internal/contexts/cnx/internal/adapters/postgres"
	el "go.idp.xyz/idp-brant/internal/contexts/cnx/internal/domain/exportlicense"
	tr "go.idp.xyz/idp-brant/internal/contexts/cnx/internal/domain/taxrefund"
	tcc "go.idp.xyz/idp-brant/internal/contexts/cnx/internal/domain/tradecompliancecheck"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads of the pages 贸易合规, 出口许可 and 退税与进项发票 (api/lists_compliance_tax.go), each an audited read
// under cnx.read. A check is listed to the callers whose data scope sees its owner, as trade_compliance.get shows it;
// licences, purchase invoices, tax refund cases and opening items are company-wide, as their reads by ID are. A query
// that fails validation is refused and audited with its code.

// ListChecks returns a page of the trade compliance checks the caller sees, most recently changed first, each with
// its state now as TradeComplianceGuard v1 decides it (trade_compliance.list, cnx.read).
func (s Service) ListChecks(ctx context.Context, q api.CheckListQuery) (api.CheckPage, error) {
	out := api.CheckPage{}
	f := postgres.CheckFilter{Status: q.Status, Outcome: q.Outcome, OrderID: q.OrderID, RegulationID: q.RegulationID, ListCode: q.ListCode,
		Search: q.Search}
	f.From, f.Until = q.Period()
	next, err := listed(ctx, s, api.CommandChecks, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.CheckListRow, *kernel.ListCursor, error) {
			page, err := postgres.ListChecks(ctx, exec, scope(ctx), f, sight)
			return page, nil, err
		}, func(r postgres.CheckListRow) kernel.ListCursor { return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID} },
		func(ctx context.Context, exec bentopg.Executor, page []postgres.CheckListRow) error {
			now := kernel.Instant(s.Clock.Now())
			bindings := make([]tcc.Binding, 0, len(page))
			for _, r := range page {
				bindings = append(bindings, r.Binding)
			}
			states, err := postgres.StatesOf(ctx, exec, bindings, now)
			if err != nil {
				return err
			}
			out.Checks = []api.CheckEntry{}
			for i, r := range page {
				out.Checks = append(out.Checks, checkEntry(r, states[i], now))
			}
			return nil
		})
	if err != nil {
		return api.CheckPage{}, err
	}
	out.Next = next
	return out, nil
}

func checkEntry(r postgres.CheckListRow, state postgres.State, now time.Time) api.CheckEntry {
	c := r.Check
	e := api.CheckEntry{CheckID: c.ID, OrderID: c.Binding.OrderID, OrderRevision: c.Binding.OrderRevision, OrderHash: c.Binding.OrderHash,
		Status: string(c.Status), State: state.Status, Reason: state.Reason, RowVersion: c.RowVersion, CurrentEvaluationID: c.Evaluation,
		CurrentDecisionID: c.Decision, PreviousCheckID: c.Previous, Reopenings: r.Reopenings, OpenedBy: c.OpenedBy, OpenedAt: c.OpenedAt,
		UpdatedAt: r.UpdatedAt, CheckedAt: now}
	if ev := r.Evaluation; ev != nil {
		e.Evaluation = &api.CheckEntryEvaluation{EvaluationID: ev.ID, Seq: ev.Seq, Outcome: ev.Outcome, RegulationID: ev.Regulation.ID,
			RegulationRevision: ev.Regulation.Revision, ProgrammeLists: []api.ProgrammeView{}, EvaluatedBy: ev.By, EvaluatedAt: ev.At,
			ValidUntil: ev.ValidUntil}
		for _, l := range ev.Lists {
			e.Evaluation.ProgrammeLists = append(e.Evaluation.ProgrammeLists, api.ProgrammeView{Code: l.ListCode, Jurisdiction: l.Jurisdiction,
				Version: l.Version, ContentHash: l.ContentHash})
		}
	}
	if d := r.Decision; d != nil {
		e.Decision = &api.CheckEntryDecision{DecisionID: d.ID, EvaluationID: d.EvaluationID, Conclusion: d.Conclusion,
			LicenseRequired: d.LicenseRequired, ValidUntil: d.ValidUntil, DecidedBy: d.By, DecidedAt: d.At}
	}
	if x := r.LastReopening; x != nil {
		e.LastReopening = &api.CheckEntryReopening{ReopeningID: x.ID, Cause: x.Cause, ReopenedBy: x.By, ReopenedAt: x.At}
	}
	return e
}

// ListLicenses returns a page of the company's export licences, most recently changed first, each with its state and
// its usage now as export_license.get derives them (export_license.list, cnx.read). The state a query names and the
// state an entry states are judged at the same instant.
func (s Service) ListLicenses(ctx context.Context, q api.LicenseListQuery) (api.LicensePage, error) {
	out := api.LicensePage{}
	now := kernel.Instant(s.Clock.Now())
	f := postgres.LicenseFilter{State: q.State, Number: q.Number, Destination: q.Destination, ShipmentID: q.ShipmentID, Search: q.Search, At: now}
	f.From, f.Until = q.Period()
	next, err := listed(ctx, s, api.CommandLicenses, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.LicenseListRow, *kernel.ListCursor, error) {
			page, err := postgres.ListLicenses(ctx, exec, scope(ctx), f, sight)
			return page, nil, err
		}, func(r postgres.LicenseListRow) kernel.ListCursor { return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID} },
		func(ctx context.Context, exec bentopg.Executor, page []postgres.LicenseListRow) error {
			licences := make([]*el.License, 0, len(page))
			for _, r := range page {
				licences = append(licences, r.License)
			}
			allocations, err := postgres.AllocationsOf(ctx, exec, scope(ctx), licences)
			if err != nil {
				return err
			}
			out.Licenses = []api.LicenseEntry{}
			for _, r := range page {
				l := r.License
				usage, err := usageView(l, allocations[l.ID])
				if err != nil {
					return err
				}
				out.Licenses = append(out.Licenses, api.LicenseEntry{LicenseID: l.ID, LicenseNumber: l.Number, Issuer: l.Issuer, Holder: l.Holder,
					Goods: goodsView(l.Goods), Destination: l.Destination, EndUserID: l.EndUserPartyID, EndUserName: l.EndUserName,
					ValidFrom: l.Validity.From, ValidUntil: l.Validity.Until, UsageMode: l.UsageMode, CustomsOffice: l.CustomsOffice,
					Currency: api.LicenseCurrencyView{ID: l.Currency.ConfigID, Revision: l.Currency.Revision, Code: l.Currency.Code,
						MinorUnits: l.Currency.MinorUnits},
					Status: el.Registered, State: l.State(now), RowVersion: l.RowVersion, Usage: usage, Allocations: r.Allocations,
					RegisteredBy: l.RegisteredBy, RegisteredAt: l.RegisteredAt, UpdatedAt: r.UpdatedAt, CheckedAt: now})
			}
			return nil
		})
	if err != nil {
		return api.LicensePage{}, err
	}
	out.Next = next
	return out, nil
}

// ListInvoices returns a page of the company's purchase invoices, most recently changed first, each with what its
// facts state — the verified ones once verified, the candidate before (purchase_invoice.list, cnx.read).
func (s Service) ListInvoices(ctx context.Context, q api.InvoiceListQuery) (api.InvoicePage, error) {
	out := api.InvoicePage{}
	f := postgres.InvoiceFilter{Status: q.Status, Kind: q.Kind, Colour: q.Colour, SupplierID: q.SupplierID, Number: q.Number,
		CommitmentID: q.CommitmentID, From: q.From, Until: q.Until, Search: q.Search}
	next, err := listed(ctx, s, api.CommandInvoices, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.InvoiceListRow, *kernel.ListCursor, error) {
			page, err := postgres.ListInvoices(ctx, exec, scope(ctx), f, sight)
			return page, nil, err
		}, func(r postgres.InvoiceListRow) kernel.ListCursor { return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID} },
		func(_ context.Context, _ bentopg.Executor, page []postgres.InvoiceListRow) error {
			out.PurchaseInvoices = []api.InvoiceEntry{}
			for _, r := range page {
				i, facts := r.Invoice, r.Facts()
				out.PurchaseInvoices = append(out.PurchaseInvoices, api.InvoiceEntry{PurchaseInvoiceID: i.ID, Status: i.Status,
					Verified: i.Verified != nil, Kind: facts.Kind, Colour: facts.Colour, Number: facts.Number, IssuedOn: facts.IssuedOn,
					Supplier:     api.InvoiceParty{PartyID: facts.Supplier.PartyID, Name: facts.Supplier.Name, TaxID: facts.Supplier.TaxID},
					CurrencyCode: facts.Currency.Code, MinorUnits: facts.Currency.MinorUnits, NetTotal: facts.NetTotal, TaxTotal: facts.TaxTotal,
					GrossTotal: facts.GrossTotal, Lines: len(facts.Lines), CommitmentIDs: r.CommitmentIDs, ReversesInvoiceID: i.RedOfID,
					ReversedByID: i.ReversedBy, RowVersion: i.RowVersion, ImportedBy: i.ImportedBy, ImportedAt: i.ImportedAt, Decision: i.Decision,
					DecidedBy: i.DecidedBy, DecidedAt: i.DecidedAt, UpdatedAt: r.UpdatedAt})
			}
			return nil
		})
	if err != nil {
		return api.InvoicePage{}, err
	}
	out.Next = next
	return out, nil
}

// ListTaxCases returns a page of the company's tax refund cases, most recently changed first, each with the amounts
// its results state, stage by stage, as tax_refund_case.get lays them side by side (tax_refund_case.list, cnx.read).
func (s Service) ListTaxCases(ctx context.Context, q api.TaxCaseListQuery) (api.TaxCasePage, error) {
	out := api.TaxCasePage{}
	f := postgres.TaxCaseFilter{Status: q.Status, ExportLotID: q.ExportLotID, OrderID: q.OrderID, TaxPeriod: q.TaxPeriod, Search: q.Search}
	f.From, f.Until = q.Period()
	next, err := listed(ctx, s, api.CommandTaxCases, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.TaxCaseListRow, *kernel.ListCursor, error) {
			page, err := postgres.ListTaxCases(ctx, exec, scope(ctx), f, sight)
			return page, nil, err
		}, func(r postgres.TaxCaseListRow) kernel.ListCursor { return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID} },
		func(ctx context.Context, exec bentopg.Executor, page []postgres.TaxCaseListRow) error {
			ids := make([]string, 0, len(page))
			for _, r := range page {
				ids = append(ids, r.ID)
			}
			results, err := postgres.TaxResultsOf(ctx, exec, scope(ctx), ids)
			if err != nil {
				return err
			}
			out.TaxRefundCases = []api.TaxCaseEntry{}
			for _, r := range page {
				c := r.Case
				a := tr.AmountsOf(results[c.ID])
				e := api.TaxCaseEntry{CaseID: c.ID, ExportLotID: c.ExportLotID, Attempt: c.Attempt, OrderID: c.OrderID, ExportedAt: c.ExportedAt,
					Opening: c.Opening, PolicyID: c.Policy.PolicyID, PolicyRevision: c.Policy.Revision, RefundMethod: c.Policy.RefundMethod,
					Status: c.Status, RowVersion: c.RowVersion, Amounts: api.TaxCaseStageAmounts{CurrencyCode: a.Currency, MinorUnits: minorUnits(a.Currency, a.MinorUnits),
						ExpectedMinor: minorText(a.Expected), PlannedMinor: minorText(a.Planned), ApprovedMinor: minorText(a.Approved),
						OffsetMinor: minorText(a.Offset), ReceivedMinor: minorText(a.Received)},
					Allocations: r.Allocations, OpenedBy: c.OpenedBy, OpenedAt: c.OpenedAt, UpdatedAt: r.UpdatedAt}
				for _, x := range results[c.ID] {
					if x.Stage == tr.Planned {
						e.TaxPeriod = x.TaxPeriod
					}
				}
				out.TaxRefundCases = append(out.TaxRefundCases, e)
			}
			return nil
		})
	if err != nil {
		return api.TaxCasePage{}, err
	}
	out.Next = next
	return out, nil
}

// ListTaxOpenings returns a page of the company's opening refund material, most recently recorded first, each item as
// tax_opening.get shows it now (tax_opening.list, cnx.read).
func (s Service) ListTaxOpenings(ctx context.Context, q api.TaxOpeningListQuery) (api.TaxOpeningPage, error) {
	out := api.TaxOpeningPage{}
	f := postgres.TaxOpeningFilter{Kind: q.Kind, PurchaseInvoiceID: q.PurchaseInvoiceID, CaseID: q.CaseID, SourceDocument: q.SourceDocument,
		Search: q.Search}
	if q.Validate() == nil {
		f.CutoffAt = q.Cutoff()
	}
	next, err := listed(ctx, s, api.CommandTaxOpenings, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]*tr.Opening, *kernel.ListCursor, error) {
			page, err := postgres.ListTaxOpenings(ctx, exec, scope(ctx), f, sight)
			return page, nil, err
		}, func(o *tr.Opening) kernel.ListCursor { return kernel.ListCursor{At: o.At, ID: o.ID} },
		func(ctx context.Context, exec bentopg.Executor, page []*tr.Opening) error {
			now := kernel.Instant(s.Clock.Now())
			f, err := readOpeningFacts(ctx, exec, page)
			if err != nil {
				return err
			}
			out.TaxOpenings = []api.TaxOpeningView{}
			for _, o := range page {
				out.TaxOpenings = append(out.TaxOpenings, taxOpeningView(o, f, now))
			}
			return nil
		})
	if err != nil {
		return api.TaxOpeningPage{}, err
	}
	out.Next = next
	return out, nil
}
