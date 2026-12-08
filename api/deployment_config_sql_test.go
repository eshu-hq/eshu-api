// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"slices"
	"strings"
	"testing"
)

func extractSQLColumns(sqlStmt string) []string {
	isIdentStart := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
	}
	isIdentPart := func(b byte) bool {
		return isIdentStart(b) || (b >= '0' && b <= '9')
	}

	var tokens []string
	var buf strings.Builder
	flush := func() {
		if buf.Len() > 0 {
			tokens = append(tokens, buf.String())
			buf.Reset()
		}
	}
	for i := 0; i < len(sqlStmt); {
		ch := sqlStmt[i]
		switch {
		case ch == '-' && i+1 < len(sqlStmt) && sqlStmt[i+1] == '-':
			flush()
			for i += 2; i < len(sqlStmt) && sqlStmt[i] != '\n'; i++ {
			}
		case ch == '/' && i+1 < len(sqlStmt) && sqlStmt[i+1] == '*':
			flush()
			for i += 2; i+1 < len(sqlStmt) && (sqlStmt[i] != '*' || sqlStmt[i+1] != '/'); i++ {
			}
			i += 2
		case ch == '\'':
			flush()
			for i++; i < len(sqlStmt); i++ {
				if sqlStmt[i] == '\'' {
					if i+1 < len(sqlStmt) && sqlStmt[i+1] == '\'' {
						i++
						continue
					}
					i++
					break
				}
			}
		case ch == ':' && i+1 < len(sqlStmt) && sqlStmt[i+1] == ':':
			flush()
			i += 2
			for i < len(sqlStmt) && (isIdentPart(sqlStmt[i]) || sqlStmt[i] == '[' || sqlStmt[i] == ']') {
				i++
			}
		case ch == '$':
			flush()
			i++
			for i < len(sqlStmt) && sqlStmt[i] >= '0' && sqlStmt[i] <= '9' {
				i++
			}
		case isIdentPart(ch):
			buf.WriteByte(ch)
			i++
		case ch == '(' || ch == '.':
			flush()
			tokens = append(tokens, string(ch))
			i++
		default:
			flush()
			i++
		}
	}
	flush()

	keywords := map[string]bool{
		"SELECT": true, "FROM": true, "WHERE": true, "AND": true, "OR": true,
		"NOT": true, "IN": true, "IS": true, "NULL": true, "TRUE": true,
		"FALSE": true, "AS": true, "CASE": true, "WHEN": true, "THEN": true,
		"ELSE": true, "END": true, "ORDER": true, "BY": true, "ASC": true,
		"DESC": true, "LIMIT": true, "OFFSET": true, "GROUP": true, "HAVING": true,
		"DISTINCT": true, "ON": true, "JOIN": true, "LEFT": true, "RIGHT": true,
		"INNER": true, "OUTER": true, "CROSS": true, "USING": true, "UNION": true,
		"ALL": true, "WITH": true, "EXISTS": true, "BETWEEN": true, "LIKE": true,
		"ILIKE": true, "ANY": true, "SOME": true,
	}

	cols := make(map[string]struct{})
	skipNext := false
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok == "(" || tok == "." {
			continue
		}
		if skipNext {
			skipNext = false
			if i+1 < len(tokens) && tokens[i+1] == "." {
				skipNext = true
			}
			continue
		}
		upper := strings.ToUpper(tok)
		if upper == "AS" || upper == "FROM" || upper == "JOIN" {
			skipNext = true
			continue
		}
		if keywords[upper] || !isIdentStart(tok[0]) {
			continue
		}
		if i+1 < len(tokens) && (tokens[i+1] == "(" || tokens[i+1] == ".") {
			continue
		}
		cols[strings.ToLower(tok)] = struct{}{}
	}

	out := make([]string, 0, len(cols))
	for col := range cols {
		out = append(out, col)
	}
	slices.Sort(out)
	return out
}

func TestExtractSQLColumns_Sensitivity(t *testing.T) {
	t.Parallel()

	stmt := `
		SELECT entity_id, '' AS source_cache, COALESCE(metadata, '{}'::jsonb) AS metadata, ungranted_col
		FROM public.content_entities
		WHERE entity_type = 'Variable' AND metadata->>'config_kind' = $1
		ORDER BY repo_id ASC LIMIT $2`
	got := extractSQLColumns(stmt)
	want := []string{"entity_id", "entity_type", "metadata", "repo_id", "ungranted_col"}
	if !slices.Equal(got, want) {
		t.Fatalf("extractSQLColumns = %v, want %v", got, want)
	}
}
