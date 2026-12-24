// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// TestPGPoolsReadGrantsCoverRemainingCoreServeReaders keeps the Wave 2
// transition subset check between pgpools.ReadGrants and the Wave 3 reader
// manifests still exported by coreserve, while keeping internal/pgpools free
// of any coreserve import.
func TestPGPoolsReadGrantsCoverRemainingCoreServeReaders(t *testing.T) {
	t.Parallel()

	type unit struct {
		kind      string
		schema    string
		table     string
		privilege string
		column    string
	}
	readUnits := map[unit]bool{}
	for _, g := range pgpools.ReadGrants() {
		if len(g.Columns) == 0 {
			readUnits[unit{string(g.Kind), g.Schema, g.Table, string(g.Privilege), ""}] = true
			continue
		}
		for _, c := range g.Columns {
			readUnits[unit{string(g.Kind), g.Schema, g.Table, string(g.Privilege), c}] = true
		}
	}
	for name, grants := range map[string][]coreserve.AdminMutationGrant{
		"coreserve CodeFlowReadGrants":                 coreserve.CodeFlowReadGrants(),
		"coreserve CodeContentReadGrants":              coreserve.CodeContentReadGrants(),
		"coreserve SecurityFindingsCoverageReadGrants": coreserve.SecurityFindingsCoverageReadGrants(),
	} {
		for _, g := range grants {
			if len(g.Columns) == 0 {
				u := unit{string(g.Kind), g.Schema, g.Table, string(g.Privilege), ""}
				if !readUnits[u] {
					t.Errorf("%s: grant unit %+v missing from pgpools.ReadGrants", name, u)
				}
				continue
			}
			for _, c := range g.Columns {
				u := unit{string(g.Kind), g.Schema, g.Table, string(g.Privilege), c}
				if !readUnits[u] {
					t.Errorf("%s: grant unit %+v missing from pgpools.ReadGrants", name, u)
				}
			}
		}
	}
	if len(pgpools.ReadGrants()) == 0 {
		t.Fatal("pgpools.ReadGrants() returned empty")
	}
	assertLocalGrantSlice := func([]adminmut.Grant) {}
	assertLocalGrantSlice(pgpools.ReadGrants())
}
