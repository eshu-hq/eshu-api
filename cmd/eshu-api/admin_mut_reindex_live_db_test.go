// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
)

// Helpers of TestAdminMutationReindexLive. The fixture SQL below seeds
// rows only; the statements the lane runs are core's own, behind the
// mounted handler. The seed shapes follow core's
// go/internal/core/admin/mutation/header_key_fixture_test.go
// (seedReindex) at the pinned parent.

// reindexFieldScopes names one git default-branch scope per catalog
// matcher form, plus the refusal fixtures. Every matchable value is
// unique across every seeded row, so each single-form selector resolves
// to exactly one scope.
type reindexFieldScopes struct {
	byRepoID, byScopeID, byName, byRepoName, byRepoSlug, byPath, byLocalPath string
	byRepoIDName, byRepoNameName                                             string // display names, not selectors
	plainScope, plainName                                                    string // repository kind, non-git scope id
	otherScope, otherName                                                    string // non-repository kind
	ambA, ambB, ambName                                                      string // ambiguous pair sharing one name
}

// reindexSeed plants seven git default-branch scopes (one per
// MatchRepositories disjunct), a non-git repository scope, a
// non-repository scope, and an ambiguous name pair, all under prefix.
// The payload carries every catalog field with a distinct value, so one
// selector form resolves one scope and no other.
func reindexSeed(t *testing.T, db *retireLiveDB, prefix string) reindexFieldScopes {
	t.Helper()
	now := time.Now().UTC()
	s := reindexFieldScopes{
		byRepoID: "git-repository-scope:" + prefix + "-a", byScopeID: "git-repository-scope:" + prefix + "-b",
		byName: "git-repository-scope:" + prefix + "-c", byRepoName: "git-repository-scope:" + prefix + "-d",
		byRepoSlug: "git-repository-scope:" + prefix + "-e", byPath: "git-repository-scope:" + prefix + "-f",
		byLocalPath:  "git-repository-scope:" + prefix + "-g",
		byRepoIDName: prefix + "-name-a", byRepoNameName: prefix + "-name-d",
		plainScope: prefix + "-plain", plainName: prefix + "-plain-name",
		otherScope: prefix + "-other", otherName: prefix + "-other-name",
		ambA: "git-repository-scope:" + prefix + "-amb-a", ambB: "git-repository-scope:" + prefix + "-amb-b",
		ambName: prefix + "-amb-name",
	}
	put := func(scopeID, kind string, payload map[string]string) {
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
    partition_key, observed_at, ingested_at, status, payload)
VALUES ($1, $2, 'git', $1, 'git', $1, $3, $3, 'active', $4::jsonb)`, scopeID, kind, now, string(encoded))
	}
	git := func(scopeID, repoID, name, repoName, repoSlug, path, localPath string) {
		put(scopeID, "repository", map[string]string{
			"repo_id": repoID, "name": name, "repo_name": repoName,
			"repo_slug": repoSlug, "path": path, "local_path": localPath,
		})
	}
	git(s.byRepoID, prefix+"-rid-a", prefix+"-name-a", prefix+"-rn-a", prefix+"-slug-a", "/srv/"+prefix+"-a", "/data/"+prefix+"-a")
	git(s.byScopeID, prefix+"-rid-b", prefix+"-name-b", prefix+"-rn-b", prefix+"-slug-b", "/srv/"+prefix+"-b", "/data/"+prefix+"-b")
	git(s.byName, prefix+"-rid-c", prefix+"-name-c", prefix+"-rn-c", prefix+"-slug-c", "/srv/"+prefix+"-c", "/data/"+prefix+"-c")
	git(s.byRepoName, prefix+"-rid-d", prefix+"-name-d", prefix+"-rn-d", prefix+"-slug-d", "/srv/"+prefix+"-d", "/data/"+prefix+"-d")
	git(s.byRepoSlug, prefix+"-rid-e", prefix+"-name-e", prefix+"-rn-e", prefix+"-slug-e", "/srv/"+prefix+"-e", "/data/"+prefix+"-e")
	git(s.byPath, prefix+"-rid-f", prefix+"-name-f", prefix+"-rn-f", prefix+"-slug-f", "/srv/"+prefix+"-f", "/data/"+prefix+"-f")
	git(s.byLocalPath, prefix+"-rid-g", prefix+"-name-g", prefix+"-rn-g", prefix+"-slug-g", "/srv/"+prefix+"-g", "/data/"+prefix+"-g")
	put(s.plainScope, "repository", map[string]string{"repo_id": prefix + "-rid-plain", "name": s.plainName})
	put(s.otherScope, "snapshot", map[string]string{"repo_id": prefix + "-rid-other", "name": s.otherName})
	git(s.ambA, prefix+"-rid-amb-a", s.ambName, prefix+"-rn-amb-a", prefix+"-slug-amb-a", "/srv/"+prefix+"-amb-a", "/data/"+prefix+"-amb-a")
	git(s.ambB, prefix+"-rid-amb-b", s.ambName, prefix+"-rn-amb-b", prefix+"-slug-amb-b", "/srv/"+prefix+"-amb-b", "/data/"+prefix+"-amb-b")
	db.exec(t, `ANALYZE ingestion_scopes, runtime_ingester_control, repository_reindex_requests`)
	return s
}

// reindexSelectors returns one resolving selector per matcher form, in
// the same order as the scopes of reindexSeed.
func reindexSelectors(prefix string, s reindexFieldScopes) []string {
	return []string{
		prefix + "-rid-a", s.byScopeID, prefix + "-name-c", prefix + "-rn-d",
		prefix + "-slug-e", "/srv/" + prefix + "-f", "/data/" + prefix + "-g",
	}
}

// reindexGitScopes returns the seven git scope ids of reindexSeed.
func reindexGitScopes(s reindexFieldScopes) []string {
	return []string{s.byRepoID, s.byScopeID, s.byName, s.byRepoName, s.byRepoSlug, s.byPath, s.byLocalPath}
}

// reindexFleetWatermark reads the repository ingester's fleet watermark,
// or the zero time when it has none.
func reindexFleetWatermark(t *testing.T, db *retireLiveDB) time.Time {
	t.Helper()
	var at time.Time
	if err := db.admin.QueryRow(db.ctx, `SELECT COALESCE(reindex_request_requested_at, '0001-01-01'::timestamptz)
FROM runtime_ingester_control WHERE ingester = 'repository'`).Scan(&at); err != nil {
		t.Fatalf("read fleet watermark: %v", err)
	}
	return at.UTC()
}

// reindexRepoWatermarks reads repository_reindex_requests rows of scopes.
func reindexRepoWatermarks(t *testing.T, db *retireLiveDB, scopes []string) map[string]string {
	t.Helper()
	rows, err := db.admin.Query(db.ctx, `SELECT scope_id, to_char(requested_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US')
FROM repository_reindex_requests WHERE scope_id = ANY($1)`, scopes)
	if err != nil {
		t.Fatalf("read repository watermarks: %v", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, at string
		if err := rows.Scan(&id, &at); err != nil {
			t.Fatal(err)
		}
		out[id] = at
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// reindexLaneEnv is the ON reindex lane environment over the two role
// DSNs. Every lane flag is cleared first, so a flag another test set in
// this process never turns a second lane on, and the auth compute flag is
// off. The replay lane stays off unless replayWriter is non-empty, for
// the shared-ledger cross checks.
func reindexLaneEnv(writerDSN, auditDSN, replayWriter string) map[string]string {
	env := map[string]string{}
	for _, op := range api.AdminMutationOps() {
		env[api.AdminMutationComputeEnvVar(op)] = ""
	}
	for k, v := range map[string]string{
		reindexFlag:               "true",
		reindexWriterDSNEnv:       writerDSN,
		reindexWriterMaxConnsEnv:  "",
		replayFlag:                "",
		replayWriterDSNEnv:        replayWriter,
		replayWriterMaxConnsEnv:   "",
		retireAuditDSNEnv:         auditDSN,
		retireAuditMaxConnsEnv:    "",
		"ESHU_API_AUTH_COMPUTE":   "",
		"ESHU_LOCAL_AUTH":         "",
		"ESHU_API_ADMIN_READ_DSN": "",
		"ESHU_API_AUTH_READ_DSN":  "",
	} {
		env[k] = v
	}
	if replayWriter != "" {
		env[replayFlag] = "true"
	}
	return env
}

// reindexAnswer is one lane answer: the status, the raw body, and the
// body decoded as a JSON object when it is one.
type reindexAnswer struct {
	code int
	raw  string
	body map[string]any
}

// reindexEntries returns "scope_id@repository_id" for each repository of
// a repository-scope answer, in answer order.
func reindexEntries(a reindexAnswer) []string {
	repos, _ := a.body["repositories"].([]any)
	out := make([]string, 0, len(repos))
	for _, raw := range repos {
		entry, _ := raw.(map[string]any)
		out = append(out, fmt.Sprintf("%v@%v", entry["scope_id"], entry["repository_id"]))
	}
	return out
}

// reindexPost sends body (a JSON-marshalled value, or a raw string) to
// path through h with the shared key and no idempotency key.
func reindexPost(h http.Handler, path string, body any) reindexAnswer {
	return reindexPostKey(h, path, "key", "", body)
}

// reindexPostKey sends body to path through h with the shared key and the
// given Idempotency-Key header (absent when idem is empty).
func reindexPostKey(h http.Handler, path, key, idem string, body any) reindexAnswer {
	payload, ok := body.(string)
	if !ok {
		b, _ := json.Marshal(body)
		payload = string(b)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	a := reindexAnswer{code: rec.Code, raw: strings.TrimSpace(rec.Body.String())}
	_ = json.Unmarshal([]byte(a.raw), &a.body)
	return a
}

// reindexFleetBody is a fleet request body.
func reindexFleetBody() map[string]any {
	return map[string]any{}
}

// reindexRepoBody is a repository request body for selectors.
func reindexRepoBody(selectors []string) map[string]any {
	return map[string]any{"scope": "repository", "repositories": selectors}
}
