package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	cert "go.idp.xyz/idp-brant/internal/contexts/cnx/internal/domain/certificate"
	dcl "go.idp.xyz/idp-brant/internal/contexts/cnx/internal/domain/declaration"
	db "go.idp.xyz/idp-brant/internal/contexts/cnx/internal/domain/documentbundle"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads of declaration cases, document bundles and certificate results (api/lists.go; indexes of
// migrations/cnx/000012): each returns the rows of the company — these objects are company-wide, as their reads by
// ID are — in (updated_at, ID) descending order, without locks. A filter member narrows when it is set.

func equals(w *listquery.Where, pairs ...[2]string) {
	for _, p := range pairs {
		if p[1] != "" {
			w.Add(p[0] + " = " + w.Arg(p[1]))
		}
	}
}

func within(w *listquery.Where, column string, from, until *time.Time) {
	if from != nil {
		w.Add(column + " >= " + w.Arg(*from))
	}
	if until != nil {
		w.Add(column + " < " + w.Arg(*until))
	}
}

// DeclarationFilter narrows a list of declaration cases; an empty member does not narrow. From and Until bound the
// opening.
type DeclarationFilter struct {
	Status, ShipmentID, ExportLotID, OrderID, Number, Search string
	From, Until                                              *time.Time
}

// DeclarationListRow is one case of a list: its row and when it last changed.
type DeclarationListRow struct {
	*dcl.Case
	UpdatedAt time.Time
}

// ListDeclarations returns the cases of the scope in (updated_at, declaration_id) descending order (index
// declaration_case_listing). The shipment is found through declaration_case_shipment (000004), the export lot
// through the unique key of (export_lot_id, attempt), the order through declaration_case_order (000012), our number
// through declaration_case_number (000011); search matches the ID, our number or customs' declaration number.
func ListDeclarations(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f DeclarationFilter, s listquery.Sight) ([]DeclarationListRow, error) {
	var w listquery.Where
	w.Scope("", scope)
	equals(&w, [2]string{"status", f.Status}, [2]string{"shipment_id", f.ShipmentID}, [2]string{"export_lot_id", f.ExportLotID},
		[2]string{"order_id", f.OrderID}, [2]string{"number", f.Number})
	within(&w, "opened_at", f.From, f.Until)
	if f.Search != "" {
		w.Contains(f.Search, "declaration_id", "number", "declaration_number")
	}
	w.After(s, "updated_at", "declaration_id")
	rows, err := exec.Query(ctx, `SELECT `+declarationColumns+`, updated_at FROM brant_cnx.declaration_case WHERE `+w.SQL()+`
		ORDER BY updated_at DESC, declaration_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (DeclarationListRow, error) {
		var updated time.Time
		c, err := scanDeclaration(appended{row, []any{&updated}})
		return DeclarationListRow{Case: c, UpdatedAt: kernel.Instant(updated)}, err
	})
}

// appended scans a row that holds more columns after those a scan function reads.
type appended struct {
	row  pgx.Row
	more []any
}

func (a appended) Scan(dest ...any) error { return a.row.Scan(append(dest, a.more...)...) }

// BundleFilter narrows a list of document bundles; an empty member does not narrow. From and Until bound the
// opening.
type BundleFilter struct {
	Status, ExportLotID, OrderID, Search string
	From, Until                          *time.Time
}

// BundleListRow is one bundle of a list: its row and when it last changed.
type BundleListRow struct {
	*db.Bundle
	UpdatedAt time.Time
}

// ListBundles returns the bundles of the scope in (updated_at, bundle_id) descending order (index
// document_bundle_listing). The export lot is found through its unique key (000004), the order through
// document_bundle_order (000012); search matches the ID or the export lot.
func ListBundles(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f BundleFilter, s listquery.Sight) ([]BundleListRow, error) {
	var w listquery.Where
	w.Scope("", scope)
	equals(&w, [2]string{"status", f.Status}, [2]string{"export_lot_id", f.ExportLotID}, [2]string{"order_id", f.OrderID})
	within(&w, "opened_at", f.From, f.Until)
	if f.Search != "" {
		w.Contains(f.Search, "bundle_id", "export_lot_id")
	}
	w.After(s, "updated_at", "bundle_id")
	rows, err := exec.Query(ctx, `SELECT `+bundleColumns+`, updated_at FROM brant_cnx.document_bundle WHERE `+w.SQL()+`
		ORDER BY updated_at DESC, bundle_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (BundleListRow, error) {
		var updated time.Time
		b, err := scanBundle(appended{row, []any{&updated}})
		return BundleListRow{Bundle: b, UpdatedAt: kernel.Instant(updated)}, err
	})
}

// CertificateFilter narrows a list of certificates; an empty member does not narrow. Kind, Number and Search are of
// the certificate's own row; Market, ObjectKind and ObjectID of what its current revision states.
type CertificateFilter struct {
	Kind, Market, ObjectKind, ObjectID, Number, Search string
}

// byRevision reports whether f narrows by what a revision states.
func (f CertificateFilter) byRevision() bool {
	return f.Market != "" || f.ObjectKind != "" || f.ObjectID != ""
}

// CertificateListRow is one certificate of a list: its row and its current revision when that revision is there and
// intact. NotIntact is why it is not — the rejection a read that needs the revision would answer — and nil when
// Current is set.
type CertificateListRow struct {
	*cert.Certificate
	Current   *cert.Revision
	NotIntact *kernel.Rejection
}

// currentRevision reads the current revision of c from its stored document and hash (nil: the certificate has no
// row of that revision), or says why it cannot be relied on. No other content of such a revision is returned.
func currentRevision(c *cert.Certificate, doc, hash *string) (*cert.Revision, *kernel.Rejection) {
	if doc == nil || hash == nil {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/certificates", "A certificate stands on no revision")
	}
	r, ok, err := cert.Unseal([]byte(*doc), *hash)
	if err != nil || !ok || r.CertificateID != c.ID || r.Revision != c.CurrentRevision {
		return nil, kernel.Reject(kernel.CodeReferenceInvalid, "/certificates", "A certificate revision is not intact")
	}
	return r, nil
}

// ListCertificates returns the certificates of the scope in (updated_at, certificate_id) descending order (index
// certificate_result_listing), each with its current revision, whose columns the market and the object narrow by
// (the object through certificate_revision_object, 000005) and whose issuer's number is the certificate row's (its
// unique key of kind, issuer and number).
//
// One certificate that cannot be verified never makes the list unusable: a certificate without its current revision,
// or whose current revision does not match its stored hash, is returned with NotIntact and without a revision, and
// never fails the query — whichever row of the page it is. A certificate that is not intact is kept by the filters on
// its own row (kind, number, search) and by none on what a revision states (market, object kind, object ID): its
// revision's columns are not relied on either. So that such a row left out does not shorten a page that has more
// to give, the rows after it are read until the page is full or the list ends.
func ListCertificates(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f CertificateFilter, s listquery.Sight) ([]CertificateListRow, error) {
	var out []CertificateListRow
	for {
		page, err := certificateRows(ctx, exec, scope, f, s)
		if err != nil {
			return nil, err
		}
		for _, r := range page {
			if r.NotIntact == nil || !f.byRevision() {
				out = append(out, r)
			}
		}
		if len(out) >= s.Limit || len(page) < s.Limit {
			break
		}
		last := page[len(page)-1]
		s.After = &kernel.ListCursor{At: last.UpdatedAt, ID: last.ID}
	}
	if len(out) > s.Limit {
		out = out[:s.Limit]
	}
	return out, nil
}

// certificateRows is one read of ListCertificates: up to s.Limit certificates after s.After that the filter's columns
// keep, each judged by currentRevision.
func certificateRows(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f CertificateFilter, s listquery.Sight) ([]CertificateListRow, error) {
	var w listquery.Where
	w.Scope("c", scope)
	equals(&w, [2]string{"c.kind", f.Kind}, [2]string{"r.market", f.Market}, [2]string{"r.object_kind", f.ObjectKind},
		[2]string{"r.object_id", f.ObjectID}, [2]string{"c.number", f.Number})
	if f.Search != "" {
		w.Contains(f.Search, "c.certificate_id", "c.number", "c.issuer")
	}
	w.After(s, "c.updated_at", "c.certificate_id")
	rows, err := exec.Query(ctx, `SELECT c.certificate_id, c.kind, c.issuer, c.number, c.current_revision, c.row_version, c.registered_by_kind,
		c.registered_by_id, c.authority_epoch, c.registered_at, c.updated_at, r.document, r.document_sha256
		FROM brant_cnx.certificate_result c
		LEFT JOIN brant_cnx.certificate_revision r ON r.tenant_id = c.tenant_id AND r.company_id = c.company_id
			AND r.certificate_id = c.certificate_id AND r.revision = c.current_revision
		WHERE `+w.SQL()+` ORDER BY c.updated_at DESC, c.certificate_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (CertificateListRow, error) {
		var doc, hash *string
		c, err := scanCertificate(appended{row, []any{&doc, &hash}})
		if err != nil {
			return CertificateListRow{}, err
		}
		r, not := currentRevision(c, doc, hash)
		return CertificateListRow{Certificate: c, Current: r, NotIntact: not}, nil
	})
}
