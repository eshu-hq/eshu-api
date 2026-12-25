// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	runtimedeclaration "github.com/eshu-hq/eshu-api/internal/query/runtime/declaration"
)

// TestMain registers the runtime-declarations capability row before any
// graphread test runs. Like internal/query/runtime/declaration/main_test.go,
// graphread's test binary cannot blank-import internal/query/contract without
// pulling the full query/vulnsource file-reading closure across the
// TestLiveNeo4jProofOpensNoFile guard, so it registers Support() directly from
// the single source of truth that production uses.
func TestMain(m *testing.M) {
	querycontract.RegisterCapabilities(
		querycontract.CapabilityRegistration{
			Capability: runtimedeclaration.Capability,
			Support:    runtimedeclaration.Support(),
		},
	)
	os.Exit(m.Run())
}

type liveRuntimeDeclResponse struct {
	Declarations []struct {
		RepoID              string  `json:"repo_id"`
		RepoName            string  `json:"repo_name"`
		RelativePath        string  `json:"relative_path"`
		ScopeDir            string  `json:"scope_dir"`
		LineNumber          int     `json:"line_number"`
		OrderIndex          int     `json:"order_index"`
		Runtime             string  `json:"runtime"`
		SourceKind          string  `json:"source_kind"`
		ToolName            *string `json:"tool_name"`
		RawSpec             string  `json:"raw_spec"`
		SpecKind            string  `json:"spec_kind"`
		VersionMajor        *int    `json:"version_major"`
		VersionMinor        *int    `json:"version_minor"`
		VersionPatch        *int    `json:"version_patch"`
		Distribution        *string `json:"distribution"`
		RangeLower          *string `json:"range_lower"`
		RangeUpper          *string `json:"range_upper"`
		RangeLowerMajor     *int    `json:"range_lower_major"`
		RangeUpperMajor     *int    `json:"range_upper_major"`
		RangeLowerInclusive *bool   `json:"range_lower_inclusive"`
		RangeUpperInclusive *bool   `json:"range_upper_inclusive"`
	} `json:"declarations"`
	Count                  int            `json:"count"`
	Limit                  int            `json:"limit"`
	Truncated              bool           `json:"truncated"`
	NextCursor             string         `json:"next_cursor"`
	Filters                map[string]any `json:"filters"`
	ExcludedFromComparison struct {
		Total      int            `json:"total"`
		BySpecKind map[string]int `json:"by_spec_kind"`
	} `json:"excluded_from_comparison"`
	PartialReasons []string `json:"partial_reasons"`
}

func postLiveRuntimeDecl(t *testing.T, h http.Handler, apiKey, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v0/runtime-declarations/query", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeLiveRuntimeDecl(t *testing.T, rec *httptest.ResponseRecorder) liveRuntimeDeclResponse {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s, want 200", rec.Code, rec.Body.String())
	}
	var out liveRuntimeDeclResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal response %q: %v", rec.Body.String(), err)
	}
	return out
}

// TestLiveRuntimeDeclarationGraphProof is the container proof for #440
// (POST /api/v0/runtime-declarations/query): every statement the real
// coreserve runtime-declaration handler emits (pageStatement,
// excludedStatement with version_below and major_below, and
// readmodel.QueryRepositoryNamesByID) passes the production write-token
// scanner and executes under AccessModeRead through graphread.QueryRunner
// against Community Neo4j. It opens zero files and cleans up its uniquely
// prefixed fixture nodes via t.Cleanup.
func TestLiveRuntimeDeclarationGraphProof(t *testing.T) {
	uri := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if uri == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: runtime-declarations live proof needs a local neo4j container")
	}
	user, pass, database := liveCredentials()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	raw, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw driver: %v", err)
	}
	t.Cleanup(func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer closeCancel()
		_ = raw.Close(closeCtx)
	})

	cfg, enabled, err := LoadConfig(envMap(map[string]string{
		EnvURI: uri, EnvUsername: user, EnvPassword: pass, EnvDatabase: database,
	}), "neo4j")
	if err != nil || !enabled {
		t.Fatalf("LoadConfig: (%v, %v)", enabled, err)
	}
	src, err := OpenSource(cfg)
	if err != nil {
		t.Fatalf("OpenSource: %v", err)
	}
	t.Cleanup(func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer closeCancel()
		_ = src.Close(closeCtx)
	})

	runner := src.QueryRunner().ForRuntimeDeclarationsLane()
	const liveKey = "runtime-decl-live-key"
	rawMux := http.NewServeMux()
	(&runtimedeclaration.Handler{
		Neo4j:   runner,
		Profile: querycontract.ProfileProduction,
	}).Mount(rawMux)
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+liveKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		rawMux.ServeHTTP(w, r)
	})

	suffix := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UTC().UnixNano())
	repoAlpha := "rtdecl-alpha-" + suffix
	repoBeta := "rtdecl-beta-" + suffix
	nameAlpha := "alpha-service-" + suffix
	nameBeta := "beta-worker-" + suffix
	seedParams := map[string]any{
		"repo_alpha": repoAlpha,
		"repo_beta":  repoBeta,
		"name_alpha": nameAlpha,
		"name_beta":  nameBeta,
	}

	liveExec(ctx, t, raw, database, `
CREATE (ra:Repository {id: $repo_alpha, name: $name_alpha})
CREATE (rb:Repository {id: $repo_beta, name: $name_beta})
CREATE (d1:RuntimeDeclaration {
  repo_id: $repo_alpha, relative_path: '.nvmrc', scope_dir: '.',
  line_number: 1, order_index: 0, runtime: 'node', source_kind: 'nvmrc',
  raw_spec: '18.19.1', spec_kind: 'exact',
  version_major: 18, version_minor: 19, version_patch: 1
})
CREATE (d2:RuntimeDeclaration {
  repo_id: $repo_alpha, relative_path: 'services/web/package.json', scope_dir: 'services/web',
  line_number: 12, order_index: 0, runtime: 'node', source_kind: 'package_json',
  raw_spec: '20.9.0', spec_kind: 'exact',
  version_major: 20, version_minor: 9, version_patch: 0
})
CREATE (d3:RuntimeDeclaration {
  repo_id: $repo_alpha, relative_path: 'services/legacy/.nvmrc', scope_dir: 'services/legacy',
  line_number: 1, order_index: 0, runtime: 'node', source_kind: 'nvmrc',
  raw_spec: '20', spec_kind: 'partial',
  version_major: 20
})
CREATE (d4:RuntimeDeclaration {
  repo_id: $repo_alpha, relative_path: 'services/range/package.json', scope_dir: 'services/range',
  line_number: 8, order_index: 0, runtime: 'node', source_kind: 'package_json',
  raw_spec: '>=18 <22', spec_kind: 'range',
  range_lower: '18', range_upper: '22',
  range_lower_major: 18, range_upper_major: 22,
  range_lower_inclusive: true, range_upper_inclusive: false
})
CREATE (d5:RuntimeDeclaration {
  repo_id: $repo_alpha, relative_path: 'services/alias/.nvmrc', scope_dir: 'services/alias',
  line_number: 1, order_index: 0, runtime: 'node', source_kind: 'nvmrc',
  raw_spec: 'lts/*', spec_kind: 'alias'
})
CREATE (d6:RuntimeDeclaration {
  repo_id: $repo_beta, relative_path: '.python-version', scope_dir: '.',
  line_number: 1, order_index: 0, runtime: 'python', source_kind: 'python_version',
  tool_name: 'pyenv', raw_spec: '3.11.6', spec_kind: 'exact',
  version_major: 3, version_minor: 11, version_patch: 6, distribution: 'cpython'
})
CREATE (ra)-[:DECLARES_RUNTIME]->(d1)
CREATE (ra)-[:DECLARES_RUNTIME]->(d2)
CREATE (ra)-[:DECLARES_RUNTIME]->(d3)
CREATE (ra)-[:DECLARES_RUNTIME]->(d4)
CREATE (ra)-[:DECLARES_RUNTIME]->(d5)
CREATE (rb)-[:DECLARES_RUNTIME]->(d6)`, seedParams)
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanCancel()
		liveExec(cleanCtx, t, raw, database, `
MATCH (n)
WHERE (n:Repository AND n.id IN [$repo_alpha, $repo_beta])
   OR (n:RuntimeDeclaration AND n.repo_id IN [$repo_alpha, $repo_beta])
DETACH DELETE n`, seedParams)
	})

	t.Run("filter by repo_ids and runtime hydrates repository names", func(t *testing.T) {
		body := fmt.Sprintf(`{"repo_ids":[%q,%q],"runtime":"python","source_kind":"python_version"}`, repoAlpha, repoBeta)
		got := decodeLiveRuntimeDecl(t, postLiveRuntimeDecl(t, mux, liveKey, body))
		if got.Count != 1 || len(got.Declarations) != 1 || got.Truncated {
			t.Fatalf("got count=%d len=%d truncated=%v, want 1 row not truncated", got.Count, len(got.Declarations), got.Truncated)
		}
		row := got.Declarations[0]
		if row.RepoID != repoBeta || row.RepoName != nameBeta || row.RawSpec != "3.11.6" {
			t.Fatalf("row = %+v, want repo=%s name=%s raw_spec=3.11.6", row, repoBeta, nameBeta)
		}
		if row.ToolName == nil || *row.ToolName != "pyenv" || row.Distribution == nil || *row.Distribution != "cpython" {
			t.Fatalf("nullable strings = (tool=%v dist=%v), want (pyenv, cpython)", row.ToolName, row.Distribution)
		}
		if row.VersionMajor == nil || *row.VersionMajor != 3 || row.VersionMinor == nil || *row.VersionMinor != 11 || row.VersionPatch == nil || *row.VersionPatch != 6 {
			t.Fatalf("version parts = (%v, %v, %v), want (3, 11, 6)", row.VersionMajor, row.VersionMinor, row.VersionPatch)
		}
	})

	t.Run("version_below compares precision and reports excluded spec kinds", func(t *testing.T) {
		body := fmt.Sprintf(`{"repo_ids":[%q],"runtime":"node","version_below":"20.10"}`, repoAlpha)
		got := decodeLiveRuntimeDecl(t, postLiveRuntimeDecl(t, mux, liveKey, body))
		if got.Count != 2 || len(got.Declarations) != 2 {
			t.Fatalf("version_below 20.10 count=%d rows=%+v, want 2 (18.19.1 and 20.9.0)", got.Count, got.Declarations)
		}
		if got.Declarations[0].RawSpec != "18.19.1" || got.Declarations[1].RawSpec != "20.9.0" {
			t.Fatalf("raw_specs = [%s, %s], want [18.19.1, 20.9.0]", got.Declarations[0].RawSpec, got.Declarations[1].RawSpec)
		}
		if got.Declarations[0].RepoName != nameAlpha {
			t.Errorf("repo_name = %q, want %q", got.Declarations[0].RepoName, nameAlpha)
		}
		if got.ExcludedFromComparison.Total != 3 ||
			got.ExcludedFromComparison.BySpecKind["partial"] != 1 ||
			got.ExcludedFromComparison.BySpecKind["range"] != 1 ||
			got.ExcludedFromComparison.BySpecKind["alias"] != 1 {
			t.Fatalf("excluded = %+v, want total=3 {partial:1 range:1 alias:1}", got.ExcludedFromComparison)
		}
		wantReasons := []string{
			"runtime_declaration_alias_specs_excluded",
			"runtime_declaration_partial_specs_excluded",
			"runtime_declaration_range_specs_excluded",
		}
		if strings.Join(got.PartialReasons, ",") != strings.Join(wantReasons, ",") {
			t.Fatalf("partial_reasons = %v, want %v", got.PartialReasons, wantReasons)
		}
	})

	t.Run("major_below returns strictly lower majors and excludes non-numeric specs", func(t *testing.T) {
		body := fmt.Sprintf(`{"repo_ids":[%q],"runtime":"node","major_below":20}`, repoAlpha)
		got := decodeLiveRuntimeDecl(t, postLiveRuntimeDecl(t, mux, liveKey, body))
		if got.Count != 1 || got.Declarations[0].RawSpec != "18.19.1" {
			t.Fatalf("major_below 20 = %+v, want only 18.19.1", got.Declarations)
		}
		if got.ExcludedFromComparison.Total != 2 ||
			got.ExcludedFromComparison.BySpecKind["range"] != 1 ||
			got.ExcludedFromComparison.BySpecKind["alias"] != 1 {
			t.Fatalf("excluded = %+v, want total=2 {range:1 alias:1}", got.ExcludedFromComparison)
		}
	})

	t.Run("keyset cursor pagination walks all seeded rows without gaps or duplicates", func(t *testing.T) {
		var collected []string
		cursor := ""
		for pages := 0; pages < 5; pages++ {
			reqMap := map[string]any{
				"repo_ids": []string{repoAlpha},
				"runtime":  "node",
				"limit":    2,
			}
			if cursor != "" {
				reqMap["cursor"] = cursor
			}
			rawReq, err := json.Marshal(reqMap)
			if err != nil {
				t.Fatalf("marshal page req: %v", err)
			}
			page := decodeLiveRuntimeDecl(t, postLiveRuntimeDecl(t, mux, liveKey, string(rawReq)))
			for _, row := range page.Declarations {
				collected = append(collected, row.RelativePath)
			}
			if !page.Truncated {
				if page.NextCursor != "" {
					t.Errorf("final page carries non-empty next_cursor %q", page.NextCursor)
				}
				break
			}
			if page.NextCursor == "" {
				t.Fatal("truncated page missing next_cursor")
			}
			cursor = page.NextCursor
		}
		wantPaths := []string{
			".nvmrc",
			"services/alias/.nvmrc",
			"services/legacy/.nvmrc",
			"services/range/package.json",
			"services/web/package.json",
		}
		if strings.Join(collected, ",") != strings.Join(wantPaths, ",") {
			t.Fatalf("paginated paths = %v, want %v", collected, wantPaths)
		}
	})

	t.Run("empty result set returns empty array", func(t *testing.T) {
		body := fmt.Sprintf(`{"repo_ids":[%q]}`, "rtdecl-nonexistent-"+suffix)
		got := decodeLiveRuntimeDecl(t, postLiveRuntimeDecl(t, mux, liveKey, body))
		if got.Count != 0 || len(got.Declarations) != 0 || got.Truncated || got.NextCursor != "" {
			t.Fatalf("empty query = %+v, want count=0 empty slice", got)
		}
	})

	t.Run("bad JSON unknown field and invalid comparison return 400", func(t *testing.T) {
		for name, body := range map[string]string{
			"malformed JSON":         "{",
			"unknown field":          `{"majorbelow":20}`,
			"major without runtime":  `{"major_below":20}`,
			"both comparison bounds": `{"runtime":"node","major_below":20,"version_below":"20.1"}`,
		} {
			rec := postLiveRuntimeDecl(t, mux, liveKey, body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s: status = %d body=%s, want 400", name, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("write statement is refused by scanner before reaching Neo4j", func(t *testing.T) {
		_, runErr := runner.Run(ctx, "CREATE (n:RuntimeDeclForbiddenProbe {id: $id}) RETURN n", map[string]any{"id": suffix})
		var coreErr *CoreGraphError
		if !errors.As(runErr, &coreErr) || coreErr.GraphReason() != reasonRefused {
			t.Fatalf("write attempt error = %v, want CoreGraphError reason=%s", runErr, reasonRefused)
		}
	})
}
