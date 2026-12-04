// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// HEAD differential for the findings lane's flipped GETs. Go's ServeMux
// matches HEAD to a "GET ..." pattern, so each flag switch claims HEAD
// too. The runs go over real servers because net/http, not the handler,
// drops a HEAD body: a recorder would keep it.

import (
	"io"
	"net/http"
	"testing"
)

// headCase is one HEAD target and the status its GET answers over the
// same fixture.
type headCase struct {
	target string
	status int
}

// runFindingsHeadDifferential pins, per target and Accept shape, that
// the flag-ON HEAD and the flag-OFF forwarded HEAD answer the same
// status with an empty body, that ON never contacts core, and that OFF
// forwards exactly once. It also pins the one framing difference: ON
// sends Content-Length when core served directly does, and the
// forward sends none.
func runFindingsHeadDifferential(t *testing.T, library http.Handler, on FindingsFlags, cases []headCase) {
	t.Helper()
	coreHits := &countingLibrary{body: "unused"}
	coreServer := newLingerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.calls.Add(1)
		library.ServeHTTP(w, r)
	}))
	t.Cleanup(coreServer.Close)

	front := func(flags FindingsFlags) (*http.Client, string, *CoreCallCounter) {
		srv := NewServer(coreServer.URL, skeletonTestKey).WithFindingsFlags(flags).
			WithFindingsLibrary(library).WithFindingsDBReady(true).WithFindingsGraphReady(true)
		counter := InstallCoreCallCounter(srv)
		server := newLingerServer(t, srv.Handler(DefaultV0Sunset))
		t.Cleanup(server.Close)
		return server.Client(), server.URL, counter
	}
	onClient, onURL, onCounter := front(on)
	offClient, offURL, offCounter := front(FindingsFlags{})

	head := func(client *http.Client, url, accept string) (int, string, bool) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, url, nil)
		if err != nil {
			t.Fatalf("new request %s: %v", url, err)
		}
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		req.Header.Set(correlationHeader, "parity-correlation")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("HEAD %s: %v", url, err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("HEAD %s: read body: %v", url, err)
		}
		return resp.StatusCode, string(body), resp.Header.Get("Content-Length") != ""
	}

	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			name := "HEAD " + tc.target + " accept=" + accept
			_, _, directLength := head(coreServer.Client(), coreServer.URL+tc.target, accept)
			before := coreHits.callCount()
			status, body, length := head(onClient, onURL+tc.target, accept)
			if status != tc.status || body != "" {
				t.Errorf("%s: ON = %d %q, want %d and an empty body", name, status, body, tc.status)
			}
			if length != directLength {
				t.Errorf("%s: ON Content-Length present = %v, core-direct %v", name, length, directLength)
			}
			if got := coreHits.callCount(); got != before {
				t.Errorf("%s: ON core-origin hits %d -> %d, want none", name, before, got)
			}
			status, body, length = head(offClient, offURL+tc.target, accept)
			if length {
				t.Errorf("%s: OFF forward sent Content-Length, want none", name)
			}
			if status != tc.status || body != "" {
				t.Errorf("%s: OFF = %d %q, want %d and an empty body", name, status, body, tc.status)
			}
			if got := coreHits.callCount(); got != before+1 {
				t.Errorf("%s: OFF core-origin hits %d -> %d, want exactly one forward", name, before, got)
			}
		}
	}
	onCounter.AssertZero(t, "findings HEAD with the flag on")
	if got, want := offCounter.Calls(), 2*len(cases); got != want {
		t.Errorf("OFF counted core calls = %d, want %d", got, want)
	}
}

// TestDocumentationParityHead runs HEAD over the six documentation
// targets.
func TestDocumentationParityHead(t *testing.T) {
	t.Parallel()

	statuses := []int{http.StatusNotFound, http.StatusOK, http.StatusOK, http.StatusOK, http.StatusOK, http.StatusNotFound}
	var cases []headCase
	for i, target := range documentationRouteTargets {
		cases = append(cases, headCase{target, statuses[i]})
	}
	fake := &documentationFakeDB{}
	runFindingsHeadDifferential(t, documentationMux(t, fake), FindingsFlags{Documentation: true}, cases)
	if fake.queries.Load() == 0 {
		t.Fatal("the HEAD differential ran no store statement: the parity is vacuous")
	}
}

// TestSecretsIAMParityHead runs HEAD over the four list reads.
func TestSecretsIAMParityHead(t *testing.T) {
	t.Parallel()

	var cases []headCase
	for _, path := range []string{
		secretsIAMIdentityTrustChainsPath, secretsIAMPostureGapsPath,
		secretsIAMPrivilegePostureObservationsPath, secretsIAMSecretAccessPathsPath,
	} {
		cases = append(cases, headCase{path + "?scope_id=S&limit=10", http.StatusOK})
	}
	fake := secretsIAMSeed()
	runFindingsHeadDifferential(t, secretsIAMSeededMux(t, fake), FindingsFlags{SecretsIAM: true}, cases)
	if fake.queries.Load() == 0 {
		t.Fatal("the HEAD differential ran no store statement: the parity is vacuous")
	}
}

// TestSecretsIAMSummaryParityHead runs HEAD over posture-summary, the
// graph-legged route.
func TestSecretsIAMSummaryParityHead(t *testing.T) {
	t.Parallel()

	db, graph := secretsIAMSummarySeed(), &secretsIAMGraphFake{}
	runFindingsHeadDifferential(t, secretsIAMSummaryMux(t, db, graph), FindingsFlags{SecretsIAM: true},
		[]headCase{{secretsIAMPostureSummaryTarget, http.StatusOK}})
	if stmts, _ := graph.recorded(); len(stmts) == 0 || db.queries.Load() == 0 {
		t.Fatal("the HEAD differential reached neither store: the parity is vacuous")
	}
}

// TestIaCParityHead runs HEAD over the IaC lane's one flipped GET,
// resources, and its slash twin. The four flipped POSTs register as
// "POST ..." patterns, which ServeMux never matches to HEAD.
func TestIaCParityHead(t *testing.T) {
	t.Parallel()

	fake, graph := iacSeed(), &iacGraphFake{}
	runFindingsHeadDifferential(t, iacSeededMux(t, fake, graph), FindingsFlags{IaC: true}, []headCase{
		{iacResourcesPath + "?limit=10", http.StatusOK},
		{iacResourcesPath + "?limit=0", http.StatusBadRequest},
		{iacResourcesPath + "/?limit=10", http.StatusNotFound},
	})
	if fake.queries.Load() == 0 || graph.calls.Load() == 0 {
		t.Fatal("the HEAD differential reached neither store: the parity is vacuous")
	}
}
