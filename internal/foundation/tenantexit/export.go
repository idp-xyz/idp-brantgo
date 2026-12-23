package tenantexit

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// An export is a directory:
//
//	README.txt                 what is in it and how to read it, for whoever receives it
//	manifest.json              when and from what it was made, the rows and SHA-256 of every table
//	schema.json                the columns, types and keys of every table and what they mean
//	tables/<schema.table>.csv  the rows: one file per table, also when there are none
//	files/index.csv            every document with its object, number, name and SHA-256
//	files/<company>/<table>/   the documents in their original bytes
//	SHA256SUMS                 every file above, for sha256sum -c
//
// The SHA-256 of manifest.json stands for the whole export: the manifest holds the sum of every file but the documents,
// and files/index.csv holds theirs. manifest.json and SHA256SUMS are written last, so an export that broke off has none.
const (
	exportFormat = "idp-brant-tenant-export/1"
	readmeFile   = "README.txt"
	manifestFile = "manifest.json"
	schemaFile   = "schema.json"
	indexFile    = "files/index.csv"
	sumsFile     = "SHA256SUMS"
)

// bom marks the CSV files and README.txt as UTF-8: without it a Chinese Excel, and an older Notepad, read them as GBK.
const bom = "\ufeff"

var indexHeader = []string{"path", "sha256", "bytes", "company_id", "table", "key", "number", "file_name", "media_type"}

// Manifest is manifest.json.
type Manifest struct {
	Format      string            `json:"format"`
	Tenant      string            `json:"tenant"`
	Companies   []string          `json:"companies"`
	Whole       bool              `json:"whole_tenant"` // false: one company of it
	TenantState string            `json:"tenant_state"` // open, closing or closed
	ExportedAt  time.Time         `json:"exported_at"`
	Snapshot    string            `json:"snapshot"` // the PostgreSQL snapshot every file was read in
	Server      string            `json:"server"`
	Tables      []TableFile       `json:"tables"`
	Documents   Documents         `json:"documents"`
	Schema      FileSum           `json:"schema"`
	Readme      FileSum           `json:"readme"`
	NotExported map[string]string `json:"not_exported"`
	Migrations  []Migration       `json:"migrations"`
}

// FileSum is a file of an export.
type FileSum struct {
	File   string `json:"file"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// TableFile is the CSV file of a table.
type TableFile struct {
	Table string `json:"table"`
	FileSum
	Rows    int64    `json:"rows"`
	Columns []string `json:"columns"`
	// FileColumns are the columns that hold documents: their cells are paths.
	FileColumns []string `json:"file_columns,omitempty"`
}

// Documents is files/index.csv and how much it lists.
type Documents struct {
	FileSum
	Count int64 `json:"count"`
	Total int64 `json:"total_bytes"`
}

// Migration is a migration the exported database had applied.
type Migration struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

// ExportRequest says what is exported and where to.
type ExportRequest struct {
	Tenant  string
	Company string // empty: the whole tenant
	Dir     string // a new or an empty directory
}

// Export writes everything the database holds of a tenant, or of one of its companies, into a directory. It reads one
// snapshot and changes nothing, and the tenant may be open. It returns the manifest and its SHA-256.
func (x *Exit) Export(ctx context.Context, r ExportRequest) (*Manifest, string, error) {
	if err := x.hold(ctx, r.Tenant, true); err != nil {
		return nil, "", err
	}
	rec, err := x.Status(ctx, r.Tenant)
	if err != nil {
		return nil, "", err
	}
	if rec.state() == Erasing {
		return nil, "", fmt.Errorf("%s is being erased, what is left of it is no export", r.Tenant)
	}
	all, _, err := tables(ctx, x.conn)
	if err != nil {
		return nil, "", err
	}
	spread, err := x.spread(ctx, all, r.Tenant)
	if err != nil {
		return nil, "", err
	}
	m := &Manifest{Format: exportFormat, Tenant: r.Tenant, Companies: union(spread), Whole: r.Company == "", TenantState: rec.state()}
	switch {
	case len(m.Companies) == 0:
		return nil, "", fmt.Errorf("this database has no tenant %s", r.Tenant)
	case r.Company != "" && !slices.Contains(m.Companies, r.Company):
		return nil, "", fmt.Errorf("%s has no company %s, it has %s", r.Tenant, r.Company, strings.Join(m.Companies, ", "))
	case r.Company != "":
		m.Companies = []string{r.Company}
	}
	if err = newDirectory(r.Dir); err != nil {
		return nil, "", err
	}
	list, err := os.OpenFile(filepath.Join(r.Dir, sumsFile), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, "", err
	}
	defer list.Close()
	sums := bufio.NewWriter(list)
	out := sink{dir: r.Dir, sums: sums}
	if err = x.snapshot(ctx, func(tx pgx.Tx, all []table, others []string) error {
		if err := tx.QueryRow(ctx, `SELECT now(), pg_current_snapshot()::text, version()`).Scan(&m.ExportedAt, &m.Snapshot, &m.Server); err != nil {
			return err
		}
		m.ExportedAt = m.ExportedAt.UTC()
		rows, err := tx.Query(ctx, `SELECT id, sha256 FROM brant_migrations.applied ORDER BY id COLLATE "C"`)
		if err != nil {
			return err
		}
		if m.Migrations, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Migration]); err != nil {
			return err
		}
		m.NotExported = notExported(all, others)
		if m.Tables, m.Documents, err = x.dump(ctx, tx, out, all, m.Tenant, m.Companies); err != nil {
			return err
		}
		if m.Schema, err = out.writeJSON(schemaFile, schemaOf(all)); err != nil {
			return err
		}
		m.Readme, err = out.write(readmeFile, func(w io.Writer) error { return readme(w, m) })
		return err
	}); err != nil {
		return nil, "", err
	}
	manifest, err := out.writeJSON(manifestFile, m)
	if err != nil {
		return nil, "", err
	}
	return m, manifest.SHA256, errors.Join(sums.Flush(), list.Close())
}

func newDirectory(dir string) error {
	if dir == "" {
		return errors.New("-out must name the directory of the export")
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return os.MkdirAll(dir, 0o700)
	}
	if err == nil && len(entries) > 0 {
		err = fmt.Errorf("%s is not empty: an export needs a directory of its own", dir)
	}
	return err
}

// snapshot runs fn in one read-only transaction that sees one state of the database. Like pg_dump it locks the tables
// against a change of their columns before the snapshot is taken; when a migration was quicker it starts again.
func (x *Exit) snapshot(ctx context.Context, fn func(tx pgx.Tx, all []table, others []string) error) error {
	changed := errors.New("the tables changed while the export began")
	for try := 1; ; try++ {
		before, _, err := tables(ctx, x.conn)
		if err != nil {
			return err
		}
		names := make([]string, len(before))
		for i, t := range before {
			names[i] = t.sql()
		}
		begun := false
		err = pgx.BeginTxFunc(ctx, x.conn, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `LOCK TABLE `+strings.Join(names, ", ")+` IN ACCESS SHARE MODE`); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `SELECT set_config('timezone', 'UTC', true), set_config('datestyle', 'ISO, YMD', true)`); err != nil {
				return err
			}
			all, others, err := tables(ctx, tx)
			if err != nil {
				return err
			}
			if !slices.EqualFunc(before, all, func(a, b table) bool { return a.Name == b.Name }) {
				return changed
			}
			begun = true
			return fn(tx, all, others)
		})
		if begun || err == nil || try == 10 || (!errors.Is(err, changed) && sqlState(err) != "42P01" && sqlState(err) != "3F000") {
			return err
		}
	}
}

// sink takes the files of an export. Without a directory it only adds up (Compare).
type sink struct {
	dir  string
	sums io.Writer // the lines of SHA256SUMS
}

type counter struct{ n int64 }

func (c *counter) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

// write makes the file name of what fill writes.
func (s sink) write(name string, fill func(io.Writer) error) (FileSum, error) {
	sum, size := sha256.New(), &counter{}
	to := io.MultiWriter(sum, size)
	var file *os.File
	if s.dir != "" {
		path := filepath.Join(s.dir, filepath.FromSlash(name))
		err := os.MkdirAll(filepath.Dir(path), 0o700)
		if err == nil {
			file, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		}
		if err != nil {
			return FileSum{}, err
		}
		defer file.Close()
		to = io.MultiWriter(sum, size, file)
	}
	buf := bufio.NewWriterSize(to, 1<<16)
	err := fill(buf)
	if err == nil {
		err = buf.Flush()
	}
	if err == nil && file != nil {
		err = file.Close()
	}
	if err != nil {
		return FileSum{}, fmt.Errorf("%s: %w", name, err)
	}
	f := FileSum{File: name, Bytes: size.n, SHA256: hex.EncodeToString(sum.Sum(nil))}
	_, err = s.sums.Write(f.line())
	return f, err
}

// line is the file's line of SHA256SUMS.
func (f FileSum) line() []byte { return fmt.Appendf(nil, "%s  %s\n", f.SHA256, f.File) }

func (s sink) writeJSON(name string, v any) (FileSum, error) {
	return s.write(name, func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	})
}

// dump writes every table of the companies and then its documents, one row at a time: what it holds in memory is one row,
// or one document.
func (x *Exit) dump(ctx context.Context, tx pgx.Tx, out sink, all []table, tenant string, companies []string) (files []TableFile, docs Documents, err error) {
	docs.FileSum, err = out.write(indexFile, func(w io.Writer) error {
		if _, err := io.WriteString(w, bom); err != nil {
			return err
		}
		index := csv.NewWriter(w)
		if err := index.Write(indexHeader); err != nil {
			return err
		}
		for _, t := range all {
			f, err := x.dumpRows(ctx, tx, out, t, tenant, companies)
			if err != nil {
				return err
			}
			files = append(files, f)
			for _, column := range f.FileColumns {
				for _, company := range companies {
					n, size, err := x.dumpDocuments(ctx, tx, out, index, t, all, column, scopeOf(tenant, company))
					if err != nil {
						return err
					}
					docs.Count += n
					docs.Total += size
				}
			}
			if f.Rows > 0 && out.dir != "" {
				x.say("%s: %d rows", t.Name, f.Rows)
			}
		}
		index.Flush()
		return index.Error()
	})
	return files, docs, err
}

// dumpRows writes the CSV file of t: PostgreSQL's own CSV, in which NULL is an empty cell and an empty text is "". The
// companies follow one another in the order of their IDs, the rows of each in the order of the primary key.
func (x *Exit) dumpRows(ctx context.Context, tx pgx.Tx, out sink, t table, tenant string, companies []string) (TableFile, error) {
	f := TableFile{Table: t.Name}
	for _, c := range t.Columns {
		if c.LeftOut != "" {
			continue
		}
		f.Columns = append(f.Columns, c.Name)
		if c.Type == "bytea" {
			f.FileColumns = append(f.FileColumns, c.Name)
		}
	}
	var err error
	f.FileSum, err = out.write("tables/"+t.Name+".csv", func(w io.Writer) error {
		if _, err := io.WriteString(w, bom); err != nil {
			return err
		}
		for i, company := range companies {
			scope := scopeOf(tenant, company)
			if err := enter(ctx, tx, scope); err != nil {
				return err
			}
			cells := make([]string, len(f.Columns))
			for i, name := range f.Columns {
				if cells[i] = "t." + quote(name); slices.Contains(f.FileColumns, name) {
					cells[i] = "CASE WHEN t." + quote(name) + " IS NOT NULL THEN " + t.path(name, scope) + " END AS " + quote(name)
				}
			}
			tag, err := tx.Conn().PgConn().CopyTo(ctx, w, fmt.Sprintf(`COPY (SELECT %s FROM %s t WHERE %s ORDER BY %s) TO STDOUT WITH (FORMAT csv, HEADER %t)`,
				strings.Join(cells, ", "), t.sql(), t.rows(scope), t.order(), i == 0))
			if err != nil {
				return err
			}
			f.Rows += tag.RowsAffected()
		}
		return nil
	})
	return f, err
}

// dumpDocuments writes the documents a column of t holds for one company, and their lines of the index, in the order of
// the rows of the CSV file.
func (x *Exit) dumpDocuments(ctx context.Context, tx pgx.Tx, out sink, index *csv.Writer, t table, all []table, column string, scope kernel.Scope) (count, total int64, err error) {
	if err = enter(ctx, tx, scope); err != nil {
		return 0, 0, err
	}
	key := make([]string, 0, len(t.Key))
	for _, k := range t.Key {
		if k != "tenant_id" && k != "company_id" {
			key = append(key, "'"+k+"=' || t."+quote(k))
		}
	}
	rows, err := tx.Query(ctx, fmt.Sprintf(`SELECT %s, t.%s, concat_ws(' ', %s), coalesce(%s, ''), coalesce(%s, ''), coalesce(%s, '')
		FROM %s t WHERE %s AND t.%s IS NOT NULL ORDER BY %s`, t.path(column, scope), quote(column), strings.Join(key, ", "), t.number(all),
		t.cell("file_name"), t.cell("mime_type", "media_type"), t.sql(), t.rows(scope), quote(column), t.order()))
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var path, key, number, name, media string
		var content []byte
		if err = rows.Scan(&path, &content, &key, &number, &name, &media); err != nil {
			return 0, 0, err
		}
		f, err := out.write(path, func(w io.Writer) error {
			_, err := w.Write(content)
			return err
		})
		if err != nil {
			return 0, 0, err
		}
		if err = index.Write([]string{path, f.SHA256, strconv.FormatInt(f.Bytes, 10), string(scope.Company), t.Name, key, number, name, media}); err != nil {
			return 0, 0, err
		}
		count++
		total += f.Bytes
	}
	return count, total, rows.Err()
}

// unnamed are the extensions of documents that are stored without a file name.
var unnamed = map[string]string{"brant_evd.mail_message_raw": ".eml"}

// path is the path of the document in a column of t: the company, the table and the document's own file name, without what
// a file system or a reader of names could misunderstand, and 16 digits of the SHA-256 of the row's key, which tell
// documents of the same name apart, also where names that differ in case only are one.
func (t table) path(column string, scope kernel.Scope) string {
	name, extension := "'"+strings.TrimPrefix(t.Name, t.schema()+".")+"'", "'"+unnamed[t.Name]+"'"
	if t.has("file_name") {
		name = `regexp_replace(t.file_name, '\.[A-Za-z0-9]{1,10}$', '')`
		extension = `coalesce(substring(t.file_name from '\.[A-Za-z0-9]{1,10}$'), '')`
	}
	key := []string{"'" + string(scope.Company) + "'", "'" + column + "'"}
	for _, k := range t.Key {
		key = append(key, "t."+quote(k)+"::text")
	}
	const unsafe = `[\x01-\x1f\x7f-\x9f<>:"/\\|?*\u200b-\u200f\u2028-\u202e\u2060-\u2069\ufeff]`
	return fmt.Sprintf(`'files/%s/%s/' || left(regexp_replace(%s, '%s', '_', 'g'), 60) || '~' || left(encode(sha256(convert_to(concat_ws('|', %s), 'UTF8')), 'hex'), 16) || %s`,
		strings.ReplaceAll(string(scope.Company), ":", "_"), t.Name, name, unsafe, strings.Join(key, ", "), extension)
}

// cell is the first of the named columns that t has, or NULL.
func (t table) cell(names ...string) string {
	for _, name := range names {
		if t.has(name) {
			return "t." + quote(name) + "::text"
		}
	}
	return "NULL"
}

// number is the business number of a row of t: its own, or that of the rows it refers to or that refer to it. The business
// file of a formal document has none, for example, but the row of brant_evd.formal_file that registered it does.
func (t table) number(all []table) string {
	found := []string{t.cell("number")}
	link := func(l table, own, others []string) {
		on := make([]string, len(own))
		for i := range own {
			on[i] = "l." + quote(others[i]) + " = t." + quote(own[i])
		}
		found = append(found, fmt.Sprintf(`(SELECT string_agg(DISTINCT l.number::text, ' ') FROM %s l WHERE %s)`, l.sql(), strings.Join(on, " AND ")))
	}
	for _, l := range all {
		if l.Name == t.Name || !l.has("number") {
			continue
		}
		for _, r := range t.References {
			if r.Table == l.Name {
				link(l, r.Columns, r.ForeignColumns)
			}
		}
		for _, r := range l.References {
			if r.Table == t.Name {
				link(l, r.ForeignColumns, r.Columns)
			}
		}
	}
	return "coalesce(" + strings.Join(found, ", ") + ")"
}

// notExported says what of the database is not in an export and why.
func notExported(all []table, others []string) map[string]string {
	out := map[string]string{}
	for _, t := range all {
		for _, c := range t.Columns {
			if c.LeftOut != "" {
				out[t.Name+"."+c.Name] = c.LeftOut
			}
		}
	}
	for _, name := range others {
		if out[name] = withoutTenant[name]; out[name] == "" {
			out[name] = "没有租户列"
		}
	}
	return out
}

// Schema is schema.json.
type schema struct {
	Schemas map[string]string `json:"schemas"`
	Tables  []table           `json:"tables"`
}

func schemaOf(all []table) schema {
	s := schema{Schemas: map[string]string{}, Tables: all}
	for _, t := range all {
		s.Schemas[t.schema()] = words.Schemas[t.schema()]
	}
	return s
}
