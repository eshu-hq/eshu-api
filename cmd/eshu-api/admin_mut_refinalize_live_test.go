// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestAdminMutationRefinalizeLive is the #328 lane's live least-privilege
// proof through the real build(): a scratch database bootstrapped by core
// at the pinned parent, a writer role holding only core's refinalize
// manifest (plus the probe rows), pools in all three plan_cache_mode
// values, every status the route answers, the denial matrix outside the
// manifest, every fail-closed boot, a grant revoked after boot, the fence
// and contention proof, OFF rollback, and two replicas under contention.
// No audit role exists anywhere in this proof: the lane mounts with Audit
// unset and appends no governance audit event, and no admin_replay_requests
// ledger row is ever written. It needs ESHU_TEST_PG_DSN naming a
// superuser on a throwaway cluster; the live-postgres CI job runs it and
// fails on a skip.
func TestAdminMutationRefinalizeLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the refinalize lane proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest, ok := adminMutationManifest(coreserve.AdminMutationRefinalize)
	if !ok {
		t.Fatal("coreserve lists no refinalize manifest")
	}
	t.Logf("refinalize manifest: %s %s, %d grant rows, audits %v", manifest.Method, manifest.Path, len(manifest.Grants), manifest.Audits)
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "refinalize_w", slices.Concat(manifest.Grants, probeRows))

	for i, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("serves/"+mode, func(t *testing.T) {
			requireRefinalizeLaneServes(t, db, writer, mode, fmt.Sprintf("m%d", i))
		})
	}

	t.Run("denied outside the manifest", func(t *testing.T) {
		requireRefinalizeLaneDenials(t, db, writer)
	})

	t.Run("fail closed", func(t *testing.T) {
		requireRefinalizeLaneFailsClosed(t, db, manifest.Grants, probeRows, writer)
	})

	t.Run("grant revoked after boot", func(t *testing.T) {
		requireRefinalizeLaneRevokedAfterBoot(t, db, writer)
	})

	t.Run("fence", func(t *testing.T) {
		requireRefinalizeLaneFence(t, db, writer)
	})

	t.Run("off rollback", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"accepted"}`)
		}))
		defer core.Close()
		seed := refinalizeSeed(t, db, "off")
		env := refinalizeLaneEnv(db.roleDSN(writer, "auto"))
		env[refinalizeFlag] = ""
		b, _ := bootRetireLane(t, env)
		if b.adminMutation != nil {
			t.Fatal("flag off opened the lane pools")
		}
		a := replayPost(b.handler, refinalizePath, refinalizeRequest(seed.scope))
		if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, "unconfigured") || coreHits.Load() != 0 {
			t.Fatalf("OFF = %d %s with core hits %d, want fail-closed 503 unconfigured / 0 core hits", a.code, a.raw, coreHits.Load())
		}
		if got := refinalizeWorkState(t, db, seed.succWorkload); got != "succeeded" {
			t.Fatalf("OFF moved the succeeded row to %q", got)
		}
		if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE scope_id = $1 AND stage = 'projector'`, seed.scope); got != 0 {
			t.Fatalf("OFF enqueued %d projector rows, want 0", got)
		}
		if got := db.count(t, `SELECT count(*) FROM admin_replay_requests`); got != 0 {
			t.Fatalf("OFF wrote %d ledger rows, want 0", got)
		}
	})

	t.Run("two replicas", func(t *testing.T) {
		requireRefinalizeLaneContention(t, db, writer)
	})
}
