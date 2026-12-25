// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package factmeta

import (
	"slices"
	"strings"
)

// FactKindTruthProfile classifies whether a fact kind is deterministic,
// provider-gated, fixture-gated, or optional semantic evidence.
type FactKindTruthProfile string

const (
	// FactKindTruthDeterministic marks fact kinds that can be emitted and
	// consumed without provider or LLM configuration.
	FactKindTruthDeterministic FactKindTruthProfile = "deterministic"
	// FactKindTruthProviderGated marks fact kinds whose evidence depends on an
	// external provider or configured source system.
	FactKindTruthProviderGated FactKindTruthProfile = "provider_gated"
	// FactKindTruthFixtureGated marks fact kinds with fixture-proven contracts
	// whose live provider path is not generally enabled.
	FactKindTruthFixtureGated FactKindTruthProfile = "fixture_gated"
	// FactKindTruthOptionalSemantic marks optional semantic or LLM-derived facts.
	FactKindTruthOptionalSemantic FactKindTruthProfile = "optional_semantic"
)

// FactKindRegistryEntry is one generated fact-kind contract row.
type FactKindRegistryEntry struct {
	Kind                   string
	SchemaVersion          string
	LifecycleOwner         string
	ReducerDomain          string
	ProjectionHook         string
	AdmissionHook          string
	ReadSurface            string
	TruthProfile           FactKindTruthProfile
	PolicyGate             string
	ProviderKeyIndependent bool
	PayloadSchema          string
	DeprecatedIn           string
	RemovedIn              string
	AdmissionExempt        bool
}

// FactKindRegistry returns the generated fact-kind registry in stable order.
func FactKindRegistry() []FactKindRegistryEntry {
	return slices.Clone(factKindRegistryEntries)
}

// FactKindRegistryEntryFor returns the generated registry entry for kind.
func FactKindRegistryEntryFor(kind string) (FactKindRegistryEntry, bool) {
	entry, ok := factKindRegistryByKind[strings.TrimSpace(kind)]
	return entry, ok
}

func buildFactKindRegistryByKind(entries []FactKindRegistryEntry) map[string]FactKindRegistryEntry {
	out := make(map[string]FactKindRegistryEntry, len(entries))
	for _, entry := range entries {
		out[entry.Kind] = entry
	}
	return out
}
