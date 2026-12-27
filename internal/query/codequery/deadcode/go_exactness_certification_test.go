// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deadcode_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/codequery/deadcode"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/code"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/repository"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/codeprovenance"
)

func TestHandleDeadCodeExactCertificationCleanAcrossAllThreeRoutes(t *testing.T) {
	t.Parallel()

	routes := []string{
		"/api/v0/code/dead-code",
		"/api/v0/code/dead-code/investigate",
		"/api/v0/code/dead-code/cross-repo",
	}
	for _, route := range routes {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			store := newCleanGoExactnessStore()
			status, resp := postExactnessRoute(t, store, route, map[string]any{"repo_id": "repo-go", "limit": 10}, nil)
			if status != http.StatusOK {
				t.Fatalf("status = %d, want 200 resp=%#v", status, resp)
			}
			truth, data, cert, blockers := certificationFromResponse(t, resp)
			if got := truth["level"]; got != string(querycontract.TruthLevelExact) {
				t.Fatalf("truth.level = %#v, want exact (blockers=%v)", got, blockers)
			}
			if got := truth["basis"]; got != string(querycontract.TruthBasisAuthoritativeGraph) {
				t.Fatalf("truth.basis = %#v, want authoritative_graph", got)
			}
			if !strings.Contains(truth["reason"].(string), "exact within the indexed corpus") {
				t.Fatalf("truth.reason = %q, want indexed-corpus scope wording", truth["reason"])
			}
			if cert["certified"] != true {
				t.Fatalf("certified = %#v, want true", cert["certified"])
			}
			if cert["scope_claim"] != "exact_within_indexed_corpus" {
				t.Fatalf("scope_claim = %#v, want exact_within_indexed_corpus", cert["scope_claim"])
			}
			if cert["consumer_coverage_complete"] != true || cert["producer_generation_complete"] != true {
				t.Fatalf("cert flags = %#v, want both true", cert)
			}
			if len(blockers) != 0 {
				t.Fatalf("blockers = %v, want empty", blockers)
			}
			analysis := data["analysis"].(map[string]any)
			maturity := analysis["dead_code_language_maturity"].(map[string]any)
			if maturity["go"] != "exact" {
				t.Fatalf("analysis.dead_code_language_maturity[go] = %#v, want exact", maturity["go"])
			}
			if route == "/api/v0/code/dead-code/investigate" {
				topMaturity := data["language_maturity"].(map[string]any)
				if topMaturity["go"] != "exact" {
					t.Fatalf("data.language_maturity[go] = %#v, want exact", topMaturity["go"])
				}
			}
		})
	}
}

func TestHandleDeadCodeExactCertificationFailClosedAllNineConditions(t *testing.T) {
	t.Parallel()

	type failCase struct {
		name        string
		route       string
		body        map[string]any
		authCtx     *auth.AuthContext
		setup       func(*exactnessDeadCodeStore)
		plainStore  bool
		wantBlocker string
	}

	cases := []failCase{
		{
			name:        "C1 unscoped scan",
			route:       "/api/v0/code/dead-code",
			body:        map[string]any{"limit": 10},
			wantBlocker: "unscoped_query",
		},
		{
			name:        "C1 unscoped investigate",
			route:       "/api/v0/code/dead-code/investigate",
			body:        map[string]any{"limit": 10},
			wantBlocker: "unscoped_query",
		},
		{
			name:  "C2 display truncated on limit=1",
			route: "/api/v0/code/dead-code",
			body:  map[string]any{"repo_id": "repo-go", "limit": 1},
			setup: func(s *exactnessDeadCodeStore) {
				s.rows = append(s.rows, map[string]any{
					"entity_id": "go-dead-2", "name": "unusedHelper2", "labels": []any{"Function"},
					"file_path": "internal/payments/helper2.go", "repo_id": "repo-go", "repo_name": "go-payments",
					"language": "go", "start_line": 20, "end_line": 25,
				})
				s.entities["go-dead-2"] = deadcode.EntityContent{
					EntityID: "go-dead-2", RepoID: "repo-go", RelativePath: "internal/payments/helper2.go",
					EntityType: "Function", EntityName: "unusedHelper2", Language: "go", SourceCache: "func unusedHelper2() {}",
				}
			},
			wantBlocker: "candidate_scan_truncated",
		},
		{
			name:  "C2 missing source fallback",
			route: "/api/v0/code/dead-code/investigate",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				ent := s.entities["go-dead-1"]
				ent.SourceCache = ""
				s.entities["go-dead-1"] = ent
			},
			wantBlocker: "missing_source_fallback",
		},
		{
			name:        "C3 exactness store unavailable",
			route:       "/api/v0/code/dead-code",
			body:        map[string]any{"repo_id": "repo-go", "limit": 10},
			plainStore:  true,
			wantBlocker: "exactness_unavailable",
		},
		{
			name:  "C3 store reports Available=false",
			route: "/api/v0/code/dead-code/cross-repo",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.exactness.Available = false
			},
			wantBlocker: "exactness_unavailable",
		},
		{
			name:  "C3 zero analyzed code files",
			route: "/api/v0/code/dead-code",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.exactness.TotalCodeFiles = 0
				s.exactness.ExactCoveredFiles = 0
			},
			wantBlocker: "no_analyzed_code_files",
		},
		{
			name:  "C4 mixed language repo",
			route: "/api/v0/code/dead-code",
			body:  map[string]any{"repo_id": "repo-go", "language": "go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.exactness.Languages = []string{"go", "python"}
			},
			wantBlocker: "unexact_language:python",
		},
		{
			name:  "C4 unknown language on code file",
			route: "/api/v0/code/dead-code/investigate",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.exactness.Languages = []string{"go", "unknown"}
			},
			wantBlocker: "unexact_language:unknown",
		},
		{
			name:  "C5 incomplete exact file coverage (zero-entity or uncovered test/generated file)",
			route: "/api/v0/code/dead-code",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.exactness.TotalCodeFiles = 5
				s.exactness.ExactCoveredFiles = 4
			},
			wantBlocker: "incomplete_exact_file_coverage",
		},
		{
			name:  "C6 scope exactness blocker go_reflection_unresolved",
			route: "/api/v0/code/dead-code/investigate",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.exactness.ScopeBlockers = []string{"go_reflection_unresolved"}
			},
			wantBlocker: "scope_exactness_blocker:go_reflection_unresolved",
		},
		{
			name:  "C6 unmodeled Go framework grpc",
			route: "/api/v0/code/dead-code",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.exactness.Frameworks = []string{"grpc"}
			},
			wantBlocker: "unmodeled_framework:grpc",
		},
		{
			name:  "C7 weak incoming edge on page 2 hidden by pagination",
			route: "/api/v0/code/dead-code",
			body:  map[string]any{"repo_id": "repo-go", "limit": 1, "offset": 0},
			setup: func(s *exactnessDeadCodeStore) {
				s.rows = append(s.rows, map[string]any{
					"entity_id": "go-weak-page2", "name": "weakHelper", "labels": []any{"Function"},
					"file_path": "internal/payments/weak.go", "repo_id": "repo-go", "repo_name": "go-payments",
					"language": "go", "start_line": 20, "end_line": 25,
				})
				s.entities["go-weak-page2"] = deadcode.EntityContent{
					EntityID: "go-weak-page2", RepoID: "repo-go", RelativePath: "internal/payments/weak.go",
					EntityType: "Function", EntityName: "weakHelper", Language: "go", SourceCache: "func weakHelper() {}",
				}
				s.incoming = map[string]deadcode.DeadCodeIncomingEdge{
					"go-weak-page2": {
						MaxConfidence: codeprovenance.Confidence(codeprovenance.MethodRepoUniqueName),
						Method:        codeprovenance.MethodRepoUniqueName,
					},
				}
			},
			wantBlocker: "weak_or_hidden_incoming_edge",
		},
		{
			name:  "C7 scoped grant hides consumers",
			route: "/api/v0/code/dead-code",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			authCtx: &auth.AuthContext{
				Mode:                 auth.AuthModeScoped,
				AllowedRepositoryIDs: []string{"repo-go"},
			},
			wantBlocker: "scoped_grant_hides_consumers",
		},
		{
			name:  "C7 permission hidden consumer on cross-repo",
			route: "/api/v0/code/dead-code/cross-repo",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.hiddenConsumers = code.CrossRepoDeadCodeHiddenConsumers{"go-dead-1": {}}
			},
			wantBlocker: "weak_or_hidden_incoming_edge",
		},
		{
			name:  "C8 incomplete consumer coverage watermark",
			route: "/api/v0/code/dead-code",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.coverage = code.CrossRepoDeadCodeCoverage{
					Gaps: []code.CrossRepoDeadCodeCoverageGap{{
						RepositoryID: "repo-consumer",
						State:        code.CrossRepoDeadCodeCoverageStateNoSnapshotYet,
						GenerationID: "gen-1",
						Retryable:    true,
					}},
				}
			},
			wantBlocker: "consumer_coverage_incomplete",
		},
		{
			name:  "C8 pending reducer work beside good watermarks",
			route: "/api/v0/code/dead-code/cross-repo",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.exactness.PendingReducerWork = true
			},
			wantBlocker: "pending_reducer_work",
		},
		{
			name:        "C8 partial consumer_repo_ids filter",
			route:       "/api/v0/code/dead-code/cross-repo",
			body:        map[string]any{"repo_id": "repo-go", "consumer_repo_ids": []string{"repo-consumer"}, "limit": 10},
			wantBlocker: "partial_consumer_filter",
		},
		{
			name:  "C8 truncated cross-repo consumer evidence",
			route: "/api/v0/code/dead-code/cross-repo",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.consumerEvidence = map[string][]deadcode.CrossRepoDeadCodeEvidence{
					"go-dead-1": {{
						NeedsEvidence:    true,
						Reason:           "consumer_evidence_truncated",
						GenerationStatus: "active",
					}},
				}
			},
			wantBlocker: "consumer_coverage_incomplete",
		},
		{
			name:  "C8 boundary-fallback-only consumer on cross-repo",
			route: "/api/v0/code/dead-code/cross-repo",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.boundaryModel = repository.RepositoryRelationshipReadModel{
					Available: true,
					Relationships: []map[string]any{{
						"direction":   "incoming",
						"source_id":   "repo-consumer",
						"source_name": "go-consumer",
						"type":        "DEPENDS_ON",
					}},
				}
			},
			wantBlocker: "consumer_coverage_incomplete",
		},
		{
			name:  "C9 delta or incomplete producer generation",
			route: "/api/v0/code/dead-code/investigate",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.exactness.ProducerGenerationComplete = false
			},
			wantBlocker: "producer_generation_incomplete_or_delta",
		},
		{
			name:  "C2 missing content entity fails closed",
			route: "/api/v0/code/dead-code",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				delete(s.entities, "go-dead-1")
			},
			wantBlocker: "missing_source_fallback",
		},
		{
			name:  "C5 empty exact_sources fails closed",
			route: "/api/v0/code/dead-code",
			body:  map[string]any{"repo_id": "repo-go", "limit": 10},
			setup: func(s *exactnessDeadCodeStore) {
				s.exactness.ExactSources = nil
			},
			wantBlocker: "incomplete_exact_file_coverage",
		},
		{
			name:        "C8 cross-repo non-zero offset fails closed",
			route:       "/api/v0/code/dead-code/cross-repo",
			body:        map[string]any{"repo_id": "repo-go", "limit": 10, "offset": 1},
			wantBlocker: "cross_repo_offset_hides_consumers",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var store deadcode.ContentStore
			if tc.plainStore {
				store = fakeDeadCodeContentStore{
					FakePortContentStore: content.FakePortContentStore{
						Repositories: []querycontract.RepositoryCatalogEntry{{ID: "repo-go", Name: "go-payments"}},
					},
					entities: newCleanGoExactnessStore().entities,
				}
			} else {
				s := newCleanGoExactnessStore()
				if tc.setup != nil {
					tc.setup(s)
				}
				store = s
			}
			status, resp := postExactnessRoute(t, store, tc.route, tc.body, tc.authCtx)
			if status != http.StatusOK {
				t.Fatalf("status = %d, want 200 resp=%#v", status, resp)
			}
			truth, data, cert, blockers := certificationFromResponse(t, resp)
			if got := truth["level"]; got != string(querycontract.TruthLevelDerived) {
				t.Fatalf("truth.level = %#v, want derived (blockers=%v)", got, blockers)
			}
			if got := truth["basis"]; got != string(querycontract.TruthBasisHybrid) {
				t.Fatalf("truth.basis = %#v, want hybrid", got)
			}
			if cert["certified"] != false {
				t.Fatalf("certified = %#v, want false", cert["certified"])
			}
			if !slices.Contains(blockers, tc.wantBlocker) {
				t.Fatalf("blockers = %v, want %q", blockers, tc.wantBlocker)
			}
			analysis := data["analysis"].(map[string]any)
			maturity := analysis["dead_code_language_maturity"].(map[string]any)
			if maturity["go"] != "derived" {
				t.Fatalf("analysis.dead_code_language_maturity[go] = %#v, want derived", maturity["go"])
			}
		})
	}
}
