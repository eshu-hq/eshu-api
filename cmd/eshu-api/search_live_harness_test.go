// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/searchread"
)

const (
	searchLiveScopeID      = "scope-search-441"
	searchLiveGenID        = "gen-search-441"
	searchLiveRepoID       = "repo-search-441"
	searchLiveDocID        = "doc-search-441-1"
	searchLiveFactID       = "fact-search-441-1"
	searchLiveProviderID   = "local"
	searchLiveSourceClass  = "search_documents"
	searchLiveModelID      = "local-hash-v1"
	searchLiveVectorVer    = "vector-v1"
	searchLiveSharedSecret = "search-live-shared-secret"
)

func seedSearchLiveCorpus(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	scopePayload, _ := json.Marshal(map[string]any{
		"repo_id":   searchLiveRepoID,
		"repo_name": "acme/auth-service",
	})
	db.exec(t, `INSERT INTO ingestion_scopes (
		scope_id, scope_kind, source_system, source_key, parent_scope_id,
		collector_kind, partition_key, observed_at, ingested_at, status, active_generation_id, payload
	) VALUES ($1, 'repository', 'git', $2, NULL, 'git', $1, $3, $3, 'active', $4, $5::jsonb)`,
		searchLiveScopeID, searchLiveRepoID, now, searchLiveGenID, string(scopePayload),
	)
	db.exec(t, `INSERT INTO scope_generations (
		generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, activated_at, payload
	) VALUES ($1, $2, 'manual', $3, $3, 'active', $3, '{}'::jsonb)`,
		searchLiveGenID, searchLiveScopeID, now,
	)

	title := "TokenVerifier"
	contextText := "authenticate bearer token rotation handler"
	docPath := "internal/auth/token_verifier.go"
	labels := []string{"language:go"}
	searchable := strings.Join(append([]string{title, contextText, docPath}, labels...), " ")
	hashBytes := sha256.Sum256([]byte(searchable))
	contentHash := hex.EncodeToString(hashBytes[:])

	doc := map[string]any{
		"ID":           searchLiveDocID,
		"RepoID":       searchLiveRepoID,
		"SourceKind":   "code_entity",
		"Title":        title,
		"Path":         docPath,
		"ContextText":  contextText,
		"Labels":       labels,
		"UpdatedAt":    now.Format(time.RFC3339Nano),
		"TruthScope":   map[string]any{"Level": "derived", "Basis": "read_model"},
		"Freshness":    map[string]any{"State": "fresh"},
		"AccessScope":  map[string]any{"RepoID": searchLiveRepoID},
		"Provenance":   map[string]any{"SourceTable": "content_entities", "SourceIDs": []string{"entity-441-1"}},
		"EntityRefs":   []any{},
		"GraphHandles": []map[string]any{{"Kind": "repository", "ID": searchLiveRepoID}},
	}
	docJSON, _ := json.Marshal(doc)
	factPayload, _ := json.Marshal(map[string]any{
		"repo_id":      searchLiveRepoID,
		"source_kind":  "code_entity",
		"content_hash": contentHash,
		"document":     doc,
	})
	db.exec(t, `INSERT INTO fact_records (
		fact_id, scope_id, generation_id, fact_kind, stable_fact_key,
		source_system, source_fact_key, observed_at, ingested_at, is_tombstone, payload, domain_family
	) VALUES ($1, $2, $3, 'reducer_eshu_search_document', $4, 'git', $4, $5, $5, FALSE, $6::jsonb, fact_domain_family('reducer_eshu_search_document'))`,
		searchLiveFactID, searchLiveScopeID, searchLiveGenID, searchLiveDocID, now, string(factPayload),
	)
	db.exec(t, `INSERT INTO eshu_search_index_documents (
		scope_id, generation_id, document_id, fact_id, repo_id, source_kind, content_hash, document, document_length, updated_at
	) VALUES ($1, $2, $3, $4, $5, 'code_entity', $6, $7::jsonb, 6, $8)`,
		searchLiveScopeID, searchLiveGenID, searchLiveDocID, searchLiveFactID, searchLiveRepoID, contentHash, string(docJSON), now,
	)
	for _, term := range []string{"authenticate", "bearer", "token", "rotation", "handler", "tokenverifier"} {
		tkSum := sha256.Sum256([]byte(term))
		db.exec(t, `INSERT INTO eshu_search_index_terms (
			scope_id, generation_id, document_id, term_key, term, term_frequency
		) VALUES ($1, $2, $3, $4, $5, 1)`,
			searchLiveScopeID, searchLiveGenID, searchLiveDocID, hex.EncodeToString(tkSum[:]), term,
		)
	}
	db.exec(t, `INSERT INTO eshu_search_index_stats (
		scope_id, generation_id, document_count, average_document_length, updated_at
	) VALUES ($1, $2, 1, 6.0, $3)`,
		searchLiveScopeID, searchLiveGenID, now,
	)

	vec := make([]float64, 256)
	vec[0] = 1.0
	vec[1] = 0.5
	db.exec(t, `INSERT INTO eshu_search_vector_metadata (
		scope_id, generation_id, document_id, provider_profile_id, source_class,
		embedding_model_id, embedding_dimensions, embedding_content_hash, vector_index_version,
		build_state, created_at, updated_at, last_success_at
	) VALUES ($1, $2, $3, $4, $5, $6, 256, $7, $8, 'ready', $9, $9, $9)`,
		searchLiveScopeID, searchLiveGenID, searchLiveDocID, searchLiveProviderID, searchLiveSourceClass,
		searchLiveModelID, contentHash, searchLiveVectorVer, now,
	)
	db.exec(t, `INSERT INTO eshu_search_vector_values (
		scope_id, generation_id, document_id, provider_profile_id, source_class,
		embedding_model_id, embedding_dimensions, embedding_content_hash, vector_index_version,
		vector_values, created_at, updated_at
	) VALUES ($1, $2, $3, $4, $5, $6, 256, $7, $8, $9, $10, $10)`,
		searchLiveScopeID, searchLiveGenID, searchLiveDocID, searchLiveProviderID, searchLiveSourceClass,
		searchLiveModelID, contentHash, searchLiveVectorVer, vec, now,
	)
	setSearchFreshnessState(t, db, true, now.Add(-10*time.Second), "ready", 1, "ready", 1)
}

func setSearchFreshnessState(t *testing.T, db *retireLiveDB, withWatermark bool, materializedAt time.Time, projState string, projRev int64, vecState string, vecRev int64) {
	t.Helper()
	now := time.Now().UTC()
	db.exec(t, `DELETE FROM search_vector_build_materialization`)
	if withWatermark {
		db.exec(t, `INSERT INTO search_vector_build_materialization (
			provider_profile_id, source_class, embedding_model_id, vector_index_version, materialized_at
		) VALUES ($1, $2, $3, $4, $5)`,
			searchLiveProviderID, searchLiveSourceClass, searchLiveModelID, searchLiveVectorVer, materializedAt,
		)
	}
	db.exec(t, `INSERT INTO eshu_search_document_projection_state (
		scope_id, generation_id, projection_revision, build_fence, state, document_count, updated_at
	) VALUES ($1, $2, $3, 1, $4, 1, $5)
	ON CONFLICT (scope_id, generation_id) DO UPDATE SET projection_revision = $3, state = $4, updated_at = $5`,
		searchLiveScopeID, searchLiveGenID, projRev, projState, now,
	)
	db.exec(t, `DELETE FROM eshu_search_vector_scope_state WHERE scope_id = $1 AND generation_id = $2`, searchLiveScopeID, searchLiveGenID)
	if vecState != "" {
		db.exec(t, `INSERT INTO eshu_search_vector_scope_state (
			scope_id, generation_id, provider_profile_id, source_class, embedding_model_id,
			vector_index_version, projection_revision, build_fence, document_cursor, state, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 1, '', $8, $9)`,
			searchLiveScopeID, searchLiveGenID, searchLiveProviderID, searchLiveSourceClass, searchLiveModelID,
			searchLiveVectorVer, vecRev, vecState, now,
		)
	}
}

type searchLiveInstance struct {
	handler  http.Handler
	coreHits *atomic.Int64
	logs     *bytes.Buffer
}

func bootSearchLiveServer(t *testing.T, db *retireLiveDB, roleDSN, coreURL string, computeOn bool, env, refEnv map[string]string) (*searchLiveInstance, http.Handler) {
	t.Helper()
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	getenv := func(k string) string {
		switch k {
		case api.SemanticSearchComputeEnvVar:
			if computeOn {
				return "1"
			}
			return "0"
		case searchread.DSNEnv:
			return roleDSN
		default:
			return env[k]
		}
	}

	var coreHits atomic.Int64
	refPool := openContentReferencePool(t, db.dsn("", "", map[string]string{"sslmode": "disable"}))
	refGetenv := bootEnv(refEnv)
	discard := slog.New(slog.DiscardHandler)
	audit := coreserve.NewGovernanceAuditStore(refPool, nil, discard)
	refMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        refPool,
		Getenv:                    refGetenv,
		APIKey:                    searchLiveSharedSecret,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(refGetenv, true),
		GovernanceAudit:           coreserve.NewGovernanceAuditAppender(audit),
		Logger:                    discard,
		Profile:                   searchProductionProfile,
	})
	if err != nil {
		t.Fatalf("coreserve.NewCoreServeMux reference: %v", err)
	}
	wrappedRef := coreAPIChain(refMux, api.DefaultV0Sunset)
	if coreURL == "" {
		refServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.Add(1)
			wrappedRef.ServeHTTP(w, r)
		}))
		t.Cleanup(refServer.Close)
	}

	srv := api.NewServer(searchLiveSharedSecret)
	b := &boot{api: srv}
	rt := newSearchReaderRuntime(b, srv, getenv, log)
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	if err := applySemanticSearchCompute(srv, getenv, searchLiveSharedSecret, rt.source, buildSearchMux, log); err != nil {
		t.Fatalf("applySemanticSearchCompute: %v", err)
	}
	return &searchLiveInstance{
		handler:  srv.Handler(api.DefaultV0Sunset),
		coreHits: &coreHits,
		logs:     &logs,
	}, wrappedRef
}

func serveSearchRequest(h http.Handler, body, accept, auth string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/search/semantic", strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("X-Correlation-Id", "search-live-correlation")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func assertSearchByteParity(t *testing.T, loc, ref *httptest.ResponseRecorder, label string) {
	t.Helper()
	if loc.Code != ref.Code {
		t.Fatalf("%s status = %d; ref=%d\nlocal=%s\nref=%s", label, loc.Code, ref.Code, loc.Body.String(), ref.Body.String())
	}
	gotBody := normalizeContentBody(loc.Body.String())
	wantBody := normalizeContentBody(ref.Body.String())
	if wantBody != gotBody {
		t.Fatalf("%s body parity mismatch:\nwant: %s\ngot:  %s", label, wantBody, gotBody)
	}
	gotHdr := normalizeContentHeaders(loc.Header())
	wantHdr := normalizeContentHeaders(ref.Header())
	// Standalone coreserve mux does not run Server's X-Correlation-Id header echo.
	gotHdr.Del("X-Correlation-Id")
	wantHdr.Del("X-Correlation-Id")
	if !reflect.DeepEqual(wantHdr, gotHdr) {
		t.Fatalf("%s header parity mismatch:\nwant: %v\ngot:  %v", label, wantHdr, gotHdr)
	}
}

func parseSearchPayload(t *testing.T, body []byte, isEnvelope bool) (payload, truth map[string]any) {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("unmarshal response %q: %v", string(body), err)
	}
	if isEnvelope {
		if errVal, hasErr := doc["error"]; !hasErr || errVal != nil {
			t.Fatalf("envelope missing error=null: %q", string(body))
		}
		data, ok := doc["data"].(map[string]any)
		if !ok {
			t.Fatalf("envelope missing data object: %q", string(body))
		}
		truthObj, ok := doc["truth"].(map[string]any)
		if !ok {
			t.Fatalf("envelope missing truth object: %q", string(body))
		}
		return data, truthObj
	}
	if _, hasData := doc["data"]; hasData {
		t.Fatalf("plain JSON unexpectedly carries envelope data field: %q", string(body))
	}
	if _, hasTruth := doc["truth"]; hasTruth {
		t.Fatalf("plain JSON unexpectedly carries envelope truth field: %q", string(body))
	}
	if _, ok := doc["retrieval_state"].(string); !ok {
		t.Fatalf("plain JSON missing retrieval_state: %q", string(body))
	}
	return doc, nil
}

func parseTruthFreshness(t *testing.T, body []byte, isEnvelope bool) (state, cause string) {
	t.Helper()
	_, truth := parseSearchPayload(t, body, isEnvelope)
	if !isEnvelope {
		return "", ""
	}
	freshness, ok := truth["freshness"].(map[string]any)
	if !ok {
		t.Fatalf("envelope truth missing freshness object: %q", string(body))
	}
	state, _ = freshness["state"].(string)
	cause, _ = freshness["cause"].(string)
	return state, cause
}

func parseSearchRetrieval(t *testing.T, body []byte, isEnvelope bool) (retrievalState string, resultsLen int) {
	t.Helper()
	payload, _ := parseSearchPayload(t, body, isEnvelope)
	retrievalState, _ = payload["retrieval_state"].(string)
	results, ok := payload["results"].([]any)
	if !ok {
		t.Fatalf("payload missing results array: %q", string(body))
	}
	return retrievalState, len(results)
}
