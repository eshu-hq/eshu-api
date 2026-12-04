// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Content boot (epic eshu-hq/eshu-api#69 content section; ruling on
// #69, comment 7397169629): the dark flags, the any-on gate over the
// pool source and the mux builder, the embedder refusal, the
// provider-profile rule, the enforcement gate, and the production mux
// wiring.

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// errContentSeamBoom is the fixed seam failure the refusal legs feed.
var errContentSeamBoom = errors.New("content seam refused")

// countingContentSource is the seam-counting fake reader source.
type countingContentSource struct {
	calls   int
	reader  *contentReader
	missing []string
	err     error
}

func (c *countingContentSource) source() (*contentReader, []string, error) {
	c.calls++
	if c.err != nil {
		return nil, nil, c.err
	}
	if len(c.missing) > 0 {
		return nil, c.missing, nil
	}
	return c.reader, nil, nil
}

// countingContentBuilder is the seam-counting fake mux builder; it
// records what the boot handed it.
type countingContentBuilder struct {
	calls  int
	db     *sql.DB
	getenv func(string) string
	apiKey string
	err    error
}

func (c *countingContentBuilder) build(getenv func(string) string, apiKey string, db *sql.DB, _ *coreserve.Instruments, _ *slog.Logger) (http.Handler, error) {
	c.calls++
	c.db, c.getenv, c.apiKey = db, getenv, apiKey
	if c.err != nil {
		return nil, c.err
	}
	return http.NotFoundHandler(), nil
}

// contentBootEnv turns every content flag on over extra.
func contentBootEnv(extra map[string]string) map[string]string {
	vars := map[string]string{}
	for _, name := range api.ContentComputeEnvVars() {
		vars[name] = "true"
	}
	for k, v := range extra {
		vars[k] = v
	}
	return vars
}

func jsonBootLog() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewJSONHandler(&buf, nil)), &buf
}

// TestApplyContentComputeOffReadsOnlyTheFlags pins the dark default:
// with every flag off the boot reads the seven flags and nothing
// else, and never calls the pool source or the mux builder.
func TestApplyContentComputeOffReadsOnlyTheFlags(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{
		"ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER": "not-a-valid-embedder",
		"ESHU_API_CONTENT_READ_DSN":           "postgres://x",
	}}
	source, builder := &countingContentSource{}, &countingContentBuilder{}
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyContentCompute(srv, env.get, "key", source.source, builder.build, nil); err != nil {
		t.Fatalf("OFF: err = %v (an invalid embedder must not refuse a dark boot)", err)
	}
	flags := map[string]bool{}
	for _, name := range api.ContentComputeEnvVars() {
		flags[name] = true
	}
	for key := range env.keys() {
		if !flags[key] {
			t.Errorf("OFF read %q; only the seven content flags may be read", key)
		}
	}
	if source.calls != 0 || builder.calls != 0 {
		t.Fatalf("OFF: source %d, builder %d, want neither called", source.calls, builder.calls)
	}
}

// TestApplyContentComputeAnyFlagOpensTheLane pins that any one flag
// wires the lane: with a shared key and a working source, each single
// flag on calls the source and the builder exactly once.
func TestApplyContentComputeAnyFlagOpensTheLane(t *testing.T) {
	t.Parallel()

	for _, name := range api.ContentComputeEnvVars() {
		source := &countingContentSource{reader: &contentReader{DB: statusFakePool(t, 2)}}
		builder := &countingContentBuilder{}
		srv := api.NewServer("http://core.invalid", "key")
		log, _ := jsonBootLog()
		if err := applyContentCompute(srv, bootEnv(map[string]string{name: "1"}), "key", source.source, builder.build, log); err != nil {
			t.Fatalf("%s: err = %v", name, err)
		}
		if source.calls != 1 || builder.calls != 1 {
			t.Fatalf("%s: source %d, builder %d, want one each", name, source.calls, builder.calls)
		}
	}
}

// TestApplyContentComputeRefusesInvalidEmbedder pins the ruling's
// refusal: an invalid embedder with a content flag on refuses the boot
// before the content pool opens, naming the variable but never its value.
func TestApplyContentComputeRefusesInvalidEmbedder(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"auto", "bogus-canary", "HASH", "hash2"} {
		source, builder := &countingContentSource{}, &countingContentBuilder{}
		srv := api.NewServer("http://core.invalid", "key")
		err := applyContentCompute(srv, bootEnv(contentBootEnv(map[string]string{contentEmbedderEnv: value})), "key", source.source, builder.build, nil)
		if err == nil || !strings.Contains(err.Error(), contentEmbedderEnv) || strings.Contains(err.Error(), strconv.Quote(value)) || strings.Contains(err.Error(), "canary") {
			t.Fatalf("%q: err = %v, want a refusal naming %s without the value", value, err, contentEmbedderEnv)
		}
		if source.calls != 0 || builder.calls != 0 {
			t.Fatalf("%q: source %d, builder %d, want the refusal before either", value, source.calls, builder.calls)
		}
	}
}

// TestContentEmbedderValidMatchesCore pins dest's embedder check to
// the pinned library: for every candidate, contentEmbedderValid agrees
// with whether the production mux builds under that value, so the boot
// refusal can never drift from core's own.
func TestContentEmbedderValidMatchesCore(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"", " ", "hash", " hash ", "local_hash", "auto_hash", "auto", "HASH", "local", "none", "openai"} {
		_, err := buildContentMux(bootEnv(map[string]string{contentEmbedderEnv: value}), "key", nil, nil, slog.New(slog.DiscardHandler))
		if got, want := contentEmbedderValid(value), err == nil; got != want {
			t.Errorf("%q: contentEmbedderValid = %v, core mux builds = %v (err %v)", value, got, want, err)
		}
	}
}

// TestApplyContentComputeNoKeyStaysUnconfigured pins the enforcement
// gate: scoped resolution is excluded, so with no shared key the lane
// has no enforcement source; it logs one error, opens nothing, and
// builds no mux (an unenforced library mux would answer anonymously).
func TestApplyContentComputeNoKeyStaysUnconfigured(t *testing.T) {
	t.Parallel()

	source, builder := &countingContentSource{}, &countingContentBuilder{}
	log, logs := jsonBootLog()
	srv := api.NewServer("http://core.invalid", "")
	if err := applyContentCompute(srv, bootEnv(contentBootEnv(nil)), "", source.source, builder.build, log); err != nil {
		t.Fatalf("err = %v, want a boot with the lane unconfigured", err)
	}
	if source.calls != 0 || builder.calls != 0 {
		t.Fatalf("source %d, builder %d, want neither without a shared key", source.calls, builder.calls)
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "enforcement source") {
		t.Fatalf("logs = %s, want one error naming the enforcement source", logs.String())
	}
}

// TestApplyContentComputeReaderMissingLeavesLibraryUnset pins the
// local 503 path: a missing reader (unset DSN, superuser, standby,
// missing grant, revoked EXECUTE — all filed by the runtime as missing
// pieces) logs one error and builds no mux, so every flipped ON route
// answers the local 503 and never a forward; a route whose leaf has not
// merged keeps the core forward.
func TestApplyContentComputeReaderMissingLeavesLibraryUnset(t *testing.T) {
	t.Parallel()

	source := &countingContentSource{missing: []string{"reader pool (ESHU_API_CONTENT_READ_DSN)"}}
	builder := &countingContentBuilder{}
	log, logs := jsonBootLog()
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyContentCompute(srv, bootEnv(contentBootEnv(nil)), "key", source.source, builder.build, log); err != nil {
		t.Fatalf("err = %v", err)
	}
	if builder.calls != 0 {
		t.Fatalf("builder %d, want no mux over a missing reader", builder.calls)
	}
	for _, want := range []string{`"level":"ERROR"`, "ESHU_API_CONTENT_READ_DSN", `"library_ready":false`} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	}
}

// TestApplyContentComputeRefusals pins the boot refusals under ON: a
// source error (invalid reader config, budget overflow) and a mux
// build failure.
func TestApplyContentComputeRefusals(t *testing.T) {
	t.Parallel()

	ready := &contentReader{DB: statusFakePool(t, 2)}
	for name, tc := range map[string]struct {
		source  *countingContentSource
		builder *countingContentBuilder
		want    error
	}{
		"source":  {&countingContentSource{err: errContentSeamBoom}, &countingContentBuilder{}, errContentSeamBoom},
		"builder": {&countingContentSource{reader: ready}, &countingContentBuilder{err: errContentSeamBoom}, errContentSeamBoom},
	} {
		srv := api.NewServer("http://core.invalid", "key")
		err := applyContentCompute(srv, bootEnv(contentBootEnv(nil)), "key", tc.source.source, tc.builder.build, nil)
		if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), "content compute") {
			t.Fatalf("%s: err = %v, want the wrapped refusal", name, err)
		}
	}
}

// TestApplyContentComputeWiresTheLibrary pins the ready path: the
// builder gets the probed pool and the shared key, one info line
// reports library_ready, and no body or env value is logged.
func TestApplyContentComputeWiresTheLibrary(t *testing.T) {
	t.Parallel()

	pool := statusFakePool(t, 2)
	source := &countingContentSource{reader: &contentReader{DB: pool}}
	builder := &countingContentBuilder{}
	log, logs := jsonBootLog()
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyContentCompute(srv, bootEnv(contentBootEnv(map[string]string{contentEmbedderEnv: "hash"})), "key", source.source, builder.build, log); err != nil {
		t.Fatalf("err = %v", err)
	}
	if builder.calls != 1 || builder.db != pool || builder.apiKey != "key" {
		t.Fatalf("builder = %+v, want one build over the probed pool with the shared key", builder)
	}
	if !strings.Contains(logs.String(), `"library_ready":true`) || strings.Contains(logs.String(), `"level":"ERROR"`) {
		t.Fatalf("logs = %s, want one ready line and no error", logs.String())
	}
}

// TestApplyContentComputeProviderProfiles pins the ruling's rule: a
// non-empty provider-profiles registry with the embedder unset logs
// one error naming the
// variable (never its value), the mux still builds for the other
// routes, and the registry never reaches the mux's getenv.
func TestApplyContentComputeProviderProfiles(t *testing.T) {
	t.Parallel()

	const canary = `[{"profile_id":"canary-profile-value"}]`
	source := &countingContentSource{reader: &contentReader{DB: statusFakePool(t, 2)}}
	builder := &countingContentBuilder{}
	log, logs := jsonBootLog()
	srv := api.NewServer("http://core.invalid", "key")
	env := contentBootEnv(map[string]string{contentProviderProfilesEnv: canary})
	if err := applyContentCompute(srv, bootEnv(env), "key", source.source, builder.build, log); err != nil {
		t.Fatalf("err = %v", err)
	}
	if builder.calls != 1 {
		t.Fatalf("builder %d, want the mux built for point reads and the other searches", builder.calls)
	}
	if got := strings.Count(logs.String(), `"level":"ERROR"`); got != 1 || !strings.Contains(logs.String(), contentProviderProfilesEnv) {
		t.Fatalf("logs = %s, want exactly one error naming %s", logs.String(), contentProviderProfilesEnv)
	}
	if strings.Contains(logs.String(), "canary-profile-value") {
		t.Fatal("the provider-profiles value reached the logs")
	}
	if got := contentGateGetenv(bootEnv(env))(contentProviderProfilesEnv); got != "" {
		t.Fatalf("mux getenv(%s) = %q, want it withheld", contentProviderProfilesEnv, got)
	}
}

// TestContentGateGetenvExposesOnlyTheEmbedder pins the env mirror: the
// mux reads ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER and nothing else.
func TestContentGateGetenvExposesOnlyTheEmbedder(t *testing.T) {
	t.Parallel()

	full := bootEnv(map[string]string{
		contentEmbedderEnv:                         "hash",
		contentProviderProfilesEnv:                 "[]",
		"ESHU_SEMANTIC_SEARCH_PROVIDER_PROFILE_ID": "p",
		"ESHU_CONTENT_SEARCH_BUDGET_MS":            "10",
		"ESHU_QUERY_PROFILE":                       "local_lightweight",
		"ESHU_API_KEY":                             "key",
	})
	gate := contentGateGetenv(full)
	if got := gate(contentEmbedderEnv); got != "hash" {
		t.Fatalf("gate(%s) = %q, want the mirrored value", contentEmbedderEnv, got)
	}
	for _, key := range []string{contentProviderProfilesEnv, "ESHU_SEMANTIC_SEARCH_PROVIDER_PROFILE_ID", "ESHU_CONTENT_SEARCH_BUDGET_MS", "ESHU_QUERY_PROFILE", "ESHU_API_KEY"} {
		if got := gate(key); got != "" {
			t.Errorf("gate(%s) = %q, want it withheld", key, got)
		}
	}
}

// TestBuildContentMuxEnforcesTheSharedKey pins the production builder:
// the mux it builds enforces the shared key (no credential answers
// 401) and admits the shared key on a content POST.
func TestBuildContentMuxEnforcesTheSharedKey(t *testing.T) {
	t.Parallel()

	mux, err := buildContentMux(bootEnv(nil), "key", statusFakePool(t, 2), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("buildContentMux: %v", err)
	}
	for name, tc := range map[string]struct {
		auth   string
		denied bool
	}{
		"no credential": {"", true},
		"wrong key":     {"Bearer nope", true},
		"shared key":    {"Bearer key", false},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v0/content/files/read", strings.NewReader(`{"repo_id":"r","relative_path":"a.go"}`))
		req.Header.Set("Content-Type", "application/json")
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if denied := rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden; denied != tc.denied {
			t.Fatalf("%s: status %d, want denied=%v", name, rec.Code, tc.denied)
		}
	}
}
