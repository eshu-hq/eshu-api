// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Supply-chain boot wiring legs (eshu-hq/eshu-api#295, #296, #310):
// the nil-logger default, the scoped-chain refusal through the apply,
// and the two degenerate sources — a nil source and a source that
// returns nothing — which leave only the static scanner-contract
// route local while the advisory routes answer the lane 503.

import (
	"bytes"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// TestApplySupplyChainComputeOnAcceptsNilLog pins the logger default:
// a nil log still wires the lane, and the static contract serves
// locally with zero core contact.
func TestApplySupplyChainComputeOnAcceptsNilLog(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	srv := api.NewServer(core.URL, "key")
	env := bootEnv(map[string]string{api.SupplyChainComputeEnvVar: "true"})
	if err := applySupplyChainCompute(srv, env, "key", missingSupplySource(t), nil); err != nil {
		t.Fatalf("ON nil log: err = %v, want nil", err)
	}
	if rec := bootServeScanner(srv, "key"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "eshu.vulnerability_scanner_read_contract.v1") {
		t.Fatalf("ON nil log serve = %d %.120q, want the local v1 scanner contract", rec.Code, rec.Body.String())
	}
	if hits.Load() != 0 {
		t.Errorf("core hits = %d, want 0", hits.Load())
	}
}

// TestApplySupplyChainComputeOnRefusesBrokenScopedRegistry pins that
// a configured-but-broken scoped-token registry refuses the apply —
// the same refusal buildSupplyChainLibrary pins — naming the
// scoped-token chain instead of downgrading enforcement.
func TestApplySupplyChainComputeOnRefusesBrokenScopedRegistry(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	vars := map[string]string{
		api.SupplyChainComputeEnvVar: "1",
		scopedTokensFileEnv:          "/nonexistent/scoped-tokens.json",
	}
	err := applySupplyChainCompute(srv, bootEnv(vars), "key", missingSupplySource(t), discardLog())
	if err == nil || !strings.Contains(err.Error(), "scoped-token chain") {
		t.Fatalf("err = %v, want a refusal naming the scoped-token chain", err)
	}
}

// TestApplySupplyChainComputeOnDegenerateSources pins the two
// degenerate sources through the apply: a nil source and a source
// that returns nothing both leave the static contract serving
// locally with zero core calls while every advisory route answers
// the dest local 503 — never the library store-down 500, never a
// forward — and one error line names the missing piece.
func TestApplySupplyChainComputeOnDegenerateSources(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		source supplyChainReaderSource
		want   string
	}{
		"nil source":          {nil, "supply-chain reader (no source in this build)"},
		"source returns none": {(&countingSupplySource{}).source, "supply-chain reader (source returned none)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			core, hits := countingCore(t)
			var logBuf bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logBuf, nil))
			srv := api.NewServer(core.URL, "key")
			env := bootEnv(map[string]string{api.SupplyChainComputeEnvVar: "true"})
			if err := applySupplyChainCompute(srv, env, "key", tc.source, log); err != nil {
				t.Fatalf("ON degenerate source: err = %v, want nil (the lane answers its 503)", err)
			}
			if !strings.Contains(logBuf.String(), tc.want) {
				t.Errorf("log = %q, want one line naming %q", logBuf.String(), tc.want)
			}
			if rec := bootServeScanner(srv, "key"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "eshu.vulnerability_scanner_read_contract.v1") {
				t.Errorf("scanner = %d %.120q, want the local v1 contract", rec.Code, rec.Body.String())
			}
			for _, target := range []string{
				"/api/v0/supply-chain/advisories?limit=10",
				"/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001",
				"/api/v0/supply-chain/vulnerabilities/CVE-2024-0001",
			} {
				rec := bootServeSupply(srv, "key", target)
				if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "read failed") {
					t.Errorf("%s = %d %q, want the dest local 503, never the library store-down answer", target, rec.Code, rec.Body.String())
				}
			}
			if hits.Load() != 0 {
				t.Errorf("core hits = %d, want 0", hits.Load())
			}
		})
	}
}
