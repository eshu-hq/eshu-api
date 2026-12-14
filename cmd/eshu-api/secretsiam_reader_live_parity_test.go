// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"reflect"
	"slices"
	"strconv"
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

// What a census target must answer. Each target declares one, so a
// filter that later matches nothing cannot pass as empty == empty.
const (
	secretsIAMLiveData     = "200 data"
	secretsIAMLiveEmpty    = "200 empty"
	secretsIAMLiveRefused  = "400"
	secretsIAMLiveUnrouted = "404"
)

// secretsIAMLiveTarget is one census request and its declared answer.
type secretsIAMLiveTarget struct{ path, want string }

// secretsIAMLiveOutcome names what an answer carried. A 200 is data or
// empty only on positive evidence: a list count, or for posture-summary
// a bucket or a null bucket array.
func secretsIAMLiveOutcome(got documentationLiveAnswer) string {
	switch {
	case got.code != http.StatusOK:
		return strconv.Itoa(got.code)
	case strings.Contains(got.body, `"count":0,`),
		strings.Contains(got.body, `"identity_trust_chains_by_state":null`):
		return secretsIAMLiveEmpty
	case strings.Contains(got.body, `"count":`):
		return secretsIAMLiveData
	default:
		return "200 unrecognized"
	}
}

// requireSecretsIAMDifferentialRan fails unless every census target was
// compared in both Accept shapes. A -run pattern that picks one subtest
// is exempt; the CI selector names no subtest.
func requireSecretsIAMDifferentialRan(t *testing.T, compared int) {
	t.Helper()
	if run := flag.Lookup("test.run"); run != nil && strings.Contains(run.Value.String(), "/") {
		return
	}
	if want := 2 * len(secretsIAMLiveTargets()); compared != want {
		t.Errorf("secrets/IAM differential compared %d answers, want %d: the comparison with the pinned library did not run in full", compared, want)
	}
}

// requireSecretsIAMParityLive runs the differential subtests and returns
// how many answers it compared with core.
func requireSecretsIAMParityLive(t *testing.T, db *retireLiveDB, role liveRole) (compared int) {
	t.Helper()
	dest := findingsLiveServerWithDSN(t, documentationLiveRoleDSN(db, role, "UTC"), role, &fakeGraphFactory{})
	core := findingsLiveCoreMux(t, db, "UTC", secretsIAMLiveCoreGraph(t))

	t.Run("dest answers byte-equal core on the census set", func(t *testing.T) {
		outcomes := map[string]int{}
		data, empty := map[string]int{}, map[string]int{}
		targets := secretsIAMLiveTargets()
		for _, target := range targets {
			for _, accept := range []string{"", api.EnvelopeMIME} {
				got := documentationLiveServe(dest, target.path, accept, nil)
				want := documentationLiveServe(core, target.path, accept, nil)
				compared++
				if got != want {
					t.Errorf("%s accept=%q:\n dest %+v\n core %+v", target.path, accept, got, want)
				}
				outcome := secretsIAMLiveOutcome(got)
				if outcome != target.want {
					t.Errorf("%s accept=%q answered %s, want %s: %s", target.path, accept, outcome, target.want, got.body)
				}
				outcomes[outcome]++
				route, _, _ := strings.Cut(strings.TrimPrefix(target.path, secretsIAMLiveBase), "?")
				switch outcome {
				case secretsIAMLiveData:
					data[route]++
				case secretsIAMLiveEmpty:
					empty[route]++
				}
			}
		}
		for _, want := range []string{secretsIAMLiveData, secretsIAMLiveEmpty, secretsIAMLiveRefused, secretsIAMLiveUnrouted} {
			if outcomes[want] == 0 {
				t.Errorf("no target answered %s: the census set lost an outcome (outcomes %v)", want, outcomes)
			}
		}
		for _, route := range secretsIAMLiveListRoutes {
			if data[route] == 0 || empty[route] == 0 {
				t.Errorf("%s: %d data and %d empty 200s, want both", route, data[route], empty[route])
			}
		}
		t.Logf("differential: %d targets x 2 Accept shapes, outcomes %v", len(targets), outcomes)
	})

	t.Run("seeded rows reach the wire shaped", func(t *testing.T) {
		requireSecretsIAMShapedRows(t, dest)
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
	return compared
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

// secretsIAMLiveTargets is the live subset of the census differential
// request set (docs/decisions/secrets-iam-census.md "Handler-valid
// differential request set") over the live seed's identifiers, plus
// every findingsLiveTargets entry (each of which expects rows). It
// omits the scoped 403 rows, which no eshu-api test produces, and the
// 500 or decode-failure rows and the /api/v1 alias, which
// TestSecretsIAMParityEmptyAndFailure and TestSecretsIAMParityShaped
// cover in memory.
func secretsIAMLiveTargets() []secretsIAMLiveTarget {
	s := "scope_id=" + findingsLiveScope
	var out []secretsIAMLiveTarget
	add := func(want string, suffixes ...string) {
		for _, suffix := range suffixes {
			out = append(out, secretsIAMLiveTarget{secretsIAMLiveBase + suffix, want})
		}
	}
	for _, route := range secretsIAMLiveListRoutes {
		add(secretsIAMLiveData, route+"?"+s+"&limit=10", route+"?"+s+"&limit=1", route+"?"+s+"&limit=200")
		add(secretsIAMLiveEmpty, route+"?scope_id=nope&limit=10")
		add(secretsIAMLiveRefused, route+"?"+s, route+"?"+s+"&limit=0", route+"?"+s+"&limit=201",
			route+"?"+s+"&limit=x", route+"?limit=10", route)
		add(secretsIAMLiveUnrouted, route+"/?"+s+"&limit=10", route+"/extra?"+s+"&limit=10")
	}
	add(secretsIAMLiveData,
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
		"posture-summary?"+s,
	)
	add(secretsIAMLiveEmpty, "posture-summary?scope_id=nope")
	add(secretsIAMLiveRefused, "posture-summary", "posture-summary?scope_id=%20")
	for target := range findingsLiveTargets() {
		if !slices.ContainsFunc(out, func(have secretsIAMLiveTarget) bool { return have.path == target }) {
			out = append(out, secretsIAMLiveTarget{target, secretsIAMLiveData})
		}
	}
	return out
}

// secretsIAMLiveShapedRow is the seed's first row of one list route as
// the wire must carry it: every key the route decodes, no more.
type secretsIAMLiveShapedRow struct{ list, idKey, row string }

// secretsIAMLiveShapedRows keys the expected -a rows by list route. An
// optional key whose seed spelling is wrong would be omitted by dest and
// core alike, so the differential alone cannot see it.
func secretsIAMLiveShapedRows() map[string]secretsIAMLiveShapedRow {
	return map[string]secretsIAMLiveShapedRow{
		"identity-trust-chains": {"identity_trust_chains", "chain_id", `{"chain_id":"fl-chain-a","state":"exact",
			"confidence":"high","service_account_join_key":"sa-1","workload_object_id":"wl-1","workload_kind":"Déploiement",
			"iam_role_fingerprint":"role-1","vault_role_join_key":"vr-1","vault_mount_join_key":"kv-1",
			"vault_policy_join_keys":["pol-1","pol-2"],"vault_role_name":"payments-role",
			"vault_mount_path":"auth/kubernetes/","vault_policy_names":["pol-1"],
			"evidence_fact_ids":["ev-1"],"missing_evidence":["trust_policy"],
			"source_scopes":["src-s"],"source_generations":["src-g"]}`},
		"privilege-posture-observations": {"privilege_posture_observations", "observation_id", `{"observation_id":"fl-obs-a",
			"risk_type":"external_trust","severity":"high","state":"open","confidence":"high","subject_fingerprint":"subj-1",
			"reason":"rôle <wild> & open","evidence_fact_ids":["ev-2"]}`},
		"secret-access-paths": {"secret_access_paths", "path_id", `{"path_id":"fl-path-a","chain_id":"fl-chain-a","state":"exact",
			"confidence":"high","kv_path_fingerprint":"kvp-1","vault_mount_join_key":"kv-1","vault_policy_join_key":"pol-1",
			"capabilities":["read","écrire"],"evidence_fact_ids":["ev-3"]}`},
		"posture-gaps": {"posture_gaps", "gap_id", `{"gap_id":"fl-gap-a","gap_type":"missing_binding","state":"open",
			"reason":"liaison manquée","service_account_join_key":"sa-1","evidence_fact_ids":["ev-4"],
			"missing_evidence":["binding"],"unsupported_layers":["vault"]}`},
	}
}

// requireSecretsIAMShapedRows compares each route's served -a row, key
// for key, with the row the seed must produce.
func requireSecretsIAMShapedRows(t *testing.T, dest http.Handler) {
	t.Helper()
	for route, shaped := range secretsIAMLiveShapedRows() {
		got := documentationLiveServe(dest, secretsIAMLiveBase+route+"?scope_id="+findingsLiveScope+"&limit=10", "", nil)
		if got.code != http.StatusOK {
			t.Fatalf("%s = %d %s, want 200", route, got.code, got.body)
		}
		var want map[string]any
		if err := json.Unmarshal([]byte(shaped.row), &want); err != nil {
			t.Fatalf("%s: expected row: %v", route, err)
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal([]byte(got.body), &body); err != nil {
			t.Fatalf("%s: body %s: %v", route, got.body, err)
		}
		var rows []map[string]any
		if err := json.Unmarshal(body[shaped.list], &rows); err != nil {
			t.Fatalf("%s: %q rows in %s: %v", route, shaped.list, got.body, err)
		}
		i := slices.IndexFunc(rows, func(row map[string]any) bool { return row[shaped.idKey] == want[shaped.idKey] })
		if i < 0 {
			t.Errorf("%s = %s, want the %v row", route, got.body, want[shaped.idKey])
			continue
		}
		if !reflect.DeepEqual(rows[i], want) {
			t.Errorf("%s row:\n got %v\n want %v", route, rows[i], want)
		}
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
