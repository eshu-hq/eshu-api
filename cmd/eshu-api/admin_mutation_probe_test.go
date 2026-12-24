// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// reasonErr carries a closed connect reason the way adminwrite's
// ConnectError does.
type reasonErr struct{ reason string }

func (e reasonErr) Error() string  { return "connect failed for sentinel-host.invalid" }
func (e reasonErr) Reason() string { return e.reason }

// fixedProbe answers every call with report and err.
func fixedProbe(report coreserve.AdminMutationSchemaReport, err error) adminMutationProbeFunc {
	return func(context.Context, *sql.DB, []coreserve.AdminMutationGrant) (coreserve.AdminMutationSchemaReport, error) {
		return report, err
	}
}

// TestAdminMutationProbePolicy pins the verdict policy: only compatible
// passes; unknown (owner decision 8: fail closed), incompatible, refused
// input, a driver failure, and a timeout each name one missing piece with
// a closed reason and never the driver text.
func TestAdminMutationProbePolicy(t *testing.T) {
	t.Parallel()

	compatible := coreserve.AdminMutationSchemaReport{LedgerRead: true, MigrationsExpected: 398}
	unknown := coreserve.AdminMutationSchemaReport{
		LedgerRead: true, MigrationsExpected: 398, MigrationsUnrecognized: 2,
		Findings: []coreserve.AdminMutationSchemaFinding{
			{Kind: coreserve.AdminMutationFindingMigrationUnrecognized, Migration: "399_new.sql"},
			{Kind: coreserve.AdminMutationFindingMigrationUnrecognized, Migration: "400_new.sql"},
		},
	}
	incompatible := coreserve.AdminMutationSchemaReport{
		LedgerRead: true, MigrationsExpected: 398,
		Findings: []coreserve.AdminMutationSchemaFinding{
			{Kind: coreserve.AdminMutationFindingPrivilegeMissing, Schema: "public", Relation: "workflow_work_items", Column: "status"},
			{Kind: coreserve.AdminMutationFindingPrivilegeMissing, Schema: "public", Relation: "workflow_work_items", Column: "updated_at"},
			{Kind: coreserve.AdminMutationFindingMigrationMissing, Migration: "372_x.sql"},
		},
	}
	waitForDeadline := func(ctx context.Context, _ *sql.DB, _ []coreserve.AdminMutationGrant) (coreserve.AdminMutationSchemaReport, error) {
		<-ctx.Done()
		return coreserve.AdminMutationSchemaReport{}, fmt.Errorf("probe: %w", ctx.Err())
	}
	cases := []struct {
		name        string
		probe       adminMutationProbeFunc
		wantMissing string
		wantLevel   string
	}{
		{"compatible", fixedProbe(compatible, nil), "", `"level":"INFO"`},
		{"unknown", fixedProbe(unknown, nil), "unknown (database is ahead of the pinned core: migration_unrecognized=2)", `"level":"WARN"`},
		{"incompatible", fixedProbe(incompatible, nil), "incompatible (migration_missing=1, privilege_missing=2)", `"level":"WARN"`},
		{"ledger not read", fixedProbe(coreserve.AdminMutationSchemaReport{}, nil), "incompatible (ledger_unread)", `"level":"WARN"`},
		{"input refused", fixedProbe(coreserve.AdminMutationSchemaReport{}, fmt.Errorf("x: %w", coreserve.ErrAdminMutationSchemaProbeInput)), "failed (reason=input)", `"level":"WARN"`},
		{"connect failure", fixedProbe(coreserve.AdminMutationSchemaReport{}, fmt.Errorf("probe: %w", reasonErr{"auth"})), "failed (reason=connect_auth)", `"level":"WARN"`},
		{"driver failure", fixedProbe(coreserve.AdminMutationSchemaReport{}, errors.New("statement failed on sentinel-host.invalid")), "failed (reason=failed)", `"level":"WARN"`},
		{"timeout", waitForDeadline, "failed (reason=timeout)", `"level":"WARN"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			log, buf := bootLog()
			missing := probeAdminMutationRole(context.Background(), tc.probe, 20*time.Millisecond, log, "workflow_retire_unclaimed writer", nil, nil)
			switch {
			case tc.wantMissing == "" && len(missing) != 0:
				t.Fatalf("missing = %v, want a pass", missing)
			case tc.wantMissing != "" && (len(missing) != 1 || !strings.Contains(missing[0], tc.wantMissing) ||
				!strings.Contains(missing[0], "workflow_retire_unclaimed writer")):
				t.Fatalf("missing = %v, want one entry naming the role and %q", missing, tc.wantMissing)
			}
			logs := buf.String()
			if strings.Count(logs, "\n") != 1 || !strings.Contains(logs, tc.wantLevel) || !strings.Contains(logs, `"role":"workflow_retire_unclaimed writer"`) {
				t.Fatalf("logs = %s, want one %s line naming the role", logs, tc.wantLevel)
			}
			if strings.Contains(logs+strings.Join(missing, ""), "sentinel-host") {
				t.Fatalf("probe output leaks driver text: %s %v", logs, missing)
			}
		})
	}
}

// TestAdminMutationProbeUnknownCarriesCounts pins the missing piece and the
// WARN fields an operator reads for a database ahead of the pin: the lane
// fails closed, and the counts name why.
func TestAdminMutationProbeUnknownCarriesCounts(t *testing.T) {
	t.Parallel()

	log, buf := bootLog()
	report := coreserve.AdminMutationSchemaReport{
		LedgerRead: true, MigrationsExpected: 398, MigrationsUnrecognized: 3, MigrationsChanged: 1,
		Findings: []coreserve.AdminMutationSchemaFinding{{Kind: coreserve.AdminMutationFindingMigrationChanged, Migration: "1.sql"}},
	}
	missing := probeAdminMutationRole(context.Background(), fixedProbe(report, nil), time.Second, log, "audit", nil, nil)
	if len(missing) != 1 || !strings.Contains(missing[0], "unknown (database is ahead of the pinned core: migration_changed=1)") {
		t.Fatalf("unknown verdict must fail closed with one missing piece, missing = %v", missing)
	}
	if !strings.Contains(buf.String(), `"level":"WARN"`) || strings.Contains(buf.String(), "serving") {
		t.Fatalf("logs = %s, want a WARN that does not claim to serve", buf.String())
	}
	for _, want := range []string{`"verdict":"unknown"`, `"migrations_expected":398`, `"migrations_unrecognized":3`, `"migrations_changed":1`} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("logs = %s, want %s", buf.String(), want)
		}
	}
}

func TestAdminMutationProbeIncompatibleFloorCarriesCount(t *testing.T) {
	t.Parallel()

	log, buf := bootLog()
	report := coreserve.AdminMutationSchemaReport{
		LedgerRead: true, MigrationsExpected: 590,
		Findings: []coreserve.AdminMutationSchemaFinding{
			{Kind: coreserve.AdminMutationFindingIncompatibleFloor, Migration: "999_breaking_floor.sql"},
		},
	}
	missing := probeAdminMutationRole(context.Background(), fixedProbe(report, nil), time.Second, log, "replay writer", nil, nil)
	if len(missing) != 1 || !strings.Contains(missing[0], "incompatible (incompatible_floor=1)") {
		t.Fatalf("incompatible floor verdict must fail closed with one missing piece, missing = %v", missing)
	}
	logs := buf.String()
	for _, want := range []string{`"level":"WARN"`, `"verdict":"incompatible"`, `"migrations_expected":590`, `"migrations_floor":1`} {
		if !strings.Contains(logs, want) {
			t.Fatalf("logs = %s, want %s", logs, want)
		}
	}
}

func TestAdminMutationProbeReasonCanceled(t *testing.T) {
	t.Parallel()

	if got := adminMutationProbeReason(fmt.Errorf("probe: %w", context.Canceled)); got != "canceled" {
		t.Fatalf("reason = %q, want canceled", got)
	}
}
