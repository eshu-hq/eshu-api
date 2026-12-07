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

// TestAdminMutationReindexLive is the #329 lane's live least-privilege
// proof through the real build(): a scratch database bootstrapped by core
// at the pinned parent, a writer role holding only core's reindex
// manifest and a separate audit role holding only
// GovernanceAuditAppendGrants (each plus the probe rows), pools in all
// three plan_cache_mode values, every status the route answers, the
// repository-scope parity matrix (each matcher form, refusals, dedup,
// the differential against a reference mount), the shared
// admin_replay_requests ledger against the replay lane in both
// directions, the audit rows and metrics each answer leaves, the denials
// outside both manifests, every fail-closed boot, a grant revoked after
// boot, OFF rollback, and two replicas under contention. It needs
// ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster; the
// live-postgres CI job runs it and fails on a skip.
func TestAdminMutationReindexLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the reindex lane proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest, ok := adminMutationManifest(coreserve.AdminMutationReindex)
	if !ok {
		t.Fatal("coreserve lists no reindex manifest")
	}
	replayManifest, ok := adminMutationManifest(coreserve.AdminMutationReplay)
	if !ok {
		t.Fatal("coreserve lists no replay manifest")
	}
	t.Logf("reindex manifest: %s %s, %d grant rows, audits %v", manifest.Method, manifest.Path, len(manifest.Grants), manifest.Audits)
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "reindex_w", slices.Concat(manifest.Grants, probeRows))
	replayWriter := db.createLoginRole(t, "reindex_rw", slices.Concat(replayManifest.Grants, probeRows))
	audit := db.createLoginRole(t, "reindex_a", slices.Concat(coreserve.GovernanceAuditAppendGrants(), probeRows))

	for i, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("serves/"+mode, func(t *testing.T) {
			requireReindexLaneServes(t, db, writer, replayWriter, audit, mode, fmt.Sprintf("m%d", i))
		})
	}

	t.Run("denied outside the manifests", func(t *testing.T) {
		requireReindexLaneDenials(t, db, writer, audit)
	})

	t.Run("fail closed", func(t *testing.T) {
		requireReindexLaneFailsClosed(t, db, manifest.Grants, probeRows, writer, audit)
	})

	t.Run("grant revoked after boot", func(t *testing.T) {
		requireReindexLaneRevokedAfterBoot(t, db, manifest.Grants, probeRows, audit)
	})

	t.Run("repository scope parity", func(t *testing.T) {
		requireReindexLaneRepoParity(t, db, writer, replayWriter, audit)
	})

	t.Run("off rollback", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"accepted"}`)
		}))
		defer core.Close()
		env := reindexLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"), "")
		env[reindexFlag] = ""
		b, _ := bootRetireLane(t, env)
		if b.adminMutation != nil {
			t.Fatal("flag off opened the lane pools")
		}
		a := reindexPost(b.handler, reindexPath, reindexFleetBody())
		if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, "unconfigured") || coreHits.Load() != 0 {
			t.Fatalf("OFF = %d %s with core hits %d, want fail-closed 503 unconfigured / 0 core hits", a.code, a.raw, coreHits.Load())
		}
		off := reindexSeed(t, db, "off")
		mark := reindexFleetWatermark(t, db)
		if a := reindexPost(b.handler, reindexPath, reindexFleetBody()); a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, "unconfigured") || coreHits.Load() != 0 {
			t.Fatalf("OFF again = %d %s with core hits %d, want fail-closed 503 unconfigured / 0 core hits", a.code, a.raw, coreHits.Load())
		}
		if got := reindexFleetWatermark(t, db); !got.Equal(mark) {
			t.Fatalf("OFF moved the fleet watermark from %v to %v", mark, got)
		}
		if a := reindexPost(b.handler, reindexPath, reindexRepoBody(reindexSelectors("off", off)[:1])); a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, "unconfigured") || coreHits.Load() != 0 {
			t.Fatalf("OFF repository = %d %s with core hits %d, want fail-closed 503 unconfigured / 0 core hits", a.code, a.raw, coreHits.Load())
		}
		if got := reindexRepoWatermarks(t, db, reindexGitScopes(off)); len(got) != 0 {
			t.Fatalf("OFF recorded repository watermarks: %v", got)
		}
	})

	t.Run("two replicas", func(t *testing.T) {
		requireReindexLaneContention(t, db, writer, audit)
	})
}
