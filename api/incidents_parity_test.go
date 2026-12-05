// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const incidentFakeDriverName = "incidentparityfake"

var incidentFakeOnce sync.Once

func registerIncidentFakeDriver() {
	incidentFakeOnce.Do(func() {
		sql.Register(incidentFakeDriverName, incidentFakeDriver{})
	})
}

type incidentFakeDriver struct{}

func (incidentFakeDriver) Open(string) (driver.Conn, error) { return incidentFakeConn{}, nil }

type incidentFakeConn struct{}

func (incidentFakeConn) Prepare(string) (driver.Stmt, error)      { return nil, errors.New("no prepare") }
func (incidentFakeConn) Close() error                             { return nil }
func (incidentFakeConn) Begin() (driver.Tx, error)                { return nil, errors.New("no tx") }
func (incidentFakeConn) CheckNamedValue(*driver.NamedValue) error { return nil }

var incidentFactCols = []string{
	"fact_id", "scope_id", "generation_id", "source_confidence", "source_uri",
	"source_record_id", "observed_at", "schema_version", "payload",
}

func (incidentFakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	observedAt := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	arg0 := ""
	if len(args) > 0 {
		arg0, _ = args[0].Value.(string)
	}
	arg1 := ""
	if len(args) > 1 {
		arg1, _ = args[1].Value.(string)
	}
	const serviceURL = "https://example.pagerduty.com/services/PSVC1"
	switch {
	case strings.Contains(query, "fact.fact_kind = 'incident.record'"):
		switch arg1 {
		case "P404":
			return &incidentFakeRows{cols: incidentFactCols}, nil
		case "P409":
			payload := []byte(fmt.Sprintf(`{"provider":"pagerduty","status":"triggered","title":"ambiguous","service":{"id":"PSVC1","summary":"checkout-api","url":%q}}`, serviceURL))
			return &incidentFakeRows{cols: incidentFactCols, rows: [][]driver.Value{
				{"inc-a", "pagerduty:account:a", "gen-a", "reported", "https://pd.example/1", "P409", observedAt, "1.0.0", payload},
				{"inc-b", "pagerduty:account:b", "gen-b", "reported", "https://pd.example/2", "P409", observedAt, "1.0.0", payload},
			}}, nil
		default:
			payload := []byte(fmt.Sprintf(`{"provider":"pagerduty","status":"triggered","title":"checkout-api elevated errors","service":{"id":"PSVC1","summary":"checkout-api","url":%q}}`, serviceURL))
			return &incidentFakeRows{cols: incidentFactCols, rows: [][]driver.Value{{
				"incident-fact", "pagerduty:account:prod", "gen-1", "reported",
				"https://example.pagerduty.com/incidents/PRUN123", "PRUN123", observedAt, "1.0.0", payload,
			}}}, nil
		}
	case strings.Contains(query, "fact.fact_kind = 'change.record'"):
		return &incidentFakeRows{cols: incidentFactCols, rows: [][]driver.Value{{
			"change-1", "pagerduty:account:prod", "gen-1", "reported",
			"https://github.com/eshu/checkout/commit/own123", "CHG-OWN-1", observedAt, "1.0.0",
			[]byte(`{"provider":"pagerduty","provider_change_id":"CHG-OWN-1","summary":"deploy","services":[{"id":"PSVC1"}],"timestamp":"2026-06-01T11:30:00Z","source_url":"https://github.com/eshu/checkout/commit/own123"}`),
		}}}, nil
	case strings.Contains(query, "fact.fact_kind = 'service_catalog.operational_link'"):
		return &incidentFakeRows{cols: incidentFactCols, rows: [][]driver.Value{{
			"op-link-0", "catalog:backstage", "gen-link", "reported",
			"backstage://catalog", "op-link-0", observedAt, "1.0.0",
			[]byte(fmt.Sprintf(`{"provider":"backstage","entity_ref":"component:default/checkout-api","link_type":"pagerduty","title":"PagerDuty","url":%q}`, serviceURL)),
		}}}, nil
	case arg0 == "reducer_service_catalog_correlation":
		return &incidentFakeRows{
			cols: []string{"fact_id", "payload"},
			rows: [][]driver.Value{{
				"catalog-corr",
				[]byte(`{"provider":"backstage","entity_ref":"component:default/checkout-api","display_name":"Checkout API","repository_id":"repo-checkout","service_id":"service:checkout-api","outcome":"exact","reason":"catalog repository id matches"}`),
			}},
		}, nil
	case strings.Contains(query, "container_image_identity_current_supports"):
		return &incidentFakeRows{
			cols: []string{"fact_id", "source_confidence", "payload"},
			rows: [][]driver.Value{{
				"image-identity", "derived",
				[]byte(`{"digest":"sha256:runtime","image_ref":"registry.example/checkout@sha256:runtime","repository_id":"repo-checkout","source_repository_ids":["repo-checkout"],"outcome":"exact","identity_strength":"digest"}`),
			}},
		}, nil
	case arg0 == "reducer_ci_cd_run_correlation":
		return &incidentFakeRows{
			cols: []string{"fact_id", "payload"},
			rows: [][]driver.Value{{
				"cicd-run",
				[]byte(`{"provider":"github","run_id":"42","repository_id":"repo-checkout","commit_sha":"abc123def456","artifact_digest":"sha256:runtime","outcome":"exact"}`),
			}},
		}, nil
	case strings.Contains(query, "fact.fact_kind = 'reducer_kubernetes_correlation'"):
		return &incidentFakeRows{cols: incidentFactCols, rows: [][]driver.Value{{
			"k8s-corr", "kubernetes:cluster:prod", "gen-k8s", "derived",
			"kubernetes://prod", "k8s-corr", observedAt, "1.0.0",
			[]byte(`{"cluster_id":"prod","namespace":"payments","workload_name":"checkout-api-workload","workload_object_id":"k8s://prod/apps/v1/deployments/payments/checkout-api","image_ref":"registry.example/checkout@sha256:runtime","source_digest":"sha256:runtime","outcome":"exact"}`),
		}}}, nil
	case strings.Contains(query, "entity_type = 'PagerDutyDeclaration'"):
		return &incidentFakeRows{
			cols: []string{"entity_id", "repo_id", "relative_path", "entity_name", "start_line", "end_line", "metadata"},
			rows: [][]driver.Value{{
				"declared-entity", "repo-pagerduty-config", "infra/pagerduty.tf", "checkout_api", int64(1), int64(12),
				[]byte(`{"source_class":"declared","service_name":"checkout-api","service_name_resolution":"literal","outcome":"exact","declaration_kind":"pagerduty_service"}`),
			}},
		}, nil
	case strings.Contains(query, "fact.fact_kind = 'incident_routing.applied_pagerduty_resource'"):
		return &incidentFakeRows{cols: incidentFactCols, rows: [][]driver.Value{{
			"applied-routing", "terraform:state:prod", "gen-state", "reported",
			"terraform://prod", "applied-routing", observedAt, "1.0.0",
			[]byte(`{"source_class":"applied","source_kind":"terraform_state","outcome":"exact","resource_class":"service","terraform_state_address":"module.checkout.pagerduty_service.main","resource_type":"pagerduty_service","resource_name":"main","module_address":"module.checkout","provider_address":"registry.terraform.io/pagerduty/pagerduty","scope_id":"terraform:state:prod","state_generation_id":"gen-state","state_lineage":"lin-1","backend_kind":"s3","locator_hash":"loc-1","declared_match_state":"matched","redaction_state":"none","provider_object_id":"PSVC1"}`),
		}}}, nil
	case strings.Contains(query, "fact.fact_kind = 'incident_routing.observed_pagerduty_service'"):
		return &incidentFakeRows{cols: incidentFactCols, rows: [][]driver.Value{{
			"observed-own", "pagerduty:account:prod", "gen-obs", "observed",
			serviceURL + "/observed", "observed-own", observedAt, "1.0.0",
			[]byte(fmt.Sprintf(`{"provider":"pagerduty","source_class":"observed","source_kind":"pagerduty_api","outcome":"exact","resource_class":"service","provider_object_id":"PSVC1","scope_id":"pagerduty:account:prod","declared_match_state":"matched","redaction_state":"none","service_id":"PSVC1","status":"active","source_url":%q}`, serviceURL+"/observed")),
		}}}, nil
	case strings.Contains(query, "event_kind = 'pull_request_merged'"):
		return &incidentFakeRows{
			cols: []string{"trigger_id", "provider", "repository_full_name", "target_sha", "pull_request_number", "pull_request_url", "pull_request_title"},
			rows: [][]driver.Value{{
				"trigger-1", "github", "eshu/checkout", "abc123def456", "42",
				"https://github.com/eshu/checkout/pull/42", "Fix OPS-123",
			}},
		}, nil
	case strings.Contains(query, "fact.fact_kind = 'work_item.record'"):
		return &incidentFakeRows{cols: incidentFactCols, rows: [][]driver.Value{{
			"wi-fact", "jira:cloud:prod", "gen-wi", "reported", "jira://OPS-123", "OPS-123", observedAt, "1.0.0",
			[]byte(`{"provider":"jira_cloud","provider_work_item_id":"10001","work_item_key":"OPS-123","summary":"Checkout spike fix"}`),
		}}}, nil
	default:
		return &incidentFakeRows{cols: incidentFactCols}, nil
	}
}

type incidentFakeRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *incidentFakeRows) Columns() []string { return r.cols }
func (r *incidentFakeRows) Close() error      { return nil }
func (r *incidentFakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func incidentSeededMux(t testing.TB) http.Handler {
	t.Helper()
	registerIncidentFakeDriver()
	db, err := sql.Open(incidentFakeDriverName, "")
	if err != nil {
		t.Fatalf("open incident fake db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Getenv:                    func(string) string { return "" },
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

var incidentStampPattern = regexp.MustCompile(`"(observed_at|as_of)":"([^"]*)"`)

func normalizeIncidentParityBody(body string) string {
	now := time.Now()
	return incidentStampPattern.ReplaceAllStringFunc(body, func(field string) string {
		parts := incidentStampPattern.FindStringSubmatch(field)
		stamp, err := time.Parse(time.RFC3339, parts[2])
		if err != nil || stamp.Sub(now).Abs() > 2*time.Minute {
			return field
		}
		return `"` + parts[1] + `":"NORMALIZED"`
	})
}

func assertIncidentParity(t *testing.T, name string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d (body=%q want=%q)", name, got.Code, want.Code, got.Body.String(), want.Body.String())
	}
	if gBody, wBody := normalizeIncidentParityBody(got.Body.String()), normalizeIncidentParityBody(want.Body.String()); gBody != wBody {
		t.Errorf("%s: body differs\ngot  %q\nwant %q", name, gBody, wBody)
	}
	seen := map[string]bool{}
	for _, h := range []http.Header{got.Header(), want.Header()} {
		for k := range h {
			if seen[k] || scannerParitySkipHeaders[k] {
				continue
			}
			seen[k] = true
			if gv, wv := got.Header().Values(k), want.Header().Values(k); !equalStrings(gv, wv) {
				t.Errorf("%s: header %s = %q, want %q", name, k, gv, wv)
			}
		}
	}
}

func TestIncidentsParityAndShapes(t *testing.T) {
	t.Parallel()

	library := incidentSeededMux(t)
	coreHits := &countingLibrary{body: "unused"}
	coreOrigin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.calls.Add(1)
		library.ServeHTTP(w, r)
	})
	upstream := newLingerServer(t, coreOrigin)
	t.Cleanup(upstream.Close)

	srv := NewServer(upstream.URL, skeletonTestKey).
		WithIncidentCompute(true).WithIncidentHandler(library).WithIncidentReady(true)
	counter := InstallCoreCallCounter(srv)
	onHandler := srv.Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	fwdSrv := NewServer(upstream.URL, skeletonTestKey).
		WithIncidentHandler(library).WithIncidentReady(true)
	fwdHandler := fwdSrv.Handler(DefaultV0Sunset)

	cases := []struct {
		name   string
		target string
		accept string
		status int
	}{
		{"200 v0 json", "/api/v0/incidents/PRUN123/context", "", http.StatusOK},
		{"200 v0 envelope", "/api/v0/incidents/PRUN123/context", EnvelopeMIME, http.StatusOK},
		{"200 v1 alias", "/api/v1/incidents/PRUN123/context", "", http.StatusOK},
		{"404 trailing slash parity", "/api/v0/incidents/PRUN123/context/", "", http.StatusNotFound},
		{"400 invalid since", "/api/v0/incidents/PRUN123/context?since=not-rfc3339", "", http.StatusBadRequest},
		{"400 invalid until", "/api/v0/incidents/PRUN123/context?until=not-rfc3339", "", http.StatusBadRequest},
		{"400 invalid limit", "/api/v0/incidents/PRUN123/context?limit=101", "", http.StatusBadRequest},
		{"404 missing", "/api/v0/incidents/P404/context", "", http.StatusNotFound},
		{"404 envelope", "/api/v0/incidents/P404/context", EnvelopeMIME, http.StatusNotFound},
		{"409 ambiguous", "/api/v0/incidents/P409/context", "", http.StatusConflict},
	}

	for _, tc := range cases {
		want := serveRepositoriesIdentical(standalone, tc.target, tc.accept)
		got := serveRepositoriesIdentical(onHandler, tc.target, tc.accept)
		if got.Code != tc.status {
			t.Errorf("%s: status = %d, want %d (body=%q)", tc.name, got.Code, tc.status, got.Body.String())
		}
		assertIncidentParity(t, tc.name+"/standalone", got, want)
		counter.AssertZero(t, tc.name)

		before := coreHits.callCount()
		fwdSrv.WithIncidentCompute(false)
		offRec := serveRepositoriesIdentical(fwdHandler, tc.target, tc.accept)
		if hits := coreHits.callCount(); hits != before+1 {
			t.Errorf("%s: OFF hits %d -> %d, want +1", tc.name, before, hits)
		}
		fwdSrv.WithIncidentCompute(true)
		localRec := serveRepositoriesIdentical(fwdHandler, tc.target, tc.accept)
		if hits := coreHits.callCount(); hits != before+1 {
			t.Errorf("%s: ON hits %d -> %d, want 0 core calls", tc.name, before+1, hits)
		}
		assertIncidentParity(t, tc.name+"/off-forward", localRec, offRec)
	}

	// Verify 200 payload exercised routing, runtime, image view, and review legs.
	okRec := serveRepositoriesIdentical(onHandler, "/api/v0/incidents/PRUN123/context", "")
	for _, want := range []string{
		"PRUN123", "CHG-OWN-1", "declared-entity", "applied-routing", "observed-own",
		"checkout-api-workload", "sha256:runtime", "abc123def456", "OPS-123",
	} {
		if !strings.Contains(okRec.Body.String(), want) {
			t.Errorf("200 body missing %q: %s", want, okRec.Body.String())
		}
	}

	// 401 keyless & junk non-session cookie reject locally without contacting core.
	for _, tc := range []struct {
		name   string
		cookie string
	}{
		{name: "keyless"},
		{name: "junk cookie", cookie: "theme=dark"},
	} {
		before := coreHits.callCount()
		req := httptest.NewRequest(http.MethodGet, "/api/v0/incidents/PRUN123/context", nil)
		if tc.cookie != "" {
			req.Header.Set("Cookie", tc.cookie)
		}
		rec := httptest.NewRecorder()
		onHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || coreHits.callCount() != before {
			t.Errorf("%s = (%d, core=%d->%d), want 401 with 0 core hits", tc.name, rec.Code, before, coreHits.callCount())
		}
	}

	// Foreign bearer and session cookies relay explicitly to core even when ON.
	for _, tc := range []struct {
		name, header, value string
	}{
		{"foreign bearer", "Authorization", "Bearer foreign-scoped-token"},
		{"session cookie", "Cookie", "eshu_session=opaque-session-id"},
	} {
		before := coreHits.callCount()
		req := httptest.NewRequest(http.MethodGet, "/api/v0/incidents/PRUN123/context", nil)
		req.Header.Set(tc.header, tc.value)
		rec := httptest.NewRecorder()
		onHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || coreHits.callCount() != before+1 {
			t.Errorf("%s relay = (%d, core=%d->%d), want core 401 with +1 core hit", tc.name, rec.Code, before, coreHits.callCount())
		}
	}

	// 403 family-deny envelope shape when future authorizer rejects non-all-scopes.
	denyRec := httptest.NewRecorder()
	denyReq := authedRequest(http.MethodGet, "/api/v0/incidents/PRUN123/context")
	srv.serveWaveComputeLocalAs(denyRec, denyReq, false, mustWaveComputeLaneIndex(WaveLaneIncident), authorizeW8bNarrowSharedKey, w8bNarrowFamilyDenyMessage)
	if denyRec.Code != http.StatusForbidden || !strings.Contains(denyRec.Body.String(), w8bNarrowFamilyDenyMessage) {
		t.Errorf("403 deny = (%d, %q)", denyRec.Code, denyRec.Body.String())
	}

	// 503 fail-closed when ON + unready/unwired with zero core calls.
	unreadySrv := NewServer(upstream.URL, skeletonTestKey).WithIncidentCompute(true).WithIncidentReady(false)
	unreadyCounter := InstallCoreCallCounter(unreadySrv)
	rec503 := serveRepositoriesIdentical(unreadySrv.Handler(DefaultV0Sunset), "/api/v0/incidents/PRUN123/context", "")
	if rec503.Code != http.StatusServiceUnavailable {
		t.Errorf("unready status = %d, want 503", rec503.Code)
	}
	unreadyCounter.AssertZero(t, "unready 503")
}

// Not parallel: swaps http.DefaultTransport.
func TestIncidentsOnUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	orig := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = orig })

	library := incidentSeededMux(t)
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)

	srv := NewServer(upstream.URL, skeletonTestKey).
		WithIncidentCompute(true).WithIncidentHandler(library).WithIncidentReady(true)
	counter := InstallCoreCallCounter(srv)
	handler := srv.Handler(DefaultV0Sunset)

	for _, target := range []string{
		"/api/v0/incidents/PRUN123/context",
		"/api/v0/incidents/PRUN123/context?since=bad",
		"/api/v0/incidents/P404/context",
		"/api/v0/incidents/P409/context",
	} {
		rec := serveRepositoriesIdentical(handler, target, "")
		if rec.Code >= http.StatusInternalServerError {
			t.Errorf("%s = %d %q, want non-5xx", target, rec.Code, rec.Body.String())
		}
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultClient calls = %d, want 0", got)
	}
	if core.hits != 0 {
		t.Fatalf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "incidents default transport tripwire")
}

func BenchmarkIncidentContextLocalVsRelay(b *testing.B) {
	const path = "/api/v0/incidents/PRUN123/context"
	b.Run("local", func(b *testing.B) {
		library := incidentSeededMux(b)
		core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
		mux := http.NewServeMux()
		mux.Handle("/", core.handler())
		upstream := newLingerServer(b, mux)
		b.Cleanup(upstream.Close)
		srv := NewServer(upstream.URL, skeletonTestKey).
			WithIncidentCompute(true).WithIncidentHandler(library).WithIncidentReady(true)
		handler := srv.Handler(DefaultV0Sunset)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest(http.MethodGet, path))
		if rec.Code != http.StatusOK || core.hits != 0 {
			b.Fatalf("warmup local = %d core=%d, want 200/0", rec.Code, core.hits)
		}
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec = httptest.NewRecorder()
			handler.ServeHTTP(rec, authedRequest(http.MethodGet, path))
		}
	})
	b.Run("relay", func(b *testing.B) {
		library := incidentSeededMux(b)
		coreHits := &countingLibrary{body: "unused"}
		mux := http.NewServeMux()
		mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.calls.Add(1)
			library.ServeHTTP(w, r)
		}))
		upstream := newLingerServer(b, mux)
		b.Cleanup(upstream.Close)
		handler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, authedRequest(http.MethodGet, path))
		if rec.Code != http.StatusOK || coreHits.callCount() != 1 {
			b.Fatalf("warmup relay = %d core=%d, want 200/1", rec.Code, coreHits.callCount())
		}
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec = httptest.NewRecorder()
			handler.ServeHTTP(rec, authedRequest(http.MethodGet, path))
		}
	})
}
