// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/scope"
)

// TestWriteUnauthorized proves the bare challenge default with envelope
// negotiation and policy-driven challenges.
func TestWriteUnauthorized(t *testing.T) {
	t.Parallel()

	bare := httptest.NewRecorder()
	WriteUnauthorized(bare, contractRequest(t, "", ""))
	if bare.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", bare.Code)
	}
	if got := bare.Header().Get("WWW-Authenticate"); got != "Bearer" {
		t.Fatalf("WWW-Authenticate = %q, want bare Bearer", got)
	}
	var plain map[string]string
	if err := json.Unmarshal(bare.Body.Bytes(), &plain); err != nil {
		t.Fatalf("plain body is not JSON: %v", err)
	}
	if plain["error_code"] != string(ErrorCodeUnauthenticated) || plain["correlation_id"] == "" {
		t.Fatalf("plain body = %#v, want code plus correlation", plain)
	}
	enveloped := httptest.NewRecorder()
	WriteUnauthorized(enveloped, contractRequest(t, "", EnvelopeMIMEType))
	var body map[string]any
	if err := json.Unmarshal(enveloped.Body.Bytes(), &body); err != nil {
		t.Fatalf("envelope body is not JSON: %v", err)
	}
	errEnv, _ := body["error"].(map[string]any)
	if errEnv["code"] != string(ErrorCodeUnauthenticated) || errEnv["correlation_id"] == nil {
		t.Fatalf("envelope error = %#v, want code plus correlation", errEnv)
	}
	policy := &fakeOAuthChallengePolicy{
		metadataURL: "https://eshu.example.test/.well-known/oauth-protected-resource",
		ok:          true,
	}
	withPolicy := RequestWithOAuthChallenge(contractRequest(t, "", ""), policy)
	challenged := httptest.NewRecorder()
	WriteUnauthorized(challenged, withPolicy)
	gotHeader := challenged.Header().Get("WWW-Authenticate")
	if !strings.HasPrefix(gotHeader, "Bearer ") ||
		!strings.Contains(gotHeader, `"https://eshu.example.test/.well-known/oauth-protected-resource"`) {
		t.Fatalf("WWW-Authenticate = %q, want bearer challenge with the metadata URL", gotHeader)
	}
}

// TestWithFreshnessCauseExtras proves nil, fresh, and invalid causes are
// no-ops while a proven cause stamps cause plus next check.
func TestWithFreshnessCauseExtras(t *testing.T) {
	t.Parallel()

	WithFreshnessCause(nil, FreshnessCauseReducerBacklog)
	fresh := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessFresh}}
	WithFreshnessCause(fresh, FreshnessCauseReducerBacklog)
	if fresh.Freshness.Cause != "" || fresh.Freshness.NextCheck != nil {
		t.Fatalf("fresh envelope gained a cause: %#v", fresh.Freshness)
	}
	stale := &TruthEnvelope{Freshness: TruthFreshness{State: FreshnessStale}}
	WithFreshnessCause(stale, FreshnessCause("bogus"))
	if stale.Freshness.Cause != "" {
		t.Fatalf("invalid cause stamped %#v, want untouched", stale.Freshness)
	}
	WithFreshnessCause(stale, FreshnessCauseReducerBacklog)
	if stale.Freshness.Cause != FreshnessCauseReducerBacklog {
		t.Fatalf("cause = %q, want reducer_backlog", stale.Freshness.Cause)
	}
	when := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	if got := NullableRFC3339(when); got != when.Format(time.RFC3339) {
		t.Fatalf("NullableRFC3339 = %#v, want the RFC3339 instant", got)
	}
	if got := NullableRFC3339(time.Time{}); got != nil {
		t.Fatalf("zero NullableRFC3339 = %#v, want nil", got)
	}
	if got := FormatCoverageTimestamp(time.Time{}); got != "" {
		t.Fatalf("zero FormatCoverageTimestamp = %q, want empty", got)
	}
	if got := FormatCoverageTimestamp(when); got != when.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("FormatCoverageTimestamp = %q, want RFC3339Nano", got)
	}
}

// TestCICDRunFilterPredicates proves scope and disambiguator detection
// diverge exactly on the provider run id.
func TestCICDRunFilterPredicates(t *testing.T) {
	t.Parallel()

	if (CICDRunCorrelationFilter{}).HasScope() {
		t.Fatal("empty filter reports scope, want false")
	}
	scoped := []CICDRunCorrelationFilter{
		{ScopeID: "s"},
		{RepositoryID: "r"},
		{CommitSHA: "c"},
		{ArtifactDigest: "a"},
		{ImageRef: "i"},
		{Environment: "e"},
	}
	for i, filter := range scoped {
		if !filter.HasScope() {
			t.Fatalf("filter %d reports no scope, want true", i)
		}
		if !filter.HasProviderRunDisambiguator() {
			t.Fatalf("filter %d reports no disambiguator, want true", i)
		}
	}
	// ProviderRunID alone anchors the run it names, so it scopes the read
	// without disambiguating which provider run to correlate.
	runOnly := CICDRunCorrelationFilter{ProviderRunID: "p"}
	if !runOnly.HasScope() {
		t.Fatal("provider-run-only filter reports no scope, want true")
	}
	if runOnly.HasProviderRunDisambiguator() {
		t.Fatal("provider-run-only filter disambiguates, want false without a second anchor")
	}
	if (CICDRunCorrelationFilter{Provider: "github"}).HasScope() {
		t.Fatal("provider-only filter reports scope, want false")
	}
}

// TestBuildCollectorListReadiness proves rows win, configuration
// disambiguates emptiness, and probe failure stays explicit.
func TestBuildCollectorListReadiness(t *testing.T) {
	t.Parallel()

	rows := BuildCollectorListReadiness(scope.CollectorSBOMAttestation, 3, false, false)
	if rows.State != CollectorListReadinessStateReadyWithResults || rows.CollectorKind != "sbom_attestation" {
		t.Fatalf("rows envelope = %#v, want ready_with_results", rows)
	}
	zero := BuildCollectorListReadiness(scope.CollectorSBOMAttestation, 0, true, true)
	if zero.State != CollectorListReadinessStateReadyZeroResults || !zero.Counts.ResultsTruncated {
		t.Fatalf("zero envelope = %#v, want ready_zero_results truncated", zero)
	}
	off := BuildCollectorListReadiness(scope.CollectorSBOMAttestation, 0, false, false)
	if off.State != CollectorListReadinessStateNotConfigured {
		t.Fatalf("off envelope = %#v, want not_configured", off)
	}
	unknown := BuildCollectorListReadinessUnavailable(scope.CollectorSBOMAttestation, 0, false)
	if unknown.State != CollectorListReadinessStateReadinessUnavailable {
		t.Fatalf("unavailable envelope = %#v, want readiness_unavailable", unknown)
	}
}

// TestContentPagePositions proves stamping, settling, and the row-map
// counterparts round-trip.
func TestContentPagePositions(t *testing.T) {
	t.Parallel()

	rows := []EntityContent{{EntityID: "a"}, {EntityID: "b"}}
	stamped := StampEntityPagePositions(rows)
	if rows[0].PagePosition != nil {
		t.Fatal("stamping mutated the input slice, want a copy")
	}
	if *stamped[0].PagePosition != 0 || *stamped[1].PagePosition != 1 {
		t.Fatalf("stamped positions = %#v, want 0 and 1", stamped)
	}
	settled := SettleEntityPagePositions(stamped)
	if settled[0].PagePosition != nil || settled[1].PagePosition != nil {
		t.Fatalf("settled rows = %#v, want cleared positions", settled)
	}
	reordered := []EntityContent{{EntityID: "b", PagePosition: intPtr(1)}, {EntityID: "a", PagePosition: intPtr(1)}}
	kept := SettleEntityPagePositions(reordered)
	if kept[0].PagePosition == nil {
		t.Fatal("reordered rows lost their positions, want them kept")
	}
	maps := []map[string]any{{"id": "a"}, {"id": "b"}}
	StampRowPagePositions(maps)
	if maps[0][PagePositionKey] != 0 || maps[1][PagePositionKey] != 1 {
		t.Fatalf("stamped maps = %#v, want positions", maps)
	}
	SettleRowPagePositions(maps)
	if _, ok := maps[0][PagePositionKey]; ok {
		t.Fatalf("settled maps = %#v, want cleared positions", maps)
	}
	maps[0][PagePositionKey] = 1
	SettleRowPagePositions(maps)
	if _, ok := maps[0][PagePositionKey]; !ok {
		t.Fatal("reordered maps lost their positions, want them kept")
	}
	shaped := EntityContentSearchRows([]EntityContent{{EntityID: "a", RepoID: "r"}})
	if len(shaped) != 1 || shaped[0]["entity_id"] != "a" {
		t.Fatalf("search rows = %#v, want the shaped row", shaped)
	}
	if got := EntityContentSearchRows(nil); len(got) != 0 {
		t.Fatalf("nil search rows = %#v, want empty", got)
	}
}

func intPtr(value int) *int {
	return &value
}

// TestIsServiceEvidenceCandidate proves name hits, keyword extensions,
// and the non-evidence rejection.
func TestIsServiceEvidenceCandidate(t *testing.T) {
	t.Parallel()

	api := FileContent{RelativePath: "docs/openapi.yaml"}
	if !IsServiceEvidenceCandidate(api, "") {
		t.Fatal("openapi spec should be service evidence")
	}
	named := FileContent{RelativePath: "deploy/shop-values.yaml"}
	if !IsServiceEvidenceCandidate(named, "_shop_") {
		t.Fatal("service-named values file should be service evidence")
	}
	if IsServiceEvidenceCandidate(FileContent{RelativePath: "src/main.go"}, "") {
		t.Fatal("plain Go source must not be service evidence")
	}
	if IsServiceEvidenceCandidate(FileContent{}, "shop") {
		t.Fatal("blank path must not be service evidence")
	}
}

// TestEdgeMaterializationCoverage proves known writers report
// materialized with reasons while unknown types stay explicit gaps.
func TestEdgeMaterializationCoverage(t *testing.T) {
	t.Parallel()

	contains := EdgeMaterializationCoverage("CONTAINS")
	if !contains.Materialized || contains.Reason == "" || contains.Reason == "no_writer" {
		t.Fatalf("CONTAINS coverage = %#v, want materialized with a reason", contains)
	}
	depends := EdgeMaterializationCoverage("DEPENDS_ON")
	if !depends.Materialized {
		t.Fatalf("DEPENDS_ON coverage = %#v, want materialized", depends)
	}
	// The repository GitOps deployment edges traversed by blast radius and
	// change surface have canonical writers and must report materialized.
	for _, edgeType := range []string{"DEPLOYS_FROM", "DISCOVERS_CONFIG_IN", "PROVISIONS_DEPENDENCY_FOR", "USES_MODULE", "READS_CONFIG_FROM", "CORRELATES_DEPLOYABLE_UNIT"} {
		coverage := EdgeMaterializationCoverage(edgeType)
		if !coverage.Materialized || coverage.Reason == "" || coverage.Reason == "no_writer" {
			t.Fatalf("%s coverage = %#v, want materialized with a reason", edgeType, coverage)
		}
	}
	gap := EdgeMaterializationCoverage("NOT_A_REAL_EDGE_TYPE")
	if gap.Materialized || gap.Reason != "no_writer" || gap.EdgeType != "NOT_A_REAL_EDGE_TYPE" {
		t.Fatalf("unknown coverage = %#v, want an explicit gap", gap)
	}
	set := MaterializedEdgeTypeSet()
	if _, ok := set["CONTAINS"]; !ok {
		t.Fatal("materialized set misses CONTAINS, want it present")
	}
	if _, ok := set["NOT_A_REAL_EDGE_TYPE"]; ok {
		t.Fatal("materialized set carries the unknown type, want it absent")
	}
}

// TestNormalizeEvidenceTokenDirect proves separator folding with whole
// token wrapping for alias detection.
func TestNormalizeEvidenceTokenDirect(t *testing.T) {
	t.Parallel()

	if got := NormalizeEvidenceToken("Prod-API.v2:x"); got != "_prod_api_v2_x_" {
		t.Fatalf("token = %q, want folded underscores", got)
	}
	if got := DetectEnvironmentAliases("deploys to production nightly"); len(got) != 1 || got[0] != "prod" {
		t.Fatalf("aliases = %#v, want [prod]", got)
	}
	if got := InferHostnameEnvironment("api-production-01"); got != "prod" {
		t.Fatalf("hostname env = %q, want prod", got)
	}
	if got := InferHostnameEnvironment("api-01"); got != "" {
		t.Fatalf("plain hostname env = %q, want empty", got)
	}
}

// TestAppendReasonAndFilterNullRelationships proves reason dedup and the
// nil-type relationship filter over both shapes.
func TestAppendReasonAndFilterNullRelationships(t *testing.T) {
	t.Parallel()

	reasons := AppendReason(nil, "  first  ")
	reasons = AppendReason(reasons, "first")
	reasons = AppendReason(reasons, "")
	reasons = AppendReason(reasons, "second")
	if len(reasons) != 2 || reasons[0] != "first" || reasons[1] != "second" {
		t.Fatalf("reasons = %#v, want [first second]", reasons)
	}
	typed := []map[string]any{{"type": "USES"}, {"other": 1}}
	if got := FilterNullRelationships(typed); len(got) != 1 {
		t.Fatalf("typed filter = %#v, want only the typed row", got)
	}
	loose := []any{map[string]any{"type": "USES"}, map[string]any{"type": nil}, "nope", map[string]any{}}
	if got := FilterNullRelationships(loose); len(got) != 1 {
		t.Fatalf("loose filter = %#v, want only the typed row", got)
	}
	if got := FilterNullRelationships("nope"); got != nil {
		t.Fatalf("scalar filter = %#v, want nil", got)
	}
}

// TestUnknownFieldSuffix proves the suffix names only an unknown field and
// stays empty for every other decode error, so a fixed operator message can
// append it without ever echoing a request value (#11766).
func TestUnknownFieldSuffix(t *testing.T) {
	t.Parallel()
	var v struct {
		Name string `json:"name"`
	}
	err := ReadJSON(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"name":"s3cr3t","nme":"x"}`)), &v)
	if err == nil {
		t.Fatal("want unknown field error")
	}
	suffix := UnknownFieldSuffix(err)
	if !strings.Contains(suffix, `"nme"`) {
		t.Fatalf("suffix = %q, want it to name nme", suffix)
	}
	if strings.Contains(suffix, "s3cr3t") {
		t.Fatalf("suffix leaks a request value: %q", suffix)
	}
	err = ReadJSON(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"name":42}`)), &v)
	if err == nil {
		t.Fatal("want type error")
	}
	if got := UnknownFieldSuffix(err); got != "" {
		t.Fatalf("type error suffix = %q, want empty", got)
	}
	if got := UnknownFieldSuffix(nil); got != "" {
		t.Fatalf("nil suffix = %q, want empty", got)
	}
}
