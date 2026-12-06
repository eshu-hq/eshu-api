// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestGuardNonTestSourcesAreStatementFree scans every non-test file in the
// package and in its sibling ../authwrite (eshu-hq/eshu-api#512), which
// opens its pools through OpenPinned: no statement execution call, no
// statement word in any string literal, no EnsureSchema identifier, and
// only allowlisted imports. Both packages configure and open pools; the
// stores run statements. A leaf that needs more extends the allowlists
// here under review.
func TestGuardNonTestSourcesAreStatementFree(t *testing.T) {
	for pattern, minFiles := range map[string]int{"*.go": 7, "../authwrite/*.go": 5} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		scanned := 0
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			findings, err := scanSource(name, string(src))
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			for _, f := range findings {
				t.Errorf("guard: %s", f)
			}
			scanned++
		}
		if scanned < minFiles {
			t.Fatalf("%s: scanned %d non-test files, want the whole package (at least %d)", pattern, scanned, minFiles)
		}
	}
}

func TestGuardFileSizeCap(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(src), "\n"); n > 500 {
			t.Errorf("%s has %d lines, cap is 500", name, n)
		}
	}
}

func TestScanSourceFindings(t *testing.T) {
	const head = "package p\n"
	bad := map[string]string{
		"insert literal":  head + `const s = "INSERT INTO t"`,
		"update literal":  head + "const s = `update t set x`",
		"lone set":        head + `const s = "set"`,
		"mixed case verb": head + `var s = "Drop table"`,
		"exec call":       head + "func f(db D) { db.ExecContext(nil, \"x\") }",
		"query row call":  head + "func f(db D) { db.QueryRow(\"x\") }",
		"ensure schema":   head + "func EnsureSchema() {}",
		"core import":     head + `import _ "github.com/eshu-hq/eshu/go/coreserve"`,
		"other import":    head + `import _ "example.com/x"`,
	}
	for name, src := range bad {
		findings, err := scanSource("x.go", src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(findings) == 0 {
			t.Errorf("%s: want a finding", name)
		}
	}
	good := map[string]string{
		"unset":            head + `const s = "unset"`,
		"offset":           head + `const s = "offset"`,
		"env name":         head + `const s = "ESHU_API_ADMIN_WRITE_REINDEX_DSN"`,
		"operation name":   head + `const s = "recover_generations"`,
		"fixed text":       head + `const s = "adminwrite: %s writer connect failed (reason=%s)"`,
		"stdlib import":    head + `import _ "database/sql"`,
		"allowed import":   head + `import _ "github.com/jackc/pgx/v5/pgconn"`,
		"non call field":   head + "func f(db D) { _ = db.Exec }",
		"other method":     head + "func f(db D) { db.Stats() }",
		"import path word": head + `import _ "github.com/jackc/pgx/v5/stdlib"`,
	}
	for name, src := range good {
		findings, err := scanSource("x.go", src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(findings) != 0 {
			t.Errorf("%s: unexpected findings %v", name, findings)
		}
	}
}

func TestScanSourceParseError(t *testing.T) {
	if _, err := scanSource("x.go", "not go"); err == nil {
		t.Fatal("want a parse error")
	}
}

// adminwriteImportPath is the import path no code outside this package may
// use unless its directory is in allowedOutsideImporters or its file is in
// allowedOutsideImporterFiles.
const adminwriteImportPath = "github.com/eshu-hq/eshu-api/internal/adminwrite"

// allowedOutsideImporters lists repo-relative directories (slash-separated)
// that may import the package. internal/authwrite reuses the primary pin
// through OpenPinned and ConnectReason (eshu-hq/eshu-api#512) and opens
// no adminwrite pool. internal/failureread opens the collector-failure
// reader pool through OpenPinnedWith and reuses ConnectReason and
// ErrNotPrimary (eshu-hq/eshu-api#322); it opens no writer pool.
// internal/deltaunionread pins the delta-union reader pool through
// PinnedConnConfig (eshu-hq/eshu-api#169); it opens no writer pool.
// internal/supplyread opens the supply-chain reader pool through
// OpenPinnedWith and reuses ConnectReason and ErrNotPrimary
// (eshu-hq/eshu-api#295, #296, #310); it opens no writer pool.
// internal/codeflowread opens the code-flow reader pool through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (eshu-hq/eshu-api#383); it opens no writer pool.
// internal/codecontentread opens the code-content reader pool
// through OpenPinnedWith and reuses ConnectReason, ConnectReasons,
// and ErrNotPrimary (epic eshu-hq/eshu-api#69); it opens no writer
// pool.
// internal/supplywrite opens the supply-chain suppression writer
// pool — its own pool, over its own least-privilege role — through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (eshu-hq/eshu-api#443); it opens no adminwrite pool.
// internal/statusread opens the status reader pool through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (eshu-hq/eshu-api#289); it opens no writer pool.
// internal/impactread opens the impact reader pool through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (epic eshu-hq/eshu-api#69 L5 head); it opens no
// writer pool.
// internal/repositoriesread opens the repositories reader pool
// through OpenPinnedWith and reuses ConnectReason,
// ConnectReasons, and ErrNotPrimary (epic eshu-hq/eshu-api#69
// repositories wave L0); it opens no writer pool.
// internal/findingsread opens the findings reader pool (documentation,
// secrets/IAM, and IaC read families) through OpenPinnedWith and
// reuses ConnectReason, ConnectReasons, and ErrNotPrimary (epic
// eshu-hq/eshu-api#69 findings drive); it opens no writer pool.
// internal/packageregistryread opens the package-registry reader pool
// through OpenPinnedWith and reuses ConnectReason,
// ConnectReasons, and ErrNotPrimary (epic eshu-hq/eshu-api#69
// package-registry vehicle); it opens no writer pool.
// internal/contentread opens the content reader pool through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (epic eshu-hq/eshu-api#69 content section); it opens
// no writer pool.
// internal/manifestread opens the manifest-dependencies reader pool
// through OpenPinnedWith and reuses ConnectReason, ConnectReasons,
// and ErrNotPrimary (epic eshu-hq/eshu-api#69, #268); it opens no
// writer pool.
// internal/searchread opens the semantic search reader pool through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (eshu-hq/eshu-api#441); it opens no writer pool.
// internal/incidentread opens the incident context reader pool through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (epic eshu-hq/eshu-api#69, #233); it opens no writer
// pool.
// internal/correlationsread opens the shared kubernetes/observability
// correlations reader pool through OpenPinnedWith and reuses
// ConnectReason, ConnectReasons, and ErrNotPrimary (epic
// eshu-hq/eshu-api#69, #244, #246); it opens no writer pool.
// internal/codeownersread opens the codeowners reader pool through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (epic eshu-hq/eshu-api#69 codeowners #205); it opens
// no writer pool.
// internal/workitemread opens the work-item evidence reader pool through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (eshu-hq/eshu-api#313); it opens no writer pool.
// internal/servicecatalogread opens the service-catalog correlations
// reader pool through OpenPinnedWith and reuses ConnectReason,
// ConnectReasons, and ErrNotPrimary (eshu-hq/eshu-api#276); it opens
// no writer pool.
// internal/compareread opens the compare reader pool through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (epic eshu-hq/eshu-api#69 compare #399); it opens
// no writer pool.
// internal/servicesread opens the services reader pool through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (epic eshu-hq/eshu-api#69 services #277/#278/#279/#281);
// it opens no writer pool.
// internal/cloudread, internal/evidenceread, and internal/infraread open
// their primary-pinned reader pools through OpenPinnedWith and reuse
// ConnectReason, ConnectReasons, and ErrNotPrimary (epic
// eshu-hq/eshu-api#69); none opens a writer pool.
// internal/replatformingread opens the replatforming reader pool through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (epic eshu-hq/eshu-api#69 replatforming
// #256/#435/#436/#437); it opens no writer pool.
// internal/cicdread opens the CI/CD reader pool through OpenPinnedWith
// and reuses ConnectReason, ConnectReasons, and ErrNotPrimary (epic
// eshu-hq/eshu-api#69 cicd #199/#200/#201); it opens no writer pool.
// internal/freshnessread opens the freshness reader pool through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (epic eshu-hq/eshu-api#69 freshness #226/#227/#228); it
// opens no writer pool.
// internal/entityread opens the entity reader pool through
// OpenPinnedWith and reuses ConnectReason, ConnectReasons, and
// ErrNotPrimary (epic eshu-hq/eshu-api#69 entities #220/#408); it opens
// no writer pool.
var allowedOutsideImporters = map[string]bool{"internal/authwrite": true, "internal/failureread": true, "internal/deltaunionread": true, "internal/supplyread": true, "internal/codeflowread": true, "internal/supplywrite": true, "internal/statusread": true, "internal/impactread": true, "internal/repositoriesread": true, "internal/codecontentread": true, "internal/findingsread": true, "internal/packageregistryread": true, "internal/contentread": true, "internal/manifestread": true, "internal/searchread": true, "internal/incidentread": true, "internal/correlationsread": true, "internal/codeownersread": true, "internal/workitemread": true, "internal/servicecatalogread": true, "internal/compareread": true, "internal/servicesread": true, "internal/cloudread": true, "internal/evidenceread": true, "internal/infraread": true, "internal/replatformingread": true, "internal/cicdread": true, "internal/freshnessread": true, "internal/entityread": true}

// allowedOutsideImporterFiles lists repo-relative files (slash-separated)
// that may import the package. The admin mutation lane boot
// (eshu-hq/eshu-api#336) opens the writer and audit pools from one file,
// cmd/eshu-api/admin_mutation_pools.go, only for lanes whose flag is on;
// its test is the only other file in cmd/eshu-api that may name the
// package. Every other file in cmd/eshu-api (main.go, boot.go, the leaf
// wirers) stays refused, so pool opening has one reviewed home.
var allowedOutsideImporterFiles = map[string]bool{
	"cmd/eshu-api/admin_mutation_pools.go":      true,
	"cmd/eshu-api/admin_mutation_pools_test.go": true,
	// internal/adminread/deltaunion.go maps the connect-time standby
	// pin (ErrNotPrimary) to the delta-union replica refusal
	// (eshu-hq/eshu-api#169), and its test drives the fake pool with
	// the sentinel; neither opens a writer pool.
	"internal/adminread/deltaunion.go":      true,
	"internal/adminread/deltaunion_test.go": true,
}

// outsideImporterAllowed reports whether the repo-relative file rel may
// import the package.
func outsideImporterAllowed(rel string) bool {
	rel = filepath.ToSlash(rel)
	return allowedOutsideImporters[path.Dir(rel)] || allowedOutsideImporterFiles[rel]
}

// TestOutsideImporterAllowlistIsNarrow pins that the file allowlist admits
// exactly its own files: the rest of cmd/eshu-api and every other
// directory stay refused.
func TestOutsideImporterAllowlistIsNarrow(t *testing.T) {
	for rel, want := range map[string]bool{
		"cmd/eshu-api/admin_mutation_pools.go":                     true,
		"cmd/eshu-api/admin_mutation_pools_test.go":                true,
		"internal/adminread/deltaunion.go":                         true,
		"internal/adminread/deltaunion_test.go":                    true,
		"internal/authwrite/pools.go":                              true,
		"internal/failureread/pool.go":                             true,
		"internal/deltaunionread/pool.go":                          true,
		"internal/failureread/sub/x.go":                            false,
		"internal/supplyread/pool.go":                              true,
		"internal/supplyread/sub/x.go":                             false,
		"internal/codeflowread/pool.go":                            true,
		"internal/codeflowread/sub/x.go":                           false,
		"internal/codecontentread/pool.go":                         true,
		"internal/codecontentread/sub/x.go":                        false,
		"internal/supplywrite/pool.go":                             true,
		"internal/supplywrite/sub/x.go":                            false,
		"internal/statusread/pool.go":                              true,
		"internal/statusread/sub/x.go":                             false,
		"internal/impactread/pool.go":                              true,
		"internal/impactread/sub/x.go":                             false,
		"internal/repositoriesread/pool.go":                        true,
		"internal/repositoriesread/sub/x.go":                       false,
		"internal/findingsread/pool.go":                            true,
		"internal/findingsread/sub/x.go":                           false,
		"internal/packageregistryread/pool.go":                     true,
		"internal/packageregistryread/sub/x.go":                    false,
		"internal/contentread/pool.go":                             true,
		"internal/contentread/sub/x.go":                            false,
		"internal/manifestread/pool.go":                            true,
		"internal/manifestread/sub/x.go":                           false,
		"internal/searchread/pool.go":                              true,
		"internal/searchread/sub/x.go":                             false,
		"internal/incidentread/pool.go":                            true,
		"internal/incidentread/sub/x.go":                           false,
		"internal/correlationsread/pool.go":                        true,
		"internal/correlationsread/sub/x.go":                       false,
		"internal/codeownersread/pool.go":                          true,
		"internal/codeownersread/sub/x.go":                         false,
		"internal/workitemread/pool.go":                            true,
		"internal/workitemread/sub/x.go":                           false,
		"internal/servicecatalogread/pool.go":                      true,
		"internal/servicecatalogread/sub/x.go":                     false,
		"internal/compareread/pool.go":                             true,
		"internal/compareread/sub/x.go":                            false,
		"internal/servicesread/pool.go":                            true,
		"internal/servicesread/sub/x.go":                           false,
		"internal/cloudread/pool.go":                               true,
		"internal/cloudread/sub/x.go":                              false,
		"internal/evidenceread/pool.go":                            true,
		"internal/evidenceread/sub/x.go":                           false,
		"internal/infraread/pool.go":                               true,
		"internal/infraread/sub/x.go":                              false,
		"internal/replatformingread/pool.go":                       true,
		"internal/replatformingread/sub/x.go":                      false,
		"internal/cicdread/pool.go":                                true,
		"internal/cicdread/sub/x.go":                               false,
		"internal/freshnessread/pool.go":                           true,
		"internal/freshnessread/sub/x.go":                          false,
		"internal/entityread/pool.go":                              true,
		"internal/entityread/sub/x.go":                             false,
		"cmd/eshu-api/main.go":                                     false,
		"cmd/eshu-api/boot.go":                                     false,
		"cmd/eshu-api/admin_mut_workflow_retire_unclaimed_boot.go": false,
		"cmd/eshu-api/admin_mutation_pools_extra.go":               false,
		"cmd/eshu-api/sub/admin_mutation_pools.go":                 false,
		"api/x.go":                    false,
		"internal/authwrite/sub/x.go": false,
	} {
		if got := outsideImporterAllowed(rel); got != want {
			t.Errorf("outsideImporterAllowed(%q) = %v, want %v", rel, got, want)
		}
	}
}

// TestOutsideImporterFilesStillImport fails on a stale allowlist entry: every
// listed file must exist and import the package, so an entry cannot
// outlive its importer and silently admit a future file at that path.
func TestOutsideImporterFilesStillImport(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for rel := range allowedOutsideImporterFiles {
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("allowlisted importer %s: %v", rel, err)
			continue
		}
		hit, err := importsPackage(rel, string(src), adminwriteImportPath)
		if err != nil || !hit {
			t.Errorf("allowlisted importer %s imports the package = (%v, %v), want (true, nil): drop the stale entry", rel, hit, err)
		}
	}
}

// importsPackage reports whether the Go source in src imports path. It
// parses the import block only.
func importsPackage(name, src, path string) (bool, error) {
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
	if err != nil {
		return false, err
	}
	for _, imp := range f.Imports {
		if got, err := strconv.Unquote(imp.Path.Value); err == nil && got == path {
			return true, nil
		}
	}
	return false, nil
}

// TestGuardNoOutsideImporters fails when any Go file outside this directory
// and outside the allowlists imports the package: the writer pools open
// from one reviewed boot file only.
func TestGuardNoOutsideImporters(t *testing.T) {
	pkgDir, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Clean(filepath.Join(pkgDir, "..", ".."))
	scanned := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == pkgDir || d.Name() == "vendor" || d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if outsideImporterAllowed(rel) {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		hit, err := importsPackage(path, string(src), adminwriteImportPath)
		if err != nil {
			return fmt.Errorf("parse %s: %w", rel, err)
		}
		if hit {
			t.Errorf("%s imports %s; open writer pools only from the allowlisted boot file, or add the importer to an allowlist deliberately", rel, adminwriteImportPath)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 10 {
		t.Fatalf("scanned %d outside files, want the whole repo", scanned)
	}
}

func TestImportsPackageDetectsImporter(t *testing.T) {
	const importer = "package x\n\nimport (\n\t\"fmt\"\n\taw \"" + adminwriteImportPath + "\"\n)\n"
	hit, err := importsPackage("x.go", importer, adminwriteImportPath)
	if err != nil || !hit {
		t.Fatalf("importer = (%v, %v), want (true, nil)", hit, err)
	}
	for name, src := range map[string]string{
		"no import":      "package x\n",
		"sibling path":   "package x\n\nimport _ \"" + adminwriteImportPath + "/sub\"\n",
		"other package":  "package x\n\nimport _ \"fmt\"\n",
		"path in string": "package x\n\nvar s = \"" + adminwriteImportPath + "\"\n",
	} {
		if hit, err := importsPackage("x.go", src, adminwriteImportPath); err != nil || hit {
			t.Errorf("%s = (%v, %v), want (false, nil)", name, hit, err)
		}
	}
	if _, err := importsPackage("x.go", "not go", adminwriteImportPath); err == nil {
		t.Fatal("want a parse error")
	}
}
