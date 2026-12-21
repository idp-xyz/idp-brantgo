package application

import (
	"context"
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	"go.idp.xyz/idp-brant/internal/contexts/cnx/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads of declaration cases, document bundles and certificate results (api/lists.go), each an audited
// read under cnx.read. The three objects are company-wide, as their reads by ID are: the page is the company's,
// whatever the caller's data scope. A query that fails validation is refused and audited with its code.

// listed runs the audited list read command: valid is the query's validation, rows asks for the page from the
// position after — one row more than the page holds, to tell whether another follows — with the caller's data scope
// (a list of company-wide objects does not use it), and add takes the rows of the page, in the read's transaction.
// rows may also say where the following page starts although it returned no row more (resume: a read that stopped at
// its bound, ListCertificates). It returns the Next of the page.
func listed[R any](ctx context.Context, s Service, command string, valid error, after string, limit int,
	rows func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) (page []R, resume *kernel.ListCursor, err error),
	cursor func(R) kernel.ListCursor, add func(ctx context.Context, exec bentopg.Executor, page []R) error) (string, error) {
	if valid != nil {
		if rej, ok := kernel.AsRejection(valid); ok {
			if aerr := s.Ledger.AuditRejected(ctx, command, "", rej.Code); aerr != nil {
				return "", errors.Join(valid, aerr)
			}
		}
		return "", valid
	}
	pos, _ := kernel.ListPosition(after, limit) // the validation accepted it
	size := kernel.ListSize(limit)
	next := ""
	err := s.Ledger.Read(ctx, command, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		page, resume, err := rows(ctx, exec, listquery.SightOf(d, pos, size+1))
		if err != nil {
			return err
		}
		next = ""
		switch {
		case len(page) > size:
			page = page[:size]
			next = cursor(page[size-1]).String()
		case resume != nil:
			next = resume.String()
		}
		return add(ctx, exec, page)
	})
	return next, err
}

// ListDeclarations returns a page of the company's declaration cases, most recently changed first
// (declaration_case.list, cnx.read).
func (s Service) ListDeclarations(ctx context.Context, q api.DeclarationListQuery) (api.DeclarationPage, error) {
	out := api.DeclarationPage{}
	f := postgres.DeclarationFilter{Status: q.Status, ShipmentID: q.ShipmentID, ExportLotID: q.ExportLotID, OrderID: q.OrderID, Number: q.Number,
		Search: q.Search}
	f.From, f.Until = q.Period()
	next, err := listed(ctx, s, api.CommandDeclarations, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.DeclarationListRow, *kernel.ListCursor, error) {
			page, err := postgres.ListDeclarations(ctx, exec, scope(ctx), f, sight)
			return page, nil, err
		}, func(r postgres.DeclarationListRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID}
		},
		func(_ context.Context, _ bentopg.Executor, page []postgres.DeclarationListRow) error {
			out.DeclarationCases = []api.DeclarationSummary{}
			for _, c := range page {
				out.DeclarationCases = append(out.DeclarationCases, api.DeclarationSummary{DeclarationID: c.ID, Number: c.Number,
					ExportLotID: c.ExportLotID, Attempt: c.Attempt, ShipmentID: c.ShipmentID, OrderID: c.OrderID, Status: c.Status,
					RowVersion: c.RowVersion, CurrentVersion: c.Version, Mapping: c.Mapping, DeclarationNumber: c.DeclarationNumber,
					ExportedAt: c.ExportedAt, OpenedBy: c.OpenedBy, OpenedAt: c.OpenedAt, UpdatedAt: c.UpdatedAt})
			}
			return nil
		})
	if err != nil {
		return api.DeclarationPage{}, err
	}
	out.Next = next
	return out, nil
}

// ListBundles returns a page of the company's document bundles, most recently changed first (document_bundle.list,
// cnx.read).
func (s Service) ListBundles(ctx context.Context, q api.BundleListQuery) (api.BundlePage, error) {
	out := api.BundlePage{}
	f := postgres.BundleFilter{Status: q.Status, ExportLotID: q.ExportLotID, OrderID: q.OrderID, Search: q.Search}
	f.From, f.Until = q.Period()
	next, err := listed(ctx, s, api.CommandBundles, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.BundleListRow, *kernel.ListCursor, error) {
			page, err := postgres.ListBundles(ctx, exec, scope(ctx), f, sight)
			return page, nil, err
		}, func(r postgres.BundleListRow) kernel.ListCursor { return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID} },
		func(_ context.Context, _ bentopg.Executor, page []postgres.BundleListRow) error {
			out.DocumentBundles = []api.BundleSummary{}
			for _, b := range page {
				out.DocumentBundles = append(out.DocumentBundles, api.BundleSummary{BundleID: b.ID, ExportLotID: b.ExportLotID, OrderID: b.OrderID,
					Status: b.Status, RowVersion: b.RowVersion, Checks: b.Checks, Reconciliations: b.Reconciliations, OpenedBy: b.OpenedBy,
					OpenedAt: b.OpenedAt, UpdatedAt: b.UpdatedAt})
			}
			return nil
		})
	if err != nil {
		return api.BundlePage{}, err
	}
	out.Next = next
	return out, nil
}

// notIntactKinds are the cases of a certificate the list could not verify as the contract names them.
var notIntactKinds = map[string]string{
	postgres.CertificateNoRevision:       api.CertificateNoRevision,
	postgres.CertificateRevisionMismatch: api.CertificateRevisionMismatch,
	postgres.CertificateUnreadable:       api.CertificateUnreadable,
}

// ListCertificates returns a page of the company's certificates, most recently changed first, each as its current
// revision states it with its state now (certificate.list, cnx.read). A certificate whose current revision is missing
// or not intact is an entry that says so, with what its own row holds and nothing of a revision: it never fails the
// page. With a filter on a revision's member the read stops after 1,000 certificates (postgres.ListCertificates): the
// page may then be short and still have a Next.
func (s Service) ListCertificates(ctx context.Context, q api.CertificateListQuery) (api.CertificatePage, error) {
	out := api.CertificatePage{}
	f := postgres.CertificateFilter{Kind: q.Kind, Market: q.Market, ObjectKind: q.ObjectKind, ObjectID: q.ObjectID, Number: q.Number,
		Search: q.Search}
	next, err := listed(ctx, s, api.CommandCertificates, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.CertificateListRow, *kernel.ListCursor, error) {
			return postgres.ListCertificates(ctx, exec, scope(ctx), f, sight)
		}, func(r postgres.CertificateListRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID}
		},
		func(_ context.Context, _ bentopg.Executor, page []postgres.CertificateListRow) error {
			now := kernel.Instant(s.Clock.Now())
			out.Certificates = []api.CertificateSummary{}
			for _, c := range page {
				e := api.CertificateSummary{CertificateID: c.ID, Kind: c.Kind, Number: c.Number, Issuer: c.Issuer,
					CurrentRevision: int64(c.CurrentRevision), RowVersion: c.RowVersion, RegisteredAt: c.RegisteredAt, UpdatedAt: c.UpdatedAt,
					CheckedAt: now}
				if r := c.Current; r != nil {
					e.Intact = true
					e.AgreementCode, e.Number, e.Issuer, e.Market, e.ObjectKind, e.ObjectID = r.AgreementCode, r.Number, r.Issuer, r.Market,
						r.Object.Kind, r.Object.ID
					e.ValidFrom, e.ValidUntil, e.State = r.Validity.From, r.Validity.Until, r.State(now)
				} else {
					e.NotIntactKind, e.NotIntactReason = notIntactKinds[c.NotIntact], c.Reason
				}
				out.Certificates = append(out.Certificates, e)
			}
			return nil
		})
	if err != nil {
		return api.CertificatePage{}, err
	}
	out.Next = next
	return out, nil
}
