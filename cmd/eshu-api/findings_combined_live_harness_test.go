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

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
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

// env is the full boot environment: the six findings flags as given,
// the role's DSN, the real graph's read set, and every sibling lane
// that could otherwise open a pool or ask the graph cleared.
func (h *findingsCombinedLive) env(flags api.FindingsFlags) map[string]string {
	on := func(b bool) string {
		if b {
			return "true"
		}
		return ""
	}
	maxConns := ""
	if flags.IaCDead {
		maxConns = "4"
	}
	env := map[string]string{
		api.DocumentationComputeEnvVar:   on(flags.Documentation),
		api.SecretsIAMComputeEnvVar:      on(flags.SecretsIAM),
		api.IaCComputeEnvVar:             on(flags.IaC),
		api.IaCDeadComputeEnvVar:         on(flags.IaCDead),
		api.TerraformDriftComputeEnvVar:  on(flags.TerraformDrift),
		api.AWSRuntimeDriftComputeEnvVar: on(flags.AWSRuntimeDrift),
		findingsread.DSNEnv:              h.db.roleDSN(h.role, "auto"),
		findingsread.MaxConnsEnv:         maxConns,
		api.ImpactComputeEnvVar:          "",
		impactread.DSNEnv:                "",
		api.StatusComputeEnvVar:          "",
		statusread.DSNEnv:                "",
		api.SupplyChainComputeEnvVar:     "",
		supplyread.DSNEnv:                "",
		api.DeltaUnionComputeEnvVar:      "",
		"ESHU_API_AUTH_COMPUTE":          "",
		"ESHU_LOCAL_AUTH":                "",
		"ESHU_API_ADMIN_READ_DSN":        "",
		"ESHU_API_AUTH_READ_DSN":         "",
		ackFlag:                          "",
		retireFlag:                       "",
		scopedTokensFileEnv:              "",
	}
	for k, v := range statusGraphGates(h.neoURI, h.neoUser, h.neoPass) {
		env[k] = v
	}
	return env
}

// boot builds the real binary with flags against the counting core.
// Not parallel-safe: it sets the process environment through t.Setenv.
func (h *findingsCombinedLive) boot(t *testing.T, flags api.FindingsFlags) (*boot, *bytes.Buffer) {
	t.Helper()
	return bootRetireLane(t, h.coreURL, h.env(flags))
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
