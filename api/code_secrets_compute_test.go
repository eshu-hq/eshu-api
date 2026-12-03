// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-secrets flag-gated lane matrix (satellite
// eshu-hq/eshu-api#394, epic #69): the flag, the OFF rollback, the
// zero-core census claim, the ON success path over the REAL
// coreserve content reader+handler on a scripted database, core's
// answer order, the non-canonical-selector divergence, the gate
// matrix, and the wave terminal selector. The P-READ proof lives
// in api/code_secrets_compute_proof_test.go.
//
// Denial non-disclosure: the family deny answers the fixed 403
// with zero statements and zero core contact, and every denied or
// empty answer (the family 403, the empty findings page) is
// byte-compared against the directly mounted handler so no
// line_text can leak through the lane.

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestCodeSecretsComputeFlagParses pins the flag forms: "1" or
// "true" in any case and padding switch it on; anything else,
// including the sibling compute flags, leaves it off.
func TestCodeSecretsComputeFlagParses(t *testing.T) {
	// No t.Parallel: the nil-getenv leg pins the process environment.
	if CodeSecretsComputeEnvVar != "ESHU_API_CODE_SECRETS_COMPUTE" {
		t.Fatalf("flag name = %q", CodeSecretsComputeEnvVar)
	}
	for value, want := range map[string]bool{
		"": false, "0": false, "false": false, "yes": false, "on": false,
		"1": true, "true": true, "TRUE": true, " True ": true, "\t1\n": true,
	} {
		got := CodeSecretsComputeEnabled(func(key string) string {
			if key == CodeSecretsComputeEnvVar {
				return value
			}
			return ""
		})
		if got != want {
			t.Errorf("value %q: enabled = %v, want %v", value, got, want)
		}
	}
	for _, sibling := range []string{AuthComputeEnvVar, DeltaUnionComputeEnvVar, CollectorFailuresQueryComputeEnvVar, CodeFlowCfgSummaryComputeEnvVar, CodeFlowTaintPathComputeEnvVar} {
		only := func(key string) string {
			if key == sibling {
				return "true"
			}
			return ""
		}
		if CodeSecretsComputeEnabled(only) {
			t.Errorf("%s must not enable the secrets lane", sibling)
		}
	}
	t.Setenv(CodeSecretsComputeEnvVar, "")
	if CodeSecretsComputeEnabled(nil) {
		t.Error("nil getenv with the variable unset: want off")
	}
}

// TestCodeSecretsOffRollbackRelaysByteForByte pins the OFF lane:
// with the flag off a shared-key call forwards to core and
// relays core bytes, with a handler wired and zero statements;
// ON answers locally; off again restores the same bytes.
func TestCodeSecretsOffRollbackRelaysByteForByte(t *testing.T) {
	t.Parallel()

	handler, db := codeSecretsScriptedHandler(t, true, []codeSecretsRow{codeSecretsVisibleRow}, nil)
	srv, production, core, counter := codeSecretsServer(t, handler, nil)
	srv.WithCodeSecretsCompute(false)

	off := serveCodeSecrets(production, codeSecretsPath, codeSecretsParityBody, "")
	if off.Code != http.StatusOK || off.Body.String() != core.body {
		t.Fatalf("OFF = %d %q, want the relayed core 200 %q", off.Code, off.Body.String(), core.body)
	}
	if core.hits != 1 || counter.Calls() != 1 || db.queries.Load() != 0 {
		t.Fatalf("OFF: core hits %d, counter %d, statements %d; want 1, 1, 0", core.hits, counter.Calls(), db.queries.Load())
	}
	if core.lastBody != codeSecretsParityBody || core.lastMethod != http.MethodPost {
		t.Errorf("OFF relay sent %s %q, want the caller's POST body", core.lastMethod, core.lastBody)
	}

	srv.WithCodeSecretsCompute(true)
	if on := serveCodeSecrets(production, codeSecretsPath, codeSecretsCanonicalBody, ""); on.Code != http.StatusOK || core.hits != 1 {
		t.Fatalf("ON = %d with core hits %d, want a local 200 and no new core hit (body %s)", on.Code, core.hits, on.Body.String())
	}

	srv.WithCodeSecretsCompute(false)
	back := serveCodeSecrets(production, codeSecretsPath, codeSecretsParityBody, "")
	if back.Code != off.Code || back.Body.String() != off.Body.String() || core.hits != 2 || db.queries.Load() != 3 {
		t.Errorf("rollback = %d %q (core hits %d, statements %d), want the OFF answer again", back.Code, back.Body.String(), core.hits, db.queries.Load())
	}
}

// TestCodeSecretsCensus is the static half of the zero-core
// claim: the ON closure reaches no core sink for the shared-key
// class.
func TestCodeSecretsCensus(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/code/security/secrets/investigate", Handler: "Server.serveCodeSecretsLocal", Credential: "shared-key"},
	})
}

// TestCodeSecretsOnServesLocally pins the ON success path: byte
// parity with the directly mounted coreserve handler in both
// negotiated shapes, the v1 alias, three statements per call
// (readiness, snapshot recheck, rows), the redacted excerpt with
// no raw secret text, and no core contact.
func TestCodeSecretsOnServesLocally(t *testing.T) {
	t.Parallel()

	handler, db := codeSecretsScriptedHandler(t, true, []codeSecretsRow{codeSecretsVisibleRow}, nil)
	_, production, core, counter := codeSecretsServer(t, handler, nil)
	for _, tc := range []struct {
		target, accept string
	}{
		{codeSecretsPath, ""},
		{codeSecretsPath, EnvelopeMIME},
		{codeSecretsPath, "application/json"},
		{"/api/v1/code/security/secrets/investigate", ""},
	} {
		want := codeSecretsReferenceAnswer(t, codeSecretsCanonicalBody, tc.accept, true, []codeSecretsRow{codeSecretsVisibleRow}, nil)
		if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"findings"`) {
			t.Fatalf("reference answer = %d %q, want a 200 with findings", want.Code, want.Body.String())
		}
		before := db.queries.Load()
		rec := serveCodeSecrets(production, tc.target, codeSecretsCanonicalBody, tc.accept)
		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("%s Accept %q: %d %q\nwant %d %q", tc.target, tc.accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
		if got, wantType := rec.Header().Get("Content-Type"), want.Header().Get("Content-Type"); got != wantType {
			t.Errorf("%s: Content-Type = %q, want %q", tc.target, got, wantType)
		}
		if got := db.queries.Load() - before; got != 3 {
			t.Errorf("%s: statements = %d, want 3 (readiness, snapshot recheck, rows)", tc.target, got)
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "secrets ON success")

	// Non-disclosure: the answer carries the redacted excerpt,
	// never the raw line_text the store returned.
	rec := serveCodeSecrets(production, codeSecretsPath, codeSecretsCanonicalBody, "")
	if !strings.Contains(rec.Body.String(), "[REDACTED]") {
		t.Errorf("ON body lacks the redacted excerpt: %q", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), codeSecretsRawValue) {
		t.Errorf("ON body leaks the raw secret line_text: %q", rec.Body.String())
	}
}

// TestCodeSecretsEmptyPageParity pins the denied/empty answer:
// a canonical repository with no rows returns the exact empty
// findings page the directly mounted handler writes —
// byte-for-byte, so an empty grant reveals nothing.
func TestCodeSecretsEmptyPageParity(t *testing.T) {
	t.Parallel()

	handler, db := codeSecretsScriptedHandler(t, true, nil, nil)
	_, production, core, counter := codeSecretsServer(t, handler, nil)
	want := codeSecretsReferenceAnswer(t, codeSecretsCanonicalBody, "", true, nil, nil)
	if want.Code != http.StatusOK || !strings.Contains(want.Body.String(), `"empty":true`) {
		t.Fatalf("reference answer = %d %q, want a 200 empty page", want.Code, want.Body.String())
	}
	rec := serveCodeSecrets(production, codeSecretsPath, codeSecretsCanonicalBody, "")
	if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
		t.Errorf("empty = %d %q\nwant %d %q", rec.Code, rec.Body.String(), want.Code, want.Body.String())
	}
	if strings.Contains(rec.Body.String(), codeSecretsRawValue) || strings.Contains(rec.Body.String(), "line_text") {
		t.Errorf("empty page carries finding text: %q", rec.Body.String())
	}
	if got := db.queries.Load(); got != 3 {
		t.Errorf("statements = %d, want 3", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "secrets empty page")
}

// TestCodeSecretsOnCoreOrder pins core's answer order on the ON
// lane against the directly mounted handler's bytes: bad JSON,
// offset bounds, the unsupported finding kind, the documented
// non-canonical-selector 400 (Decision 8 divergence: prod
// resolves it, the dark lane has no Neo4j), the store failure
// fixed 500 with no backend leak, and the nil-reader 503 in
// core's own bytes.
func TestCodeSecretsOnCoreOrder(t *testing.T) {
	t.Parallel()

	boom := errors.New("permission denied hunter2")
	for _, tc := range []struct {
		name       string
		body       string
		queryErr   error
		status     int
		statements int32
	}{
		{"bad JSON", `{"repo_id":`, nil, http.StatusBadRequest, 0},
		{"negative offset", `{"repo_id":"repository:r1","offset":-1}`, nil, http.StatusBadRequest, 0},
		{"offset too large", `{"repo_id":"repository:r1","offset":10001}`, nil, http.StatusBadRequest, 0},
		{"unsupported kind", `{"repo_id":"repository:r1","finding_kinds":["nope"]}`, nil, http.StatusBadRequest, 0},
		{"non-canonical selector", codeSecretsParityBody, nil, http.StatusBadRequest, 1},
		{"name selector", `{"repo_id":"my-repo"}`, nil, http.StatusBadRequest, 1},
		{"store failure", codeSecretsCanonicalBody, boom, http.StatusInternalServerError, 1},
	} {
		for _, accept := range []string{EnvelopeMIME, "application/json"} {
			handler, db := codeSecretsScriptedHandler(t, true, []codeSecretsRow{codeSecretsVisibleRow}, tc.queryErr)
			_, production, core, counter := codeSecretsServer(t, handler, nil)
			want := codeSecretsReferenceAnswer(t, tc.body, accept, true, []codeSecretsRow{codeSecretsVisibleRow}, tc.queryErr)
			rec := serveCodeSecrets(production, codeSecretsPath, tc.body, accept)
			if rec.Code != tc.status || rec.Body.String() != want.Body.String() {
				t.Errorf("%s Accept %q: %d %q, want %d %q", tc.name, accept, rec.Code, rec.Body.String(), tc.status, want.Body.String())
			}
			if strings.Contains(rec.Body.String(), "hunter2") {
				t.Errorf("%s: backend text leaked: %q", tc.name, rec.Body.String())
			}
			if got := db.queries.Load(); got != tc.statements {
				t.Errorf("%s Accept %q: statements = %d, want %d", tc.name, accept, got, tc.statements)
			}
			if core.hits != 0 {
				t.Errorf("%s: core hits = %d, want 0", tc.name, core.hits)
			}
			counter.AssertZero(t, tc.name)
		}
	}

	// The non-canonical divergence names the selector, in core's text.
	handler, _ := codeSecretsScriptedHandler(t, true, []codeSecretsRow{codeSecretsVisibleRow}, nil)
	_, production, _, _ := codeSecretsServer(t, handler, nil)
	rec := serveCodeSecrets(production, codeSecretsPath, codeSecretsParityBody, "")
	if !strings.Contains(rec.Body.String(), `did not match any indexed repository`) {
		t.Errorf("divergence body = %q, want core's selector 400", rec.Body.String())
	}

	// A lane wired with a literal-nil reader (the boot's missing-DSN
	// posture) answers core's own store-unavailable 503.
	nilHandler := codeSecretsHandler(t, nil)
	_, production, core, _ := codeSecretsServer(t, nilHandler, nil)
	rec = serveCodeSecrets(production, codeSecretsPath, codeSecretsCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "hardcoded secret investigation backend is unavailable") || rec.Header().Get("Retry-After") != "" {
		t.Errorf("nil reader = %d %q Retry-After %q, want core's permanent 503", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if core.hits != 0 {
		t.Errorf("nil reader: core hits = %d, want 0", core.hits)
	}
}

// TestCodeSecretsLegacyScanLabelsIdenticalRows pins the F4
// readiness behavior: while the side table is not published
// ready the lane serves the legacy content scan and labels it,
// with identical finding rows to the side-table read.
func TestCodeSecretsLegacyScanLabelsIdenticalRows(t *testing.T) {
	t.Parallel()

	side, _ := codeSecretsScriptedHandler(t, true, []codeSecretsRow{codeSecretsVisibleRow}, nil)
	sideRef := codeSecretsReferenceAnswer(t, codeSecretsCanonicalBody, "", true, []codeSecretsRow{codeSecretsVisibleRow}, nil)
	legacy, legacyDB := codeSecretsScriptedHandler(t, false, []codeSecretsRow{codeSecretsVisibleRow}, nil)
	_, production, core, _ := codeSecretsServer(t, legacy, nil)
	rec := serveCodeSecrets(production, codeSecretsPath, codeSecretsCanonicalBody, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy = %d %q, want the labeled 200", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"read_path":"legacy_scan"`) {
		t.Errorf("legacy body lacks the read-path label: %q", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "secret-line index is not published ready") {
		t.Errorf("legacy body lacks the slow-path limitation: %q", rec.Body.String())
	}
	if got := legacyDB.queries.Load(); got != 2 {
		t.Errorf("legacy statements = %d, want 2 (readiness, rows; no snapshot)", got)
	}
	if strings.Contains(rec.Body.String(), codeSecretsRawValue) {
		t.Errorf("legacy body leaks the raw secret line_text: %q", rec.Body.String())
	}
	// Identical findings on both paths: decode both answers and
	// compare the findings arrays, which carry every finding
	// field the lane can emit.
	var legacyDoc, sideDoc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &legacyDoc); err != nil {
		t.Fatalf("legacy body is not JSON: %v", err)
	}
	if err := json.Unmarshal(sideRef.Body.Bytes(), &sideDoc); err != nil {
		t.Fatalf("side-table body is not JSON: %v", err)
	}
	legacyFindings, _ := json.Marshal(legacyDoc["findings"])
	sideFindings, _ := json.Marshal(sideDoc["findings"])
	if string(legacyFindings) != string(sideFindings) {
		t.Errorf("legacy findings %s, want the side-table findings %s", legacyFindings, sideFindings)
	}
	_ = side
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeSecretsOnUnconfiguredFailsClosed pins the two
// unconfigured shapes: no handler attached (the dest local 503)
// and no core origin (the standing local 503), both with zero
// statements and zero core contact.
func TestCodeSecretsOnUnconfiguredFailsClosed(t *testing.T) {
	t.Parallel()

	_, production, core, _ := codeSecretsServer(t, nil, nil)
	rec := serveCodeSecrets(production, codeSecretsPath, codeSecretsCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no handler = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("no handler: core hits = %d, want 0", core.hits)
	}

	handler, db := codeSecretsScriptedHandler(t, true, []codeSecretsRow{codeSecretsVisibleRow}, nil)
	srv := NewServer("", skeletonTestKey).WithCodeSecretsCompute(true).WithCodeSecretsHandler(handler)
	rec = serveCodeSecrets(srv.Handler(DefaultV0Sunset), codeSecretsPath, codeSecretsCanonicalBody, "")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no origin = %d %q, want the permanent 503", rec.Code, rec.Body.String())
	}
	if db.queries.Load() != 0 {
		t.Errorf("no origin: statements = %d, want 0", db.queries.Load())
	}
}

// TestCodeSecretsDenyBranch pins the family authorizer deny: the
// documented 403 with zero statements and zero core contact (the
// D8 hookup branch, reached only through the As seam today). The
// deny carries no finding bytes: nothing stored was read.
func TestCodeSecretsDenyBranch(t *testing.T) {
	t.Parallel()

	handler, db := codeSecretsScriptedHandler(t, true, []codeSecretsRow{codeSecretsVisibleRow}, nil)
	srv, _, core, _ := codeSecretsServer(t, handler, nil)
	rec := httptest.NewRecorder()
	srv.serveCodeSecretsLocalAs(rec, codeSecretsRequest(codeSecretsPath, codeSecretsCanonicalBody, ""), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeSecretsFamilyDenyMessage) {
		t.Errorf("deny = %d %q, want the family 403", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "findings") || strings.Contains(rec.Body.String(), codeSecretsRawValue) {
		t.Errorf("deny body carries finding bytes: %q", rec.Body.String())
	}
	if db.queries.Load() != 0 || core.hits != 0 {
		t.Errorf("deny: statements %d core hits %d, want 0 and 0", db.queries.Load(), core.hits)
	}
}
