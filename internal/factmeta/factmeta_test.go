// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package factmeta

import (
	"slices"
	"testing"
	"time"

	documentationv1 "github.com/eshu-hq/eshu-sdk/factschema/documentation/v1"
)

func TestDomainFamilyForFactKind(t *testing.T) {
	t.Parallel()

	if _, err := DomainFamilyForFactKind("   \t\n"); err == nil {
		t.Fatal("expected error for blank kind")
	}
	if _, err := DomainFamilyForFactKind("nonexistent.kind"); err == nil {
		t.Fatal("expected error for unknown kind")
	}
	fam, err := DomainFamilyForFactKind(" file ")
	if err != nil || fam != string(DomainFamilyCode) {
		t.Fatalf("got (%q, %v), want (%q, nil)", fam, err, DomainFamilyCode)
	}
	all := AllFactKindDomainFamilies()
	if len(all) == 0 {
		t.Fatal("expected non-empty domain family map")
	}
	all["mutated"] = DomainFamilyCode
	if _, err := DomainFamilyForFactKind("mutated"); err == nil {
		t.Fatal("mutating returned map must not affect package state")
	}
}

func TestFactKindRegistryAndSchemaVersion(t *testing.T) {
	t.Parallel()

	entries := FactKindRegistry()
	if len(entries) == 0 {
		t.Fatal("expected non-empty registry")
	}
	entry, ok := FactKindRegistryEntryFor(" " + entries[0].Kind + " ")
	if !ok || entry.Kind != entries[0].Kind {
		t.Fatalf("FactKindRegistryEntryFor = (%+v, %v)", entry, ok)
	}

	if !IsCanonicalSchemaVersion("1.2.3") {
		t.Fatal("expected 1.2.3 canonical")
	}
	if IsCanonicalSchemaVersion("v1.2.3") || IsCanonicalSchemaVersion("1.2") {
		t.Fatal("expected invalid canonical schema versions to fail")
	}

	supported := SupportedSchemaVersions()
	if len(supported) == 0 {
		t.Fatal("expected supported schema versions")
	}
	// Pick a versioned kind with minor >= 1 (e.g. vulnerability.suppression at 1.1.0).
	v, ok := SchemaVersion(VulnerabilitySuppressionFactKind)
	if !ok || v != VulnerabilitySuppressionSchemaVersionV1 {
		t.Fatalf("SchemaVersion(%q) = (%q, %v)", VulnerabilitySuppressionFactKind, v, ok)
	}
	if got := ClassifySchemaVersion("unknown.kind", "1.0.0"); got != CompatibilityUnknownKind {
		t.Fatalf("unknown kind = %q", got)
	}
	if got := ClassifySchemaVersion(VulnerabilitySuppressionFactKind, "1.1.0"); got != CompatibilitySupported {
		t.Fatalf("exact match = %q", got)
	}
	if got := ClassifySchemaVersion(VulnerabilitySuppressionFactKind, "1.0.0"); got != CompatibilitySupported {
		t.Fatalf("older minor = %q", got)
	}
	if got := ClassifySchemaVersion(VulnerabilitySuppressionFactKind, "1.2.0"); got != CompatibilityUnsupportedMinor {
		t.Fatalf("newer minor = %q", got)
	}
	if got := ClassifySchemaVersion(VulnerabilitySuppressionFactKind, "2.0.0"); got != CompatibilityUnsupportedMajor {
		t.Fatalf("newer major = %q", got)
	}
	if got := ClassifySchemaVersion(VulnerabilitySuppressionFactKind, "bad"); got != CompatibilityUnsupportedMajor {
		t.Fatalf("bad semver = %q", got)
	}
	if err := ValidateSchemaVersion(VulnerabilitySuppressionFactKind, "1.1.0"); err != nil {
		t.Fatalf("ValidateSchemaVersion supported: %v", err)
	}
	if err := ValidateSchemaVersion("unknown.kind", "9.9.9"); err != nil {
		t.Fatalf("ValidateSchemaVersion unknown: %v", err)
	}
	if err := ValidateSchemaVersion(VulnerabilitySuppressionFactKind, "2.0.0"); err == nil {
		t.Fatal("ValidateSchemaVersion unsupported major should fail")
	}
}

func TestHelpersAndACL(t *testing.T) {
	t.Parallel()

	for _, c := range []string{
		SourceConfidenceObserved,
		SourceConfidenceReported,
		SourceConfidenceInferred,
		SourceConfidenceDerived,
		SourceConfidenceUnknown,
	} {
		if err := ValidateSourceConfidence(c); err != nil {
			t.Fatalf("ValidateSourceConfidence(%q): %v", c, err)
		}
	}
	if err := ValidateSourceConfidence("bogus"); err == nil {
		t.Fatal("expected error for bogus source confidence")
	}

	if len(ServiceCatalogFactKinds()) != 9 {
		t.Fatalf("len(ServiceCatalogFactKinds) = %d", len(ServiceCatalogFactKinds()))
	}
	if got := FlowReadFactKinds(); !slices.Equal(got, []string{"code_taint_evidence", "code_interproc_evidence", "code_dataflow_function"}) {
		t.Fatalf("FlowReadFactKinds = %v", got)
	}

	if BoundedSourceACLState(nil) != "" {
		t.Fatal("nil summary should return empty")
	}
	if BoundedSourceACLState(&documentationv1.ACLSummary{}) != "" {
		t.Fatal("nil SourceACLState should return empty")
	}
	bad := "bogus"
	if BoundedSourceACLState(&documentationv1.ACLSummary{SourceACLState: &bad}) != "" {
		t.Fatal("invalid SourceACLState should return empty")
	}
	for _, s := range []string{SourceACLStateAllowed, SourceACLStateDenied, SourceACLStatePartial, SourceACLStateMissing, SourceACLStateStale} {
		val := s
		if got := BoundedSourceACLState(&documentationv1.ACLSummary{SourceACLState: &val}); got != s {
			t.Fatalf("BoundedSourceACLState(%q) = %q", s, got)
		}
	}
}

func TestSSMHostStreamAssessment(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	host := SSMHostTuple{Partition: "aws", AccountID: "123456789012", Region: "us-east-1", InstanceID: "i-1"}
	fresh := now.Add(-1 * time.Hour).Format(time.RFC3339)
	stale := now.Add(-48 * time.Hour).Format(time.RFC3339)

	if !AssessSSMHostApplicationStream(nil, now, 24*time.Hour).Absent() {
		t.Fatal("empty app stream should be absent")
	}
	if AssessSSMHostApplicationStream([]SSMHostApplicationViewRow{{Host: host, CaptureTime: "bad"}}, now, 24*time.Hour).Complete {
		t.Fatal("invalid capture time should not be complete")
	}
	if AssessSSMHostApplicationStream([]SSMHostApplicationViewRow{
		{Host: host, CaptureTime: fresh, RowHash: "a"},
		{Host: SSMHostTuple{InstanceID: "i-2"}, CaptureTime: fresh, RowHash: "b"},
	}, now, 24*time.Hour).Complete {
		t.Fatal("mismatched host should be incoherent")
	}
	if AssessSSMHostApplicationStream([]SSMHostApplicationViewRow{
		{Host: host, CaptureTime: fresh, RowHash: "a"},
		{Host: host, CaptureTime: stale, RowHash: "b"},
	}, now, 24*time.Hour).Complete {
		t.Fatal("mismatched capture time should be incoherent")
	}
	if !AssessSSMHostApplicationStream([]SSMHostApplicationViewRow{
		{Host: host, CaptureTime: fresh, Tombstone: true},
	}, now, 24*time.Hour).Absent() {
		t.Fatal("withdrawn app stream should be absent")
	}
	a := AssessSSMHostApplicationStream([]SSMHostApplicationViewRow{
		{Host: host, CaptureTime: fresh, RowHash: "a"},
		{Host: host, CaptureTime: fresh, RowHash: "a"},
	}, now, 24*time.Hour)
	if !a.Complete || a.RowCount != 1 {
		t.Fatalf("fresh app stream = %+v", a)
	}
	if !AssessSSMHostApplicationStream([]SSMHostApplicationViewRow{
		{Host: host, CaptureTime: stale, RowHash: "a"},
	}, now, 24*time.Hour).Stale {
		t.Fatal("stale app stream should be stale")
	}

	if !AssessSSMHostPlatformStream(nil, now, 24*time.Hour, 24*time.Hour).Absent() {
		t.Fatal("empty platform stream should be absent")
	}
	if AssessSSMHostPlatformStream([]SSMHostPlatformViewRow{
		{Host: host, SourceType: "inventory", CaptureTime: fresh},
		{Host: host, SourceType: "describe_instance_information", ObservationTime: fresh},
	}, now, 24*time.Hour, 24*time.Hour).Complete {
		t.Fatal("mixed source type should be incoherent")
	}
	if !AssessSSMHostPlatformStream([]SSMHostPlatformViewRow{
		{Host: host, SourceType: "inventory", CaptureTime: fresh, Tombstone: true},
	}, now, 24*time.Hour, 24*time.Hour).Absent() {
		t.Fatal("withdrawn platform stream should be absent")
	}
	if AssessSSMHostPlatformStream([]SSMHostPlatformViewRow{
		{Host: host, SourceType: "describe_instance_information", CaptureTime: fresh, ObservationTime: fresh},
	}, now, 24*time.Hour, 24*time.Hour).Complete {
		t.Fatal("DII with capture time should be incoherent")
	}
	if AssessSSMHostPlatformStream([]SSMHostPlatformViewRow{
		{Host: host, SourceType: "describe_instance_information", ObservationTime: "bad"},
	}, now, 24*time.Hour, 24*time.Hour).Complete {
		t.Fatal("DII with bad observation time should not be complete")
	}
	if !AssessSSMHostPlatformStream([]SSMHostPlatformViewRow{
		{Host: host, SourceType: "describe_instance_information", ObservationTime: fresh},
	}, now, 24*time.Hour, 24*time.Hour).Complete {
		t.Fatal("fresh DII should be complete")
	}
	if !AssessSSMHostPlatformStream([]SSMHostPlatformViewRow{
		{Host: host, SourceType: "describe_instance_information", ObservationTime: stale},
	}, now, 24*time.Hour, 24*time.Hour).Stale {
		t.Fatal("stale DII should be stale")
	}
	if AssessSSMHostPlatformStream([]SSMHostPlatformViewRow{
		{Host: host, SourceType: "inventory", CaptureTime: "bad"},
	}, now, 24*time.Hour, 24*time.Hour).Complete {
		t.Fatal("inventory with bad capture time should fail")
	}
	if AssessSSMHostPlatformStream([]SSMHostPlatformViewRow{
		{Host: host, SourceType: "inventory", CaptureTime: fresh},
		{Host: host, SourceType: "inventory", CaptureTime: stale},
	}, now, 24*time.Hour, 24*time.Hour).Complete {
		t.Fatal("inventory with mixed capture times should be incoherent")
	}
	if !AssessSSMHostPlatformStream([]SSMHostPlatformViewRow{
		{Host: host, SourceType: "inventory", CaptureTime: fresh},
	}, now, 24*time.Hour, 24*time.Hour).Complete {
		t.Fatal("fresh inventory should be complete")
	}
	if !AssessSSMHostPlatformStream([]SSMHostPlatformViewRow{
		{Host: host, SourceType: "inventory", CaptureTime: stale},
	}, now, 24*time.Hour, 24*time.Hour).Stale {
		t.Fatal("stale inventory should be stale")
	}

	if !SSMSkewPairs(now, now.Add(-5*time.Minute), 10*time.Minute) {
		t.Fatal("expected within skew")
	}
	if !SSMSkewPairs(now.Add(-5*time.Minute), now, 10*time.Minute) {
		t.Fatal("expected symmetric skew")
	}
	if SSMSkewPairs(now, now.Add(-20*time.Minute), 10*time.Minute) {
		t.Fatal("expected outside skew")
	}
}
