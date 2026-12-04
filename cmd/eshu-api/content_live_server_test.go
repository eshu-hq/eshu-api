// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"database/sql"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/contentread"
)

// contentDestOptions shape one dest server over a contentLive database.
type contentDestOptions struct {
	// env is the dest boot environment (flags, embedder). The reader
	// DSN is supplied unless noDSN is set.
	env map[string]string
	// noDSN leaves ESHU_API_CONTENT_READ_DSN unset.
	noDSN bool
	// coreDown points the core origin at a closed listener, so any
	// forward fails; coreHits then stays zero by construction.
	coreDown bool
	// bare builds the server with no content wiring at all: the
	// forward eshu-api served before the content lane existed.
	bare bool
}

// contentDest is one dest server built through the real boot path
// (newContentReaderRuntime + applyContentCompute + buildContentMux).
type contentDest struct {
	handler     http.Handler
	library     http.Handler // nil when the boot built none
	libraryHits *atomic.Int32
	coreHits    *atomic.Int32
	logs        *bytes.Buffer         // boot and telemetry log lines
	rt          *contentReaderRuntime // nil when bare
}

// dest builds one more dest server over h's database whose core origin
// is h's reference mux behind a counting listener (or a closed one).
func (h *contentLive) dest(t *testing.T, opts contentDestOptions) *contentDest {
	t.Helper()
	d := &contentDest{libraryHits: &atomic.Int32{}, coreHits: &atomic.Int32{}}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.coreHits.Add(1)
		h.reference.ServeHTTP(w, r)
	}))
	coreURL := core.URL
	if opts.coreDown {
		core.Close()
	} else {
		t.Cleanup(core.Close)
	}
	vars := maps.Clone(opts.env)
	if vars == nil {
		vars = map[string]string{}
	}
	if !opts.noDSN {
		vars[contentread.DSNEnv] = h.db.roleDSN(h.role, "auto")
	}
	getenv := bootEnv(vars)
	log, logs := jsonBootLog()
	d.logs = logs
	srv := api.NewServer(coreURL, contentLiveKey).WithTelemetry(api.NewTelemetry(log))
	if !opts.bare {
		b := &boot{api: srv}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		rt := newContentReaderRuntime(b, srv, getenv, log)
		d.rt = rt
		build := func(getenv func(string) string, apiKey string, pool *sql.DB, instruments *coreserve.Instruments, log *slog.Logger) (http.Handler, error) {
			mux, err := buildContentMux(getenv, apiKey, pool, instruments, log)
			if err != nil {
				return nil, err
			}
			d.library = mux
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				d.libraryHits.Add(1)
				mux.ServeHTTP(w, r)
			}), nil
		}
		if err := applyContentCompute(srv, getenv, contentLiveKey, rt.source, build, log); err != nil {
			t.Fatalf("applyContentCompute: %v", err)
		}
	}
	d.handler = srv.Handler(api.V0SunsetFromEnv(bootEnv(nil)))
	return d
}

// contentDestCorrelationID is the caller correlation id every dest
// request carries. Dest echoes a caller value and mints a random one
// otherwise, so a fixed caller value keeps dest answers comparable
// byte for byte without widening the ruling's normalization list.
const contentDestCorrelationID = "content-live-correlation"

// serve runs req through the dest server (with the fixed caller
// correlation id unless req names one) and reports the answer with the
// core and library hits it caused.
func (d *contentDest) serve(req *http.Request) (contentAnswer, int32, int32) {
	if req.Header.Get("X-Correlation-ID") == "" {
		req.Header.Set("X-Correlation-ID", contentDestCorrelationID)
	}
	core, library := d.coreHits.Load(), d.libraryHits.Load()
	got := contentAnswerOf(serveContentLive(d.handler, req))
	return got, d.coreHits.Load() - core, d.libraryHits.Load() - library
}

// metrics renders GET /metrics of the dest server.
func (d *contentDest) metrics(t *testing.T) string {
	t.Helper()
	rec := serveContentLive(d.handler, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d", rec.Code)
	}
	return rec.Body.String()
}

// onlyContentFlag is the dest env with exactly route's flag set to
// value (and the embedder the harness uses).
func onlyContentFlag(route, value string) map[string]string {
	env := map[string]string{contentEmbedderEnv: "hash"}
	env[contentFlagOf(route)] = value
	return env
}

// contentFlagOf names route's compute flag (the census flag table).
func contentFlagOf(route string) string {
	return map[string]string{
		"/api/v0/content/files/read":                 api.ContentFilesReadComputeEnvVar,
		"/api/v0/content/files/lines":                api.ContentFilesLinesComputeEnvVar,
		"/api/v0/content/entities/read":              api.ContentEntitiesReadComputeEnvVar,
		"/api/v0/content/files/search":               api.ContentFilesSearchComputeEnvVar,
		"/api/v0/content/entities/search":            api.ContentEntitiesSearchComputeEnvVar,
		"/api/v0/content/dockerfile-installs/search": api.ContentDockerfileInstallsSearchComputeEnvVar,
		"/api/v0/content/php-config/search":          api.ContentPHPConfigSearchComputeEnvVar,
	}[route]
}
