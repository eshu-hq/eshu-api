// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"testing"
)

// TestHandlerAuthStoreDSNRefusalsFailBoot covers the boot-wiring
// legs (#889): a mounted store DSN with a bad ceiling still fails
// boot in pgpools.LoadConfig, while a mounted but unroutable DSN
// now boots degraded (lazy pools, probe marks the role unready)
// instead of serving a half-wired lane. No t.Parallel: process
// env is mutated directly.
func TestHandlerAuthStoreDSNRefusalsFailBoot(t *testing.T) {
	t.Setenv("ESHU_API_READ_DSN", "")

	t.Setenv("ESHU_API_READ_DSN", "postgres://127.0.0.1:1/eshu?sslmode=disable")
	t.Setenv("ESHU_API_READ_MAX_CONNS", "many")
	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := testHandler(t, srv); err == nil {
		t.Fatal("build() with bad store ceiling = nil, want a boot refusal")
	}

	t.Setenv("ESHU_API_READ_MAX_CONNS", "")
	if _, err := testHandler(t, srv); err != nil {
		t.Fatalf("build() with unroutable store DSN = %v, want a degraded boot", err)
	}
}
