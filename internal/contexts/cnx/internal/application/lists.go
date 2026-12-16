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
// position after and add takes the rows of the page. It returns the Next of the page.
func listed[R any](ctx context.Context, s Service, command string, valid error, after string, limit int,
	rows func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]R, error), cursor func(R) kernel.ListCursor,
	add func(page []R)) (string, error) {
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
	err := s.Ledger.Read(ctx, command, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		page, err := rows(ctx, exec, listquery.Sight{After: pos, Limit: size + 1})
		if err != nil {
			return err
		}
		next = ""
		if len(page) > size {
			page = page[:size]
			next = cursor(page[size-1]).String()
		}
		add(page)
		return nil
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
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.DeclarationListRow, error) {
			return postgres.ListDeclarations(ctx, exec, scope(ctx), f, sight)
		}, func(r postgres.DeclarationListRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID}
		},
		func(page []postgres.DeclarationListRow) {
			out.DeclarationCases = []api.DeclarationSummary{}
			for _, c := range page {
				out.DeclarationCases = append(out.DeclarationCases, api.DeclarationSummary{DeclarationID: c.ID, Number: c.Number,
					ExportLotID: c.ExportLotID, Attempt: c.Attempt, ShipmentID: c.ShipmentID, OrderID: c.OrderID, Status: c.Status,
					RowVersion: c.RowVersion, CurrentVersion: c.Version, Mapping: c.Mapping, DeclarationNumber: c.DeclarationNumber,
					ExportedAt: c.ExportedAt, OpenedBy: c.OpenedBy, OpenedAt: c.OpenedAt, UpdatedAt: c.UpdatedAt})
			}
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
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.BundleListRow, error) {
			return postgres.ListBundles(ctx, exec, scope(ctx), f, sight)
		}, func(r postgres.BundleListRow) kernel.ListCursor { return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID} },
		func(page []postgres.BundleListRow) {
			out.DocumentBundles = []api.BundleSummary{}
			for _, b := range page {
				out.DocumentBundles = append(out.DocumentBundles, api.BundleSummary{BundleID: b.ID, ExportLotID: b.ExportLotID, OrderID: b.OrderID,
					Status: b.Status, RowVersion: b.RowVersion, Checks: b.Checks, Reconciliations: b.Reconciliations, OpenedBy: b.OpenedBy,
					OpenedAt: b.OpenedAt, UpdatedAt: b.UpdatedAt})
			}
		})
	if err != nil {
		return api.BundlePage{}, err
	}
	out.Next = next
	return out, nil
}

// ListCertificates returns a page of the company's certificates, most recently changed first, each as its current
// revision states it with its state now (certificate.list, cnx.read).
func (s Service) ListCertificates(ctx context.Context, q api.CertificateListQuery) (api.CertificatePage, error) {
	out := api.CertificatePage{}
	f := postgres.CertificateFilter{Kind: q.Kind, Market: q.Market, ObjectKind: q.ObjectKind, ObjectID: q.ObjectID, Number: q.Number,
		Search: q.Search}
	next, err := listed(ctx, s, api.CommandCertificates, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.CertificateListRow, error) {
			return postgres.ListCertificates(ctx, exec, scope(ctx), f, sight)
		}, func(r postgres.CertificateListRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID}
		},
		func(page []postgres.CertificateListRow) {
			now := kernel.Instant(s.Clock.Now())
			out.Certificates = []api.CertificateSummary{}
			for _, c := range page {
				r := c.Current
				out.Certificates = append(out.Certificates, api.CertificateSummary{CertificateID: c.ID, Kind: c.Kind, AgreementCode: r.AgreementCode,
					Number: r.Number, Issuer: r.Issuer, Market: r.Market, ObjectKind: r.Object.Kind, ObjectID: r.Object.ID,
					ValidFrom: r.Validity.From, ValidUntil: r.Validity.Until, State: r.State(now), CurrentRevision: int64(c.CurrentRevision),
					RowVersion: c.RowVersion, RegisteredAt: c.RegisteredAt, UpdatedAt: c.UpdatedAt, CheckedAt: now})
			}
		})
	if err != nil {
		return api.CertificatePage{}, err
	}
	out.Next = next
	return out, nil
}
