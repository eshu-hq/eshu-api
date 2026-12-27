// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codemodel

import (
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func goRootTestResult() map[string]any {
	return map[string]any{"labels": []any{"Function"}, "language": "go"}
}

func goRootTestEntity(source string) *querycontract.EntityContent {
	return &querycontract.EntityContent{Language: "go", SourceCache: source, RelativePath: "main.go"}
}

// TestNewDeadCodeGoPolicyContext proves the policy context resolves
// the language, normalizes source with comments stripped, and reads
// root kinds from result metadata first.
func TestNewDeadCodeGoPolicyContext(t *testing.T) {
	t.Parallel()

	result := goRootTestResult()
	result["metadata"] = map[string]any{"dead_code_root_kinds": []any{"go.cobra_run_signature"}}
	policy := NewDeadCodeGoPolicyContext(result, goRootTestEntity("// Serve handles requests\nfunc Serve(w http.ResponseWriter) {}"))
	if policy.Language != "go" {
		t.Errorf("Language = %q, want go", policy.Language)
	}
	if len(policy.RootKinds) != 1 || policy.RootKinds[0] != "go.cobra_run_signature" {
		t.Errorf("RootKinds = %v, want the metadata kinds", policy.RootKinds)
	}
}

// TestDeadCodeGoRootPredicates proves HTTP-handler, CLI-command, and
// framework-callback roots match on metadata kinds and on source
// signatures, and reject other languages and labels.
func TestDeadCodeGoRootPredicates(t *testing.T) {
	t.Parallel()

	handler := NewDeadCodeGoPolicyContext(
		map[string]any{"labels": []any{"Function"}, "metadata": map[string]any{"dead_code_root_kinds": []string{"go.net_http_handler_signature"}}},
		goRootTestEntity("func h() {}"),
	)
	if !deadCodeIsGoHTTPHandlerRoot(goRootTestResult(), handler) {
		t.Error("metadata handler kind must read as an HTTP handler root")
	}
	sourceHandler := DeadCodeGoPolicyContext{Language: "go"}
	if !deadCodeIsGoHTTPHandlerRoot(
		goRootTestResult(),
		DeadCodeGoPolicyContext{Language: "go", NormalizedSource: "func h(w http.responsewriter, r *http.request) {}"},
	) {
		_ = sourceHandler
		t.Error("http.ResponseWriter source signature must read as a handler root")
	}

	cli := DeadCodeGoPolicyContext{Language: "go", NormalizedSource: "run := func(cmd *cobra.command, args []string) {}"}
	if !deadCodeIsGoCLICommandRoot(goRootTestResult(), cli) {
		t.Error("cobra source signature must read as a CLI command root")
	}

	reconcile := map[string]any{"labels": []any{"Function"}, "name": "Reconcile"}
	callback := DeadCodeGoPolicyContext{
		Language:         "go",
		NormalizedSource: "func (r *r) reconcile(ctx context.context, req ctrl.request) (ctrl.result, error)",
	}
	if !deadCodeIsGoFrameworkCallbackRoot(reconcile, callback) {
		t.Error("controller-runtime reconcile signature must read as a callback root")
	}

	python := DeadCodeGoPolicyContext{Language: "python", NormalizedSource: "def h(): pass"}
	if deadCodeIsGoHTTPHandlerRoot(map[string]any{"labels": []any{"Function"}}, python) ||
		deadCodeIsGoCLICommandRoot(map[string]any{"labels": []any{"Function"}}, python) ||
		deadCodeIsGoFrameworkCallbackRoot(map[string]any{"labels": []any{"Function"}}, python) {
		t.Error("non-Go candidates must never read as Go roots")
	}
	variable := map[string]any{"labels": []any{"Variable"}}
	if deadCodeIsGoHTTPHandlerRoot(variable, handler) {
		t.Error("non-function labels must not read as handler roots")
	}
}

// TestDeadCodeIsGoSemanticRoot proves metadata semantic kinds keep a
// candidate rooted and count it once in the scan stats.
func TestDeadCodeIsGoSemanticRoot(t *testing.T) {
	t.Parallel()

	stats := &DeadCodePolicyStats{}
	policy := DeadCodeGoPolicyContext{Language: "go", RootKinds: []string{"go.type_reference"}}
	if !DeadCodeIsGoSemanticRoot(goRootTestResult(), policy, stats) {
		t.Error("semantic root kind must keep the candidate rooted")
	}
	if stats.GoSemanticRootsFromMetadata != 1 {
		t.Errorf("GoSemanticRootsFromMetadata = %d, want 1", stats.GoSemanticRootsFromMetadata)
	}
	plain := DeadCodeGoPolicyContext{Language: "go"}
	if DeadCodeIsGoSemanticRoot(goRootTestResult(), plain, stats) {
		t.Error("kind-less candidate must not read as a semantic root")
	}
}

// TestDeadCodeGoGinEchoFiberAndTestRoots verifies Gin/Echo/Fiber HTTP handler
// roots and Go test roots across both parser metadata and source fallback paths.
func TestDeadCodeGoGinEchoFiberAndTestRoots(t *testing.T) {
	t.Parallel()

	frameworkMeta := []string{"go.gin_handler", "go.echo_handler", "go.fiber_handler"}
	for _, kind := range frameworkMeta {
		stats := &DeadCodePolicyStats{}
		policy := DeadCodeGoPolicyContext{Language: "go", RootKinds: []string{kind}}
		if !DeadCodeIsGoFrameworkRoot(goRootTestResult(), policy, stats) {
			t.Errorf("metadata root kind %q was not treated as a Go framework root", kind)
		}
		if stats.ParserMetadataFrameworkRoots != 1 {
			t.Errorf("metadata root kind %q ParserMetadataFrameworkRoots = %d, want 1", kind, stats.ParserMetadataFrameworkRoots)
		}
	}

	frameworkSource := []struct {
		name string
		src  string
	}{
		{"gin", "func handle(c *gin.Context) {}"},
		{"echo", "func handle(c echo.Context) error { return nil }"},
		{"fiber", "func handle(c *fiber.Ctx) error { return nil }"},
	}
	for _, tc := range frameworkSource {
		stats := &DeadCodePolicyStats{}
		policy := NewDeadCodeGoPolicyContext(goRootTestResult(), goRootTestEntity(tc.src))
		if !DeadCodeIsGoFrameworkRoot(goRootTestResult(), policy, stats) {
			t.Errorf("%s source fallback was not treated as a Go framework root", tc.name)
		}
		if stats.SourceFallbackFrameworkRoots != 1 {
			t.Errorf("%s SourceFallbackFrameworkRoots = %d, want 1", tc.name, stats.SourceFallbackFrameworkRoots)
		}
	}

	testMeta := []string{
		"go.test_function",
		"go.benchmark_function",
		"go.fuzz_function",
		"go.example_function",
		"go.test_main_function",
	}
	for _, kind := range testMeta {
		stats := &DeadCodePolicyStats{}
		policy := DeadCodeGoPolicyContext{Language: "go", RootKinds: []string{kind}}
		if !DeadCodeIsGoFrameworkRoot(goRootTestResult(), policy, stats) {
			t.Errorf("metadata test root kind %q was not treated as a Go root", kind)
		}
	}

	testSources := []struct {
		name string
		fn   string
		path string
		src  string
		want bool
	}{
		{"Test", "TestCharge", "pkg/charge_test.go", "func TestCharge(t *testing.T) {}", true},
		{"Benchmark", "BenchmarkCharge", "pkg/charge_test.go", "func BenchmarkCharge(b *testing.B) {}", true},
		{"Fuzz", "FuzzCharge", "pkg/charge_test.go", "func FuzzCharge(f *testing.F) {}", true},
		{"Example", "ExampleCharge", "pkg/charge_test.go", "func ExampleCharge() {}", true},
		{"TestMain", "TestMain", "pkg/charge_test.go", "func TestMain(m *testing.M) {}", true},
		{"non-test file rejected", "TestCharge", "pkg/charge.go", "func TestCharge(t *testing.T) {}", false},
		{"helper in test file rejected", "helper", "pkg/charge_test.go", "func helper(t *testing.T) {}", false},
	}
	for _, tc := range testSources {
		res := map[string]any{"labels": []any{"Function"}, "language": "go", "name": tc.fn, "file_path": tc.path}
		ent := &querycontract.EntityContent{Language: "go", SourceCache: tc.src, RelativePath: tc.path}
		policy := NewDeadCodeGoPolicyContext(res, ent)
		stats := &DeadCodePolicyStats{}
		if got := DeadCodeIsGoFrameworkRoot(res, policy, stats); got != tc.want {
			t.Errorf("%s: DeadCodeIsGoFrameworkRoot() = %v, want %v", tc.name, got, tc.want)
		}
	}

	for _, fw := range []string{"net_http", "chi", "gin", "echo", "fiber"} {
		if !DeadCodeFrameworkModeled("go", fw) {
			t.Errorf("DeadCodeFrameworkModeled(go, %q) = false, want true", fw)
		}
	}
	for _, fw := range []string{"grpc", "gorilla_mux", ""} {
		if DeadCodeFrameworkModeled("go", fw) {
			t.Errorf("DeadCodeFrameworkModeled(go, %q) = true, want false", fw)
		}
	}
	if DeadCodeFrameworkModeled("unknown_lang", "gin") {
		t.Error("DeadCodeFrameworkModeled(unknown_lang, gin) = true, want false")
	}
}
