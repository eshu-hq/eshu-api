// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/packageregistryread"
)

// TestPackageRegistryCombinedLive is the dual-store live proof for all
// seven package-registry routes (#248-#254): real booted eshu-api with
// ESHU_API_PACKAGE_REGISTRY_COMPUTE on over a least-privilege role built
// from packageregistryread.Grants on PostgreSQL 18 plus real Community
// Neo4j, compared byte-for-byte against a direct coreserve.NewCoreServeMux
// over the same live stores, with zero core-origin HTTP calls and a
// flag-OFF forward rollback leg. Selected automatically by the live-impact
// CI lane (^Test.*CombinedLive$) and excluded by live-postgres.
func TestPackageRegistryCombinedLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the combined package-registry proof needs a live database")
	}
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: the combined package-registry proof needs a live graph")
	}
	neoUser, neoPass := statusNeoCredentials()
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestPackageRegistryCombinedLive wall: %s", time.Since(start).Round(time.Millisecond))
	})

	// One migrated scratch database shared across all subtests.
	db := newRetireLiveDB(t, base)
	grants := slices.Concat(packageregistryread.Grants(), coreserve.AdminMutationSchemaProbeGrants())
	role := db.createLoginRole(t, "pr", grants)
	seed := newPackageRegistryLiveSeed(t)
	seedPackageRegistryPGLive(t, db, seed)
	seedPackageRegistryGraphLive(t, neoURI, neoUser, neoPass, seed)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })

	reference := packageRegistryReferenceMux(t, ownerDB, neoURI, neoUser, neoPass)
	coreSrv, coreHits := countingCore(t)

	booted, logs := bootRetireLane(t, coreSrv.URL, packageRegistryLiveEnv(db.roleDSN(role, "auto"), neoURI, neoUser, neoPass, true))
	for _, want := range []string{
		"package registry schema probe passed",
		`"graph_ready":true`,
		`"db_ready":true`,
		`"library":true`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("package-registry boot (sfx=%s) lacks %s; logs:\n%s", seed.sfx, want, logs.String())
		}
	}

	t.Run("all 7 routes differential parity and zero core hits", func(t *testing.T) {
		cases := []struct {
			name     string
			target   string
			accept   string
			wantCode int
			contains []string
			excludes []string
		}{
			{
				name:     "#252 packages/count filtered by unique registry",
				target:   "/api/v0/package-registry/packages/count?registry=" + url.QueryEscape(seed.regPub),
				wantCode: http.StatusOK,
				contains: []string{`"total_packages":1`, `"npm":1`},
			},
			{
				name:     "#252 packages/count unfiltered envelope",
				target:   "/api/v0/package-registry/packages/count",
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusOK,
				contains: []string{`"total_packages":`, `"npm":`, `"pypi":`, `"gomod":`},
			},
			{
				name:     "#253 packages/inventory by ecosystem filtered by unique registry",
				target:   "/api/v0/package-registry/packages/inventory?group_by=ecosystem&registry=" + url.QueryEscape(seed.regPriv) + "&limit=10",
				wantCode: http.StatusOK,
				contains: []string{`"value":"npm"`, `"count":1`},
			},
			{
				name:     "#253 packages/inventory pagination envelope",
				target:   "/api/v0/package-registry/packages/inventory?group_by=visibility&limit=1&offset=0",
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusOK,
				contains: []string{`"dimension":"visibility"`, `"truncated":true`, `"next_offset":1`},
			},
			{
				name:     "#251 packages by package_id with live version_count",
				target:   "/api/v0/package-registry/packages?package_id=" + url.QueryEscape(seed.pkgAlpha) + "&limit=10",
				wantCode: http.StatusOK,
				contains: []string{seed.pkgAlpha, seed.nameAlpha, `"version_count":2`, `"ready_with_results"`},
			},
			{
				name:     "#251 packages by ecosystem and name",
				target:   "/api/v0/package-registry/packages?ecosystem=npm&name=" + url.QueryEscape(seed.nameBeta) + "&limit=10",
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusOK,
				contains: []string{seed.pkgBeta, `"version_count":1`},
			},
			{
				name:     "#254 versions for seeded package",
				target:   "/api/v0/package-registry/versions?package_id=" + url.QueryEscape(seed.pkgAlpha) + "&limit=10",
				wantCode: http.StatusOK,
				contains: []string{seed.verAlpha1, seed.verAlpha2, `"is_deprecated":true`, `"ready_with_results"`},
			},
			{
				name:     "#249 dependencies by package_id keyset page 1",
				target:   "/api/v0/package-registry/dependencies?package_id=" + url.QueryEscape(seed.pkgAlpha) + "&limit=1",
				wantCode: http.StatusOK,
				contains: []string{seed.dep1, seed.pkgBeta, `"truncated":true`, seed.verAlpha1},
				excludes: []string{seed.dep2},
			},
			{
				name:     "#249 dependencies keyset page 2 via after_version_id and after_dependency_id",
				target:   fmt.Sprintf("/api/v0/package-registry/dependencies?package_id=%s&after_version_id=%s&after_dependency_id=%s&limit=10", url.QueryEscape(seed.pkgAlpha), url.QueryEscape(seed.verAlpha1), url.QueryEscape(seed.dep1)),
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusOK,
				contains: []string{seed.dep2, seed.pkgGamma, `"optional":true`, `"truncated":false`},
				excludes: []string{seed.dep1},
			},
			{
				name:     "#249 dependencies by version_id",
				target:   "/api/v0/package-registry/dependencies?version_id=" + url.QueryEscape(seed.verAlpha2) + "&limit=10",
				wantCode: http.StatusOK,
				contains: []string{seed.dep2, seed.pkgGamma},
				excludes: []string{seed.dep1},
			},
			{
				name:     "#248 correlations by package_id excludes stale, tombstone, pending, other kind",
				target:   "/api/v0/package-registry/correlations?package_id=" + url.QueryEscape(seed.pkgAlpha) + "&limit=10",
				wantCode: http.StatusOK,
				contains: []string{seed.factOwn, seed.factPub, seed.factConsBill, seed.factConsGraph, `"ready_with_results"`},
				excludes: []string{seed.factStale, seed.factTomb, seed.factPending, seed.factOtherKind, seed.factConsBeta},
			},
			{
				name:     "#248 correlations JSONB relationship_kind filter",
				target:   "/api/v0/package-registry/correlations?package_id=" + url.QueryEscape(seed.pkgAlpha) + "&relationship_kind=consumption&limit=10",
				wantCode: http.StatusOK,
				contains: []string{seed.factConsBill, seed.factConsGraph},
				excludes: []string{seed.factOwn, seed.factPub, seed.factStale, seed.factTomb},
			},
			{
				name:     "#248 correlations keyset cursor page 1",
				target:   "/api/v0/package-registry/correlations?package_id=" + url.QueryEscape(seed.pkgAlpha) + "&limit=1",
				wantCode: http.StatusOK,
				contains: []string{seed.factOwn, `"truncated":true`, `"after_correlation_id":"` + seed.factOwn + `"`},
				excludes: []string{seed.factPub},
			},
			{
				name:     "#248 correlations keyset cursor page 2",
				target:   "/api/v0/package-registry/correlations?package_id=" + url.QueryEscape(seed.pkgAlpha) + "&after_correlation_id=" + url.QueryEscape(seed.factOwn) + "&limit=2",
				wantCode: http.StatusOK,
				contains: []string{seed.factPub, seed.factConsBill, `"truncated":true`},
				excludes: []string{seed.factOwn, seed.factConsGraph},
			},
			{
				name:     "#248 correlations Content catalog repository selector (ingestion_scopes.scope_kind + payload)",
				target:   "/api/v0/package-registry/correlations?repository_id=" + url.QueryEscape(seed.repoPaymentsName) + "&limit=10",
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusOK,
				contains: []string{seed.factOwn, seed.factPub, seed.repoPaymentsID},
				excludes: []string{seed.factConsBill, seed.factConsGraph},
			},
			{
				name:     "#248 correlations Neo4j graph fallback repository selector",
				target:   "/api/v0/package-registry/correlations?repository_id=" + url.QueryEscape(seed.repoGraphOnlyName) + "&limit=10",
				wantCode: http.StatusOK,
				contains: []string{seed.factConsGraph, seed.repoGraphOnlyID},
				excludes: []string{seed.factOwn, seed.factConsBill},
			},
			{
				name:     "#250 dependency-chains via Content catalog selector resolves publishers",
				target:   "/api/v0/package-registry/dependency-chains?repository_id=" + url.QueryEscape(seed.repoBillingName) + "&limit=10",
				wantCode: http.StatusOK,
				contains: []string{seed.factConsBill, seed.factConsBeta, seed.pkgAlpha, seed.pkgBeta, seed.repoPaymentsID, seed.factPub},
				excludes: []string{seed.factStale, seed.factTomb, seed.factPending, `"collector_readiness"`},
			},
			{
				name:     "#250 dependency-chains keyset page 1 and envelope",
				target:   "/api/v0/package-registry/dependency-chains?repository_id=" + url.QueryEscape(seed.repoBillingName) + "&limit=1",
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusOK,
				contains: []string{seed.factConsBill, seed.repoPaymentsID, `"truncated":true`, `"after_correlation_id":"` + seed.factConsBill + `"`},
				excludes: []string{seed.factConsBeta},
			},
			{
				name:     "#250 dependency-chains via Neo4j graph fallback selector",
				target:   "/api/v0/package-registry/dependency-chains?repository_id=" + url.QueryEscape(seed.repoGraphOnlyName) + "&limit=10",
				wantCode: http.StatusOK,
				contains: []string{seed.factConsGraph, seed.repoPaymentsID},
				excludes: []string{seed.factConsBill},
			},
		}

		for _, tc := range cases {
			want := packageRegistryLiveGet(reference, tc.target, tc.accept)
			got := packageRegistryLiveGet(booted.handler, tc.target, tc.accept)
			if got.Code != tc.wantCode {
				t.Errorf("%s: status = %d, want %d: %.400s", tc.name, got.Code, tc.wantCode, got.Body.String())
			}
			assertPackageRegistryLiveParity(t, tc.name, got, want)
			body := got.Body.String()
			for _, w := range tc.contains {
				if !strings.Contains(body, w) {
					t.Errorf("%s: body lacks %q: %.600s", tc.name, w, body)
				}
			}
			for _, ex := range tc.excludes {
				if strings.Contains(body, ex) {
					t.Errorf("%s: body must not contain %q: %.600s", tc.name, ex, body)
				}
			}
		}

		if hits := coreHits.Load(); hits != 0 {
			t.Errorf("core hits = %d after flag-ON parity suite, want 0", hits)
		}
	})

	t.Run("collector readiness SQL transitions from not_configured to ready_zero_results", func(t *testing.T) {
		emptyReadinessTargets := []struct {
			name   string
			target string
		}{
			{"packages empty", "/api/v0/package-registry/packages?package_id=pkg:npm/does-not-exist-" + seed.sfx + "&limit=10"},
			{"versions empty", "/api/v0/package-registry/versions?package_id=" + url.QueryEscape(seed.pkgEmpty) + "&limit=10"},
			{"dependencies empty", "/api/v0/package-registry/dependencies?package_id=" + url.QueryEscape(seed.pkgEmpty) + "&limit=10"},
			{"correlations empty", "/api/v0/package-registry/correlations?repository_id=" + url.QueryEscape(seed.repoQuietName) + "&limit=10"},
		}
		chainsEmpty := "/api/v0/package-registry/dependency-chains?repository_id=" + url.QueryEscape(seed.repoQuietName) + "&limit=10"

		for _, tc := range emptyReadinessTargets {
			want := packageRegistryLiveGet(reference, tc.target, "")
			got := packageRegistryLiveGet(booted.handler, tc.target, "")
			assertPackageRegistryLiveParity(t, "before/"+tc.name, got, want)
			if !strings.Contains(got.Body.String(), `"not_configured"`) {
				t.Errorf("before/%s = %.400s, want not_configured", tc.name, got.Body.String())
			}
		}

		now := time.Now().UTC()
		db.exec(t, `INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, last_observed_at, deactivated_at, created_at, updated_at)
			VALUES ('pr-active', 'package_registry', 'poll', TRUE, $1, NULL, $1, $1)`, now)

		for _, tc := range emptyReadinessTargets {
			want := packageRegistryLiveGet(reference, tc.target, "")
			got := packageRegistryLiveGet(booted.handler, tc.target, "")
			assertPackageRegistryLiveParity(t, "after/"+tc.name, got, want)
			if !strings.Contains(got.Body.String(), `"ready_zero_results"`) {
				t.Errorf("after/%s = %.400s, want ready_zero_results", tc.name, got.Body.String())
			}
		}

		// dependency-chains has no collector readiness probe even when empty.
		wantChains := packageRegistryLiveGet(reference, chainsEmpty, "")
		gotChains := packageRegistryLiveGet(booted.handler, chainsEmpty, "")
		if gotChains.Code != http.StatusOK {
			t.Errorf("chains empty status = %d, want 200: %s", gotChains.Code, gotChains.Body.String())
		}
		assertPackageRegistryLiveParity(t, "chains empty", gotChains, wantChains)
		if strings.Contains(gotChains.Body.String(), `"collector_readiness"`) {
			t.Errorf("chains empty must omit collector_readiness: %s", gotChains.Body.String())
		}

		if hits := coreHits.Load(); hits != 0 {
			t.Errorf("core hits = %d after readiness legs, want 0", hits)
		}
	})

	t.Run("flag off forwards to core rollback", func(t *testing.T) {
		before := coreHits.Load()
		offBoot, _ := bootRetireLane(t, coreSrv.URL, packageRegistryLiveEnv(db.roleDSN(role, "auto"), neoURI, neoUser, neoPass, false))
		rollbackTargets := []string{
			"/api/v0/package-registry/packages/count",
			"/api/v0/package-registry/packages/inventory?group_by=ecosystem&limit=10",
			"/api/v0/package-registry/packages?package_id=" + url.QueryEscape(seed.pkgAlpha) + "&limit=10",
			"/api/v0/package-registry/versions?package_id=" + url.QueryEscape(seed.pkgAlpha) + "&limit=10",
			"/api/v0/package-registry/dependencies?package_id=" + url.QueryEscape(seed.pkgAlpha) + "&limit=10",
			"/api/v0/package-registry/correlations?package_id=" + url.QueryEscape(seed.pkgAlpha) + "&limit=10",
			"/api/v0/package-registry/dependency-chains?repository_id=" + url.QueryEscape(seed.repoBillingName) + "&limit=10",
		}
		for _, target := range rollbackTargets {
			rec := packageRegistryLiveGet(offBoot.handler, target, "")
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("flag OFF %s = %d %.300s, want core stub relayed 200", target, rec.Code, rec.Body.String())
			}
		}
		wantHits := before + int64(len(rollbackTargets))
		if got := coreHits.Load(); got != wantHits {
			t.Errorf("core hits = %d after flag-OFF rollback (was %d), want %d", got, before, wantHits)
		}
	})
}

func packageRegistryLiveGet(h http.Handler, target, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("Authorization", "Bearer key")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var packageRegistryLiveSkipHeaders = map[string]bool{
	"Deprecation":      true,
	"Sunset":           true,
	"X-Correlation-Id": true,
}

func assertPackageRegistryLiveParity(t *testing.T, name string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d\ngot  %s\nwant %s", name, got.Code, want.Code, got.Body.String(), want.Body.String())
	}
	if got.Body.String() != want.Body.String() {
		t.Errorf("%s: body differs\ngot  %q\nwant %q", name, got.Body.String(), want.Body.String())
	}
	seen := map[string]bool{}
	for _, hdr := range []http.Header{got.Header(), want.Header()} {
		for k := range hdr {
			if seen[k] || packageRegistryLiveSkipHeaders[k] {
				continue
			}
			seen[k] = true
			if gv, wv := got.Header().Values(k), want.Header().Values(k); !slices.Equal(gv, wv) {
				t.Errorf("%s: header %s = %q, want %q", name, k, gv, wv)
			}
		}
	}
}
