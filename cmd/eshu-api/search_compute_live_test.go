// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

func TestSemanticSearchComputeLive(t *testing.T) {
	baseDSN := os.Getenv("ESHU_TEST_PG_DSN")
	if baseDSN == "" {
		t.Skip("ESHU_TEST_PG_DSN not set")
	}

	db := newRetireLiveDB(t, baseDSN)
	seedSearchLiveCorpus(t, db)
	role := db.createLoginRole(t, "search_ro", pgpools.ReadGrants())
	roleDSN := db.roleDSN(role, "auto")
	auth := "Bearer " + searchLiveSharedSecret

	var egressHits atomic.Int64
	egressTrap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		egressHits.Add(1)
		http.Error(w, "external egress must not be called", http.StatusBadGateway)
	}))
	t.Cleanup(egressTrap.Close)
	profilesJSON := `[{"id":"ext","base_url":"` + egressTrap.URL + `","api_key":"secret"}]`

	t.Run("least-privilege role enforces zero writes", func(t *testing.T) {
		for _, stmt := range []string{
			`INSERT INTO public.ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status) VALUES ('bad', 'repository', 'git', 'bad', 'git', 'bad', now(), now(), 'active')`,
			`UPDATE public.eshu_search_index_stats SET document_count = 9`,
			`DELETE FROM public.fact_records`,
		} {
			if code := db.sqlStateAs(t, role, stmt); code != "42501" {
				t.Fatalf("write %q returned SQLSTATE %q; want 42501", stmt, code)
			}
		}
	})

	t.Run("blank embedder matrix matches reference core mux", func(t *testing.T) {
		blankEnv := map[string]string{searchEmbedderEnv: ""}
		dest, refMux := bootSearchLiveServer(t, db, roleDSN, "", true, blankEnv, blankEnv)
		for _, tc := range []struct {
			mode       string
			wantCode   int
			wantSubstr string
		}{
			{"keyword", http.StatusOK, `"keyword_only"`},
			{"hybrid", http.StatusOK, `"hybrid_degraded"`},
			{"semantic", http.StatusServiceUnavailable, `"semantic mode requires an embedder"`},
		} {
			body := `{"query":"bearer token","repo_id":"` + searchLiveRepoID + `","mode":"` + tc.mode + `","limit":10,"timeout_ms":5000}`
			for _, accept := range []string{"application/json", api.EnvelopeMIME} {
				loc := serveSearchRequest(dest.handler, body, accept, auth)
				ref := serveSearchRequest(refMux, body, accept, auth)
				if loc.Code != tc.wantCode {
					t.Fatalf("mode=%s accept=%s status=%d (%s); want %d\nlogs:\n%s", tc.mode, accept, loc.Code, loc.Body.String(), tc.wantCode, dest.logs.String())
				}
				if !strings.Contains(loc.Body.String(), tc.wantSubstr) {
					t.Fatalf("mode=%s body missing %s: %s", tc.mode, tc.wantSubstr, loc.Body.String())
				}
				assertSearchByteParity(t, loc, ref, "blank/"+tc.mode+"/"+accept)
			}
		}
		if dest.coreHits.Load() != 0 {
			t.Fatalf("coreHits = %d; want 0", dest.coreHits.Load())
		}
	})

	t.Run("provider profiles set with blank embedder returns uniform local 503 and zero egress", func(t *testing.T) {
		beforeEgress := egressHits.Load()
		dest, _ := bootSearchLiveServer(t, db, roleDSN, "", true, map[string]string{
			searchProviderProfiles: profilesJSON,
			searchEmbedderEnv:      "",
		}, nil)
		for _, mode := range []string{"keyword", "hybrid", "semantic"} {
			body := `{"query":"token","repo_id":"` + searchLiveRepoID + `","mode":"` + mode + `","limit":10,"timeout_ms":5000}`
			rec := serveSearchRequest(dest.handler, body, api.EnvelopeMIME, auth)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("mode=%s status=%d; want uniform 503", mode, rec.Code)
			}
		}
		if dest.coreHits.Load() != 0 || egressHits.Load() != beforeEgress {
			t.Fatalf("unexpected contact coreHits=%d egress=%d", dest.coreHits.Load(), egressHits.Load()-beforeEgress)
		}
	})

	t.Run("local_hash and auto_hash freshness state machine and parity", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			env    map[string]string
			refEnv map[string]string
		}{
			{
				name:   "local_hash",
				env:    map[string]string{searchEmbedderEnv: "local_hash"},
				refEnv: map[string]string{searchEmbedderEnv: "local_hash"},
			},
			{
				name: "auto_hash with provider profiles withheld",
				env: map[string]string{
					searchEmbedderEnv:      "auto_hash",
					searchProviderProfiles: profilesJSON,
				},
				refEnv: map[string]string{searchEmbedderEnv: "local_hash"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				beforeEgress := egressHits.Load()
				now := time.Now().UTC()
				states := []struct {
					label        string
					watermark    bool
					materialized time.Time
					projState    string
					projRev      int64
					vecState     string
					vecRev       int64
					wantVecState string
					wantVecCause string
				}{
					{"fresh", true, now.Add(-15 * time.Second), "ready", 1, "ready", 1, "fresh", ""},
					{"building_missing_watermark", false, now, "ready", 1, "ready", 1, "building", "pending_search_vector"},
					{"building_projection_not_ready", true, now.Add(-15 * time.Second), "building", 1, "ready", 1, "building", "pending_search_vector"},
					{"building_revision_mismatch", true, now.Add(-15 * time.Second), "ready", 2, "ready", 1, "building", "pending_search_vector"},
					{"stale_old_watermark", true, now.Add(-10 * time.Minute), "ready", 1, "ready", 1, "stale", "pending_search_vector"},
				}
				for _, st := range states {
					setSearchFreshnessState(t, db, st.watermark, st.materialized, st.projState, st.projRev, st.vecState, st.vecRev)
					dest, refMux := bootSearchLiveServer(t, db, roleDSN, "", true, tc.env, tc.refEnv)
					for _, mode := range []string{"keyword", "hybrid", "semantic"} {
						body := `{"query":"bearer token","repo_id":"` + searchLiveRepoID + `","mode":"` + mode + `","limit":10,"timeout_ms":5000}`
						for _, accept := range []string{"application/json", api.EnvelopeMIME} {
							isEnvelope := accept == api.EnvelopeMIME
							loc := serveSearchRequest(dest.handler, body, accept, auth)
							ref := serveSearchRequest(refMux, body, accept, auth)
							if loc.Code != http.StatusOK {
								t.Fatalf("%s/%s status=%d (%s); want 200", st.label, mode, loc.Code, loc.Body.String())
							}
							assertSearchByteParity(t, loc, ref, st.label+"/"+mode+"/"+accept)
							gotRetrieval, gotResults := parseSearchRetrieval(t, loc.Body.Bytes(), isEnvelope)
							if gotResults == 0 {
								t.Fatalf("%s/%s/%s returned empty results; want active results: %s", st.label, mode, accept, loc.Body.String())
							}
							wantRetrieval := map[string]string{
								"keyword":  "keyword_only",
								"hybrid":   "hybrid_active",
								"semantic": "semantic_active",
							}[mode]
							if gotRetrieval != wantRetrieval {
								t.Fatalf("%s/%s/%s retrieval_state=%q; want %q (%s)", st.label, mode, accept, gotRetrieval, wantRetrieval, loc.Body.String())
							}
							gotState, gotCause := parseTruthFreshness(t, loc.Body.Bytes(), isEnvelope)
							if !isEnvelope {
								continue
							}
							if mode == "keyword" {
								if gotState != "fresh" || gotCause != "" {
									t.Fatalf("%s keyword truth=(%q,%q); want (fresh,'')", st.label, gotState, gotCause)
								}
							} else if gotState != st.wantVecState || gotCause != st.wantVecCause {
								t.Fatalf("%s %s truth=(%q,%q); want (%q,%q)", st.label, mode, gotState, gotCause, st.wantVecState, st.wantVecCause)
							}
						}
					}
					if dest.coreHits.Load() != 0 {
						t.Fatalf("%s hit core %d times", st.label, dest.coreHits.Load())
					}
				}
				if egressHits.Load() != beforeEgress {
					t.Fatalf("external provider URL called %d times", egressHits.Load()-beforeEgress)
				}
			})
		}
	})

	t.Run("metrics, foreign credential relay, keyless 401, and OFF rollback", func(t *testing.T) {
		setSearchFreshnessState(t, db, true, time.Now().UTC().Add(-15*time.Second), "ready", 1, "ready", 1)
		localHashEnv := map[string]string{searchEmbedderEnv: "local_hash"}
		destON, _ := bootSearchLiveServer(t, db, roleDSN, "", true, localHashEnv, localHashEnv)

		metricsRec := httptest.NewRecorder()
		destON.handler.ServeHTTP(metricsRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if !strings.Contains(metricsRec.Body.String(), `pool="`+pgpools.Read.PoolLabel()+`"`) {
			t.Fatalf("/metrics missing %s pool series:\n%s", pgpools.Read.PoolLabel(), metricsRec.Body.String())
		}

		// Keyless denied 401.
		req401 := serveSearchRequest(destON.handler, `{"query":"q"}`, "application/json", "")
		if req401.Code != http.StatusUnauthorized || destON.coreHits.Load() != 0 {
			t.Fatalf("keyless status=%d coreHits=%d; want 401 / 0", req401.Code, destON.coreHits.Load())
		}

		// Foreign bearer without unifiedAuth fails closed locally at 401 with zero core hits.
		reqForeign := serveSearchRequest(destON.handler, `{"query":"token","repo_id":"`+searchLiveRepoID+`","mode":"keyword","limit":10,"timeout_ms":5000}`, api.EnvelopeMIME, "Bearer eshu_tok_foreign_123")
		if reqForeign.Code != http.StatusUnauthorized || destON.coreHits.Load() != 0 {
			t.Fatalf("foreign status=%d coreHits=%d; want 401 / 0", reqForeign.Code, destON.coreHits.Load())
		}

		// Flag OFF fails closed locally with 503 unconfigured and zero core calls.
		var coreCalls atomic.Int64
		refMuxServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreCalls.Add(1)
			w.Header().Set("Content-Type", api.EnvelopeMIME)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "relayed": true})
		}))
		t.Cleanup(refMuxServer.Close)
		destOFF, _ := bootSearchLiveServer(t, db, roleDSN, refMuxServer.URL, false, localHashEnv, nil)
		recOFF := serveSearchRequest(destOFF.handler, `{"query":"token","repo_id":"`+searchLiveRepoID+`","limit":10,"timeout_ms":5000}`, api.EnvelopeMIME, auth)
		if recOFF.Code != http.StatusServiceUnavailable || coreCalls.Load() != 0 || !strings.Contains(recOFF.Body.String(), "unconfigured") {
			t.Fatalf("OFF rollback status=%d calls=%d body=%s, want 503 unconfigured / 0 calls", recOFF.Code, coreCalls.Load(), recOFF.Body.String())
		}
		_ = context.Background()
	})
}
