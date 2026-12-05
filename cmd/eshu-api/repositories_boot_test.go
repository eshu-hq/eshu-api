// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// repositoriesEnv is graphEnv with the repositories flag on instead
// of the delta flag.
func repositoriesEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	vars[api.RepositoriesComputeEnvVar] = "true"
	delete(vars, api.DeltaUnionComputeEnvVar)
	return vars
}

// TestApplyRepositoriesComputeOffReadsOnlyTheFlag pins the dark
// lane: OFF reads only the repositories and catalog flags and
// nothing else, and never asks the graph or reader source.
func TestApplyRepositoriesComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	vars := repositoriesEnv(nil)
	vars[api.RepositoriesComputeEnvVar] = ""
	vars[api.CatalogComputeEnvVar] = ""
	env := &recordingEnv{vars: vars}
	graph := newGraphReadRuntime(&boot{}, env.get)
	readerCalls := 0
	source := func() (*repositoriesReader, []string, error) {
		readerCalls++
		return nil, nil, nil
	}
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyRepositoriesCompute(srv, env.get, "key", graph, source, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF: err = %v", err)
	}
	seen := env.keys()
	for key := range seen {
		if key != api.RepositoriesComputeEnvVar && key != api.CatalogComputeEnvVar {
			t.Errorf("OFF read %q; only the repositories and catalog flags may be read", key)
		}
	}
	if !seen[api.RepositoriesComputeEnvVar] || !seen[api.CatalogComputeEnvVar] {
		t.Errorf("OFF read keys = %v, want both %s and %s read", seen, api.RepositoriesComputeEnvVar, api.CatalogComputeEnvVar)
	}
	if graph.loadBuilt || graph.source != nil {
		t.Error("OFF asked the graph runtime; want no load and no open")
	}
	if readerCalls != 0 {
		t.Errorf("OFF asked the reader source %d times; want 0", readerCalls)
	}
}

// TestApplyRepositoriesComputeNoEnforcementStaysUnmounted pins that
// ON with no shared key and no scoped-token file builds no mux and
// opens no graph (an unenforced mux would answer anonymously).
func TestApplyRepositoriesComputeNoEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()

	get := bootEnv(repositoriesEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "")
	if err := applyRepositoriesCompute(srv, get, "", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the lane unmounted", err)
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "enforcement source") {
		t.Errorf("logs = %s, want one error naming the enforcement source", logs.String())
	}
	if graph.source != nil {
		t.Error("the graph opened with no enforcement source; want no open")
	}
}

// TestApplyRepositoriesComputeRefusesInvalidGraphConfig pins that
// an invalid graph config refuses the boot under the repositories
// flag.
func TestApplyRepositoriesComputeRefusesInvalidGraphConfig(t *testing.T) {
	t.Parallel()

	get := bootEnv(repositoriesEnv(map[string]string{graphread.EnvDatabase: "system"}))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("http://core.invalid", "key")
	err := applyRepositoriesCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.RepositoriesComputeEnvVar) || strings.Contains(err.Error(), "pw") {
		t.Fatalf("err = %v, want a refusal under the repositories flag without the password", err)
	}
}

// TestApplyRepositoriesComputeGraphAbsentBootsNotReady pins the
// missing-graph path: ON with no graph opt-in boots, logs the
// missing piece, and wires the lane not-ready (a flipped route
// would answer the local 503, proven in the api matrix).
func TestApplyRepositoriesComputeGraphAbsentBootsNotReady(t *testing.T) {
	t.Parallel()

	get := bootEnv(map[string]string{api.RepositoriesComputeEnvVar: "1"})
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyRepositoriesCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the lane not-ready", err)
	}
	if !strings.Contains(logs.String(), graphread.EnvURI) || !strings.Contains(logs.String(), `"graph_ready":false`) {
		t.Errorf("logs = %s, want the missing graph piece and graph_ready=false", logs.String())
	}
	if graph.source != nil {
		t.Error("a source opened with no graph opt-in")
	}
}

// TestApplyRepositoriesComputeWiresGraphReady pins the configured
// path: the shared source opens once (lazy dial) and the lane
// wires graph-ready; with no reader source the PG legs stay
// unready (db_ready=false).
func TestApplyRepositoriesComputeWiresGraphReady(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(repositoriesEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyRepositoriesCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	if graph.source == nil {
		t.Fatal("the shared source did not open")
	}
	t.Cleanup(func() { _ = graph.source.Close(context.Background()) })
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":false`) {
		t.Errorf("logs = %s, want graph_ready=true and db_ready=false (no reader source in this build shape)", logs.String())
	}
}

// TestApplyRepositoriesComputeWiresDBReadyFromReader pins that a
// probed repositories reader lends its own pool to the mux
// (db_ready=true), and a missing piece leaves the PG legs
// unready (db_ready=false) without darkening graph readiness.
// The OFF lane never asks the reader source.
func TestApplyRepositoriesComputeWiresDBReadyFromReader(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	b := &boot{}
	get := bootEnv(repositoriesEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	ready := (&countingRepositoriesSource{reader: &repositoriesReader{DB: pool}}).source
	if err := applyRepositoriesCompute(srv, get, "key", graph, ready, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) {
		t.Errorf("logs = %s, want graph_ready=true and db_ready=true", logs.String())
	}
}

// TestApplyRepositoriesComputeReaderMissingKeepsGraphReady pins the
// split: a missing reader (no DSN, failed probe) logs one error
// line and wires db_ready=false while the graph routes still
// serve (graph_ready=true).
func TestApplyRepositoriesComputeReaderMissingKeepsGraphReady(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(repositoriesEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	missing := (&countingRepositoriesSource{missing: []string{"reader pool (ESHU_API_REPOSITORIES_READ_DSN)"}}).source
	if err := applyRepositoriesCompute(srv, get, "key", graph, missing, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want a boot with the PG legs unconfigured", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":false`) ||
		!strings.Contains(logs.String(), "ESHU_API_REPOSITORIES_READ_DSN") {
		t.Errorf("logs = %s, want graph_ready=true, db_ready=false, and the missing DSN", logs.String())
	}
}

// TestApplyRepositoriesComputeReaderErrorRefusesBoot pins that an
// invalid reader configuration (a source error) refuses the
// boot under the repositories flag.
func TestApplyRepositoriesComputeReaderErrorRefusesBoot(t *testing.T) {
	t.Parallel()

	get := bootEnv(repositoriesEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("http://core.invalid", "key")
	broken := (&countingRepositoriesSource{err: errRepositoriesSeamBoom}).source
	err := applyRepositoriesCompute(srv, get, "key", graph, broken, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), api.RepositoriesComputeEnvVar) {
		t.Fatalf("err = %v, want a refusal under the repositories flag", err)
	}
}

// catalogEnv is graphEnv with only ESHU_API_CATALOG_COMPUTE on.
func catalogEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	vars[api.CatalogComputeEnvVar] = "true"
	delete(vars, api.DeltaUnionComputeEnvVar)
	delete(vars, api.RepositoriesComputeEnvVar)
	return vars
}

// TestApplyRepositoriesComputeCatalogFlagAlone pins booting with
// ESHU_API_CATALOG_COMPUTE=true while ESHU_API_REPOSITORIES_COMPUTE
// stays off: the shared graph and reader pool wire under the catalog
// flag label, GET /api/v0/catalog executes locally with zero core
// contact, and GET /api/v0/repositories still relays to core.
func TestApplyRepositoriesComputeCatalogFlagAlone(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	b := &boot{}
	get := bootEnv(catalogEnv(nil))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	core, hits := countingCore(t)
	srv := api.NewServer(core.URL, "key")
	ready := (&countingRepositoriesSource{reader: &repositoriesReader{DB: pool}}).source
	if err := applyRepositoriesCompute(srv, get, "key", graph, ready, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	if graph.source == nil {
		t.Fatal("the shared source did not open")
	}
	for _, want := range []string{
		`"flag":"` + api.CatalogComputeEnvVar + `"`,
		`"graph_ready":true`,
		`"db_ready":true`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs = %s, want %s", logs.String(), want)
		}
	}

	// Behavioral dispatch check: dropping WithCatalogCompute(catalogOn)
	// would relay /api/v0/catalog to core; dropping WithRepositoriesLibrary,
	// WithRepositoriesGraphReady, or WithRepositoriesDBReady would stop at
	// the seam's "not configured" 503 instead of reaching the wired mux.
	catRec := bootServeSupply(srv, "key", "/api/v0/catalog")
	catBody := catRec.Body.String()
	if hits.Load() != 0 || strings.Contains(catBody, `"relayed":true`) {
		t.Fatalf("GET /api/v0/catalog hit core (code=%d hits=%d body=%q); want local lane", catRec.Code, hits.Load(), catBody)
	}
	if strings.Contains(catBody, "not configured") || catRec.Code != http.StatusServiceUnavailable || !strings.Contains(catBody, "graph temporarily unavailable") {
		t.Fatalf("GET /api/v0/catalog = %d body=%q; want wired coreserve mux graph-unavailable 503 (not seam not-configured 503)", catRec.Code, catBody)
	}
	repoRec := bootServeSupply(srv, "key", "/api/v0/repositories")
	if repoRec.Code != http.StatusOK || !strings.Contains(repoRec.Body.String(), `"relayed":true`) || hits.Load() != 1 {
		t.Fatalf("GET /api/v0/repositories = %d hits=%d body=%q; want relay to core (1 hit)", repoRec.Code, hits.Load(), repoRec.Body.String())
	}
}

// TestApplyRepositoriesComputeBothFlagsOn pins booting with both
// ESHU_API_REPOSITORIES_COMPUTE and ESHU_API_CATALOG_COMPUTE on:
// one shared graph source and one shared reader pool wire both flags,
// and neither GET /api/v0/catalog nor GET /api/v0/repositories hits core.
func TestApplyRepositoriesComputeBothFlagsOn(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	b := &boot{}
	get := bootEnv(repositoriesEnv(map[string]string{api.CatalogComputeEnvVar: "1"}))
	graph := newGraphReadRuntime(b, get)
	var logs bytes.Buffer
	core, hits := countingCore(t)
	srv := api.NewServer(core.URL, "key")
	ready := (&countingRepositoriesSource{reader: &repositoriesReader{DB: pool}}).source
	if err := applyRepositoriesCompute(srv, get, "key", graph, ready, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v", err)
	}
	t.Cleanup(func() {
		if graph.source != nil {
			_ = graph.source.Close(context.Background())
		}
	})
	wantFlag := `"flag":"` + api.RepositoriesComputeEnvVar + `,` + api.CatalogComputeEnvVar + `"`
	if !strings.Contains(logs.String(), wantFlag) || !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) {
		t.Errorf("logs = %s, want combined flag %s and both stores ready", logs.String(), wantFlag)
	}

	for _, target := range []string{"/api/v0/catalog", "/api/v0/repositories"} {
		rec := bootServeSupply(srv, "key", target)
		body := rec.Body.String()
		if hits.Load() != 0 || strings.Contains(body, `"relayed":true`) {
			t.Fatalf("GET %s hit core (code=%d hits=%d body=%q); want local lane", target, rec.Code, hits.Load(), body)
		}
		if strings.Contains(body, "not configured") || rec.Code != http.StatusServiceUnavailable || !strings.Contains(body, "graph temporarily unavailable") {
			t.Fatalf("GET %s = %d body=%q; want wired coreserve mux graph-unavailable 503 (not seam not-configured 503)", target, rec.Code, body)
		}
	}
}

// TestApplyRepositoriesComputeFlagDispatchMatrix proves that
// applyRepositoriesCompute wires WithRepositoriesCompute and
// WithCatalogCompute independently across all four flag combinations
// through live HTTP dispatch against a counting core origin.
func TestApplyRepositoriesComputeFlagDispatchMatrix(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name         string
		repoFlag     string
		catalogFlag  string
		wantCatLocal bool
		wantRepLocal bool
	}{
		{"both off", "", "", false, false},
		{"catalog only", "", "1", true, false},
		{"repositories only", "1", "", false, true},
		{"both on", "1", "1", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			get := bootEnv(map[string]string{
				api.RepositoriesComputeEnvVar: tc.repoFlag,
				api.CatalogComputeEnvVar:      tc.catalogFlag,
			})
			graph := newGraphReadRuntime(&boot{}, get)
			core, hits := countingCore(t)
			srv := api.NewServer(core.URL, "key")
			if err := applyRepositoriesCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
				t.Fatalf("applyRepositoriesCompute: %v", err)
			}

			var wantHits int64
			catRec := bootServeSupply(srv, "key", "/api/v0/catalog")
			if tc.wantCatLocal {
				if catRec.Code != http.StatusServiceUnavailable || !strings.Contains(catRec.Body.String(), "eshu-api: catalog compute is not configured") {
					t.Errorf("catalog = %d %q, want local catalog 503", catRec.Code, catRec.Body.String())
				}
			} else {
				wantHits++
				if catRec.Code != http.StatusOK || !strings.Contains(catRec.Body.String(), `"relayed":true`) {
					t.Errorf("catalog = %d %q, want core relay 200", catRec.Code, catRec.Body.String())
				}
			}
			if hits.Load() != wantHits {
				t.Errorf("after catalog: core hits = %d, want %d", hits.Load(), wantHits)
			}

			repoRec := bootServeSupply(srv, "key", "/api/v0/repositories")
			if tc.wantRepLocal {
				if repoRec.Code != http.StatusServiceUnavailable || !strings.Contains(repoRec.Body.String(), "eshu-api: repositories compute is not configured") {
					t.Errorf("repositories = %d %q, want local repositories 503", repoRec.Code, repoRec.Body.String())
				}
			} else {
				wantHits++
				if repoRec.Code != http.StatusOK || !strings.Contains(repoRec.Body.String(), `"relayed":true`) {
					t.Errorf("repositories = %d %q, want core relay 200", repoRec.Code, repoRec.Body.String())
				}
			}
			if hits.Load() != wantHits {
				t.Errorf("after repositories: core hits = %d, want %d", hits.Load(), wantHits)
			}
		})
	}
}

// TestApplyRepositoriesComputeCatalogFlagEdgeCases pins missing
// enforcement, invalid/absent graph, and missing/erroring reader when
// only ESHU_API_CATALOG_COMPUTE is on.
func TestApplyRepositoriesComputeCatalogFlagEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("no enforcement stays unmounted", func(t *testing.T) {
		t.Parallel()
		get := bootEnv(catalogEnv(nil))
		graph := newGraphReadRuntime(&boot{}, get)
		var logs bytes.Buffer
		srv := api.NewServer("http://core.invalid", "")
		if err := applyRepositoriesCompute(srv, get, "", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
			t.Fatalf("err = %v", err)
		}
		if !strings.Contains(logs.String(), api.CatalogComputeEnvVar) || !strings.Contains(logs.String(), "enforcement source") {
			t.Errorf("logs = %s, want catalog flag and enforcement source error", logs.String())
		}
		if graph.source != nil {
			t.Error("graph opened without enforcement source")
		}
	})

	t.Run("invalid graph refuses boot under catalog flag", func(t *testing.T) {
		t.Parallel()
		get := bootEnv(catalogEnv(map[string]string{graphread.EnvDatabase: "system"}))
		graph := newGraphReadRuntime(&boot{}, get)
		srv := api.NewServer("http://core.invalid", "key")
		err := applyRepositoriesCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err == nil || !strings.Contains(err.Error(), api.CatalogComputeEnvVar) || strings.Contains(err.Error(), "pw") {
			t.Fatalf("err = %v, want refusal under catalog flag without password", err)
		}
	})

	t.Run("absent graph boots not ready", func(t *testing.T) {
		t.Parallel()
		get := bootEnv(map[string]string{api.CatalogComputeEnvVar: "1"})
		graph := newGraphReadRuntime(&boot{}, get)
		var logs bytes.Buffer
		srv := api.NewServer("http://core.invalid", "key")
		if err := applyRepositoriesCompute(srv, get, "key", graph, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
			t.Fatalf("err = %v", err)
		}
		if !strings.Contains(logs.String(), api.CatalogComputeEnvVar) || !strings.Contains(logs.String(), `"graph_ready":false`) {
			t.Errorf("logs = %s, want catalog flag and graph_ready=false", logs.String())
		}
	})

	t.Run("reader error refuses boot under catalog flag", func(t *testing.T) {
		t.Parallel()
		get := bootEnv(catalogEnv(nil))
		graph := newGraphReadRuntime(&boot{}, get)
		srv := api.NewServer("http://core.invalid", "key")
		broken := (&countingRepositoriesSource{err: errRepositoriesSeamBoom}).source
		err := applyRepositoriesCompute(srv, get, "key", graph, broken, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err == nil || !strings.Contains(err.Error(), api.CatalogComputeEnvVar) {
			t.Fatalf("err = %v, want refusal under catalog flag", err)
		}
	})
}
