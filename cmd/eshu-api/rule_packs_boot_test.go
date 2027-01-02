// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
	localquery "github.com/eshu-hq/eshu-api/internal/query"
)

func TestRulePacksBootWirerMissingAndErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("missing API key returns unwired", func(t *testing.T) {
		h, missing, err := buildRulePacksHandler(waveLaneBootDeps{
			Getenv: func(string) string { return "" },
		}, localquery.NewCoreServeMux)
		if err != nil || h != nil || len(missing) == 0 {
			t.Fatalf("got (%v, %v, %v), want unwired missing enforcement", h, missing, err)
		}
	})

	t.Run("missing ESHU_API_READ_DSN returns unwired", func(t *testing.T) {
		h, missing, err := buildRulePacksHandler(waveLaneBootDeps{
			APIKey: "secret-key",
			Getenv: func(string) string { return "" },
		}, localquery.NewCoreServeMux)
		if err != nil || h != nil || len(missing) == 0 {
			t.Fatalf("got (%v, %v, %v), want unwired missing DSN", h, missing, err)
		}
	})

	t.Run("invalid query profile returns boot error", func(t *testing.T) {
		h, _, err := buildRulePacksHandler(waveLaneBootDeps{
			APIKey: "secret-key",
			Getenv: func(k string) string {
				switch k {
				case pgpools.ReadDSNEnv:
					return "postgres://u:p@localhost:5432/db"
				case contentQueryProfileEnv:
					return "local_lightweight"
				default:
					return ""
				}
			},
		}, localquery.NewCoreServeMux)
		if err == nil || h != nil {
			t.Fatalf("got (%v, %v), want invalid profile error", h, err)
		}
	})

	t.Run("nil boot reader returns missing", func(t *testing.T) {
		h, missing, err := wireRulePacksLane(waveLaneBootDeps{
			APIKey: "secret-key",
			Getenv: func(k string) string {
				if k == pgpools.ReadDSNEnv {
					return "postgres://u:p@localhost:5432/db"
				}
				return ""
			},
		})
		if err != nil || h != nil || len(missing) == 0 {
			t.Fatalf("got (%v, %v, %v), want missing pool", h, missing, err)
		}
	})

	t.Run("per-boot runtime builds one shared mux across all three lanes", func(t *testing.T) {
		b := &boot{}
		rt := evidenceRuntimeFor(waveLaneBootDeps{Boot: b})
		rt.built = true
		rt.reader = &evidenceReader{DB: &sql.DB{}}

		builds := 0
		rpRT := rulePacksMuxRuntimeFor(b)
		rpRT.newMux = func(deps localquery.CoreServeDeps) (http.Handler, error) {
			builds++
			if deps.DB == nil {
				return nil, errors.New("nil DB")
			}
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(r.URL.Path))
			}), nil
		}

		deps := waveLaneBootDeps{
			Boot:   b,
			APIKey: "secret-key",
			Getenv: func(k string) string {
				if k == pgpools.ReadDSNEnv {
					return "postgres://u:p@localhost:5432/db"
				}
				return ""
			},
		}
		h1, m1, err1 := wireRulePacksLane(deps)
		h2, m2, err2 := wireRulePacksLane(deps)
		if err1 != nil || err2 != nil || len(m1) > 0 || len(m2) > 0 || h1 == nil || h2 == nil {
			t.Fatalf("wireRulePacksLane failed: (%v,%v) (%v,%v)", m1, err1, m2, err2)
		}
		if builds != 1 {
			t.Fatalf("builds = %d, want 1 shared mux per boot", builds)
		}

		rec := httptest.NewRecorder()
		h1.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/rule-packs", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "/api/v0/rule-packs") {
			t.Fatalf("v1 rewrite failed: status=%d body=%q", rec.Code, rec.Body.String())
		}
	})

	t.Run("all three lanes registered in waveLaneWirers", func(t *testing.T) {
		for _, lane := range []api.WaveComputeLane{
			api.WaveLaneRulePacksList,
			api.WaveLaneRulePacksDetail,
			api.WaveLaneRulePacksDiff,
		} {
			if waveLaneWirers[lane] == nil {
				t.Errorf("waveLaneWirers[%s] is nil", lane)
			}
		}
	})
}
