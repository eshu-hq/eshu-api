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

// TestAdminMutationProbePolicy pins the verdict policy: compatible and
// unknown pass (unknown with one WARN carrying the counts); incompatible,
// refused input, a driver failure, and a timeout each name one missing
// piece with a closed reason and never the driver text.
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
		{"unknown", fixedProbe(unknown, nil), "", `"level":"WARN"`},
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

// TestAdminMutationProbeUnknownCarriesCounts pins the WARN fields an
// operator reads for a database ahead of the pin.
func TestAdminMutationProbeUnknownCarriesCounts(t *testing.T) {
	t.Parallel()

	log, buf := bootLog()
	report := coreserve.AdminMutationSchemaReport{
		LedgerRead: true, MigrationsExpected: 398, MigrationsUnrecognized: 3, MigrationsChanged: 1,
		Findings: []coreserve.AdminMutationSchemaFinding{{Kind: coreserve.AdminMutationFindingMigrationChanged, Migration: "1.sql"}},
	}
	if missing := probeAdminMutationRole(context.Background(), fixedProbe(report, nil), time.Second, log, "audit", nil, nil); len(missing) != 0 {
		t.Fatalf("unknown verdict must pass, missing = %v", missing)
	}
	for _, want := range []string{`"verdict":"unknown"`, `"migrations_expected":398`, `"migrations_unrecognized":3`, `"migrations_changed":1`} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("logs = %s, want %s", buf.String(), want)
		}
	}
}

func TestAdminMutationProbeReasonCanceled(t *testing.T) {
	t.Parallel()

	if got := adminMutationProbeReason(fmt.Errorf("probe: %w", context.Canceled)); got != "canceled" {
		t.Fatalf("reason = %q, want canceled", got)
	}
}
