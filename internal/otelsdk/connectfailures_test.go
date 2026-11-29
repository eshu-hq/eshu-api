// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package otelsdk

import (
	"strings"
	"sync"
	"testing"
)

var testReasons = []string{"refused", "auth", "unavailable"}

// TestRegisterConnectFailuresExportsZeroBaseline pins the connect-failure
// counter (eshu-hq/eshu-api#523): nothing exports before a pool
// registers, registration exports a 0 row for every pool x reason pair
// so the first failure is an increase(), and a recorded failure moves
// only its own row.
func TestRegisterConnectFailuresExportsZeroBaseline(t *testing.T) {
	p, _ := newTestProviders(t, nil, nil)
	if body := scrape(t, p); strings.Contains(body, ConnectFailuresMetric) {
		t.Fatalf("tail declares %s before any pool registered:\n%s", ConnectFailuresMetric, body)
	}
	record := map[string]func(string){}
	for _, pool := range []string{"session", "audit"} {
		fn, err := p.RegisterConnectFailures(pool, testReasons)
		if err != nil {
			t.Fatalf("RegisterConnectFailures(%s) = %v", pool, err)
		}
		record[pool] = fn
	}
	body := scrape(t, p)
	if !strings.Contains(body, "# TYPE "+ConnectFailuresMetric+" counter") {
		t.Fatalf("%s is not exposed as a counter:\n%s", ConnectFailuresMetric, body)
	}
	if got := strings.Count(body, ConnectFailuresMetric+"{"); got != 2*len(testReasons) {
		t.Fatalf("rows = %d, want %d (pool x reason)", got, 2*len(testReasons))
	}
	for _, pool := range []string{"session", "audit"} {
		for _, reason := range testReasons {
			if got := sampleValue(t, body, ConnectFailuresMetric, `pool="`+pool+`"`, `reason="`+reason+`"`, `service_name="eshu-api"`); got != 0 {
				t.Errorf("%s/%s baseline = %v, want 0", pool, reason, got)
			}
		}
	}

	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() { record["session"]("refused") })
	}
	wg.Wait()
	record["session"]("not_a_reason") // outside the registered set: dropped
	body = scrape(t, p)
	for _, pool := range []string{"session", "audit"} {
		for _, reason := range testReasons {
			want := 0.0
			if pool == "session" && reason == "refused" {
				want = 3
			}
			if got := sampleValue(t, body, ConnectFailuresMetric, `pool="`+pool+`"`, `reason="`+reason+`"`); got != want {
				t.Errorf("%s/%s = %v, want %v", pool, reason, got, want)
			}
		}
	}
	if strings.Contains(body, "not_a_reason") {
		t.Fatal("an unregistered reason reached the tail")
	}
}

// TestRegisterConnectFailuresRefusals pins the closed label guards: the
// pool and every reason match the pool-label shape, reasons are
// non-empty and distinct, and a pool registers once.
func TestRegisterConnectFailuresRefusals(t *testing.T) {
	p, _ := newTestProviders(t, nil, nil)
	if _, err := p.RegisterConnectFailures("session", testReasons); err != nil {
		t.Fatalf("RegisterConnectFailures(session) = %v", err)
	}
	for name, tc := range map[string]struct {
		pool    string
		reasons []string
	}{
		"duplicate pool": {"session", testReasons},
		"bad pool":       {"auth-read", testReasons},
		"empty pool":     {"", testReasons},
		"no reasons":     {"audit", nil},
		"bad reason":     {"audit", []string{"Refused"}},
		"empty reason":   {"audit", []string{""}},
		"repeat reason":  {"audit", []string{"auth", "auth"}},
	} {
		if _, err := p.RegisterConnectFailures(tc.pool, tc.reasons); err == nil {
			t.Errorf("%s: RegisterConnectFailures = nil, want a refusal", name)
		}
	}
	if got := strings.Count(scrape(t, p), ConnectFailuresMetric+"{"); got != len(testReasons) {
		t.Fatalf("rows = %d, want only the accepted pool's %d", got, len(testReasons))
	}
}
