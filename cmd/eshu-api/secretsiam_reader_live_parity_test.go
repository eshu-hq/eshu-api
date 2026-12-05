// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// The secrets/IAM differential over real PostgreSQL (eshu-hq/eshu-api#269,
// #270, #272, #273, and the PG legs of #271), run from
// TestFindingsReaderLive over its scratch database and reader role. Dest
// is the real boot reading as the least-privilege role; core is the
// pinned library mux over the same database as the fixture superuser.
// Both sessions pin TimeZone UTC. posture-summary also needs a graph:
// both sides get the same empty fake, so only its five PostgreSQL
// statements are differenced there (TestSecretsIAMSummaryCombinedLive
// serves the real graph leg).

const secretsIAMLiveBase = "/api/v0/secrets-iam/"

// secretsIAMLiveListRoutes are the four PostgreSQL-only routes.
var secretsIAMLiveListRoutes = []string{
	"identity-trust-chains", "privilege-posture-observations", "secret-access-paths", "posture-gaps",
}

// requireSecretsIAMParityLive runs the differential subtests.
func requireSecretsIAMParityLive(t *testing.T, db *retireLiveDB, role liveRole) {
	t.Helper()
	dest := findingsLiveServerWithDSN(t, documentationLiveRoleDSN(db, role, "UTC"), role, &fakeGraphFactory{})
	core := findingsLiveCoreMux(t, db, "UTC", secretsIAMLiveCoreGraph(t))

	t.Run("dest answers byte-equal core on the census set", func(t *testing.T) {
		classes := map[int]int{}
		data, empty := map[string]int{}, map[string]int{}
		targets := secretsIAMLiveTargets()
		for _, target := range targets {
			for _, accept := range []string{"", api.EnvelopeMIME} {
				got := documentationLiveServe(dest, target, accept, nil)
				want := documentationLiveServe(core, target, accept, nil)
				if got != want {
					t.Errorf("%s accept=%q:\n dest %+v\n core %+v", target, accept, got, want)
				}
				classes[got.code]++
				route, _, _ := strings.Cut(strings.TrimPrefix(target, secretsIAMLiveBase), "?")
				switch {
				case got.code != http.StatusOK:
				case strings.Contains(got.body, `"count":0,`):
					empty[route]++
				default:
					data[route]++
				}
			}
		}
		for _, code := range []int{http.StatusOK, http.StatusBadRequest, http.StatusNotFound} {
			if classes[code] == 0 {
				t.Errorf("no target answered %d: the census set lost a status class (classes %v)", code, classes)
			}
		}
		if len(classes) != 3 {
			t.Errorf("status classes = %v, want only 200, 400, and 404", classes)
		}
		for _, route := range secretsIAMLiveListRoutes {
			if data[route] == 0 || empty[route] == 0 {
				t.Errorf("%s: %d data and %d empty 200s, want both", route, data[route], empty[route])
			}
		}
		t.Logf("differential: %d targets x 2 Accept shapes, classes %v", len(targets), classes)
	})

	t.Run("seeded rows reach the wire shaped", func(t *testing.T) {
		for route, wants := range secretsIAMLiveShapedWants() {
			got := documentationLiveServe(dest, secretsIAMLiveBase+route+"?scope_id="+findingsLiveScope+"&limit=10", "", nil)
			if got.code != http.StatusOK {
				t.Fatalf("%s = %d %s, want 200", route, got.code, got.body)
			}
			for _, w := range wants {
				if !strings.Contains(got.body, w) {
					t.Errorf("%s = %s, want it to contain %s", route, got.body, w)
				}
			}
		}
	})

	t.Run("one dest store span per statement", func(t *testing.T) {
		requireSecretsIAMStoreSpans(t, dest)
	})

	// The secrets/IAM statements select fact_id and the jsonb payload,
	// never a timestamp, so TimeZone cannot move a byte here as it does
	// for documentation. client_encoding is the reader session setting
	// that can: the payload text arrives as LATIN1 bytes and the JSON
	// decode replaces each non-ASCII byte. It proves the differential
	// sees a reader-session difference.
	t.Run("a reader session setting changes bytes and the differential sees it", func(t *testing.T) {
		eastern := findingsLiveServerWithDSN(t, documentationLiveRoleDSN(db, role, "America/New_York"), role, &fakeGraphFactory{})
		latin := findingsLiveServerWithDSN(t, db.dsn(role.name, role.password,
			map[string]string{"sslmode": "disable", "timezone": "UTC", "client_encoding": "LATIN1"}), role, &fakeGraphFactory{})
		for _, route := range secretsIAMLiveListRoutes {
			target := secretsIAMLiveBase + route + "?scope_id=" + findingsLiveScope + "&limit=10"
			want := documentationLiveServe(core, target, "", nil)
			if got := documentationLiveServe(eastern, target, "", nil); got != want {
				t.Errorf("%s: a reader in another TimeZone changed bytes:\n got %+v\n core %+v", route, got, want)
			}
			got := documentationLiveServe(latin, target, "", nil)
			if got.code != http.StatusOK || !strings.Contains(got.body, "\ufffd") {
				t.Errorf("%s: LATIN1 reader = %d %s, want a 200 carrying replacement characters", route, got.code, got.body)
			}
			if got == want {
				t.Errorf("%s: a LATIN1 reader answered core's bytes: the differential cannot see this difference", route)
			}
		}
	})
}

// secretsIAMLiveCoreGraph is the core side's graph: the same empty fake
// dest boots with, behind the same findings-lane runner.
func secretsIAMLiveCoreGraph(t *testing.T) coreserve.GraphQuery {
	t.Helper()
	source, err := graphread.NewSource(&fakeGraphFactory{}, fakeStatusGraphConfig(t))
	if err != nil {
		t.Fatalf("graphread.NewSource: %v", err)
	}
	t.Cleanup(func() { _ = source.Close(context.Background()) })
	return source.QueryRunner().ForFindingsLane()
}

// secretsIAMLiveTargets is the census differential request set
// (docs/decisions/secrets-iam-census.md "Handler-valid differential
// request set") over the live seed's identifiers, plus every
// findingsLiveTargets entry.
func secretsIAMLiveTargets() []string {
	s := "scope_id=" + findingsLiveScope
	var out []string
	add := func(suffixes ...string) {
		for _, suffix := range suffixes {
			out = append(out, secretsIAMLiveBase+suffix)
		}
	}
	for _, route := range secretsIAMLiveListRoutes {
		add(route+"?"+s+"&limit=10", route+"?"+s+"&limit=1", route+"?"+s+"&limit=200",
			route+"?scope_id=nope&limit=10",
			route+"?"+s, route+"?"+s+"&limit=0", route+"?"+s+"&limit=201", route+"?"+s+"&limit=x",
			route+"?limit=10", route,
			route+"/?"+s+"&limit=10", route+"/extra?"+s+"&limit=10")
	}
	add(
		"identity-trust-chains?chain_id=fl-chain-a&limit=10",
		"identity-trust-chains?workload_object_id=wl-1&limit=10",
		"identity-trust-chains?service_account_join_key=sa-1&limit=10",
		"identity-trust-chains?iam_role_fingerprint=role-1&limit=10",
		"identity-trust-chains?"+s+"&state=exact&limit=10",
		"identity-trust-chains?"+s+"&after_chain_id=fl-chain-a&limit=10",
		"privilege-posture-observations?observation_id=fl-obs-a&limit=10",
		"privilege-posture-observations?"+s+"&risk_type=wildcard&severity=low&state=open&limit=10",
		"privilege-posture-observations?"+s+"&after_observation_id=fl-obs-a&limit=10",
		"secret-access-paths?path_id=fl-path-a&limit=10",
		"secret-access-paths?chain_id=fl-chain-a&limit=10",
		"secret-access-paths?vault_mount_join_key=kv-1&limit=10",
		"secret-access-paths?"+s+"&state=exact&limit=10",
		"secret-access-paths?"+s+"&after_path_id=fl-path-a&limit=10",
		"posture-gaps?gap_id=fl-gap-a&limit=10",
		"posture-gaps?service_account_join_key=sa-1&limit=10",
		"posture-gaps?"+s+"&gap_type=missing_binding&state=open&limit=10",
		"posture-gaps?"+s+"&after_gap_id=fl-gap-a&limit=10",
		"posture-summary?"+s, "posture-summary?scope_id=nope", "posture-summary", "posture-summary?scope_id=%20",
	)
	for target := range findingsLiveTargets() {
		if !slices.Contains(out, target) {
			out = append(out, target)
		}
	}
	return out
}

// secretsIAMLiveShapedWants is what each list route's scope page must
// carry from the seed: every string-list column and a non-ASCII value.
func secretsIAMLiveShapedWants() map[string][]string {
	return map[string][]string{
		"identity-trust-chains": {
			`"workload_kind":"Déploiement"`, `"vault_policy_join_keys":["pol-1","pol-2"]`, `"evidence_fact_ids":["ev-1"]`,
			`"missing_evidence":["trust_policy"]`, `"source_scopes":["src-s"]`, `"source_generations":["src-g"]`,
		},
		"privilege-posture-observations": {
			`"reason":"rôle <wild> & open"`, `"subject_fingerprint":"subj-1"`, `"evidence_fact_ids":["ev-2"]`,
		},
		"secret-access-paths": {
			`"kv_path_fingerprint":"kvp-1"`, `"vault_policy_join_key":"pol-1"`, `"capabilities":["read","écrire"]`, `"evidence_fact_ids":["ev-3"]`,
		},
		"posture-gaps": {
			`"reason":"liaison manquée"`, `"evidence_fact_ids":["ev-4"]`, `"missing_evidence":["binding"]`, `"unsupported_layers":["vault"]`,
		},
	}
}

// requireSecretsIAMStoreSpans pins the "findings read" PostgreSQL spans
// per request: one per statement the library runs, none when it runs
// none. posture-summary's graph leg adds its own five graph spans.
func requireSecretsIAMStoreSpans(t *testing.T, dest http.Handler) {
	t.Helper()
	s := "scope_id=" + findingsLiveScope
	type want struct{ code, pg, graph int }
	wants := map[string]want{
		"posture-summary?" + s:          {http.StatusOK, 5, 5},
		"posture-summary?scope_id=nope": {http.StatusOK, 5, 5},
		"posture-summary":               {http.StatusBadRequest, 0, 0},
	}
	for _, route := range secretsIAMLiveListRoutes {
		wants[route+"?"+s+"&limit=10"] = want{http.StatusOK, 1, 0}
		wants[route+"?"+s+"&limit=1"] = want{http.StatusOK, 1, 0}
		wants[route+"?scope_id=nope&limit=10"] = want{http.StatusOK, 1, 0}
		wants[route+"?"+s] = want{http.StatusBadRequest, 0, 0}
		wants[route+"/extra?"+s+"&limit=10"] = want{http.StatusNotFound, 0, 0}
	}
	for suffix, w := range wants {
		rec := &storespans.RecordingStoreSpans{}
		if got := documentationLiveServe(dest, secretsIAMLiveBase+suffix, "", rec); got.code != w.code {
			t.Fatalf("%s = %d %s, want %d", suffix, got.code, got.body, w.code)
		}
		pg, graph := 0, 0
		for _, span := range rec.Snapshot() {
			switch {
			case span.Name == "findings read" && span.System == storespans.StoreSystemPostgreSQL && span.Operation == storespans.StoreOpRead:
				pg++
			case span.Name == graphread.FindingsSpanName:
				graph++
			default:
				t.Errorf("%s: unexpected span %+v", suffix, span)
			}
		}
		if pg != w.pg || graph != w.graph {
			t.Errorf("%s: %d findings read and %d graph spans, want %d and %d", suffix, pg, graph, w.pg, w.graph)
		}
	}
}
