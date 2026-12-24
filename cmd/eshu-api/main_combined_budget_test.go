// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// clearCohesivePoolEnv blanks every cohesive pool variable so a case
// starts from the zero-DSN boot.
func clearCohesivePoolEnv(t *testing.T) {
	t.Helper()
	for _, role := range pgpools.AllRoles() {
		t.Setenv(role.DSNEnv(), "")
		t.Setenv(role.MaxConnsEnv(), "")
	}
}

// TestHandlerCombinedReaderBudgetRefusesBoot pins the cohesive pool
// budget (#889): the old admin+auth combined-reader census is gone,
// and pgpools.LoadConfig validates every role ceiling and the
// summed per-replica demand when the pools open first in build() —
// before any dial. Each case must refuse with the pg pools error,
// never a connection error against the unreachable lazy DSNs.
func TestHandlerCombinedReaderBudgetRefusesBoot(t *testing.T) {
	cases := map[string]struct {
		vars map[string]string
		want string
	}{
		"summed demand over share": {
			vars: map[string]string{
				pgpools.ReadDSNEnv:           pgReadDSN,
				pgpools.ReadMaxConnsEnv:      "63",
				pgpools.AuthWriteDSNEnv:      pgAuthDSN,
				pgpools.AuthWriteMaxConnsEnv: "63",
			},
			want: "pool budget refused",
		},
		"ceiling over share": {
			vars: map[string]string{
				pgpools.ReadDSNEnv:      pgReadDSN,
				pgpools.ReadMaxConnsEnv: "125",
			},
			want: pgpools.ReadMaxConnsEnv,
		},
		"shared login": {
			vars: map[string]string{
				pgpools.ReadDSNEnv:      pgReadDSN,
				pgpools.AuthWriteDSNEnv: pgReadDSN,
			},
			want: "share a login identity",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			clearCohesivePoolEnv(t)
			for k, v := range tc.vars {
				t.Setenv(k, v)
			}
			srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
			_, err := srv.build()
			if err == nil {
				t.Fatalf("build() error = nil, want a pg pools budget refusal for %s", name)
			}
			if !strings.Contains(err.Error(), "pg pools") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("build() error = %v, want the pg pools refusal naming %q (before any dial)", err, tc.want)
			}
			if strings.Contains(err.Error(), "pw@") {
				t.Fatalf("build() error echoes DSN text: %v", err)
			}
		})
	}
}

// TestHandlerCombinedReaderBudgetLetsSmallPoolsThrough pins that a
// small cohesive ceiling passes LoadConfig: the pools open lazily,
// the unreachable read DSN only fails its boot probe, and the boot
// serves degraded (local 503 lanes) instead of refusing.
func TestHandlerCombinedReaderBudgetLetsSmallPoolsThrough(t *testing.T) {
	clearCohesivePoolEnv(t)
	t.Setenv(pgpools.ReadDSNEnv, pgReadDSN)
	t.Setenv(pgpools.ReadMaxConnsEnv, "5")

	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() error = %v, want a degraded boot past the budget gate for a 5 ceiling", err)
	}
	if handler == nil {
		t.Fatal("build() handler = nil, want the degraded handler chain")
	}
}

// TestHandlerSinglePoolSkipsCombinedCeiling pins the single-pool
// case: one read pool at 45 (within the share alone) passes
// LoadConfig with no combined check and boots degraded over the
// unreachable lazy DSN.
func TestHandlerSinglePoolSkipsCombinedCeiling(t *testing.T) {
	clearCohesivePoolEnv(t)
	t.Setenv(pgpools.ReadDSNEnv, pgReadDSN)
	t.Setenv(pgpools.ReadMaxConnsEnv, "45")

	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() error = %v, want a degraded boot for the single 45 pool", err)
	}
	if handler == nil {
		t.Fatal("build() handler = nil, want the degraded handler chain")
	}
}
