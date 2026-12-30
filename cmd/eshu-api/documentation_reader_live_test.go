// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// TestDocumentationReaderLive is the documentation lane's live proof
// (eshu-hq/eshu-api#213–#218, census
// docs/decisions/documentation-census.md): a scratch database
// bootstrapped by core at the pinned parent, one login role holding
// only findingsread.Grants (plus the schema probe rows every reader
// fixture grants), and the real boot (applyFindingsLanes with
// documentation compute lane on) serving through the binary's full
// handler. It proves:
//
//   - parity: every census differential request answers byte-identical
//     status, body, Content-Type, and Retry-After, in both Accept
//     shapes, to the pinned library mux over the same database as the
//     fixture superuser — 200 data, 200
//     empty, 400, 403, and 404 rows included, and the count/inventory
//     generation drift copied, not fixed;
//   - spans: each statement the library runs emits one dest
//     postgresql/read store span, pinned per route at the census
//     statement counts (count 4, inventory 1, packets 1, facts?repo= 3:
//     the Q4 lookup, the Q5 page, and the Q8 empty-scope label);
//   - least privilege by body: revoking any one of the 19 documentation
//     census columns changes at least one answer's bytes, and a revoked
//     ingestion_scopes.source_key changes facts?repo= while it still
//     answers 200 (the census's silent degradation);
//   - TimeZone: the reader's session TimeZone comes from its DSN alone;
//     a reader DSN that names another zone renders different
//     observed_at offsets than core.
//
// It needs ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster;
// the live-postgres CI job selects it by name and fails on a skip.
func TestDocumentationReaderLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the documentation reader proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	grants := append(pgpools.ReadGrants(), adminmut.SchemaProbeGrants()...)
	role := db.createLoginRole(t, "dr", grants)
	seedDocumentationLive(t, db)

	dest, b := documentationLiveServer(t, documentationLiveRoleDSN(db, role, "UTC"))
	documentationLiveIdentity(t, b, role)
	core := documentationLiveCoreMux(t, db, "UTC")
	targets := documentationLiveTargets()

	t.Run("dest answers byte-equal core on the census set", func(t *testing.T) {
		classes := map[int]int{}
		for _, target := range targets {
			for _, accept := range []string{"", "application/eshu.envelope+json"} {
				got := documentationLiveServe(dest, target, accept, nil)
				want := documentationLiveServe(core, target, accept, nil)
				if got != want {
					t.Errorf("%s accept=%q:\n dest %+v\n core %+v", target, accept, got, want)
				}
				classes[got.code]++
			}
		}
		for _, code := range []int{http.StatusOK, http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound} {
			if classes[code] == 0 {
				t.Errorf("no target answered %d: the census set lost a status class (classes %v)", code, classes)
			}
		}
	})

	t.Run("seeded answers carry the census semantics", func(t *testing.T) {
		const base = "/api/v0/documentation/"
		for target, want := range map[string]struct {
			code     int
			contains []string
			excludes []string
		}{
			base + "findings?scope_id=s1":                               {200, []string{`"find_1"`, `"find_2"`}, []string{`"find_g1"`}},
			base + "findings?scope_id=s1&generation_id=g1":              {200, []string{`"find_g1"`}, []string{`"find_1"`}},
			base + "findings/count":                                     {200, []string{`"total_findings":2`}, nil},
			base + "findings/inventory?group_by=source_id":              {200, []string{`"value":"src1","count":2`}, nil},
			base + "findings/find_1/evidence-packet":                    {200, []string{`"pkt_1"`}, nil},
			base + "findings/find_2/evidence-packet":                    {403, []string{`source ACL denies the viewer`}, nil},
			base + "evidence-packets/pkt_1/freshness?packet_version=v1": {200, []string{`"freshness_state":"stale"`}, nil},
			base + "evidence-packets/pkt_2/freshness":                   {403, []string{`permission_denied`}, nil},
			base + "evidence-packets/nope/freshness":                    {404, []string{`not_found`}, nil},
			base + "facts?scope_id=s1":                                  {200, []string{`dl-src-1`, `dl-sec-1`, `+00:00`}, nil},
			base + "facts?source_system=docs":                           {200, []string{`dl-src-1`, `dl-sec-1`}, nil},
			base + "facts?source_system=nope":                           {200, nil, []string{`dl-src-1`, `dl-sec-1`}},
			base + "search?q=hello&scope_id=s1":                         {200, []string{`dl-src-1`, `hello runbook`}, nil},
			base + "search?source_system=docs":                          {200, []string{`dl-src-1`, `hello runbook`}, nil},
			base + "search?source_system=nope":                          {200, nil, []string{`dl-src-1`, `dl-sec-1`}},
			base + "search?q=hello&source_system=docs":                  {200, []string{`dl-src-1`, `hello runbook`}, nil},
			base + "search?q=hello&source_system=nope":                  {200, nil, []string{`dl-src-1`}},
		} {
			got := documentationLiveServe(dest, target, "", nil)
			if got.code != want.code {
				t.Errorf("%s = %d %s, want %d", target, got.code, got.body, want.code)
			}
			for _, w := range want.contains {
				if !strings.Contains(got.body, w) {
					t.Errorf("%s = %s, want it to contain %s", target, got.body, w)
				}
			}
			for _, w := range want.excludes {
				if strings.Contains(got.body, w) {
					t.Errorf("%s = %s, must not contain %s", target, got.body, w)
				}
			}
		}
	})

	t.Run("one dest store span per statement", func(t *testing.T) {
		const base = "/api/v0/documentation/"
		for target, want := range map[string]int{
			base + "findings/count":                     4,
			base + "findings/inventory":                 1,
			base + "findings/find_1/evidence-packet":    1,
			base + "evidence-packets/pkt_1/freshness":   1,
			base + "facts?repo=name1":                   3,
			base + "facts?scope_id=s2":                  2,
			base + "facts?scope_id=s1&generation_id=g1": 2,
			base + "findings?scope_id=s1":               1,
		} {
			rec := &storespans.RecordingStoreSpans{}
			if got := documentationLiveServe(dest, target, "", rec); got.code != http.StatusOK {
				t.Fatalf("%s = %d %s, want 200", target, got.code, got.body)
			}
			spans := rec.Snapshot()
			if len(spans) != want {
				t.Errorf("%s: %d store spans, want %d (one per statement)", target, len(spans), want)
			}
			for _, s := range spans {
				if s.Name != "pg read" || s.System != storespans.StoreSystemPostgreSQL || s.Operation != storespans.StoreOpRead {
					t.Errorf("%s: span %+v, want a findings read postgresql/read span", target, s)
				}
			}
		}
	})

	t.Run("every census column is necessary by body", func(t *testing.T) {
		requireDocumentationColumnNecessity(t, db, role, dest, targets)
	})

	t.Run("source_system filter prunes ingestion_scopes.source_system live", func(t *testing.T) {
		// #13599: revoking SELECT on ingestion_scopes.source_system must fail
		// the source_system-filtered reads rather than silently scanning
		// unpruned scopes, proving PostgreSQL executes the outer scope prune.
		db.exec(t, fmt.Sprintf(`REVOKE SELECT ("source_system") ON TABLE "public"."ingestion_scopes" FROM %q`, role.name))
		defer db.exec(t, fmt.Sprintf(`GRANT SELECT ("source_system") ON TABLE "public"."ingestion_scopes" TO %q`, role.name))
		for _, target := range []string{
			"/api/v0/documentation/facts?source_system=docs",
			"/api/v0/documentation/search?source_system=docs",
		} {
			if got := documentationLiveServe(dest, target, "", nil); got.code != http.StatusInternalServerError {
				t.Errorf("%s without ingestion_scopes.source_system = %d %s, want 500", target, got.code, got.body)
			}
		}
	})

	t.Run("a revoked source_key degrades facts?repo= silently", func(t *testing.T) {
		const target = "/api/v0/documentation/facts?repo=name1"
		before := documentationLiveServe(dest, target, "", nil)
		db.exec(t, fmt.Sprintf(`REVOKE SELECT ("source_key") ON TABLE "public"."ingestion_scopes" FROM %q`, role.name))
		after := documentationLiveServe(dest, target, "", nil)
		db.exec(t, fmt.Sprintf(`GRANT SELECT ("source_key") ON TABLE "public"."ingestion_scopes" TO %q`, role.name))
		if before.code != http.StatusOK || after.code != http.StatusOK {
			t.Fatalf("facts?repo= = %d then %d, want 200 both times (the lookup swallows its error)", before.code, after.code)
		}
		if before.body == after.body {
			t.Fatalf("facts?repo= answered the same body without source_key: the case no longer exposes the grant")
		}
	})

	t.Run("session TimeZone follows the reader DSN", func(t *testing.T) {
		const target = "/api/v0/documentation/facts?scope_id=s1"
		eastern, _ := documentationLiveServer(t, documentationLiveRoleDSN(db, role, "America/New_York"))
		got := documentationLiveServe(eastern, target, "", nil)
		want := documentationLiveServe(core, target, "", nil)
		if got.code != http.StatusOK || !strings.Contains(got.body, "-05:00") {
			t.Fatalf("eastern reader = %d %s, want observed_at rendered at -05:00", got.code, got.body)
		}
		if got == want {
			t.Fatalf("a reader in another TimeZone answered core's UTC bytes: the offset no longer follows the session")
		}
		easternCore := documentationLiveCoreMux(t, db, "America/New_York")
		if same := documentationLiveServe(easternCore, target, "", nil); same != got {
			t.Fatalf("same-zone dest and core differ:\n dest %s\n core %s", got.body, same.body)
		}
	})
}

// requireDocumentationColumnNecessity revokes each documentation census
// column in turn and requires at least one target's status or body to
// change, then re-grants and requires the baseline back. The
// assertion compares bodies, not statuses: the census found a missing
// grant that answers 200 with a different body.
func requireDocumentationColumnNecessity(t *testing.T, db *retireLiveDB, role liveRole, handler http.Handler, targets []string) {
	t.Helper()
	baseline := map[string]documentationLiveAnswer{}
	for _, target := range targets {
		baseline[target] = documentationLiveServe(handler, target, "", nil)
	}
	swept := 0
	for _, g := range laneGrants(t, "findings_doc") {
		if g.Kind != adminmut.ObjectTable {
			continue
		}
		for _, column := range g.Columns {
			swept++
			db.exec(t, fmt.Sprintf(`REVOKE SELECT (%q) ON TABLE "public".%q FROM %q`, column, g.Table, role.name))
			degraded := 0
			for _, target := range targets {
				if documentationLiveServe(handler, target, "", nil) != baseline[target] {
					degraded++
				}
			}
			db.exec(t, fmt.Sprintf(`GRANT SELECT (%q) ON TABLE "public".%q TO %q`, column, g.Table, role.name))
			if degraded == 0 {
				t.Errorf("%s.%s: every target answered byte-identically without the grant; the census grants a column nothing reads", g.Table, column)
			}
			for _, target := range targets {
				if got := documentationLiveServe(handler, target, "", nil); got != baseline[target] {
					t.Fatalf("%s.%s: baseline not restored for %s: %d %s", g.Table, column, target, got.code, got.body)
				}
			}
		}
	}
	if swept != 20 {
		t.Fatalf("swept %d census columns, want the 20 of the documentation census", swept)
	}
	t.Logf("column necessity sweep: swept %d census columns over %d targets", swept, len(targets))
}
