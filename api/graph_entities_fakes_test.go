// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Shared in-process graph session double and coreserve mux harness for
// the graph-entities parity, zero-core, corpus, and benchmark suites
// (eshu-hq/eshu-api#229).

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

type graphEntitySeedItem struct {
	id           string
	name         string
	account      string
	resourceType string
}

// graphEntitiesFake is a graphread.SessionFactory backing the
// production QueryRunner in parity, zero-core, corpus, and bench tests.
type graphEntitiesFake struct {
	countErr     error
	listErr      error
	badCountRows []map[string]any
	blockCount   bool
	blockList    bool

	mu    sync.Mutex
	stmts []string
	calls atomic.Int64
}

func (g *graphEntitiesFake) NewReadSession(context.Context) graphread.Session {
	return graphEntitiesSession{g}
}

func (g *graphEntitiesFake) Close(context.Context) error { return nil }

func (g *graphEntitiesFake) statements() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.stmts...)
}

type graphEntitiesSession struct{ g *graphEntitiesFake }

func (s graphEntitiesSession) Close(context.Context) error { return nil }

func graphEntitiesSeedData() map[string][]graphEntitySeedItem {
	return map[string][]graphEntitySeedItem{
		"Workload": {
			{id: "wl-1", name: "api-gateway", account: "repo-api"},
			{id: "wl-2", name: "billing-worker", account: "repo-billing"},
			{id: "wl-3", name: "orders-api", account: "repo-orders"},
		},
		"Repository": {
			{id: "repo-1", name: "eshu-api"},
			{id: "repo-2", name: "eshu-web"},
		},
		"Module": {
			{id: "mod-1", name: "github.com/eshu-hq/eshu"},
			{id: "mod-2", name: "github.com/neo4j/neo4j-go-driver"},
		},
		"ContainerImage": {
			{id: "img-1", name: "ghcr.io/eshu-hq/api:v1"},
		},
		"Environment": {
			{id: "env-1", name: "ops-qa"},
			{id: "env-2", name: "ops-prod"},
		},
		"CloudResource": {
			{id: "cr-1", name: "bucket-alpha", account: "123456789012", resourceType: "aws_s3_bucket"},
			{id: "cr-2", name: "appsync-secret-key", account: "123456789012", resourceType: "aws_appsync_api_key"},
			{id: "cr-3", name: "queue-beta", account: "123456789012", resourceType: "aws_sqs_queue"},
		},
		"ExternalPrincipal": {
			{id: "ep-1", name: "arn:aws:iam::123456789012:role/reader", account: "123456789012"},
		},
		"SecurityGroupRule": {
			{id: "sg-1", name: "ingress-443"},
		},
	}
}

func (s graphEntitiesSession) Run(ctx context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	g := s.g
	g.calls.Add(1)
	g.mu.Lock()
	g.stmts = append(g.stmts, cypher)
	g.mu.Unlock()

	if strings.HasPrefix(cypher, "CALL {") {
		if g.blockCount {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if g.countErr != nil {
			return nil, g.countErr
		}
		if g.badCountRows != nil {
			return g.badCountRows, nil
		}
		seed := graphEntitiesSeedData()
		return []map[string]any{{
			"services":         int64(len(seed["Workload"])),
			"repositories":     int64(len(seed["Repository"])),
			"libraries":        int64(len(seed["Module"])),
			"container_images": int64(len(seed["ContainerImage"])),
			"environments":     int64(len(seed["Environment"])),
			"cloud_resources":  int64(len(seed["CloudResource"])),
			"identity_iam":     int64(len(seed["ExternalPrincipal"])),
			"networking":       int64(len(seed["SecurityGroupRule"])),
		}}, nil
	}

	if g.blockList {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if g.listErr != nil {
		return nil, g.listErr
	}
	label := extractMatchLabel(cypher)
	items := append([]graphEntitySeedItem(nil), graphEntitiesSeedData()[label]...)
	excludeAppSync := strings.Contains(cypher, "aws_appsync_api_key")
	q, _ := params["q"].(string)
	filtered := make([]graphEntitySeedItem, 0, len(items))
	for _, it := range items {
		if excludeAppSync && it.resourceType == "aws_appsync_api_key" {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(it.name), q) {
			continue
		}
		filtered = append(filtered, it)
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].name < filtered[j].name })
	offset, _ := params["offset"].(int)
	limit, _ := params["limit"].(int)
	if offset > len(filtered) {
		offset = len(filtered)
	}
	page := filtered[offset:]
	if limit > 0 && len(page) > limit {
		page = page[:limit]
	}
	rows := make([]map[string]any, 0, len(page))
	for _, it := range page {
		rows = append(rows, map[string]any{
			"id":      it.id,
			"name":    it.name,
			"account": it.account,
		})
	}
	return rows, nil
}

func extractMatchLabel(cypher string) string {
	const prefix = "MATCH (n:"
	idx := strings.Index(cypher, prefix)
	if idx < 0 {
		return ""
	}
	rest := cypher[idx+len(prefix):]
	end := strings.IndexByte(rest, ')')
	if end < 0 {
		return ""
	}
	return rest[:end]
}

func graphEntitiesQueryRunner(t testing.TB, fake *graphEntitiesFake) *graphread.QueryRunner {
	t.Helper()
	q, err := graphread.NewQueryRunner(fake, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	return q.ForGraphEntitiesLane()
}

func graphEntitiesSeededMux(t testing.TB, fake *graphEntitiesFake) http.Handler {
	t.Helper()
	var graph coreserve.GraphQuery
	if fake != nil {
		graph = graphEntitiesQueryRunner(t, fake)
	}
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     graph,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackend("neo4j"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func graphEntitiesServer(t testing.TB, library http.Handler, graphReady bool) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	t.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithGraphEntitiesCompute(true).
		WithGraphEntitiesLibrary(library).
		WithGraphEntitiesGraphReady(graphReady)
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

func serveGraphEntities(handler http.Handler, target, accept string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if headers == nil {
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, "parity-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
