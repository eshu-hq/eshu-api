// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import "testing"

// TestSupplyChainGateGetenvForwardsOnlyTheTwoGates pins arbiter A1:
// the mux getenv forwards exactly the operator's catalog-rollup and
// impact-winners gates, and nothing else, so dest mirrors core as
// configured on those two read models without inheriting any other
// core environment. Every gate key is sampled at both polarities
// and at a non-canonical spelling, forwarded verbatim: the filter
// must not normalize, invert, or pin either gate, so the library
// parses the operator's own value exactly as core parses it.
func TestSupplyChainGateGetenvForwardsOnlyTheTwoGates(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		rollup  string
		winners string
	}{
		{"rollup off winners on", "false", "true"},
		{"rollup on winners off", "true", "false"},
		{"verbatim spellings", "1", "off"},
	} {
		get := supplyChainGateGetenv(bootEnv(map[string]string{
			"ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED": tc.rollup,
			"ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ":     tc.winners,
			"ESHU_API_KEY":                              "sentinel-secret",
			"ESHU_GOVERNANCE_MODE":                      "hosted_single_tenant",
		}))
		if got := get("ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED"); got != tc.rollup {
			t.Errorf("%s: rollup gate = %q, want the forwarded value %q", tc.name, got, tc.rollup)
		}
		if got := get("ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ"); got != tc.winners {
			t.Errorf("%s: winners gate = %q, want the forwarded value %q", tc.name, got, tc.winners)
		}
		for _, key := range []string{"ESHU_API_KEY", "ESHU_GOVERNANCE_MODE", "ESHU_API_SUPPLY_CHAIN_COMPUTE", "ESHU_ANYTHING_ELSE"} {
			if got := get(key); got != "" {
				t.Errorf("%s: %s = %q, want blank for every non-gate key", tc.name, key, got)
			}
		}
	}
}

// TestSupplyChainGateGetenvNilSource pins that a nil boot getenv
// still yields a usable blank getenv, never a nil func the library
// would treat as its own defaulting seam differently.
func TestSupplyChainGateGetenvNilSource(t *testing.T) {
	t.Parallel()

	get := supplyChainGateGetenv(nil)
	if get == nil {
		t.Fatal("supplyChainGateGetenv(nil) = nil, want a blank getenv")
	}
	if got := get("ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ"); got != "" {
		t.Errorf("winners gate over nil source = %q, want blank", got)
	}
}
