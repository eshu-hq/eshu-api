// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// TestGraphReadRuntimeOpensOnce pins the shared-source contract
// (ruling Q1.7): two asks open one driver, return the identical
// source, and register exactly one graph_read closer.
func TestGraphReadRuntimeOpensOnce(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(graphEnv(nil))
	rt := newGraphReadRuntime(b, get)
	opens := 0
	rt.openSource = func(cfg graphread.Config) (*graphread.Source, error) {
		opens++
		return graphread.OpenSource(cfg)
	}
	first, err := rt.open()
	if err != nil || first == nil {
		t.Fatalf("first open = (%v, %v)", first, err)
	}
	t.Cleanup(func() { _ = first.Close(context.Background()) })
	second, err := rt.open()
	if err != nil || second != first {
		t.Fatalf("second open = (%v, %v), want the identical source", second, err)
	}
	if opens != 1 {
		t.Fatalf("opens = %d, want 1", opens)
	}
	closers := 0
	for _, pool := range b.pools {
		if pool.name == graphReadPoolCloser {
			closers++
		}
	}
	if closers != 1 {
		t.Fatalf("graph_read closers = %d, want exactly 1", closers)
	}
	if first.DeltaRunner() == nil || first.QueryRunner() == nil {
		t.Fatal("both runners must ride the shared source")
	}
}

// TestGraphReadRuntimeAbsentOptIn pins the missing-piece shape:
// no graph variables set loads as disabled and opens nothing.
func TestGraphReadRuntimeAbsentOptIn(t *testing.T) {
	t.Parallel()

	b := &boot{}
	rt := newGraphReadRuntime(b, bootEnv(nil))
	if _, enabled, err := rt.load(); err != nil || enabled {
		t.Fatalf("load = (enabled=%v, err=%v), want disabled with no error", enabled, err)
	}
	if source, err := rt.open(); source != nil || err != nil {
		t.Fatalf("open = (%v, %v), want (nil, nil)", source, err)
	}
	if len(b.pools) != 0 {
		t.Fatalf("pools = %v, want none registered", b.pools)
	}
}

// TestGraphReadRuntimeInvalidConfig pins that a load error is
// memoized and returned to every asker, so the first ON lane
// refuses under its own flag and no open is attempted.
func TestGraphReadRuntimeInvalidConfig(t *testing.T) {
	t.Parallel()

	vars := graphEnv(map[string]string{graphread.EnvDatabase: "system"})
	rt := newGraphReadRuntime(&boot{}, bootEnv(vars))
	if _, _, err := rt.load(); err == nil || !strings.Contains(err.Error(), "system") {
		t.Fatalf("load err = %v, want the system-database refusal", err)
	}
	if source, err := rt.open(); source != nil || err == nil {
		t.Fatalf("open = (%v, %v), want the memoized refusal", source, err)
	}
}

// TestGraphReadRuntimeOpenErrorMemoized pins that a driver
// construction failure refuses every asker and registers no
// closer.
func TestGraphReadRuntimeOpenErrorMemoized(t *testing.T) {
	t.Parallel()

	b := &boot{}
	rt := newGraphReadRuntime(b, bootEnv(graphEnv(nil)))
	boom := fmt.Errorf("graphread: driver construction failed")
	rt.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, boom }
	if source, err := rt.open(); source != nil || err == nil || !strings.Contains(err.Error(), "driver construction failed") {
		t.Fatalf("open = (%v, %v), want the construction refusal", source, err)
	}
	if source, err := rt.open(); source != nil || err == nil {
		t.Fatalf("second open = (%v, %v), want the memoized refusal", source, err)
	}
	if len(b.pools) != 0 {
		t.Fatalf("pools = %v, want no closer after a failed open", b.pools)
	}
}

// TestGraphReadRuntimeNilSafe pins that a nil runtime (a build
// without the boot wiring) loads as disabled and opens nothing,
// never a nil dereference.
func TestGraphReadRuntimeNilSafe(t *testing.T) {
	t.Parallel()

	var rt *graphReadRuntime
	if _, enabled, err := rt.load(); err != nil || enabled {
		t.Fatalf("nil load = (enabled=%v, err=%v)", enabled, err)
	}
	if source, err := rt.open(); source != nil || err != nil {
		t.Fatalf("nil open = (%v, %v)", source, err)
	}
}
