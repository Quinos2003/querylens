package postgres

import (
	"context"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

// Introspector reads table metadata through the data pool, so it only sees what the read-only role can SELECT.
type Introspector struct {
	pool *pgxpool.Pool
	// maxSampleDistinct bounds which columns get sample values from pg_stats (low-cardinality only).
	maxSampleDistinct int
}

func NewIntrospector(pool *pgxpool.Pool) *Introspector {
	return &Introspector{pool: pool, maxSampleDistinct: 20}
}

const tablesSQL = `
SELECT n.nspname, c.relname, coalesce(obj_description(c.oid, 'pg_class'), '')
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind IN ('r', 'p', 'v', 'm')
  AND n.nspname NOT IN ('pg_catalog', 'information_schema', 'querylens')
  AND n.nspname NOT LIKE 'pg_toast%'
  AND NOT c.relispartition
  AND has_table_privilege(c.oid, 'SELECT')
ORDER BY 1, 2`

const columnsSQL = `
SELECT n.nspname, c.relname, a.attname, format_type(a.atttypid, a.atttypmod), NOT a.attnotnull,
       coalesce(col_description(c.oid, a.attnum), ''),
       EXISTS (SELECT 1 FROM pg_index i WHERE i.indrelid = c.oid AND i.indisprimary AND a.attnum = ANY (i.indkey))
FROM pg_attribute a
JOIN pg_class c ON c.oid = a.attrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind IN ('r', 'p', 'v', 'm')
  AND n.nspname NOT IN ('pg_catalog', 'information_schema', 'querylens')
  AND a.attnum > 0 AND NOT a.attisdropped
  AND has_table_privilege(c.oid, 'SELECT')
ORDER BY 1, 2, a.attnum`

const foreignKeysSQL = `
SELECT n.nspname, c.relname, a.attname, rn.nspname, rc.relname, ra.attname
FROM pg_constraint k
JOIN pg_class c ON c.oid = k.conrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_class rc ON rc.oid = k.confrelid
JOIN pg_namespace rn ON rn.oid = rc.relnamespace
CROSS JOIN LATERAL unnest(k.conkey, k.confkey) AS u(src, dst)
JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = u.src
JOIN pg_attribute ra ON ra.attrelid = rc.oid AND ra.attnum = u.dst
WHERE k.contype = 'f'
  AND has_table_privilege(c.oid, 'SELECT')
ORDER BY 1, 2, 3`

// pg_stats only exposes rows for tables the current role can read, and avoids scanning data.
const samplesSQL = `
SELECT schemaname, tablename, attname, most_common_vals::text::text[]
FROM pg_stats
WHERE schemaname NOT IN ('pg_catalog', 'information_schema', 'querylens')
  AND most_common_vals IS NOT NULL
  AND n_distinct > 0 AND n_distinct <= $1`

func (i *Introspector) ListTables(ctx context.Context) ([]domain.Table, error) {
	byName := map[string]*domain.Table{}
	var order []string

	rows, err := i.pool.Query(ctx, tablesSQL)
	if err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}
	for rows.Next() {
		var t domain.Table
		if err := rows.Scan(&t.Schema, &t.Name, &t.Comment); err != nil {
			return nil, err
		}
		key := t.QualifiedName()
		byName[key] = &t
		order = append(order, key)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = i.pool.Query(ctx, columnsSQL)
	if err != nil {
		return nil, fmt.Errorf("list columns: %w", err)
	}
	for rows.Next() {
		var schema, table string
		var c domain.Column
		if err := rows.Scan(&schema, &table, &c.Name, &c.DataType, &c.Nullable, &c.Comment, &c.IsPrimaryKey); err != nil {
			return nil, err
		}
		if t := byName[schema+"."+table]; t != nil {
			t.Columns = append(t.Columns, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = i.pool.Query(ctx, foreignKeysSQL)
	if err != nil {
		return nil, fmt.Errorf("list foreign keys: %w", err)
	}
	for rows.Next() {
		var schema, table string
		var fk domain.ForeignKey
		if err := rows.Scan(&schema, &table, &fk.Column, &fk.RefSchema, &fk.RefTable, &fk.RefColumn); err != nil {
			return nil, err
		}
		if t := byName[schema+"."+table]; t != nil {
			t.ForeignKeys = append(t.ForeignKeys, fk)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = i.pool.Query(ctx, samplesSQL, i.maxSampleDistinct)
	if err != nil {
		return nil, fmt.Errorf("list samples: %w", err)
	}
	for rows.Next() {
		var schema, table, col string
		var vals []string
		if err := rows.Scan(&schema, &table, &col, &vals); err != nil {
			return nil, err
		}
		t := byName[schema+"."+table]
		if t == nil {
			continue
		}
		sort.Strings(vals)
		for ci := range t.Columns {
			if t.Columns[ci].Name == col {
				t.Columns[ci].SampleValues = vals
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]domain.Table, 0, len(order))
	for _, k := range order {
		out = append(out, *byName[k])
	}
	return out, nil
}
