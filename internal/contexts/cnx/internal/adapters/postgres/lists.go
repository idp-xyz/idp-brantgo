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

// What the list found of a certificate it could not verify (CertificateListRow.NotIntact).
const (
	// CertificateNoRevision: the certificate has no row of its current revision.
	CertificateNoRevision = "no_revision"
	// CertificateRevisionMismatch: the current revision's stored document does not match its stored hash, or matches
	// it and is another certificate's or another revision's.
	CertificateRevisionMismatch = "revision_mismatch"
	// CertificateUnreadable: the stored document matches its hash and cannot be read as a revision. It was not
	// tampered with; it is not relied on either.
	CertificateUnreadable = "unreadable"
)

// CertificateListRow is one certificate of a list: its row and its current revision when the list verified it.
// NotIntact is empty then, and otherwise says which case it is; Reason is the reason of the rejection a read that
// needs the revision answers (empty when the list verified it, and for an unreadable document, which no rejection
// names).
type CertificateListRow struct {
	*cert.Certificate
	Current   *cert.Revision
	NotIntact string
	Reason    string
}

// reasonOf is the reason a rejection states.
func reasonOf(r *kernel.Rejection) string {
	if len(r.Fields) == 0 {
		return ""
	}
	return r.Fields[0].Reason
}

// currentRevision reads the current revision of c from its stored document and hash (nil: the certificate has no
// row of that revision), or says which case keeps the list from relying on it, with the reason of the rejection a
// read of the revision answers. No content of such a revision is returned.
func currentRevision(c *cert.Certificate, doc, hash *string) (r *cert.Revision, notIntact, reason string) {
	if doc == nil || hash == nil {
		return nil, CertificateNoRevision, reasonOf(kernel.Reject(kernel.CodeReferenceInvalid, "/certificates", "A certificate stands on no revision"))
	}
	r, matches, unreadable := cert.Unseal([]byte(*doc), *hash)
	if unreadable != nil {
		return nil, CertificateUnreadable, ""
	}
	if !matches || r.CertificateID != c.ID || r.Revision != c.CurrentRevision {
		return nil, CertificateRevisionMismatch, reasonOf(kernel.Reject(kernel.CodeReferenceInvalid, "/certificates", "A certificate revision is not intact"))
	}
	return r, "", ""
}

// The bounds of ListCertificates when it reads on past certificates a filter on a revision's member leaves out: it
// reads on certificateBatch rows at a time, whatever the page's size, and stops once it has read certificateWalk rows
// in all — the bound a list that leaves rows out after reading them has everywhere (1,000).
const (
	certificateBatch = 200
	certificateWalk  = 1000
)

// ListCertificates returns the certificates of the scope in (updated_at, certificate_id) descending order (index
// certificate_result_listing), each with its current revision, whose columns the market and the object narrow by
// (the object through certificate_revision_object, 000005) and whose issuer's number is the certificate row's (its
// unique key of kind, issuer and number). It returns up to s.Limit rows.
//
// One certificate that cannot be verified never makes the list unusable: a certificate without its current revision,
// or whose current revision does not match its stored hash or cannot be read, is returned with NotIntact and without
// a revision, and never fails the query — whichever row of the page it is. A certificate that is not intact is kept
// by the filters on its own row (kind, number, search) and by none on what a revision states (market, object kind,
// object ID): its revision's columns are not relied on either.
//
// So that such a row left out does not shorten a page that has more to give, the rows after it are read on, in
// batches of certificateBatch, until the page is full or the list ends — and no further than certificateWalk rows in
// one call (at most 1 + certificateWalk/certificateBatch queries). At that bound the rows kept so far are returned
// with resume, the position the walk reached: the caller's next page starts there, so a page may be short, or
// empty, and still have a next. resume names a certificate the filter left out; the unfiltered list shows the same
// certificate to the same caller, so it tells nothing new. Without a filter on a revision's member nothing is left
// out and one read answers.
func ListCertificates(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f CertificateFilter, s listquery.Sight) (rows []CertificateListRow, resume *kernel.ListCursor, err error) {
	return readOn(s.Limit, certificateBatch, certificateWalk, s.After,
		func(after *kernel.ListCursor, n int) ([]CertificateListRow, error) {
			return certificateRows(ctx, exec, scope, f, listquery.Sight{After: after, Limit: n})
		},
		func(r CertificateListRow) bool { return r.NotIntact == "" || !f.byRevision() },
		func(r CertificateListRow) kernel.ListCursor { return kernel.ListCursor{At: r.UpdatedAt, ID: r.ID} })
}

// readOn reads rows from after with read — first as many as want, then batch at a time — keeping those keep keeps,
// until it has kept want of them (it returns those, and no resume), the list ends (a read returns fewer rows than
// it asked for: no resume), or it has read most rows in all: then it returns the rows kept so far and resume, the
// position of the last row it read. at is a row's position.
func readOn[R any](want, batch, most int, after *kernel.ListCursor, read func(after *kernel.ListCursor, n int) ([]R, error), keep func(R) bool,
	at func(R) kernel.ListCursor) (kept []R, resume *kernel.ListCursor, err error) {
	for n, seen := want, 0; ; n = batch {
		n = min(n, most-seen)
		rows, err := read(after, n)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range rows {
			if keep(r) {
				kept = append(kept, r)
			}
		}
		seen += len(rows)
		if len(rows) > 0 {
			position := at(rows[len(rows)-1])
			after = &position
		}
		switch {
		case len(kept) >= want:
			return kept[:want], nil, nil
		case len(rows) < n:
			return kept, nil, nil
		case seen >= most:
			return kept, after, nil
		}
	}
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
		r, not, reason := currentRevision(c, doc, hash)
		return CertificateListRow{Certificate: c, Current: r, NotIntact: not, Reason: reason}, nil
	})
}
