// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// d7Pins names the four D7 admission pins: the pinned core copy of each
// frozen method-set test (gated byte-for-byte by scripts/check-parity.sh
// at SRC_SHA_D7), the version symbol that test asserts, and the frozen
// method-set variable it compares against.
var d7Pins = []struct{ file, symbol, frozen string }{
	{"../contracts/upstream/backfill_admission_contract_test.go", "BackfillAdmissionContractVersion", "frozenBackfillAdmission"},
	{"../contracts/upstream/dead_letter_admission_contract_test.go", "DeadLetterAdmissionContractVersion", "frozenDeadLetterAdmission"},
	{"../contracts/upstream/reindex_admission_contract_test.go", "ReindexAdmissionContractVersion", "frozenReindexAdmission"},
	{"../contracts/upstream/skip_admission_contract_test.go", "SkipAdmissionContractVersion", "frozenSkipAdmission"},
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
// pinned core copy and requires the docs/internal/provenance.md version row to
// match, so a re-pin that bumps a core version cannot leave the
// provenance table stale.
func TestD7PinVersionsMatchProvenance(t *testing.T) {
	t.Parallel()

	for _, pin := range d7Pins {
		want := d7PinnedVersion(t, parseD7Pin(t, pin.file), pin.symbol)
		if got := tablePinnedVersion(t, "../docs/internal/provenance.md", pin.symbol); got != want {
			t.Errorf("docs/internal/provenance.md pins %s %q, pinned core copy says %q", pin.symbol, got, want)
		}
	}
}

// d7FrozenMethods returns the method names of the frozen method-set list
// a pinned core test declares as `var frozen = []string{"Name sig", ...}`.
// It fails on a missing or empty list, so a renamed variable cannot pass
// as an empty method set.
func d7FrozenMethods(t *testing.T, file *ast.File, frozen string) []string {
	t.Helper()

	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok || len(vs.Names) != 1 || vs.Names[0].Name != frozen || len(vs.Values) != 1 {
				continue
			}
			lit, ok := vs.Values[0].(*ast.CompositeLit)
			if !ok {
				t.Fatalf("%s is %T, want a []string literal", frozen, vs.Values[0])
			}
			var names []string
			for _, elt := range lit.Elts {
				bl, ok := elt.(*ast.BasicLit)
				if !ok || bl.Kind != token.STRING {
					t.Fatalf("%s element %T is not a string literal", frozen, elt)
				}
				entry, err := strconv.Unquote(bl.Value)
				if err != nil {
					t.Fatalf("unquote %s: %v", bl.Value, err)
				}
				name, _, _ := strings.Cut(entry, " ")
				names = append(names, name)
			}
			if len(names) == 0 {
				t.Fatalf("%s is empty", frozen)
			}
			return names
		}
	}
	t.Fatalf("pinned core copy declares no %s list", frozen)
	return nil
}

// TestD7ContractRecordsPins derives each D7 pin from the pinned core copy
// and requires contracts/d7-admin-four.md to record it: a
// `Symbol = "vN"` line equal to the pinned version, and every frozen
// method name in backticks. A re-pin that bumps a version or grows a
// method set cannot leave the contract record stale.
func TestD7ContractRecordsPins(t *testing.T) {
	t.Parallel()

	const contract = "../contracts/d7-admin-four.md"
	raw, err := os.ReadFile(contract)
	if err != nil {
		t.Fatalf("read %s: %v", contract, err)
	}
	for _, pin := range d7Pins {
		file := parseD7Pin(t, pin.file)
		want := d7PinnedVersion(t, file, pin.symbol)
		if got := pinnedVersion(t, contract, pin.symbol); got != want {
			t.Errorf("%s records %s %q, pinned core copy says %q", contract, pin.symbol, got, want)
		}
		for _, method := range d7FrozenMethods(t, file, pin.frozen) {
			if !strings.Contains(string(raw), "`"+method+"`") {
				t.Errorf("%s does not name frozen %s method `%s`", contract, pin.frozen, method)
			}
		}
	}
}
