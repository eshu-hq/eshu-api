// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// TestSupplyChainGateGetenvPassesOnlyTheTwoGates pins arbiter A1:
// the mux getenv forwards exactly the operator's catalog-rollup and
// impact-winners gates, and nothing else, so dest mirrors core as
// configured on those two read models without inheriting any other
// core environment. Every gate key is sampled at both polarities
// and at a non-canonical spelling, forwarded verbatim: the filter
// must not normalize, invert, or pin either gate, so the library
// parses the operator's own value exactly as core parses it.
func TestSupplyChainGateGetenvPassesOnlyTheTwoGates(t *testing.T) {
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
// winners read posture under go/coreserve v0.9.25 (since v0.9.9): both explicit
// ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ=true and unset (default-ON)
// forward into the library mux and take the winners read path, whereas
// explicit "false" selects legacy mode. Supports are unconditionally ready
// since #12921, so the supports readiness gate no longer fails first: on
// the column-less emptyRowsDB the inventory leg fails closed on the absent
// winners watermark (503 winners-not-fresh) and the findings leg fails
// closed scanning the winners store read (500 read-failed), both proving
// the winners path is taken instead of legacy.
func TestApplySupplyChainComputeWinnersReadPosture(t *testing.T) {
	t.Parallel()

	for name, winners := range map[string]struct {
		env         string
		wantInvCode int
		wantInv     string
		wantFind    int
		wantFindMsg string
	}{
		"explicit true":  {"true", http.StatusServiceUnavailable, "winners read model is not fresh", http.StatusInternalServerError, "supply-chain impact findings read failed"},
		"unset default":  {"", http.StatusServiceUnavailable, "winners read model is not fresh", http.StatusInternalServerError, "supply-chain impact findings read failed"},
		"explicit false": {"false", http.StatusOK, `"group_by":"severity"`, http.StatusOK, `"findings":[]`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			empty := &emptyRowsDB{}
			db := sql.OpenDB(empty)
			t.Cleanup(func() { _ = db.Close() })
			src := &countingSupplySource{reader: &supplyChainReader{DB: db}}
			srv := api.NewServer("key")
			vars := map[string]string{supplyread.DSNEnv: "postgres://supply:1/eshu?sslmode=disable"}
			if winners.env != "" {
				vars[supplyChainWinnersGateEnv] = winners.env
			}
			if err := applySupplyChainCompute(srv, bootEnv(vars), "key", src.source, discardLog()); err != nil {
				t.Fatalf("applySupplyChainCompute: err = %v, want nil", err)
			}
			inv := bootServeSupply(srv, "key", "/api/v0/supply-chain/impact/inventory?group_by=severity")
			if inv.Code != winners.wantInvCode || !strings.Contains(inv.Body.String(), winners.wantInv) {
				t.Errorf("impact/inventory status = %d %q, want %d containing %q", inv.Code, inv.Body.String(), winners.wantInvCode, winners.wantInv)
			}
			findings := bootServeSupply(srv, "key", "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001")
			if findings.Code != winners.wantFind || !strings.Contains(findings.Body.String(), winners.wantFindMsg) {
				t.Errorf("impact/findings status = %d %q, want %d containing %q", findings.Code, findings.Body.String(), winners.wantFind, winners.wantFindMsg)
			}
		})
	}
}
