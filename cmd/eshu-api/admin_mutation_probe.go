// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// adminMutationProbeFunc is coreserve.ProbeAdminMutationSchema's shape.
type adminMutationProbeFunc func(context.Context, *sql.DB, []coreserve.AdminMutationGrant) (coreserve.AdminMutationSchemaReport, error)

// probeAdminMutationRole runs one bounded boot schema probe for role (a
// log label such as "workflow_retire_unclaimed writer" or "audit") over db
// with grants, and applies the lane gate policy (README "Lane gate"):
//
//   - compatible passes;
//   - unknown (ledger rows the pinned core does not embed, or changed
//     checksums), incompatible, refused input, or any probe failure
//     returns one missing piece, so the lane answers the local 503 and
//     never runs with an unprobed role. Unknown fails closed by owner
//     decision 8 until eshu-api re-pins to a core that embeds the newer
//     migrations; core itself leaves the policy to the host and consumes
//     the verdict nowhere (go/internal/core/admin/mutation/probe.go).
//
// It never refuses the boot, so a primary outage at boot leaves the lane
// unconfigured until the next restart. Every outcome logs one line with a
// closed reason; no driver text, role name, or DSN reaches the log or the
// missing list.
func probeAdminMutationRole(ctx context.Context, probe adminMutationProbeFunc, timeout time.Duration, log *slog.Logger, role string, db *sql.DB, grants []coreserve.AdminMutationGrant) []string {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	report, err := probe(ctx, db, grants)
	elapsed := time.Since(start)
	if err != nil {
		reason := adminMutationProbeReason(err)
		log.Warn("admin mutation schema probe failed",
			"role", role, "verdict", "failed", "reason", reason, "duration_ms", elapsed.Milliseconds())
		return []string{fmt.Sprintf("schema probe for the %s role: failed (reason=%s)", role, reason)}
	}
	verdict := report.Verdict()
	attrs := []any{
		"role", role, "verdict", string(verdict),
		"migrations_expected", report.MigrationsExpected,
		"migrations_missing", report.MigrationsMissing,
		"migrations_changed", report.MigrationsChanged,
		"migrations_unrecognized", report.MigrationsUnrecognized,
		"migrations_floor", adminMutationIncompatibleFloorCount(report),
		"findings", len(report.Findings),
		"duration_ms", elapsed.Milliseconds(),
	}
	switch verdict {
	case coreserve.AdminMutationSchemaCompatible:
		log.Info("admin mutation schema probe passed", attrs...)
		return nil
	case coreserve.AdminMutationSchemaUnknown:
		log.Warn("admin mutation schema probe unknown: the database is ahead of the pinned core; lane left unconfigured", attrs...)
		return []string{fmt.Sprintf("schema probe for the %s role: unknown (database is ahead of the pinned core: %s)", role, adminMutationFindingCounts(report))}
	default:
		log.Warn("admin mutation schema probe incompatible", attrs...)
		return []string{fmt.Sprintf("schema probe for the %s role: incompatible (%s)", role, adminMutationFindingCounts(report))}
	}
}

// adminMutationIncompatibleFloorCount counts explicit incompatible-floor
// marker findings reported by ProbeAdminMutationSchema (eshu#13259).
func adminMutationIncompatibleFloorCount(report coreserve.AdminMutationSchemaReport) int {
	n := 0
	for _, f := range report.Findings {
		if f.Kind == coreserve.AdminMutationFindingIncompatibleFloor {
			n++
		}
	}
	return n
}

// adminMutationFindingCounts renders the finding kinds with their counts in
// sorted order, plus ledger_unread when the ledger was not read. Kinds are
// a closed core vocabulary.
func adminMutationFindingCounts(report coreserve.AdminMutationSchemaReport) string {
	counts := map[string]int{}
	for _, f := range report.Findings {
		counts[string(f.Kind)]++
	}
	kinds := make([]string, 0, len(counts))
	for kind := range counts {
		kinds = append(kinds, kind)
	}
	slices.Sort(kinds)
	parts := make([]string, 0, len(kinds)+1)
	for _, kind := range kinds {
		parts = append(parts, fmt.Sprintf("%s=%d", kind, counts[kind]))
	}
	if !report.LedgerRead {
		parts = append(parts, "ledger_unread")
	}
	return strings.Join(parts, ", ")
}

// adminMutationProbeReason classifies a probe error into a closed label:
// input, timeout, canceled, connect_<pgpools reason>, or failed. A
// connect error exposes its closed reason through a Reason method
// (pgpools.ConnectError), so this file needs no pgpools import.
func adminMutationProbeReason(err error) string {
	var connect interface{ Reason() string }
	switch {
	case errors.Is(err, coreserve.ErrAdminMutationSchemaProbeInput):
		return "input"
	case errors.As(err, &connect):
		return "connect_" + connect.Reason()
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "failed"
	}
}
