// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgbootstrap

import (
	"context"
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
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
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

	t.Run("default rejects empty root or missing go.mod", func(t *testing.T) {
		t.Parallel()
		if _, err := Resolve("   ", envMap(nil)); err == nil {
			t.Fatal("expected error for empty root")
		}
		if _, err := Resolve(t.TempDir(), envMap(nil)); err == nil {
			t.Fatal("expected error when tools/corebootstrap/go.mod is absent")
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
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("shell test scripts require POSIX sh")
	}

	tmp := t.TempDir()
	dsn := "postgres://postgres:pw@localhost:5432/scratch_db"

	t.Run("bootstrap bin passes disposable flag and DSN", func(t *testing.T) {
		t.Parallel()
		okBin := writeFakeScript(t, tmp, "ok-boot", `
if [ "$1" != "-disposable" ]; then echo "missing -disposable" >&2; exit 2; fi
if [ "$ESHU_POSTGRES_DSN" != "`+dsn+`" ]; then echo "bad dsn" >&2; exit 3; fi
echo "ok"
`)
		res, err := Apply(context.Background(), Config{Mode: ModeBootstrapBin, BootstrapBin: okBin}, dsn)
		if err != nil || res.Mode != ModeBootstrapBin {
			t.Fatalf("Apply bootstrap bin = (%+v, %v)", res, err)
		}

		failBin := writeFakeScript(t, tmp, "fail-boot", `echo "boom" >&2; exit 1`)
		if _, err := Apply(context.Background(), Config{Mode: ModeBootstrapBin, BootstrapBin: failBin}, dsn); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("expected failure with output, got %v", err)
		}
	})

	t.Run("corebootstrap runs from tool dir and verifies parent banner", func(t *testing.T) {
		t.Parallel()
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
		res, err := Apply(context.Background(), Config{Mode: ModeCoreBootstrap, ToolDir: toolDir, GoBin: fakeGo}, dsn)
		if err != nil {
			t.Fatalf("Apply corebootstrap: %v", err)
		}
		if res.Mode != ModeCoreBootstrap || res.ParentVersion != "v0.0.0-testpin" {
			t.Fatalf("res = %+v", res)
		}
	})

	t.Run("corebootstrap error paths", func(t *testing.T) {
		t.Parallel()
		toolDir := filepath.Join(tmp, "tool-err")
		if err := os.MkdirAll(toolDir, 0o755); err != nil {
			t.Fatal(err)
		}
		listFail := writeFakeScript(t, tmp, "go-list-fail", `exit 1`)
		if _, err := Apply(context.Background(), Config{Mode: ModeCoreBootstrap, ToolDir: toolDir, GoBin: listFail}, dsn); err == nil {
			t.Fatal("expected go list failure")
		}
		runFail := writeFakeScript(t, tmp, "go-run-fail", `
if [ "$1" = "list" ]; then echo "v1.2.3"; exit 0; fi
echo "apply failed" >&2; exit 1
`)
		if _, err := Apply(context.Background(), Config{Mode: ModeCoreBootstrap, ToolDir: toolDir, GoBin: runFail}, dsn); err == nil || !strings.Contains(err.Error(), "apply failed") {
			t.Fatalf("expected go run failure, got %v", err)
		}
		badBanner := writeFakeScript(t, tmp, "go-bad-banner", `
if [ "$1" = "list" ]; then echo "v1.2.3"; exit 0; fi
echo "corebootstrap: applied core bootstrap parent=v9.9.9"
`)
		if _, err := Apply(context.Background(), Config{Mode: ModeCoreBootstrap, ToolDir: toolDir, GoBin: badBanner}, dsn); err == nil || !strings.Contains(err.Error(), "want") {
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
