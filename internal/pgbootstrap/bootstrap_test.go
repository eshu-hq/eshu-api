// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgbootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func writeFakeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	tmp, err := os.CreateTemp(dir, name+".tmp-*")
	if err != nil {
		t.Fatal(err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString("#!/bin/sh\n" + body + "\n"); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		t.Fatal(err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		t.Fatal(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		t.Fatal(err)
	}
	return path
}

func TestValidateIdentifier(t *testing.T) {
	t.Parallel()

	for _, ok := range []string{"a", "_x", "eshu_schema_template", "pgpools_live_0123456789", strings.Repeat("a", 63)} {
		if err := ValidateIdentifier(ok); err != nil {
			t.Errorf("ValidateIdentifier(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"", "1bad", "has-dash", "has space", "a; DROP DATABASE x", `quoted"name`, strings.Repeat("a", 64)} {
		if err := ValidateIdentifier(bad); err == nil {
			t.Errorf("ValidateIdentifier(%q) = nil, want error", bad)
		}
	}
}

func TestResolveModesAndValidation(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	bin := writeFakeScript(t, tmp, "boot-bin", "exit 0")
	toolDir := filepath.Join(tmp, "tools", "corebootstrap")
	if err := os.MkdirAll(toolDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(toolDir, "go.mod"), []byte("module example.com/tool\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("template db wins over bootstrap bin", func(t *testing.T) {
		t.Parallel()
		cfg, err := Resolve(tmp, envMap(map[string]string{
			EnvTemplateDB:   " eshu_tmpl ",
			EnvBootstrapBin: bin,
		}))
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if cfg.Mode != ModeTemplateDB || cfg.TemplateDB != "eshu_tmpl" {
			t.Fatalf("cfg = %+v, want ModeTemplateDB/eshu_tmpl", cfg)
		}
	})

	t.Run("invalid template db fails", func(t *testing.T) {
		t.Parallel()
		if _, err := Resolve(tmp, envMap(map[string]string{EnvTemplateDB: "bad;drop"})); err == nil {
			t.Fatal("expected error for invalid template db")
		}
	})

	t.Run("bootstrap bin resolves existing file", func(t *testing.T) {
		t.Parallel()
		cfg, err := Resolve(tmp, envMap(map[string]string{EnvBootstrapBin: " " + bin + " "}))
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if cfg.Mode != ModeBootstrapBin || cfg.BootstrapBin != bin {
			t.Fatalf("cfg = %+v, want ModeBootstrapBin/%s", cfg, bin)
		}
	})

	t.Run("bootstrap bin rejects missing, directory, and NUL", func(t *testing.T) {
		t.Parallel()
		for name, val := range map[string]string{
			"missing": filepath.Join(tmp, "does-not-exist"),
			"dir":     tmp,
			"nul":     "bad\x00path",
		} {
			if _, err := Resolve(tmp, envMap(map[string]string{EnvBootstrapBin: val})); err == nil {
				t.Errorf("%s: expected error for %q", name, val)
			}
		}
	})

	t.Run("default resolves isolated tool module", func(t *testing.T) {
		t.Parallel()
		cfg, err := Resolve(tmp, envMap(nil))
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if cfg.Mode != ModeCoreBootstrap || cfg.ToolDir != toolDir {
			t.Fatalf("cfg = %+v, want ModeCoreBootstrap/%s", cfg, toolDir)
		}
	})

	t.Run("default rejects empty root, missing go.mod, or directory go.mod", func(t *testing.T) {
		t.Parallel()
		if _, err := Resolve("   ", envMap(nil)); err == nil {
			t.Fatal("expected error for empty root")
		}
		if _, err := Resolve(t.TempDir(), envMap(nil)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing go.mod err = %v, want wrapped os.ErrNotExist", err)
		}
		dirRoot := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dirRoot, "tools", "corebootstrap", "go.mod"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Resolve(dirRoot, envMap(nil)); err == nil || !strings.Contains(err.Error(), "is a directory") {
			t.Fatalf("directory go.mod err = %v, want directory error", err)
		}
	})

	t.Run("real repository tool module resolves", func(t *testing.T) {
		t.Parallel()
		root, err := filepath.Abs(filepath.Join("..", ".."))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := Resolve(root, envMap(nil))
		if err != nil {
			t.Fatalf("Resolve real repo: %v", err)
		}
		if cfg.Mode != ModeCoreBootstrap || !strings.HasSuffix(filepath.ToSlash(cfg.ToolDir), "/tools/corebootstrap") {
			t.Fatalf("cfg = %+v", cfg)
		}
	})
}

func TestResolveNilGetenvUsesProcessEnv(t *testing.T) {
	t.Setenv(EnvTemplateDB, "env_tmpl_db")
	cfg, err := Resolve("", nil)
	if err != nil {
		t.Fatalf("Resolve(nil): %v", err)
	}
	if cfg.Mode != ModeTemplateDB || cfg.TemplateDB != "env_tmpl_db" {
		t.Fatalf("cfg = %+v, want ModeTemplateDB/env_tmpl_db", cfg)
	}
}

func TestCreateDatabaseSQL(t *testing.T) {
	t.Parallel()

	sql, err := CreateDatabaseSQL("scratch_1", Config{Mode: ModeCoreBootstrap})
	if err != nil || sql != "CREATE DATABASE scratch_1" {
		t.Fatalf("got (%q, %v), want CREATE DATABASE scratch_1", sql, err)
	}
	sql, err = CreateDatabaseSQL("scratch_1", Config{Mode: ModeTemplateDB, TemplateDB: "eshu_tmpl"})
	if err != nil || sql != "CREATE DATABASE scratch_1 TEMPLATE eshu_tmpl" {
		t.Fatalf("got (%q, %v), want template clause", sql, err)
	}
	if _, err := CreateDatabaseSQL("bad-name", Config{Mode: ModeCoreBootstrap}); err == nil {
		t.Fatal("expected error for invalid dbName")
	}
	if _, err := CreateDatabaseSQL("scratch_1", Config{Mode: ModeTemplateDB, TemplateDB: "bad-tmpl"}); err == nil {
		t.Fatal("expected error for invalid template name")
	}
}

func TestApplyTemplateAndValidationErrors(t *testing.T) {
	t.Parallel()

	res, err := Apply(context.Background(), Config{Mode: ModeTemplateDB, TemplateDB: "tmpl"}, "postgres://u@localhost/db")
	if err != nil || res.Mode != ModeTemplateDB {
		t.Fatalf("Apply template = (%+v, %v)", res, err)
	}
	if _, err := Apply(context.Background(), Config{Mode: ModeTemplateDB}, "   "); err == nil {
		t.Fatal("expected error for empty DSN")
	}
	if _, err := Apply(context.Background(), Config{Mode: ModeBootstrapBin}, "postgres://u@localhost/db"); err == nil {
		t.Fatal("expected error for empty bootstrap bin")
	}
	if _, err := Apply(context.Background(), Config{Mode: ModeCoreBootstrap}, "postgres://u@localhost/db"); err == nil {
		t.Fatal("expected error for empty tool dir")
	}
	if _, err := Apply(context.Background(), Config{Mode: Mode("bogus")}, "postgres://u@localhost/db"); err == nil {
		t.Fatal("expected error for unsupported mode")
	}
}

func TestApplyBootstrapBinAndCoreBootstrap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell test scripts require POSIX sh")
	}

	tmp := t.TempDir()
	dsn := "postgres://postgres:pw@localhost:5432/scratch_db"

	// Materialize all fake executables before any subprocess fork/exec runs
	// (and keep this test sequential) so Linux never observes an open writable
	// fd inherited across a sibling fork (ETXTBSY / "text file busy").
	okBin := writeFakeScript(t, tmp, "ok-boot", `
if [ "$1" != "-disposable" ]; then echo "missing -disposable" >&2; exit 2; fi
if [ "$ESHU_POSTGRES_DSN" != "`+dsn+`" ]; then echo "bad dsn" >&2; exit 3; fi
echo "ok"
`)
	failBin := writeFakeScript(t, tmp, "fail-boot", `echo "boom" >&2; exit 1`)
	toolDir := filepath.Join(tmp, "tool")
	if err := os.MkdirAll(toolDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeGo := writeFakeScript(t, tmp, "fake-go", `
if [ "$GOFLAGS" != "-mod=readonly" ]; then echo "bad GOFLAGS=$GOFLAGS" >&2; exit 4; fi
if [ "$1" = "list" ]; then
  echo "v0.0.0-testpin"
  exit 0
fi
if [ "$1" = "run" ] && [ "$2" = "`+CoreBootstrapPkg+`" ] && [ "$3" = "-disposable" ]; then
  if [ "$ESHU_POSTGRES_DSN" != "`+dsn+`" ]; then echo "bad dsn" >&2; exit 5; fi
  echo "corebootstrap: applied core bootstrap parent=v0.0.0-testpin"
  exit 0
fi
echo "unexpected args: $*" >&2
exit 9
`)
	toolErrDir := filepath.Join(tmp, "tool-err")
	if err := os.MkdirAll(toolErrDir, 0o755); err != nil {
		t.Fatal(err)
	}
	listFail := writeFakeScript(t, tmp, "go-list-fail", `echo "list stderr boom" >&2; exit 1`)
	runFail := writeFakeScript(t, tmp, "go-run-fail", `
if [ "$1" = "list" ]; then echo "v1.2.3"; exit 0; fi
echo "apply failed" >&2; exit 1
`)
	badBanner := writeFakeScript(t, tmp, "go-bad-banner", `
if [ "$1" = "list" ]; then echo "v1.2.3"; exit 0; fi
echo "corebootstrap: applied core bootstrap parent=v9.9.9"
`)

	t.Run("bootstrap bin passes disposable flag and DSN", func(t *testing.T) {
		res, err := Apply(context.Background(), Config{Mode: ModeBootstrapBin, BootstrapBin: okBin}, dsn)
		if err != nil || res.Mode != ModeBootstrapBin {
			t.Fatalf("Apply bootstrap bin = (%+v, %v)", res, err)
		}
		if _, err := Apply(context.Background(), Config{Mode: ModeBootstrapBin, BootstrapBin: failBin}, dsn); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("expected failure with output, got %v", err)
		}
	})

	t.Run("corebootstrap runs from tool dir and verifies parent banner", func(t *testing.T) {
		res, err := Apply(context.Background(), Config{Mode: ModeCoreBootstrap, ToolDir: toolDir, GoBin: fakeGo}, dsn)
		if err != nil {
			t.Fatalf("Apply corebootstrap: %v", err)
		}
		if res.Mode != ModeCoreBootstrap || res.ParentVersion != "v0.0.0-testpin" {
			t.Fatalf("res = %+v", res)
		}
	})

	t.Run("corebootstrap error paths", func(t *testing.T) {
		if _, err := Apply(context.Background(), Config{Mode: ModeCoreBootstrap, ToolDir: toolErrDir, GoBin: listFail}, dsn); err == nil || !strings.Contains(err.Error(), "list stderr boom") {
			t.Fatalf("expected go list failure with stderr, got %v", err)
		}
		if _, err := Apply(context.Background(), Config{Mode: ModeCoreBootstrap, ToolDir: toolErrDir, GoBin: runFail}, dsn); err == nil || !strings.Contains(err.Error(), "apply failed") {
			t.Fatalf("expected go run failure, got %v", err)
		}
		if _, err := Apply(context.Background(), Config{Mode: ModeCoreBootstrap, ToolDir: toolErrDir, GoBin: badBanner}, dsn); err == nil || !strings.Contains(err.Error(), "want") {
			t.Fatalf("expected banner mismatch error, got %v", err)
		}
	})
}

func TestApplyCoreBootstrapMissingGoBinary(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := Apply(context.Background(), Config{Mode: ModeCoreBootstrap, ToolDir: t.TempDir()}, "postgres://u@localhost/db")
	if err == nil || !strings.Contains(err.Error(), "locate go binary") {
		t.Fatalf("err = %v, want locate go binary error", err)
	}
}

func parseGoModRequire(content, modulePath string) (string, bool) {
	inRequireBlock := false
	for _, rawLine := range strings.Split(content, "\n") {
		line := rawLine
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if inRequireBlock {
			if fields[0] == ")" {
				inRequireBlock = false
				continue
			}
			if len(fields) >= 2 && fields[0] == modulePath {
				return fields[1], true
			}
			continue
		}
		if fields[0] == "require" {
			if len(fields) >= 2 && fields[1] == "(" {
				inRequireBlock = true
				continue
			}
			if len(fields) >= 3 && fields[1] == modulePath {
				return fields[2], true
			}
		}
	}
	return "", false
}

func TestToolModuleParentPinMatchesSchemaFloor(t *testing.T) {
	t.Parallel()

	const coreserveMod = "github.com/eshu-hq/eshu/go/coreserve"

	// Exercise both single-line and block require parsing.
	if ver, ok := parseGoModRequire("require "+CoreParentModule+" v0.0.1\n", CoreParentModule); !ok || ver != "v0.0.1" {
		t.Fatalf("single-line parse = (%q, %v)", ver, ok)
	}
	if ver, ok := parseGoModRequire("require (\n\t"+CoreParentModule+" v0.0.1 // comment\n)\n", CoreParentModule); !ok || ver != "v0.0.1" {
		t.Fatalf("block parse = (%q, %v)", ver, ok)
	}
	if _, ok := parseGoModRequire("module example.com/x\n", CoreParentModule); ok {
		t.Fatal("expected missing require to return false")
	}

	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	toolModPath := filepath.Join(root, filepath.FromSlash(ToolModuleRelDir), "go.mod")
	toolMod, err := os.ReadFile(toolModPath)
	if err != nil {
		t.Fatalf("read %s: %v", toolModPath, err)
	}
	// The retired coreserve module froze the schema at 590 migrations; the tool
	// module must bootstrap from core's own migrations instead.
	if _, ok := parseGoModRequire(string(toolMod), coreserveMod); ok {
		t.Errorf("%s requires retired %s; bootstrap the schema from %s", toolModPath, coreserveMod, CoreParentModule)
	}
	toolVer, ok := parseGoModRequire(string(toolMod), CoreParentModule)
	if !ok || toolVer == "" {
		t.Fatalf("%s does not require %s", toolModPath, CoreParentModule)
	}

	// The bootstrap pin must be the exact core commit the schema floor manifest
	// was generated from, so live tests apply the migrations the floor probe
	// expects (a stale pin once left kubernetes_live_object_ownership_current
	// missing in every live-postgres lane).
	manifestPath := filepath.Join(root, "internal", "adminmut", "schema_floor_manifest.txt")
	manifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read %s: %v", manifestPath, err)
	}
	const sourcePrefix = "# source: eshu@"
	var floorSHA string
	for _, line := range strings.Split(string(manifest), "\n") {
		if strings.HasPrefix(line, sourcePrefix) {
			floorSHA = strings.TrimSpace(strings.TrimPrefix(line, sourcePrefix))
			break
		}
	}
	if floorSHA == "" {
		t.Fatalf("%s has no %q header", manifestPath, sourcePrefix)
	}
	if !strings.HasSuffix(toolVer, "-"+floorSHA) {
		t.Errorf("%s pins %s=%s, want a pseudo-version ending in -%s (schema floor source)", toolModPath, CoreParentModule, toolVer, floorSHA)
	}
}
