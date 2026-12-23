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
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Verify checks an export by itself, without a database: every file is there with its size, its SHA-256 and its rows;
// every cell that names a document names the next one of the index, and the index names no other; SHA256SUMS says the same;
// nothing else lies in the directory. It returns the manifest and its SHA-256, which stands for the whole export, or an
// error that lists what is wrong. It reads one row or one document at a time.
func Verify(dir string) (*Manifest, string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	raw, err := root.ReadFile(manifestFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", fmt.Errorf("%s has no %s: it is no export, or the export broke off", dir, manifestFile)
	}
	if err != nil {
		return nil, "", err
	}
	var m Manifest
	if err = json.Unmarshal(raw, &m); err != nil {
		return nil, "", fmt.Errorf("%s: %w", manifestFile, err)
	}
	if m.Format != exportFormat {
		return nil, "", fmt.Errorf("%s has the format %q, this version reads %q", manifestFile, m.Format, exportFormat)
	}
	for _, id := range append([]string{m.Tenant}, m.Companies...) {
		if !kernel.ValidIdentifier(id) { // Compare writes them into SQL
			return nil, "", fmt.Errorf("%s names %q, which is no tenant or company ID", manifestFile, id)
		}
	}
	sum := sha256.Sum256(raw)
	manifest := FileSum{File: manifestFile, Bytes: int64(len(raw)), SHA256: hex.EncodeToString(sum[:])}
	v := verification{root: root}
	v.run(&m, manifest)
	if len(v.faults) > 0 {
		return nil, "", fmt.Errorf("the export in %s is not what was exported:\n  %s", dir, strings.Join(v.faults, "\n  "))
	}
	return &m, manifest.SHA256, nil
}

type verification struct {
	root   *os.Root
	faults []string
}

// enough faults to act on; an export that was damaged on its way has thousands.
const enough = 50

func (v *verification) fault(format string, args ...any) {
	if len(v.faults) < enough {
		v.faults = append(v.faults, fmt.Sprintf(format, args...))
	}
}

func (v *verification) run(m *Manifest, manifest FileSum) {
	sums := sha256.New() // of SHA256SUMS as it must be: the files in the order in which Export writes them
	var documents int64
	v.file(m.Documents.FileSum, func(r io.Reader) error {
		index := newReader(r, indexHeader)
		lost := false // a cell and a line did not belong together: what follows could not be told apart
		for _, t := range m.Tables {
			sums.Write(t.line())
			v.table(t, func(row int64, path string) error {
				if lost {
					return nil
				}
				line, err := index.next()
				if lost = err != nil || line[0] != path || line[4] != t.Table; lost {
					return fmt.Errorf("row %d names %s, which is not the next document of %s", row, path, indexFile)
				}
				document := FileSum{File: path, SHA256: line[1]}
				document.Bytes, _ = strconv.ParseInt(line[2], 10, 64)
				sums.Write(document.line())
				v.file(document, nil)
				documents++
				return nil
			})
		}
		if lost {
			return nil
		}
		if line, err := index.next(); !errors.Is(err, io.EOF) {
			return errors.Join(err, fmt.Errorf("it lists %q, which no row of a table names", line))
		}
		if documents != m.Documents.Count {
			return fmt.Errorf("%d documents, the manifest says %d", documents, m.Documents.Count)
		}
		return nil
	})
	sums.Write(m.Documents.line())
	for _, f := range []FileSum{m.Schema, m.Readme} {
		sums.Write(f.line())
		v.file(f, nil)
	}
	sums.Write(manifest.line())
	have := sha256.New()
	if f, err := v.root.Open(sumsFile); err != nil {
		v.fault("%s is missing", sumsFile)
	} else {
		_, err = io.Copy(have, f)
		f.Close()
		if err != nil || !slices.Equal(have.Sum(nil), sums.Sum(nil)) {
			v.fault("%s does not say what the manifest and the index say", sumsFile)
		}
	}
	v.nothingElse(int64(len(m.Tables)) + documents + 5)
}

// nothingElse finds files that belong to no export: with every expected file present, there are as many as expected.
func (v *verification) nothingElse(expected int64) {
	walk := func(see func(path string)) {
		if err := fs.WalkDir(v.root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				see(path)
			}
			return err
		}); err != nil {
			v.fault("%s", err)
		}
	}
	var n int64
	walk(func(string) { n++ })
	if n == expected || len(v.faults) > 0 {
		return
	}
	listed := map[string]bool{sumsFile: true}
	if f, err := v.root.Open(sumsFile); err == nil {
		defer f.Close()
		for lines := bufio.NewScanner(f); lines.Scan(); {
			listed[lines.Text()[min(66, len(lines.Text())):]] = true
		}
	}
	walk(func(path string) {
		if !listed[path] {
			v.fault("%s is not part of the export", path)
		}
	})
}

// file checks the size and SHA-256 of f. read, when it is not nil, reads its content on the way.
func (v *verification) file(f FileSum, read func(io.Reader) error) {
	file, err := v.root.Open(f.File)
	if err != nil {
		v.fault("%s is missing", f.File)
		return
	}
	defer file.Close()
	sum, size := sha256.New(), &counter{}
	content := io.TeeReader(file, io.MultiWriter(sum, size))
	if read != nil {
		if err = read(content); err != nil {
			v.fault("%s: %s", f.File, err)
		}
	}
	if _, err = io.Copy(io.Discard, content); err != nil {
		v.fault("%s: %s", f.File, err)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != f.SHA256 || size.n != f.Bytes {
		v.fault("%s was changed: it has %d bytes and SHA-256 %s, exported were %d bytes with %s", f.File, size.n, got, f.Bytes, f.SHA256)
	}
}

// table checks the CSV file of t and shows document every cell that names one, in the order of the index.
func (v *verification) table(t TableFile, document func(row int64, path string) error) {
	for pass := range max(1, len(t.FileColumns)) {
		v.file(t.FileSum, func(r io.Reader) error {
			column := -1
			if len(t.FileColumns) > 0 {
				column = slices.Index(t.Columns, t.FileColumns[pass])
			}
			rows := newReader(r, t.Columns)
			var n int64
			for ; ; n++ {
				row, err := rows.next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					return err
				}
				if column >= 0 && row[column] != "" {
					if err = document(n+1, row[column]); err != nil {
						return err
					}
				}
			}
			if n != t.Rows {
				return fmt.Errorf("%d rows, the manifest says %d", n, t.Rows)
			}
			return nil
		})
	}
}

// reader reads a CSV file of an export row by row, after checking its header.
type reader struct {
	csv    *csv.Reader
	header []string
}

func newReader(r io.Reader, header []string) *reader {
	c := csv.NewReader(r)
	c.ReuseRecord = true
	return &reader{csv: c, header: header}
}

func (r *reader) next() ([]string, error) {
	if r.header != nil {
		first, err := r.csv.Read()
		if err != nil {
			return nil, fmt.Errorf("its header: %w", err)
		}
		first[0] = strings.TrimPrefix(first[0], bom)
		if !slices.Equal(first, r.header) {
			return nil, fmt.Errorf("its columns are %s, the manifest says %s", strings.Join(first, ","), strings.Join(r.header, ","))
		}
		r.header = nil
	}
	return r.csv.Read()
}

// Compare checks an export by itself and then against the database: every table has the same rows, byte for byte, and
// every document the same content. When the tenant is closed and the export is of the whole tenant, the comparison is
// recorded, and the erasure can name this export. It returns the manifest, its SHA-256 and whether it was recorded.
func (x *Exit) Compare(ctx context.Context, dir, operator string) (m *Manifest, sum string, recorded bool, err error) {
	if !kernel.ValidIdentifier(operator) {
		return nil, "", false, errors.New("-operator must name who compares the export with the database, an identifier like zhang.san")
	}
	if m, sum, err = Verify(dir); err != nil {
		return nil, "", false, err
	}
	if err = x.hold(ctx, m.Tenant, false); err != nil {
		return nil, "", false, err
	}
	rec, err := x.Status(ctx, m.Tenant)
	if err != nil {
		return nil, "", false, err
	}
	if rec.state() == Erasing {
		return nil, "", false, fmt.Errorf("%s is being erased", m.Tenant)
	}
	all, _, err := tables(ctx, x.conn)
	if err != nil {
		return nil, "", false, err
	}
	spread, err := x.spread(ctx, all, m.Tenant)
	if err != nil {
		return nil, "", false, err
	}
	var differences []string
	differ := func(format string, args ...any) { differences = append(differences, fmt.Sprintf(format, args...)) }
	if companies := union(spread); m.Whole && !slices.Equal(companies, m.Companies) {
		differ("the database has the companies %s, the export %s", strings.Join(companies, ", "), strings.Join(m.Companies, ", "))
	}
	err = x.snapshot(ctx, func(tx pgx.Tx, all []table, _ []string) error {
		files, docs, err := x.dump(ctx, tx, sink{sums: io.Discard}, all, m.Tenant, m.Companies)
		if err != nil {
			return err
		}
		exported := map[string]TableFile{}
		for _, f := range m.Tables {
			exported[f.Table] = f
		}
		for _, f := range files {
			want := exported[f.Table]
			delete(exported, f.Table)
			switch {
			case f.Rows != want.Rows:
				differ("%s has %d rows, the export %d", f.Table, f.Rows, want.Rows)
			case f.Rows > 0 && !slices.Equal(f.Columns, want.Columns):
				differ("%s has other columns than the export", f.Table)
			case f.Rows > 0 && f.SHA256 != want.SHA256:
				differ("%s has the same number of rows (%d) as the export, but not the same content", f.Table, f.Rows)
			}
		}
		for name, f := range exported {
			if f.Rows > 0 {
				differ("%s is no longer in the database", name)
			}
		}
		if docs.SHA256 != m.Documents.SHA256 {
			differ("the database has %d documents with %d bytes, the export %d with %d; they or their numbers differ", docs.Count, docs.Total,
				m.Documents.Count, m.Documents.Total)
		}
		return nil
	})
	if err != nil {
		return nil, "", false, err
	}
	if len(differences) > 0 {
		slices.Sort(differences)
		return nil, "", false, fmt.Errorf("the database differs from the export:\n  %s\nexport the tenant again", strings.Join(differences, "\n  "))
	}
	if !m.Whole || rec.state() != Closed {
		return m, sum, false, nil
	}
	rows := map[string]int64{}
	for _, f := range m.Tables {
		if f.Rows > 0 {
			rows[f.Table] = f.Rows
		}
	}
	err = x.asTenant(ctx, m.Tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE brant_auth.tenant_exit SET manifest_sha256 = $2, exported_rows = $3, verified_at = now(), verified_by = $4
			WHERE tenant = $1 AND state = 'closed'`, m.Tenant, sum, rows, operator)
		return err
	})
	return m, sum, err == nil, err
}
