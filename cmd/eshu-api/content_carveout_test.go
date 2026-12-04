// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Content auth carve-out and env-mirroring amendment (ruling amendment
// on eshu-hq/eshu-api#69, comment 7397641178): the content mux carries
// no scoped-token or browser-session resolver and no audit appender, so
// a shared-key request performs no identity lookup; the provider
// registry refuses files and entities search only while the embedder
// is unset or blank.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// countingScopedResolver counts lookups and answers err (or "not a
// scoped token" when err is nil).
type countingScopedResolver struct {
	calls atomic.Int32
	err   error
}

func (c *countingScopedResolver) ResolveScopedToken(context.Context, string) (coreserve.AuthContext, bool, error) {
	c.calls.Add(1)
	return coreserve.AuthContext{}, false, c.err
}

// contentSharedKeyRead serves one shared-key files/read POST.
func contentSharedKeyRead(t *testing.T, mux http.Handler) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v0/content/files/read", strings.NewReader(`{"repo_id":"r","relative_path":"a.go"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec.Code
}

// TestContentMuxDepsCarryNoResolverOrAudit pins the carve-out wiring:
// no scoped-token resolver, no browser-session resolver, no audit
// appender, no graph; the shared key is the only enforcement source.
func TestContentMuxDepsCarryNoResolverOrAudit(t *testing.T) {
	t.Parallel()

	deps := contentMuxDeps(bootEnv(nil), "key", statusFakePool(t, 2), nil, slog.New(slog.DiscardHandler))
	if deps.ScopedTokenResolver != nil || deps.BrowserSessionResolver != nil || deps.GovernanceAudit != nil || deps.Graph != nil {
		t.Fatalf("deps = %+v, want nil scoped resolver, session resolver, audit, and graph", deps)
	}
	if deps.APIKey != "key" || !deps.AuthEnforcementConfigured || deps.Profile != contentQueryProfile {
		t.Fatalf("deps = %+v, want the shared key enforced on the production profile", deps)
	}
}

// TestContentMuxSharedKeyCallsNoResolver is the characterisation the
// carve-out rests on: at the pin, a mux built with a scoped-token
// resolver looks the shared key up before comparing it (core-api's
// behavior), and the content deps carry none, so the local lane does no
// lookup and still serves the shared key.
func TestContentMuxSharedKeyCallsNoResolver(t *testing.T) {
	t.Parallel()

	withResolver := contentMuxDeps(bootEnv(nil), "key", statusFakePool(t, 2), nil, slog.New(slog.DiscardHandler))
	resolver := &countingScopedResolver{}
	withResolver.ScopedTokenResolver = resolver
	coreLike, err := coreserve.NewCoreServeMux(withResolver)
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	if status := contentSharedKeyRead(t, coreLike); status == http.StatusUnauthorized || resolver.calls.Load() == 0 {
		t.Fatalf("core-like mux: status %d after %d lookups, want the shared key looked up and admitted", status, resolver.calls.Load())
	}

	local, err := buildContentMux(bootEnv(nil), "key", statusFakePool(t, 2), nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("buildContentMux: %v", err)
	}
	if status := contentSharedKeyRead(t, local); status == http.StatusUnauthorized || status == http.StatusForbidden {
		t.Fatalf("content mux: shared key = %d, want admitted with no resolver", status)
	}
}

// TestContentMuxErroringResolverRejectsSharedKey characterises the
// pinned chain: a resolver error rejects even the shared key with 401,
// because the scoped chain runs before the shared-key compare. The
// identity-store-unavailable 503 branch needs
// querycontract.ErrIdentityStoreUnavailable, which v0.8.0 does not
// export through coreserve (core internal/query/auth.go at
// ee2db95fe2ec, the errors.Is branch after ResolveScopedToken), so
// that half is cited, not exercised.
func TestContentMuxErroringResolverRejectsSharedKey(t *testing.T) {
	t.Parallel()

	deps := contentMuxDeps(bootEnv(nil), "key", statusFakePool(t, 2), nil, slog.New(slog.DiscardHandler))
	resolver := &countingScopedResolver{err: errors.New("identity lookup failed")}
	deps.ScopedTokenResolver = resolver
	mux, err := coreserve.NewCoreServeMux(deps)
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	if status := contentSharedKeyRead(t, mux); status != http.StatusUnauthorized || resolver.calls.Load() != 1 {
		t.Fatalf("status %d after %d lookups, want 401 after one lookup", status, resolver.calls.Load())
	}
}

// TestContentSemanticSearchRefusalTable pins the amended rule over
// embedder value by registry presence: only a non-empty registry with
// an unset or blank embedder refuses files and entities search (one
// error log, the refusal recorded); every enabled embedder serves both
// whatever the registry holds. The per-route effect of the recorded
// refusal (503 on flipped ON files and entities search only, the other
// five served) is TestContentLocalProviderProfilesRefuseSemanticSearch.
func TestContentSemanticSearchRefusalTable(t *testing.T) {
	t.Parallel()

	for _, embedder := range []string{"", "  ", "hash", "local_hash", " auto_hash "} {
		for _, registry := range []string{"", " ", `[{"profile_id":"canary-profile-value"}]`} {
			refused := strings.TrimSpace(registry) != "" && strings.TrimSpace(embedder) == ""
			if got := contentSemanticSearchRefused(bootEnv(map[string]string{contentEmbedderEnv: embedder, contentProviderProfilesEnv: registry})); got != refused {
				t.Fatalf("embedder %q registry %q: refused = %v, want %v", embedder, registry, got, refused)
			}
			source := &countingContentSource{reader: &contentReader{DB: statusFakePool(t, 2)}}
			builder := &countingContentBuilder{}
			log, logs := jsonBootLog()
			srv := api.NewServer("http://core.invalid", "key")
			env := contentBootEnv(map[string]string{contentEmbedderEnv: embedder, contentProviderProfilesEnv: registry})
			if err := applyContentCompute(srv, bootEnv(env), "key", source.source, builder.build, log); err != nil {
				t.Fatalf("embedder %q registry %q: err = %v", embedder, registry, err)
			}
			errorsLogged := strings.Count(logs.String(), `"level":"ERROR"`)
			wantErrors := 0
			if refused {
				wantErrors = 1
			}
			if builder.calls != 1 || errorsLogged != wantErrors || !strings.Contains(logs.String(), `"semantic_search_refused":`+boolText(refused)) {
				t.Fatalf("embedder %q registry %q: builder %d, errors %d, logs %s: want the mux built, %d error lines, semantic_search_refused=%v",
					embedder, registry, builder.calls, errorsLogged, logs.String(), wantErrors, refused)
			}
			if strings.Contains(logs.String(), "canary-profile-value") {
				t.Fatal("the provider-profiles value reached the logs")
			}
		}
	}
}

// boolText renders b the way slog's JSON handler does.
func boolText(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
