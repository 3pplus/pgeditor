package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/jackc/pgx/v5"
)

const approxThreshold = 100000

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func quote(s string) string { return pgx.Identifier{s}.Sanitize() }

func qualified(ref tableRef) string {
	return pgx.Identifier{ref.Schema, ref.Name}.Sanitize()
}

func whereClause(pk []string, first int) string {
	parts := make([]string, len(pk))
	for i, c := range pk {
		parts[i] = fmt.Sprintf("%s::text = $%d", quote(c), first+i)
	}
	return strings.Join(parts, " AND ")
}

func pkArgs(cols []colInfo, pk []string, row []*string) []any {
	args := make([]any, 0, len(pk))
	for _, p := range pk {
		for i, c := range cols {
			if c.Name == p {
				args = append(args, row[i])
			}
		}
	}
	return args
}

// ---------- connection and table overview ----------

// minServerVersion is the oldest server accepted (server_version_num).
// The catalog queries rely on pg_class.relispartition and
// pg_attribute.attidentity (PostgreSQL 10). See DESIGN.md, "PostgreSQL versions".
const minServerVersion = 100000

type serverInfo struct {
	Num     int    // server_version_num, for example 180007
	Version string // short display form, for example "18.7"
}

func connect(connString string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		conn, err := pgx.Connect(ctx, connString)
		if err != nil {
			return connectedMsg{Err: err}
		}

		msg := overviewMsg(ctx, conn)
		if msg.Err != nil {
			conn.Close(ctx)
		}
		return msg
	}
}

func refreshTables(conn *pgx.Conn) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return overviewMsg(ctx, conn)
	}
}

func overviewMsg(ctx context.Context, conn *pgx.Conn) connectedMsg {
	var dbName, dbSize, version string
	var num int
	err := conn.QueryRow(ctx, `
		SELECT current_database(),
		       pg_size_pretty(pg_database_size(current_database())),
		       current_setting('server_version_num')::int,
		       current_setting('server_version')
	`).Scan(&dbName, &dbSize, &num, &version)
	if err != nil {
		return connectedMsg{Err: err}
	}
	if f := strings.Fields(version); len(f) > 0 {
		version = f[0] // "18.7 (Ubuntu 18.7-1)" -> "18.7"
	}
	srv := serverInfo{Num: num, Version: version}
	if num < minServerVersion {
		return connectedMsg{Err: fmt.Errorf("PostgreSQL %s is not supported; pgeditor needs PostgreSQL 10 or newer (12 or newer recommended)", version)}
	}

	tables, err := fetchOverview(ctx, conn)
	if err != nil {
		return connectedMsg{Err: err}
	}
	return connectedMsg{Conn: conn, Tables: tables, DBName: dbName, DBSize: dbSize, Server: srv}
}

// fetchOverview lists tables, partitioned tables and materialized views the
// user can access. information_schema.tables is not used because it does
// not include materialized views; the privilege test below mirrors its rule
// (owner, or any table or column privilege).
func fetchOverview(ctx context.Context, conn *pgx.Conn) ([]tableRef, error) {
	rows, err := conn.Query(ctx, `
		SELECT n.nspname, c.relname, c.relkind::text,
		       -- A partitioned table has no statistics or storage of its
		       -- own: use the sum over its direct partitions, so that a
		       -- large one is not counted with count(*) on every refresh.
		       CASE WHEN c.relkind = 'p' THEN
		            (SELECT COALESCE(sum(GREATEST(pc.reltuples, 0)), 0)::bigint
		             FROM pg_inherits i JOIN pg_class pc ON pc.oid = i.inhrelid
		             WHERE i.inhparent = c.oid)
		       ELSE c.reltuples::bigint END,
		       pg_size_pretty(CASE WHEN c.relkind = 'p' THEN
		            (SELECT COALESCE(sum(pg_total_relation_size(i.inhrelid)), 0)::bigint
		             FROM pg_inherits i WHERE i.inhparent = c.oid)
		       ELSE pg_total_relation_size(c.oid) END),
		       c.relispopulated
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p', 'm')
		  AND n.nspname NOT IN ('pg_catalog', 'information_schema')
		  AND n.nspname NOT LIKE 'pg\_toast%'
		  AND n.nspname NOT LIKE 'pg\_temp\_%'
		  AND (pg_has_role(c.relowner, 'USAGE')
		       OR has_table_privilege(c.oid, 'SELECT, INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER')
		       OR has_any_column_privilege(c.oid, 'SELECT, INSERT, UPDATE, REFERENCES'))
		ORDER BY n.nspname, c.relname
	`)
	if err != nil {
		return nil, err
	}

	var tables []tableRef
	var estimates []int64
	for rows.Next() {
		var t tableRef
		var est int64
		if err := rows.Scan(&t.Schema, &t.Name, &t.Kind, &est, &t.Size, &t.Populated); err != nil {
			rows.Close()
			return nil, err
		}
		tables = append(tables, t)
		estimates = append(estimates, est)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range tables {
		if !tables[i].Populated {
			tables[i].Rows = -1 // unpopulated materialized view cannot be read
			continue
		}
		if estimates[i] >= approxThreshold {
			tables[i].Rows = estimates[i]
			tables[i].Approx = true
			continue
		}
		var n int64
		if err := conn.QueryRow(ctx, "SELECT count(*) FROM "+qualified(tables[i])).Scan(&n); err != nil {
			tables[i].Rows = -1
		} else {
			tables[i].Rows = n
		}
	}

	return tables, nil
}

// ---------- table data ----------

func loadTable(conn *pgx.Conn, srv serverInfo, ref tableRef, page int, search string) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()

		// Columns from pg_attribute (information_schema.columns does not
		// include materialized views). attidentity exists from PostgreSQL
		// 10, attgenerated from 12.
		ident, gen := "a.attidentity::text", "''"
		if srv.Num >= 120000 {
			gen = "a.attgenerated::text"
		}
		colRows, err := conn.Query(ctx, fmt.Sprintf(`
			SELECT a.attname, t.typname, format_type(a.atttypid, a.atttypmod),
			       (a.atthasdef OR %[1]s <> '' OR %[2]s <> '') AS auto,
			       (%[2]s <> '' OR %[1]s = 'a') AS readonly
			FROM pg_attribute a
			JOIN pg_type t ON t.oid = a.atttypid
			WHERE a.attrelid = $1::regclass AND a.attnum > 0 AND NOT a.attisdropped
			ORDER BY a.attnum
		`, ident, gen), qualified(ref))
		if err != nil {
			return tableLoadedMsg{Ref: ref, Err: err}
		}

		var cols []colInfo
		for colRows.Next() {
			var c colInfo
			if err := colRows.Scan(&c.Name, &c.Type, &c.TypeDisplay, &c.Auto, &c.ReadOnly); err != nil {
				colRows.Close()
				return tableLoadedMsg{Ref: ref, Err: err}
			}
			cols = append(cols, c)
		}
		colRows.Close()
		if err := colRows.Err(); err != nil {
			return tableLoadedMsg{Ref: ref, Err: err}
		}

		pkRows, err := conn.Query(ctx, `
			SELECT a.attname
			FROM pg_index i
			CROSS JOIN LATERAL unnest(i.indkey::int2[]) WITH ORDINALITY AS k(attnum, ord)
			JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
			WHERE i.indrelid = $1::regclass AND i.indisprimary
			ORDER BY k.ord
		`, qualified(ref))
		if err != nil {
			return tableLoadedMsg{Ref: ref, Err: err}
		}

		var pk []string
		for pkRows.Next() {
			var name string
			if err := pkRows.Scan(&name); err != nil {
				pkRows.Close()
				return tableLoadedMsg{Ref: ref, Err: err}
			}
			pk = append(pk, name)
		}
		pkRows.Close()
		if err := pkRows.Err(); err != nil {
			return tableLoadedMsg{Ref: ref, Err: err}
		}

		// A materialized view created WITH NO DATA cannot be queried.
		var populated bool
		if err := conn.QueryRow(ctx, `SELECT relispopulated FROM pg_class WHERE oid = $1::regclass`,
			qualified(ref)).Scan(&populated); err != nil {
			return tableLoadedMsg{Ref: ref, Err: err}
		}
		ref.Populated = populated
		if !populated {
			return tableLoadedMsg{Ref: ref, Cols: cols, PK: pk}
		}

		// Optional search filter across all columns.
		where := ""
		var args []any
		if search != "" && len(cols) > 0 {
			parts := make([]string, len(cols))
			for i, c := range cols {
				parts[i] = fmt.Sprintf("t.%s::text ILIKE $1", quote(c.Name))
			}
			where = " WHERE " + strings.Join(parts, " OR ")
			args = append(args, "%"+likeEscaper.Replace(search)+"%")
		}

		var total int64
		countQuery := fmt.Sprintf("SELECT count(*) FROM %s AS t%s", qualified(ref), where)
		if err := conn.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
			return tableLoadedMsg{Ref: ref, Err: err}
		}

		lastPage := 0
		if total > 0 {
			lastPage = int((total - 1) / pageSize)
		}
		if page > lastPage {
			page = lastPage
		}
		if page < 0 {
			page = 0
		}

		// Select as text, but ORDER BY the real table columns via alias t.
		// A bare ORDER BY "id" would bind to the text output column "id".
		selectList := make([]string, len(cols))
		for i, c := range cols {
			selectList[i] = "t." + quote(c.Name) + "::text"
		}

		order := "t.ctid"
		if len(pk) > 0 {
			orderList := make([]string, len(pk))
			for i, c := range pk {
				orderList[i] = "t." + quote(c)
			}
			order = strings.Join(orderList, ", ")
		}

		query := fmt.Sprintf(
			"SELECT %s FROM %s AS t%s ORDER BY %s LIMIT %d OFFSET %d",
			strings.Join(selectList, ", "),
			qualified(ref),
			where,
			order,
			pageSize,
			page*pageSize,
		)

		dataRows, err := conn.Query(ctx, query, args...)
		if err != nil {
			return tableLoadedMsg{Ref: ref, Err: err}
		}
		defer dataRows.Close()

		var result [][]*string
		for dataRows.Next() {
			values := make([]*string, len(cols))
			ptrs := make([]any, len(cols))
			for i := range values {
				ptrs[i] = &values[i]
			}
			if err := dataRows.Scan(ptrs...); err != nil {
				return tableLoadedMsg{Ref: ref, Err: err}
			}
			result = append(result, values)
		}
		if err := dataRows.Err(); err != nil {
			return tableLoadedMsg{Ref: ref, Err: err}
		}

		return tableLoadedMsg{
			Ref:   ref,
			Cols:  cols,
			PK:    pk,
			Rows:  result,
			Page:  page,
			Total: int(total),
		}
	}
}

func updateCell(
	conn *pgx.Conn,
	ref tableRef,
	cols []colInfo,
	pk []string,
	row []*string,
	colIdx int,
	value *string,
) tea.Cmd {
	return func() tea.Msg {
		query := fmt.Sprintf(
			"UPDATE %s SET %s = $1 WHERE %s",
			qualified(ref),
			quote(cols[colIdx].Name),
			whereClause(pk, 2),
		)

		args := append([]any{value}, pkArgs(cols, pk, row)...)

		tag, err := conn.Exec(context.Background(), query, args...)
		if err != nil {
			return opDoneMsg{Err: err}
		}
		if tag.RowsAffected() != 1 {
			return opDoneMsg{Err: fmt.Errorf("expected 1 row updated, got %d", tag.RowsAffected())}
		}
		return opDoneMsg{Info: "Cell updated."}
	}
}

func insertRow(conn *pgx.Conn, ref tableRef, names, values []string) tea.Cmd {
	return func() tea.Msg {
		var query string
		var args []any

		if len(names) == 0 {
			query = fmt.Sprintf("INSERT INTO %s DEFAULT VALUES", qualified(ref))
		} else {
			quoted := make([]string, len(names))
			params := make([]string, len(names))
			args = make([]any, len(names))
			for i, n := range names {
				quoted[i] = quote(n)
				params[i] = fmt.Sprintf("$%d", i+1)
				args[i] = values[i]
			}
			query = fmt.Sprintf(
				"INSERT INTO %s (%s) VALUES (%s)",
				qualified(ref),
				strings.Join(quoted, ", "),
				strings.Join(params, ", "),
			)
		}

		if _, err := conn.Exec(context.Background(), query, args...); err != nil {
			return opDoneMsg{Err: err}
		}
		return opDoneMsg{Info: "Row inserted."}
	}
}

func deleteRow(conn *pgx.Conn, ref tableRef, cols []colInfo, pk []string, row []*string) tea.Cmd {
	return func() tea.Msg {
		query := fmt.Sprintf("DELETE FROM %s WHERE %s", qualified(ref), whereClause(pk, 1))

		tag, err := conn.Exec(context.Background(), query, pkArgs(cols, pk, row)...)
		if err != nil {
			return opDoneMsg{Err: err}
		}
		if tag.RowsAffected() != 1 {
			return opDoneMsg{Err: fmt.Errorf("expected 1 row deleted, got %d", tag.RowsAffected())}
		}
		return opDoneMsg{Info: "Row deleted."}
	}
}
