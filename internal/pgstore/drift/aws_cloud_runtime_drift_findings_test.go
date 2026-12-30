// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package drift

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

type recordedAWSDriftQuery struct {
	query string
	args  []any
}

type fakeAWSDriftRows struct {
	rows [][]any
	idx  int
}

func (r *fakeAWSDriftRows) Next() bool {
	if r.idx >= len(r.rows) {
		return false
	}
	r.idx++
	return true
}

func (r *fakeAWSDriftRows) Scan(dest ...any) error {
	row := r.rows[r.idx-1]
	for i := range dest {
		switch dst := dest[i].(type) {
		case *string:
			*dst = row[i].(string)
		case *time.Time:
			*dst = row[i].(time.Time)
		case *[]byte:
			*dst = row[i].([]byte)
		case *int:
			*dst = row[i].(int)
		}
	}
	return nil
}

func (*fakeAWSDriftRows) Err() error   { return nil }
func (*fakeAWSDriftRows) Close() error { return nil }

type recordingAWSDriftQueryer struct {
	queries []recordedAWSDriftQuery
	rows    [][]any
}

func (q *recordingAWSDriftQueryer) QueryContext(_ context.Context, query string, args ...any) (db.Rows, error) {
	q.queries = append(q.queries, recordedAWSDriftQuery{
		query: query,
		args:  append([]any(nil), args...),
	})
	return &fakeAWSDriftRows{rows: q.rows}, nil
}

func TestListActiveFindingsUpToUsesSingleBoundedSnapshotQuery(t *testing.T) {
	t.Parallel()

	payload, err := json.Marshal(awsCloudRuntimeDriftFindingPayload{
		ARN:              "arn:aws:s3:::bucket-1",
		FindingKind:      "unmanaged_cloud_resource",
		ManagementStatus: "cloud_only",
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	queryer := &recordingAWSDriftQueryer{
		rows: [][]any{{
			"fact-1",
			"aws:123456789012:us-east-1:s3",
			"gen-1",
			"aws",
			time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC),
			payload,
		}},
	}
	store := NewAWSCloudRuntimeDriftFindingReader(queryer)

	got, err := store.ListActiveFindingsUpTo(context.Background(), AWSCloudRuntimeDriftFindingFilter{
		AccountID: "123456789012",
		Limit:     10,
		Offset:    500,
	}, 10001)
	if err != nil {
		t.Fatalf("ListActiveFindingsUpTo: %v", err)
	}
	if len(got) != 1 || got[0].FactID != "fact-1" || got[0].ARN != "arn:aws:s3:::bucket-1" {
		t.Fatalf("unexpected rows: %+v", got)
	}
	if len(queryer.queries) != 1 {
		t.Fatalf("query count = %d, want 1", len(queryer.queries))
	}
	q := queryer.queries[0]
	if !strings.Contains(q.query, "LIMIT $3 OFFSET $4") {
		t.Fatalf("unexpected SQL query:\n%s", q.query)
	}
	if len(q.args) != 4 || q.args[2] != 10001 || q.args[3] != 0 {
		t.Fatalf("query args = %#v, want limit=10001 offset=0", q.args)
	}
}

func TestListActiveFindingsUpToClampsSnapshotLimitAndHonorsScopedEmpty(t *testing.T) {
	t.Parallel()

	queryer := &recordingAWSDriftQueryer{}
	store := NewAWSCloudRuntimeDriftFindingReader(queryer)

	// Scoped caller with no allowed scopes must short-circuit with zero queries.
	rows, err := store.ListActiveFindingsUpTo(context.Background(), AWSCloudRuntimeDriftFindingFilter{
		AccountID: "123456789012",
		Scoped:    true,
	}, 10001)
	if err != nil {
		t.Fatalf("scoped empty error: %v", err)
	}
	if len(rows) != 0 || len(queryer.queries) != 0 {
		t.Fatalf("expected zero rows and zero queries, got rows=%d queries=%d", len(rows), len(queryer.queries))
	}

	// Excessively large maxRows clamps to awsCloudRuntimeDriftFindingMaxSnapshotLimit.
	if _, err := store.ListActiveFindingsUpTo(context.Background(), AWSCloudRuntimeDriftFindingFilter{
		AccountID: "123456789012",
	}, 999999); err != nil {
		t.Fatalf("clamped ListActiveFindingsUpTo: %v", err)
	}
	if len(queryer.queries) != 1 {
		t.Fatalf("query count = %d, want 1", len(queryer.queries))
	}
	if got := queryer.queries[0].args[2]; got != awsCloudRuntimeDriftFindingMaxSnapshotLimit {
		t.Fatalf("clamped limit = %v, want %d", got, awsCloudRuntimeDriftFindingMaxSnapshotLimit)
	}

	// Non-positive maxRows falls back to default limit.
	if _, err := store.ListActiveFindingsUpTo(context.Background(), AWSCloudRuntimeDriftFindingFilter{
		AccountID: "123456789012",
	}, 0); err != nil {
		t.Fatalf("default ListActiveFindingsUpTo: %v", err)
	}
	if got := queryer.queries[1].args[2]; got != awsCloudRuntimeDriftFindingDefaultLimit {
		t.Fatalf("default limit = %v, want %d", got, awsCloudRuntimeDriftFindingDefaultLimit)
	}

	// Regular ListActiveFindings still caps at awsCloudRuntimeDriftFindingMaxLimit (500).
	if _, err := store.ListActiveFindings(context.Background(), AWSCloudRuntimeDriftFindingFilter{
		AccountID: "123456789012",
		Limit:     10001,
		Offset:    50,
	}); err != nil {
		t.Fatalf("ListActiveFindings: %v", err)
	}
	if got := queryer.queries[2].args[2]; got != awsCloudRuntimeDriftFindingMaxLimit {
		t.Fatalf("ListActiveFindings limit = %v, want %d", got, awsCloudRuntimeDriftFindingMaxLimit)
	}
	if got := queryer.queries[2].args[3]; got != 50 {
		t.Fatalf("ListActiveFindings offset = %v, want 50", got)
	}
}
