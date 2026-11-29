// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"
)

// TestHandlerCombinedReaderBudgetRefusesBoot pins the combined pool
// ceiling: with both reader pools mounted, the boot validates the
// SUMMED per-replica ceiling (admin + auth) through the single
// census source before any NewStore dial. 45 + 45 = 90 per replica
// (90 x 2 + 10 = 190 > 100) refuses with the combined-budget error
// — not a dial error, proving the refusal lands before any pool is
// opened.
func TestHandlerCombinedReaderBudgetRefusesBoot(t *testing.T) {
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "postgres://127.0.0.1:1/eshu?sslmode=disable")
	t.Setenv("ESHU_API_ADMIN_READ_MAX_CONNS", "45")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "postgres://127.0.0.1:1/eshu?sslmode=disable")
	t.Setenv("ESHU_API_AUTH_READ_MAX_CONNS", "45")

	srv := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	_, err := testHandler(t, srv)
	if err == nil {
		t.Fatal("build() error = nil, want a combined-budget boot refusal for 45+45")
	}
	if !strings.Contains(err.Error(), "combined") {
		t.Fatalf("build() error = %v, want the combined-budget refusal (before any dial)", err)
	}
}

// TestHandlerCombinedReaderBudgetLetsSmallPoolsThrough pins that a
// small combined ceiling passes the gate: 5 + 5 = 10 per replica
// (10 x 2 + 10 = 30 <= 100) is not a budget refusal — the boot
// proceeds to the dial and fails there on the unreachable DSN.
// The error must name the dial, never the combined budget.
func TestHandlerCombinedReaderBudgetLetsSmallPoolsThrough(t *testing.T) {
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "postgres://127.0.0.1:1/eshu?sslmode=disable")
	t.Setenv("ESHU_API_ADMIN_READ_MAX_CONNS", "5")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "postgres://127.0.0.1:1/eshu?sslmode=disable")
	t.Setenv("ESHU_API_AUTH_READ_MAX_CONNS", "5")

	srv := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	_, err := testHandler(t, srv)
	if err == nil {
		t.Fatal("build() error = nil, want a dial failure on the unreachable DSN (the ceiling must let 5+5 through)")
	}
	if strings.Contains(err.Error(), "combined") {
		t.Fatalf("build() error = %v, want a downstream dial failure for 5+5, not a budget refusal", err)
	}
}

// TestHandlerSinglePoolSkipsCombinedCeiling pins the single-pool
// case: with only the auth pool mounted at 45 (valid alone at
// 45 x 2 + 10 = 100 <= 100), the boot passes the single value with
// no combined check and fails at the dial on the unreachable DSN.
func TestHandlerSinglePoolSkipsCombinedCeiling(t *testing.T) {
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_ADMIN_READ_MAX_CONNS", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "postgres://127.0.0.1:1/eshu?sslmode=disable")
	t.Setenv("ESHU_API_AUTH_READ_MAX_CONNS", "45")

	srv := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	_, err := testHandler(t, srv)
	if err == nil {
		t.Fatal("build() error = nil, want a dial failure on the unreachable DSN (single pool passes its own value)")
	}
	if strings.Contains(err.Error(), "combined") {
		t.Fatalf("build() error = %v, want a downstream dial failure for the single pool, not a budget refusal", err)
	}
}
