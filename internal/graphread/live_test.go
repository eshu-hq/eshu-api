// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// accessModeCode is the status the server answers for a write run in a
// READ-mode transaction.
const accessModeCode = "Neo.ClientError.Statement.AccessMode"

// liveCredentials reads the rest of the fixture environment. The URI stays
// in TestLiveGraphReadProof itself: the CI live-neo4j lane requires every
// line that names it to sit in a Test function it lists and runs
// (eshu-hq/eshu-api#543). The proof runs against a throwaway Community
// neo4j-community-2026.08.1 container only (the CI service container or the
// CONTRIBUTING.md local command), never against ops-qa.
func liveCredentials() (user, pass, database string) {
	user = strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_USERNAME"))
	pass = os.Getenv("ESHU_TEST_NEO4J_PASSWORD")
	database = strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_DATABASE"))
	if database == "" {
		database = "neo4j"
	}
	return user, pass, database
}

// liveExec runs one statement in a write session and returns the first
// column of the first record, if any. Test-only: non-test code never opens
// a write session.
func liveExec(ctx context.Context, t *testing.T, driver neo4j.DriverWithContext, database, cypher string, params map[string]any) any {
	t.Helper()
	session := driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: database})
	defer func() { _ = session.Close(ctx) }()
	result, err := session.Run(ctx, cypher, params)
	if err != nil {
		t.Fatalf("exec %q: %v", cypher, err)
	}
	records, err := result.Collect(ctx)
	if err != nil {
		t.Fatalf("collect %q: %v", cypher, err)
	}
	if len(records) == 0 || len(records[0].Values) == 0 {
		return nil
	}
	return records[0].Values[0]
}

// TestLiveGraphReadProof is the container proof for controls (a) and (b):
// (1) the allowlisted statement runs through the real driver glue on a
// fixture; (2) a raw READ-mode CREATE is rejected by the server with
// Neo.ClientError.Statement.AccessMode and the node count is unchanged.
// Part (2) uses a raw driver session on purpose: Runner cannot send a
// CREATE at all, so this shows what the server enforces under AccessModeRead
// independent of the allowlist. It is evidence for defense in depth, not a
// claim that read mode is the security boundary.
func TestLiveGraphReadProof(t *testing.T) {
	uri := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if uri == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: graph-read live proof needs a local neo4j container")
	}
	user, pass, database := liveCredentials()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	raw, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw driver: %v", err)
	}
	defer func() { _ = raw.Close(ctx) }()

	repoID := fmt.Sprintf("graphread-proof-%d-%d", os.Getpid(), time.Now().UTC().UnixNano())
	liveExec(ctx, t, raw, database, `
CREATE (r:Repository {id: $id})
CREATE (r)-[:REPO_CONTAINS]->(a:File {relative_path: 'a.go'})
CREATE (r)-[:REPO_CONTAINS]->(b:File {relative_path: 'b.go'})
CREATE (a)-[:CONTAINS]->(:Function {name: 'f1'})
CREATE (a)-[:CONTAINS]->(:Function {name: 'f2'})`, map[string]any{"id": repoID})
	defer liveExec(ctx, t, raw, database, `
MATCH (r:Repository {id: $id})-[:REPO_CONTAINS]->(f:File)
OPTIONAL MATCH (f)-[:CONTAINS]->(e:Function)
DETACH DELETE e, f, r`, map[string]any{"id": repoID})

	t.Run("allowlisted statement reads the fixture", func(t *testing.T) {
		cfg, enabled, err := LoadConfig(envMap(map[string]string{
			EnvURI: uri, EnvUsername: user, EnvPassword: pass, EnvDatabase: database,
		}), "neo4j")
		if err != nil || !enabled {
			t.Fatalf("LoadConfig: (%v, %v)", enabled, err)
		}
		runner, err := Open(cfg)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() { _ = runner.Close(ctx) }()

		readCtx, cancelRead := context.WithTimeout(ctx, 20*time.Second)
		defer cancelRead()
		rows, err := runner.Run(readCtx, AllowedStatement, map[string]any{AllowedParamKey: repoID})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		got := map[string]int64{}
		for _, row := range rows {
			rel, _ := row["rel"].(string)
			n, _ := row["entities"].(int64)
			got[rel] = n
		}
		if len(got) != 2 || got["a.go"] != 2 || got["b.go"] != 0 {
			t.Fatalf("rows = %v, want a.go:2 b.go:0", rows)
		}
	})

	t.Run("raw READ-mode CREATE is rejected by the server", func(t *testing.T) {
		count := func() int64 {
			n, _ := liveExec(ctx, t, raw, database, "MATCH (n:GraphReadProbe) RETURN count(n)", nil).(int64)
			return n
		}
		before := count()

		session := raw.NewSession(ctx, sessionConfig(database))
		defer func() { _ = session.Close(ctx) }()
		result, err := session.Run(ctx, "CREATE (n:GraphReadProbe {k: 'x'}) RETURN n", nil)
		if err == nil {
			_, err = result.Collect(ctx)
		}
		var dbErr *neo4j.Neo4jError
		if !errors.As(err, &dbErr) || dbErr.Code != accessModeCode {
			t.Fatalf("READ-mode CREATE error = %v, want a Neo4jError with code %s", err, accessModeCode)
		}
		if after := count(); after != before {
			t.Fatalf("node count %d -> %d: the rejected CREATE changed the graph", before, after)
		}
	})
}
