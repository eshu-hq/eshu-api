// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

func TestServicesReaderPerReplicaConns(t *testing.T) {
	t.Parallel()

	if got := servicesReaderPerReplicaConns(nil); got != 0 {
		t.Fatalf("servicesReaderPerReplicaConns(nil) = %d, want 0", got)
	}
	if got := servicesReaderPerReplicaConns(&boot{}); got != 0 {
		t.Fatalf("servicesReaderPerReplicaConns(nil reader) = %d, want 0", got)
	}
	if got := servicesReaderPerReplicaConns(&boot{servicesReader: &servicesReaderRuntime{}}); got != 0 {
		t.Fatalf("servicesReaderPerReplicaConns(nil db) = %d, want 0", got)
	}
	// Cohesive boot (#889): the services reader demand lives in
	// the shared "pg pools" term, so the legacy accessor is
	// always 0 (no double count).
	b := &boot{
		pgPools:        stagedPGRead(stubPoolWithMaxOpen(7)),
		servicesReader: &servicesReaderRuntime{db: stubPoolWithMaxOpen(7)},
	}
	if got := servicesReaderPerReplicaConns(b); got != 0 {
		t.Fatalf("servicesReaderPerReplicaConns(staged) = %d, want 0 (demand counted in pg pools)", got)
	}
	if got := b.pgPools.PerReplicaConns(); got != 7 {
		t.Fatalf("pg pools demand = %d, want 7", got)
	}
}

func TestPostServicesPrimaryLineTerms(t *testing.T) {
	t.Parallel()

	t.Run("empty boot produces zero pg pools terms plus candidate last", func(t *testing.T) {
		t.Parallel()
		// Cohesive boot (#889): the twenty-plus per-lane terms
		// collapse to the "pg pools" base term (plus its
		// zero-conn wave placeholder); a nil boot is not used
		// here because wavePrimaryLineBaseTerms dereferences it.
		terms := postServicesPrimaryLineTerms(&boot{}, "freshness reader", 4)
		want := []primaryLineTerm{
			{name: "pg pools", conns: 0},
			{name: "pg pools", conns: 0},
			{name: "freshness reader", conns: 4},
		}
		if len(terms) != len(want) {
			t.Fatalf("terms = %+v, want %+v", terms, want)
		}
		for i, w := range want {
			if terms[i] != w {
				t.Errorf("terms[%d] = %+v, want %+v", i, terms[i], w)
			}
		}
	})

	t.Run("populated boot preserves open order through wave5PrimaryPools and candidate", func(t *testing.T) {
		t.Parallel()
		b := &boot{
			pgPools:          stagedPGRead(stagedDB(t, 14)),
			wavePrimaryPools: []primaryLineTerm{{name: "manifest reader", conns: 4}},
			codeownersReader: &codeownersReaderRuntime{db: stubPoolWithMaxOpen(3)},
			compareReader:    &compareReaderRuntime{db: stubPoolWithMaxOpen(5)},
			servicesReader:   &servicesReaderRuntime{db: stubPoolWithMaxOpen(6)},
			wave5PrimaryPools: []primaryLineTerm{
				{name: "wave5 first reader", conns: 2},
				{name: "wave5 second reader", conns: 3},
			},
		}
		terms := postServicesPrimaryLineTerms(b, "wave5 third reader", 8)
		want := []primaryLineTerm{
			{name: "pg pools", conns: 14},
			{name: "manifest reader", conns: 4},
			{name: "pg pools", conns: 0},
			{name: "wave5 first reader", conns: 2},
			{name: "wave5 second reader", conns: 3},
			{name: "wave5 third reader", conns: 8},
		}
		if len(terms) != len(want) {
			t.Fatalf("terms = %+v, want %+v", terms, want)
		}
		for i, w := range want {
			if terms[i] != w {
				t.Errorf("terms[%d] = %+v, want %+v", i, terms[i], w)
			}
		}
	})
}

func TestExistingPostServicesTelemetry(t *testing.T) {
	t.Parallel()

	if got := existingPostServicesTelemetry(nil); got != nil {
		t.Fatalf("existingPostServicesTelemetry(nil) = %p, want nil", got)
	}
	if got := existingPostServicesTelemetry(&boot{}); got != nil {
		t.Fatalf("existingPostServicesTelemetry(empty) = %p, want nil", got)
	}

	tWave := &telemetry{}
	tCodeowners := &telemetry{}
	tCompare := &telemetry{}
	tServices := &telemetry{}
	tWave5 := &telemetry{}

	cases := []struct {
		name string
		b    *boot
		want *telemetry
	}{
		{
			name: "wave telemetry wins over later lanes",
			b: &boot{
				waveTelemetry:    tWave,
				codeownersReader: &codeownersReaderRuntime{tel: tCodeowners},
				compareReader:    &compareReaderRuntime{tel: tCompare},
				servicesReader:   &servicesReaderRuntime{tel: tServices},
				wave5Telemetry:   tWave5,
			},
			want: tWave,
		},
		{
			name: "codeowners telemetry reused when wave telemetry absent",
			b: &boot{
				codeownersReader: &codeownersReaderRuntime{tel: tCodeowners},
				compareReader:    &compareReaderRuntime{tel: tCompare},
				servicesReader:   &servicesReaderRuntime{tel: tServices},
				wave5Telemetry:   tWave5,
			},
			want: tCodeowners,
		},
		{
			name: "compare telemetry reused when codeowners absent",
			b: &boot{
				codeownersReader: &codeownersReaderRuntime{},
				compareReader:    &compareReaderRuntime{tel: tCompare},
				servicesReader:   &servicesReaderRuntime{tel: tServices},
				wave5Telemetry:   tWave5,
			},
			want: tCompare,
		},
		{
			name: "services telemetry reused when earlier absent",
			b: &boot{
				compareReader:  &compareReaderRuntime{},
				servicesReader: &servicesReaderRuntime{tel: tServices},
				wave5Telemetry: tWave5,
			},
			want: tServices,
		},
		{
			name: "wave5 telemetry reused when services absent",
			b: &boot{
				servicesReader: &servicesReaderRuntime{},
				wave5Telemetry: tWave5,
			},
			want: tWave5,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := existingPostServicesTelemetry(tc.b); got != tc.want {
				t.Fatalf("existingPostServicesTelemetry() = %p, want %p", got, tc.want)
			}
		})
	}
}

func TestApplyWave5LanesNoopAndG2PureRefusal(t *testing.T) {
	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	apiSrv := api.NewServer("key")
	b := &boot{api: apiSrv}
	if err := srv.applyWave5Lanes(b, apiSrv, nil); err != nil {
		t.Fatalf("applyWave5Lanes() = %v, want nil", err)
	}

	t.Setenv(g2PureQueryProfileEnv, "local_lightweight")
	if _, err := srv.applyPostWaveLanes(b, apiSrv, newGraphReadRuntime(b, func(string) string { return "" }), &supplyChainChainSource{}); err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
		t.Fatalf("applyPostWaveLanes(non-production g2 pure profile) = %v, want refusal naming %s", err, g2PureQueryProfileEnv)
	}
}
