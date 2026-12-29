// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgbootstrap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// EnvTemplateDB names a pre-bootstrapped PostgreSQL template database to
	// clone with CREATE DATABASE <scratch> TEMPLATE <template>.
	EnvTemplateDB = "ESHU_TEST_PG_TEMPLATE_DB"
	// EnvBootstrapBin names a prebuilt bootstrap executable invoked directly
	// with -disposable and ESHU_POSTGRES_DSN.
	EnvBootstrapBin = "ESHU_BOOTSTRAP_BIN"

	// CoreBootstrapPkg is the command package inside the nested tools/corebootstrap
	// module that applies the pinned core module's PostgreSQL bootstrap schema.
	CoreBootstrapPkg = "github.com/eshu-hq/eshu-api/tools/corebootstrap/cmd/corebootstrap"
	// CoreParentModule is the core module whose pinned version corebootstrap
	// reports upon completion.
	CoreParentModule = "github.com/eshu-hq/eshu/go"
	// ToolModuleRelDir is the repository-relative path of the isolated nested
	// module hosting the corebootstrap dependency.
	ToolModuleRelDir = "tools/corebootstrap"
)

// Mode identifies how a live PostgreSQL scratch database receives its schema.
type Mode string

const (
	// ModeTemplateDB clones an already-bootstrapped PostgreSQL template DB.
	ModeTemplateDB Mode = "template_db"
	// ModeBootstrapBin runs a caller-supplied bootstrap binary directly.
	ModeBootstrapBin Mode = "bootstrap_bin"
	// ModeCoreBootstrap runs corebootstrap from the nested tools/corebootstrap
	// Go module.
	ModeCoreBootstrap Mode = "corebootstrap"
)

// Config holds the resolved bootstrap strategy for a live test run.
type Config struct {
	Mode         Mode
	TemplateDB   string
	BootstrapBin string
	ToolDir      string
	// GoBin optionally overrides exec.LookPath("go") (used in tests).
	GoBin string
}

// Result reports what Apply executed.
type Result struct {
	Mode          Mode
	ParentVersion string
	Duration      time.Duration
}

var pgIdentPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

// ValidateIdentifier verifies that name is a safe unquoted PostgreSQL
// identifier (ASCII letter or underscore followed by up to 62 ASCII
// alphanumeric/underscore characters).
func ValidateIdentifier(name string) error {
	if !pgIdentPattern.MatchString(name) {
		return fmt.Errorf("pgbootstrap: invalid PostgreSQL identifier %q", name)
	}
	return nil
}

// Resolve selects and validates the bootstrap mode from getenv and repoRoot.
// Precedence: ESHU_TEST_PG_TEMPLATE_DB > ESHU_BOOTSTRAP_BIN > tools/corebootstrap.
func Resolve(repoRoot string, getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if tmpl := strings.TrimSpace(getenv(EnvTemplateDB)); tmpl != "" {
		if err := ValidateIdentifier(tmpl); err != nil {
			return Config{}, fmt.Errorf("%s: %w", EnvTemplateDB, err)
		}
		return Config{Mode: ModeTemplateDB, TemplateDB: tmpl}, nil
	}
	if bin := strings.TrimSpace(getenv(EnvBootstrapBin)); bin != "" {
		if strings.ContainsRune(bin, '\x00') {
			return Config{}, fmt.Errorf("pgbootstrap: %s contains NUL byte", EnvBootstrapBin)
		}
		info, err := os.Stat(bin)
		if err != nil {
			return Config{}, fmt.Errorf("pgbootstrap: %s %q: %w", EnvBootstrapBin, bin, err)
		}
		if info.IsDir() {
			return Config{}, fmt.Errorf("pgbootstrap: %s %q is a directory", EnvBootstrapBin, bin)
		}
		return Config{Mode: ModeBootstrapBin, BootstrapBin: bin}, nil
	}
	root := strings.TrimSpace(repoRoot)
	if root == "" {
		return Config{}, errors.New("pgbootstrap: repository root is empty")
	}
	toolDir := filepath.Join(root, filepath.FromSlash(ToolModuleRelDir))
	modFile := filepath.Join(toolDir, "go.mod")
	info, err := os.Stat(modFile)
	if err != nil {
		return Config{}, fmt.Errorf("pgbootstrap: nested tool module missing at %s: %w", modFile, err)
	}
	if info.IsDir() {
		return Config{}, fmt.Errorf("pgbootstrap: nested tool module path %s is a directory", modFile)
	}
	return Config{Mode: ModeCoreBootstrap, ToolDir: toolDir}, nil
}

// CreateDatabaseSQL returns the CREATE DATABASE statement for dbName under cfg.
func CreateDatabaseSQL(dbName string, cfg Config) (string, error) {
	if err := ValidateIdentifier(dbName); err != nil {
		return "", err
	}
	if cfg.Mode == ModeTemplateDB {
		if err := ValidateIdentifier(cfg.TemplateDB); err != nil {
			return "", fmt.Errorf("template database: %w", err)
		}
		return fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s", dbName, cfg.TemplateDB), nil
	}
	return "CREATE DATABASE " + dbName, nil
}

// Apply initializes the schema of the scratch database at targetDSN according
// to cfg. In ModeTemplateDB the database already cloned the template schema so
// Apply returns immediately without spawning a subprocess.
func Apply(ctx context.Context, cfg Config, targetDSN string) (Result, error) {
	if strings.TrimSpace(targetDSN) == "" {
		return Result{}, errors.New("pgbootstrap: target DSN is empty")
	}
	start := time.Now()
	switch cfg.Mode {
	case ModeTemplateDB:
		return Result{Mode: ModeTemplateDB, Duration: time.Since(start)}, nil
	case ModeBootstrapBin:
		if strings.TrimSpace(cfg.BootstrapBin) == "" {
			return Result{}, errors.New("pgbootstrap: bootstrap binary path is empty")
		}
		// #nosec G204 -- test-only bootstrap harness executing the operator/test-controlled ESHU_BOOTSTRAP_BIN binary with fixed "-disposable" argument.
		cmd := exec.CommandContext(ctx, cfg.BootstrapBin, "-disposable")
		cmd.Env = append(os.Environ(), "ESHU_POSTGRES_DSN="+targetDSN)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return Result{}, fmt.Errorf("pgbootstrap: %s: %w\n%s", cfg.BootstrapBin, err, out)
		}
		return Result{Mode: ModeBootstrapBin, Duration: time.Since(start)}, nil
	case ModeCoreBootstrap:
		return applyCoreBootstrap(ctx, cfg, targetDSN, start)
	default:
		return Result{}, fmt.Errorf("pgbootstrap: unsupported mode %q", cfg.Mode)
	}
}

func applyCoreBootstrap(ctx context.Context, cfg Config, targetDSN string, start time.Time) (Result, error) {
	if strings.TrimSpace(cfg.ToolDir) == "" {
		return Result{}, errors.New("pgbootstrap: tool module directory is empty")
	}
	goBin := strings.TrimSpace(cfg.GoBin)
	if goBin == "" {
		var err error
		goBin, err = exec.LookPath("go")
		if err != nil {
			return Result{}, fmt.Errorf("pgbootstrap: locate go binary: %w", err)
		}
	}
	var listStderr bytes.Buffer
	// #nosec G204 -- test-only bootstrap harness executing the resolved go toolchain binary with fixed module-query arguments.
	list := exec.CommandContext(ctx, goBin, "list", "-m", "-f", "{{.Version}}", CoreParentModule)
	list.Dir = cfg.ToolDir
	list.Env = append(os.Environ(), "GOFLAGS=-mod=readonly")
	list.Stderr = &listStderr
	pinBytes, err := list.Output()
	if err != nil {
		return Result{}, fmt.Errorf("pgbootstrap: resolve pinned parent in %s: %w\n%s", cfg.ToolDir, err, strings.TrimSpace(listStderr.String()))
	}
	pin := strings.TrimSpace(string(pinBytes))
	// #nosec G204 -- test-only bootstrap harness executing the resolved go toolchain binary with fixed corebootstrap package and "-disposable" arguments.
	run := exec.CommandContext(ctx, goBin, "run", CoreBootstrapPkg, "-disposable")
	run.Dir = cfg.ToolDir
	run.Env = append(os.Environ(), "GOFLAGS=-mod=readonly", "ESHU_POSTGRES_DSN="+targetDSN)
	out, err := run.CombinedOutput()
	if err != nil {
		// corebootstrap never echoes the DSN.
		return Result{}, fmt.Errorf("pgbootstrap: corebootstrap: %w\n%s", err, out)
	}
	want := "corebootstrap: applied core bootstrap parent=" + pin
	if !strings.Contains(string(out), want) {
		return Result{}, fmt.Errorf("pgbootstrap: corebootstrap output = %q, want %q", out, want)
	}
	return Result{
		Mode:          ModeCoreBootstrap,
		ParentVersion: pin,
		Duration:      time.Since(start),
	}, nil
}
