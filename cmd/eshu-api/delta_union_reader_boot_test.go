// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
)

// deltaDSN never resolves: the pool never dials at boot.
const deltaDSN = "postgres://delta_role:pw@127.0.0.1:1/eshu?sslmode=disable"

// deltaEnv is a dedicated-reader environment with extra overrides.
func deltaEnv(extra map[string]string) func(string) string {
	vars := map[string]string{pgpools.ReadDSNEnv: deltaDSN}
	for k, v := range extra {
		vars[k] = v
	}
	return func(k string) string { return vars[k] }
}

// newTestDeltaRuntime builds a delta reader runtime over a fresh boot;
// opens counts the pool opens.
func newTestDeltaRuntime(t *testing.T, getenv func(string) string) (*deltaUnionReaderRuntime, *boot, *atomic.Int32) {
	t.Helper()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	rt := newDeltaUnionReaderRuntime(b, srv, getenv, slog.New(slog.DiscardHandler))
	opens := &atomic.Int32{}
	if getenv(pgpools.ReadDSNEnv) != "" {
		stagedBootPG(b, stagedPGRead(stagedDB(t, 2)))
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return rt, b, opens
}

func TestDeltaUnionReaderSourceWiresTheStore(t *testing.T) {
	t.Parallel()

	rt, b, _ := newTestDeltaRuntime(t, deltaEnv(nil))
	store, conns, missing, err := rt.source()
	if err != nil || len(missing) != 0 || store == nil {
		t.Fatalf("source = (%v, %d, %v, %v), want a store with its ceiling", store, conns, missing, err)
	}
	if conns != 0 {
		t.Fatalf("conns = %d, want 0 on a staged boot without pools", conns)
	}
	again, connsAgain, _, _ := rt.source()
	if again != store || connsAgain != conns {
		t.Fatalf("second source = %p (first %p): want one memoized build", again, store)
	}
	if got := b.deltaUnionPerReplicaConns; got != 0 {
		t.Fatalf("published demand = %d, want 0 on a staged boot without pools", got)
	}
	if closers := strings.Join(closerNames(b), ","); closers != "" {
		t.Fatalf("closers = %s, want none on a staged boot", closers)
	}
}

func TestDeltaUnionReaderSourceWithoutDSNIsMissing(t *testing.T) {
	t.Parallel()

	rt, b, opens := newTestDeltaRuntime(t, deltaEnv(map[string]string{pgpools.ReadDSNEnv: ""}))
	store, conns, missing, err := rt.source()
	if err != nil || store != nil || conns != 0 || len(missing) != 1 || !strings.Contains(missing[0], pgpools.ReadDSNEnv) {
		t.Fatalf("source = (%v, %d, %v, %v), want the missing DSN", store, conns, missing, err)
	}
	if opens.Load() != 0 || len(b.closers()) != 0 || b.deltaUnionPerReplicaConns != 0 {
		t.Fatalf("an absent DSN opened %d, recorded %v, published %d", opens.Load(), closerNames(b), b.deltaUnionPerReplicaConns)
	}
}

func TestDeltaUnionReaderNeverAttachesANilStore(t *testing.T) {
	t.Parallel()
	t.Run("nil store", func(t *testing.T) {
		t.Parallel()
		rt, _, _ := newTestDeltaRuntime(t, deltaEnv(nil))
		rt.newStore = func(*sql.DB) *adminread.Store { return nil }
		store, _, missing, err := rt.source()
		if err != nil || store != nil || len(missing) != 1 || !strings.Contains(missing[0], "source returned none") {
			t.Fatalf("source = (%v, %v, %v), want the missing store", store, missing, err)
		}
	})
}

func TestNewDeltaUnionReaderRuntimeDefaultsTheLogger(t *testing.T) {
	t.Parallel()

	if rt := newDeltaUnionReaderRuntime(&boot{}, nil, deltaEnv(nil), nil); rt.log == nil || rt.newStore == nil {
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
