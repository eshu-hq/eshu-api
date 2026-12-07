// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Scaled local-vs-relay measurement legs for the PR5 dual-store
// leaves (#287 hosted-readiness, #288 index): a fleet-shaped graph
// seed (Repository volume with a by-state spread, name-only
// Workload candidates with scoped twins and instance edges so
// Detect pages past a full 500-page) on top of the leaf's PG seed,
// timed flag-ON local lane through the real boot against the
// flag-OFF forward to a core serving the owner-backed graph
// reference mux. The median ratio must stay inside the D6 1.50
// stop threshold via statusScaledFinish. Each leg runs last in its
// proof: the fleet seed must not disturb the earlier matrix legs.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/api"
)

// Scaled-measurement graph cardinality: Repository volume with an
// even canonical/stub split, one name-only Workload candidate per
// repository row, a generation-stamped scoped twin per candidate
// (Detect's twin read fires on every page), and an instance edge
// plus workload_id property on every even candidate (both
// instance reads hit on every page). 1200 candidates page as
// 500+500+200 under the 500 PageSize, so Detect runs past two
// full 500-pages plus the probe row.
const (
	statusGraphScaledRepos      = 2000
	statusGraphScaledCandidates = 1200
)

// seedStatusGraphScaled plants the fleet-shaped graph seed and
// returns its log-line seed description. Repository ids carry a
// unique run suffix so the cleanup deletes exactly this seed.
func seedStatusGraphScaled(t *testing.T, ctx context.Context, raw neo4j.DriverWithContext) string {
	t.Helper()
	sfx := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UTC().UnixNano())
	params := map[string]any{"sfx": sfx}
	statusGraphExec(ctx, t, raw, `UNWIND range(1, 2000) AS g CREATE (:Repository {id: 'stscale-repo-' + $sfx + '-' + toString(g), evidence_source: CASE WHEN g % 2 = 0 THEN 'projector/canonical' ELSE 'stub' END})`, params)
	statusGraphExec(ctx, t, raw, `UNWIND range(1, 1200) AS g MATCH (r:Repository {id: 'stscale-repo-' + $sfx + '-' + toString(g)})
CREATE (w:Workload {id: 'workload:stscale-wl-' + $sfx + '-' + toString(g), name: 'stscale-wl-' + $sfx + '-' + toString(g), repo_id: 'stscale-repo-' + $sfx + '-' + toString(g)})
CREATE (tw:Workload {id: 'workload:stscale-repo-' + $sfx + '-' + toString(g) + ':stscale-wl-' + $sfx + '-' + toString(g), name: 'stscale-wl-' + $sfx + '-' + toString(g), repo_id: 'stscale-repo-' + $sfx + '-' + toString(g), generation_id: 'gen-1'})
CREATE (r)-[:DEFINES]->(tw)
CREATE (r)-[:DEFINES]->(w)`, params)
	statusGraphExec(ctx, t, raw, `UNWIND range(1, 600) AS k WITH 2*k AS g MATCH (w:Workload {id: 'workload:stscale-wl-' + $sfx + '-' + toString(g)})
CREATE (i:WorkloadInstance {id: 'stscale-inst-' + $sfx + '-' + toString(g), workload_id: w.id})-[:INSTANCE_OF]->(w)`, params)
	t.Cleanup(func() {
		statusGraphExec(ctx, t, raw, `MATCH (n) WHERE n.id CONTAINS $sfx DETACH DELETE n`, params)
	})
	return fmt.Sprintf("repos=%d candidates=%d twins=%d instances=%d", statusGraphScaledRepos, statusGraphScaledCandidates, statusGraphScaledCandidates, statusGraphScaledCandidates/2)
}

// measureStatusGraphScaled times one dual-store leaf's target over
// its scaled seed: the flag-ON local lane (real boot over the
// statusread pool and the probed graph adapter, zero core contact)
// against the flag-OFF forward to a core serving the owner-backed
// graph reference mux. Both arms run the identical read over the
// same stores; alternating A/B rounds keep host drift shared. It
// runs last in its proof: the fleet seed must not disturb the
// earlier matrix legs.
func measureStatusGraphScaled(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler, gates map[string]string, leg statusScaledLeg) {
	t.Helper()

	local, logs := bootRetireLane(t, statusLiveEnv(db.roleDSN(reader, "auto"), gates))
	if !strings.Contains(logs.String(), `"graph_ready":true`) {
		t.Fatalf("scaled local lane is not graph-ready; logs:\n%s", logs.String())
	}

	relayCore := httptest.NewServer(reference)
	defer relayCore.Close()
	offEnv := statusLiveEnv(db.roleDSN(reader, "auto"), gates)
	offEnv[api.StatusComputeEnvVar] = ""
	relay, _ := bootRetireLane(t, offEnv)
	if relay.statusReader.db != nil {
		t.Fatal("scaled relay arm opened the reader pool with the flag off")
	}
	if relay.statusGraph.runner != nil || slices.Contains(closerNames(relay), statusGraphPoolCloser) {
		t.Fatal("scaled relay arm opened the status graph pool with the flag off")
	}
	if offRec := bootScannerIdentical(relay.handler, "key", leg.target, ""); offRec.Code != http.StatusServiceUnavailable || !strings.Contains(offRec.Body.String(), "unconfigured") {
		t.Fatalf("scaled graph flag-off = %d %q, want fail-closed 503 unconfigured", offRec.Code, offRec.Body.String())
	}

	serve := func(h http.Handler) (time.Duration, *httptest.ResponseRecorder) {
		start := time.Now()
		rec := bootScannerIdentical(h, "key", leg.target, "")
		return time.Since(start), rec
	}
	// Warmup doubles as the correctness anchor: both arms must
	// answer the owner-backed reference body (volatile fields
	// scrubbed) over the scaled seed before anything is timed.
	want := bootScannerIdentical(reference, "key", leg.target, "")
	if want.Code != http.StatusOK {
		t.Fatalf("scaled reference = %d %q, want 200", want.Code, want.Body.String())
	}
	for _, arm := range []struct {
		name string
		h    http.Handler
	}{{"local", local.handler}, {"reference", reference}} {
		for i := 0; i < statusScaledWarmups; i++ {
			_, rec := serve(arm.h)
			if rec.Code != http.StatusOK || scrubbedStatusBody(t, rec.Body.String()) != scrubbedStatusBody(t, want.Body.String()) {
				t.Fatalf("scaled %s warmup = %d, want the reference 200 body", arm.name, rec.Code)
			}
		}
	}

	var localSamples, relaySamples []time.Duration
	arms := []struct {
		h       http.Handler
		samples *[]time.Duration
	}{{local.handler, &localSamples}, {reference, &relaySamples}}
	for round := 0; round < statusScaledRounds; round++ {
		order := []int{0, 1}
		if round%2 == 1 {
			order = []int{1, 0}
		}
		for _, i := range order {
			d, rec := serve(arms[i].h)
			if rec.Code != http.StatusOK {
				t.Fatalf("scaled round %d = %d %q, want 200", round, rec.Code, rec.Body.String())
			}
			*arms[i].samples = append(*arms[i].samples, d)
		}
	}
	statusScaledFinish(t, leg, want.Body.Len(), localSamples, relaySamples)
}

// requireStatusHostedReadinessScaled is the scaled before/after
// measurement for the hosted-readiness flip (#287): the timed serve
// runs the graph count plus the multi-page legacy-workload Detect
// over the fleet seed, on top of the proof's collectors PG seed.
func requireStatusHostedReadinessScaled(t *testing.T, db *retireLiveDB, reader liveRole, raw neo4j.DriverWithContext, graphCtx context.Context, reference http.Handler, gates map[string]string) {
	t.Helper()
	seed := "pg=collectors+evidence " + seedStatusGraphScaled(t, graphCtx, raw)
	measureStatusGraphScaled(t, db, reader, reference, gates, statusScaledLeg{
		name:   "hosted-readiness",
		target: "/api/v0/status/hosted-readiness",
		seed:   seed,
	})
}

// requireStatusIndexScaled is the scaled before/after measurement
// for the index flip (#288): the timed serve runs the graph count
// plus the by-state split over the fleet seed, on top of the
// proof's collectors-plus-tombstones PG seed.
func requireStatusIndexScaled(t *testing.T, db *retireLiveDB, reader liveRole, raw neo4j.DriverWithContext, graphCtx context.Context, reference http.Handler, gates map[string]string) {
	t.Helper()
	seed := "pg=collectors+retirements " + seedStatusGraphScaled(t, graphCtx, raw)
	measureStatusGraphScaled(t, db, reader, reference, gates, statusScaledLeg{
		name:   "index",
		target: "/api/v0/status/index",
		seed:   seed,
	})
}
