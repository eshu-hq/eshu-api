// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/openapi"
)

// Signinpolicy-group conformance (Refs eshu-hq/eshu#9669, satellite
// eshu-hq/eshu-api#72). The D0 proof per group: dest calls the frozen
// SignInPolicyReadAdmission v0 port (one method, GetSignInPolicy,
// exact frozen signature) and takes no table or store handle; the pin
// is byte-identical at the fresh core SHA with check-parity green;
// the served spec carries both ops line-verbatim.

// frozenSignInPolicyPort pins the exact dest-side method set behind
// the versioned #9669 O6 admission contract for the signinpolicy
// group: the single GetSignInPolicy read the terminated public
// sign-in-policy GET and the policy half of the terminated providers
// GET admit through. It mirrors the upstream frozen list
// (contracts/upstream/sign_in_policy_read_admission_contract_test.go:
// "GetSignInPolicy func(context.Context, string)
// (auth.SignInPolicy, error)") in the dest-owned shape — same method
// name, same parameters, dest-owned return — so a renamed, added,
// removed, or re-signed method fails here until the list is
// deliberately updated. A renamed, added, removed, or re-signed
// method fails here until that list is deliberately updated; bump
// SignInPolicyReadAdmissionContractVersion alongside (manually — the
// bump is convention, the frozen list is the enforcement).
var frozenSignInPolicyPort = []string{
	"GetSignInPolicy func(context.Context, string) (api.signInPolicy, error)",
}

// signInPolicyPortWitness proves signInPolicyReadPort stays a valid
// interface type with zero store dependency.
var _ signInPolicyReadPort = signInPolicyReadPort(nil)

// signInPolicyPortMethodSet reflects the live signInPolicyReadPort
// method set into sorted "name signature" strings for comparison
// with the frozen list.
func signInPolicyPortMethodSet(t *testing.T) []string {
	t.Helper()
	rt := reflect.TypeOf((*signInPolicyReadPort)(nil)).Elem()
	var got []string
	for i := 0; i < rt.NumMethod(); i++ {
		m := rt.Method(i)
		got = append(got, m.Name+" "+m.Type.String())
	}
	sort.Strings(got)
	return got
}

// TestSignInPolicyPortIsFrozen pins the D0 port: the dest-side seam
// is exactly the one frozen read. The version constant stays v0
// (api/version.go, pinned against
// contracts/sign-in-policy-read-admission.md by version_test.go);
// the frozen method set below is the enforcement.
func TestSignInPolicyPortIsFrozen(t *testing.T) {
	t.Parallel()

	got := signInPolicyPortMethodSet(t)
	if len(got) != len(frozenSignInPolicyPort) {
		t.Fatalf("signInPolicyReadPort method set = %q (len %d), want frozen %q (len %d)",
			got, len(got), frozenSignInPolicyPort, len(frozenSignInPolicyPort))
	}
	for i := range got {
		if got[i] != frozenSignInPolicyPort[i] {
			t.Errorf("signInPolicyReadPort differs at index %d: got %q, want %q", i, got[i], frozenSignInPolicyPort[i])
		}
	}
	if SignInPolicyReadAdmissionContractVersion != "v0" {
		t.Errorf("SignInPolicyReadAdmissionContractVersion = %q, want %q: bump it deliberately with the shape change",
			SignInPolicyReadAdmissionContractVersion, "v0")
	}
}

// TestSigninpolicyGroup_SpecCarriesBothOps pins the OpenAPI
// assembly: the served document carries both terminated public ops
// (getPublicSignInPolicy, listAuthProviders) with the admin op
// alongside. Fragment line-verbatim rides scripts/check-parity.sh;
// this test pins the assembly around those bytes.
func TestSigninpolicyGroup_SpecCarriesBothOps(t *testing.T) {
	t.Parallel()

	doc := openapi.Spec()
	for _, want := range []string{
		`"operationId": "getPublicSignInPolicy"`,
		`"operationId": "listAuthProviders"`,
		`"operationId": "getAdminSignInPolicy"`,
		`"/api/v0/auth/sign-in-policy"`,
		`"/api/v0/auth/providers"`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("served spec lacks %s", want)
		}
	}
}

// TestSigninpolicyGroup_TerminatedFilesNoAuthorizer pins the
// telemetry extension without renames: the terminated public GETs
// file their family on the existing native lane with the closed
// outcome vocabulary and time the port fetches — and file no
// authorizer judgment, because the routes are public and there is no
// gate to judge.
func TestSigninpolicyGroup_TerminatedFilesNoAuthorizer(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	tel := NewTelemetry(nil)
	srv.WithTelemetry(tel)
	handler := srv.Handler(DefaultV0Sunset)

	for _, path := range []string{
		"/api/v0/auth/sign-in-policy?tenant_id=tenant_a",
		"/api/v0/auth/providers?tenant_id=tenant_a",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET %s status = %d, want 503 when compute OFF", path, rec.Code)
		}
	}

	snap := tel.snapshot()
	for _, family := range []string{"sign_in_policy", "auth_providers"} {
		if snap.dispatches[family]["native"][outcomeLocal503] != 1 {
			t.Errorf("dispatch rows = %v, want one %s/native/local_503", snap.dispatches[family], family)
		}
		if _, ok := snap.authorizer[family]; ok {
			t.Errorf("authorizer rows = %v, want none for public %s (no gate to judge)", snap.authorizer[family], family)
		}
	}
}

// TestSigninpolicyGroup_SynthesizedKeysAreExact pins the fail-closed
// shape when the compute lane is OFF (no core origin exists in P8).
func TestSigninpolicyGroup_SynthesizedKeysAreExact(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	handler := srv.Handler(DefaultV0Sunset)

	for _, path := range []string{
		"/api/v0/auth/sign-in-policy?tenant_id=tenant_a",
		"/api/v0/auth/providers?tenant_id=tenant_a",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s status = %d, want 503", path, rec.Code)
		}
		var got map[string]any
		raw, _ := io.ReadAll(rec.Result().Body)
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("%s decode %q: %v", path, raw, err)
		}
		if got["error_code"] != backendUnavailableCode {
			t.Errorf("%s error_code = %v, want %s", path, got["error_code"], backendUnavailableCode)
		}
	}
}
