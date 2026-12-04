// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Content query profile (epic eshu-hq/eshu-api#69 content section;
// census docs/decisions/content-census.md): the content mux answers as
// the production profile only. With a content flag on, an
// ESHU_QUERY_PROFILE in eshu-api's own environment that is neither
// blank nor production refuses the boot before the content pool opens;
// all flags off never read the variable.

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// TestApplyContentComputeQueryProfile pins the boot check under ON:
// blank (after trimming) and production proceed to the pool source
// and the mux builder; every other value refuses with the ruling's
// error before either is called. The refusal also comes before the
// missing-shared-key path, which would otherwise boot with a log line.
// The match is case-sensitive, as core's profile parser is.
func TestApplyContentComputeQueryProfile(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		value   string
		apiKey  string
		refused bool
	}{
		{"", "key", false},
		{" production ", "key", false},
		{"local_lightweight", "key", true},
		{"local_authoritative", "key", true},
		{"local_full_stack", "key", true},
		{"bogus", "key", true},
		{"Production", "key", true},
		{"local_authoritative", "", true},
	} {
		source := &countingContentSource{reader: &contentReader{DB: statusFakePool(t, 2)}}
		builder := &countingContentBuilder{}
		srv := api.NewServer("http://core.invalid", tc.apiKey)
		log, logged := jsonBootLog()
		env := contentBootEnv(map[string]string{contentQueryProfileEnv: tc.value})
		err := applyContentCompute(srv, bootEnv(env), tc.apiKey, source.source, builder.build, log)
		if !tc.refused {
			if err != nil {
				t.Fatalf("%q: err = %v, want the boot to proceed", tc.value, err)
			}
			if source.calls != 1 || builder.calls != 1 {
				t.Fatalf("%q: source %d, builder %d, want one each", tc.value, source.calls, builder.calls)
			}
			continue
		}
		want := `content compute: ESHU_QUERY_PROFILE="` + tc.value + `" in eshu-api's environment; the content lane answers as the production profile only (unset it or set production, and run core-api on production)`
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: err = %v, want the refusal %q", tc.value, err, want)
		}
		if source.calls != 0 || builder.calls != 0 {
			t.Fatalf("%q: source %d, builder %d, want the refusal before either", tc.value, source.calls, builder.calls)
		}
		if strings.Contains(logged.String(), "unconfigured") {
			t.Fatalf("%q: log %s, want the refusal without an unconfigured line", tc.value, logged.String())
		}
	}
}

// TestApplyContentComputeOffNeverReadsQueryProfile pins the dark
// default against the new check: with every flag off a non-production
// profile is no error, and the variable is never read.
func TestApplyContentComputeOffNeverReadsQueryProfile(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{contentQueryProfileEnv: "local_authoritative"}}
	source, builder := &countingContentSource{}, &countingContentBuilder{}
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyContentCompute(srv, env.get, "key", source.source, builder.build, nil); err != nil {
		t.Fatalf("OFF: err = %v, want no refusal", err)
	}
	if env.keys()[contentQueryProfileEnv] {
		t.Fatalf("OFF read %s; all flags off reads only the seven flags", contentQueryProfileEnv)
	}
	if source.calls != 0 || builder.calls != 0 {
		t.Fatalf("OFF: source %d, builder %d, want neither called", source.calls, builder.calls)
	}
}

// TestBuildContentMuxAnswersProductionProfile pins the profile on the
// wire: an enveloped content answer from the production builder
// carries truth.profile "production". The literal is deliberate; a
// change to the shared constant must fail here.
func TestBuildContentMuxAnswersProductionProfile(t *testing.T) {
	t.Parallel()

	mux, err := buildContentMux(bootEnv(map[string]string{contentQueryProfileEnv: "local_lightweight"}), "key", statusFakePool(t, 2), nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("buildContentMux: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/content/php-config/search", strings.NewReader(`{"directive":"memory_limit","limit":10}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", api.EnvelopeMIME)
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s, want 200", rec.Code, rec.Body.String())
	}
	var env struct {
		Truth *struct {
			Profile string `json:"profile"`
		} `json:"truth"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (body %s)", err, rec.Body.String())
	}
	if env.Truth == nil || env.Truth.Profile != "production" {
		t.Fatalf("body %s, want truth.profile \"production\"", rec.Body.String())
	}
}
