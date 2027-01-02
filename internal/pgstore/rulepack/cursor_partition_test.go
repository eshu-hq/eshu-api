// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rulepack_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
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
)

// TestStoreListRulePacksClosesCountRowsBeforePageQuery pins the pgx/stdlib
// single-connection transaction invariant: a second QueryContext inside the
// same read-only snapshot transaction fails with driver.ErrBadConn if the first
// cursor has not been closed yet.
func TestStoreListRulePacksClosesCountRowsBeforePageQuery(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	strictDB := &singleCursorSnapshotStore{
		responses: []fake.Rows{
			{Data: [][]any{{1}}},
			{Data: [][]any{{
				"s3_logs_to", "s3_logs_to_materialization", "embedded", "1.0.0",
				"sha256:bbb", "reducer/s3-logs-to", "reducer-cloud-infra",
				"", []byte(`{"edges":[]}`), []byte(`{}`), "active",
				sql.NullTime{Time: now, Valid: true},
				sql.NullTime{Time: now, Valid: true},
				sql.NullTime{},
			}}},
		},
	}

	store := pgrulepack.NewStore(strictDB)
	rows, total, err := store.ListRulePacks(context.Background(), queryrulepack.ListFilter{Limit: 25, Offset: 0})
	if err != nil {
		t.Fatalf("ListRulePacks() on single-cursor snapshot tx failed: %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].Name != "s3_logs_to" {
		t.Fatalf("ListRulePacks() = (%+v, %d), want 1 row s3_logs_to", rows, total)
	}
	if !strictDB.rolledBack {
		t.Fatalf("expected snapshot transaction rollback")
	}
}

func TestStoreLoadInputFactsPartitionPruning(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	t.Run("prunes partitions via domain_family when all fact kinds are registered", func(t *testing.T) {
		fakeDB := &fake.ExecQueryer{
			QueryResponses: []fake.Rows{
				{Data: [][]any{{
					"f-s3", "s3_bucket_posture", "scope-aws", "gen-1",
					[]byte(`{"bucket":"logs"}`), now, false, "k-s3",
				}}},
				{Data: nil},
			},
		}
		store := pgrulepack.NewStore(fakeDB)
		facts, truncated, err := store.LoadInputFactsReadOnly(context.Background(), queryrulepack.FactSnapshotRequest{
			FactKinds: []string{"s3_bucket_posture", "aws_resource", "aws_relationship"},
			Access:    querycontract.RepositoryAccessFilter{AllScopes: true},
			MaxFacts:  50,
		})
		if err != nil || truncated || len(facts) != 1 {
			t.Fatalf("LoadInputFactsReadOnly() = (%d facts, truncated=%v, err=%v)", len(facts), truncated, err)
		}
		q := fakeDB.Queries[0]
		if !strings.Contains(q.Query, "f.domain_family = ANY($1)") {
			t.Fatalf("expected partition-pruned SQL with domain_family predicate, got:\n%s", q.Query)
		}
		families, ok := q.Args[0].([]string)
		if !ok || !slices.Equal(families, []string{"cloud_infra"}) {
			t.Fatalf("domain_family arg = %#v, want []string{\"cloud_infra\"}", q.Args[0])
		}
	})

	t.Run("falls back to unpruned SQL when a custom fact kind is unregistered", func(t *testing.T) {
		fakeDB := &fake.ExecQueryer{
			QueryResponses: []fake.Rows{
				{Data: [][]any{{
					"f-custom", "community.custom_signal", "scope-1", "gen-1",
					[]byte(`{"ok":true}`), now, false, "k-custom",
				}}},
				{Data: nil},
			},
		}
		store := pgrulepack.NewStore(fakeDB)
		facts, truncated, err := store.LoadInputFactsReadOnly(context.Background(), queryrulepack.FactSnapshotRequest{
			FactKinds: []string{"s3_bucket_posture", "community.custom_signal"},
			Access:    querycontract.RepositoryAccessFilter{AllScopes: true},
			MaxFacts:  50,
		})
		if err != nil || truncated || len(facts) != 1 {
			t.Fatalf("LoadInputFactsReadOnly(custom) = (%d facts, truncated=%v, err=%v)", len(facts), truncated, err)
		}
		if strings.Contains(fakeDB.Queries[0].Query, "domain_family") {
			t.Fatalf("expected unpruned fallback SQL for unregistered fact kind, got:\n%s", fakeDB.Queries[0].Query)
		}
	})
}

type singleCursorSnapshotStore struct {
	responses  []fake.Rows
	idx        int
	activeOpen bool
	rolledBack bool
}

func (s *singleCursorSnapshotStore) QueryContext(context.Context, string, ...any) (db.Rows, error) {
	return nil, errors.New("unexpected non-tx QueryContext")
}

func (s *singleCursorSnapshotStore) BeginReadOnlySnapshot(context.Context) (db.ReadTransaction, error) {
	return &singleCursorReadTx{parent: s}, nil
}

type singleCursorReadTx struct {
	parent *singleCursorSnapshotStore
}

func (t *singleCursorReadTx) QueryContext(context.Context, string, ...any) (db.Rows, error) {
	if t.parent.activeOpen {
		return nil, driver.ErrBadConn
	}
	if t.parent.idx >= len(t.parent.responses) {
		return &trackingRows{parent: t.parent, inner: &fake.Rows{}}, nil
	}
	r := t.parent.responses[t.parent.idx]
	t.parent.idx++
	t.parent.activeOpen = true
	return &trackingRows{parent: t.parent, inner: &r}, nil
}

func (t *singleCursorReadTx) QueryRowContext(context.Context, string, ...any) db.Row { return nil }
func (t *singleCursorReadTx) Commit() error                                          { return nil }
func (t *singleCursorReadTx) Rollback() error {
	t.parent.rolledBack = true
	return nil
}

type trackingRows struct {
	parent *singleCursorSnapshotStore
	inner  *fake.Rows
}

func (r *trackingRows) Next() bool             { return r.inner.Next() }
func (r *trackingRows) Scan(dest ...any) error { return r.inner.Scan(dest...) }
func (r *trackingRows) Err() error             { return r.inner.Err() }
func (r *trackingRows) Close() error {
	r.parent.activeOpen = false
	return r.inner.Close()
}
