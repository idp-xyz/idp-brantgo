package tenantexit

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// table is one table of the database as its catalogue describes it. Its JSON is the entry of schema.json.
type table struct {
	Name        string      `json:"table"` // schema.table
	Description string      `json:"description,omitempty"`
	Columns     []column    `json:"columns"`
	Key         []string    `json:"primary_key"`
	References  []reference `json:"references,omitempty"`
	Guards      []string    `json:"-"` // enabled triggers of ours that fire on DELETE
}

type column struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	NotNull     bool   `json:"not_null"`
	Description string `json:"description,omitempty"`
	LeftOut     string `json:"left_out,omitempty"` // why the export has no such column
}

type reference struct {
	Columns        []string `json:"columns"`
	Table          string   `json:"table"`
	ForeignColumns []string `json:"foreign_columns"`
	Unindexed      bool     `json:"-"` // no index finds the rows that refer to one row of Table
}

// readCatalog reads every table of the database in the order of its name. No list of tables exists in this package: what
// a migration adds is exported, compared and erased by itself.
const readCatalog = `
WITH named AS (
    SELECT a.attrelid, a.attnum, a.attname FROM pg_catalog.pg_attribute a WHERE a.attnum > 0 AND NOT a.attisdropped
)
SELECT jsonb_build_object('table', n.nspname || '.' || c.relname,
    'columns', (SELECT jsonb_agg(jsonb_build_object('name', a.attname, 'type', pg_catalog.format_type(a.atttypid, a.atttypmod),
            'not_null', a.attnotnull) ORDER BY a.attnum)
        FROM pg_catalog.pg_attribute a WHERE a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped),
    'primary_key', (SELECT jsonb_agg(d.attname ORDER BY k.place) FROM pg_catalog.pg_index i
        CROSS JOIN unnest(i.indkey) WITH ORDINALITY k(attnum, place) JOIN named d ON d.attrelid = c.oid AND d.attnum = k.attnum
        WHERE i.indrelid = c.oid AND i.indisprimary),
    'references', (SELECT jsonb_agg(jsonb_build_object('table', fn.nspname || '.' || f.relname,
            'columns', (SELECT jsonb_agg(d.attname ORDER BY k.place) FROM unnest(r.conkey) WITH ORDINALITY k(attnum, place)
                JOIN named d ON d.attrelid = r.conrelid AND d.attnum = k.attnum),
            'foreign_columns', (SELECT jsonb_agg(d.attname ORDER BY k.place) FROM unnest(r.confkey) WITH ORDINALITY k(attnum, place)
                JOIN named d ON d.attrelid = r.confrelid AND d.attnum = k.attnum),
            'unindexed', NOT EXISTS (SELECT 1 FROM pg_catalog.pg_index i WHERE i.indrelid = r.conrelid AND i.indpred IS NULL AND i.indisvalid
                AND (string_to_array(i.indkey::text, ' ')::int2[])[1:cardinality(r.conkey)] @> r.conkey)) ORDER BY r.conname COLLATE "C")
        FROM pg_catalog.pg_constraint r JOIN pg_catalog.pg_class f ON f.oid = r.confrelid
        JOIN pg_catalog.pg_namespace fn ON fn.oid = f.relnamespace WHERE r.conrelid = c.oid AND r.contype = 'f'),
    'guards', (SELECT jsonb_agg(t.tgname ORDER BY t.tgname COLLATE "C") FROM pg_catalog.pg_trigger t
        WHERE t.tgrelid = c.oid AND NOT t.tgisinternal AND t.tgenabled = 'O' AND t.tgtype & 8 = 8))
FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind IN ('r', 'p') AND NOT c.relispartition AND c.relpersistence <> 't'
    AND n.nspname <> 'information_schema' AND n.nspname NOT LIKE 'pg\_%'
ORDER BY n.nspname COLLATE "C", c.relname COLLATE "C"`

// withoutTenant names the tables that hold nothing of a tenant and are neither exported nor erased, with the reason for
// the receiver of an export. TestEveryTableIsTheTenantsOrHasAReason fails when a migration adds a table without tenant_id,
// until someone has decided what an exit does with it.
var withoutTenant = map[string]string{
	"brant_auth.tenant_exit":   "租户退场的运营记录，不属于租户数据",
	"brant_migrations.applied": "数据库的迁移记录，不属于租户数据；清单的 migrations 一项列出了它们",
}

// byScope says for the tables of Bento, which have no tenant_id, how the rows of one company (tenant/company in %s) and
// the companies of one tenant ($1) are found: an event names both in scope, the relay's partitions in their key, and the
// inbox has the event.
var byScope = map[string]struct{ rows, companies string }{
	"bento.outbox": {`t.scope = '%s'`,
		`SELECT DISTINCT split_part(scope, '/', 2) FROM bento.outbox WHERE starts_with(scope, $1 || '/')`},
	"bento.outbox_partition": {`starts_with(t.partition_key, '%s/')`,
		`SELECT DISTINCT split_part(partition_key, '/', 2) FROM bento.outbox_partition WHERE starts_with(partition_key, $1 || '/')`},
	"bento.inbox": {`EXISTS (SELECT 1 FROM bento.outbox o WHERE o.source = t.source AND o.event_id = t.event_id AND o.scope = '%s')`,
		`SELECT DISTINCT split_part(o.scope, '/', 2) FROM bento.inbox i JOIN bento.outbox o USING (source, event_id)
			WHERE starts_with(o.scope, $1 || '/')`},
}

// tables reads the catalogue: the tables that hold rows of tenants, and the names of those that hold none.
func tables(ctx context.Context, q querier) (tenants []table, others []string, err error) {
	rows, err := q.Query(ctx, readCatalog)
	if err != nil {
		return nil, nil, err
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (table, error) {
		var raw []byte
		if err := row.Scan(&raw); err != nil {
			return table{}, err
		}
		var t struct {
			table
			Guards     []string `json:"guards"`
			References []struct {
				reference
				Unindexed bool `json:"unindexed"`
			} `json:"references"`
		}
		err := json.Unmarshal(raw, &t)
		t.table.Guards = t.Guards
		for _, r := range t.References {
			r.reference.Unindexed = r.Unindexed
			t.table.References = append(t.table.References, r.reference)
		}
		return t.table, err
	})
	if err != nil {
		return nil, nil, err
	}
	for _, t := range all {
		if _, bento := byScope[t.Name]; !bento && !t.has("tenant_id") {
			others = append(others, t.Name)
			continue
		}
		t.Description = describe(t.Name)
		if t.Name == "bento.inbox" {
			// No constraint says so, but its rows are found by the outbox: they are deleted before it.
			t.References = []reference{{Columns: []string{"source", "event_id"}, Table: "bento.outbox", ForeignColumns: []string{"source", "event_id"}}}
		}
		for i, c := range t.Columns {
			t.Columns[i].Description = words.Names[strings.TrimPrefix(t.schema(), "brant_")+"."+c.Name]
			t.Columns[i].LeftOut = secret(c.Name, c.Type)
		}
		tenants = append(tenants, t)
	}
	return tenants, others, nil
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (t table) has(name string) bool {
	return slices.ContainsFunc(t.Columns, func(c column) bool { return c.Name == name })
}

func (t table) schema() string { return t.Name[:strings.IndexByte(t.Name, '.')] }

// sql is the table's quoted name.
func (t table) sql() string { return pgx.Identifier(strings.SplitN(t.Name, ".", 2)).Sanitize() }

func quote(name string) string { return pgx.Identifier{name}.Sanitize() }

// rows is the condition on t that finds the rows of scope. COPY takes no parameters, so the identifiers are part of the
// text: kernel.Scope admits letters, digits and ._:- only, and callers hold a valid scope.
func (t table) rows(scope kernel.Scope) string {
	if by, ok := byScope[t.Name]; ok {
		return fmt.Sprintf(by.rows, scope)
	}
	return fmt.Sprintf(`t.tenant_id = '%s' AND t.company_id = '%s'`, scope.Tenant, scope.Company)
}

// order is the order of a company's rows: by the primary key, text by its bytes, so that it is the same on every server.
func (t table) order() string {
	var keys []string
	for _, k := range t.Key {
		if k == "tenant_id" || k == "company_id" {
			continue
		}
		by := "t." + quote(k)
		if c := t.column(k); c.Type == "text" {
			by += ` COLLATE "C"`
		}
		keys = append(keys, by)
	}
	if len(keys) == 0 {
		return `t::text COLLATE "C"`
	}
	return strings.Join(keys, ", ")
}

func (t table) column(name string) column {
	return t.Columns[slices.IndexFunc(t.Columns, func(c column) bool { return c.Name == name })]
}

// secretName matches the names of columns that would hold a secret: a credential, a key, the data of a session. Brant keeps
// credentials in the environment and not in the database, so what is left out today is the lease of the relay alone.
var secretName = regexp.MustCompile(`token|secret|passw|credential|api_?key|private_?key|session|cookie`)

// secret says why the export leaves a column out, or nothing. A number is no secret, whatever it counts. A column that a
// migration adds under such a name is left out by itself, and TestTheExportLeavesOutSecretsOnly fails until someone has
// looked at it.
func secret(name, dataType string) string {
	switch dataType {
	case "smallint", "integer", "bigint", "boolean", "date", "timestamp with time zone":
		return ""
	}
	if secretName.MatchString(name) {
		return "会话数据或凭据，不导出"
	}
	return ""
}

//go:embed words_gen.json
var wordsFile []byte

// words are the design data's names of schemas and of what tables and columns are about (tools/wordgen).
var words = func() (w struct{ Schemas, Names map[string]string }) {
	if err := json.Unmarshal(wordsFile, &w); err != nil {
		panic(err)
	}
	w.Schemas["bento"] = "事件：业务中发生的事件，以及哪个消费者处理过它"
	return w
}()

// describe says what a table holds, by the longest beginning of its name that the design data knows: of
// brant_trd.sales_order_document that is the sales order, and what is left of the name says which part of it.
func describe(name string) string {
	schema, rest, _ := strings.Cut(name, ".")
	switch rest {
	case "action_result":
		return "命令的结果：同一幂等键的重复请求由它回答"
	case "audit_event":
		return "审计记录：谁在什么时间执行或读取了什么"
	}
	for part := rest; part != ""; part = part[:max(strings.LastIndexByte(part, '_'), 0)] {
		if meaning := words.Names[strings.TrimPrefix(schema, "brant_")+"."+part]; meaning != "" {
			if part != rest {
				meaning, _, _ = strings.Cut(meaning, "：")
				meaning += "（" + rest[len(part)+1:] + "）"
			}
			return meaning
		}
	}
	return ""
}
