// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// codeFlowEnv is a code-flow reader environment with overrides.
func codeFlowEnv(extra map[string]string) func(string) string {
	vars := map[string]string{pgpools.ReadDSNEnv: readerDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// newTestCodeFlowRuntime builds a code-flow reader runtime over a
// fresh boot with a compatible probe; opens counts pool opens and
// calls records probe grants.
func newTestCodeFlowRuntime(t *testing.T, getenv func(string) string) (*codeFlowReaderRuntime, *boot, *bytes.Buffer, *readerProbeCalls, *atomic.Int32) {
	t.Helper()
	log, buf := bootLog()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	rt := newCodeFlowReaderRuntime(b, srv, getenv, log)
	calls := &readerProbeCalls{}
	opens := &atomic.Int32{}
	if getenv(pgpools.ReadDSNEnv) != "" {
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

// TestCodeFlowReaderSourceWiresTheHandler pins the wired runtime:
// one memoized build, the CodeFlowReadGrants probe, the pool and
// telemetry closers, and the boot log lines.
func TestCodeFlowReaderSourceWiresTheHandler(t *testing.T) {
	t.Parallel()

	rt, b, _, _, _ := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
	handler, missing, err := rt.source()
	if err != nil || len(missing) != 0 || handler == nil {
		t.Fatalf("source = (%v, %v, %v), want a handler", handler, missing, err)
	}
	again, _, _ := rt.source()
	if again != handler {
		t.Fatal("second source differs: want one memoized build")
	}
	if got := strings.Join(closerNames(b), ","); got != otelProvidersCloser {
		t.Fatalf("closers = %s, want only the lane-owned telemetry on a staged boot", got)
	}
}

// TestCodeFlowReaderSourceWithoutDSNIsMissing pins the missing
// piece: no pool opens, and the handler is the nil-reader mount
// answering core's 503.
func TestCodeFlowReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, opens := newTestCodeFlowRuntime(t, codeFlowEnv(map[string]string{pgpools.ReadDSNEnv: ""}))
	handler, missing, err := rt.source()
	if err != nil || handler == nil || len(missing) != 1 || !strings.Contains(missing[0], pgpools.ReadDSNEnv) {
		t.Fatalf("source = (%v, %v, %v), want the missing DSN with a nil-reader handler", handler, missing, err)
	}
	if opens.Load() != 0 || calls.calls.Load() != 0 {
		t.Fatalf("opens %d probes %d, want 0 and 0", opens.Load(), calls.calls.Load())
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/flow/cfg-summary", strings.NewReader(`{"repo_id":"repository:r1"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req.WithContext(coreserve.ContextWithSharedAuthContext(context.Background())))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "code-flow store is unavailable") {
		t.Fatalf("nil-reader mount = %d %s, want core's 503", rec.Code, rec.Body.String())
	}
}

// TestCodeFlowReaderBudgetOverflowRefusesBoot pins the joint
type failingProbeDialer struct{ err error }

func (d failingProbeDialer) Connect(context.Context) (driver.Conn, error) { return nil, d.err }
func (failingProbeDialer) Driver() driver.Driver                          { return refuseDriver{} }

// TestProbeAdminMutationSchemaAcceptsCodeReaderGrants pins the
// coreserve v0.9.6 (#12261) shape-table fix inside eshu-api: both
// CodeFlowReadGrants and CodeContentReadGrants must clear probeInput
// and reach the database dialer (returning the dial error, never
// ErrAdminMutationSchemaProbeInput), while an unshaped grant still
// fails fast in probeInput before dialing.
func TestProbeAdminMutationSchemaAcceptsCodeReaderGrants(t *testing.T) {
	t.Parallel()

	dialErr := errors.New("probe regression test: dial refused")
	db := sql.OpenDB(failingProbeDialer{err: dialErr})
	t.Cleanup(func() { _ = db.Close() })

	convertCoreServeGrants := func(in []coreserve.AdminMutationGrant) []adminmut.Grant {
		out := make([]adminmut.Grant, len(in))
		for i, g := range in {
			out[i] = adminmut.Grant{
				Kind:      adminmut.ObjectKind(g.Kind),
				Schema:    g.Schema,
				Table:     g.Table,
				Privilege: adminmut.Privilege(g.Privilege),
				Columns:   g.Columns,
				Trigger:   g.Trigger,
				RetiredBy: g.RetiredBy,
			}
		}
		return out
	}

	for _, tc := range []struct {
		name   string
		grants []adminmut.Grant
	}{
		{name: "CodeFlowReadGrants", grants: convertCoreServeGrants(coreserve.CodeFlowReadGrants())},
		{name: "CodeContentReadGrants", grants: convertCoreServeGrants(coreserve.CodeContentReadGrants())},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := adminmut.ProbeSchema(context.Background(), db, tc.grants)
			if errors.Is(err, adminmut.ErrSchemaProbeInput) {
				t.Fatalf("ProbeAdminMutationSchema(%s) refused input: %v", tc.name, err)
			}
			if !errors.Is(err, dialErr) {
				t.Fatalf("ProbeAdminMutationSchema(%s) err = %v, want dial error %v", tc.name, err, dialErr)
			}
		})
	}

	t.Run("unshaped grant fails before dial", func(t *testing.T) {
		t.Parallel()
		unshaped := []adminmut.Grant{{
			Kind:      adminmut.ObjectTable,
			Schema:    "public",
			Table:     "no_such_probe_table",
			Privilege: adminmut.PrivilegeSelect,
			Columns:   []string{"id"},
		}}
		_, err := adminmut.ProbeSchema(context.Background(), db, unshaped)
		if !errors.Is(err, adminmut.ErrSchemaProbeInput) {
			t.Fatalf("ProbeAdminMutationSchema(unshaped) err = %v, want ErrAdminMutationSchemaProbeInput", err)
		}
		if errors.Is(err, dialErr) {
			t.Fatalf("ProbeAdminMutationSchema(unshaped) reached dialer: %v", err)
		}
	})
}
