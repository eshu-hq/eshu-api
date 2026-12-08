// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"encoding/json"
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

// CloudResource entity resolution parity (#12315 / #12363): exercises the REAL
// pinned coreserve entities mux over a real graphread.QueryRunner.ForEntitiesLane()
// (validating Cypher write-scanning on every indexed CloudResource seek), proving
// exact/prefix type="cloud_resource" matches, n.uid STARTS WITH prefix seeks,
// untyped name-first CloudResource matches, and 400 invalid/empty rejections.

type cloudResourceFakeDriverFactory struct {
	mu      sync.Mutex
	queries []string
}

func (f *cloudResourceFakeDriverFactory) NewReadSession(_ context.Context) graphread.Session {
	return &cloudResourceFakeSession{factory: f}
}
func (*cloudResourceFakeDriverFactory) Close(context.Context) error { return nil }

func (f *cloudResourceFakeDriverFactory) record(cypher string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, cypher)
}

func (f *cloudResourceFakeDriverFactory) takeQueries() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]string(nil), f.queries...)
	f.queries = nil
	return out
}

type cloudResourceFakeSession struct {
	factory *cloudResourceFakeDriverFactory
}

func (s *cloudResourceFakeSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.factory.record(cypher)
	name, _ := params["name"].(string)

	switch {
	case strings.Contains(cypher, "MATCH (repo:Repository) WHERE repo.id IN $repo_ids"):
		return []map[string]any{{"repo_id": "repo-orders", "repo_name": "orders-service"}}, nil
	case strings.Contains(cypher, "MATCH (n:CloudResource)") && strings.Contains(cypher, "n.name = $name") && name == "orders-db":
		return []map[string]any{{
			"id":            "cloud:aws:123456789012:us-east-1:aws_rds_instance:orders-db",
			"labels":        []any{"CloudResource"},
			"name":          "orders-db",
			"resource_id":   "orders-db",
			"arn":           "arn:aws:rds:us-east-1:123456789012:db:orders-db",
			"resource_type": "aws_rds_instance",
			"provider":      "aws",
			"account_id":    "123456789012",
			"region":        "us-east-1",
			"environment":   "prod",
			"repo_id":       "repo-orders",
		}}, nil
	case strings.Contains(cypher, "MATCH (n:CloudResource)") && strings.Contains(cypher, "n.name STARTS WITH $name") && strings.HasPrefix("orders-db", name):
		return []map[string]any{{
			"id":            "cloud:aws:123456789012:us-east-1:aws_rds_instance:orders-db",
			"labels":        []any{"CloudResource"},
			"name":          "orders-db",
			"resource_id":   "orders-db",
			"resource_type": "aws_rds_instance",
			"provider":      "aws",
			"repo_id":       "repo-orders",
		}}, nil
	case strings.Contains(cypher, "MATCH (n:CloudResource)") && strings.Contains(cypher, "n.uid STARTS WITH $name") && strings.HasPrefix("aws:123456789012:us-east-1:aws_rds_instance:orders", name):
		return []map[string]any{{
			"id":            "aws:123456789012:us-east-1:aws_rds_instance:orders",
			"labels":        []any{"CloudResource"},
			"name":          "orders-uid-db",
			"resource_id":   "orders-uid-db",
			"resource_type": "aws_rds_instance",
			"provider":      "aws",
			"repo_id":       "repo-orders",
		}}, nil
	default:
		return nil, nil
	}
}

func (*cloudResourceFakeSession) Close(context.Context) error { return nil }

func newCloudResourceEntitiesLibrary(t *testing.T) (http.Handler, *cloudResourceFakeDriverFactory) {
	t.Helper()
	factory := &cloudResourceFakeDriverFactory{}
	q, err := graphread.NewQueryRunner(factory, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	db := sql.OpenDB(entitiesEmptyPGConnector{})
	t.Cleanup(func() { _ = db.Close() })

	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     q.ForEntitiesLane(),
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Logger:                    slog.New(slog.DiscardHandler),
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackendNeo4j,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux, factory
}

func TestEntitiesResolveCloudResourceCoreserveParity(t *testing.T) {
	t.Parallel()

	library, factory := newCloudResourceEntitiesLibrary(t)
	onHandler := NewServer(skeletonTestKey).
		WithEntitiesCompute(true).
		WithEntitiesLibrary(library).
		WithEntitiesGraphReady(true).
		WithEntitiesDBReady(true).
		Handler(DefaultV0Sunset)

	post := func(h http.Handler, target, body, accept string) *httptest.ResponseRecorder {
		req := authedRequest(http.MethodPost, target)
		req.Body = io.NopCloser(strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	assertCloudResourceRow := func(t *testing.T, body []byte, wantID string) {
		t.Helper()
		var resp struct {
			Entities []map[string]any `json:"entities"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("decode entities resolve response: %v (raw=%s)", err, string(body))
		}
		for _, row := range resp.Entities {
			if row["id"] != wantID {
				continue
			}
			if row["kind"] != "cloud_resource" {
				t.Fatalf("row.kind = %#v, want \"cloud_resource\"", row["kind"])
			}
			labels, _ := row["labels"].([]any)
			if len(labels) != 1 || labels[0] != "CloudResource" {
				t.Fatalf("row.labels = %#v, want [CloudResource]", row["labels"])
			}
			next, _ := row["next_selector"].(map[string]any)
			if next["argument"] != "resource_id" || next["value"] != wantID {
				t.Fatalf("row.next_selector = %#v, want resource_id=%s", next, wantID)
			}
			if row["repo_name"] != "orders-service" {
				t.Fatalf("row.repo_name = %#v, want orders-service", row["repo_name"])
			}
			return
		}
		t.Fatalf("entities = %#v, want CloudResource id=%q", resp.Entities, wantID)
	}

	t.Run("explicit cloud_resource exact match", func(t *testing.T) {
		body := `{"name":"orders-db","type":"cloud_resource","limit":5}`
		factory.takeQueries()
		on := post(onHandler, "/api/v0/entities/resolve", body, "")
		queries := factory.takeQueries()
		lib := post(library, "/api/v0/entities/resolve", body, "")
		_ = factory.takeQueries()

		if on.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", on.Code, on.Body.String())
		}
		if on.Body.String() != lib.Body.String() {
			t.Fatalf("ON != standalone\nON:  %s\nLIB: %s", on.Body.String(), lib.Body.String())
		}
		assertCloudResourceRow(t, on.Body.Bytes(), "cloud:aws:123456789012:us-east-1:aws_rds_instance:orders-db")
		for _, q := range queries {
			if strings.Contains(strings.ToUpper(q), "CALL") {
				t.Fatalf("default CloudResource seek must not emit CALL (ESHU_INFRA_SEARCH_KEY_READ off): %s", q)
			}
		}
	})

	t.Run("explicit cloud_resource name and uid prefix seeks use index-backed ORDER BY", func(t *testing.T) {
		cases := []struct {
			name      string
			target    string
			body      string
			wantID    string
			wantOrder string
		}{
			{
				name:      "name prefix",
				target:    "/api/v0/entities/resolve",
				body:      `{"name":"orders-","type":"cloud_resource","limit":5}`,
				wantID:    "cloud:aws:123456789012:us-east-1:aws_rds_instance:orders-db",
				wantOrder: "ORDER BY n.name ASC\nLIMIT $limit",
			},
			{
				name:      "uid prefix v1 alias",
				target:    "/api/v1/entities/resolve",
				body:      `{"name":"aws:1234","type":"cloud_resource","limit":5}`,
				wantID:    "aws:123456789012:us-east-1:aws_rds_instance:orders",
				wantOrder: "ORDER BY n.uid ASC\nLIMIT $limit",
			},
		}
		for _, tc := range cases {
			factory.takeQueries()
			on := post(onHandler, tc.target, tc.body, "")
			queries := factory.takeQueries()
			lib := post(library, "/api/v0/entities/resolve", tc.body, "")
			_ = factory.takeQueries()

			if on.Code != http.StatusOK {
				t.Fatalf("%s: status = %d, want 200 (body=%s)", tc.name, on.Code, on.Body.String())
			}
			if on.Body.String() != lib.Body.String() {
				t.Fatalf("%s: ON != standalone\nON:  %s\nLIB: %s", tc.name, on.Body.String(), lib.Body.String())
			}
			assertCloudResourceRow(t, on.Body.Bytes(), tc.wantID)
			sawOrder := false
			for _, q := range queries {
				if strings.Contains(q, tc.wantOrder) {
					sawOrder = true
				}
			}
			if !sawOrder {
				t.Fatalf("%s: queries did not include %q", tc.name, tc.wantOrder)
			}
		}
	})

	t.Run("untyped name-first resolution includes CloudResource", func(t *testing.T) {
		body := `{"name":"orders-db","limit":10}`
		factory.takeQueries()
		on := post(onHandler, "/api/v0/entities/resolve", body, "")
		_ = factory.takeQueries()
		lib := post(library, "/api/v0/entities/resolve", body, "")
		_ = factory.takeQueries()

		if on.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", on.Code, on.Body.String())
		}
		if on.Body.String() != lib.Body.String() {
			t.Fatalf("ON != standalone\nON:  %s\nLIB: %s", on.Body.String(), lib.Body.String())
		}
		assertCloudResourceRow(t, on.Body.Bytes(), "cloud:aws:123456789012:us-east-1:aws_rds_instance:orders-db")
	})

	t.Run("invalid and empty requests return 400; 2-rune prefix stays bounded", func(t *testing.T) {
		for _, bad := range []string{`{}`, `{"type":"cloud_resource"}`, `{not-json`} {
			on := post(onHandler, "/api/v0/entities/resolve", bad, "")
			lib := post(library, "/api/v0/entities/resolve", bad, "")
			if on.Code != http.StatusBadRequest || on.Body.String() != lib.Body.String() {
				t.Fatalf("body=%s: ON=(%d %s) LIB=(%d %s), want identical 400", bad, on.Code, on.Body.String(), lib.Code, lib.Body.String())
			}
		}

		// Two-rune query skips prefix seeks (< 3-rune floor from #12363).
		factory.takeQueries()
		short := post(onHandler, "/api/v0/entities/resolve", `{"name":"aw","type":"cloud_resource","limit":5}`, "")
		queries := factory.takeQueries()
		if short.Code != http.StatusOK {
			t.Fatalf("short query status = %d, want 200 (body=%s)", short.Code, short.Body.String())
		}
		for _, q := range queries {
			if strings.Contains(q, "STARTS WITH") {
				t.Fatalf("2-rune query unexpectedly issued prefix seek: %s", q)
			}
		}
	})
}
