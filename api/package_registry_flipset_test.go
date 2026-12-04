// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "testing"

// packageRegistryFlippedPaths is the package-registry flip set (epic
// #69, issues #248-#254): the wave paths whose shared-key class
// answers locally behind the flag. The vehicle's forward matrix
// (api/package_registry_compute_test.go) skips these rows with the
// flag ON, because each leaf pins its own route (parity, deny, zero
// core, budget, telemetry). Each leaf adds exactly its own path here
// in the same commit as its case in packageRegistryWaveTerminal.
var packageRegistryFlippedPaths = map[string]bool{
	packageRegistryCorrelationsPath:      true, // #248
	packageRegistryDependenciesPath:      true, // #249
	packageRegistryDependencyChainsPath:  true, // #250
	packageRegistryPackagesCountPath:     true, // #252
	packageRegistryPackagesInventoryPath: true, // #253
	packageRegistryPackagesPath:          true, // #251
	packageRegistryVersionsPath:          true, // #254
}

// TestPackageRegistryFlipSetNamesWaveRows pins the flip set against
// the wave: every flipped path is a package_registry GET wave row,
// no row carries a d4SlashSkip entry (so every flipped path's
// trailing-slash twin is registered on the same gated terminal and
// answers the library, never core), and the flip set is the whole
// wave table: with #250 the last leaf, no package_registry row is
// left to forward.
func TestPackageRegistryFlipSetNamesWaveRows(t *testing.T) {
	t.Parallel()
	wave := map[string]bool{}
	for _, entry := range d4Wave {
		if entry.Family != "package_registry" {
			continue
		}
		wave[entry.Path] = true
		if d4SlashSkip[entry.Method+" "+entry.Path] {
			t.Errorf("%s is in d4SlashSkip: its slash twin would no longer ride the flipped terminal", entry.Path)
		}
	}
	for path := range packageRegistryFlippedPaths {
		if !wave[path] {
			t.Errorf("flipped path %s is not a package_registry wave row", path)
		}
	}
	for path := range wave {
		if !packageRegistryFlippedPaths[path] {
			t.Errorf("wave row %s is not flipped; every package_registry route is flipped once #250 lands", path)
		}
	}
	if len(packageRegistryFlippedPaths) != 7 {
		t.Errorf("flip set holds %d paths, want exactly the #252 count, #253 inventory, #251 packages, #254 versions, #249 dependencies, #250 dependency-chains, and #248 correlations paths", len(packageRegistryFlippedPaths))
	}
}
