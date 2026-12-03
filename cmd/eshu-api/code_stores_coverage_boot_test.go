// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// TestApplyCodeStoresComputeRefusesOnSourceError pins the boot
// refusal: a source error fails the boot with the lane named.
func TestApplyCodeStoresComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid shared stores configuration")
	srv := api.NewServer("http://core.invalid", "key")
	src := func() (http.Handler, *codeStores, []string, error) { return nil, nil, nil, boom }
	err := applyCodeStoresCompute(srv, bootEnv(map[string]string{"ESHU_API_CODE_CYPHER_COMPUTE": "1"}), src, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "code stores compute") {
		t.Fatalf("err = %v, want the source error naming the lane", err)
	}
}

// TestCodeStoresDegradedReportsMissingHandler pins the degrade
// unwind: when the mount returns no handler, degraded records the
// missing piece and the boot continues with the empty lane.
func TestCodeStoresDegradedReportsMissingHandler(t *testing.T) {
	t.Parallel()

	b := &boot{}
	rt := newCodeStoresRuntime(b, api.NewServer("http://core.invalid", "key"), codeStoresEnv(nil), slog.New(slog.DiscardHandler))
	rt.newHandler = func(*codeStores) (http.Handler, error) { return nil, nil }
	handler, stores, missing, err := rt.degraded(&codeStores{}, []string{"code stores graph (verify)"})
	if err != nil || handler != nil || stores == nil {
		t.Fatalf("degraded = (%v, %v, %v, %v), want a nil handler over retained stores with no error", handler, stores, missing, err)
	}
	if len(missing) != 2 || !strings.Contains(missing[1], "mount returned none") {
		t.Errorf("missing = %v, want the verify piece plus the handler piece", missing)
	}
}

// TestCodeStoresLaneTelemetryReusesEarlierLanes pins the remaining
// reuse legs the wired-runtime test does not reach: the library
// auth's, the collector-failure reader's, and the suppression
// writer's providers are reused before building lane-owned ones.
func TestCodeStoresLaneTelemetryReusesEarlierLanes(t *testing.T) {
	t.Parallel()

	tel := &telemetry{}
	cases := map[string]func(b *boot){
		"library auth":             func(b *boot) { b.libraryAuth = &libraryAuth{telemetry: tel} },
		"collector failure reader": func(b *boot) { b.collectorFailureReader = &collectorFailureReaderRuntime{tel: tel} },
		"suppression writer":       func(b *boot) { b.supplyChainSuppressionWriter = &supplyChainSuppressionWriterRuntime{tel: tel} },
	}
	for name, seed := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := &boot{}
			seed(b)
			rt := newCodeStoresRuntime(b, api.NewServer("http://core.invalid", "key"), codeStoresEnv(nil), slog.New(slog.DiscardHandler))
			got, owned, err := rt.laneTelemetry()
			if err != nil || got != tel || owned {
				t.Errorf("laneTelemetry = (%v, %v, %v), want the reused providers with owned=false", got, owned, err)
			}
		})
	}
}
