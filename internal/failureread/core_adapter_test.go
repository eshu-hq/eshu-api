// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package failureread

import (
	"context"
	"errors"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

type directStoreStub struct{}

func (*directStoreStub) ListTerminalFailures(context.Context, apilibadmin.TerminalFailureListFilter) (apilibadmin.TerminalFailureListPage, error) {
	return apilibadmin.TerminalFailureListPage{NextCursor: "direct"}, nil
}

func (*directStoreStub) ListTerminalFailureAcks(context.Context, apilibadmin.TerminalFailureAckListFilter) ([]apilibadmin.TerminalFailureAckRecord, error) {
	return []apilibadmin.TerminalFailureAckRecord{{ScopeID: "direct"}}, nil
}

type foreignFilter struct {
	CollectorKind string
	InstanceID    string
	Limit         int
	Cursor        string
}

type foreignItem struct {
	ScopeID          string
	FailureClass     string
	FailureOperation string
	FailedAt         time.Time
	WorkItemID       string
	Acknowledged     bool
	AcknowledgedAt   time.Time
}

type foreignPage struct {
	Items      []foreignItem
	Truncated  bool
	NextCursor string
}

type foreignAckFilter struct {
	CollectorKind string
	InstanceID    string
	ScopeID       string
	Limit         int
	Offset        int
}

type foreignAckRecord struct {
	CollectorKind  string
	InstanceID     string
	ScopeID        string
	FailureClass   string
	FailureAt      time.Time
	WorkItemID     string
	Reason         string
	ActorClass     string
	CorrelationID  string
	AcknowledgedAt time.Time
}

type foreignStoreStub struct {
	page    foreignPage
	acks    []foreignAckRecord
	listErr error
	acksErr error
	gotCtx  bool
}

func (f *foreignStoreStub) ListTerminalFailures(ctx context.Context, _ foreignFilter) (foreignPage, error) {
	f.gotCtx = ctx != nil
	return f.page, f.listErr
}

func (f *foreignStoreStub) ListTerminalFailureAcks(ctx context.Context, _ foreignAckFilter) ([]foreignAckRecord, error) {
	f.gotCtx = ctx != nil
	return f.acks, f.acksErr
}

type badSigA struct{}

func (*badSigA) ListTerminalFailures() {}
func (*badSigA) ListTerminalFailureAcks(context.Context, foreignAckFilter) ([]foreignAckRecord, error) {
	return nil, nil
}

type badSigB struct{}

func (*badSigB) ListTerminalFailures(context.Context, foreignFilter) (foreignPage, error) {
	return foreignPage{}, nil
}
func (*badSigB) ListTerminalFailureAcks() {}

type badFilterSig struct{}

func (*badFilterSig) ListTerminalFailures(context.Context, string) (foreignPage, error) {
	return foreignPage{}, nil
}

func (*badFilterSig) ListTerminalFailureAcks(context.Context, foreignAckFilter) ([]foreignAckRecord, error) {
	return nil, nil
}

type badAckFilterSig struct{}

func (*badAckFilterSig) ListTerminalFailures(context.Context, foreignFilter) (foreignPage, error) {
	return foreignPage{}, nil
}

func (*badAckFilterSig) ListTerminalFailureAcks(context.Context, string) ([]foreignAckRecord, error) {
	return nil, nil
}

type badPageOutSig struct{}

func (*badPageOutSig) ListTerminalFailures(context.Context, foreignFilter) (int, error) {
	return 0, nil
}

func (*badPageOutSig) ListTerminalFailureAcks(context.Context, foreignAckFilter) ([]foreignAckRecord, error) {
	return nil, nil
}

type badItemsOutSig struct{}

func (*badItemsOutSig) ListTerminalFailures(context.Context, foreignFilter) (struct{ Items []int }, error) {
	return struct{ Items []int }{}, nil
}

func (*badItemsOutSig) ListTerminalFailureAcks(context.Context, foreignAckFilter) ([]foreignAckRecord, error) {
	return nil, nil
}

type missingTruncatedPage struct {
	Items      []foreignItem
	NextCursor string
}

type badMissingTruncatedSig struct{}

func (*badMissingTruncatedSig) ListTerminalFailures(context.Context, foreignFilter) (missingTruncatedPage, error) {
	return missingTruncatedPage{}, nil
}

func (*badMissingTruncatedSig) ListTerminalFailureAcks(context.Context, foreignAckFilter) ([]foreignAckRecord, error) {
	return nil, nil
}

type wrongTruncatedKindPage struct {
	Items      []foreignItem
	Truncated  string
	NextCursor string
}

type badWrongTruncatedKindSig struct{}

func (*badWrongTruncatedKindSig) ListTerminalFailures(context.Context, foreignFilter) (wrongTruncatedKindPage, error) {
	return wrongTruncatedKindPage{}, nil
}

func (*badWrongTruncatedKindSig) ListTerminalFailureAcks(context.Context, foreignAckFilter) ([]foreignAckRecord, error) {
	return nil, nil
}

type missingNextCursorPage struct {
	Items     []foreignItem
	Truncated bool
}

type badMissingNextCursorSig struct{}

func (*badMissingNextCursorSig) ListTerminalFailures(context.Context, foreignFilter) (missingNextCursorPage, error) {
	return missingNextCursorPage{}, nil
}

func (*badMissingNextCursorSig) ListTerminalFailureAcks(context.Context, foreignAckFilter) ([]foreignAckRecord, error) {
	return nil, nil
}

type wrongNextCursorKindPage struct {
	Items      []foreignItem
	Truncated  bool
	NextCursor int
}

type badWrongNextCursorKindSig struct{}

func (*badWrongNextCursorKindSig) ListTerminalFailures(context.Context, foreignFilter) (wrongNextCursorKindPage, error) {
	return wrongNextCursorKindPage{}, nil
}

func (*badWrongNextCursorKindSig) ListTerminalFailureAcks(context.Context, foreignAckFilter) ([]foreignAckRecord, error) {
	return nil, nil
}

type embeddedPageFields struct {
	Items      []foreignItem
	Truncated  bool
	NextCursor string
}

type embeddedPtrPage struct {
	*embeddedPageFields
}

type badEmbeddedPageSig struct{}

func (*badEmbeddedPageSig) ListTerminalFailures(context.Context, foreignFilter) (embeddedPtrPage, error) {
	return embeddedPtrPage{}, nil
}

func (*badEmbeddedPageSig) ListTerminalFailureAcks(context.Context, foreignAckFilter) ([]foreignAckRecord, error) {
	return nil, nil
}

type badAckOutSig struct{}

func (*badAckOutSig) ListTerminalFailures(context.Context, foreignFilter) (foreignPage, error) {
	return foreignPage{}, nil
}

func (*badAckOutSig) ListTerminalFailureAcks(context.Context, foreignAckFilter) ([]int, error) {
	return nil, nil
}

func TestAdaptCoreReader(t *testing.T) {
	t.Parallel()

	var nilDirect *directStoreStub
	var nilForeign *foreignStoreStub
	for name, bad := range map[string]any{
		"nil":                     nil,
		"nil direct":              nilDirect,
		"nil foreign":             nilForeign,
		"no methods":              struct{}{},
		"bad list sig":            &badSigA{},
		"bad acks sig":            &badSigB{},
		"bad filter":              &badFilterSig{},
		"bad ack filter":          &badAckFilterSig{},
		"bad page out":            &badPageOutSig{},
		"bad items out":           &badItemsOutSig{},
		"missing truncated":       &badMissingTruncatedSig{},
		"wrong truncated kind":    &badWrongTruncatedKindSig{},
		"missing next cursor":     &badMissingNextCursorSig{},
		"wrong next cursor kind":  &badWrongNextCursorKindSig{},
		"embedded pointer fields": &badEmbeddedPageSig{},
		"bad ack out":             &badAckOutSig{},
	} {
		if got := AdaptCoreReader(bad); got != nil {
			t.Errorf("%s: AdaptCoreReader = %T, want nil", name, got)
		}
	}

	direct := &directStoreStub{}
	if got := AdaptCoreReader(direct); got != direct {
		t.Fatalf("direct store was wrapped instead of returned as-is")
	}

	boom := errors.New("boom")
	stub := &foreignStoreStub{
		page: foreignPage{
			Items:      []foreignItem{{ScopeID: "s1", FailureClass: "deleted"}},
			Truncated:  true,
			NextCursor: "s1",
		},
		acks: []foreignAckRecord{{ScopeID: "s1", FailureClass: "deleted"}},
	}
	adapted := AdaptCoreReader(stub)
	if adapted == nil {
		t.Fatal("AdaptCoreReader returned nil for valid foreign store")
	}
	// Passing nil context exercises the nil ctxValue branch safely.
	//nolint:staticcheck // intentional nil context test
	page, err := adapted.ListTerminalFailures(nil, apilibadmin.TerminalFailureListFilter{CollectorKind: "jira"})
	if err != nil || !page.Truncated || page.NextCursor != "s1" || len(page.Items) != 1 || page.Items[0].ScopeID != "s1" {
		t.Fatalf("page = (%+v, %v)", page, err)
	}
	recs, err := adapted.ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{})
	if err != nil || len(recs) != 1 || recs[0].ScopeID != "s1" {
		t.Fatalf("recs = (%+v, %v)", recs, err)
	}
	stub.acks = nil
	recs, err = adapted.ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{})
	if err != nil || recs != nil {
		t.Fatalf("empty acks = (%+v, %v)", recs, err)
	}
	stub.listErr = boom
	if _, err := adapted.ListTerminalFailures(context.Background(), apilibadmin.TerminalFailureListFilter{}); !errors.Is(err, boom) {
		t.Fatalf("listErr = %v, want boom", err)
	}
	stub.acksErr = boom
	if _, err := adapted.ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{}); !errors.Is(err, boom) {
		t.Fatalf("acksErr = %v, want boom", err)
	}
}
