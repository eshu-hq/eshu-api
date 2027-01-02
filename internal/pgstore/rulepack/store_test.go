// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rulepack_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/pgstore/fake"
	pgrulepack "github.com/eshu-hq/eshu-api/internal/pgstore/rulepack"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	queryrulepack "github.com/eshu-hq/eshu-api/internal/query/rulepack"
)

func TestStoreListGetAndDecisionCounts(t *testing.T) {
	t.Parallel()

	if got := pgrulepack.NewStore(nil); got != nil {
		t.Fatalf("NewStore(nil) = %v, want untyped nil", got)
	}

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	fakeDB := &fake.ExecQueryer{
		QueryResponses: []fake.Rows{
			// ListRulePacks count + page (inside read-only snapshot tx)
			{Data: [][]any{{2}}},
			{Data: [][]any{{
				"ec2_uses_profile", "aws_resource_relationship", "embedded", "1.0.0",
				"sha256:aaa", "reducer/rule-pack/ec2_uses_profile", "cloud_inventory",
				"rp_", []byte(`{"edges":["USES_PROFILE"]}`), "active",
				sql.NullTime{Time: now, Valid: true},
				sql.NullTime{Time: now, Valid: true},
				sql.NullTime{},
			}}},
			// GetRulePack hit
			{Data: [][]any{{
				"ec2_uses_profile", "aws_resource_relationship", "embedded", "1.0.0",
				"sha256:aaa", "reducer/rule-pack/ec2_uses_profile", "cloud_inventory",
				"rp_", []byte(`{"edges":["USES_PROFILE"]}`), "active",
				sql.NullTime{Time: now, Valid: true},
				sql.NullTime{Time: now, Valid: true},
				sql.NullTime{},
			}}},
			// GetRulePack miss
			{Data: nil},
			// DecisionCountsByDomain
			{Data: [][]any{{"admitted", 7}, {"rejected", 2}}},
		},
	}

	store := pgrulepack.NewStore(fakeDB)

	rows, total, err := store.ListRulePacks(context.Background(), queryrulepack.ListFilter{Limit: 10, Offset: 0})
	if err != nil {
		t.Fatalf("ListRulePacks() error = %v", err)
	}
	if total != 2 || len(rows) != 1 || rows[0].Name != "ec2_uses_profile" {
		t.Fatalf("ListRulePacks() = (%+v, %d)", rows, total)
	}
	if fakeDB.BeginReadOnlyRepeatableReadCalls != 1 || fakeDB.TransactionRollbackCalls != 1 || fakeDB.TransactionCommitCalls != 0 {
		t.Fatalf("expected 1 read-only repeatable-read rollback tx, got begins=%d rollbacks=%d commits=%d",
			fakeDB.BeginReadOnlyRepeatableReadCalls, fakeDB.TransactionRollbackCalls, fakeDB.TransactionCommitCalls)
	}

	row, found, err := store.GetRulePack(context.Background(), "ec2_uses_profile")
	if err != nil || !found || row.PackDigest != "sha256:aaa" {
		t.Fatalf("GetRulePack(hit) = (%+v, %v, %v)", row, found, err)
	}
	_, found, err = store.GetRulePack(context.Background(), "missing")
	if err != nil || found {
		t.Fatalf("GetRulePack(miss) = (%v, %v)", found, err)
	}

	counts, err := store.DecisionCountsByDomain(context.Background(), "aws_resource_relationship")
	if err != nil || counts["admitted"] != 7 || counts["rejected"] != 2 {
		t.Fatalf("DecisionCountsByDomain() = (%+v, %v)", counts, err)
	}
	if len(fakeDB.Execs) != 0 {
		t.Fatalf("expected zero ExecContext writes, got %d", len(fakeDB.Execs))
	}
}

func TestStoreLoadInputFactsReadOnlyAndDeltaOverlay(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	t.Run("enforces read-only repeatable-read tx and zero writes", func(t *testing.T) {
		fakeDB := &fake.ExecQueryer{
			QueryResponses: []fake.Rows{
				{Data: [][]any{{
					"f-1", "aws_ec2_instance", "scope-a", "gen-1",
					[]byte(`{"arn":"arn:aws:ec2:us-east-1:1:instance/i-1"}`),
					now, false, "k-1",
				}}},
				{Data: nil},
			},
		}
		store := pgrulepack.NewStore(fakeDB)
		facts, truncated, err := store.LoadInputFactsReadOnly(context.Background(), queryrulepack.FactSnapshotRequest{
			FactKinds: []string{"aws_ec2_instance"},
			Access:    querycontract.RepositoryAccessFilter{AllScopes: true},
			MaxFacts:  10,
		})
		if err != nil {
			t.Fatalf("LoadInputFactsReadOnly() error = %v", err)
		}
		if truncated || len(facts) != 1 || facts[0].ID != "f-1" {
			t.Fatalf("LoadInputFactsReadOnly() = (%+v, %v)", facts, truncated)
		}
		if fakeDB.BeginReadOnlyRepeatableReadCalls != 1 || fakeDB.TransactionRollbackCalls != 1 || len(fakeDB.Execs) != 0 {
			t.Fatalf("read-only invariant failed: begins=%d rollbacks=%d execs=%d",
				fakeDB.BeginReadOnlyRepeatableReadCalls, fakeDB.TransactionRollbackCalls, len(fakeDB.Execs))
		}
	})

	t.Run("overlays base generation rows for delta-active scope", func(t *testing.T) {
		deltaRepoPayload := []byte(`{"delta_generation":true,"changed_files":["a.tf"],"deleted_files":[]}`)
		fakeDB := &fake.ExecQueryer{
			QueryResponses: []fake.Rows{
				{Data: [][]any{{
					"f-delta", "aws_ec2_instance", "scope-a", "gen-delta",
					[]byte(`{"arn":"arn:aws:ec2:us-east-1:1:instance/i-delta","relative_path":"a.tf"}`),
					now.Add(time.Minute), false, "k-delta",
				}}},
				{Data: [][]any{{"scope-a", "gen-delta", "sha-base"}}},
				{Data: [][]any{{"scope-a", "gen-base"}}},
				{Data: [][]any{{
					"f-base", "aws_ec2_instance", "scope-a", "gen-base",
					[]byte(`{"arn":"arn:aws:ec2:us-east-1:1:instance/i-base","relative_path":"b.tf"}`),
					now, false, "k-base",
				}}},
				{Data: [][]any{{
					"f-repo", "repository", "scope-a", "gen-delta",
					deltaRepoPayload,
					now.Add(time.Minute), false, "repo-key",
				}}},
			},
		}
		store := pgrulepack.NewStore(fakeDB)
		facts, truncated, err := store.LoadInputFactsReadOnly(context.Background(), queryrulepack.FactSnapshotRequest{
			FactKinds: []string{"aws_ec2_instance"},
			Access:    querycontract.RepositoryAccessFilter{AllScopes: true},
			MaxFacts:  10,
		})
		if err != nil {
			t.Fatalf("LoadInputFactsReadOnly(delta) error = %v", err)
		}
		if truncated || len(facts) != 2 {
			t.Fatalf("expected 2 merged facts (base + delta), got len=%d truncated=%v", len(facts), truncated)
		}
		if facts[0].ID != "f-base" || facts[1].ID != "f-delta" {
			t.Fatalf("unexpected fact order: %+v", facts)
		}
	})

	t.Run("scoped empty or out-of-grant scope_id skips DB completely", func(t *testing.T) {
		fakeDB := &fake.ExecQueryer{}
		store := pgrulepack.NewStore(fakeDB)

		facts, _, err := store.LoadInputFactsReadOnly(context.Background(), queryrulepack.FactSnapshotRequest{
			FactKinds: []string{"aws_ec2_instance"},
			Access:    querycontract.RepositoryAccessFilter{},
			MaxFacts:  10,
		})
		if err != nil || len(facts) != 0 || fakeDB.BeginReadOnlyRepeatableReadCalls != 0 {
			t.Fatalf("empty grant should skip DB: facts=%d err=%v begins=%d", len(facts), err, fakeDB.BeginReadOnlyRepeatableReadCalls)
		}

		facts, _, err = store.LoadInputFactsReadOnly(context.Background(), queryrulepack.FactSnapshotRequest{
			FactKinds: []string{"aws_ec2_instance"},
			ScopeID:   "scope-other",
			Access:    querycontract.RepositoryAccessFilter{AllowedScopeIDs: []string{"scope-a"}},
			MaxFacts:  10,
		})
		if err != nil || len(facts) != 0 || fakeDB.BeginReadOnlyRepeatableReadCalls != 0 {
			t.Fatalf("out-of-grant scope_id should skip DB: facts=%d err=%v begins=%d", len(facts), err, fakeDB.BeginReadOnlyRepeatableReadCalls)
		}
	})

	t.Run("supports ReadSnapshotBeginner adapter", func(t *testing.T) {
		snapStore := &fakeReadSnapshotStore{
			responses: []fake.Rows{
				{Data: [][]any{{"f-snap", "aws_ec2_instance", "scope-a", "gen-1", []byte(`{}`), now, false, "k1"}}},
				{Data: nil},
			},
		}
		store := pgrulepack.NewStore(snapStore)
		facts, _, err := store.LoadInputFactsReadOnly(context.Background(), queryrulepack.FactSnapshotRequest{
			FactKinds: []string{"aws_ec2_instance"},
			Access:    querycontract.RepositoryAccessFilter{AllScopes: true},
			MaxFacts:  10,
		})
		if err != nil || len(facts) != 1 || !snapStore.begun || !snapStore.rolledBack {
			t.Fatalf("ReadSnapshotBeginner failed: facts=%d err=%v begun=%v rb=%v", len(facts), err, snapStore.begun, snapStore.rolledBack)
		}
	})

	t.Run("fails closed when database lacks snapshot beginner", func(t *testing.T) {
		store := pgrulepack.NewStore(queryOnlyStub{})
		_, _, err := store.LoadInputFactsReadOnly(context.Background(), queryrulepack.FactSnapshotRequest{
			FactKinds: []string{"aws_ec2_instance"},
			Access:    querycontract.RepositoryAccessFilter{AllScopes: true},
			MaxFacts:  10,
		})
		if err == nil || !strings.Contains(err.Error(), "read-only repeatable-read") {
			t.Fatalf("expected snapshot unsupported error, got %v", err)
		}
	})
}

type queryOnlyStub struct{}

func (queryOnlyStub) QueryContext(context.Context, string, ...any) (db.Rows, error) {
	return nil, errors.New("not used")
}

type fakeReadSnapshotStore struct {
	responses  []fake.Rows
	idx        int
	begun      bool
	rolledBack bool
}

func (f *fakeReadSnapshotStore) QueryContext(_ context.Context, _ string, _ ...any) (db.Rows, error) {
	if f.idx >= len(f.responses) {
		return &fake.Rows{}, nil
	}
	r := f.responses[f.idx]
	f.idx++
	return &r, nil
}

func (f *fakeReadSnapshotStore) BeginReadOnlySnapshot(context.Context) (db.ReadTransaction, error) {
	f.begun = true
	return &fakeReadTx{parent: f}, nil
}

type fakeReadTx struct {
	parent *fakeReadSnapshotStore
}

func (t *fakeReadTx) QueryContext(ctx context.Context, q string, args ...any) (db.Rows, error) {
	return t.parent.QueryContext(ctx, q, args...)
}

func (t *fakeReadTx) QueryRowContext(context.Context, string, ...any) db.Row {
	return nil
}

func (t *fakeReadTx) Commit() error { return nil }

func (t *fakeReadTx) Rollback() error {
	t.parent.rolledBack = true
	return nil
}
