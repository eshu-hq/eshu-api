// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

type fakeGraphReadSession struct {
	rows      []map[string]any
	err       error
	closed    bool
	runCalls  int
	lastQuery string
}

func (s *fakeGraphReadSession) Run(_ context.Context, cypher string, _ map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.runCalls++
	s.lastQuery = cypher
	if s.err != nil {
		return nil, s.err
	}
	return s.rows, nil
}

func (s *fakeGraphReadSession) Close(_ context.Context) error {
	s.closed = true
	return nil
}

type fakeGraphSessionFactory struct {
	session graphread.Session
	closed  bool
}

func (f *fakeGraphSessionFactory) NewReadSession(_ context.Context) graphread.Session {
	return f.session
}

func (f *fakeGraphSessionFactory) Close(_ context.Context) error {
	f.closed = true
	return nil
}

type fakeStatementRejectionError struct {
	code string
	msg  string
}

func (e fakeStatementRejectionError) Error() string            { return e.code + ": " + e.msg }
func (e fakeStatementRejectionError) GraphStatusCode() string  { return e.code }
func (e fakeStatementRejectionError) StatementMessage() string { return e.msg }

func TestCodeGraphHandleLifecycleAndValidation(t *testing.T) {
	t.Parallel()

	var nilGraph *CodeGraph
	if nilGraph.Reader() != nil {
		t.Fatal("nil CodeGraph.Reader() must return nil")
	}
	if nilGraph.Backend() != "" || nilGraph.MaxConns() != 0 {
		t.Fatalf("nil getters = (%q, %d), want empty/0", nilGraph.Backend(), nilGraph.MaxConns())
	}
	if err := nilGraph.Close(context.Background()); err != nil {
		t.Fatalf("nil Close error = %v", err)
	}
	if err := nilGraph.Verify(context.Background()); err == nil {
		t.Fatal("nil Verify expected error")
	}

	envOf := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	if _, err := OpenCodeGraph(context.Background(), envOf(map[string]string{"ESHU_GRAPH_BACKEND": "bogus"}), nil, nil); err == nil {
		t.Fatal("expected invalid backend error")
	}
	if _, err := OpenCodeGraph(context.Background(), envOf(map[string]string{
		"ESHU_NEO4J_URI":                      "bolt://127.0.0.1:7687",
		"ESHU_NEO4J_MAX_CONNECTION_POOL_SIZE": "0",
	}), nil, nil); err == nil {
		t.Fatal("expected invalid max pool size error")
	}
	if _, err := OpenCodeGraph(context.Background(), envOf(map[string]string{
		"ESHU_NEO4J_URI":            "bolt://127.0.0.1:7687",
		"ESHU_NEO4J_VERIFY_TIMEOUT": "-1s",
	}), nil, nil); err == nil {
		t.Fatal("expected invalid verify timeout error")
	}

	g, err := OpenCodeGraph(context.Background(), envOf(map[string]string{
		"ESHU_GRAPH_BACKEND":                  "neo4j",
		"ESHU_NEO4J_URI":                      "bolt://127.0.0.1:7687",
		"ESHU_NEO4J_USERNAME":                 "neo4j",
		"ESHU_NEO4J_PASSWORD":                 "secret",
		"ESHU_NEO4J_MAX_CONNECTION_POOL_SIZE": "16",
		"ESHU_NEO4J_VERIFY_TIMEOUT":           "2s",
	}), nil, nil)
	if err != nil {
		t.Fatalf("OpenCodeGraph: %v", err)
	}
	defer func() { _ = g.Close(context.Background()) }()
	if g.Backend() != GraphBackendNeo4j || g.MaxConns() != 16 {
		t.Fatalf("got backend=%q maxConns=%d, want neo4j/16", g.Backend(), g.MaxConns())
	}
	if g.Reader() == nil {
		t.Fatal("Reader() returned nil")
	}

	sess := &fakeGraphReadSession{rows: []map[string]any{{"ok": int64(1)}}}
	fac := &fakeGraphSessionFactory{session: sess}
	custom := &CodeGraph{factory: fac, database: "neo4j", backend: GraphBackendNeo4j, maxConns: 4, verifyTimeout: time.Second}
	if err := custom.Verify(context.Background()); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !sess.closed || sess.lastQuery != "RETURN 1 AS ok" {
		t.Fatalf("Verify session state = (closed=%v, query=%q)", sess.closed, sess.lastQuery)
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := custom.Verify(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Verify err = %v, want context.Canceled", err)
	}
	nilSessGraph := &CodeGraph{factory: &fakeGraphSessionFactory{session: nil}, verifyTimeout: time.Second}
	if err := nilSessGraph.Verify(context.Background()); err == nil {
		t.Fatal("nil session Verify expected error")
	}
	if err := custom.Close(context.Background()); err != nil || !fac.closed {
		t.Fatalf("Close = (%v, closed=%v)", err, fac.closed)
	}
}

func TestNeo4jReaderThroughGraphreadSessionFactory(t *testing.T) {
	t.Parallel()

	sess := &fakeGraphReadSession{rows: []map[string]any{{"id": "repo:1"}}}
	reader := NewNeo4jReader(&fakeGraphSessionFactory{session: sess}, "neo4j")
	if !reader.GraphConfigured() {
		t.Fatal("expected GraphConfigured() == true")
	}
	rows, err := reader.Run(context.Background(), "MATCH (r:Repository) RETURN r.id AS id", nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(rows) != 1 || rows[0]["id"] != "repo:1" {
		t.Fatalf("rows = %#v, want repo:1", rows)
	}
	single, err := reader.RunSingle(context.Background(), "MATCH (r:Repository) RETURN r.id AS id", nil)
	if err != nil || single["id"] != "repo:1" {
		t.Fatalf("RunSingle = (%#v, %v)", single, err)
	}

	rej := fakeStatementRejectionError{
		code: "Neo.ClientError.Statement.SyntaxError",
		msg:  "Invalid input 'secret_token' on line 1",
	}
	errSess := &fakeGraphReadSession{err: rej}
	errReader := NewNeo4jReader(&fakeGraphSessionFactory{session: errSess}, "neo4j")
	_, err = errReader.Run(context.Background(), "MATCH (r:Repository) RETURN r", nil)
	if !errors.Is(err, ErrGraphQueryFailed) {
		t.Fatalf("err = %v, want ErrGraphQueryFailed", err)
	}
	var readErr *graphReadError
	if !errors.As(err, &readErr) {
		t.Fatalf("expected *graphReadError, got %T", err)
	}
	msg, ok := readErr.StatementRejection()
	if !ok || msg == "" {
		t.Fatalf("StatementRejection = (%q, %v), want non-empty redacted message", msg, ok)
	}
	if redactedSpanError(err) == nil {
		t.Fatal("redactedSpanError returned nil")
	}
}

func TestReadGrantManifestsNonEmpty(t *testing.T) {
	t.Parallel()

	if len(CodeFlowReadGrants()) < 4 {
		t.Fatalf("CodeFlowReadGrants len = %d", len(CodeFlowReadGrants()))
	}
	if len(CodeContentReadGrants()) < 15 {
		t.Fatalf("CodeContentReadGrants len = %d", len(CodeContentReadGrants()))
	}
	if len(SecurityFindingsCoverageReadGrants()) < 3 {
		t.Fatalf("SecurityFindingsCoverageReadGrants len = %d", len(SecurityFindingsCoverageReadGrants()))
	}
}
