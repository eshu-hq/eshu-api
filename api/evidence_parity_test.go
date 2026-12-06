// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

type evidenceFakeConnector struct{}

func (evidenceFakeConnector) Connect(context.Context) (driver.Conn, error) {
	return evidenceFakeConn{}, nil
}
func (evidenceFakeConnector) Driver() driver.Driver { return evidenceFakeDriver{} }

type evidenceFakeDriver struct{}

func (evidenceFakeDriver) Open(string) (driver.Conn, error) { return evidenceFakeConn{}, nil }

type evidenceFakeConn struct{}

func (evidenceFakeConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (evidenceFakeConn) Close() error                             { return nil }
func (evidenceFakeConn) Begin() (driver.Tx, error)                { return evidenceFakeTx{}, nil }
func (evidenceFakeConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (evidenceFakeConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return evidenceFakeTx{}, nil
}

type evidenceFakeTx struct{}

func (evidenceFakeTx) Commit() error   { return nil }
func (evidenceFakeTx) Rollback() error { return nil }

type evidenceFakeRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *evidenceFakeRows) Columns() []string { return r.cols }
func (r *evidenceFakeRows) Close() error      { return nil }
func (r *evidenceFakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func (evidenceFakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	ts := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	arg0 := ""
	if len(args) > 0 {
		arg0, _ = args[0].Value.(string)
	}
	switch {
	case strings.Contains(query, "FROM admission_decisions"):
		return &evidenceFakeRows{
			cols: []string{
				"decision_id", "domain", "state", "domain_state", "scope_id", "generation_id",
				"anchor_kind", "anchor_id", "candidate_kind", "candidate_id",
				"confidence_score", "confidence_bucket", "confidence_basis",
				"freshness_state", "freshness_observed_at", "freshness_cause",
				"source_handles", "redaction_state", "redaction_reason",
				"canonical_write", "recommended_action", "payload_version", "decided_at", "updated_at",
			},
			rows: [][]driver.Value{{
				"dec-1", "deployable_unit", "admitted", "matched", "repo-pay", "gen-1",
				"workload", "wl-pay", "image", "img-pay",
				0.98, "high", "digest_match",
				"fresh", ts, "active_generation",
				[]byte(`[{"kind":"fact","id":"fact-1","scope_id":"repo-pay"}]`), "none", "",
				[]byte(`{"eligible":true,"written":true,"target_kind":"edge"}`),
				[]byte(`{"action":"none"}`), "1.0.0", ts, ts,
			}},
		}, nil
	case strings.Contains(query, "FROM admission_decision_evidence"):
		return &evidenceFakeRows{
			cols: []string{"evidence_id", "decision_id", "source_handle", "evidence_kind", "detail", "created_at"},
			rows: [][]driver.Value{{
				"ev-1", "dec-1", "fact:fact-1", "digest", []byte(`{"digest":"sha256:abc"}`), ts,
			}},
		}, nil
	case strings.Contains(query, "FROM resolved_relationships"):
		cols := []string{
			"resolved_id", "generation_id", "source_repo_id", "source_name", "source_entity_id",
			"target_repo_id", "target_name", "target_entity_id", "relationship_type", "confidence",
			"evidence_count", "rationale", "resolution_source", "details",
			"generation_scope", "generation_run_id", "generation_status",
		}
		if arg0 != "rel-42" {
			return &evidenceFakeRows{cols: cols}, nil
		}
		return &evidenceFakeRows{
			cols: cols,
			rows: [][]driver.Value{{
				"rel-42", "gen-rel-1", "repo-pay", "payments", "ent-src-1",
				"repo-ledger", "ledger", "ent-dst-1", "CALLS", 0.95,
				int64(2), "http call match", "static_analyzer",
				[]byte(`{"evidence_preview":[{"kind":"call","path":"cmd/pay/main.go"}]}`),
				"global", "run-7", "active",
			}},
		}, nil
	case strings.Contains(query, "JOIN content_files cf"):
		return &evidenceFakeRows{
			cols: []string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type"},
			rows: [][]driver.Value{{
				"repo-pay", "cmd/pay/main.go", "abc123def", "package main\nfunc main() {}\n", "hash-1", int64(2), "go", "source",
			}},
		}, nil
	case strings.Contains(query, "FROM content_entities"):
		return &evidenceFakeRows{
			cols: []string{"entity_id", "repo_id", "relative_path", "entity_type", "entity_name", "start_line", "end_line", "language", "source_cache", "metadata"},
			rows: [][]driver.Value{{
				"ent-pay-1", "repo-pay", "cmd/pay/main.go", "Function", "main", int64(2), int64(2), "go", "func main() {}", []byte(`{}`),
			}},
		}, nil
	default:
		// Status snapshot queries for GET /api/v0/evidence/bundle succeed on empty rows.
		return &evidenceFakeRows{cols: []string{"x"}}, nil
	}
}

type evidenceFakeGraph struct{}

func (evidenceFakeGraph) Run(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
	if strings.Contains(cypher, "MATCH (r:Repository) RETURN count(r)") {
		return []map[string]any{{"count": int64(7)}}, nil
	}
	return nil, nil
}

func (g evidenceFakeGraph) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	rows, err := g.Run(ctx, cypher, params)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func newEvidenceParityMuxes(t testing.TB) (pgMux, bundleMux http.Handler) {
	t.Helper()
	db := sql.OpenDB(evidenceFakeConnector{})
	t.Cleanup(func() { _ = db.Close() })

	pgMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		GraphDriven:               false,
		Profile:                   coreserve.QueryProfile("production"),
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Logger:                    slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux (pg): %v", err)
	}
	bundleMux, err = coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     evidenceFakeGraph{},
		GraphBackend:              coreserve.GraphBackendNeo4j,
		GraphDriven:               false,
		Profile:                   coreserve.QueryProfile("production"),
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Logger:                    slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux (bundle): %v", err)
	}
	return pgMux, bundleMux
}

var (
	evidenceStampPattern    = regexp.MustCompile(`"(created_at|generated_at|observed_at|as_of|validated_at)":"([^"]*)"`)
	evidenceBundleIDPattern = regexp.MustCompile(`"bundle_id":"evidence-bundle:[0-9a-f]+"`)
)

func normalizeEvidenceParityBody(body string) string {
	now := time.Now()
	body = evidenceStampPattern.ReplaceAllStringFunc(body, func(field string) string {
		parts := evidenceStampPattern.FindStringSubmatch(field)
		stamp, err := time.Parse(time.RFC3339Nano, parts[2])
		if err != nil || stamp.Sub(now).Abs() > 2*time.Minute {
			return field
		}
		return `"` + parts[1] + `":"NORMALIZED"`
	})
	return evidenceBundleIDPattern.ReplaceAllString(body, `"bundle_id":"evidence-bundle:NORMALIZED"`)
}

func evidenceCitationValidBody() string {
	return `{"question":"where is main","handles":[{"kind":"file","repo_id":"repo-pay","relative_path":"cmd/pay/main.go"},{"kind":"entity","entity_id":"ent-pay-1"}]}`
}

func wireAllEvidenceLanes(srv *Server, pgMux, bundleMux http.Handler) *Server {
	return srv.
		WithWaveCompute(WaveLaneEvidenceAdmissionDecisions, true).
		WithWaveComputeHandler(WaveLaneEvidenceAdmissionDecisions, pgMux).
		WithWaveComputeReady(WaveLaneEvidenceAdmissionDecisions, true).
		WithWaveCompute(WaveLaneEvidenceBundle, true).
		WithWaveComputeHandler(WaveLaneEvidenceBundle, bundleMux).
		WithWaveComputeReady(WaveLaneEvidenceBundle, true).
		WithWaveCompute(WaveLaneEvidenceRelationships, true).
		WithWaveComputeHandler(WaveLaneEvidenceRelationships, pgMux).
		WithWaveComputeReady(WaveLaneEvidenceRelationships, true).
		WithWaveCompute(WaveLaneEvidenceCitations, true).
		WithWaveComputeHandler(WaveLaneEvidenceCitations, pgMux).
		WithWaveComputeReady(WaveLaneEvidenceCitations, true)
}

// TestEvidenceDifferentialParity proves byte-identical parity across all four
// Wave 2B evidence routes (#221, #222, #223, #409) comparing flag-ON local
// compute against BOTH flag-OFF core forward and standalone coreserve mux.
func TestEvidenceDifferentialParity(t *testing.T) {
	t.Parallel()

	pgMux, bundleMux := newEvidenceParityMuxes(t)
	var coreHits atomic.Int64
	coreOrigin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		if strings.HasPrefix(r.URL.Path, "/api/v0/evidence/bundle") {
			bundleMux.ServeHTTP(w, r)
			return
		}
		pgMux.ServeHTTP(w, r)
	})
	upstream := newLingerServer(t, coreOrigin)
	t.Cleanup(upstream.Close)

	var logBuf bytes.Buffer
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	onSrv := wireAllEvidenceLanes(NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel), pgMux, bundleMux)
	counter := InstallCoreCallCounter(onSrv)
	onHandler := onSrv.Handler(DefaultV0Sunset)
	offHandler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	standalonePG := deprecationHeadersMiddleware(v1PrefixAliasMiddleware(onSrv.instrumented(viaNative, pgMux)), DefaultV0Sunset)
	standaloneBundle := deprecationHeadersMiddleware(v1PrefixAliasMiddleware(onSrv.instrumented(viaNative, bundleMux)), DefaultV0Sunset)

	cases := []struct {
		name       string
		method     string
		target     string
		body       string
		accept     string
		isBundle   bool
		wantStatus int
		wantSubstr string
	}{
		{"#221 200 plain", http.MethodGet, "/api/v0/evidence/admission-decisions?domain=deployable_unit&scope_id=repo-pay&generation_id=gen-1", "", "", false, http.StatusOK, `"dec-1"`},
		{"#221 200 envelope", http.MethodGet, "/api/v0/evidence/admission-decisions?domain=deployable_unit&scope_id=repo-pay&generation_id=gen-1&include_evidence=true", "", EnvelopeMIME, false, http.StatusOK, `"ev-1"`},
		{"#221 400 missing params", http.MethodGet, "/api/v0/evidence/admission-decisions", "", EnvelopeMIME, false, http.StatusBadRequest, "required"},
		{"#221 400 invalid state", http.MethodGet, "/api/v0/evidence/admission-decisions?domain=deployable_unit&scope_id=repo-pay&generation_id=gen-1&state=bogus", "", "", false, http.StatusBadRequest, "state"},
		{"#221 v1 alias", http.MethodGet, "/api/v1/evidence/admission-decisions?domain=deployable_unit&scope_id=repo-pay&generation_id=gen-1", "", "", false, http.StatusOK, `"dec-1"`},
		{"#221 trailing slash 404", http.MethodGet, "/api/v0/evidence/admission-decisions/", "", "", false, http.StatusNotFound, ""},
		{"#221 HEAD 200", http.MethodHead, "/api/v0/evidence/admission-decisions?domain=deployable_unit&scope_id=repo-pay&generation_id=gen-1", "", "", false, http.StatusOK, ""},
		{"#222 200 plain", http.MethodGet, "/api/v0/evidence/bundle", "", "", true, http.StatusOK, `"repository_count":7`},
		{"#222 200 envelope", http.MethodGet, "/api/v0/evidence/bundle", "", EnvelopeMIME, true, http.StatusOK, `"repository_count":7`},
		{"#222 v1 alias", http.MethodGet, "/api/v1/evidence/bundle", "", "", true, http.StatusOK, `"repository_count":7`},
		{"#222 trailing slash 404", http.MethodGet, "/api/v0/evidence/bundle/", "", "", true, http.StatusNotFound, ""},
		{"#222 HEAD 200", http.MethodHead, "/api/v0/evidence/bundle", "", "", true, http.StatusOK, ""},
		{"#223 200 plain", http.MethodGet, "/api/v0/evidence/relationships/rel-42", "", "", false, http.StatusOK, `"rel-42"`},
		{"#223 200 envelope", http.MethodGet, "/api/v0/evidence/relationships/rel-42", "", EnvelopeMIME, false, http.StatusOK, `"rel-42"`},
		{"#223 404 unknown", http.MethodGet, "/api/v0/evidence/relationships/missing", "", "", false, http.StatusNotFound, ""},
		{"#223 v1 alias", http.MethodGet, "/api/v1/evidence/relationships/rel-42", "", EnvelopeMIME, false, http.StatusOK, `"rel-42"`},
		{"#223 trailing slash 404", http.MethodGet, "/api/v0/evidence/relationships/rel-42/", "", "", false, http.StatusNotFound, ""},
		{"#223 HEAD 200", http.MethodHead, "/api/v0/evidence/relationships/rel-42", "", "", false, http.StatusOK, ""},
		{"#409 200 plain", http.MethodPost, "/api/v0/evidence/citations", evidenceCitationValidBody(), "", false, http.StatusOK, `"ent-pay-1"`},
		{"#409 200 envelope", http.MethodPost, "/api/v0/evidence/citations", evidenceCitationValidBody(), EnvelopeMIME, false, http.StatusOK, `"cmd/pay/main.go"`},
		{"#409 400 empty handles", http.MethodPost, "/api/v0/evidence/citations", `{"handles":[]}`, EnvelopeMIME, false, http.StatusBadRequest, "handle"},
		{"#409 400 invalid json", http.MethodPost, "/api/v0/evidence/citations", `{bad`, "", false, http.StatusBadRequest, ""},
		{"#409 v1 alias", http.MethodPost, "/api/v1/evidence/citations", evidenceCitationValidBody(), "", false, http.StatusOK, `"ent-pay-1"`},
		{"#409 trailing slash 404", http.MethodPost, "/api/v0/evidence/citations/", evidenceCitationValidBody(), "", false, http.StatusNotFound, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			beforeCore := coreHits.Load()
			gotOn := httptest.NewRecorder()
			onHandler.ServeHTTP(gotOn, waveReq(tc.method, tc.target, tc.body, "Bearer "+skeletonTestKey, tc.accept))
			if coreHits.Load() != beforeCore {
				t.Fatalf("flag ON touched core origin: hits delta = %d", coreHits.Load()-beforeCore)
			}

			gotOff := httptest.NewRecorder()
			offHandler.ServeHTTP(gotOff, waveReq(tc.method, tc.target, tc.body, "Bearer "+skeletonTestKey, tc.accept))

			directHandler := standalonePG
			if tc.isBundle {
				directHandler = standaloneBundle
			}
			gotDirect := httptest.NewRecorder()
			directHandler.ServeHTTP(gotDirect, waveReq(tc.method, tc.target, tc.body, "Bearer "+skeletonTestKey, tc.accept))

			if gotOn.Code != tc.wantStatus {
				t.Fatalf("ON status = %d, want %d; body=%s", gotOn.Code, tc.wantStatus, gotOn.Body.String())
			}
			if tc.wantSubstr != "" && !strings.Contains(gotOn.Body.String(), tc.wantSubstr) {
				t.Fatalf("ON body = %s, want substring %q", gotOn.Body.String(), tc.wantSubstr)
			}
			onBody := normalizeEvidenceParityBody(gotOn.Body.String())
			offBody := normalizeEvidenceParityBody(gotOff.Body.String())
			directBody := normalizeEvidenceParityBody(gotDirect.Body.String())
			if tc.method == http.MethodHead {
				if gotOn.Code != gotOff.Code || gotOn.Header().Get("Content-Type") != gotOff.Header().Get("Content-Type") {
					t.Fatalf("HEAD ON vs OFF mismatch: ON=(%d %q) OFF=(%d %q)",
						gotOn.Code, gotOn.Header().Get("Content-Type"), gotOff.Code, gotOff.Header().Get("Content-Type"))
				}
			} else if gotOn.Code != gotOff.Code || onBody != offBody {
				t.Fatalf("ON vs OFF mismatch:\nON  (%d): %s\nOFF (%d): %s", gotOn.Code, onBody, gotOff.Code, offBody)
			}
			if gotOn.Code != gotDirect.Code || onBody != directBody {
				t.Fatalf("ON vs direct mismatch:\nON     (%d): %s\ndirect (%d): %s", gotOn.Code, onBody, gotDirect.Code, directBody)
			}
		})
	}

	counter.AssertZero(t, "evidence differential parity")
	logs := logBuf.String()
	if !strings.Contains(logs, `"via":"native"`) || !strings.Contains(logs, `"outcome":"local_ok"`) || !strings.Contains(logs, `"core_latency_ms":0`) {
		t.Fatalf("logs missing native/local_ok/core_latency_ms=0: %s", logs)
	}
}

func benchmarkEvidenceLocal(b *testing.B, method, target, body string) {
	pgMux, bundleMux := newEvidenceParityMuxes(b)
	h := wireAllEvidenceLanes(NewServer("http://core.invalid", skeletonTestKey), pgMux, bundleMux).Handler(DefaultV0Sunset)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveReq(method, target, body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
	}
}

func BenchmarkEvidenceAdmissionDecisionsLocal(b *testing.B) {
	benchmarkEvidenceLocal(b, http.MethodGet, "/api/v0/evidence/admission-decisions?domain=deployable_unit&scope_id=repo-pay&generation_id=gen-1", "")
}

func BenchmarkEvidenceBundleLocal(b *testing.B) {
	benchmarkEvidenceLocal(b, http.MethodGet, "/api/v0/evidence/bundle", "")
}

func BenchmarkEvidenceRelationshipsLocal(b *testing.B) {
	benchmarkEvidenceLocal(b, http.MethodGet, "/api/v0/evidence/relationships/rel-42", "")
}

func BenchmarkEvidenceCitationsLocal(b *testing.B) {
	benchmarkEvidenceLocal(b, http.MethodPost, "/api/v0/evidence/citations", evidenceCitationValidBody())
}
