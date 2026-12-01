// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import "testing"

// TestSupplyChainGateGetenvForwardsOnlyTheTwoGates pins arbiter A1:
// the mux getenv forwards exactly the operator's catalog-rollup and
// impact-winners gates, and nothing else, so dest mirrors core as
// configured on those two read models without inheriting any other
// core environment.
func TestSupplyChainGateGetenvForwardsOnlyTheTwoGates(t *testing.T) {
	t.Parallel()

	get := supplyChainGateGetenv(bootEnv(map[string]string{
		"ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED": "false",
		"ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ":     "true",
		"ESHU_API_KEY":                              "sentinel-secret",
		"ESHU_GOVERNANCE_MODE":                      "hosted_single_tenant",
	}))
	if got := get("ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED"); got != "false" {
		t.Errorf("rollup gate = %q, want the forwarded value", got)
	}
	if got := get("ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ"); got != "true" {
		t.Errorf("winners gate = %q, want the forwarded value", got)
	}
	for _, key := range []string{"ESHU_API_KEY", "ESHU_GOVERNANCE_MODE", "ESHU_API_SUPPLY_CHAIN_COMPUTE", "ESHU_ANYTHING_ELSE"} {
		if got := get(key); got != "" {
			t.Errorf("%s = %q, want blank for every non-gate key", key, got)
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
