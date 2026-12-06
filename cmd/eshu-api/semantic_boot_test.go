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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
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
	for _, lane := range api.WaveComputeLanes() {
		t.Setenv(api.WaveComputeEnvVar(lane), "")
	}
	for _, k := range []string{
		api.DocumentationComputeEnvVar,
		api.SecretsIAMComputeEnvVar,
		api.IaCComputeEnvVar,
		api.IaCDeadComputeEnvVar,
		api.TerraformDriftComputeEnvVar,
		api.AWSRuntimeDriftComputeEnvVar,
		findingsread.DSNEnv,
		findingsread.MaxConnsEnv,
		"ESHU_QUERY_PROFILE",
		"ESHU_API_ADMIN_READ_DSN",
		"ESHU_API_AUTH_READ_DSN",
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

func TestSemanticBootOffReadsOnlyFlagsAndZeroFindingsPool(t *testing.T) {
	semanticClearWaveAndFindingsEnv(t)
	t.Setenv(findingsread.DSNEnv, "postgres://not valid dsn should stay unread")

	var hits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"relayed":"`+r.URL.Path+`"}`)
	}))
	defer core.Close()

	b, err := newServer(core.URL, "key", slog.New(slog.DiscardHandler)).build()
	if err != nil {
		t.Fatalf("build() with OFF flags and invalid findings DSN = %v, want nil", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	if b.findingsReader == nil || b.findingsReader.built || b.findingsReader.db != nil {
		t.Fatalf("OFF build touched findingsReader: %+v", b.findingsReader)
	}
	if len(b.pools) != 0 {
		t.Fatalf("OFF build opened %d pools, want 0", len(b.pools))
	}

	for _, p := range []string{"/api/v0/semantic/code-hints?scope_id=s1", "/api/v0/semantic/documentation-observations?scope_id=s1"} {
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, waveBootReq(http.MethodGet, p, "", "Bearer key"))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("OFF %s = %d, want 202 core forward", p, rec.Code)
		}
	}
	if hits.Load() != 2 {
		t.Fatalf("OFF core hits = %d, want 2", hits.Load())
	}
}

func TestSemanticBootWirerFailClosedAndConfigRefusals(t *testing.T) {
	t.Run("missing APIKey fails closed without reading findings or otel", func(t *testing.T) {
		t.Parallel()
		telCalled := false
		env := &recordingEnv{vars: map[string]string{
			findingsread.DSNEnv: "postgres://findings:pw@127.0.0.1:5432/eshu",
		}}
		b := &boot{}
		b.findingsReader = newFindingsReaderRuntime(b, api.NewServer("http://127.0.0.1:1", ""), env.get, slog.New(slog.DiscardHandler))
		b.findingsReader.open = func(findingsread.Config, findingsread.OpenOptions) (*sql.DB, error) {
			t.Fatal("open must not be called when APIKey is empty")
			return nil, nil
		}
		h, missing, err := wireSemanticCodeHintsCompute(waveLaneBootDeps{
			Boot:   b,
			Getenv: env.get,
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
				telCalled = true
				return nil, nil
			},
		})
		if err != nil || h != nil || !slices.Equal(missing, []string{"enforcement source (shared key)"}) || telCalled || slices.Contains(env.read, findingsread.DSNEnv) {
			t.Fatalf("got h=%v missing=%v err=%v telCalled=%v read=%v, want enforcement-source missing without reading DSN/otel", h, missing, err, telCalled, env.read)
		}
	})

	t.Run("nil Boot or findingsReader fails closed 503 never 501 or 200", func(t *testing.T) {
		t.Parallel()
		for name, b := range map[string]*boot{
			"nil_boot":            nil,
			"nil_findings_reader": {},
		} {
			core := screamingCore(t)
			defer core.Close()
			srv := api.NewServer(core.URL, "key")
			err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
				Boot:   b,
				Server: srv,
				APIKey: "key",
				Getenv: bootEnv(map[string]string{
					api.SemanticCodeHintsComputeEnvVar:                 "1",
					api.SemanticDocumentationObservationsComputeEnvVar: "1",
				}),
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

	t.Run("missing DSN and non-compatible probes fail closed 503", func(t *testing.T) {
		t.Parallel()
		for name, reportErr := range map[string]struct {
			dsn     string
			verdict findingsread.Verdict
			err     error
		}{
			"unset_dsn":          {"", "", nil},
			"probe_err":          {"postgres://user@localhost:5432/db?sslmode=disable", "", errors.New("dial refused")},
			"probe_absent":       {"postgres://user@localhost:5432/db?sslmode=disable", findingsread.VerdictAbsent, nil},
			"probe_incompatible": {"postgres://user@localhost:5432/db?sslmode=disable", findingsread.VerdictIncompatible, nil},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				tel, telErr := buildTelemetry(bootEnv(nil), slog.New(slog.DiscardHandler))
				if telErr != nil {
					t.Fatalf("buildTelemetry: %v", telErr)
				}
				t.Cleanup(func() { tel.shutdown(context.Background()) })

				env := bootEnv(map[string]string{
					api.SemanticCodeHintsComputeEnvVar: "1",
					findingsread.DSNEnv:                reportErr.dsn,
				})
				b := &boot{waveTelemetry: tel}
				srv := api.NewServer("http://127.0.0.1:1", "key")
				rt := newFindingsReaderRuntime(b, srv, env, slog.New(slog.DiscardHandler))
				rt.open = func(findingsread.Config, findingsread.OpenOptions) (*sql.DB, error) {
					return statusFakePool(t, 2), nil
				}
				rt.probe = func(context.Context, *sql.DB) (findingsread.Report, error) {
					if reportErr.err != nil {
						return findingsread.Report{}, reportErr.err
					}
					return findingsread.Report{Verdict: reportErr.verdict, Missing: []string{"fact_records.payload"}}, nil
				}
				b.findingsReader = rt

				if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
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
			Getenv: bootEnv(map[string]string{"ESHU_QUERY_PROFILE": "development"}),
		})
		if err == nil || !strings.Contains(err.Error(), "ESHU_QUERY_PROFILE") {
			t.Fatalf("invalid profile err = %v, want ESHU_QUERY_PROFILE refusal", err)
		}

		env := bootEnv(map[string]string{
			api.SemanticCodeHintsComputeEnvVar: "1",
			findingsread.DSNEnv:                "postgres://[::1",
		})
		bBad := &boot{}
		srv := api.NewServer("http://127.0.0.1:1", "key")
		bBad.findingsReader = newFindingsReaderRuntime(bBad, srv, env, slog.New(slog.DiscardHandler))
		if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
			Boot: bBad, Server: srv, APIKey: "key", Getenv: env,
		}); err == nil {
			t.Fatal("expected boot refusal for malformed findings DSN")
		}
	})

	t.Run("nil Getenv falls back to os.Getenv safely", func(t *testing.T) {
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
			var openCalls, probeCalls, telCalls atomic.Int64

			vars := map[string]string{
				api.SemanticCodeHintsComputeEnvVar:                 "1",
				api.SemanticDocumentationObservationsComputeEnvVar: "1",
				findingsread.DSNEnv:                                "postgres://reader:secret@127.0.0.1:5432/eshu?sslmode=disable",
			}
			if withFindings {
				vars[api.DocumentationComputeEnvVar] = "1"
			}
			env := bootEnv(vars)

			srv := api.NewServer("http://127.0.0.1:1", "key")
			b := &boot{api: srv}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

			telBuilder := func(g func(string) string, l *slog.Logger) (*telemetry, error) {
				telCalls.Add(1)
				return buildTelemetry(g, l)
			}
			rt := newFindingsReaderRuntime(b, srv, env, slog.New(slog.DiscardHandler))
			rt.open = func(cfg findingsread.Config, _ findingsread.OpenOptions) (*sql.DB, error) {
				openCalls.Add(1)
				return w.openFakeDB(t, cfg.MaxConns()), nil
			}
			rt.probe = func(context.Context, *sql.DB) (findingsread.Report, error) {
				probeCalls.Add(1)
				return findingsread.Report{Verdict: findingsread.VerdictCompatible}, nil
			}
			rt.buildTelemetry = telBuilder
			b.findingsReader = rt

			if withFindings {
				if err := applyFindingsCompute(srv, env, "key", api.FindingsFlags{Documentation: true}, nil, rt.source, nil, slog.New(slog.DiscardHandler)); err != nil {
					t.Fatalf("applyFindingsCompute = %v", err)
				}
			}
			if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
				Boot: b, Server: srv, APIKey: "key", Getenv: env, buildTelemetry: telBuilder,
			}); err != nil {
				t.Fatalf("applyWaveComputeLanes = %v", err)
			}

			if openCalls.Load() != 1 || probeCalls.Load() != 1 || telCalls.Load() != 1 {
				t.Fatalf("open=%d probe=%d tel=%d, want 1/1/1 shared", openCalls.Load(), probeCalls.Load(), telCalls.Load())
			}
			if got := countClosersNamed(b, findingsReadPoolCloser); got != 1 {
				t.Fatalf("findings_read_pool closers = %d, want 1", got)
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
		if deps.Profile != coreserve.QueryProfile("production") || !deps.AuthEnforcementConfigured || deps.APIKey != "key" {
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

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		rw.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(rw, `{"relayed":true}`)
	}))
	defer core.Close()

	env := bootEnv(map[string]string{
		api.SemanticCodeHintsComputeEnvVar:                 "1",
		api.SemanticDocumentationObservationsComputeEnvVar: "true",
		findingsread.DSNEnv:                                "postgres://reader:secret@127.0.0.1:5432/eshu?sslmode=disable",
	})
	srv := api.NewServer(core.URL, "key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	rt := newFindingsReaderRuntime(b, srv, env, slog.New(slog.DiscardHandler))
	rt.open = func(cfg findingsread.Config, _ findingsread.OpenOptions) (*sql.DB, error) {
		return w.openFakeDB(t, cfg.MaxConns()), nil
	}
	rt.probe = func(context.Context, *sql.DB) (findingsread.Report, error) {
		return findingsread.Report{Verdict: findingsread.VerdictCompatible}, nil
	}
	b.findingsReader = rt

	if err := applyWaveComputeLanes(srv, waveLaneWirers, waveLaneBootDeps{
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
	if unauth.Code != http.StatusUnauthorized || coreHits.Load() != 0 {
		t.Fatalf("unauth = %d coreHits=%d, want 401/0", unauth.Code, coreHits.Load())
	}

	foreign := httptest.NewRecorder()
	h.ServeHTTP(foreign, waveBootReq(http.MethodGet, "/api/v0/semantic/code-hints?scope_id=s1", "", "Bearer scoped-token"))
	sessReq := waveBootReq(http.MethodGet, "/api/v0/semantic/documentation-observations?scope_id=s1", "", "")
	sessReq.Header.Set("Cookie", "eshu_session=abc")
	sess := httptest.NewRecorder()
	h.ServeHTTP(sess, sessReq)
	if foreign.Code != http.StatusAccepted || sess.Code != http.StatusAccepted || coreHits.Load() != 2 {
		t.Fatalf("relay foreign=%d sess=%d coreHits=%d, want 202/202/2", foreign.Code, sess.Code, coreHits.Load())
	}
}
