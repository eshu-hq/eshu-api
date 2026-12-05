// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

type tripwireTransport struct{}

func (tripwireTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, errors.New("unexpected network egress to " + r.URL.String())
}

type noopDriverConn struct{}

func (noopDriverConn) Connect(context.Context) (driver.Conn, error) { return noopDriverConn{}, nil }
func (noopDriverConn) Driver() driver.Driver                        { return nil }
func (noopDriverConn) Prepare(string) (driver.Stmt, error)          { return nil, errors.New("unused") }
func (noopDriverConn) Close() error                                 { return nil }
func (noopDriverConn) Begin() (driver.Tx, error)                    { return noopDriverConn{}, nil }
func (noopDriverConn) Commit() error                                { return nil }
func (noopDriverConn) Rollback() error                              { return nil }
func (noopDriverConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return noopEmptyRows{}, nil
}

type noopEmptyRows struct{}

func (noopEmptyRows) Columns() []string         { return nil }
func (noopEmptyRows) Close() error              { return nil }
func (noopEmptyRows) Next([]driver.Value) error { return io.EOF }

func TestSemanticSearchParityWithCoreServeMux(t *testing.T) {
	db := sql.OpenDB(noopDriverConn{})
	defer func() { _ = db.Close() }()

	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Logger:                    slog.New(slog.NewJSONHandler(io.Discard, nil)),
		Profile:                   coreserve.QueryProfile("production"),
		Getenv: func(k string) string {
			if k == "ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER" {
				return "local_hash"
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}

	core := httptest.NewServer(mux)
	defer core.Close()

	fwd := NewServer(core.URL, skeletonTestKey).WithSemanticSearchCompute(false)
	local := NewServer("http://core.invalid", skeletonTestKey).
		WithSemanticSearchCompute(true).
		WithSemanticSearchDBReady(true).
		WithSemanticSearchLibrary(mux)
	counter := InstallCoreCallCounter(local)

	fwdH := fwd.Handler(DefaultV0Sunset)
	localH := local.Handler(DefaultV0Sunset)

	paths := []string{semanticSearchPath, semanticSearchPath + "/"}
	bodies := []string{
		`{"query":"auth","mode":"keyword"}`,
		`{"query":"auth","mode":"semantic"}`,
		`{"query":"auth","mode":"hybrid"}`,
	}
	accepts := []string{"application/json", EnvelopeMIME}

	for _, path := range paths {
		for _, body := range bodies {
			for _, accept := range accepts {
				reqRef := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
				reqRef.Header.Set("Authorization", "Bearer "+skeletonTestKey)
				reqRef.Header.Set("Accept", accept)
				recRef := httptest.NewRecorder()
				mux.ServeHTTP(recRef, reqRef)

				reqFwd := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
				reqFwd.Header.Set("Authorization", "Bearer "+skeletonTestKey)
				reqFwd.Header.Set("Accept", accept)
				recFwd := httptest.NewRecorder()
				fwdH.ServeHTTP(recFwd, reqFwd)

				reqLoc := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
				reqLoc.Header.Set("Authorization", "Bearer "+skeletonTestKey)
				reqLoc.Header.Set("Accept", accept)
				recLoc := httptest.NewRecorder()
				prevTransport := http.DefaultTransport
				http.DefaultTransport = tripwireTransport{}
				localH.ServeHTTP(recLoc, reqLoc)
				http.DefaultTransport = prevTransport

				if recLoc.Code != recRef.Code || recLoc.Code != recFwd.Code {
					t.Fatalf("path=%s body=%s accept=%s status local=%d ref=%d fwd=%d", path, body, accept, recLoc.Code, recRef.Code, recFwd.Code)
				}
				if path == semanticSearchPath+"/" && recLoc.Code != http.StatusNotFound {
					t.Fatalf("path=%s status=%d; want 404 matching coreserve exact-path mount", path, recLoc.Code)
				}
				if !bytes.Equal(recLoc.Body.Bytes(), recRef.Body.Bytes()) {
					t.Fatalf("local vs ref body mismatch for %s / %s / %s:\nlocal: %s\nref:   %s",
						path, body, accept, recLoc.Body.String(), recRef.Body.String())
				}
				if !bytes.Equal(recLoc.Body.Bytes(), recFwd.Body.Bytes()) {
					t.Fatalf("local vs fwd body mismatch for %s / %s / %s:\nlocal: %s\nfwd:   %s",
						path, body, accept, recLoc.Body.String(), recFwd.Body.String())
				}
				if got, want := recLoc.Header().Get("Content-Type"), recRef.Header().Get("Content-Type"); got != want {
					t.Fatalf("Content-Type local=%q ref=%q", got, want)
				}
			}
		}
	}
	counter.AssertZero(t, "local parity run")
}
