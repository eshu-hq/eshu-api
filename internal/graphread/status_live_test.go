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

// TestLiveStatusGraphProof is the container proof for the status
// adapter (PR5): every allowlisted statement executes through the
// real driver over seeded graph state, the repository counts and
// the Detect answers move with the seed, and the scoped count
// statement is refused before the driver. It runs against a
// throwaway Community container only (the CI service container or
// the CONTRIBUTING.md local command), never against ops-qa. Not
// parallel with TestLiveGraphReadProof: both count Repository
// nodes deployment-wide, so each reads a baseline first instead
// of assuming an empty graph.
func TestLiveStatusGraphProof(t *testing.T) {
	uri := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if uri == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: status graph live proof needs a local neo4j container")
	}
	user, pass, database := liveCredentials()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	raw, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw driver: %v", err)
	}
	defer func() { _ = raw.Close(ctx) }()

	cfg, enabled, err := LoadConfig(envMap(map[string]string{
		EnvURI: uri, EnvUsername: user, EnvPassword: pass, EnvDatabase: database,
	}), "neo4j")
	if err != nil || !enabled {
		t.Fatalf("LoadConfig: (%v, %v)", enabled, err)
	}
	runner, err := OpenStatus(cfg)
	if err != nil {
		t.Fatalf("OpenStatus: %v", err)
	}
	defer func() { _ = runner.Close(ctx) }()
	readCtx, cancelRead := context.WithTimeout(ctx, 30*time.Second)
	defer cancelRead()

	count := func() int64 {
		t.Helper()
		row, err := runner.RunSingle(readCtx, StatusRepositoryCountCypher, nil)
		if err != nil {
			t.Fatalf("count RunSingle: %v", err)
		}
		n, _ := row["count"].(int64)
		return n
	}
	byState := func() (indexed, stub int64) {
		t.Helper()
		rows, err := runner.Run(readCtx, statusCountByStateCypher, nil)
		if err != nil {
			t.Fatalf("by-state Run: %v", err)
		}
		for _, row := range rows {
			n, _ := row["count"].(int64)
			if row["src"] == "projector/canonical" {
				indexed += n
			} else {
				stub += n
			}
		}
		return indexed, stub
	}

	baseCount := count()
	baseIndexed, baseStub := byState()

	suffix := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UTC().UnixNano())
	repoID := "status-proof-repo-" + suffix
	name := "status-proof-api-" + suffix
	candidateID := "workload:" + name
	twinID := "workload:" + repoID + ":" + name
	seedIDs := map[string]any{"repo": repoID, "name": name, "cand": candidateID, "twin": twinID}
	liveExec(ctx, t, raw, database, `
CREATE (r:Repository {id: $repo, evidence_source: 'projector/canonical'})
CREATE (s:Repository {id: $repo + '-stub', evidence_source: 'stub'})
CREATE (c:Repository {id: $repo + '-canon2', evidence_source: 'projector/canonical'})
CREATE (w:Workload {id: $cand, name: $name, repo_id: $repo})
CREATE (tw:Workload {id: $twin, name: $name, repo_id: $repo, generation_id: 'gen-1'})
CREATE (r)-[:DEFINES]->(tw)
CREATE (r)-[:DEFINES]->(w)`, seedIDs)
	defer liveExec(ctx, t, raw, database, `
MATCH (n) WHERE n.id IN [$repo, $repo + '-stub', $repo + '-canon2', $cand, $twin] DETACH DELETE n`, seedIDs)

	t.Run("counts move with the seed", func(t *testing.T) {
		if got := count(); got != baseCount+3 {
			t.Fatalf("repository count = %d, want baseline %d + 3 seeded", got, baseCount)
		}
		indexed, stub := byState()
		if indexed != baseIndexed+2 || stub != baseStub+1 {
			t.Fatalf("by-state = (indexed %d, stub %d), want (%d, %d)", indexed, stub, baseIndexed+2, baseStub+1)
		}
	})

	t.Run("detect statements answer the leftover fixture", func(t *testing.T) {
		page, err := runner.Run(readCtx, statusCandidatePageCypher, map[string]any{"after": "", "limit": 501})
		if err != nil {
			t.Fatalf("candidate page: %v", err)
		}
		found := false
		for _, row := range page {
			if row["id"] == candidateID {
				found = true
				if row["name"] != name || row["repo_id"] != repoID {
					t.Errorf("candidate row = %v, want name/repo of the seed", row)
				}
			}
		}
		if !found {
			t.Fatalf("candidate page %v lacks the seeded leftover %s", page, candidateID)
		}
		for _, stmt := range []string{statusInstanceEdgeCypher, statusInstancePropertyCypher} {
			rows, err := runner.Run(readCtx, stmt, map[string]any{"ids": []string{candidateID}})
			if err != nil || len(rows) != 0 {
				t.Errorf("instance read = (%v, %v), want no instance for the leftover", rows, err)
			}
		}
		twins, err := runner.Run(readCtx, statusTwinCypher, map[string]any{"twin_ids": []string{twinID}})
		if err != nil || len(twins) != 1 || twins[0]["id"] != twinID || twins[0]["repo_id"] != repoID {
			t.Fatalf("twin read = (%v, %v), want the seeded scoped twin", twins, err)
		}
		rels, err := runner.Run(readCtx, statusRelationshipsCypher, map[string]any{"ids": []string{candidateID}})
		if err != nil || len(rels) != 1 || rels[0]["type"] != "DEFINES" || rels[0]["outgoing"] != false || rels[0]["other_id"] != repoID {
			t.Fatalf("relationships = (%v, %v), want the incoming DEFINES from the seed repo", rels, err)
		}
		// An instance appears: the leftover verdict inputs flip.
		liveExec(ctx, t, raw, database, `
MATCH (w:Workload {id: $cand}) CREATE (i:WorkloadInstance {id: $cand + '-inst', workload_id: $cand})-[:INSTANCE_OF]->(w)`, seedIDs)
		defer liveExec(ctx, t, raw, database, `MATCH (i:WorkloadInstance {id: $cand + '-inst'}) DETACH DELETE i`, seedIDs)
		for _, stmt := range []string{statusInstanceEdgeCypher, statusInstancePropertyCypher} {
			rows, err := runner.Run(readCtx, stmt, map[string]any{"ids": []string{candidateID}})
			if err != nil || len(rows) != 1 || rows[0]["id"] != candidateID {
				t.Errorf("instance read after instance seed = (%v, %v), want the candidate named", rows, err)
			}
		}
	})

	t.Run("scoped and write statements are refused before the driver", func(t *testing.T) {
		if _, err := runner.RunSingle(readCtx, "MATCH (r:Repository) WHERE (r.id IN $allowed_repository_ids OR r.id IN $allowed_scope_ids) RETURN count(r) AS count",
			map[string]any{"allowed_repository_ids": []string{repoID}, "allowed_scope_ids": []string{}}); !errors.Is(err, ErrStatusStatementNotAllowed) {
			t.Fatalf("scoped count = %v, want ErrStatusStatementNotAllowed", err)
		}
		if _, err := runner.Run(readCtx, "MATCH (n) DETACH DELETE n", nil); !errors.Is(err, ErrStatusStatementNotAllowed) {
			t.Fatalf("write = %v, want ErrStatusStatementNotAllowed", err)
		}
		if got := count(); got != baseCount+3 {
			t.Fatalf("count after refused write = %d, want unchanged %d", got, baseCount+3)
		}
	})
}
