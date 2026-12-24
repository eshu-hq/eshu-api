// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Shared-key identity-lookup and zero-audit carve-out (#69, #313,
// #276): core-api builds its scoped-token chain over its PostgreSQL
// identity database, so its middleware performs an identity-token
// lookup before comparing the shared key. The #313 and #276 local
// compute lanes build their chain via supplyChainChain (DB: nil) and
// set GovernanceAudit: nil. When a core-like erroring
// ScopedTokenResolver rejects (or an identity DB fails with 401/503),
// the DB: nil local chain still serves shared-key requests locally on
// both routes.

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/servicecatalogread"
	"github.com/eshu-hq/eshu-api/internal/workitemread"
)

func TestW8bNarrowPGCarveout_DBNilChainServesLocally(t *testing.T) {
	t.Parallel()

	const key = "w8b-pg-carveout-shared-key"
	getenv := func(string) string { return "" }
	log := slog.New(slog.DiscardHandler)

	local, err := supplyChainChain(&supplyChainChainSource{}, getenv, key, log, "work-items-evidence")
	if err != nil || local == nil || !local.EnforcementConfigured {
		t.Fatalf("supplyChainChain = (%+v, %v), want enforced chain", local, err)
	}
	if local.Resolver != nil {
		t.Fatalf("DB: nil chain has Resolver %T, want nil when scoped tokens file is unset", local.Resolver)
	}

	data := sql.OpenDB(&emptyRowsDB{})
	t.Cleanup(func() { _ = data.Close() })

	routes := []struct {
		name   string
		target string
		build  func(*coreserve.ScopedTokenAuth) (http.Handler, error)
	}{
		{
			name:   "#313 work-items/evidence",
			target: "/api/v0/work-items/evidence?scope_id=s1&limit=10",
			build: func(chain *coreserve.ScopedTokenAuth) (http.Handler, error) {
				return buildWorkItemMuxForFlag(chain, getenv, key, data, nil, log, "work-items-evidence")
			},
		},
		{
			name:   "#276 service-catalog/correlations",
			target: "/api/v0/service-catalog/correlations?repository_id=repo-1&limit=10",
			build: func(chain *coreserve.ScopedTokenAuth) (http.Handler, error) {
				return buildServiceCatalogMuxForFlag(chain, getenv, key, data, nil, log, "service-catalog")
			},
		},
	}

	serveSharedKey := func(t *testing.T, h http.Handler, target string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	t.Run("erroring ScopedTokenResolver rejects shared key with 401 while DB nil chain serves 200", func(t *testing.T) {
		t.Parallel()
		for _, rt := range routes {
			resolver := &countingScopedResolver{err: errors.New("identity lookup failed")}
			coreLike := &coreserve.ScopedTokenAuth{EnforcementConfigured: true, Resolver: resolver}
			coreMux, err := rt.build(coreLike)
			if err != nil {
				t.Fatalf("%s coreLike build: %v", rt.name, err)
			}
			coreRec := serveSharedKey(t, coreMux, rt.target)
			if coreRec.Code != http.StatusUnauthorized || resolver.calls.Load() != 1 {
				t.Fatalf("%s coreLike = %d after %d resolver calls, want 401 after 1 call",
					rt.name, coreRec.Code, resolver.calls.Load())
			}

			localMux, err := rt.build(local)
			if err != nil {
				t.Fatalf("%s local build: %v", rt.name, err)
			}
			localRec := serveSharedKey(t, localMux, rt.target)
			if localRec.Code != http.StatusOK {
				t.Fatalf("%s DB: nil local chain = %d (%s), want 200",
					rt.name, localRec.Code, localRec.Body.String())
			}
		}
	})

	t.Run("failing identity DB chain diverges from DB nil chain", func(t *testing.T) {
		t.Parallel()
		refused, err := sql.Open("pgx", "postgres://nobody@127.0.0.1:1/none?sslmode=disable")
		if err != nil {
			t.Fatalf("sql.Open: %v", err)
		}
		tooMany := sql.OpenDB(failingIdentityDB{err: &pgconn.PgError{Code: "53300", Message: "too many connections"}})
		badConn := sql.OpenDB(failingIdentityDB{err: driver.ErrBadConn})
		t.Cleanup(func() {
			_ = refused.Close()
			_ = tooMany.Close()
			_ = badConn.Close()
		})

		const outage = "identity store temporarily unavailable"
		for name, tc := range map[string]struct {
			identity   *sql.DB
			coreStatus int
			coreOutage bool
		}{
			"refused connection": {refused, http.StatusServiceUnavailable, true},
			"SQLSTATE class 53":  {tooMany, http.StatusServiceUnavailable, true},
			"bad connection":     {badConn, http.StatusServiceUnavailable, true},
		} {
			coreChain, err := coreserve.BuildScopedTokenAuth(t.Context(), coreserve.ScopedTokenDeps{
				Getenv: getenv, DB: tc.identity, Logger: log, APIKey: key,
			})
			if err != nil || coreChain.Resolver == nil {
				t.Fatalf("%s: coreChain = (%v, %v), want non-nil resolver", name, coreChain.Resolver, err)
			}
			for _, rt := range routes {
				coreMux, err := rt.build(&coreChain)
				if err != nil {
					t.Fatalf("%s %s core build: %v", name, rt.name, err)
				}
				coreRec := serveSharedKey(t, coreMux, rt.target)
				if coreRec.Code != tc.coreStatus || strings.Contains(coreRec.Body.String(), outage) != tc.coreOutage {
					t.Errorf("%s %s: core-shaped chain = %d %q, want %d (outage=%v)",
						name, rt.name, coreRec.Code, coreRec.Body.String(), tc.coreStatus, tc.coreOutage)
				}
				if tc.coreOutage && coreRec.Header().Get("Retry-After") == "" {
					t.Errorf("%s %s: core-shaped chain 503 missing Retry-After header", name, rt.name)
				}

				localMux, err := rt.build(local)
				if err != nil {
					t.Fatalf("%s %s local build: %v", name, rt.name, err)
				}
				localRec := serveSharedKey(t, localMux, rt.target)
				if localRec.Code != http.StatusOK {
					t.Errorf("%s %s: DB: nil local chain = %d %q, want 200",
						name, rt.name, localRec.Code, localRec.Body.String())
				}
			}
		}
	})

	t.Run("boot apply functions wire DB nil chain end-to-end with zero core hits", func(t *testing.T) {
		t.Parallel()
		var coreHits atomic.Int32
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer core.Close()

		srv := api.NewServer(key)
		chains := &supplyChainChainSource{}
		bootEnv := envMap(map[string]string{
			workitemread.DSNEnv:       "postgres://work_items_read:pw@127.0.0.1:1/eshu?sslmode=disable",
			servicecatalogread.DSNEnv: "postgres://service_catalog_read:pw@127.0.0.1:1/eshu?sslmode=disable",
		})
		if err := applyWorkItemEvidenceCompute(
			srv,
			bootEnv,
			key,
			func() (*workItemReader, []string, error) { return &workItemReader{DB: data}, nil, nil },
			chains,
			buildWorkItemMuxForFlag,
			log,
		); err != nil {
			t.Fatalf("applyWorkItemEvidenceCompute: %v", err)
		}
		if err := applyServiceCatalogCompute(
			srv,
			bootEnv,
			key,
			func() (*serviceCatalogReader, []string, error) {
				return &serviceCatalogReader{DB: data}, nil, nil
			},
			chains,
			buildServiceCatalogMuxForFlag,
			log,
		); err != nil {
			t.Fatalf("applyServiceCatalogCompute: %v", err)
		}
		if chains.scoped == nil || chains.scoped.Resolver != nil {
			t.Fatalf("boot chains.scoped = %+v, want nil Resolver (DB: nil)", chains.scoped)
		}

		handler := srv.Handler("")
		for _, rt := range routes {
			rec := serveSharedKey(t, handler, rt.target)
			if rec.Code != http.StatusOK || coreHits.Load() != 0 {
				t.Fatalf("%s srv.Handler = %d (%s) coreHits=%d, want 200/0",
					rt.name, rec.Code, rec.Body.String(), coreHits.Load())
			}
		}
	})
}
