// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// reviewedStatement is the reviewed, pinned text of the allowlisted
// statement (apilib admin/deltaunion_check.go). AllowedStatement aliases
// the apilib constant, so comparing the two would be vacuous; this literal
// is the independent second copy that makes an apilib change fail a test.
const reviewedStatement = "MATCH (r:Repository {id: $repo_id})-[:REPO_CONTAINS]->(f:File)\n" +
	"OPTIONAL MATCH (f)-[:CONTAINS]->(e:Function)\n" +
	"RETURN f.relative_path AS rel, count(e) AS entities"

// TestAllowlistedStatementIsTheReviewedLiteral pins control (a): the one
// accepted statement is byte for byte the statement that was reviewed. An
// apilib bump that changes the Cypher fails here and needs a reviewed
// re-pin of reviewedStatement in the same change.
func TestAllowlistedStatementIsTheReviewedLiteral(t *testing.T) {
	t.Parallel()

	if AllowedStatement != reviewedStatement {
		t.Fatalf("an apilib bump changed the delta-union statement; review it and re-pin reviewedStatement:\n got: %q\nwant: %q",
			AllowedStatement, reviewedStatement)
	}
	if AllowedParamKey != "repo_id" {
		t.Fatalf("AllowedParamKey = %q, want repo_id", AllowedParamKey)
	}
	if !strings.Contains(AllowedStatement, "$"+AllowedParamKey) {
		t.Fatalf("statement does not bind $%s", AllowedParamKey)
	}
	if got := strings.Count(AllowedStatement, "$"); got != 1 {
		t.Fatalf("statement has %d bind markers, want exactly 1", got)
	}
}

// TestCheckRequest_RefusesEverythingElse pins the exact-match rule.
func TestCheckRequest_RefusesEverythingElse(t *testing.T) {
	t.Parallel()

	good := map[string]any{AllowedParamKey: "repo-1"}
	if err := checkRequest(AllowedStatement, good); err != nil {
		t.Fatalf("allowlisted request refused: %v", err)
	}
	statements := []string{
		"",
		AllowedStatement + " ",
		" " + AllowedStatement,
		AllowedStatement + "\n",
		strings.ToLower(AllowedStatement),
		strings.ReplaceAll(AllowedStatement, "\n", " "),
		AllowedStatement + " LIMIT 1",
		"MATCH (n) RETURN n",
		"CREATE (n:Probe) RETURN n",
		"MATCH (n) DETACH DELETE n",
		AllowedStatement + "; MATCH (n) DETACH DELETE n",
	}
	for _, stmt := range statements {
		err := checkRequest(stmt, good)
		if !errors.Is(err, ErrStatementNotAllowed) {
			t.Fatalf("checkRequest(%q) = %v, want ErrStatementNotAllowed", stmt, err)
		}
	}
	for _, id := range []string{"  ", "repo 1", " r "} {
		if err := checkRequest(AllowedStatement, map[string]any{AllowedParamKey: id}); err != nil {
			t.Fatalf("checkRequest(repo_id=%q) = %v, want accepted (a non-empty id is data)", id, err)
		}
	}
	badParams := []map[string]any{
		nil,
		{},
		{"other": "x"},
		{AllowedParamKey: ""},
		{AllowedParamKey: 7},
		{AllowedParamKey: "r", "extra": "x"},
	}
	for _, params := range badParams {
		if err := checkRequest(AllowedStatement, params); !errors.Is(err, ErrParamsNotAllowed) {
			t.Fatalf("checkRequest(params=%v) = %v, want ErrParamsNotAllowed", params, err)
		}
	}
}

// TestRunner_RefusesBeforeTheDriver pins control (a): a refused statement
// or params never reach the session factory, and emit no span.
func TestRunner_RefusesBeforeTheDriver(t *testing.T) {
	t.Parallel()

	fake := &fakeFactory{}
	runner, err := NewRunner(fake, testConfig(t))
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ctx, rec := withRecorder(ctx)

	for _, stmt := range []string{"CREATE (n:Probe)", "MATCH (n) RETURN n", AllowedStatement + " "} {
		_, err := runner.Run(ctx, stmt, map[string]any{AllowedParamKey: "r"})
		if !errors.Is(err, ErrStatementNotAllowed) {
			t.Fatalf("Run(%q) = %v, want ErrStatementNotAllowed", stmt, err)
		}
	}
	if _, err := runner.Run(ctx, AllowedStatement, map[string]any{"x": 1}); !errors.Is(err, ErrParamsNotAllowed) {
		t.Fatalf("Run with bad params = %v, want ErrParamsNotAllowed", err)
	}
	if fake.sessionsOpened() != 0 || fake.runCalls() != 0 {
		t.Fatalf("driver reached: sessions=%d runs=%d, want zero", fake.sessionsOpened(), fake.runCalls())
	}
	if n := len(rec.Snapshot()); n != 0 {
		t.Fatalf("refused calls emitted %d spans, want 0", n)
	}
}

// TestAllowlistedStatementIsReadOnly pins control (c): the allowlisted
// statement carries none of the write-capable constructs.
func TestAllowlistedStatementIsReadOnly(t *testing.T) {
	t.Parallel()

	if got := cypherWriteFindings(AllowedStatement); len(got) != 0 {
		t.Fatalf("allowlisted statement carries write constructs %v", got)
	}
}

// TestCypherWriteFindings_TokenAware documents and pins the rule: whole
// word, case-insensitive, head-of-chain only, literals and comments
// ignored.
func TestCypherWriteFindings_TokenAware(t *testing.T) {
	t.Parallel()

	flagged := map[string]string{
		"CREATE (n)":                        "CREATE",
		"create (n)":                        "CREATE",
		"MERGE (n)":                         "MERGE",
		"MATCH (n) SET n.x = 1":             "SET",
		"MATCH (n) set n.x = 1":             "SET",
		"MATCH (n) DELETE n":                "DELETE",
		"MATCH (n) REMOVE n.x":              "REMOVE",
		"MATCH (n) DETACH DELETE n":         "DETACH",
		"FOREACH (x IN [1] | CREATE ())":    "FOREACH",
		"CALL db.labels()":                  "CALL",
		"LOAD CSV FROM 'x' AS r":            "LOAD CSV",
		"load   csv from 'x' as r":          "LOAD CSV",
		"RETURN apoc.cypher.run('x', {})":   "apoc.",
		"RETURN APOC.text.join([], ',')":    "apoc.",
		"RETURN dbms.components()":          "dbms.",
		"MATCH (n) ON CREATE SET n.x = 1":   "CREATE",
		"MATCH (n:SET) RETURN n":            "SET",
		"MATCH (n) RETURN n // ok\nSET n.x": "SET",
		"DROP INDEX f_idx":                  "DROP",
		"drop constraint c IF EXISTS":       "DROP",
		"USE neo4j MATCH (n) RETURN n":      "USE",
		"GRANT ROLE admin TO bob":           "GRANT",
		"DENY WRITE ON GRAPH * TO r":        "DENY",
		"REVOKE ROLE r FROM bob":            "REVOKE",
		"ALTER USER bob SET PASSWORD 'x'":   "ALTER",
		"RENAME ROLE a TO b":                "RENAME",
		"START DATABASE neo4j":              "START",
		"STOP DATABASE neo4j":               "STOP",
		"TERMINATE TRANSACTIONS 'x'":        "TERMINATE",
	}
	for stmt, want := range flagged {
		found := cypherWriteFindings(stmt)
		hit := false
		for _, f := range found {
			if f == want {
				hit = true
			}
		}
		if !hit {
			t.Fatalf("cypherWriteFindings(%q) = %v, want it to include %q", stmt, found, want)
		}
	}
	clean := []string{
		"MATCH (n) RETURN n.offset AS offset, n.settings AS settings",
		"MATCH (n) RETURN n.set, n.delete, n.create, n.call",
		"MATCH (n {name: 'CREATE SET DELETE'}) RETURN n",
		`MATCH (n {name: "MERGE \" CALL"}) RETURN n`,
		"MATCH (n) RETURN n /* DETACH DELETE */",
		"MATCH (n) RETURN n // CALL db.labels()",
		"MATCH (n:`SET`) RETURN n",
		"MATCH (a)-[:CONTAINS]->(b) RETURN a, count(b) AS recreate, a.apoc",
		"MATCH (n) RETURN n SKIP 1 LIMIT 2 // offsetting",
		"MATCH (n) RETURN n.dbms AS x, 12.5 AS dbms2",
		"LOAD (n)", // a bare LOAD with no CSV is not a LOAD CSV
		AllowedStatement,
	}
	for _, stmt := range clean {
		if got := cypherWriteFindings(stmt); len(got) != 0 {
			t.Fatalf("cypherWriteFindings(%q) = %v, want none", stmt, got)
		}
	}
}
