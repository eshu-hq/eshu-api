// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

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

// TestApplySupplyChainComputeWinnersReadPosture pins the #12313
// winners read posture under go/coreserve v0.9.10 (since v0.9.9): both explicit
// ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ=true and unset (default-ON)
// forward into the library mux and take the winners/supports read path
// (failing closed on emptyRowsDB because the supports readiness row is
// absent), whereas explicit "false" selects legacy mode where the
// supports readiness gate is bypassed.
func TestApplySupplyChainComputeWinnersReadPosture(t *testing.T) {
	t.Parallel()

	for name, winners := range map[string]struct {
		env      string
		wantCode int
		wantInv  string
		wantFind string
	}{
		"explicit true":  {"true", http.StatusServiceUnavailable, "supports read model is not ready", "supports read model is not ready"},
		"unset default":  {"", http.StatusServiceUnavailable, "supports read model is not ready", "supports read model is not ready"},
		"explicit false": {"false", http.StatusOK, `"group_by":"severity"`, `"findings":[]`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			empty := &emptyRowsDB{}
			db := sql.OpenDB(empty)
			t.Cleanup(func() { _ = db.Close() })
			src := &countingSupplySource{reader: &supplyChainReader{DB: db}}
			srv := api.NewServer("key")
			vars := map[string]string{api.SupplyChainComputeEnvVar: "true"}
			if winners.env != "" {
				vars[supplyChainWinnersGateEnv] = winners.env
			}
			if err := applySupplyChainCompute(srv, bootEnv(vars), "key", src.source, discardLog()); err != nil {
				t.Fatalf("applySupplyChainCompute: err = %v, want nil", err)
			}
			inv := bootServeSupply(srv, "key", "/api/v0/supply-chain/impact/inventory?group_by=severity")
			if inv.Code != winners.wantCode || !strings.Contains(inv.Body.String(), winners.wantInv) {
				t.Errorf("impact/inventory status = %d %q, want %d containing %q", inv.Code, inv.Body.String(), winners.wantCode, winners.wantInv)
			}
			findings := bootServeSupply(srv, "key", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001")
			if findings.Code != winners.wantCode || !strings.Contains(findings.Body.String(), winners.wantFind) {
				t.Errorf("impact/findings status = %d %q, want %d containing %q", findings.Code, findings.Body.String(), winners.wantCode, winners.wantFind)
			}
		})
	}
}
