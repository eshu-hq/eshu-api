// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Operational properties of the IaC findings lane (eshu-hq/eshu-api#230,
// #411–#414): replica safety (concurrent requests on one instance match
// the serial answer under -race; two independent instances answer the
// same bytes), the dispatch outcomes filed under the iac family, and the
// PostgreSQL deadline face (census "Error shapes": the library's fixed
// 500, the seam's 503 only when the library wrote nothing).

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// iacConcurrencyRequests is a mixed set across the five routes: pages,
// truncation, facets, and 400s.
func iacConcurrencyRequests() []iacRequest {
	out := iacValidRequests()
	out = append(out,
		iacRequest{"resources truncated", http.MethodGet, iacResourcesPath + "?limit=1", ""},
		iacRequest{"resources facets", http.MethodGet, iacResourcesPath + "?include_facets=true&limit=10", ""},
		iacRequest{"resources 400", http.MethodGet, iacResourcesPath + "?kind=x", ""},
		iacRequest{"unmanaged 400", http.MethodPost, iacUnmanagedResourcesPath, `{}`},
		iacRequest{"unmanaged page", http.MethodPost, iacUnmanagedResourcesPath, `{"account_id":"123456789012","limit":1,"offset":1}`},
	)
	return out
}

// TestIaCConcurrentRequestsMatchSerial runs 8 rounds of every request
// in parallel on one ON instance and compares each answer to the serial
// baseline.
func TestIaCConcurrentRequestsMatchSerial(t *testing.T) {
	t.Parallel()

	library := iacSeededMux(t, iacSeed(), &iacGraphFake{})
	_, handler, _, counter := iacServer(t, library, true, true)
	requests := iacConcurrencyRequests()
	baseline := map[string]string{}
	for _, in := range requests {
		rec := serveIaC(handler, in, "", nil)
		baseline[in.name] = fmt.Sprintf("%d %s", rec.Code, rec.Body.String())
	}
	var wg sync.WaitGroup
	errs := make(chan string, 8*len(requests))
	for round := 0; round < 8; round++ {
		for _, in := range requests {
			wg.Add(1)
			go func(in iacRequest) {
				defer wg.Done()
				rec := serveIaC(handler, in, "", nil)
				if got := fmt.Sprintf("%d %s", rec.Code, rec.Body.String()); got != baseline[in.name] {
					errs <- fmt.Sprintf("%s: concurrent %q, serial %q", in.name, got, baseline[in.name])
				}
			}(in)
		}
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	counter.AssertZero(t, "iac concurrent serve")
}

// TestIaCTwoInstancesAnswerIdentically builds two independent servers,
// each with its own library mux, pool, and graph runner over the same
// data, and pins byte-identical answers in both Accept shapes.
func TestIaCTwoInstancesAnswerIdentically(t *testing.T) {
	t.Parallel()

	_, first, _, _ := iacServer(t, iacSeededMux(t, iacSeed(), &iacGraphFake{}), true, true)
	_, second, _, _ := iacServer(t, iacSeededMux(t, iacSeed(), &iacGraphFake{}), true, true)
	for _, in := range iacParityRequests() {
		for _, accept := range []string{"", EnvelopeMIME} {
			a := serveIaC(first, in, accept, nil)
			b := serveIaC(second, in, accept, nil)
			assertRepositoriesParity(t, "two-instances/"+in.name+"/accept="+accept, a, b)
		}
	}
}

// TestIaCDispatchOutcomes pins the dispatch outcomes the lane files
// through the full handler, on the native lane under the iac family:
// local_ok for each served route and local_503 for each not-ready one.
func TestIaCDispatchOutcomes(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	library := iacSeededMux(t, iacSeed(), &iacGraphFake{})
	srv, _, _, _ := iacServer(t, library, true, true)
	srv.WithTelemetry(tel)
	handler := srv.Handler(DefaultV0Sunset)
	for _, in := range iacValidRequests() {
		if rec := serveIaC(handler, in, "", nil); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d, want 200", in.name, rec.Code)
		}
	}
	srv.WithFindingsGraphReady(false)
	if rec := serveIaC(handler, iacValidRequests()[0], "", nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("graph not ready = %d, want the local 503", rec.Code)
	}
	rows := tel.snapshot().dispatches["iac"][viaNative]
	for outcome, want := range map[string]uint64{outcomeLocalOK: 5, outcomeLocal503: 1} {
		if got := rows[outcome]; got != want {
			t.Errorf("%s = %d, want %d (rows %v)", outcome, got, want, rows)
		}
	}
}

// TestIaCPostgresDeadline pins the census deadline face: a PostgreSQL
// leg that outlives the request budget answers the library's fixed 500
// (store text redacted) on every route, never an empty 200 and never a
// relay.
func TestIaCPostgresDeadline(t *testing.T) {
	t.Parallel()

	fake := iacSeed()
	fake.delay = 2 * time.Second
	srv, handler, core, _ := iacServer(t, iacSeededMux(t, fake, &iacGraphFake{}), true, true)
	srv.findingsBudget = 30 * time.Millisecond
	for _, in := range iacValidRequests() {
		start := time.Now()
		rec := serveIaC(handler, in, "", nil)
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "failed") {
			t.Errorf("%s deadline = %d %q, want the library's fixed 500", in.name, rec.Code, rec.Body.String())
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Errorf("%s returned after %v, want the budget to stop the statement", in.name, elapsed)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
