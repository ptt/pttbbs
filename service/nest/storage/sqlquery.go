// Copyright (c) 2026 Hung-Te Lin (piaip) <hungte@gmail.com>
// SPDX-License-Identifier: BSD-2-Clause OR GPL-2.0-only

package storage

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
)

// SQLResult is what QuerySQL found: the values as text, NULL as "NULL".
type SQLResult struct {
	Columns   []string
	Rows      [][]string
	Truncated bool // more rows than the limit
}

// checkReadOnlySQL accepts one SELECT, WITH or EXPLAIN statement.
func checkReadOnlySQL(query string) (string, error) {
	q := strings.TrimRight(strings.TrimSpace(query), "; \t\r\n")
	word := strings.ToUpper(strings.SplitN(strings.TrimSpace(q), " ", 2)[0])
	switch {
	case word != "SELECT" && word != "WITH" && word != "EXPLAIN":
		return "", fmt.Errorf("only SELECT, WITH or EXPLAIN is allowed")
	case strings.Contains(q, ";"):
		return "", fmt.Errorf("only one statement is allowed")
	}
	return q, nil
}

func sqliteROURI(path string) string {
	return "file:" + (&url.URL{Path: path}).EscapedPath() + "?mode=ro"
}

// QuerySQL runs a read-only query on meta.sqlite3, with communities.db
// attached as "c", for admins (nest.ctl sql); at most limit rows. It uses
// its own read-only connection, so it cannot change anything.
func (e *Engine) QuerySQL(ctx context.Context, query string, limit int) (*SQLResult, error) {
	q, err := checkReadOnlySQL(query)
	if err != nil {
		return nil, err
	}
	e.FlushDirtyDeltas()
	db, err := sql.Open("sqlite", sqliteROURI(filepath.Join(e.cfg.DataDir, "meta.sqlite3"))+
		"&_pragma=query_only(1)&_pragma=busy_timeout(10000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if e.reg != nil {
		if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS c",
			sqliteROURI(filepath.Join(e.reg.dir, CommunitiesDBName))); err != nil {
			return nil, fmt.Errorf("attach %s: %w", CommunitiesDBName, err)
		}
	}
	rows, err := conn.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	res := &SQLResult{}
	if res.Columns, err = rows.Columns(); err != nil {
		return nil, err
	}
	vals := make([]any, len(res.Columns))
	ptrs := make([]any, len(vals))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if limit > 0 && len(res.Rows) >= limit {
			res.Truncated = true
			break
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make([]string, len(vals))
		for i, v := range vals {
			row[i] = sqlText(v)
		}
		res.Rows = append(res.Rows, row)
	}
	return res, rows.Err()
}

func sqlText(v any) string {
	switch v := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		return string(v)
	case string:
		return v
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

// QuerySQL runs the query on every engine; with more than one, the rows
// come engine by engine (ORDER BY and LIMIT apply to each), after an
// "engine" column.
func (s *ShardedEngine) QuerySQL(ctx context.Context, query string, limit int) (*SQLResult, error) {
	if len(s.engines) == 1 {
		return s.engines[0].QuerySQL(ctx, query, limit)
	}
	all := &SQLResult{}
	for i, e := range s.engines {
		res, err := e.QuerySQL(ctx, query, limit)
		if err != nil {
			return nil, fmt.Errorf("engine %d: %w", i, err)
		}
		if all.Columns == nil {
			all.Columns = append([]string{"engine"}, res.Columns...)
		}
		for _, row := range res.Rows {
			all.Rows = append(all.Rows, append([]string{strconv.Itoa(i)}, row...))
		}
		all.Truncated = all.Truncated || res.Truncated
	}
	return all, nil
}
