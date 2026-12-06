// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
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
	stubDB := &sql.DB{}
	stubDB.SetMaxOpenConns(7)
	b := &boot{servicesReader: &servicesReaderRuntime{db: stubDB}}
	if got := servicesReaderPerReplicaConns(b); got != 7 {
		t.Fatalf("servicesReaderPerReplicaConns(7) = %d, want 7", got)
	}
}

func TestPostServicesPrimaryLineTerms(t *testing.T) {
	t.Parallel()

	t.Run("nil boot produces pre-wave-5 zero terms plus candidate last", func(t *testing.T) {
		t.Parallel()
		terms := postServicesPrimaryLineTerms(nil, "freshness reader", 4)
		if len(terms) != 21 {
			t.Fatalf("len(terms) = %d, want 21 (17 pre-Wave-2 + codeowners + compare + services + candidate)", len(terms))
		}
		tail := terms[len(terms)-4:]
		wantTail := []primaryLineTerm{
			{name: "codeowners reader", conns: 0},
			{name: "compare reader", conns: 0},
			{name: "services reader", conns: 0},
			{name: "freshness reader", conns: 4},
		}
		for i, want := range wantTail {
			if tail[i] != want {
				t.Errorf("tail[%d] = %+v, want %+v", i, tail[i], want)
			}
		}
	})

	t.Run("populated boot preserves open order through wave5PrimaryPools and candidate", func(t *testing.T) {
		t.Parallel()
		codeownersDB := &sql.DB{}
		codeownersDB.SetMaxOpenConns(3)
		compareDB := &sql.DB{}
		compareDB.SetMaxOpenConns(5)
		servicesDB := &sql.DB{}
		servicesDB.SetMaxOpenConns(6)

		b := &boot{
			deltaUnionPerReplicaConns: 2,
			wavePrimaryPools:          []primaryLineTerm{{name: "manifest reader", conns: 4}},
			codeownersReader:          &codeownersReaderRuntime{db: codeownersDB},
			compareReader:             &compareReaderRuntime{db: compareDB},
			servicesReader:            &servicesReaderRuntime{db: servicesDB},
			wave5PrimaryPools: []primaryLineTerm{
				{name: "wave5 first reader", conns: 2},
				{name: "wave5 second reader", conns: 3},
			},
		}
		terms := postServicesPrimaryLineTerms(b, "wave5 third reader", 8)
		tail := terms[len(terms)-7:]
		wantTail := []primaryLineTerm{
			{name: "manifest reader", conns: 4},
			{name: "codeowners reader", conns: 3},
			{name: "compare reader", conns: 5},
			{name: "services reader", conns: 6},
			{name: "wave5 first reader", conns: 2},
			{name: "wave5 second reader", conns: 3},
			{name: "wave5 third reader", conns: 8},
		}
		for i, want := range wantTail {
			if tail[i] != want {
				t.Errorf("tail[%d] = %+v, want %+v", i, tail[i], want)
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
	srv := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	apiSrv := api.NewServer("https://core:8443", "key")
	b := &boot{api: apiSrv}
	if err := srv.applyWave5Lanes(b, apiSrv, nil); err != nil {
		t.Fatalf("applyWave5Lanes() = %v, want nil", err)
	}

	t.Setenv(api.SurfaceInventoryComputeEnvVar, "1")
	t.Setenv(g2PureQueryProfileEnv, "local_lightweight")
	if _, err := srv.applyPostWaveLanes(b, apiSrv, newGraphReadRuntime(b, func(string) string { return "" }), &supplyChainChainSource{}); err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
		t.Fatalf("applyPostWaveLanes(non-production g2 pure profile) = %v, want refusal naming %s", err, g2PureQueryProfileEnv)
	}
}
