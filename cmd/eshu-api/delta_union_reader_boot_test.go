// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
	"github.com/eshu-hq/eshu-api/internal/deltaunionread"
)

// deltaDSN never resolves: the pool never dials at boot.
const deltaDSN = "postgres://delta_role:pw@127.0.0.1:1/eshu?sslmode=disable"

// deltaEnv is a dedicated-reader environment with extra overrides.
func deltaEnv(extra map[string]string) func(string) string {
	vars := map[string]string{deltaunionread.DSNEnv: deltaDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// newTestDeltaRuntime builds a delta reader runtime over a fresh boot;
// opens counts the pool opens.
func newTestDeltaRuntime(t *testing.T, getenv func(string) string) (*deltaUnionReaderRuntime, *boot, *atomic.Int32) {
	t.Helper()
	srv := api.NewServer("http://core.invalid", "key")
	b := &boot{api: srv}
	rt := newDeltaUnionReaderRuntime(b, srv, getenv, slog.New(slog.DiscardHandler))
	opens := &atomic.Int32{}
	open := rt.open
	rt.open = func(cfg deltaunionread.Config) (*pgxpool.Pool, error) {
		opens.Add(1)
		return open(cfg)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, opens
}

func TestDeltaUnionReaderSourceWiresTheStore(t *testing.T) {
	t.Parallel()

	rt, b, opens := newTestDeltaRuntime(t, deltaEnv(nil))
	log, buf := bootLog()
	rt.log = log
	store, conns, missing, err := rt.source()
	if err != nil || len(missing) != 0 || store == nil {
		t.Fatalf("source = (%v, %d, %v, %v), want a store with its ceiling", store, conns, missing, err)
	}
	if conns != deltaunionread.DefaultMaxConns {
		t.Fatalf("conns = %d, want the default %d", conns, deltaunionread.DefaultMaxConns)
	}
	again, connsAgain, _, _ := rt.source()
	if again != store || connsAgain != conns || opens.Load() != 1 {
		t.Fatalf("second source = %p (first %p), opens %d: want one memoized build", again, store, opens.Load())
	}
	if got := b.deltaUnionPerReplicaConns; got != deltaunionread.DefaultMaxConns {
		t.Fatalf("published demand = %d, want %d for the collector joint check", got, deltaunionread.DefaultMaxConns)
	}
	if closers := strings.Join(closerNames(b), ","); closers != deltaUnionReadPoolCloser {
		t.Fatalf("closers = %s, want only the delta pool", closers)
	}
	for _, want := range []string{
		`"msg":"delta-union reader pool configured","per_replica_conns":3,"primary_line_total":`,
	} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("logs lack %s:\n%s", want, buf.String())
		}
	}
}

func TestDeltaUnionReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, b, opens := newTestDeltaRuntime(t, deltaEnv(map[string]string{deltaunionread.DSNEnv: ""}))
	store, conns, missing, err := rt.source()
	if err != nil || store != nil || conns != 0 || len(missing) != 1 || !strings.Contains(missing[0], deltaunionread.DSNEnv) {
		t.Fatalf("source = (%v, %d, %v, %v), want the missing DSN", store, conns, missing, err)
	}
	if opens.Load() != 0 || len(b.closers()) != 0 || b.deltaUnionPerReplicaConns != 0 {
		t.Fatalf("an absent DSN opened %d, recorded %v, published %d", opens.Load(), closerNames(b), b.deltaUnionPerReplicaConns)
	}
}

func TestDeltaUnionReaderSourceRefusals(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		env    map[string]string
		writer int
		want   string
	}{
		"max without dsn":   {map[string]string{deltaunionread.DSNEnv: "", deltaunionread.MaxConnsEnv: "4"}, 0, deltaunionread.MaxConnsEnv},
		"reader over share": {map[string]string{deltaunionread.MaxConnsEnv: "125"}, 0, "auth 0 + adminwrite 0 + delta-union reader 125"},
		"joint over share":  {map[string]string{deltaunionread.MaxConnsEnv: "15"}, 110, "auth 0 + adminwrite 110 + delta-union reader 15"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rt, _, opens := newTestDeltaRuntime(t, deltaEnv(tc.env))
			if tc.writer > 0 {
				rt.b.adminMutation = &adminMutationRuntime{perReplicaConns: tc.writer}
			}
			_, _, _, err := rt.source()
			if err == nil || !strings.Contains(err.Error(), tc.want) || opens.Load() != 0 {
				t.Fatalf("err = %v (opens %d), want a refusal naming %q before any open", err, opens.Load(), tc.want)
			}
		})
	}
}

func TestDeltaUnionReaderSourceAtTheShareBoundary(t *testing.T) {
	t.Parallel()

	rt, _, _ := newTestDeltaRuntime(t, deltaEnv(map[string]string{deltaunionread.MaxConnsEnv: "14"}))
	rt.b.adminMutation = &adminMutationRuntime{perReplicaConns: 110}
	store, conns, missing, err := rt.source()
	if err != nil || store == nil || len(missing) != 0 || conns != 14 {
		t.Fatalf("source = (%v, %d, %v, %v), want 110 + 14 = 124 to pass", store, conns, missing, err)
	}
}

func TestDeltaUnionReaderNeverAttachesANilStore(t *testing.T) {
	t.Parallel()

	t.Run("nil pool", func(t *testing.T) {
		t.Parallel()
		rt, _, _ := newTestDeltaRuntime(t, deltaEnv(nil))
		rt.open = func(deltaunionread.Config) (*pgxpool.Pool, error) { return nil, nil }
		store, _, missing, err := rt.source()
		if err != nil || store != nil || len(missing) != 1 || !strings.Contains(missing[0], "open returned none") {
			t.Fatalf("source = (%v, %v, %v), want the missing pool", store, missing, err)
		}
	})
	t.Run("nil store", func(t *testing.T) {
		t.Parallel()
		rt, _, _ := newTestDeltaRuntime(t, deltaEnv(nil))
		rt.newStore = func(adminread.Pool) *adminread.Store { return nil }
		store, _, missing, err := rt.source()
		if err != nil || store != nil || len(missing) != 1 || !strings.Contains(missing[0], "source returned none") {
			t.Fatalf("source = (%v, %v, %v), want the missing store", store, missing, err)
		}
	})
}

func TestDeltaUnionReaderBootOpenFailure(t *testing.T) {
	t.Parallel()

	rt, _, opens := newTestDeltaRuntime(t, deltaEnv(nil))
	boom := context.DeadlineExceeded
	rt.open = func(deltaunionread.Config) (*pgxpool.Pool, error) { return nil, boom }
	if _, _, _, err := rt.source(); err == nil || opens.Load() != 0 {
		t.Fatalf("err = %v (opens %d), want the open error", err, opens.Load())
	}
}

func TestNewDeltaUnionReaderRuntimeDefaultsTheLogger(t *testing.T) {
	t.Parallel()

	if rt := newDeltaUnionReaderRuntime(&boot{}, nil, deltaEnv(nil), nil); rt.log == nil || rt.open == nil || rt.newStore == nil {
		t.Fatalf("runtime = %+v, want the production seams and a discard logger", rt)
	}
}

func TestDeltaUnionLaneStoreGuards(t *testing.T) {
	t.Parallel()

	if _, _, missing, err := deltaUnionLaneStore(nil); err != nil || len(missing) != 1 || !strings.Contains(missing[0], "no source in this build") {
		t.Fatalf("nil source = (%v, %v), want the missing piece", missing, err)
	}
	want := adminread.NewStoreFromPool(emptyDeltaPool{})
	got, conns, missing, err := deltaUnionLaneStore(fakeDeltaSource(nil, want, 3, nil, nil))
	if err != nil || len(missing) != 0 || got != want || conns != 3 {
		t.Fatalf("source = (%v, %d, %v, %v), want the store and its ceiling", got, conns, missing, err)
	}
	got, _, missing, err = deltaUnionLaneStore(fakeDeltaSource(nil, nil, 0, nil, nil))
	if err != nil || len(missing) != 1 || got != nil || !strings.Contains(missing[0], "source returned none") {
		t.Fatalf("nil store without missing = (%v, %v, %v), want the guard piece", got, missing, err)
	}
}
