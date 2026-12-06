// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Dead-IaC local compute (#410, POST /api/v0/iac/dead behind
// ESHU_API_IAC_DEAD_COMPUTE): flag independence, PG-only readiness and
// Neo4j independence, RequireAuth 401 gate, fail-closed 503s, runtime
// P-READ store spans with zero Neo4j and zero core calls,
// DefaultTransport tripwire, /api/v1/iac/dead alias, differential
// byte-parity against coreserve.NewCoreServeMux (both materialized
// iac_reachability_rows and content_files fallback), 400 validation,
// 500 redaction, 501 profile fixture, and concurrent replica safety.

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const (
	iacDeadCanonicalPath = "/api/v0/iac/dead"
	iacDeadV1Path        = "/api/v1/iac/dead"
)

// iacDeadMaterializedSeed builds a scripted DB with materialized
// iac_reachability_rows and a repository catalog entry.
func iacDeadMaterializedSeed() *iacFakeDB {
	db := iacSeed()
	db.hasDeadRows = true
	db.deadRepos = []iacFakeDeadRepo{
		{id: "repository:r1", name: "infra-core", slug: "infra-core-slug", scopeID: "scope:r1"},
	}
	db.deadRows = []iacFakeDeadRow{
		{
			scopeID: "scope:r1", genID: "gen-1", repoID: "repository:r1",
			family: "terraform", artifactPath: "modules/unused/main.tf", artifactName: "unused",
			reachability: "unused", finding: "candidate_dead_iac", confidence: 0.92,
			evidence: `["no module references found"]`, limitations: `[]`,
		},
	}
	return db
}

// iacDeadFallbackSeed builds a scripted DB with no materialized rows
// and a bounded content_files set for ListRepoFilePaths/GetFileBodies.
func iacDeadFallbackSeed() *iacFakeDB {
	db := iacSeed()
	db.deadRepos = []iacFakeDeadRepo{
		{id: "repository:r2", name: "infra-fallback", slug: "infra-fallback-slug", scopeID: "scope:r2"},
	}
	db.deadFiles = map[string][]iacFakeDeadFile{
		"repository:r2": {
			{
				path: "modules/orphan/main.tf",
				content: `terraform { required_version = ">= 1.5.0" }
resource "aws_s3_bucket" "orphan" { bucket = "orphan-bucket" }`,
			},
		},
	}
	return db
}

func iacDeadServer(t *testing.T, library http.Handler, dbReady, graphReady bool) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	srv, handler, core, counter := iacServer(t, library, dbReady, graphReady)
	srv.WithFindingsFlags(FindingsFlags{IaCDead: true})
	return srv, handler, core, counter
}

// TestIaCDeadFlagIndependence pins flag isolation:
//   - IaCDead=true alone routes POST /api/v0/iac/dead (and /api/v1/iac/dead)
//     locally while the five ESHU_API_IAC_COMPUTE routes keep forwarding.
//   - IaCDead=false (even with all five sibling flags ON, including IaC=true)
//     forwards POST /api/v0/iac/dead and /api/v1/iac/dead byte-for-byte.
func TestIaCDeadFlagIndependence(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := iacDeadServer(t, library, true, false)

	for _, target := range []string{iacDeadCanonicalPath, iacDeadV1Path} {
		beforeLib, beforeCore := library.callCount(), core.hits
		rec := serveIaC(handler, iacRequest{"dead", http.MethodPost, target, iacDeadPayload}, "", nil)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` || library.callCount() != beforeLib+1 || core.hits != beforeCore {
			t.Fatalf("IaCDead=true %s = %d %q (lib %d->%d, core %d->%d), want local 200",
				target, rec.Code, rec.Body.String(), beforeLib, library.callCount(), beforeCore, core.hits)
		}
	}
	counter.AssertZero(t, "iac dead local serve")

	for _, in := range iacValidRequests() {
		beforeLib, beforeCore := library.callCount(), core.hits
		rec := serveIaC(handler, in, "", nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) ||
			core.hits != beforeCore+1 || library.callCount() != beforeLib {
			t.Errorf("IaCDead=true sibling %s = %d %q (core %d->%d, lib %d->%d), want core forward",
				in.name, rec.Code, rec.Body.String(), beforeCore, core.hits, beforeLib, library.callCount())
		}
	}

	offLib := &countingLibrary{body: `{"local":true}`}
	offCore := &stubCore{status: http.StatusOK, body: `{"relayed":"dead-off"}`}
	upstream := newLingerServer(t, offCore.handler())
	t.Cleanup(upstream.Close)
	offSrv := NewServer(upstream.URL, skeletonTestKey).
		WithFindingsFlags(FindingsFlags{
			Documentation: true, SecretsIAM: true, IaC: true,
			IaCDead: false, TerraformDrift: true, AWSRuntimeDrift: true,
		}).
		WithFindingsLibrary(offLib).WithFindingsDBReady(true).WithFindingsGraphReady(true)
	offCounter := InstallCoreCallCounter(offSrv)
	offHandler := offSrv.Handler(DefaultV0Sunset)

	for _, target := range []string{iacDeadCanonicalPath, iacDeadV1Path, iacDeadCanonicalPath + "/"} {
		before := offCore.hits
		rec := serveIaC(offHandler, iacRequest{"dead-off", http.MethodPost, target, iacDeadPayload}, "", nil)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":"dead-off"}` || offCore.hits != before+1 || offLib.callCount() != 0 {
			t.Errorf("IaCDead=false %s = %d %q (core %d->%d, lib %d), want byte-exact core forward",
				target, rec.Code, rec.Body.String(), before, offCore.hits, offLib.callCount())
		}
	}
	if got := offCounter.Calls(); got != 3 {
		t.Errorf("IaCDead=false core call counter = %d, want 3", got)
	}
}

// TestIaCDeadProofRead is the runtime P-READ proof over the real
// coreserve mux and production store span connector: both materialized
// and content-fallback paths emit PostgreSQL "findings read" spans and
// zero Neo4j spans with zero core calls; credential-less calls emit
// zero spans and zero core calls.
func TestIaCDeadProofRead(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		seed     *iacFakeDB
		body     string
		minSpans int
		maxSpans int
	}{
		"materialized":     {iacDeadMaterializedSeed(), iacDeadPayload, 3, 4},
		"content fallback": {iacDeadFallbackSeed(), `{"repo_ids":["repository:r2"],"limit":50}`, 5, 7},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			library := iacSeededMux(t, tc.seed, &iacGraphFake{})
			srv := NewServer("http://core.invalid", skeletonTestKey).
				WithFindingsFlags(FindingsFlags{IaCDead: true}).
				WithFindingsLibrary(library).WithFindingsDBReady(true)
			counter := InstallCoreCallCounter(srv)
			rec := &RecordingStoreSpans{}
			handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

			RunProof(t, handler, counter, rec, []ProofCase{
				{
					Name: name + " local success", Kind: ProofRead,
					Requests:     []ProofRequest{{Method: http.MethodPost, Path: iacDeadCanonicalPath, Credential: "valid", Body: tc.body}},
					WantStatuses: []int{http.StatusOK},
					WantSpans: []StoreSpanExpectation{
						{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: tc.minSpans, Max: tc.maxSpans},
						{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 0, Max: 0},
					},
				},
				{
					Name: name + " credential-less silence", Kind: ProofRead,
					Requests:     []ProofRequest{{Method: http.MethodPost, Path: iacDeadCanonicalPath, Credential: "missing", Body: tc.body}},
					WantStatuses: []int{http.StatusUnauthorized},
				},
			})
			for _, span := range rec.Snapshot() {
				if span.System != StoreSystemPostgreSQL || span.Name != "findings read" {
					t.Errorf("span %+v, want only postgresql findings read", span)
				}
			}
		})
	}
}

// TestIaCDeadProofPositiveControl pins that flag-OFF forwarding on the
// same server increments the CoreCallCounter by 1 with 0 library calls.
func TestIaCDeadProofPositiveControl(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	srv, handler, core, counter := iacDeadServer(t, library, true, false)
	srv.WithFindingsFlags(FindingsFlags{})
	rec := serveIaC(handler, iacRequest{"dead", http.MethodPost, iacDeadCanonicalPath, iacDeadPayload}, "", nil)
	if rec.Code != http.StatusOK || counter.Calls() != 1 || core.hits != 1 || library.callCount() != 0 {
		t.Fatalf("OFF = %d (counter %d, core %d, lib %d), want 200, 1, 1, 0", rec.Code, counter.Calls(), core.hits, library.callCount())
	}
}

// TestIaCDeadFlagOnKeepsAuthGate pins RequireAuth on POST /api/v0/iac/dead
// (and /api/v1/iac/dead) when ESHU_API_IAC_DEAD_COMPUTE is on: every
// credential other than the shared key answers local 401 with zero core
// contact and zero library calls.
func TestIaCDeadFlagOnKeepsAuthGate(t *testing.T) {
	t.Parallel()

	library := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := iacDeadServer(t, library, true, false)
	for name, headers := range map[string]map[string]string{
		"scoped bearer":   {"Authorization": "Bearer [REDACTED]"},
		"wrong key":       {"Authorization": "Bearer wrong-key"},
		"browser session": {"Cookie": "eshu_session=sess_123"},
		"junk cookie":     {"Cookie": "tracking=abc"},
		"credential-less": {"X-None": "1"},
	} {
		for _, target := range []string{iacDeadCanonicalPath, iacDeadV1Path} {
			rec := serveIaC(handler, iacRequest{"dead", http.MethodPost, target, iacDeadPayload}, "", headers)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s = %d %q, want 401", name, target, rec.Code, rec.Body.String())
			}
		}
	}
	emptySrv := NewServer("http://core.invalid", "").
		WithFindingsFlags(FindingsFlags{IaCDead: true}).
		WithFindingsLibrary(library).WithFindingsDBReady(true)
	if rec := serveIaC(emptySrv.Handler(DefaultV0Sunset), iacRequest{"dead", http.MethodPost, iacDeadCanonicalPath, iacDeadPayload}, "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("empty key = %d, want 401", rec.Code)
	}
	if core.hits != 0 || library.callCount() != 0 {
		t.Errorf("core %d library %d, want 0 and 0", core.hits, library.callCount())
	}
	counter.AssertZero(t, "iac dead auth gate")
}

// TestIaCDeadFailClosedAndGraphIndependence pins fail-closed local 503s,
// request budget expiry, PG deadline 500, and Neo4j independence.
func TestIaCDeadFailClosedAndGraphIndependence(t *testing.T) {
	t.Parallel()

	// Unconfigured core origin -> local 503 before touching library.
	noCoreLib := &countingLibrary{body: `{"local":true}`}
	noCoreSrv := NewServer("", skeletonTestKey).
		WithFindingsFlags(FindingsFlags{IaCDead: true}).
		WithFindingsLibrary(noCoreLib).WithFindingsDBReady(true)
	rec := serveIaC(noCoreSrv.Handler(DefaultV0Sunset), iacRequest{"dead", http.MethodPost, iacDeadCanonicalPath, iacDeadPayload}, "", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "core origin is not configured") || rec.Header().Get("Retry-After") != "" {
		t.Errorf("no core = %d %q Retry-After=%q, want local unconfigured-origin 503", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if noCoreLib.callCount() != 0 {
		t.Errorf("no core library calls = %d, want 0", noCoreLib.callCount())
	}

	// Nil library -> local 503, 0 core calls.
	_, nilLibHandler, nilLibCore, nilLibCounter := iacDeadServer(t, nil, true, true)
	rec = serveIaC(nilLibHandler, iacRequest{"dead", http.MethodPost, iacDeadCanonicalPath, iacDeadPayload}, "", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "findings compute is not configured") {
		t.Errorf("nil library = %d %q, want local 503", rec.Code, rec.Body.String())
	}
	if nilLibCore.hits != 0 {
		t.Errorf("nil library core hits = %d, want 0", nilLibCore.hits)
	}
	nilLibCounter.AssertZero(t, "iac dead nil library")

	// !findingsDBReady across canonical, slash twin, and v1 alias -> local 503, 0 core/library calls.
	for _, target := range []string{iacDeadCanonicalPath, iacDeadCanonicalPath + "/", iacDeadV1Path} {
		lib := &countingLibrary{body: `{"local":true}`}
		_, h, core, counter := iacDeadServer(t, lib, false, true)
		r := serveIaC(h, iacRequest{"dead", http.MethodPost, target, iacDeadPayload}, "", nil)
		if r.Code != http.StatusServiceUnavailable || !strings.Contains(r.Body.String(), "findings compute is not configured") || r.Header().Get("Retry-After") != "" {
			t.Errorf("db not ready %s = %d %q, want local 503", target, r.Code, r.Body.String())
		}
		if core.hits != 0 || lib.callCount() != 0 {
			t.Errorf("db not ready %s: core %d lib %d, want 0 and 0", target, core.hits, lib.callCount())
		}
		counter.AssertZero(t, "iac dead db not ready "+target)
	}

	// !findingsGraphReady MUST NOT 503 POST /api/v0/iac/dead (PG-only!).
	realMux := iacSeededMux(t, iacDeadMaterializedSeed(), &iacGraphFake{})
	_, graphOffHandler, graphOffCore, graphOffCounter := iacDeadServer(t, realMux, true, false)
	rec = serveIaC(graphOffHandler, iacRequest{"dead", http.MethodPost, iacDeadCanonicalPath, iacDeadPayload}, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "materialized_reachability") || !strings.Contains(rec.Body.String(), "infra-core") {
		t.Fatalf("!findingsGraphReady = %d %q, want local materialized 200", rec.Code, rec.Body.String())
	}
	if graphOffCore.hits != 0 {
		t.Errorf("!findingsGraphReady core hits = %d, want 0", graphOffCore.hits)
	}
	graphOffCounter.AssertZero(t, "iac dead graph unready")

	// Budget expiry with nothing written -> retryable 503 with Retry-After: 1.
	stallSrv, stallHandler, stallCore, _ := iacDeadServer(t, findingsStallingLibrary{}, true, false)
	stallSrv.findingsBudget = 20 * time.Millisecond
	rec = serveIaC(stallHandler, iacRequest{"dead", http.MethodPost, iacDeadCanonicalPath, iacDeadPayload}, "", nil)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("budget expiry = %d Retry-After %q, want 503 with Retry-After 1", rec.Code, rec.Header().Get("Retry-After"))
	}
	if stallCore.hits != 0 {
		t.Errorf("budget expiry core hits = %d, want 0", stallCore.hits)
	}

	// PG deadline inside library -> fixed 500 without leaking driver text.
	slowFake := iacDeadMaterializedSeed()
	slowFake.delay = 2 * time.Second
	slowSrv, slowHandler, _, _ := iacDeadServer(t, iacSeededMux(t, slowFake, &iacGraphFake{}), true, false)
	slowSrv.findingsBudget = 30 * time.Millisecond
	rec = serveIaC(slowHandler, iacRequest{"dead", http.MethodPost, iacDeadCanonicalPath, iacDeadPayload}, "", nil)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "failed") {
		t.Fatalf("pg deadline = %d %q, want library fixed 500", rec.Code, rec.Body.String())
	}
}

// TestIaCDeadOnUsesNoDefaultClient pins the runtime zero-core claim over
// the real library serve with the DefaultTransport tripwire.
func TestIaCDeadOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	library := iacSeededMux(t, iacDeadMaterializedSeed(), &iacGraphFake{})
	_, handler, core, counter := iacDeadServer(t, library, true, false)
	rec := serveIaC(handler, iacRequest{"dead", http.MethodPost, iacDeadCanonicalPath, iacDeadPayload}, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dead real serve = %d %q, want 200", rec.Code, rec.Body.String())
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "iac dead tripwire")
}

// TestIaCDeadDifferentialParityAndV1Alias runs byte-parity checks over
// real coreserve.NewCoreServeMux (materialized, content-fallback, empty
// materialized, 400 validation including >10 repo_ids, 404 trailing
// slash, /api/v1/iac/dead alias, store failure 500, and 501 profile).
func TestIaCDeadDifferentialParityAndV1Alias(t *testing.T) {
	t.Parallel()

	tooManyRepos := `{"repo_ids":["repository:r1","repository:r2","repository:r3","repository:r4","repository:r5","repository:r6","repository:r7","repository:r8","repository:r9","repository:r10","repository:r11"]}`
	runSet := func(t *testing.T, label string, library http.Handler, reqs []iacRequest) {
		t.Helper()
		srv, handler, _, onCounter := iacDeadServer(t, library, true, false)
		standalone := deprecationHeadersMiddleware(
			v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

		coreHits := &countingLibrary{body: "unused"}
		coreServer := newLingerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.calls.Add(1)
			library.ServeHTTP(w, r)
		}))
		t.Cleanup(coreServer.Close)
		fwd := NewServer(coreServer.URL, skeletonTestKey).WithFindingsLibrary(library).WithFindingsDBReady(true)
		fwdHandler := fwd.Handler(DefaultV0Sunset)

		for _, in := range reqs {
			for _, accept := range []string{"", EnvelopeMIME} {
				name := label + "/" + in.name + "/accept=" + accept
				want := serveIaC(standalone, in, accept, nil)
				got := serveIaC(handler, in, accept, nil)
				assertRepositoriesParity(t, name+"/standalone", got, want)
				if strings.HasPrefix(in.target, "/api/v1/") && got.Header().Get("Deprecation") != "" {
					t.Errorf("%s: /api/v1 response must not carry Deprecation header", name)
				}

				fwd.WithFindingsFlags(FindingsFlags{})
				before := coreHits.callCount()
				off := serveIaC(fwdHandler, in, accept, nil)
				if coreHits.callCount() != before+1 {
					t.Errorf("%s: OFF leg core hits %d -> %d, want +1", name, before, coreHits.callCount())
				}
				fwd.WithFindingsFlags(FindingsFlags{IaCDead: true})
				on := serveIaC(fwdHandler, in, accept, nil)
				if coreHits.callCount() != before+1 {
					t.Errorf("%s: ON leg core hits = %d, want 0 new core calls", name, coreHits.callCount()-(before+1))
				}
				assertRepositoriesParity(t, name+"/off-forward", on, off)
			}
		}
		onCounter.AssertZero(t, "iac dead differential "+label)
	}

	matReqs := []iacRequest{
		{"canonical", http.MethodPost, iacDeadCanonicalPath, iacDeadPayload},
		{"slug selector", http.MethodPost, iacDeadCanonicalPath, `{"repo_id":"infra-core-slug","include_ambiguous":true,"families":["terraform"],"limit":10,"offset":0}`},
		{"v1 alias", http.MethodPost, iacDeadV1Path, iacDeadPayload},
		{"empty body 400", http.MethodPost, iacDeadCanonicalPath, `{}`},
		{"truncated json 400", http.MethodPost, iacDeadCanonicalPath, `{"repo_ids":`},
		{"over 10 repo_ids 400", http.MethodPost, iacDeadCanonicalPath, tooManyRepos},
		{"unknown selector 400", http.MethodPost, iacDeadCanonicalPath, `{"repo_id":"unknown-repo"}`},
		{"trailing slash 404", http.MethodPost, iacDeadCanonicalPath + "/", iacDeadPayload},
	}
	matFake := iacDeadMaterializedSeed()
	runSet(t, "materialized", iacSeededMux(t, matFake, &iacGraphFake{}), matReqs)
	if matFake.queries.Load() == 0 {
		t.Fatal("materialized differential ran 0 store statements")
	}

	fbReqs := []iacRequest{
		{"fallback canonical", http.MethodPost, iacDeadCanonicalPath, `{"repo_ids":["repository:r2"],"limit":50}`},
		{"fallback slug", http.MethodPost, iacDeadCanonicalPath, `{"repo_id":"infra-fallback-slug","limit":50}`},
		{"fallback v1", http.MethodPost, iacDeadV1Path, `{"repo_ids":["repository:r2"]}`},
	}
	fbFake := iacDeadFallbackSeed()
	fbMux := iacSeededMux(t, fbFake, &iacGraphFake{})
	runSet(t, "fallback", fbMux, fbReqs)
	if fbFake.queries.Load() == 0 {
		t.Fatal("fallback differential ran 0 store statements")
	}
	_, fbHandler, _, _ := iacDeadServer(t, fbMux, true, false)
	if rec := serveIaC(fbHandler, fbReqs[0], "", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "derived_candidate_analysis") || !strings.Contains(rec.Body.String(), "modules/orphan") || !strings.Contains(rec.Body.String(), "candidate_dead_iac") {
		t.Fatalf("fallback serve = %d %q, want derived_candidate_analysis with orphan module finding", rec.Code, rec.Body.String())
	}

	emptyMat := iacSeed()
	emptyMat.hasDeadRows = true
	emptyMatReqs := []iacRequest{{"empty materialized", http.MethodPost, iacDeadCanonicalPath, iacDeadPayload}}
	runSet(t, "empty-materialized", iacSeededMux(t, emptyMat, &iacGraphFake{}), emptyMatReqs)

	failDB := iacSeed()
	failDB.fail = true
	failMux := iacSeededMux(t, failDB, &iacGraphFake{})
	runSet(t, "store-failure", failMux, emptyMatReqs)
	_, failHandler, _, _ := iacDeadServer(t, failMux, true, false)
	if rec := serveIaC(failHandler, emptyMatReqs[0], "", nil); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "internal-db-7") {
		t.Fatalf("store failure = %d %q, want redacted 500", rec.Code, rec.Body.String())
	}

	mux501, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB: iacSQLDB(t, iacDeadMaterializedSeed()), Graph: iacQueryRunner(t, &iacGraphFake{}),
		APIKey: skeletonTestKey, AuthEnforcementConfigured: true,
		Profile: coreserve.QueryProfile("local_lightweight"), GraphBackend: coreserve.GraphBackend("neo4j"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	runSet(t, "local_lightweight", mux501, emptyMatReqs)
}

// TestIaCDeadConcurrentAndReplicaIdentical pins -race safety and
// replica-identical answers on POST /api/v0/iac/dead.
func TestIaCDeadConcurrentAndReplicaIdentical(t *testing.T) {
	t.Parallel()

	_, first, _, counter := iacDeadServer(t, iacSeededMux(t, iacDeadMaterializedSeed(), &iacGraphFake{}), true, false)
	_, second, _, _ := iacDeadServer(t, iacSeededMux(t, iacDeadMaterializedSeed(), &iacGraphFake{}), true, false)
	req := iacRequest{"dead", http.MethodPost, iacDeadCanonicalPath, iacDeadPayload}
	for _, accept := range []string{"", EnvelopeMIME} {
		assertRepositoriesParity(t, "two-instances/"+accept, serveIaC(first, req, accept, nil), serveIaC(second, req, accept, nil))
	}

	baseline := serveIaC(first, req, "", nil)
	var wg sync.WaitGroup
	errs := make(chan string, 16)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got := serveIaC(first, req, "", nil)
			if got.Code != baseline.Code || got.Body.String() != baseline.Body.String() {
				errs <- fmt.Sprintf("got %d %q, want %d %q", got.Code, got.Body.String(), baseline.Code, baseline.Body.String())
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	counter.AssertZero(t, "iac dead concurrent")
}
