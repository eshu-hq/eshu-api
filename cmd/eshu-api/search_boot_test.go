// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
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

	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
)

type countingSearchSource struct {
	calls   atomic.Int32
	reader  *searchReader
	missing []string
	err     error
}

func (c *countingSearchSource) source() (*searchReader, []string, error) {
	c.calls.Add(1)
	return c.reader, c.missing, c.err
}

func countErrorLogs(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("decode log line %q: %v", line, err)
		}
		if lvl, _ := rec["level"].(string); lvl == "ERROR" {
			out = append(out, rec)
		}
	}
	return out
}

func TestApplySemanticSearchComputeAbsentDSNReadsOnlyDSN(t *testing.T) {
	t.Parallel()

	var readKeys []string
	getenv := func(k string) string {
		readKeys = append(readKeys, k)
		return ""
	}
	src := &countingSearchSource{}
	var builds atomic.Int32
	srv := api.NewServer("k")
	err := applySemanticSearchCompute(srv, getenv, "k", src.source, func(func(string) string, string, *sql.DB, *localtelemetry.Instruments, *slog.Logger) (http.Handler, error) {
		builds.Add(1)
		return http.NotFoundHandler(), nil
	}, nil)
	if err != nil {
		t.Fatalf("applySemanticSearchCompute(absent DSN): %v", err)
	}
	if !slices.Equal(readKeys, []string{pgpools.ReadDSNEnv}) {
		t.Fatalf("read keys = %v; want only [%s]", readKeys, pgpools.ReadDSNEnv)
	}
	if src.calls.Load() != 0 || builds.Load() != 0 {
		t.Fatalf("absent DSN opened source=%d build=%d; want 0/0", src.calls.Load(), builds.Load())
	}
}

func TestApplySemanticSearchComputeInvalidEmbedderRefusesBoot(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{"bogus", "HASH", "LOCAL_HASH", "openai", "provider"} {
		t.Run(bad, func(t *testing.T) {
			t.Parallel()
			src := &countingSearchSource{}
			srv := api.NewServer("k")
			err := applySemanticSearchCompute(srv, func(k string) string {
				switch k {
				case pgpools.ReadDSNEnv:
					return "postgres://ro@localhost/eshu"
				case searchEmbedderEnv:
					return bad
				default:
					return ""
				}
			}, "k", src.source, buildSearchMux, nil)
			if err == nil {
				t.Fatalf("embedder=%q succeeded; want refusal", bad)
			}
			if src.calls.Load() != 0 {
				t.Fatalf("source called before embedder check")
			}
		})
	}
}

func TestApplySemanticSearchComputeNonProductionProfileRefusesBoot(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{"dev", "staging", "PRODUCTION", "local"} {
		t.Run(bad, func(t *testing.T) {
			t.Parallel()
			src := &countingSearchSource{}
			srv := api.NewServer("k")
			err := applySemanticSearchCompute(srv, func(k string) string {
				switch k {
				case pgpools.ReadDSNEnv:
					return "postgres://ro@localhost/eshu"
				case searchQueryProfileEnv:
					return bad
				default:
					return ""
				}
			}, "k", src.source, buildSearchMux, nil)
			if err == nil {
				t.Fatalf("profile=%q succeeded; want refusal", bad)
			}
			if src.calls.Load() != 0 {
				t.Fatalf("source called before profile check")
			}
		})
	}
}

func TestApplySemanticSearchComputeProviderProfilesGuard(t *testing.T) {
	t.Parallel()

	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer core.Close()

	var logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, nil))
	src := &countingSearchSource{reader: &searchReader{DB: statusFakePool(t, 2)}}
	var builds atomic.Int32
	srv := api.NewServer("secret-key")
	err := applySemanticSearchCompute(srv, func(k string) string {
		switch k {
		case pgpools.ReadDSNEnv:
			return "postgres://ro@localhost/eshu"
		case searchProviderProfiles:
			return `[{"id":"remote","base_url":"http://127.0.0.1:1/unreachable"}]`
		case searchEmbedderEnv:
			return "   "
		default:
			return ""
		}
	}, "secret-key", src.source, func(func(string) string, string, *sql.DB, *localtelemetry.Instruments, *slog.Logger) (http.Handler, error) {
		builds.Add(1)
		return http.NotFoundHandler(), nil
	}, log)
	if err != nil {
		t.Fatalf("applySemanticSearchCompute: %v", err)
	}
	if src.calls.Load() != 0 || builds.Load() != 0 {
		t.Fatalf("provider profiles guard must not open pool or mux (src=%d build=%d)", src.calls.Load(), builds.Load())
	}
	errs := countErrorLogs(t, &logBuf)
	if len(errs) != 1 {
		t.Fatalf("error log count = %d; want 1 (%s)", len(errs), logBuf.String())
	}

	h := srv.Handler(api.DefaultV0Sunset)
	for _, mode := range []string{"keyword", "hybrid", "semantic"} {
		req := httptest.NewRequest(http.MethodPost, "/api/v0/search/semantic", strings.NewReader(`{"query":"q","mode":"`+mode+`"}`))
		req.Header.Set("Authorization", "Bearer secret-key")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("mode=%s status = %d; want uniform 503", mode, rec.Code)
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("coreHits = %d; want 0", coreHits.Load())
	}
}

func TestApplySemanticSearchComputeKeylessAndUnconfigured(t *testing.T) {
	t.Parallel()

	t.Run("keyless opens nothing and gate returns 401", func(t *testing.T) {
		var logBuf bytes.Buffer
		src := &countingSearchSource{}
		srv := api.NewServer("")
		err := applySemanticSearchCompute(srv, func(k string) string {
			if k == pgpools.ReadDSNEnv {
				return "postgres://ro@localhost/eshu"
			}
			return ""
		}, "", src.source, buildSearchMux, slog.New(slog.NewJSONHandler(&logBuf, nil)))
		if err != nil {
			t.Fatalf("keyless err = %v", err)
		}
		if src.calls.Load() != 0 {
			t.Fatalf("source called without apiKey")
		}
		if errs := countErrorLogs(t, &logBuf); len(errs) != 1 {
			t.Fatalf("error logs = %d; want 1", len(errs))
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v0/search/semantic", strings.NewReader(`{"query":"q"}`))
		req.Header.Set("Authorization", "Bearer anything")
		rec := httptest.NewRecorder()
		srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("keyless status = %d; want 401", rec.Code)
		}
	})

	t.Run("missing reader leaves local 503 without boot error", func(t *testing.T) {
		var logBuf bytes.Buffer
		src := &countingSearchSource{missing: []string{"reader pool"}}
		srv := api.NewServer("k")
		err := applySemanticSearchCompute(srv, func(k string) string {
			if k == pgpools.ReadDSNEnv {
				return "postgres://ro@localhost/eshu"
			}
			return ""
		}, "k", src.source, buildSearchMux, slog.New(slog.NewJSONHandler(&logBuf, nil)))
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v0/search/semantic", strings.NewReader(`{"query":"q"}`))
		req.Header.Set("Authorization", "Bearer k")
		rec := httptest.NewRecorder()
		srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d; want 503", rec.Code)
		}
	})

	t.Run("source error or build error refuses boot", func(t *testing.T) {
		srv := api.NewServer("k")
		srcErr := &countingSearchSource{err: errors.New("bad dsn")}
		if err := applySemanticSearchCompute(srv, func(k string) string {
			if k == pgpools.ReadDSNEnv {
				return "postgres://ro@localhost/eshu"
			}
			return ""
		}, "k", srcErr.source, buildSearchMux, slog.New(slog.NewJSONHandler(io.Discard, nil))); err == nil {
			t.Fatalf("source error succeeded; want refusal")
		}

		okSrc := &countingSearchSource{reader: &searchReader{DB: statusFakePool(t, 2)}}
		if err := applySemanticSearchCompute(srv, func(k string) string {
			if k == pgpools.ReadDSNEnv {
				return "postgres://ro@localhost/eshu"
			}
			return ""
		}, "k", okSrc.source, func(func(string) string, string, *sql.DB, *localtelemetry.Instruments, *slog.Logger) (http.Handler, error) {
			return nil, errors.New("mux error")
		}, nil); err == nil {
			t.Fatalf("mux build error succeeded; want refusal")
		}
	})
}
