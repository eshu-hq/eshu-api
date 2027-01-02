// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rulepack_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/pgstore/fake"
	pgrulepack "github.com/eshu-hq/eshu-api/internal/pgstore/rulepack"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	queryrulepack "github.com/eshu-hq/eshu-api/internal/query/rulepack"
	"github.com/jackc/pgx/v5"
)

func TestStoreListGetAndDecisionCounts(t *testing.T) {
	t.Parallel()

	if got := pgrulepack.NewStore(nil); got != nil {
		t.Fatalf("NewStore(nil) = %v, want untyped nil", got)
	}

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	packMeta := []byte(`{"description":"EC2 profile join","readiness_phase":"cloud_inventory","inputs":[{"name":"instances","fact_kind":"aws_ec2_instance"}],"rules":[{"name":"match","kind":"match"}]}`)
	fakeDB := &fake.ExecQueryer{
		QueryResponses: []fake.Rows{
			// ListRulePacks count + page (inside read-only snapshot tx)
			{Data: [][]any{{2}}},
			{Data: [][]any{{
				"ec2_uses_profile", "aws_resource_relationship", "embedded", "1.0.0",
				"sha256:aaa", "reducer/rule-pack/ec2_uses_profile", "cloud_inventory",
				"rp_", []byte(`{"edges":["USES_PROFILE"]}`), packMeta, "active",
				sql.NullTime{Time: now, Valid: true},
				sql.NullTime{Time: now, Valid: true},
				sql.NullTime{},
			}}},
			// GetRulePack hit
			{Data: [][]any{{
				"ec2_uses_profile", "aws_resource_relationship", "embedded", "1.0.0",
				"sha256:aaa", "reducer/rule-pack/ec2_uses_profile", "cloud_inventory",
				"rp_", []byte(`{"edges":["USES_PROFILE"]}`), packMeta, "active",
				sql.NullTime{Time: now, Valid: true},
				sql.NullTime{Time: now, Valid: true},
				sql.NullTime{},
			}}},
			// GetRulePack miss
			{Data: nil},
			// DecisionCountsByDomain (all scopes)
			{Data: [][]any{{"admitted", 7}, {"rejected", 2}}},
			// DecisionCountsByDomain (scoped)
			{Data: [][]any{{"admitted", 3}}},
		},
	}

	store := pgrulepack.NewStore(fakeDB)

	rows, total, err := store.ListRulePacks(context.Background(), queryrulepack.ListFilter{Limit: 10, Offset: 0})
	if err != nil {
		t.Fatalf("ListRulePacks() error = %v", err)
	}
	if total != 2 || len(rows) != 1 || rows[0].Name != "ec2_uses_profile" || len(rows[0].PackMetadata) == 0 {
		t.Fatalf("ListRulePacks() = (%+v, %d)", rows, total)
	}
	if fakeDB.BeginReadOnlyRepeatableReadCalls != 1 || fakeDB.TransactionRollbackCalls != 1 || fakeDB.TransactionCommitCalls != 0 {
		t.Fatalf("expected 1 read-only repeatable-read rollback tx, got begins=%d rollbacks=%d commits=%d",
			fakeDB.BeginReadOnlyRepeatableReadCalls, fakeDB.TransactionRollbackCalls, fakeDB.TransactionCommitCalls)
	}

	row, found, err := store.GetRulePack(context.Background(), "ec2_uses_profile")
	if err != nil || !found || row.PackDigest != "sha256:aaa" || len(row.PackMetadata) == 0 {
		t.Fatalf("GetRulePack(hit) = (%+v, %v, %v)", row, found, err)
	}
	_, found, err = store.GetRulePack(context.Background(), "missing")
	if err != nil || found {
		t.Fatalf("GetRulePack(miss) = (%v, %v)", found, err)
	}

	// Empty grant short-circuits without hitting the DB.
	queriesBeforeEmpty := len(fakeDB.Queries)
	emptyCounts, err := store.DecisionCountsByDomain(context.Background(), "aws_resource_relationship", querycontract.RepositoryAccessFilter{})
	if err != nil || len(emptyCounts) != 0 || len(fakeDB.Queries) != queriesBeforeEmpty {
		t.Fatalf("empty grant DecisionCountsByDomain = (%+v, %v) queries=%d->%d",
			emptyCounts, err, queriesBeforeEmpty, len(fakeDB.Queries))
	}

	counts, err := store.DecisionCountsByDomain(context.Background(), "aws_resource_relationship", querycontract.RepositoryAccessFilter{AllScopes: true})
	if err != nil || counts["admitted"] != 7 || counts["rejected"] != 2 {
		t.Fatalf("DecisionCountsByDomain(all) = (%+v, %v)", counts, err)
	}

	scopedCounts, err := store.DecisionCountsByDomain(context.Background(), "aws_resource_relationship", querycontract.RepositoryAccessFilter{
		AllowedScopeIDs:      []string{"scope-a"},
		AllowedRepositoryIDs: []string{"org/repo-a"},
	})
	if err != nil || scopedCounts["admitted"] != 3 {
		t.Fatalf("DecisionCountsByDomain(scoped) = (%+v, %v)", scopedCounts, err)
	}
	lastQuery := fakeDB.Queries[len(fakeDB.Queries)-1]
	if !strings.Contains(lastQuery.Query, "s.scope_kind = 'repository' AND s.source_key = ANY($3::text[])") ||
		!strings.Contains(lastQuery.Query, "d.scope_id = ANY($4::text[])") {
		t.Fatalf("scoped decision counts query missing repository+scope filter: %s", lastQuery.Query)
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

	t.Run("overlays base generation rows and drops replaced, deleted, and tombstoned base facts", func(t *testing.T) {
		deltaRepoPayload := []byte(`{"delta_generation":true,"path":"/repo","delta_relative_paths":["changed.go"],"delta_deleted_relative_paths":["deleted.go"]}`)
		fakeDB := &fake.ExecQueryer{
			QueryResponses: []fake.Rows{
				// activeInputFactsSQL
				{Data: [][]any{{
					"f-delta-changed", "file", "scope-a", "gen-delta",
					[]byte(`{"relative_path":"changed.go","revision":"v2"}`),
					now.Add(time.Minute), false, "k-changed-v2",
				}}},
				// deltaActiveScopesSQL
				{Data: [][]any{{"scope-a", "gen-delta", "sha-base"}}},
				// deltaBaseGenerationSQL
				{Data: [][]any{{"scope-a", "gen-base"}}},
				// generationFactsSQL (base full generation)
				{Data: [][]any{
					{
						"f-base-keep", "file", "scope-a", "gen-base",
						[]byte(`{"relative_path":"keep.go","revision":"v1"}`),
						now, false, "k-keep",
					},
					{
						"f-base-changed", "file", "scope-a", "gen-base",
						[]byte(`{"relative_path":"changed.go","revision":"v1"}`),
						now, false, "k-changed-v1",
					},
					{
						"f-base-deleted", "file", "scope-a", "gen-base",
						[]byte(`{"relative_path":"deleted.go","revision":"v1"}`),
						now, false, "k-deleted",
					},
					{
						"f-base-tombstoned", "file", "scope-a", "gen-base",
						[]byte(`{"relative_path":"tomb.go","revision":"v1"}`),
						now, false, "k-tomb",
					},
				}},
				// deltaScopeMarkerFactsSQL (complete delta markers + tombstones + replacements)
				{Data: [][]any{
					{
						"f-repo", "repository", "scope-a", "gen-delta",
						deltaRepoPayload,
						now.Add(time.Minute), false, "repo-key",
					},
					{
						"f-delta-changed", "file", "scope-a", "gen-delta",
						[]byte(`{"relative_path":"changed.go","revision":"v2"}`),
						now.Add(time.Minute), false, "k-changed-v2",
					},
					{
						"f-delta-tomb", "file", "scope-a", "gen-delta",
						[]byte(`{"relative_path":"tomb.go"}`),
						now.Add(time.Minute), true, "k-tomb",
					},
				}},
			},
		}
		store := pgrulepack.NewStore(fakeDB)
		facts, truncated, err := store.LoadInputFactsReadOnly(context.Background(), queryrulepack.FactSnapshotRequest{
			FactKinds: []string{"file"},
			Access:    querycontract.RepositoryAccessFilter{AllScopes: true},
			MaxFacts:  10,
		})
		if err != nil {
			t.Fatalf("LoadInputFactsReadOnly(delta) error = %v", err)
		}
		if truncated || len(facts) != 2 {
			t.Fatalf("expected 2 merged facts (base keep + delta changed), got len=%d truncated=%v facts=%+v", len(facts), truncated, facts)
		}
		if facts[0].ID != "f-base-keep" || facts[1].ID != "f-delta-changed" {
			t.Fatalf("unexpected overlaid fact IDs: got [%s, %s], want [f-base-keep, f-delta-changed]", facts[0].ID, facts[1].ID)
		}
		// Assert SQL guards: activated_at IS NOT NULL and NULLIF(TRIM(...)) on delta base commit.
		if !strings.Contains(fakeDB.Queries[1].Query, "NULLIF(TRIM(g.delta_union_base_commit_sha)") {
			t.Fatalf("deltaActiveScopesSQL missing NULLIF(TRIM(...)): %s", fakeDB.Queries[1].Query)
		}
		if !strings.Contains(fakeDB.Queries[2].Query, "g.activated_at IS NOT NULL") || strings.Contains(fakeDB.Queries[2].Query, "g.status = 'active'") {
			t.Fatalf("deltaBaseGenerationSQL must check activated_at IS NOT NULL instead of status='active': %s", fakeDB.Queries[2].Query)
		}
		if !strings.Contains(fakeDB.Queries[3].Query, "f.domain_family = ANY($1)") {
			t.Fatalf("generationFactsPartitionedSQL missing domain_family predicate: %s", fakeDB.Queries[3].Query)
		}
		if families, ok := fakeDB.Queries[3].Args[0].([]string); !ok || !slices.Equal(families, []string{"code"}) {
			t.Fatalf("generationFactsPartitionedSQL domain_family arg = %#v, want []string{\"code\"}", fakeDB.Queries[3].Args[0])
		}
		if !strings.Contains(fakeDB.Queries[4].Query, "'repositoryFact'") || !strings.Contains(fakeDB.Queries[4].Query, "f.stable_fact_key = ANY($3::text[])") {
			t.Fatalf("deltaScopeMarkerFactsSQL must bound reads by stable_fact_key and accept repositoryFact: %s", fakeDB.Queries[4].Query)
		}
		if len(fakeDB.Queries[4].Args) == 0 || fakeDB.Queries[4].Args[0] != pgx.QueryExecModeCacheDescribe {
			t.Fatalf("deltaScopeMarkerFactsSQL must pass pgx.QueryExecModeCacheDescribe as leading arg, got %v", fakeDB.Queries[4].Args)
		}
	})

	t.Run("delta base truncation propagates facts_truncated even when overlay drops rows", func(t *testing.T) {
		deltaRepoPayload := []byte(`{"delta_generation":true,"path":"/repo","delta_deleted_relative_paths":["deleted.go"]}`)
		fakeDB := &fake.ExecQueryer{
			QueryResponses: []fake.Rows{
				// activeInputFactsSQL (empty for requested kind)
				{Data: nil},
				// deltaActiveScopesSQL
				{Data: [][]any{{"scope-a", "gen-delta", "sha-base"}}},
				// deltaBaseGenerationSQL
				{Data: [][]any{{"scope-a", "gen-base"}}},
				// generationFactsSQL returns maxFacts+1 (=2) base rows, one of which is deleted in delta
				{Data: [][]any{
					{"f-base-1", "file", "scope-a", "gen-base", []byte(`{"relative_path":"keep.go"}`), now, false, "k-keep"},
					{"f-base-2", "file", "scope-a", "gen-base", []byte(`{"relative_path":"deleted.go"}`), now, false, "k-del"},
				}},
				// deltaScopeMarkerFactsSQL
				{Data: [][]any{
					{"f-repo", "repositoryFact", "scope-a", "gen-delta", deltaRepoPayload, now.Add(time.Minute), false, "repo-key"},
				}},
			},
		}
		store := pgrulepack.NewStore(fakeDB)
		facts, truncated, err := store.LoadInputFactsReadOnly(context.Background(), queryrulepack.FactSnapshotRequest{
			FactKinds: []string{"file"},
			Access:    querycontract.RepositoryAccessFilter{AllowedRepositoryIDs: []string{"org/repo-a"}},
			MaxFacts:  1,
		})
		if err != nil {
			t.Fatalf("LoadInputFactsReadOnly(truncated delta) error = %v", err)
		}
		if len(facts) != 1 || !truncated {
			t.Fatalf("expected 1 overlaid fact with truncated=true (base hit fetchLimit), got len=%d truncated=%v", len(facts), truncated)
		}
		if !strings.Contains(fakeDB.Queries[0].Query, "f.domain_family = ANY($1)") ||
			!strings.Contains(fakeDB.Queries[0].Query, "s.scope_kind = 'repository' AND s.source_key = ANY($5::text[])") {
			t.Fatalf("activeInputFactsPartitionedSQL missing domain_family or repository source_key predicate: %s", fakeDB.Queries[0].Query)
		}
	})

	t.Run("malformed fact_records JSON payload fails closed naming fact_id", func(t *testing.T) {
		fakeDB := &fake.ExecQueryer{
			QueryResponses: []fake.Rows{
				{Data: [][]any{{
					"f-corrupt-42", "aws_ec2_instance", "scope-a", "gen-1",
					[]byte(`{"arn": invalid-json`),
					now, false, "k-bad",
				}}},
			},
		}
		store := pgrulepack.NewStore(fakeDB)
		_, _, err := store.LoadInputFactsReadOnly(context.Background(), queryrulepack.FactSnapshotRequest{
			FactKinds: []string{"aws_ec2_instance"},
			Access:    querycontract.RepositoryAccessFilter{AllScopes: true},
			MaxFacts:  10,
		})
		if err == nil || !strings.Contains(err.Error(), "f-corrupt-42") {
			t.Fatalf("expected error naming fact_id f-corrupt-42, got %v", err)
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
