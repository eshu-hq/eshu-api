// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/api"
)

type semanticBootFakeWorld struct {
	reads atomic.Int64
}

func (w *semanticBootFakeWorld) openFakeDB(t *testing.T, maxOpen int) *sql.DB {
	t.Helper()
	db := sql.OpenDB(semanticBootConnector{w: w})
	db.SetMaxOpenConns(maxOpen)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type semanticBootConnector struct{ w *semanticBootFakeWorld }

func (c semanticBootConnector) Connect(context.Context) (driver.Conn, error) {
	return semanticBootConn(c), nil
}
func (c semanticBootConnector) Driver() driver.Driver { return semanticBootDriver(c) }

type semanticBootDriver struct{ w *semanticBootFakeWorld }

func (d semanticBootDriver) Open(string) (driver.Conn, error) {
	return semanticBootConn(d), nil
}

type semanticBootConn struct{ w *semanticBootFakeWorld }

func (semanticBootConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (semanticBootConn) Close() error                             { return nil }
func (semanticBootConn) Begin() (driver.Tx, error)                { return nil, errors.New("no tx") }
func (semanticBootConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c semanticBootConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.w.reads.Add(1)
	if strings.Contains(query, "FROM fact_records") {
		if strings.Contains(query, "semantic.code_hint") {
			row := []byte(`{"fact_id":"sh-boot-1","fact_kind":"semantic.code_hint","scope_id":"s1","generation_id":"g1","source_system":"semantic_llm","observed_at":"2026-12-01T10:00:00Z","payload":{"hint_id":"h1","hint_type":"service_dependency","hint_text":"boot hint"}}`)
			return &semanticBootRows{cols: []string{"payload"}, rows: [][]driver.Value{{row}}}, nil
		}
		row := []byte(`{"fact_id":"so-boot-1","fact_kind":"semantic.documentation_observation","scope_id":"s1","generation_id":"g1","source_system":"semantic_llm","observed_at":"2026-12-01T10:00:00Z","payload":{"observation_id":"o1","observation_type":"endpoint_behavior","observation_text":"boot obs"}}`)
		return &semanticBootRows{cols: []string{"payload"}, rows: [][]driver.Value{{row}}}, nil
	}
	return &semanticBootRows{cols: []string{"ok"}}, nil
}

type semanticBootRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *semanticBootRows) Columns() []string { return r.cols }
func (r *semanticBootRows) Close() error      { return nil }
func (r *semanticBootRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func semanticClearWaveAndFindingsEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		pgpools.ReadDSNEnv,
		pgpools.ReadMaxConnsEnv,
		"ESHU_QUERY_PROFILE",
		"ESHU_API_READ_DSN",
		"ESHU_API_READ_DSN",
		"ESHU_COLLECTOR_INSTANCES_JSON",
		"ESHU_PROMETHEUS_MIMIR_COLLECTOR_INSTANCE_ID",
	} {
		t.Setenv(k, "")
	}
}

func TestSemanticBootInitRegistersBothWaveLanes(t *testing.T) {
	t.Parallel()
	for _, lane := range []api.WaveComputeLane{
		api.WaveLaneSemanticCodeHints,
		api.WaveLaneSemanticDocumentationObservations,
	} {
		if waveLaneWirers[lane] == nil {
			t.Fatalf("waveLaneWirers[%s] is nil, want registered via init()", lane)
		}
	}
}

func TestSemanticBootUnconfiguredZeroFindingsPool(t *testing.T) {
	semanticClearWaveAndFindingsEnv(t)

	b, err := newServer("key", slog.New(slog.DiscardHandler)).build()
	if err != nil {
		t.Fatalf("build() with unset findings DSN = %v, want nil", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	if b.findingsReader == nil || b.findingsReader.built || b.findingsReader.db != nil {
		t.Fatalf("unconfigured build touched findingsReader: %+v", b.findingsReader)
	}
	if got := countClosersNamed(b, pgPoolsCloser); got != 0 {
		t.Fatalf("unconfigured build opened %d findings pools, want 0", got)
	}

	for _, p := range []string{"/api/v0/semantic/code-hints?scope_id=s1", "/api/v0/semantic/documentation-observations?scope_id=s1"} {
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, waveBootReq(http.MethodGet, p, "", "Bearer key"))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("unconfigured %s = %d %q, want local unconfigured 503", p, rec.Code, rec.Body.String())
		}
	}
}

func TestSemanticBootWirerFailClosedAndConfigRefusals(t *testing.T) {
	t.Run("missing APIKey fails closed without reading findings or otel", func(t *testing.T) {
		t.Parallel()
		telCalled := false
		env := &recordingEnv{vars: map[string]string{
			pgpools.ReadDSNEnv: "postgres://findings:pw@127.0.0.1:5432/eshu",
		}}
		b := &boot{}
		b.findingsReader = newFindingsReaderRuntime(b, api.NewServer(""), env.get, slog.New(slog.DiscardHandler))
		h, missing, err := wireSemanticCodeHintsCompute(waveLaneBootDeps{
			Boot:   b,
			Getenv: env.get,
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				telCalled = true
				return nil, nil
			},
		})
		if err != nil || h != nil || !slices.Equal(missing, []string{"enforcement source (shared key)"}) || telCalled || slices.Contains(env.read, pgpools.ReadDSNEnv) {
			t.Fatalf("got h=%v missing=%v err=%v telCalled=%v read=%v, want enforcement-source missing without reading DSN/otel", h, missing, err, telCalled, env.read)
		}
		if b.findingsReader.built {
			t.Fatal("findings reader source built despite the missing API key")
		}
	})

	t.Run("nil Boot or findingsReader fails closed 503 never 501 or 200", func(t *testing.T) {
		t.Parallel()
		for name, b := range map[string]*boot{
			"nil_boot":            nil,
			"nil_findings_reader": {},
		} {
			srv := api.NewServer("key")
			err := applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{
				api.WaveLaneSemanticCodeHints:                 wireSemanticCodeHintsCompute,
				api.WaveLaneSemanticDocumentationObservations: wireSemanticDocumentationObservationsCompute,
			}, waveLaneBootDeps{
				Boot:   b,
				Server: srv,
				APIKey: "key",
				Getenv: bootEnv(nil),
			})
			if err != nil {
				t.Fatalf("%s applyWaveComputeLanes = %v", name, err)
			}
			h := srv.Handler(api.DefaultV0Sunset)
			for _, p := range []string{"/api/v0/semantic/code-hints?scope_id=s1", "/api/v0/semantic/documentation-observations?scope_id=s1"} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveBootReq(http.MethodGet, p, "", "Bearer key"))
				if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
					t.Fatalf("%s %s = %d %s, want local 503 unconfigured", name, p, rec.Code, rec.Body.String())
				}
			}
		}
	})

	t.Run("missing DSN and unready read pool fail closed 503", func(t *testing.T) {
		t.Parallel()
		// Cohesive boot (#889): one probe per role runs in
		// openPGPools, so probe error/absent/incompatible all
		// surface at the lane as a configured-but-unready read
		// pool carrying its missing pieces.
		for name, tc := range map[string]struct {
			dsn     string
			unready bool
		}{
			"unset_dsn":          {"", false},
			"probe_err":          {"postgres://user@localhost:5432/db?sslmode=disable", true},
			"probe_absent":       {"postgres://user@localhost:5432/db?sslmode=disable", true},
			"probe_incompatible": {"postgres://user@localhost:5432/db?sslmode=disable", true},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				tel, telErr := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
				if telErr != nil {
					t.Fatalf("buildTelemetry: %v", telErr)
				}
				t.Cleanup(func() { tel.shutdown(context.Background()) })

				env := bootEnv(map[string]string{
					pgpools.ReadDSNEnv: tc.dsn,
				})
				b := &boot{waveTelemetry: tel}
				if tc.unready {
					b.pgPools = stagedPGReadUnready(t, []string{"schema probe for the read role: incompatible (missing: fact_records.payload)"})
				}
				srv := api.NewServer("key")
				b.findingsReader = newFindingsReaderRuntime(b, srv, env, slog.New(slog.DiscardHandler))

				if err := applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{
					api.WaveLaneSemanticCodeHints: wireSemanticCodeHintsCompute,
				}, waveLaneBootDeps{
					Boot: b, Server: srv, APIKey: "key", Getenv: env,
				}); err != nil {
					t.Fatalf("applyWaveComputeLanes = %v", err)
				}
				t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

				rec := httptest.NewRecorder()
				srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, waveBootReq(http.MethodGet, "/api/v0/semantic/code-hints?scope_id=s1", "", "Bearer key"))
				if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
					t.Fatalf("%s = %d %s, want 503 unconfigured", name, rec.Code, rec.Body.String())
				}
			})
		}
	})

	t.Run("invalid query profile and invalid findings DSN refuse boot", func(t *testing.T) {
		t.Parallel()
		b := &boot{}
		_, _, err := wireSemanticCodeHintsCompute(waveLaneBootDeps{
			Boot:   b,
			APIKey: "key",
			Getenv: bootEnv(map[string]string{
				pgpools.ReadDSNEnv:   "postgres://findings:pw@127.0.0.1:5432/eshu",
				"ESHU_QUERY_PROFILE": "development",
			}),
		})
		if err == nil || !strings.Contains(err.Error(), "ESHU_QUERY_PROFILE") {
			t.Fatalf("invalid profile err = %v, want ESHU_QUERY_PROFILE refusal", err)
		}

		// Cohesive boot (#889): a malformed read DSN refuses in
		// pgpools.LoadConfig when the pools open, before any lane
		// wirer runs.
		bBad := &boot{api: api.NewServer("key")}
		if _, err := openPGPools(bBad, bBad.api, bootEnv(map[string]string{
			pgpools.ReadDSNEnv: "postgres://[::1",
		}), nil); err == nil {
			t.Fatal("expected boot refusal for malformed read DSN")
		}
	})

	t.Run("nil Getenv falls back to os.Getenv safely", func(t *testing.T) {
		t.Setenv(pgpools.ReadDSNEnv, "postgres://findings:pw@127.0.0.1:5432/eshu")
		t.Setenv("ESHU_QUERY_PROFILE", "sandbox")
		_, _, err := wireSemanticCodeHintsCompute(waveLaneBootDeps{APIKey: "key"})
		if err == nil || !strings.Contains(err.Error(), "ESHU_QUERY_PROFILE") {
			t.Fatalf("nil Getenv err = %v, want ESHU_QUERY_PROFILE refusal", err)
		}
	})
}

func TestSemanticBootLazySharingAndMuxDepsInvariants(t *testing.T) {
	t.Parallel()

	for _, withFindings := range []bool{false, true} {
		name := "semantic_only_lazy_findings_reader"
		if withFindings {
			name = "findings_plus_semantic_shared_reader"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := &semanticBootFakeWorld{}
			var telCalls atomic.Int64

			vars := map[string]string{
				pgpools.ReadDSNEnv: "postgres://reader:secret@127.0.0.1:5432/eshu?sslmode=disable",
			}
			env := bootEnv(vars)

			srv := api.NewServer("key")
			b := &boot{api: srv}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

			// Cohesive boot (#889): the shared read pool is staged
			// once on the boot; the findings reader and both
			// semantic lanes serve from that one pool and one
			// telemetry build.
			sharedDB := w.openFakeDB(t, 2)
			b.pgPools = stagedPGRead(sharedDB)
			telBuilder := func(g func(string) string, l *slog.Logger) (*telemetry, error) {
				telCalls.Add(1)
				return buildTelemetry(g, l)
			}
			rt := newFindingsReaderRuntime(b, srv, env, slog.New(slog.DiscardHandler))
			rt.buildTelemetry = telBuilder
			b.findingsReader = rt

			if withFindings {
				if err := applyFindingsCompute(srv, env, "key", nil, rt.source, nil, slog.New(slog.DiscardHandler)); err != nil {
					t.Fatalf("applyFindingsCompute = %v", err)
				}
			}
			if err := applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{
				api.WaveLaneSemanticCodeHints:                 wireSemanticCodeHintsCompute,
				api.WaveLaneSemanticDocumentationObservations: wireSemanticDocumentationObservationsCompute,
			}, waveLaneBootDeps{
				Boot: b, Server: srv, APIKey: "key", Getenv: env, buildTelemetry: telBuilder,
			}); err != nil {
				t.Fatalf("applyWaveComputeLanes = %v", err)
			}

			if telCalls.Load() != 1 {
				t.Fatalf("telemetry builds = %d, want 1 shared", telCalls.Load())
			}
			if !rt.built || rt.db != sharedDB {
				t.Fatalf("findings reader built=%v db=%p, want built over the shared read pool %p", rt.built, rt.db, sharedDB)
			}
			first, _, err := rt.source()
			if err != nil || first == nil || first.DB != sharedDB {
				t.Fatalf("source() = (%v, %v), want the shared read pool reader", first, err)
			}
			second, _, err := rt.source()
			if err != nil || second != first {
				t.Fatalf("second source() = (%v, %v), want the memoized reader", second, err)
			}
			if got := countClosersNamed(b, otelProvidersCloser); got != 1 {
				t.Fatalf("otel_providers closers = %d, want 1", got)
			}
		})
	}

	t.Run("CoreServeDeps invariants isolate env and graph", func(t *testing.T) {
		t.Parallel()
		db := statusFakePool(t, 2)
		poisonedEnv := bootEnv(map[string]string{
			"ESHU_CONTENT_SEARCH_MAX_RESULTS": "99",
			"OPENAI_API_KEY":                  "sk-secret",
		})
		deps := semanticMuxDeps(poisonedEnv, "key", db, nil, slog.New(slog.DiscardHandler))
		if deps.DB != db || deps.Graph != nil || deps.GraphDriven || deps.GraphBackend != "" {
			t.Fatalf("unexpected store/graph deps: %+v", deps)
		}
		if deps.ScopedTokenResolver != nil || deps.BrowserSessionResolver != nil || deps.GovernanceAudit != nil {
			t.Fatalf("unexpected auth/audit deps: %+v", deps)
		}
		if deps.Profile != localquery.QueryProfile("production") || !deps.AuthEnforcementConfigured || deps.APIKey != "key" {
			t.Fatalf("unexpected profile/auth deps: %+v", deps)
		}
		if deps.Getenv("OPENAI_API_KEY") != "" || deps.Getenv("ESHU_CONTENT_SEARCH_MAX_RESULTS") != "" {
			t.Fatal("semanticMuxDeps.Getenv must return empty string for every key")
		}
	})
}

func TestSemanticBootV1DirectRewriteAndFullStackAuthZeroCore(t *testing.T) {
	t.Parallel()

	w := &semanticBootFakeWorld{}
	db := w.openFakeDB(t, 2)
	directMux, err := buildSemanticMux(bootEnv(nil), "key", db, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("buildSemanticMux: %v", err)
	}
	for _, target := range []struct{ path, want string }{
		{"/api/v1/semantic/code-hints?scope_id=s1", `"code_hints"`},
		{"/api/v1/semantic/documentation-observations?scope_id=s1", `"observations"`},
	} {
		rec := httptest.NewRecorder()
		directMux.ServeHTTP(rec, waveBootReq(http.MethodGet, target.path, "", "Bearer key"))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), target.want) {
			t.Fatalf("direct v1 %s = %d %s, want 200 with %s", target.path, rec.Code, rec.Body.String(), target.want)
		}
	}
	var gotPath, gotRawPath string
	rawReq := waveBootReq(http.MethodGet, "/api/v1/semantic/code-hints?scope_id=s1", "", "Bearer key")
	rawReq.URL.RawPath = "/api/v1/semantic/code-hints"
	semanticV1RewriteHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotRawPath = r.URL.Path, r.URL.RawPath
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(httptest.NewRecorder(), rawReq)
	if gotPath != "/api/v0/semantic/code-hints" || gotRawPath != "/api/v0/semantic/code-hints" {
		t.Fatalf("semanticV1RewriteHandler rewrote Path=%q RawPath=%q, want /api/v0/semantic/code-hints", gotPath, gotRawPath)
	}

	env := bootEnv(map[string]string{
		pgpools.ReadDSNEnv: "postgres://reader:secret@127.0.0.1:5432/eshu?sslmode=disable",
	})
	srv := api.NewServer("key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	b.pgPools = stagedPGRead(db)
	b.findingsReader = newFindingsReaderRuntime(b, srv, env, slog.New(slog.DiscardHandler))

	if err := applyWaveComputeLanes(srv, map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneSemanticCodeHints:                 wireSemanticCodeHintsCompute,
		api.WaveLaneSemanticDocumentationObservations: wireSemanticDocumentationObservationsCompute,
	}, waveLaneBootDeps{
		Boot: b, Server: srv, APIKey: "key", Getenv: env,
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes: %v", err)
	}
	h := srv.Handler(api.DefaultV0Sunset)

	for _, okPath := range []string{
		"/api/v0/semantic/code-hints?scope_id=s1",
		"/api/v1/semantic/documentation-observations?scope_id=s1",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveBootReq(http.MethodGet, okPath, "", "Bearer key"))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", okPath, rec.Code, rec.Body.String())
		}
	}
	for _, missingPath := range []string{"/api/v0/semantic/code-hints", "/api/v0/semantic/documentation-observations"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveBootReq(http.MethodGet, missingPath, "", "Bearer key"))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"capability"`) {
			t.Fatalf("%s 400 = %d %s", missingPath, rec.Code, rec.Body.String())
		}
	}
	badLimit := httptest.NewRecorder()
	h.ServeHTTP(badLimit, waveBootReq(http.MethodGet, "/api/v0/semantic/code-hints?scope_id=s1&limit=0", "", "Bearer key"))
	if badLimit.Code != http.StatusBadRequest || !strings.Contains(badLimit.Body.String(), `"correlation_id"`) {
		t.Fatalf("bad limit 400 = %d %s", badLimit.Code, badLimit.Body.String())
	}

	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, waveBootReq(http.MethodGet, "/api/v0/semantic/code-hints?scope_id=s1", "", ""))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth = %d, want 401", unauth.Code)
	}

	foreign := httptest.NewRecorder()
	h.ServeHTTP(foreign, waveBootReq(http.MethodGet, "/api/v0/semantic/code-hints?scope_id=s1", "", "Bearer scoped-token"))
	sessReq := waveBootReq(http.MethodGet, "/api/v0/semantic/documentation-observations?scope_id=s1", "", "")
	sessReq.Header.Set("Cookie", "eshu_session=abc")
	sess := httptest.NewRecorder()
	h.ServeHTTP(sess, sessReq)
	if foreign.Code != http.StatusUnauthorized || sess.Code != http.StatusUnauthorized {
		t.Fatalf("foreign=%d sess=%d, want 401/401", foreign.Code, sess.Code)
	}
}
