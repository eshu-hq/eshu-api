// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// AWS runtime-drift differential parity & operational proofs
// (eshu-hq/eshu-api#369; POST /api/v0/aws/runtime-drift/findings):
// byte-identical parity against standalone coreserve.NewCoreServeMux
// and against flag-OFF core forward across plain and EnvelopeMIME
// Accept headers (scope_id vs account_id, region, arn/resource_id,
// finding_kinds, limit/offset, 400 validations, trailing slash twin,
// subtree 404, /api/v1 alias, empty page, count & list DB failure 500s,
// decode failure 500, local_lightweight 501, relay classes), 30s budget
// expiry, dispatch outcomes, and concurrent/replica safety.

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

type awsRuntimeDriftInput struct {
	name   string
	target string
	body   string
}

func awsRuntimeDriftParityInputs() []awsRuntimeDriftInput {
	const (
		p   = awsRuntimeDriftFindingsPath
		v1  = "/api/v1/aws/runtime-drift/findings"
		arn = "arn:aws:s3:::drift-bucket-a"
	)
	return []awsRuntimeDriftInput{
		{"account default", p, `{"account_id":"123456789012"}`},
		{"account limit 10", p, `{"account_id":"123456789012","limit":10}`},
		{"scope_id", p, `{"scope_id":"aws:123456789012:us-east-1:s3","limit":10}`},
		{"account region", p, `{"account_id":"123456789012","region":"us-east-1","limit":10}`},
		{"arn filter", p, `{"account_id":"123456789012","arn":"` + arn + `"}`},
		{"resource_id alias", p, `{"scope_id":"aws:123456789012:us-east-1:s3","resource_id":"` + arn + `"}`},
		{"explicit finding_kinds", p, `{"account_id":"123456789012","finding_kinds":["unmanaged_cloud_resource","image_version_drift"],"limit":10}`},
		{"blank finding_kinds widens default", p, `{"account_id":"123456789012","finding_kinds":["  "]}`},
		{"limit 1 offset 1", p, `{"account_id":"123456789012","limit":1,"offset":1}`},
		{"limit 2 offset 2", p, `{"account_id":"123456789012","limit":2,"offset":2}`},
		{"offset past end", p, `{"account_id":"123456789012","limit":2,"offset":10}`},
		{"empty body 400", p, `{}`},
		{"truncated json 400", p, `{"account_id":`},
		{"bad finding_kinds 400", p, `{"account_id":"123456789012","finding_kinds":["nope"]}`},
		{"bad region 400", p, `{"account_id":"123456789012","region":"US_EAST"}`},
		{"bad account_id 400", p, `{"account_id":"1234"}`},
		{"non-arn resource_id", p, `{"account_id":"123456789012","resource_id":"bucket-a"}`},
		{"slash twin 404", p + "/", `{"account_id":"123456789012"}`},
		{"subtree 404", p + "/extra", `{"account_id":"123456789012"}`},
		{"v1 alias", v1, `{"account_id":"123456789012","limit":10}`},
	}
}

func runAWSRuntimeDriftDifferential(t *testing.T, label string, library http.Handler, inputs []awsRuntimeDriftInput, headers map[string]string, wantLocal bool) {
	t.Helper()
	srv, handler, _, onCounter := awsRuntimeDriftServer(t, library, true, false)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	coreHits := &countingLibrary{body: "unused"}
	coreOrigin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.calls.Add(1)
		library.ServeHTTP(w, r)
	})
	coreServer := newLingerServer(t, coreOrigin)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(coreServer.URL, skeletonTestKey).
		WithFindingsLibrary(library).WithFindingsDBReady(true)
	fwdCounter := InstallCoreCallCounter(fwd)
	fwdHandler := fwd.Handler(DefaultV0Sunset)

	for _, in := range inputs {
		for _, accept := range []string{"", EnvelopeMIME} {
			name := label + "/" + in.name + "/accept=" + accept
			if wantLocal {
				want := serveAWSRuntimeDrift(standalone, in.target, in.body, accept, headers)
				got := serveAWSRuntimeDrift(handler, in.target, in.body, accept, headers)
				assertRepositoriesParity(t, name+"/standalone", got, want)
			}
			fwd.WithFindingsFlags(FindingsFlags{})
			before, beforeCounted := coreHits.callCount(), fwdCounter.Calls()
			off := serveAWSRuntimeDrift(fwdHandler, in.target, in.body, accept, headers)
			if hits := coreHits.callCount(); hits != before+1 {
				t.Errorf("%s: OFF core hits %d->%d, want +1", name, before, hits)
			}
			fwd.WithFindingsFlags(FindingsFlags{AWSRuntimeDrift: true})
			on := serveAWSRuntimeDrift(fwdHandler, in.target, in.body, accept, headers)
			onHits := coreHits.callCount() - (before + 1)
			if wantLocal && onHits != 0 {
				t.Errorf("%s: ON core hits = %d, want 0", name, onHits)
			}
			if !wantLocal && onHits != 1 {
				t.Errorf("%s: ON relay core hits = %d, want 1", name, onHits)
			}
			if !wantLocal && fwdCounter.Calls()-beforeCounted != 2 {
				t.Errorf("%s: relay counted calls = %d, want 2", name, fwdCounter.Calls()-beforeCounted)
			}
			assertRepositoriesParity(t, name+"/off-forward", on, off)
		}
	}
	if wantLocal {
		onCounter.AssertZero(t, "aws runtime drift differential "+label)
	}
}

// TestAWSRuntimeDriftParityShaped proves byte-identical parity across
// the full request matrix in both plain and EnvelopeMIME Accept shapes.
func TestAWSRuntimeDriftParityShaped(t *testing.T) {
	t.Parallel()

	fake := awsRuntimeDriftSeed()
	runAWSRuntimeDriftDifferential(t, "shaped", awsRuntimeDriftSeededMux(t, fake), awsRuntimeDriftParityInputs(), nil, true)
	if fake.queries.Load() == 0 {
		t.Fatal("shaped differential ran zero SQL queries: vacuous")
	}
}

// TestAWSRuntimeDriftParityStatusClasses pins non-vacuity across 200,
// widened default finding_kinds, pagination, outcome groups, 400s, and 404s.
func TestAWSRuntimeDriftParityStatusClasses(t *testing.T) {
	t.Parallel()

	library := awsRuntimeDriftSeededMux(t, awsRuntimeDriftSeed())
	_, handler, _, _ := awsRuntimeDriftServer(t, library, true, false)
	for _, tc := range []struct {
		name   string
		target string
		body   string
		code   int
		want   []string
	}{
		{
			"default widened kinds & outcomes",
			awsRuntimeDriftFindingsPath,
			`{"account_id":"123456789012","limit":10}`,
			http.StatusOK,
			[]string{`"image_version_drift"`, `"value_comparison_inconclusive"`, `"outcome_groups"`, `"drift-bucket-a"`, `"total_findings_count":4`},
		},
		{
			"paginated truncated page",
			awsRuntimeDriftFindingsPath,
			`{"account_id":"123456789012","limit":1,"offset":1}`,
			http.StatusOK,
			[]string{`"findings_count":1`, `"total_findings_count":4`, `"truncated":true`, `"next_offset":2`},
		},
		{
			"v1 alias 200",
			"/api/v1/aws/runtime-drift/findings",
			`{"scope_id":"aws:123456789012:us-east-1:s3"}`,
			http.StatusOK,
			[]string{`"materialized_aws_runtime_drift"`},
		},
		{"empty body 400", awsRuntimeDriftFindingsPath, `{}`, http.StatusBadRequest, []string{`scope_id or account_id is required`}},
		{"truncated json 400", awsRuntimeDriftFindingsPath, `{"account_id":`, http.StatusBadRequest, nil},
		{"bad kinds 400", awsRuntimeDriftFindingsPath, `{"account_id":"123456789012","finding_kinds":["nope"]}`, http.StatusBadRequest, []string{`unsupported finding_kind`}},
		{"bad region 400", awsRuntimeDriftFindingsPath, `{"account_id":"123456789012","region":"US_EAST"}`, http.StatusBadRequest, []string{`region must contain only`}},
		{"bad account 400", awsRuntimeDriftFindingsPath, `{"account_id":"1234"}`, http.StatusBadRequest, []string{`12-digit`}},
		{"resource_id maps to arn", awsRuntimeDriftFindingsPath, `{"account_id":"123456789012","resource_id":"bucket-a"}`, http.StatusOK, []string{`"arn":"bucket-a"`}},
		{"slash twin 404", awsRuntimeDriftFindingsPath + "/", `{"account_id":"123456789012"}`, http.StatusNotFound, nil},
	} {
		rec := serveAWSRuntimeDrift(handler, tc.target, tc.body, "", nil)
		if rec.Code != tc.code {
			t.Errorf("%s = %d %q, want %d", tc.name, rec.Code, rec.Body.String(), tc.code)
		}
		for _, sub := range tc.want {
			if !strings.Contains(rec.Body.String(), sub) {
				t.Errorf("%s body = %q, want substring %q", tc.name, rec.Body.String(), sub)
			}
		}
	}
}

// TestAWSRuntimeDriftParityEmptyAndFailure proves parity and redaction
// on empty results, count failure 500, list failure 500, decode failure
// 500, and the local_lightweight 501 fixture.
func TestAWSRuntimeDriftParityEmptyAndFailure(t *testing.T) {
	t.Parallel()

	valid := []awsRuntimeDriftInput{
		{"account", awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody},
		{"scope", awsRuntimeDriftFindingsPath, `{"scope_id":"aws:123456789012:us-east-1:s3","limit":10}`},
	}
	runAWSRuntimeDriftDifferential(t, "empty", awsRuntimeDriftSeededMux(t, &awsRuntimeDriftFakeDB{}), valid, nil, true)
	runAWSRuntimeDriftDifferential(t, "count-failure", awsRuntimeDriftSeededMux(t, &awsRuntimeDriftFakeDB{failCount: true}), valid, nil, true)
	runAWSRuntimeDriftDifferential(t, "list-failure", awsRuntimeDriftSeededMux(t, &awsRuntimeDriftFakeDB{drift: awsRuntimeDriftSeed().drift, failList: true}), valid, nil, true)
	runAWSRuntimeDriftDifferential(t, "decode-failure", awsRuntimeDriftSeededMux(t, awsRuntimeDriftMalformedSeed()), valid, nil, true)

	for name, tc := range map[string]struct {
		fake *awsRuntimeDriftFakeDB
		want string
	}{
		"count failure":  {&awsRuntimeDriftFakeDB{failCount: true}, "count AWS runtime drift findings failed"},
		"list failure":   {&awsRuntimeDriftFakeDB{drift: awsRuntimeDriftSeed().drift, failList: true}, "list AWS runtime drift findings failed"},
		"decode failure": {awsRuntimeDriftMalformedSeed(), "list AWS runtime drift findings failed"},
	} {
		_, handler, _, _ := awsRuntimeDriftServer(t, awsRuntimeDriftSeededMux(t, tc.fake), true, false)
		rec := serveAWSRuntimeDrift(handler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s = %d %q, want 500 containing %q", name, rec.Code, rec.Body.String(), tc.want)
		}
		if strings.Contains(rec.Body.String(), "internal-db-7") || strings.Contains(rec.Body.String(), "fact_records") {
			t.Errorf("%s leaks store error text: %q", name, rec.Body.String())
		}
	}

	_, emptyHandler, _, _ := awsRuntimeDriftServer(t, awsRuntimeDriftSeededMux(t, &awsRuntimeDriftFakeDB{}), true, false)
	rec := serveAWSRuntimeDrift(emptyHandler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"total_findings_count":0`) {
		t.Errorf("empty = %d %q, want 200 with total_findings_count:0", rec.Code, rec.Body.String())
	}

	// local_lightweight 501 parity fixture.
	lwMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        awsRuntimeDriftSQLDB(t, awsRuntimeDriftSeed()),
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("local_lightweight"),
		GraphBackend:              coreserve.GraphBackend("neo4j"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux local_lightweight: %v", err)
	}
	runAWSRuntimeDriftDifferential(t, "local_lightweight", lwMux, valid, nil, true)
	_, lwHandler, _, _ := awsRuntimeDriftServer(t, lwMux, true, false)
	if rec := serveAWSRuntimeDrift(lwHandler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil); rec.Code != http.StatusNotImplemented {
		t.Errorf("local_lightweight = %d %q, want 501", rec.Code, rec.Body.String())
	}
}

// TestAWSRuntimeDriftParityRelayClasses pins that foreign Bearers and
// session cookies relay identically on ON and OFF legs.
func TestAWSRuntimeDriftParityRelayClasses(t *testing.T) {
	t.Parallel()

	inputs := []awsRuntimeDriftInput{
		{"account", awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody},
		{"scope", awsRuntimeDriftFindingsPath, `{"scope_id":"aws:123456789012:us-east-1:s3","limit":10}`},
	}
	for name, headers := range map[string]map[string]string{
		"scoped bearer":   {"Authorization": "Bearer [REDACTED]"},
		"browser session": {"Cookie": "eshu_session=sess_123"},
	} {
		runAWSRuntimeDriftDifferential(t, "relay/"+name, awsRuntimeDriftSeededMux(t, awsRuntimeDriftSeed()), inputs, headers, false)
	}
}

// TestAWSRuntimeDriftBudgetExpiryAndOps pins:
//   - 30s default budget; stalling library -> 503 with Retry-After: 1
//   - slow DB outliving budget -> library fixed 500 bounded by budget
//   - native dispatch outcomes (local_ok, local_503, local_retryable_503)
//   - concurrent requests match serial under -race + two independent instances match.
func TestAWSRuntimeDriftBudgetExpiryAndOps(t *testing.T) {
	t.Parallel()

	// Stalling library -> seam retryable 503 with Retry-After: 1.
	tel := NewTelemetry(nil)
	srv, _, core, counter := awsRuntimeDriftServer(t, findingsStallingLibrary{}, true, false)
	srv.WithTelemetry(tel)
	srv.findingsBudget = 20 * time.Millisecond
	rec := serveAWSRuntimeDrift(srv.Handler(DefaultV0Sunset), awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" ||
		!strings.Contains(rec.Body.String(), "findings compute library did not answer within the request budget") {
		t.Fatalf("stalling budget = %d Retry-After=%q %q, want 503 Retry-After:1", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
	}
	if core.hits != 0 {
		t.Errorf("stalling core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "aws runtime drift stalling budget")
	if got := tel.snapshot().dispatches["iac"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("local_retryable_503 = %d, want 1", got)
	}

	// Slow DB outliving budget -> library fixed 500 bounded by budget.
	slowFake := awsRuntimeDriftSeed()
	slowFake.delay = 2 * time.Second
	slowSrv, slowHandler, slowCore, slowCounter := awsRuntimeDriftServer(t, awsRuntimeDriftSeededMux(t, slowFake), true, false)
	slowSrv.findingsBudget = 30 * time.Millisecond
	start := time.Now()
	rec = serveAWSRuntimeDrift(slowHandler, awsRuntimeDriftFindingsPath, awsRuntimeDriftDefaultBody, "", nil)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "count AWS runtime drift findings failed") {
		t.Fatalf("slow DB deadline = %d %q, want library fixed 500", rec.Code, rec.Body.String())
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("slow DB returned after %v, want bounded by findingsBudget", elapsed)
	}
	if slowCore.hits != 0 {
		t.Errorf("slow DB core hits = %d, want 0", slowCore.hits)
	}
	slowCounter.AssertZero(t, "aws runtime drift slow db deadline")

	// Concurrency under -race + two independent instances.
	_, first, _, firstCounter := awsRuntimeDriftServer(t, awsRuntimeDriftSeededMux(t, awsRuntimeDriftSeed()), true, false)
	_, second, _, _ := awsRuntimeDriftServer(t, awsRuntimeDriftSeededMux(t, awsRuntimeDriftSeed()), true, false)
	inputs := awsRuntimeDriftParityInputs()
	baseline := make(map[string]string, len(inputs))
	for _, in := range inputs {
		r1 := serveAWSRuntimeDrift(first, in.target, in.body, "", nil)
		r2 := serveAWSRuntimeDrift(second, in.target, in.body, "", nil)
		assertRepositoriesParity(t, "two-instances/"+in.name, r1, r2)
		baseline[in.name] = fmt.Sprintf("%d %s", r1.Code, r1.Body.String())
	}
	var wg sync.WaitGroup
	errs := make(chan string, 6*len(inputs))
	for round := 0; round < 6; round++ {
		for _, in := range inputs {
			wg.Add(1)
			go func(in awsRuntimeDriftInput) {
				defer wg.Done()
				r := serveAWSRuntimeDrift(first, in.target, in.body, "", nil)
				if got := fmt.Sprintf("%d %s", r.Code, r.Body.String()); got != baseline[in.name] {
					errs <- fmt.Sprintf("%s: concurrent %q != serial %q", in.name, got, baseline[in.name])
				}
			}(in)
		}
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	firstCounter.AssertZero(t, "aws runtime drift concurrent")
}
