// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"testing"

	"github.com/eshu-hq/eshu-sdk/factschema"
)

// TestCloudflareCatalogPinsFactSchemaKinds pins the six CloudResource-projected
// Cloudflare catalog entries to their factschema.FactKindCloudflare* constants
// and canonical service_kind assignments.
func TestCloudflareCatalogPinsFactSchemaKinds(t *testing.T) {
	t.Parallel()

	want := map[string]string{
		factschema.FactKindCloudflareZone:            "dns",
		factschema.FactKindCloudflareDNSRecord:       "dns",
		factschema.FactKindCloudflareWAFRuleset:      "waf",
		factschema.FactKindCloudflareZeroTrustTunnel: "zero_trust",
		factschema.FactKindCloudflareAccessApp:       "access",
		factschema.FactKindCloudflareLogpushJob:      "logpush",
	}
	entries := map[string]string{}
	for _, entry := range AllEntries() {
		if entry.Provider != ProviderCloudflare {
			continue
		}
		if entry.ServiceKind == "" || entry.ResourceType == "" {
			t.Errorf("cloudflare catalog entry %+v has an empty service_kind or resource_type", entry)
		}
		if prev, dup := entries[entry.ResourceType]; dup {
			t.Errorf("duplicate cloudflare catalog entry for %q (service_kinds %q and %q)", entry.ResourceType, prev, entry.ServiceKind)
		}
		entries[entry.ResourceType] = entry.ServiceKind
	}
	if len(entries) != len(want) {
		t.Fatalf("cloudflare catalog entry count = %d, want %d", len(entries), len(want))
	}
	for resourceType, wantServiceKind := range want {
		if got := entries[resourceType]; got != wantServiceKind {
			t.Errorf("cloudflare entry %q service_kind = %q, want %q", resourceType, got, wantServiceKind)
		}
	}
}

// TestCatalogOrderingAndProviders pins the deterministic canonical sort
// order (provider, service_kind, resource_type) and the closed provider set.
func TestCatalogOrderingAndProviders(t *testing.T) {
	t.Parallel()

	entries := AllEntries()
	if len(entries) == 0 {
		t.Fatal("AllEntries() returned no entries")
	}
	for _, entry := range entries {
		if entry.Provider != ProviderAWS && entry.Provider != ProviderCloudflare {
			t.Errorf("entry %+v has an unknown provider", entry)
		}
		if entry.ServiceKind == "" || entry.ResourceType == "" {
			t.Errorf("entry %+v has an empty service_kind or resource_type", entry)
		}
	}
	sorted := append([]Entry(nil), entries...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Provider != sorted[j].Provider {
			return sorted[i].Provider < sorted[j].Provider
		}
		if sorted[i].ServiceKind != sorted[j].ServiceKind {
			return sorted[i].ServiceKind < sorted[j].ServiceKind
		}
		return sorted[i].ResourceType < sorted[j].ResourceType
	})
	for i := range entries {
		if entries[i] != sorted[i] {
			t.Fatalf("AllEntries()[%d] = %+v, want sorted order %+v", i, entries[i], sorted[i])
		}
	}
}

// Exact-set golden pin for the AWS half of AllEntries() (aws_snapshot_a.go +
// aws_snapshot_b.go). Update intentionally when syncing the canonical AWS
// resource-type catalog from the eshu-collector-aws-cloud satellite.
const (
	wantAWSCatalogEntryCount  = 493
	wantAWSCatalogEntrySHA256 = "d5493f8ab89c33860af267106704e8b2d83855251d6df27f810554ee744e49ac"
)

// TestAWSCatalogSnapshotExactSet pins the exact count, uniqueness, and
// canonical SHA-256 digest of the AWS (service_kind, resource_type) snapshot
// so adding, dropping, or mutating any single entry fails loudly.
func TestAWSCatalogSnapshotExactSet(t *testing.T) {
	t.Parallel()

	type key struct {
		serviceKind  string
		resourceType string
	}

	var awsEntries []Entry
	seen := make(map[key]struct{})
	h := sha256.New()
	for _, entry := range AllEntries() {
		if entry.Provider != ProviderAWS {
			continue
		}
		k := key{serviceKind: entry.ServiceKind, resourceType: entry.ResourceType}
		if _, dup := seen[k]; dup {
			t.Fatalf("duplicate AWS catalog entry (%q, %q)", entry.ServiceKind, entry.ResourceType)
		}
		seen[k] = struct{}{}
		awsEntries = append(awsEntries, entry)
		_, _ = h.Write([]byte(entry.ServiceKind))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(entry.ResourceType))
		_, _ = h.Write([]byte{'\n'})
	}

	if got := len(awsEntries); got != wantAWSCatalogEntryCount {
		t.Errorf("AWS catalog entry count = %d, want %d", got, wantAWSCatalogEntryCount)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantAWSCatalogEntrySHA256 {
		t.Errorf("AWS catalog exact-set SHA-256 = %s, want %s", got, wantAWSCatalogEntrySHA256)
	}
}
