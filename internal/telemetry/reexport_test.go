// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
)

func TestReexportsAndLogging(t *testing.T) {
	t.Parallel()

	b, err := NewBootstrap("eshu-api")
	if err != nil {
		t.Fatalf("NewBootstrap: %v", err)
	}
	if b.ServiceName != "eshu-api" || b.ServiceNamespace != DefaultServiceNamespace {
		t.Fatalf("bootstrap = %+v", b)
	}
	if DefaultSignalName == "" || InstrumentationScopeName == "" || PhaseQuery == "" {
		t.Fatal("re-exported core constants must be non-empty")
	}
	if SpanQueryReadCache == "" || SpanQuerySecurityFindings == "" || SpanPostgresExec == "" {
		t.Fatal("re-exported span constants must be non-empty")
	}

	var buf bytes.Buffer
	log := NewLoggerWithWriter(b, "query", "api", &buf)
	log.Info("hello", EventAttr(EventAuthIdentityStoreUnavailable), FailureClassAttr("timeout"), PhaseAttr(PhaseQuery))
	if !strings.Contains(buf.String(), "hello") || !strings.Contains(buf.String(), EventAuthIdentityStoreUnavailable) {
		t.Fatalf("unexpected log output: %s", buf.String())
	}
	if NewLogger(b, "query", "api") == nil {
		t.Fatal("NewLogger returned nil")
	}
	if got := ConfigArtifactShadowCompareOutcomes(); !slices.Equal(got, []string{"match", "mismatch", "stored_missing"}) {
		t.Fatalf("ConfigArtifactShadowCompareOutcomes = %v", got)
	}
}

func TestAttributeConstructors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		kv   attribute.KeyValue
		key  string
		want string
	}{
		{AttrAction("a"), MetricDimensionAction, "a"},
		{AttrBranch("b"), MetricDimensionBranch, "b"},
		{AttrCaller("api"), MetricDimensionCaller, "api"},
		{AttrCollectorInstanceID("c"), MetricDimensionCollectorInstanceID, "c"},
		{AttrCollectorKind("k"), MetricDimensionCollectorKind, "k"},
		{AttrCoverageState("s"), MetricDimensionCoverageState, "s"},
		{AttrDomain("d"), MetricDimensionDomain, "d"},
		{AttrFailureClass("f"), MetricDimensionFailureClass, "f"},
		{AttrInvariant("inv"), MetricDimensionInvariant, "inv"},
		{AttrLanguage("go"), "language", "go"},
		{AttrMetadataPath("m"), MetricDimensionMetadataPath, "m"},
		{AttrModelKey("active_work_summary"), MetricDimensionModelKey, "active_work_summary"},
		{AttrNodeLabel("n"), MetricDimensionNodeLabel, "n"},
		{AttrOperation("op"), MetricDimensionOperation, "op"},
		{AttrOutcome("ok"), MetricDimensionOutcome, "ok"},
		{AttrOwnershipFamily("fam"), MetricDimensionOwnershipFamily, "fam"},
		{AttrPatternClass("pat"), MetricDimensionPatternClass, "pat"},
		{AttrQueryReadCacheFamily(QueryReadCacheFamilyStatus), MetricDimensionOwnershipFamily, QueryReadCacheFamilyStatus},
		{AttrQuotaKind(QuotaKindGenerationsPerHour), MetricDimensionQuotaKind, QuotaKindGenerationsPerHour},
		{AttrRead("r"), MetricDimensionRead, "r"},
		{AttrReason("rsn"), MetricDimensionReason, "rsn"},
		{AttrRequeueReason(RequeueReasonAdminReplay), MetricDimensionReason, string(RequeueReasonAdminReplay)},
		{AttrResolvedBy("res"), MetricDimensionResolvedBy, "res"},
		{AttrRoute("/x"), MetricDimensionRoute, "/x"},
		{AttrScopeClass("sc"), MetricDimensionScopeClass, "sc"},
		{AttrSearchPath("sp"), MetricDimensionSearchPath, "sp"},
		{AttrSource("src"), MetricDimensionSource, "src"},
		{AttrSourceSystem("git"), MetricDimensionSourceSystem, "git"},
		{AttrSourceTool("tf"), "source_tool", "tf"},
		{AttrStage("parse"), "stage", "parse"},
		{AttrStatusClass("2xx"), MetricDimensionStatusClass, "2xx"},
		{AttrSummaryReason("fresh"), MetricDimensionReason, "fresh"},
		{AttrSummarySource("model"), MetricDimensionSource, "model"},
		{AttrTable("t"), MetricDimensionTable, "t"},
	}
	for _, tc := range cases {
		if string(tc.kv.Key) != tc.key || tc.kv.Value.AsString() != tc.want {
			t.Errorf("got (%q=%q), want (%q=%q)", tc.kv.Key, tc.kv.Value.AsString(), tc.key, tc.want)
		}
	}
}

func TestSafeResourceLogIdentityAndAttrs(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		input    string
		wantKind string
		wantType string
	}{
		{"blank", "   ", "unknown", "unknown"},
		{"aws ec2 instance", "arn:aws:ec2:us-east-1:123456789012:instance/i-0123456789abcdef0", "aws_arn", "ec2:instance"},
		{"aws iam colon", "arn:aws:iam::123456789012:role:admin", "aws_arn", "iam:role"},
		{"aws s3 bucket", "arn:aws:s3:::my-secret-bucket", "aws_arn", "s3"},
		{"aws empty resource", "arn:aws:s3:::   ", "aws_arn", "s3"},
		{"aws bad prefix char", "arn:aws:ec2:us-east-1:123456789012:bad$prefix/id", "aws_arn", "ec2"},
		{"aws bad service", "arn:aws:bad$svc:us-east-1:123456789012:foo/bar", "resource_identifier", "unknown"},
		{"aws empty service", "arn:aws::us-east-1:123456789012:foo/bar", "resource_identifier", "unknown"},
		{"tf simple", "aws_s3_bucket.logs", "terraform_address", "aws_s3_bucket"},
		{"tf module indexed", "module.net[0].module.sub.aws_vpc.main", "terraform_address", "aws_vpc"},
		{"tf bad module empty", "module.[0].aws_vpc.main", "resource_identifier", "unknown"},
		{"tf trailing module", "module.net", "resource_identifier", "unknown"},
		{"tf non-aws", "google_storage_bucket.logs", "resource_identifier", "unknown"},
		{"tf uppercase invalid", "aws_S3_bucket.logs", "resource_identifier", "unknown"},
		{"tf empty type", "aws_.logs", "terraform_address", "aws_"},
		{"generic id", "opaque-resource-id", "resource_identifier", "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := SafeResourceLogIdentity(tc.input)
			if got.IdentityKind != tc.wantKind || got.ResourceType != tc.wantType {
				t.Fatalf("SafeResourceLogIdentity(%q) = %+v, want (%s, %s)", tc.input, got, tc.wantKind, tc.wantType)
			}
			if !strings.HasPrefix(got.Fingerprint, "sha256:") || len(got.Fingerprint) != len("sha256:")+16 {
				t.Fatalf("unexpected fingerprint %q", got.Fingerprint)
			}
			attrs := SafeResourceLogAttrs(tc.input)
			if len(attrs) != 3 || attrs[0].Key != LogKeyResourceFingerprint || attrs[1].Key != LogKeyResourceIdentityKind || attrs[2].Key != LogKeyResourceType {
				t.Fatalf("attrs = %+v", attrs)
			}
		})
	}
	if normalizeTerraformAddressType("") != "" {
		t.Fatal("empty terraform type should normalize to empty")
	}
}

func TestRequeueReasonValidateAndSQLLiteral(t *testing.T) {
	t.Parallel()

	for _, reason := range []RequeueReason{
		RequeueReasonAdminReopen,
		RequeueReasonAdminReplay,
		RequeueReasonCrossScopeReplay,
		RequeueReasonFanoutHolder,
		RequeueReasonRecoveryRedrive,
		RequeueReasonRetouchNewEvidence,
	} {
		if err := reason.Validate(); err != nil {
			t.Fatalf("Validate(%q) = %v, want nil", reason, err)
		}
		if got, want := reason.SQLLiteral(), "'"+string(reason)+"'"; got != want {
			t.Fatalf("SQLLiteral(%q) = %q, want %q", reason, got, want)
		}
	}

	if err := RequeueReason("bogus").Validate(); err == nil {
		t.Fatal("Validate(bogus) = nil, want error")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("SQLLiteral(bogus) did not panic")
		}
	}()
	_ = RequeueReason("bogus").SQLLiteral()
}
