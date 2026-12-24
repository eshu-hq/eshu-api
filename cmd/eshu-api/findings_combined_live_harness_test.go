// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Dual-store harness for the findings lanes' combined live proofs
// (Test*CombinedLive, selected by the live-impact CI job, which runs a
// throwaway PostgreSQL and a throwaway Community Neo4j). One harness per
// proof: a scratch database bootstrapped by core at the pinned parent, a
// login role holding only findingsread.Grants (plus the schema probe
// rows every reader fixture grants), a raw test-only graph write driver
// for seeding, and a counting core origin. boot runs the real binary
// build (srv.build) with the chosen findings flags over the role's DSN
// and the real graph, so the findings reader probe, the shared graph
// source, the library mux, and the seam are all production code.
//
// The secrets/IAM posture-summary proof is the first caller; the IaC
// resources proof reuses it with its own seed and flag. The live envs
// themselves stay in each Test function (the lane census reads them
// there), so this file names neither.

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/statusread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// findingsCombinedLive is one combined proof's two stores and core.
type findingsCombinedLive struct {
	db       *retireLiveDB
	role     liveRole
	neoURI   string
	neoUser  string
	neoPass  string
	raw      neo4j.DriverWithContext
	ctx      context.Context
	coreURL  string
	coreHits *atomic.Int64
}

// newFindingsCombinedLive builds the harness over baseDSN (a superuser
// on a throwaway cluster) and neoURI.
func newFindingsCombinedLive(t *testing.T, baseDSN, neoURI string) *findingsCombinedLive {
	t.Helper()
	db := newRetireLiveDB(t, baseDSN)
	role := db.createLoginRole(t, "fc", slices.Concat(findingsread.Grants(), coreserve.AdminMutationSchemaProbeGrants()))
	user, pass := statusNeoCredentials()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	raw, err := neo4j.NewDriverWithContext(neoURI, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw graph driver: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.Background()) })
	core, hits := countingCore(t)
	return &findingsCombinedLive{
		db: db, role: role, neoURI: neoURI, neoUser: user, neoPass: pass,
		raw: raw, ctx: ctx, coreURL: core.URL, coreHits: hits,
	}
}

// seedGraph runs one test-only write statement on the graph and
// registers cleanup (a statement deleting what create made) with t.
func (h *findingsCombinedLive) seedGraph(t *testing.T, create, cleanup string, params map[string]any) {
	t.Helper()
	statusGraphExec(h.ctx, t, h.raw, create, params)
	t.Cleanup(func() { statusGraphExec(h.ctx, t, h.raw, cleanup, params) })
}

// env is the full boot environment: the findings role's DSN and real
// graph read set when configured, or empty when testing unconfigured
// fail-closed behavior.
func (h *findingsCombinedLive) env(configured bool) map[string]string {
	dsn := ""
	maxConns := ""
	if configured {
		dsn = h.db.roleDSN(h.role, "auto")
		maxConns = "4"
	}
	env := map[string]string{
		findingsread.DSNEnv:       dsn,
		findingsread.MaxConnsEnv:  maxConns,
		impactread.DSNEnv:         "",
		statusread.DSNEnv:         "",
		supplyread.DSNEnv:         "",
		"ESHU_API_AUTH_COMPUTE":   "",
		"ESHU_API_ADMIN_READ_DSN": "",
		"ESHU_API_AUTH_READ_DSN":  "",
		ackFlag:                   "",
		retireFlag:                "",
		scopedTokensFileEnv:       "",
	}
	if configured {
		for k, v := range statusGraphGates(h.neoURI, h.neoUser, h.neoPass) {
			env[k] = v
		}
	} else {
		env[graphread.EnvURI] = ""
	}
	return env
}

// boot builds the real binary against the counting core.
// Not parallel-safe: it sets the process environment through t.Setenv.
func (h *findingsCombinedLive) boot(t *testing.T, configured bool) (*boot, *bytes.Buffer) {
	t.Helper()
	return bootRetireLane(t, h.env(configured))
}

// get sends one shared-key GET through b's full handler.
func (h *findingsCombinedLive) get(b *boot, target string) *httptest.ResponseRecorder {
	return h.getAccept(b, target, "")
}

// getAccept is get with an Accept header ("" sends none).
func (h *findingsCombinedLive) getAccept(b *boot, target, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("Authorization", "Bearer key")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	b.handler.ServeHTTP(rec, req)
	return rec
}
