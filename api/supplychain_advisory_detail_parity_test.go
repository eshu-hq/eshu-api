// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
)

// Advisory evidence detail projection parity (#12312): exercises the REAL
// pinned coreserve advisory mux wired behind eshu-api's supply-chain compute
// lane over a fake PostgreSQL driver returning canonical vulnerability facts,
// proving exact status codes, projected shapes, detail_drilldown, and
// truth.omissions across detail=summary, detail=handles, detail=full, and
// invalid detail=bogus (400).

type advisoryDetailPGConnector struct {
	queries *atomic.Int64
}

func (c advisoryDetailPGConnector) Connect(context.Context) (driver.Conn, error) {
	return &advisoryDetailPGConn{queries: c.queries}, nil
}
func (advisoryDetailPGConnector) Driver() driver.Driver { return advisoryDetailPGDriver{} }

type advisoryDetailPGDriver struct{}

func (advisoryDetailPGDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("use connector")
}

type advisoryDetailPGConn struct {
	queries *atomic.Int64
}

func (*advisoryDetailPGConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (*advisoryDetailPGConn) Close() error              { return nil }
func (*advisoryDetailPGConn) Begin() (driver.Tx, error) { return contentSearchPGTx{}, nil }
func (*advisoryDetailPGConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return contentSearchPGTx{}, nil
}
func (*advisoryDetailPGConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c *advisoryDetailPGConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	c.queries.Add(1)
	observed := time.Date(2026, 5, 24, 12, 0, 0, 0, time.UTC)
	return newStaticRows(
		[]string{"fact_id", "fact_kind", "source_confidence", "observed_at", "schema_version", "payload"},
		[][]driver.Value{
			{
				"fact:cve:1", "vulnerability.cve", "reported", observed, "1.0",
				[]byte(`{"source":"nvd","advisory_id":"CVE-2024-0001","cve_id":"CVE-2024-0001","severity_label":"critical","cvss_score":9.8,"cwes":["CWE-79"]}`),
			},
			{
				"fact:pkg:1", "vulnerability.affected_package", "reported", observed, "1.0",
				[]byte(`{"source":"ghsa","advisory_id":"GHSA-1234-5678-abcd","cve_id":"CVE-2024-0001","ghsa_id":"GHSA-1234-5678-abcd","ecosystem":"npm","package_id":"npm:lodash","purl":"pkg:npm/lodash","fixed_versions":["4.17.21"]}`),
			},
			{
				"fact:epss:1", "vulnerability.epss_score", "reported", observed, "1.0",
				[]byte(`{"source":"epss","cve_id":"CVE-2024-0001","probability":"0.85","percentile":"0.99","score_date":"2026-05-20"}`),
			},
			{
				"fact:kev:1", "vulnerability.known_exploited", "reported", observed, "1.0",
				[]byte(`{"source":"cisa_kev","cve_id":"CVE-2024-0001","date_added":"2026-01-10","due_date":"2026-01-31","required_action":"Apply update","known_ransomware_campaign_use":"Known"}`),
			},
			{
				"fact:ref:1", "vulnerability.reference", "reported", observed, "1.0",
				[]byte(`{"source":"nvd","advisory_id":"CVE-2024-0001","cve_id":"CVE-2024-0001","reference_type":"ADVISORY","url":"https://nvd.nist.gov/vuln/detail/CVE-2024-0001"}`),
			},
		},
	), nil
}

func newAdvisoryDetailLibrary(t *testing.T) (http.Handler, *atomic.Int64) {
	t.Helper()
	queries := &atomic.Int64{}
	db := sql.OpenDB(advisoryDetailPGConnector{queries: queries})
	t.Cleanup(func() { _ = db.Close() })

	mux, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
		DB:                        db,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Governance:                localquery.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Logger:                    slog.New(slog.DiscardHandler),
		Profile:                   localquery.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux, queries
}

func TestSupplyChainAdvisoryEvidenceDetailCoreserveParity(t *testing.T) {
	t.Parallel()

	library, queries := newAdvisoryDetailLibrary(t)
	standaloneLibrary, _ := newAdvisoryDetailLibrary(t)
	srv, handler, core := advisoryServer(t, library, true, nil)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, standaloneLibrary)), DefaultV0Sunset)

	t.Run("detail summary projects counts and omits heavy arrays with omissions", func(t *testing.T) {
		target := "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001&detail=summary"
		got := serveScannerIdentical(handler, target, EnvelopeMIME)
		want := serveScannerIdentical(standalone, target, EnvelopeMIME)
		assertScannerParity(t, "detail=summary", got, want)
		if got.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", got.Code, got.Body.String())
		}

		var env struct {
			Data  map[string]any `json:"data"`
			Truth struct {
				Omissions []map[string]any `json:"omissions"`
			} `json:"truth"`
		}
		if err := json.Unmarshal(got.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode envelope: %v", err)
		}
		if env.Data["detail"] != "summary" {
			t.Fatalf("detail = %#v, want summary", env.Data["detail"])
		}
		if _, ok := env.Data["detail_drilldown"].(map[string]any); !ok {
			t.Fatalf("detail=summary missing detail_drilldown: %#v", env.Data)
		}
		if len(env.Truth.Omissions) == 0 {
			t.Fatalf("detail=summary missing truth.omissions")
		}
		row := env.Data["advisories"].([]any)[0].(map[string]any)
		for _, wantKey := range []string{"source_count", "affected_package_count", "epss_count", "kev_count", "reference_count", "evidence_fact_count", "source_summaries", "epss_summary", "kev_summary"} {
			if _, ok := row[wantKey]; !ok {
				t.Errorf("detail=summary row missing %q: %#v", wantKey, row)
			}
		}
		for _, omitted := range []string{"sources", "affected_packages", "epss", "kev", "references", "evidence_fact_ids"} {
			if _, present := row[omitted]; present {
				t.Errorf("detail=summary row must omit %q: %#v", omitted, row)
			}
		}
	})

	t.Run("detail handles keeps projected handle arrays with omissions", func(t *testing.T) {
		target := "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001&detail=handles"
		got := serveScannerIdentical(handler, target, EnvelopeMIME)
		want := serveScannerIdentical(standalone, target, EnvelopeMIME)
		assertScannerParity(t, "detail=handles", got, want)
		if got.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", got.Code, got.Body.String())
		}

		var env struct {
			Data  map[string]any `json:"data"`
			Truth struct {
				Omissions []map[string]any `json:"omissions"`
			} `json:"truth"`
		}
		if err := json.Unmarshal(got.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode envelope: %v", err)
		}
		if env.Data["detail"] != "handles" {
			t.Fatalf("detail = %#v, want handles", env.Data["detail"])
		}
		if _, ok := env.Data["detail_drilldown"].(map[string]any); !ok {
			t.Fatalf("detail=handles missing detail_drilldown: %#v", env.Data)
		}
		if len(env.Truth.Omissions) == 0 {
			t.Fatalf("detail=handles missing truth.omissions")
		}
		row := env.Data["advisories"].([]any)[0].(map[string]any)
		for _, wantKey := range []string{"sources", "affected_packages", "epss", "kev", "references", "evidence_fact_ids", "source_count"} {
			if _, ok := row[wantKey]; !ok {
				t.Errorf("detail=handles row missing %q: %#v", wantKey, row)
			}
		}
	})

	t.Run("detail full returns unmodified evidence rows without drilldown or omissions", func(t *testing.T) {
		for _, target := range []string{
			"/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001&detail=full",
			"/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001",
		} {
			got := serveScannerIdentical(handler, target, EnvelopeMIME)
			want := serveScannerIdentical(standalone, target, EnvelopeMIME)
			assertScannerParity(t, target, got, want)
			if got.Code != http.StatusOK {
				t.Fatalf("%s: status = %d, want 200 (body=%s)", target, got.Code, got.Body.String())
			}

			var env struct {
				Data  map[string]any `json:"data"`
				Truth struct {
					Omissions []map[string]any `json:"omissions"`
				} `json:"truth"`
			}
			if err := json.Unmarshal(got.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode envelope: %v", err)
			}
			if env.Data["detail"] != "full" {
				t.Fatalf("%s: detail = %#v, want full", target, env.Data["detail"])
			}
			if _, hasDrill := env.Data["detail_drilldown"]; hasDrill {
				t.Fatalf("%s: detail=full must not include detail_drilldown", target)
			}
			if len(env.Truth.Omissions) != 0 {
				t.Fatalf("%s: detail=full must have no truth.omissions, got %#v", target, env.Truth.Omissions)
			}
			row := env.Data["advisories"].([]any)[0].(map[string]any)
			if _, hasSummary := row["source_summaries"]; hasSummary {
				t.Fatalf("%s: detail=full unexpectedly projected source_summaries", target)
			}
			if _, ok := row["sources"].([]any); !ok {
				t.Fatalf("%s: detail=full missing sources: %#v", target, row)
			}
		}
	})

	t.Run("invalid detail bogus returns 400 before touching store", func(t *testing.T) {
		before := queries.Load()
		target := "/api/v0/supply-chain/advisories/evidence?limit=10&cve_id=CVE-2024-0001&detail=bogus"
		got := serveScannerIdentical(handler, target, "")
		want := serveScannerIdentical(standalone, target, "")
		assertScannerParity(t, "detail=bogus", got, want)
		if got.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body=%s)", got.Code, got.Body.String())
		}
		if !strings.Contains(got.Body.String(), "detail must be one of: summary, handles, full") {
			t.Fatalf("body = %q, want fixed detail validation message", got.Body.String())
		}
		if queries.Load() != before {
			t.Fatalf("db queries = %d, want 0 on detail=bogus 400", queries.Load()-before)
		}
	})

	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}
