// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// IaC differential parity (eshu-hq/eshu-api#230, #411–#414; census
// docs/decisions/iac-census.md "Differential request set"): each
// flipped route's flag-ON answer must be byte-identical to the pinned
// coreserve library mux served standalone and to the flag-OFF answer
// relayed from a core origin running that same mux, with and without
// the envelope Accept. The set covers success (every resources kind,
// limit edge, filter, cursor, and facets over the ready and not-ready
// read model), the empty page, every census 400, the slash twins and
// subtree spellings the library 404s, the v1 alias, a store failure
// (fixed 500, no driver text), a graph failure, outage (503), deadline
// (504), and PG/graph disagreement (500), and the 501 profile fixture.

import (
	"net/http"
	"strings"
	"testing"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// iacParityRequests is the census request set (Accept shapes are
// crossed in by the runner).
func iacParityRequests() []iacRequest {
	const arn = "arn:aws:s3:::bucket-a"
	get := func(name, target string) iacRequest { return iacRequest{name, http.MethodGet, target, ""} }
	post := func(name, path, body string) iacRequest { return iacRequest{name, http.MethodPost, path, body} }
	out := []iacRequest{
		get("resources default", iacResourcesPath),
		get("resources limit 10", iacResourcesPath+"?limit=10"),
		get("resources limit 1 truncates", iacResourcesPath+"?limit=1"),
		get("resources limit 2 truncates", iacResourcesPath+"?limit=2"),
		get("resources limit 200", iacResourcesPath+"?limit=200"),
		get("resources module", iacResourcesPath+"?kind=module&limit=10"),
		get("resources data-source", iacResourcesPath+"?kind=data-source&limit=10"),
		get("resources filters", iacResourcesPath+"?q=bucket&type=aws_s3_bucket&provider=aws&module=network&repository=repo-1&limit=10"),
		get("resources cursor", iacResourcesPath+"?after_name=aws_s3_bucket.a&after_id=tf-a&limit=10"),
		get("resources facets", iacResourcesPath+"?include_facets=true&limit=10"),
		get("resources kind x", iacResourcesPath+"?kind=x"),
		get("resources limit 0", iacResourcesPath+"?limit=0"),
		get("resources limit 201", iacResourcesPath+"?limit=201"),
		get("resources limit x", iacResourcesPath+"?limit=x"),
		get("resources slash twin", iacResourcesPath+"/?limit=10"),
		get("resources subtree", iacResourcesPath+"/extra?limit=10"),
		get("resources v1 alias", strings.Replace(iacResourcesPath, "/api/v0/", "/api/v1/", 1)+"?limit=10"),
	}
	for _, path := range []string{iacUnmanagedResourcesPath, iacManagementStatusPath, iacManagementStatusExplainPath, iacTerraformImportPlanCandidatesPath} {
		name := path[strings.LastIndex(path, "/iac/")+5:]
		out = append(out,
			post(name+" account", path, `{"account_id":"123456789012","arn":"`+arn+`","limit":10}`),
			post(name+" scope", path, `{"scope_id":"aws:123456789012:us-east-1:s3","resource_id":"`+arn+`","limit":2}`),
			post(name+" region kinds offset", path, `{"account_id":"123456789012","region":"us-east-1","arn":"`+arn+`","finding_kinds":["unmanaged_cloud_resource","orphaned_cloud_resource"],"limit":1,"offset":1}`),
			post(name+" empty body", path, `{}`),
			post(name+" truncated json", path, `{"account_id":`),
			post(name+" bad finding_kinds", path, `{"account_id":"123456789012","arn":"`+arn+`","finding_kinds":["nope"]}`),
			post(name+" bad region", path, `{"account_id":"123456789012","arn":"`+arn+`","region":"US_EAST"}`),
			post(name+" bad account", path, `{"account_id":"1234","arn":"`+arn+`"}`),
			post(name+" no arn", path, `{"account_id":"123456789012"}`),
			post(name+" non-arn resource_id", path, `{"account_id":"123456789012","resource_id":"bucket-a"}`),
			post(name+" slash twin", path+"/", `{"account_id":"123456789012","arn":"`+arn+`"}`),
			post(name+" v1 alias", strings.Replace(path, "/api/v0/", "/api/v1/", 1), `{"account_id":"123456789012","arn":"`+arn+`"}`),
		)
	}
	return out
}

// iacParityProbe is one census probe the status-class pin reads.
type iacParityProbe struct {
	in   iacRequest
	code int
	body string
}

// runIaCDifferential runs both byte-parity legs over library: ON vs the
// standalone library mux, and OFF forward vs ON through a core origin
// running the same mux. Every ON answer is local (no relay lane exists
// on these routes).
func runIaCDifferential(t *testing.T, label string, library http.Handler, inputs []iacRequest) {
	t.Helper()
	srv, handler, _, onCounter := iacServer(t, library, true, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	coreHits := &countingLibrary{body: "unused"}
	coreOrigin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.calls.Add(1)
		library.ServeHTTP(w, r)
	})
	coreServer := newLingerServer(t, coreOrigin)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(coreServer.URL, skeletonTestKey).WithFindingsLibrary(library).
		WithFindingsDBReady(true).WithFindingsGraphReady(true)
	fwdHandler := fwd.Handler(DefaultV0Sunset)

	for _, in := range inputs {
		for _, accept := range []string{"", EnvelopeMIME} {
			name := label + "/" + in.name + "/accept=" + accept
			want := serveIaC(standalone, in, accept, nil)
			got := serveIaC(handler, in, accept, nil)
			assertRepositoriesParity(t, name+"/standalone", got, want)

			fwd.WithFindingsFlags(FindingsFlags{})
			before := coreHits.callCount()
			off := serveIaC(fwdHandler, in, accept, nil)
			if hits := coreHits.callCount(); hits != before+1 {
				t.Errorf("%s: OFF leg core-origin hits %d -> %d, want exactly one forward", name, before, hits)
			}
			fwd.WithFindingsFlags(FindingsFlags{IaC: true})
			on := serveIaC(fwdHandler, in, accept, nil)
			if hits := coreHits.callCount() - (before + 1); hits != 0 {
				t.Errorf("%s: ON leg core-origin hits = %d, want no core contact", name, hits)
			}
			assertRepositoriesParity(t, name+"/off-forward", on, off)
		}
	}
	onCounter.AssertZero(t, "iac differential "+label)
}

// TestIaCParityShaped runs the census request set over the shaped seed
// with the read model ready and not ready.
func TestIaCParityShaped(t *testing.T) {
	t.Parallel()

	for name, ready := range map[string]bool{"read-model ready": true, "read-model not ready": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := iacSeed()
			fake.ready = ready
			graph := &iacGraphFake{}
			runIaCDifferential(t, name, iacSeededMux(t, fake, graph), iacParityRequests())
			if fake.queries.Load() == 0 || graph.calls.Load() == 0 {
				t.Fatalf("store statements %d, graph statements %d: the shaped differential is vacuous", fake.queries.Load(), graph.calls.Load())
			}
		})
	}
}

// TestIaCParityStatusClasses pins that the shaped set really exercises
// every status class the census names, so a fake that answered one
// status everywhere cannot pass the differential.
func TestIaCParityStatusClasses(t *testing.T) {
	t.Parallel()

	library := iacSeededMux(t, iacSeed(), &iacGraphFake{})
	_, handler, _, _ := iacServer(t, library, true, true)
	const arn = "arn:aws:s3:::bucket-a"
	for _, p := range []iacParityProbe{
		{iacRequest{"resources", http.MethodGet, iacResourcesPath + "?limit=10", ""}, http.StatusOK, `module.network.aws_vpc.c`},
		{iacRequest{"resources truncated", http.MethodGet, iacResourcesPath + "?limit=1", ""}, http.StatusOK, `"next_cursor"`},
		{iacRequest{"resources facets", http.MethodGet, iacResourcesPath + "?include_facets=true&limit=10", ""}, http.StatusOK, `"summary"`},
		{iacRequest{"resources kind x", http.MethodGet, iacResourcesPath + "?kind=x", ""}, http.StatusBadRequest, `kind must be one of`},
		{iacRequest{"resources limit 201", http.MethodGet, iacResourcesPath + "?limit=201", ""}, http.StatusBadRequest, `limit must be between 1 and 200`},
		{iacRequest{"resources slash", http.MethodGet, iacResourcesPath + "/", ""}, http.StatusNotFound, ``},
		{iacRequest{"unmanaged", http.MethodPost, iacUnmanagedResourcesPath, `{"account_id":"123456789012"}`}, http.StatusOK, `bucket-b`},
		{iacRequest{"unmanaged empty", http.MethodPost, iacUnmanagedResourcesPath, `{}`}, http.StatusBadRequest, `scope_id or account_id is required`},
		{iacRequest{"unmanaged bad kinds", http.MethodPost, iacUnmanagedResourcesPath, `{"account_id":"123456789012","finding_kinds":["nope"]}`}, http.StatusBadRequest, `unsupported finding_kind`},
		{iacRequest{"unmanaged bad region", http.MethodPost, iacUnmanagedResourcesPath, `{"account_id":"123456789012","region":"US_EAST"}`}, http.StatusBadRequest, `region must contain only`},
		{iacRequest{"unmanaged bad account", http.MethodPost, iacUnmanagedResourcesPath, `{"account_id":"1234"}`}, http.StatusBadRequest, `12-digit`},
		{iacRequest{"status", http.MethodPost, iacManagementStatusPath, `{"account_id":"123456789012","arn":"` + arn + `"}`}, http.StatusOK, arn},
		{iacRequest{"status no arn", http.MethodPost, iacManagementStatusPath, `{"account_id":"123456789012"}`}, http.StatusBadRequest, ``},
		{iacRequest{"explain no arn", http.MethodPost, iacManagementStatusExplainPath, `{"account_id":"123456789012"}`}, http.StatusBadRequest, ``},
		{iacRequest{"tfplan non-arn", http.MethodPost, iacTerraformImportPlanCandidatesPath, `{"account_id":"123456789012","resource_id":"bucket-a"}`}, http.StatusBadRequest, `full AWS ARN`},
		{iacRequest{"tfplan", http.MethodPost, iacTerraformImportPlanCandidatesPath, `{"account_id":"123456789012","resource_id":"` + arn + `"}`}, http.StatusOK, ``},
		{iacRequest{"explain slash", http.MethodPost, iacManagementStatusExplainPath + "/", `{}`}, http.StatusNotFound, ``},
	} {
		rec := serveIaC(handler, p.in, "", nil)
		if rec.Code != p.code || !strings.Contains(rec.Body.String(), p.body) {
			t.Errorf("%s = %d %q, want %d containing %q", p.in.name, rec.Code, rec.Body.String(), p.code, p.body)
		}
	}
}

// TestIaCParityEmptyAndFailure runs the empty world, the store failure,
// and the graph failure faces through both legs, and pins their status
// classes and that store or driver text never reaches the client.
func TestIaCParityEmptyAndFailure(t *testing.T) {
	t.Parallel()

	inputs := iacValidRequests()
	runIaCDifferential(t, "empty", iacSeededMux(t, &iacFakeDB{ready: true}, &iacGraphFake{}), inputs)
	runIaCDifferential(t, "store-failure", iacSeededMux(t, &iacFakeDB{fail: true}, &iacGraphFake{}), inputs)

	resources := inputs[:1]
	for name, tc := range map[string]struct {
		graph *iacGraphFake
		code  int
		body  string
	}{
		"graph disagrees": {&iacGraphFake{disagree: true}, http.StatusInternalServerError, "current inventory and graph projection disagree"},
		"graph failed":    {&iacGraphFake{err: &graphread.ReadError{Sentinel: graphread.ErrGraphReadFailed, Reason: "server", Code: "Neo.DatabaseError.General.UnknownError"}}, http.StatusInternalServerError, "IaC resource graph read failed"},
		"graph outage":    {&iacGraphFake{err: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}}, http.StatusServiceUnavailable, ""},
		"graph deadline":  {&iacGraphFake{err: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline"}}, http.StatusGatewayTimeout, ""},
	} {
		library := iacSeededMux(t, iacSeed(), tc.graph)
		runIaCDifferential(t, name, library, resources)
		_, handler, _, _ := iacServer(t, library, true, true)
		rec := serveIaC(handler, resources[0], "", nil)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("%s = %d %q, want %d containing %q", name, rec.Code, rec.Body.String(), tc.code, tc.body)
		}
		if strings.Contains(rec.Body.String(), "Neo.") || strings.Contains(rec.Body.String(), "connectivity") {
			t.Errorf("%s leaks driver detail: %q", name, rec.Body.String())
		}
	}

	_, handler, _, _ := iacServer(t, iacSeededMux(t, &iacFakeDB{fail: true}, &iacGraphFake{}), true, true)
	for _, in := range inputs {
		rec := serveIaC(handler, in, "", nil)
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "failed") {
			t.Errorf("%s = %d %q, want the fixed 500", in.name, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "internal-db-7") || strings.Contains(rec.Body.String(), "infra_resource_entities") {
			t.Errorf("%s leaks store error text: %q", in.name, rec.Body.String())
		}
	}
	_, handler, _, _ = iacServer(t, iacSeededMux(t, &iacFakeDB{ready: true}, &iacGraphFake{}), true, true)
	for _, in := range inputs {
		if rec := serveIaC(handler, in, "", nil); rec.Code != http.StatusOK {
			t.Errorf("empty %s = %d %q, want 200", in.name, rec.Code, rec.Body.String())
		}
	}
}

// TestIaCParityUnsupportedProfile runs the census 501 fixture: a
// library built under local_lightweight answers each route's
// unsupported-capability 501 identically on both legs. The deployed
// production profile supports every IaC capability, so this is a
// differential fixture only.
func TestIaCParityUnsupportedProfile(t *testing.T) {
	t.Parallel()

	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        iacSQLDB(t, iacSeed()),
		Graph:                     iacQueryRunner(t, &iacGraphFake{}),
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("local_lightweight"),
		GraphBackend:              coreserve.GraphBackend("neo4j"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	runIaCDifferential(t, "local_lightweight", mux, iacValidRequests())
	_, handler, _, _ := iacServer(t, mux, true, true)
	for _, in := range iacValidRequests() {
		if rec := serveIaC(handler, in, "", nil); rec.Code != http.StatusNotImplemented {
			t.Errorf("%s = %d %q, want the 501 fixture", in.name, rec.Code, rec.Body.String())
		}
	}
}
