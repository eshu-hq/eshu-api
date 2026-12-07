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
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// codeFlowEnv is a code-flow reader environment with overrides.
func codeFlowEnv(extra map[string]string) func(string) string {
	vars := map[string]string{codeflowread.DSNEnv: readerDSN}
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
	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newCodeFlowReaderRuntime(b, srv, getenv, log)
	calls := &readerProbeCalls{}
	rt.probe = calls.wrap(fixedProbe(compatibleReport, nil))
	opens := &atomic.Int32{}
	open := rt.open
	rt.open = func(cfg codeflowread.Config, opts codeflowread.OpenOptions) (*sql.DB, error) {
		opens.Add(1)
		return open(cfg, opts)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, buf, calls, opens
}

// TestCodeFlowReaderSourceWiresTheHandler pins the wired runtime:
// one memoized build, the CodeFlowReadGrants probe, the pool and
// telemetry closers, and the boot log lines.
func TestCodeFlowReaderSourceWiresTheHandler(t *testing.T) {
	t.Parallel()

	rt, b, logs, calls, opens := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
	handler, missing, err := rt.source()
	if err != nil || len(missing) != 0 || handler == nil {
		t.Fatalf("source = (%v, %v, %v), want a handler", handler, missing, err)
	}
	again, _, _ := rt.source()
	if again != handler || calls.calls.Load() != 1 || opens.Load() != 1 {
		t.Fatalf("second source differs, probes %d, opens %d: want one memoized build", calls.calls.Load(), opens.Load())
	}
	if !reflect.DeepEqual(calls.grants, coreserve.CodeFlowReadGrants()) {
		t.Fatalf("probe grants = %+v, want CodeFlowReadGrants", calls.grants)
	}
	if got := strings.Join(closerNames(b), ","); got != codeFlowReadPoolCloser+","+otelProvidersCloser {
		t.Fatalf("closers = %s, want the pool then the lane-owned telemetry", got)
	}
	for _, want := range []string{
		`"msg":"code-flow reader pool configured","per_replica_conns":2,"primary_line_total":`,
		`"role":"code-flow reader","verdict":"compatible"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, logs.String())
		}
	}
	rec := httptest.NewRecorder()
	rt.srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if got := ackMetric(rec.Body.String(), "eshu_api_db_pool_max_open_connections", `pool="code_flow_read"`); got != 2 {
		t.Fatalf("GET /metrics code_flow_read max_open = %d, want 2", got)
	}
}

// TestCodeFlowReaderSourceWithoutDSNIsMissing pins the missing
// piece: no pool opens, and the handler is the nil-reader mount
// answering core's 503.
func TestCodeFlowReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, _, _, calls, opens := newTestCodeFlowRuntime(t, codeFlowEnv(map[string]string{codeflowread.DSNEnv: ""}))
	handler, missing, err := rt.source()
	if err != nil || handler == nil || len(missing) != 1 || !strings.Contains(missing[0], codeflowread.DSNEnv) {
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
// check so a regression dropping any sibling term from the sum
// flips the verdict: adminwrite 121 + an opened supply-chain
// reader pool of 2 + the code-flow pool's 2 = 125 overflows the 124
// share and the boot refuses — but without the supply-chain term
// the same demand is 123 and wires the lane (the control leg
// below). Two passing prefix checks must not mask the full sum.
func TestCodeFlowReaderBudgetOverflowRefusesBoot(t *testing.T) {
	t.Parallel()

	rt, b, _, _, opens := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
	b.adminMutation = &adminMutationRuntime{perReplicaConns: 121}
	supplyDB := sql.OpenDB(&emptyRowsDB{})
	supplyDB.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = supplyDB.Close() })
	b.supplyChainReader = &supplyChainReaderRuntime{db: supplyDB}
	_, _, err := rt.source()
	want := "auth 0 + adminwrite 121 + delta-union reader 0 + collector-failure reader 0 + supply-chain reader 2 + supply-chain suppression writer 0 + code-flow reader 2"
	if err == nil || !strings.Contains(err.Error(), want) || opens.Load() != 0 {
		t.Fatalf("source err = %v (opens %d), want the joint budget refusal naming %q before any open", err, opens.Load(), want)
	}

	// Control: the identical demand minus the supply-chain term
	// (121 + 2 = 123 of 124) wires the lane, proving the supply term
	// is what tips the refusal above.
	rt2, b2, _, _, opens2 := newTestCodeFlowRuntime(t, codeFlowEnv(nil))
	b2.adminMutation = &adminMutationRuntime{perReplicaConns: 121}
	handler, missing, err := rt2.source()
	if err != nil || len(missing) != 0 || handler == nil || opens2.Load() != 1 {
		t.Fatalf("control source = (%v, %v, %v) opens %d, want 121 + 2 = 123 to wire the lane", handler, missing, err, opens2.Load())
	}
}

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

	for _, tc := range []struct {
		name   string
		grants []coreserve.AdminMutationGrant
	}{
		{name: "CodeFlowReadGrants", grants: coreserve.CodeFlowReadGrants()},
		{name: "CodeContentReadGrants", grants: coreserve.CodeContentReadGrants()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := coreserve.ProbeAdminMutationSchema(context.Background(), db, tc.grants)
			if errors.Is(err, coreserve.ErrAdminMutationSchemaProbeInput) {
				t.Fatalf("ProbeAdminMutationSchema(%s) refused input: %v", tc.name, err)
			}
			if !errors.Is(err, dialErr) {
				t.Fatalf("ProbeAdminMutationSchema(%s) err = %v, want dial error %v", tc.name, err, dialErr)
			}
		})
	}

	t.Run("unshaped grant fails before dial", func(t *testing.T) {
		t.Parallel()
		unshaped := []coreserve.AdminMutationGrant{{
			Kind:      coreserve.AdminMutationObjectTable,
			Schema:    "public",
			Table:     "no_such_probe_table",
			Privilege: coreserve.AdminMutationPrivilegeSelect,
			Columns:   []string{"id"},
		}}
		_, err := coreserve.ProbeAdminMutationSchema(context.Background(), db, unshaped)
		if !errors.Is(err, coreserve.ErrAdminMutationSchemaProbeInput) {
			t.Fatalf("ProbeAdminMutationSchema(unshaped) err = %v, want ErrAdminMutationSchemaProbeInput", err)
		}
		if errors.Is(err, dialErr) {
			t.Fatalf("ProbeAdminMutationSchema(unshaped) reached dialer: %v", err)
		}
	})
}
