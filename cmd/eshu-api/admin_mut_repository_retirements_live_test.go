// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"os"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestAdminMutationRepositoryRetirementsLive is the #333 lane's live
// least-privilege proof through the real build(): a scratch database
// bootstrapped by core at the pinned parent, a writer role holding
// only core's 105-row retirements manifest and a separate audit role
// holding only GovernanceAuditAppendGrants (each plus the probe rows),
// pools in all three plan_cache_mode values, the duplicate and resume
// matrix, the denials outside both manifests, every fail-closed boot,
// a grant revoked after boot, OFF rollback, and replicas retiring
// concurrently. It needs ESHU_TEST_PG_DSN naming a superuser on a
// throwaway cluster; the live-postgres CI job runs it and fails on a
// skip. Purge code paths execute only against this disposable scratch
// database, never any shared, deployed, or ops-qa DSN.
func TestAdminMutationRepositoryRetirementsLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the retirements lane proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	if v := rrText(t, db, `SELECT current_setting('server_version_num')::int`); v < "180000" {
		t.Fatalf("scratch server_version_num = %s, want >= 180000: the D5 guard refuses older servers", v)
	}
	db.exec(t, `ALTER DATABASE `+db.name+` SET deadlock_timeout = '10s'`)
	manifest, ok := adminMutationManifest(coreserve.AdminMutationRepositoryRetirements)
	if !ok {
		t.Fatal("coreserve lists no repository_retirements manifest")
	}
	t.Logf("retirements manifest: %s %s, %d grant rows, audits %v", manifest.Method, manifest.Path, len(manifest.Grants), manifest.Audits)
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "rr_w", pgpools.AdminWriteGrants(false))
	audit := db.createLoginRole(t, "rr_a", pgpools.AuditWriteGrants())

	for i, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("serves/"+mode, func(t *testing.T) {
			requireRRLaneServes(t, db, writer, audit, mode, "m"+string(rune('0'+i)))
		})
	}

	t.Run("duplicate matrix", func(t *testing.T) {
		requireRRLaneDuplicateMatrix(t, db, writer, audit)
	})

	t.Run("resume fence interrupt", func(t *testing.T) {
		requireRRLaneResumeFenceInterrupt(t, db, writer, audit)
	})

	t.Run("resume purge interrupt", func(t *testing.T) {
		requireRRLaneResumePurgeInterrupt(t, db, writer, audit)
	})

	t.Run("resume blocked", func(t *testing.T) {
		requireRRLaneResumeBlocked(t, db, writer, audit)
	})

	t.Run("fence held", func(t *testing.T) {
		requireRRLaneResumeFenceHeld(t, db, writer, audit)
	})

	t.Run("denied outside the manifests", func(t *testing.T) {
		requireRRLaneDeniedOutsideManifests(t, db, writer, audit)
	})

	t.Run("fails closed", func(t *testing.T) {
		requireRRLaneFailsClosed(t, db, pgpools.AdminWriteGrants(false), probeRows, writer, audit)
	})

	t.Run("revoked after boot", func(t *testing.T) {
		requireRRLaneRevokedAfterBoot(t, db, pgpools.AdminWriteGrants(false), probeRows, audit)
	})

	t.Run("contention", func(t *testing.T) {
		requireRRLaneContention(t, db, writer, audit)
	})
}
