// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// TestCov8ListRuntimeContext pins the read-time join: empty ids stay
// empty, a missing store fails loud, and rows fold per repository with
// outcome gating.
func TestCov8ListRuntimeContext(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store := NewPostgresFindingStoreWithReadStore(&cov8ImpactTx{}, false)
	out, err := store.ListSupplyChainImpactRuntimeContext(ctx, nil, nil, nil)
	if err != nil || len(out) != 0 {
		t.Errorf("empty ids = %v, %v; want empty, nil", out, err)
	}
	if _, err := (PostgresFindingStore{}).ListSupplyChainImpactRuntimeContext(
		ctx, []string{"repo-1"}, nil, nil); err == nil {
		t.Error("storeless runtime context = nil, want database-required error")
	}
	want := errors.New("context query down")
	down := NewPostgresFindingStoreWithReadStore(&cov8ImpactTx{
		steps: []cov8ImpactStep{{err: want}},
	}, false)
	if _, err := down.ListSupplyChainImpactRuntimeContext(ctx, []string{"repo-1"}, nil, nil); !errors.Is(err, want) {
		t.Errorf("query failure = %v, want wrap of %v", err, want)
	}

	workloadPayload, _ := json.Marshal(map[string]any{"workload_id": "workload:web"})
	rejectedPayload, _ := json.Marshal(map[string]any{
		"service_id": "svc-x", "outcome": "rejected",
	})
	envPayload, _ := json.Marshal(map[string]any{"environment": "prod", "outcome": "exact"})
	rows := NewPostgresFindingStoreWithReadStore(&cov8ImpactTx{steps: []cov8ImpactStep{{rows: [][]any{
		{WorkloadIdentityFactKindQuery, "scope-1", workloadPayload, "repo-1"},
		{"reducer_service_catalog_correlation", "scope-1", rejectedPayload, "repo-1"},
		{"reducer_ci_cd_run_correlation", "scope-1", envPayload, "repo-1"},
		{"reducer_platform_materialization", "scope-1", []byte(`{"deployment_id":"dep-1"}`), "repo-2"},
	}}}}, false)
	got, err := rows.ListSupplyChainImpactRuntimeContext(ctx, []string{"repo-1", "repo-2"}, nil, nil)
	if err != nil {
		t.Fatalf("runtime context = %v, want nil", err)
	}
	repo1, ok := got["repo-1"]
	if !ok || len(repo1.WorkloadIDs) != 1 || len(repo1.Environments) != 1 {
		t.Errorf("repo-1 context = %+v, want one workload plus one environment", repo1)
	}
	if len(repo1.ServiceIDs) != 0 {
		t.Errorf("rejected service catalog row folds %v, want skipped", repo1.ServiceIDs)
	}
	if repo2, ok := got["repo-2"]; !ok || len(repo2.DeploymentIDs) != 1 {
		t.Errorf("repo-2 context = %+v, want one deployment", repo2)
	}

	badJSON := NewPostgresFindingStoreWithReadStore(&cov8ImpactTx{steps: []cov8ImpactStep{{rows: [][]any{
		{WorkloadIdentityFactKindQuery, "scope-1", []byte("{oops"), "repo-1"},
	}}}}, false)
	if _, err := badJSON.ListSupplyChainImpactRuntimeContext(ctx, []string{"repo-1"}, nil, nil); err == nil {
		t.Error("payload decode failure = nil, want wrapped error")
	}
}

// TestReadinessAuthorityProbeContract pins the probe's fallback polarity: a
// layout with the claim columns reads true, a schema without them reads
// false so the caller takes the legacy statement, and a probe failure
// surfaces so the caller fails closed to the protected statement.
func TestReadinessAuthorityProbeContract(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"layout and claim columns present", true},
		{"layout without claim columns", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			step := cov8AuthorityPresentStep()
			if !tc.want {
				step = cov8AuthorityAbsentStep()
			}
			tx := &cov8ImpactTx{steps: []cov8ImpactStep{step}}
			got, err := readinessAuthorityLayoutPresent(ctx, tx)
			if err != nil {
				t.Fatalf("probe() error = %v", err)
			}
			if got != tc.want {
				t.Errorf("probe() = %v, want %v", got, tc.want)
			}
			wantRegclass := "to_regclass(format('%I.%I', current_schema(), 'scanner_image_target_attempts'))"
			if len(tx.sqls) != 1 || !strings.Contains(tx.sqls[0], wantRegclass) {
				t.Errorf("probe SQL = %v, want %q", tx.sqls, wantRegclass)
			}
		})
	}
	want := errors.New("probe down")
	tx := &cov8ImpactTx{steps: []cov8ImpactStep{{err: want}}}
	if _, err := readinessAuthorityLayoutPresent(ctx, tx); !errors.Is(err, want) {
		t.Errorf("probe failure = %v, want wrap of %v", err, want)
	}
}
