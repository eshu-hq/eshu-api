// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package sessionstore

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The hermetic pins below hold the quarantine guard's refusal surface
// without a database (eshu-hq/eshu-api#482 Q1). Byte-identity across
// 001-005 alone cannot catch an allowlist widened identically in all
// five files; these literal sets can.
var (
	// expectedAllowlistTables is every public table N2/N5 own. Any
	// other user table makes the guard refuse.
	expectedAllowlistTables = []string{
		"browser_sessions", "identity_api_tokens", "identity_subjects", "login_states",
	}
	// expectedSessionColumns is the browser_sessions shape migration
	// 001 creates, in creation order. Any other column makes the guard
	// refuse, so a core-shaped browser_sessions never gets N2 grants.
	expectedSessionColumns = []string{
		"session_hash", "csrf_token_hash", "subject_id_hash", "tenant_id",
		"workspace_id", "all_scopes", "issued_at", "last_seen_at",
		"idle_expires_at", "absolute_expires_at", "revoked_at",
	}
)

const (
	// quarantineDBPrefixLen is the left() width the guard compares.
	quarantineDBPrefixLen = 23
	// quarantineSQLState is the SQLSTATE every guard refusal raises.
	quarantineSQLState = "55000"
)

// sqlStateByCondition maps the PL/pgSQL condition names the guard may
// use to their SQLSTATE (PostgreSQL docs, Appendix A). A condition not
// listed fails the pin instead of being guessed.
var sqlStateByCondition = map[string]string{
	"object_not_in_prerequisite_state": "55000",
	"55000":                            "55000",
}

var (
	spaceRun        = regexp.MustCompile(`\s+`)
	guardPrefixRe   = regexp.MustCompile(`IF left\(current_database\(\), (\d+)\) <> '([^']*)' THEN`)
	guardRelkindRe  = regexp.MustCompile(`c\.relkind IN \(([^)]*)\)`)
	guardTablesRe   = regexp.MustCompile(`AND NOT \(n\.nspname = '([^']*)' AND c\.relname IN \(([^)]*)\)\)`)
	guardTargetRe   = regexp.MustCompile(`a\.attrelid = pg_catalog\.to_regclass\('([^']*)'\)`)
	guardColumnsRe  = regexp.MustCompile(`a\.attname NOT IN \(([^)]*)\)`)
	guardRaiseRe    = regexp.MustCompile(`RAISE EXCEPTION '([^']*)'`)
	guardErrcodeRe  = regexp.MustCompile(`USING ERRCODE = '([^']*)'`)
	guardIfRe       = regexp.MustCompile(`IF ([^;]*?) THEN`)
	whereClauseRe   = regexp.MustCompile(`WHERE (.*?) ORDER BY 1 LIMIT 1;`)
	createTableRe   = regexp.MustCompile(`(?m)^CREATE TABLE IF NOT EXISTS ([a-z_]+) \($`)
	sessionCreateRe = regexp.MustCompile(`(?s)CREATE TABLE IF NOT EXISTS browser_sessions \(\n(.*?)\n\);`)
)

// normalizedGuard returns 001's guard with every whitespace run folded
// to one space, so multi-line lists parse as one clause. The
// byte-identity test carries the result to 002-005.
func normalizedGuard(t *testing.T) string {
	t.Helper()
	return spaceRun.ReplaceAllString(guardBlock(t, migrationFiles(t)[0]), " ")
}

// onlyMatch returns the submatches of the single match of re in s and
// fails unless there is exactly one, so a second (shadow) clause
// cannot hide a widened one.
func onlyMatch(t *testing.T, re *regexp.Regexp, s string) []string {
	t.Helper()
	all := re.FindAllStringSubmatch(s, -1)
	if len(all) != 1 {
		t.Fatalf("guard has %d matches for %s, want exactly 1", len(all), re)
	}
	return all[0]
}

// quotedList parses a SQL list of single-quoted literals, failing on
// any element that is not one plain literal.
func quotedList(t *testing.T, list string) []string {
	t.Helper()
	var out []string
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimSpace(item)
		if len(item) < 2 || item[0] != '\'' || item[len(item)-1] != '\'' || strings.Count(item, "'") != 2 {
			t.Fatalf("list element %q is not a single quoted literal", item)
		}
		out = append(out, item[1:len(item)-1])
	}
	return out
}

// assertSameSet fails unless got and want hold the same names with no
// duplicates.
func assertSameSet(t *testing.T, what string, got, want []string) {
	t.Helper()
	g, w := slices.Clone(got), slices.Clone(want)
	slices.Sort(g)
	slices.Sort(w)
	if len(slices.Compact(slices.Clone(g))) != len(g) {
		t.Fatalf("%s has duplicates: %v", what, got)
	}
	if !slices.Equal(g, w) {
		t.Fatalf("%s = %v, want exactly %v", what, g, w)
	}
}

// TestQuarantine_GuardPinsDatabasePrefix pins the database-name check:
// the left() width equals the prefix length, and the prefix is the
// one the fixtures create.
func TestQuarantine_GuardPinsDatabasePrefix(t *testing.T) {
	t.Parallel()
	m := onlyMatch(t, guardPrefixRe, normalizedGuard(t))
	width, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("left() width %q: %v", m[1], err)
	}
	const wantPrefix = "eshu_api_n2_quarantine_"
	if m[2] != wantPrefix {
		t.Fatalf("guard prefix = %q, want %q", m[2], wantPrefix)
	}
	if quarantineDBPrefix != m[2] {
		t.Fatalf("fixture prefix %q differs from guard prefix %q", quarantineDBPrefix, m[2])
	}
	if width != quarantineDBPrefixLen || width != len(m[2]) {
		t.Fatalf("guard compares left(current_database(), %d), want %d = len(%q)", width, quarantineDBPrefixLen, m[2])
	}
}

// TestQuarantine_GuardPinsTableAllowlist pins the foreign-table check:
// only the four N2/N5 public tables are allowed, every user schema is
// scanned, and the allowlist equals the tables 001-005 create.
func TestQuarantine_GuardPinsTableAllowlist(t *testing.T) {
	t.Parallel()
	guard := normalizedGuard(t)
	m := onlyMatch(t, guardTablesRe, guard)
	if m[1] != "public" {
		t.Fatalf("allowlist schema = %q, want public", m[1])
	}
	tables := quotedList(t, m[2])
	assertSameSet(t, "guard table allowlist", tables, expectedAllowlistTables)
	assertSameSet(t, "guard relkind list", quotedList(t, onlyMatch(t, guardRelkindRe, guard)[1]), []string{"r", "p"})

	var created []string
	for _, f := range migrationFiles(t) {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		for _, c := range createTableRe.FindAllStringSubmatch(string(raw), -1) {
			created = append(created, c[1])
		}
	}
	assertSameSet(t, "tables created by 001-005", created, expectedAllowlistTables)

	wheres := whereClauseRe.FindAllStringSubmatch(guard, -1)
	if len(wheres) != 2 {
		t.Fatalf("guard has %d catalog queries, want 2 (tables, columns)", len(wheres))
	}
	wantWhere := "c.relkind IN ('r', 'p') AND n.nspname <> 'information_schema' AND left(n.nspname, 3) <> 'pg_' " +
		"AND NOT (n.nspname = 'public' AND c.relname IN ('" + strings.Join(expectedAllowlistTables, "', '") + "'))"
	if wheres[0][1] != wantWhere {
		t.Fatalf("foreign-table WHERE drifted:\n got: %s\nwant: %s", wheres[0][1], wantWhere)
	}
}

// TestQuarantine_GuardPinsSessionColumns pins the browser_sessions
// column check to the eleven columns 001 creates: the literal list,
// the guard list and the parsed CREATE TABLE must all agree.
func TestQuarantine_GuardPinsSessionColumns(t *testing.T) {
	t.Parallel()
	guard := normalizedGuard(t)
	if got := onlyMatch(t, guardTargetRe, guard)[1]; got != "public.browser_sessions" {
		t.Fatalf("column check targets %q, want public.browser_sessions", got)
	}
	cols := quotedList(t, onlyMatch(t, guardColumnsRe, guard)[1])
	assertSameSet(t, "guard browser_sessions columns", cols, expectedSessionColumns)

	raw, err := os.ReadFile(filepath.Join("migrations", "001_session_tables.sql"))
	if err != nil {
		t.Fatalf("read 001: %v", err)
	}
	body := onlyMatch(t, sessionCreateRe, string(raw))[1]
	var created []string
	for _, line := range strings.Split(body, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "--") {
			continue
		}
		switch strings.ToUpper(fields[0]) {
		case "PRIMARY", "CONSTRAINT", "UNIQUE", "CHECK", "FOREIGN", "EXCLUDE":
			t.Fatalf("001 browser_sessions carries a table constraint %q: extend this parse first", line)
		}
		created = append(created, fields[0])
	}
	if !slices.Equal(created, expectedSessionColumns) {
		t.Fatalf("001 creates browser_sessions columns %v, want %v", created, expectedSessionColumns)
	}

	wheres := whereClauseRe.FindAllStringSubmatch(guard, -1)
	if len(wheres) != 2 {
		t.Fatalf("guard has %d catalog queries, want 2 (tables, columns)", len(wheres))
	}
	wantWhere := "a.attrelid = pg_catalog.to_regclass('public.browser_sessions') AND a.attnum > 0 AND NOT a.attisdropped " +
		"AND a.attname NOT IN ('" + strings.Join(expectedSessionColumns, "', '") + "')"
	if wheres[1][1] != wantWhere {
		t.Fatalf("foreign-column WHERE drifted:\n got: %s\nwant: %s", wheres[1][1], wantWhere)
	}
}

// TestQuarantine_GuardPinsRefusals pins the three refusal branches:
// each IF raises, every raise names #482, and every raise carries
// SQLSTATE 55000.
func TestQuarantine_GuardPinsRefusals(t *testing.T) {
	t.Parallel()
	guard := normalizedGuard(t)
	var conds []string
	for _, m := range guardIfRe.FindAllStringSubmatch(guard, -1) {
		conds = append(conds, m[1])
	}
	wantConds := []string{
		"left(current_database(), 23) <> 'eshu_api_n2_quarantine_'",
		"foreign_rel IS NOT NULL",
		"foreign_col IS NOT NULL",
	}
	if !slices.Equal(conds, wantConds) {
		t.Fatalf("guard IF conditions = %q, want %q", conds, wantConds)
	}
	raises := guardRaiseRe.FindAllStringSubmatch(guard, -1)
	codes := guardErrcodeRe.FindAllStringSubmatch(guard, -1)
	if len(raises) != len(wantConds) || len(codes) != len(wantConds) {
		t.Fatalf("guard has %d RAISE and %d ERRCODE, want %d of each", len(raises), len(codes), len(wantConds))
	}
	for _, r := range raises {
		if !strings.Contains(r[1], "eshu-hq/eshu-api#482") {
			t.Fatalf("refusal message %q does not name eshu-hq/eshu-api#482", r[1])
		}
	}
	for _, c := range codes {
		if got := sqlStateByCondition[c[1]]; got != quarantineSQLState {
			t.Fatalf("refusal ERRCODE %q maps to SQLSTATE %q, want %s", c[1], got, quarantineSQLState)
		}
	}
}
