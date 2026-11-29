// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"testing"
)

// d7Pins names the four D7 admission pins: the pinned core copy of each
// frozen method-set test (gated byte-for-byte by scripts/check-parity.sh
// at SRC_SHA_D7) and the version symbol that test asserts.
var d7Pins = []struct{ file, symbol string }{
	{"../contracts/upstream/backfill_admission_contract_test.go", "BackfillAdmissionContractVersion"},
	{"../contracts/upstream/dead_letter_admission_contract_test.go", "DeadLetterAdmissionContractVersion"},
	{"../contracts/upstream/reindex_admission_contract_test.go", "ReindexAdmissionContractVersion"},
	{"../contracts/upstream/skip_admission_contract_test.go", "SkipAdmissionContractVersion"},
}

// parseD7Pin parses one pinned core contract test.
func parseD7Pin(t *testing.T, path string) *ast.File {
	t.Helper()

	file, err := parser.ParseFile(token.NewFileSet(), filepath.Clean(path), nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse pinned core copy %s: %v", path, err)
	}
	return file
}

// d7PinnedVersion returns the version literal the pinned core test
// compares symbol against (`symbol != "vN"`). It fails unless exactly one
// such comparison exists, so a rewritten assertion cannot pass silently.
func d7PinnedVersion(t *testing.T, file *ast.File, symbol string) string {
	t.Helper()

	var found []string
	ast.Inspect(file, func(n ast.Node) bool {
		bin, ok := n.(*ast.BinaryExpr)
		if !ok || bin.Op != token.NEQ {
			return true
		}
		ident, ok := bin.X.(*ast.Ident)
		if !ok || ident.Name != symbol {
			return true
		}
		lit, ok := bin.Y.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		value, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatalf("unquote %s: %v", lit.Value, err)
		}
		found = append(found, value)
		return true
	})
	if len(found) != 1 {
		t.Fatalf("pinned core copy compares %s against %d literals %q, want exactly 1", symbol, len(found), found)
	}
	return found[0]
}

// TestD7PinVersionsMatchProvenance derives each D7 pin version from the
// pinned core copy and requires the docs/provenance.md version row to
// match, so a re-pin that bumps a core version cannot leave the
// provenance table stale.
func TestD7PinVersionsMatchProvenance(t *testing.T) {
	t.Parallel()

	for _, pin := range d7Pins {
		want := d7PinnedVersion(t, parseD7Pin(t, pin.file), pin.symbol)
		if got := tablePinnedVersion(t, "../docs/provenance.md", pin.symbol); got != want {
			t.Errorf("docs/provenance.md pins %s %q, pinned core copy says %q", pin.symbol, got, want)
		}
	}
}
