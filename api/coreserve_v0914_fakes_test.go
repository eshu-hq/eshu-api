// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
)

// v0914KubernetesReadSpecKeys claims the three live Kubernetes GET paths
// mounted at go/coreserve v0.9.14 for TestD5Wiring_NoUndocumentedGETs.
// The four security paths are claimed by v0914ReadSpecKeys.
var v0914KubernetesReadSpecKeys = []string{
	kubernetesResourcesPath,
	kubernetesResourcesSummaryPath,
	kubernetesTopologyPath,
}

// v0914EscapedObjectID is a live object_id whose natural form carries
// slashes; callers must URL-escape it into one path segment.
const (
	v0914ObjectID        = "apps/v1/Deployment/default/web"
	v0914EscapedObjectID = "apps%2Fv1%2FDeployment%2Fdefault%2Fweb"
)

// k8sLiveQuery records one statement the library ran against the
// scripted kubernetes_live_objects_current world.
type k8sLiveQuery struct {
	sql  string
	args []any
}

// k8sLiveWorld scripts the kubernetes_live_objects_current read model:
// every list and lookup answers one Deployment row, every grouped
// summary answers one bucket. It records each statement so tests can
// assert the exact parameters the library bound.
type k8sLiveWorld struct {
	mu      sync.Mutex
	queries []k8sLiveQuery
}

func (w *k8sLiveWorld) record(query string, args []driver.NamedValue) {
	w.mu.Lock()
	defer w.mu.Unlock()
	vals := make([]any, len(args))
	for i, a := range args {
		vals[i] = a.Value
	}
	w.queries = append(w.queries, k8sLiveQuery{sql: query, args: vals})
}

func (w *k8sLiveWorld) snapshot() []k8sLiveQuery {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]k8sLiveQuery(nil), w.queries...)
}

// lastLiveQuery returns the most recent statement over the live table.
func (w *k8sLiveWorld) lastLiveQuery(t *testing.T) k8sLiveQuery {
	t.Helper()
	qs := w.snapshot()
	for i := len(qs) - 1; i >= 0; i-- {
		if strings.Contains(qs[i].sql, "kubernetes_live_objects_current") {
			return qs[i]
		}
	}
	t.Fatalf("no kubernetes_live_objects_current statement recorded (got %d statements)", len(qs))
	return k8sLiveQuery{}
}

// hasArg reports whether any bound argument renders as want.
func (q k8sLiveQuery) hasArg(want string) bool {
	for _, a := range q.args {
		if fmt.Sprint(a) == want {
			return true
		}
	}
	return false
}

type k8sLiveDriver struct{ w *k8sLiveWorld }

func (d k8sLiveDriver) Open(string) (driver.Conn, error)             { return k8sLiveConn(d), nil }
func (d k8sLiveDriver) Connect(context.Context) (driver.Conn, error) { return k8sLiveConn(d), nil }
func (d k8sLiveDriver) Driver() driver.Driver                        { return d }

type k8sLiveConn struct{ w *k8sLiveWorld }

func (k8sLiveConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (k8sLiveConn) Close() error                             { return nil }
func (k8sLiveConn) Begin() (driver.Tx, error)                { return nil, errors.New("no tx") }
func (k8sLiveConn) CheckNamedValue(*driver.NamedValue) error { return nil }

var k8sLiveObservedAt = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

func (c k8sLiveConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.w.record(query, args)
	if !strings.Contains(query, "kubernetes_live_objects_current") {
		return &k8sLiveRows{cols: []string{"x"}}, nil
	}
	if strings.Contains(query, "GROUP BY") {
		return &k8sLiveRows{
			cols: []string{"bucket", "object_count", "latest_observed_at", "earliest_observed_at", "total_buckets", "total_objects", "max_observed_at"},
			rows: [][]driver.Value{{"Deployment", int64(1), k8sLiveObservedAt, k8sLiveObservedAt, int64(1), int64(1), k8sLiveObservedAt}},
		}, nil
	}
	return &k8sLiveRows{
		cols: []string{
			"object_id", "cluster_id", "namespace", "kind", "api_version", "name", "labels",
			"desired_replicas", "ready_replicas", "pod_phase", "image_refs", "service_account",
			"node_name", "hostnames", "lb_hostnames", "owning_repo_id", "workload_id",
			"argocd_app", "observed_at", "scope_id",
		},
		rows: [][]driver.Value{{
			v0914ObjectID, "cluster-a", "default", "Deployment", "apps/v1", "web", `{"app":"web"}`,
			int64(2), int64(2), "", "{ghcr.io/eshu/web:v1}", "web-sa",
			"", "{}", "{}", "repo-web", "workload:web",
			"web-app", k8sLiveObservedAt, "scope-k8s",
		}},
	}, nil
}

type k8sLiveRows struct {
	cols []string
	rows [][]driver.Value
	next int
}

func (r *k8sLiveRows) Columns() []string { return r.cols }
func (*k8sLiveRows) Close() error        { return nil }
func (r *k8sLiveRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.next])
	r.next++
	return nil
}

// k8sLiveGraph answers every topology hop and repo binding with zero
// rows, counting calls so tests can prove the graph leg ran.
type k8sLiveGraph struct{ calls atomic.Int64 }

func (g *k8sLiveGraph) Run(context.Context, string, map[string]any) ([]map[string]any, error) {
	g.calls.Add(1)
	return nil, nil
}

func (g *k8sLiveGraph) RunSingle(context.Context, string, map[string]any) (map[string]any, error) {
	g.calls.Add(1)
	return nil, nil
}

// v0914KubernetesCoreMux builds the real pinned coreserve mux over the
// scripted live-object world. graph may be nil to model the PG-only
// kubernetes lane (no ESHU_API_GRAPH_READ_* opt-in).
func v0914KubernetesCoreMux(t *testing.T, w *k8sLiveWorld, graph localquery.GraphQuery) http.Handler {
	t.Helper()
	db := sql.OpenDB(k8sLiveDriver{w: w})
	t.Cleanup(func() { _ = db.Close() })
	deps := localquery.CoreServeDeps{
		DB:                        db,
		GraphBackend:              localquery.GraphBackendNeo4j,
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   localquery.QueryProfile("production"),
		Getenv:                    func(string) string { return "" },
	}
	if graph != nil {
		deps.Graph = graph
	}
	mux, err := localquery.NewCoreServeMux(deps)
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// pathValueRecorder is a stand-in library mux that records the
// object_id PathValue and the raw path it received for the topology
// route, answering 200 so tests can isolate eshu-api's own routing.
type pathValueRecorder struct {
	mu       sync.Mutex
	objectID []string
	rawPath  []string
	mux      *http.ServeMux
}

func newPathValueRecorder() *pathValueRecorder {
	rec := &pathValueRecorder{mux: http.NewServeMux()}
	rec.mux.HandleFunc("GET "+kubernetesTopologyPath, func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.objectID = append(rec.objectID, r.PathValue("object_id"))
		rec.rawPath = append(rec.rawPath, r.URL.EscapedPath())
		rec.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	return rec
}

func (p *pathValueRecorder) ServeHTTP(w http.ResponseWriter, r *http.Request) { p.mux.ServeHTTP(w, r) }

func (p *pathValueRecorder) seen() ([]string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.objectID...), append([]string(nil), p.rawPath...)
}
