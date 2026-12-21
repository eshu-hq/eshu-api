// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// infraParityGraphFactory backs a real graphread.QueryRunner for hermetic
// differential parity across #235, #236, #428, and #429, recording every
// Cypher statement so we can assert zero write-scanner findings.
type infraParityGraphFactory struct {
	mu    sync.Mutex
	stmts []string
}

func (f *infraParityGraphFactory) NewReadSession(context.Context) graphread.Session {
	return &infraParityGraphSession{f: f}
}
func (*infraParityGraphFactory) Close(context.Context) error { return nil }

func (f *infraParityGraphFactory) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.stmts...)
}

type infraParityGraphSession struct{ f *infraParityGraphFactory }

func (*infraParityGraphSession) Close(context.Context) error { return nil }

func (s *infraParityGraphSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.f.mu.Lock()
	s.f.stmts = append(s.f.stmts, cypher)
	s.f.mu.Unlock()

	switch {
	case strings.Contains(cypher, "AS provider_bucket") && strings.Contains(cypher, "AS environment_bucket"):
		// #235 graph-only / mixed-writer leg.
		return []map[string]any{{
			"label":              "CloudResource",
			"provider_bucket":    "aws",
			"environment_bucket": "prod",
			"bucket_count":       int64(4),
		}}, nil
	case strings.Contains(cypher, "AS bucket, count(n) AS bucket_count"):
		// #236 inventory graph leg.
		switch {
		case strings.Contains(cypher, "n.environment"):
			return []map[string]any{{"bucket": "prod", "bucket_count": int64(4)}}, nil
		case strings.Contains(cypher, "head(labels(n))"):
			return []map[string]any{{"bucket": "CloudResource", "bucket_count": int64(4)}}, nil
		default:
			return []map[string]any{{"bucket": "aws", "bucket_count": int64(4)}}, nil
		}
	case strings.Contains(cypher, "AS outgoing") && strings.Contains(cypher, "AS incoming"):
		// #428 POST /api/v0/infra/relationships. Since coreserve v0.9.22
		// each direction is its own CALL (n) subquery bounded by
		// SKIP $offset LIMIT $edge_limit (limit+1 lookahead); the fake
		// applies the same window to each list.
		eid, _ := params["entity_id"].(string)
		if eid != "ent-vpc-1" {
			return nil, nil
		}
		row := map[string]any{
			"id":                   "ent-vpc-1",
			"name":                 "prod-vpc",
			"labels":               []any{"CloudResource"},
			"anchor_resource_type": "aws_vpc",
			"anchor_data_type":     "",
			"outgoing": []any{map[string]any{
				"direction":            "outgoing",
				"type":                 "PROVISIONS",
				"target_name":          "prod-subnet",
				"target_id":            "ent-subnet-1",
				"target_labels":        []any{"CloudResource"},
				"target_resource_type": "aws_subnet",
				"target_data_type":     "",
			}},
			"incoming": []any{map[string]any{
				"direction":            "incoming",
				"type":                 "DEFINES",
				"source_name":          "infra-repo",
				"source_id":            "repo-infra",
				"source_labels":        []any{"Repository"},
				"source_resource_type": "",
				"source_data_type":     "",
			}},
		}
		row["outgoing"] = infraParityEdgeWindow(row["outgoing"].([]any), params)
		row["incoming"] = infraParityEdgeWindow(row["incoming"].([]any), params)
		return []map[string]any{row}, nil
	case strings.Contains(cypher, "running_image_digest"):
		// #429 POST /api/v0/infra/resources/search.
		return []map[string]any{{
			"id":                   "ent-vpc-1",
			"name":                 "prod-vpc",
			"labels":               []any{"CloudResource"},
			"kind":                 "vpc",
			"provider":             "aws",
			"source_system":        "aws",
			"environment":          "prod",
			"source":               "aws",
			"config_path":          "terraform/vpc.tf",
			"resource_type":        "aws_vpc",
			"resource_service":     "aws.ec2",
			"resource_category":    "network",
			"resource_id":          "vpc-12345",
			"arn":                  "arn:aws:ec2:us-east-1:111122223333:vpc/vpc-12345",
			"account_id":           "111122223333",
			"region":               "us-east-1",
			"service_kind":         "ec2",
			"running_image_ref":    "",
			"running_image_digest": "",
		}}, nil
	default:
		return nil, nil
	}
}

// infraParityPGConnector serves the 3 migration-109 tables backing #235/#236.
type infraParityPGConnector struct{}

func (infraParityPGConnector) Connect(context.Context) (driver.Conn, error) {
	return infraParityPGConn{}, nil
}
func (infraParityPGConnector) Driver() driver.Driver { return infraParityPGDriver{} }

type infraParityPGDriver struct{}

func (infraParityPGDriver) Open(string) (driver.Conn, error) { return infraParityPGConn{}, nil }

type infraParityPGConn struct{}

func (infraParityPGConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (infraParityPGConn) Close() error                             { return nil }
func (infraParityPGConn) Begin() (driver.Tx, error)                { return nil, errors.New("no tx") }
func (infraParityPGConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (infraParityPGConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(query, "infra_resource_entity_backfill_markers"):
		return &infraParityRows{
			cols: []string{"ready"},
			rows: [][]driver.Value{{true}},
		}, nil
	case strings.Contains(query, "infra_resource_entity_dirty_repos"):
		// coreserve v0.9.25 readiness gate (migration 540 fence): readers
		// are ready when no repository waits for a fence repair. The
		// parity corpus is fully derived, so no marks are outstanding.
		return &infraParityRows{
			cols: []string{"ready"},
			rows: [][]driver.Value{{true}},
		}, nil
	case strings.Contains(query, "GROUP BY 1, 2, 3"):
		return &infraParityRows{
			cols: []string{"label", "provider", "environment", "count"},
			rows: [][]driver.Value{
				{"K8sResource", "aws", "prod", int64(3)},
				{"TerraformResource", "aws", "staging", int64(2)},
			},
		}, nil
	case strings.Contains(query, "FROM infra_resource_entities"):
		switch {
		case strings.Contains(query, "CASE WHEN environment"):
			return &infraParityRows{
				cols: []string{"bucket", "count"},
				rows: [][]driver.Value{{"prod", int64(3)}, {"staging", int64(2)}},
			}, nil
		case strings.Contains(query, "SELECT label,"):
			return &infraParityRows{
				cols: []string{"bucket", "count"},
				rows: [][]driver.Value{{"K8sResource", int64(3)}, {"TerraformResource", int64(2)}},
			}, nil
		default:
			return &infraParityRows{
				cols: []string{"bucket", "count"},
				rows: [][]driver.Value{{"aws", int64(5)}},
			}, nil
		}
	default:
		return &infraParityRows{cols: []string{"col"}}, nil
	}
}

type infraParityRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *infraParityRows) Columns() []string { return r.cols }
func (*infraParityRows) Close() error        { return nil }
func (r *infraParityRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

// infraParityEdgeWindow applies the relationship read's per-direction
// SKIP $offset LIMIT $edge_limit to one canned edge list.
func infraParityEdgeWindow(edges []any, params map[string]any) []any {
	offset, _ := params["offset"].(int)
	limit, ok := params["edge_limit"].(int)
	if offset >= len(edges) {
		return []any{}
	}
	edges = edges[offset:]
	if ok && limit >= 0 && limit < len(edges) {
		edges = edges[:limit]
	}
	return edges
}

func newInfraParityMuxesWithFactory(t testing.TB) (aggMux, graphMux http.Handler, factory *infraParityGraphFactory) {
	t.Helper()
	factory = &infraParityGraphFactory{}
	env := map[string]string{
		graphread.EnvURI: "bolt://127.0.0.1:7687", graphread.EnvUsername: "neo4j",
		graphread.EnvPassword: "testpass", graphread.EnvDatabase: "neo4j",
	}
	cfg, ok, err := graphread.LoadConfig(func(k string) string { return env[k] }, "neo4j")
	if err != nil || !ok {
		t.Fatalf("graphread.LoadConfig = (%v, %v)", ok, err)
	}
	runner, err := graphread.NewQueryRunner(factory, cfg)
	if err != nil {
		t.Fatalf("graphread.NewQueryRunner: %v", err)
	}
	query := runner.WithSpanName("infra graph read")

	db := sql.OpenDB(infraParityPGConnector{})
	t.Cleanup(func() { _ = db.Close() })

	build := func(pg *sql.DB) http.Handler {
		mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
			DB:                        pg,
			Graph:                     query,
			Getenv:                    func(string) string { return "" },
			APIKey:                    skeletonTestKey,
			ScopedTokenResolver:       nil,
			AuthEnforcementConfigured: true,
			Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
			GovernanceAudit:           nil,
			Logger:                    slog.New(slog.DiscardHandler),
			Profile:                   coreserve.QueryProfile("production"),
			GraphBackend:              coreserve.GraphBackendNeo4j,
			GraphDriven:               false,
		})
		if err != nil {
			t.Fatalf("NewCoreServeMux: %v", err)
		}
		return mux
	}
	return build(db), build(nil), factory
}

func newInfraParityMuxes(t testing.TB) (aggMux, graphMux http.Handler) {
	t.Helper()
	aggMux, graphMux, _ = newInfraParityMuxesWithFactory(t)
	return aggMux, graphMux
}

// TestInfraDifferentialParity proves byte-identical parity across all
// four Wave 2C infra routes (#235, #236, #428, #429) against BOTH:
//  1. flag-OFF core forward to the pinned coreserve mux
//  2. direct standalone coreserve mux
//
// covering 200 plain + envelope, category/group_by variants, 400 invalid
// arguments, 404 unknown entity, /api/v1 aliases, trailing-slash 404s,
// HEAD on GET routes, and zero graphread write-scanner findings on every
// recorded Cypher statement.
func TestInfraDifferentialParity(t *testing.T) {
	t.Parallel()

	aggMux, graphMux, factory := newInfraParityMuxesWithFactory(t)
	upstream := newLingerServer(t, aggMux)
	t.Cleanup(upstream.Close)

	onHandler := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneInfraResourcesCount, true).
		WithWaveComputeHandler(WaveLaneInfraResourcesCount, aggMux).
		WithWaveComputeReady(WaveLaneInfraResourcesCount, true).
		WithWaveCompute(WaveLaneInfraResourcesInventory, true).
		WithWaveComputeHandler(WaveLaneInfraResourcesInventory, aggMux).
		WithWaveComputeReady(WaveLaneInfraResourcesInventory, true).
		WithWaveCompute(WaveLaneInfraRelationships, true).
		WithWaveComputeHandler(WaveLaneInfraRelationships, graphMux).
		WithWaveComputeReady(WaveLaneInfraRelationships, true).
		WithWaveCompute(WaveLaneInfraResourcesSearch, true).
		WithWaveComputeHandler(WaveLaneInfraResourcesSearch, graphMux).
		WithWaveComputeReady(WaveLaneInfraResourcesSearch, true).
		Handler(DefaultV0Sunset)
	offHandler := NewServer(skeletonTestKey).
		Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		method     string
		target     string
		body       string
		accept     string
		wantStatus int
		wantSubstr string
	}{
		// #235 GET /api/v0/infra/resources/count
		{"count hybrid 200 plain", http.MethodGet, "/api/v0/infra/resources/count", "", "", http.StatusOK, `"total_resources":9`},
		{"count hybrid 200 envelope", http.MethodGet, "/api/v0/infra/resources/count", "", EnvelopeMIME, http.StatusOK, `"hybrid"`},
		{"count k8s read_model 200", http.MethodGet, "/api/v0/infra/resources/count?category=k8s", "", EnvelopeMIME, http.StatusOK, `"content_index"`},
		{"count cloud graph 200", http.MethodGet, "/api/v0/infra/resources/count?category=cloud", "", EnvelopeMIME, http.StatusOK, `"authoritative_graph"`},
		{"count 400 bad category", http.MethodGet, "/api/v0/infra/resources/count?category=bogus", "", EnvelopeMIME, http.StatusBadRequest, "category must be one of"},
		{"count v1 alias", http.MethodGet, "/api/v1/infra/resources/count", "", EnvelopeMIME, http.StatusOK, `"total_resources":9`},
		{"count trailing slash 404", http.MethodGet, "/api/v0/infra/resources/count/", "", "", http.StatusNotFound, ""},

		// #236 GET /api/v0/infra/resources/inventory
		{"inventory provider 200 plain", http.MethodGet, "/api/v0/infra/resources/inventory", "", "", http.StatusOK, `"group_by":"provider"`},
		{"inventory environment 200 envelope", http.MethodGet, "/api/v0/infra/resources/inventory?group_by=environment", "", EnvelopeMIME, http.StatusOK, `"group_by":"environment"`},
		{"inventory label 200", http.MethodGet, "/api/v0/infra/resources/inventory?group_by=label", "", "", http.StatusOK, `"CloudResource"`},
		{"inventory 400 bad group_by", http.MethodGet, "/api/v0/infra/resources/inventory?group_by=bogus", "", "", http.StatusBadRequest, "group_by must be one of"},
		{"inventory 400 bad limit", http.MethodGet, "/api/v0/infra/resources/inventory?limit=0", "", "", http.StatusBadRequest, "limit must be a positive integer"},
		{"inventory v1 alias", http.MethodGet, "/api/v1/infra/resources/inventory?group_by=provider", "", EnvelopeMIME, http.StatusOK, `"group_by":"provider"`},
		{"inventory trailing slash 404", http.MethodGet, "/api/v0/infra/resources/inventory/", "", "", http.StatusNotFound, ""},

		// #428 POST /api/v0/infra/relationships
		{"relationships 200 plain", http.MethodPost, "/api/v0/infra/relationships", `{"entity_id":"ent-vpc-1"}`, "", http.StatusOK, `"prod-vpc"`},
		{"relationships 200 envelope", http.MethodPost, "/api/v0/infra/relationships", `{"entity_id":"ent-vpc-1","relationship_type":"what_provisions"}`, EnvelopeMIME, http.StatusOK, `"prod-subnet"`},
		{"relationships 400 empty entity_id", http.MethodPost, "/api/v0/infra/relationships", `{}`, "", http.StatusBadRequest, "entity_id is required"},
		{"relationships 400 unknown type", http.MethodPost, "/api/v0/infra/relationships", `{"entity_id":"ent-vpc-1","relationship_type":"bogus"}`, "", http.StatusBadRequest, "unknown relationship_type"},
		{"relationships 404 missing entity", http.MethodPost, "/api/v0/infra/relationships", `{"entity_id":"missing"}`, "", http.StatusNotFound, "entity not found"},
		{"relationships v1 alias", http.MethodPost, "/api/v1/infra/relationships", `{"entity_id":"ent-vpc-1"}`, EnvelopeMIME, http.StatusOK, `"prod-vpc"`},
		{"relationships trailing slash 404", http.MethodPost, "/api/v0/infra/relationships/", `{"entity_id":"ent-vpc-1"}`, "", http.StatusNotFound, ""},

		// #429 POST /api/v0/infra/resources/search
		{"search 200 free-text plain", http.MethodPost, "/api/v0/infra/resources/search", `{"query":"vpc"}`, "", http.StatusOK, `"prod-vpc"`},
		{"search 200 structured envelope", http.MethodPost, "/api/v0/infra/resources/search", `{"category":"cloud","provider":"aws"}`, EnvelopeMIME, http.StatusOK, `"aws_vpc"`},
		{"search 400 bad json", http.MethodPost, "/api/v0/infra/resources/search", `{not-json`, "", http.StatusBadRequest, ""},
		{"search v1 alias", http.MethodPost, "/api/v1/infra/resources/search", `{"query":"vpc"}`, EnvelopeMIME, http.StatusOK, `"prod-vpc"`},
		{"search trailing slash 404", http.MethodPost, "/api/v0/infra/resources/search/", `{"query":"vpc"}`, "", http.StatusNotFound, ""},
	}

	serve := func(h http.Handler, method, target, body, accept string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, infraReq(method, target, body, "Bearer "+skeletonTestKey, accept))
		return rec
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotOn := serve(onHandler, tc.method, tc.target, tc.body, tc.accept)
			gotOff := serve(offHandler, tc.method, tc.target, tc.body, tc.accept)
			if gotOn.Code != tc.wantStatus {
				t.Fatalf("ON status = %d, want %d; body=%s", gotOn.Code, tc.wantStatus, gotOn.Body.String())
			}
			if tc.wantSubstr != "" && !strings.Contains(gotOn.Body.String(), tc.wantSubstr) {
				t.Fatalf("ON body missing %q: %s", tc.wantSubstr, gotOn.Body.String())
			}
			if gotOff.Code != http.StatusServiceUnavailable || !strings.Contains(gotOff.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("OFF = %d %s, want local 503 unconfigured", gotOff.Code, gotOff.Body.String())
			}
			directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			gotDirect := serve(aggMux, tc.method, directTarget, tc.body, tc.accept)
			if gotOn.Code != gotDirect.Code || gotOn.Body.String() != gotDirect.Body.String() {
				t.Fatalf("ON vs direct mismatch:\nON (%d):     %s\ndirect (%d): %s", gotOn.Code, gotOn.Body.String(), gotDirect.Code, gotDirect.Body.String())
			}
		})
	}

	// Real HTTP-server HEAD parity for GET routes (#235, #236): net/http.Server
	// enforces empty wire bodies on both flag ON and flag OFF.
	onFront := newLingerServer(t, onHandler)
	t.Cleanup(onFront.Close)
	offFront := newLingerServer(t, offHandler)
	t.Cleanup(offFront.Close)
	doHead := func(srv *httptest.Server, path string) (int, string, string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, srv.URL+path, nil)
		if err != nil {
			t.Fatalf("new HEAD %s: %v", path, err)
		}
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("HEAD %s: %v", path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type"), string(body)
	}
	for _, path := range []string{"/api/v0/infra/resources/count", "/api/v0/infra/resources/inventory"} {
		onCode, _, onBody := doHead(onFront, path)
		offCode, _, offBody := doHead(offFront, path)
		if onCode != http.StatusOK || offCode != http.StatusServiceUnavailable || onBody != "" || offBody != "" {
			t.Errorf("HEAD %s: ON=(%d,%q) OFF=(%d,%q)", path, onCode, onBody, offCode, offBody)
		}
	}

	stmts := factory.snapshot()
	if len(stmts) == 0 {
		t.Fatal("expected recorded Cypher statements across the four infra routes")
	}
	for i, stmt := range stmts {
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("recorded Cypher[%d] triggered write findings %v:\n%s", i, findings, stmt)
		}
	}
}
