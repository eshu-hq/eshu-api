// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Command corebootstrap applies the Postgres migrations embedded in the pinned
// github.com/eshu-hq/eshu/go module to a disposable database for eshu-api live
// tests. See tools/corebootstrap/README.md for the contract.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	dsnEnv           = "ESHU_POSTGRES_DSN"
	parentModule     = "github.com/eshu-hq/eshu/go"
	migrationsRelDir = "internal/storage/postgres/migrations"
	bootstrapTimeout = 3 * time.Minute
)

var (
	errNotDisposable = errors.New("refusing to bootstrap: pass -disposable to declare the database disposable")
	errMissingDSN    = errors.New(dsnEnv + " is not set")
)

// resolvedModule is the pinned core module: its version and the filesystem
// rooted at its embedded Postgres migrations directory.
type resolvedModule struct {
	Version    string
	Migrations fs.FS
}

type (
	resolveFunc func(ctx context.Context) (resolvedModule, error)
	applyFunc   func(ctx context.Context, dsn string, migrations []migration) error
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, resolvePinnedModule, applyMigrations)
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "corebootstrap: %v\n", err)
		os.Exit(1)
	}
}

// run validates the command line, resolves the pinned core module, and applies
// its migrations. The target database is refused unless -disposable is passed
// and ESHU_POSTGRES_DSN is set. The DSN is never printed.
func run(
	ctx context.Context,
	args []string,
	getenv func(string) string,
	stdout io.Writer,
	resolve resolveFunc,
	apply applyFunc,
) error {
	flags := flag.NewFlagSet("corebootstrap", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	disposable := flags.Bool("disposable", false, "declare the target database disposable (required)")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("parse arguments: %w", err)
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %q", flags.Args())
	}
	if !*disposable {
		return errNotDisposable
	}
	dsn := strings.TrimSpace(getenv(dsnEnv))
	if dsn == "" {
		return errMissingDSN
	}
	module, err := resolve(ctx)
	if err != nil {
		return fmt.Errorf("resolve pinned core module: %w", err)
	}
	migrations, err := loadMigrations(module.Migrations)
	if err != nil {
		return fmt.Errorf("load core migrations: %w", err)
	}
	if err := apply(ctx, dsn, migrations); err != nil {
		return fmt.Errorf("apply core bootstrap: %w", err)
	}
	if _, err := fmt.Fprintf(stdout, "corebootstrap: applied core bootstrap parent=%s\n", module.Version); err != nil {
		return fmt.Errorf("write result: %w", err)
	}
	return nil
}

// resolvePinnedModule downloads (or locates in the module cache) the
// github.com/eshu-hq/eshu/go version pinned by this module's go.mod. It runs
// in the working directory, which `go run` sets to tools/corebootstrap.
func resolvePinnedModule(ctx context.Context) (resolvedModule, error) {
	var stdout, stderr bytes.Buffer
	// #nosec G204 -- test-only bootstrap harness running the go toolchain with fixed module-download arguments.
	cmd := exec.CommandContext(ctx, "go", "mod", "download", "-json", parentModule)
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=readonly")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	var dl struct {
		Version string
		Dir     string
		Error   string
	}
	if err := json.Unmarshal(stdout.Bytes(), &dl); err != nil {
		return resolvedModule{}, errors.Join(
			fmt.Errorf("parse go mod download -json output: %w (stderr=%q)", err, strings.TrimSpace(stderr.String())),
			runErr,
		)
	}
	if runErr != nil || dl.Error != "" {
		return resolvedModule{}, fmt.Errorf("go mod download %s: %v %s (stderr=%q)",
			parentModule, runErr, dl.Error, strings.TrimSpace(stderr.String()))
	}
	if dl.Version == "" || !filepath.IsAbs(dl.Dir) {
		return resolvedModule{}, fmt.Errorf("go mod download %s returned version %q dir %q", parentModule, dl.Version, dl.Dir)
	}
	return resolvedModule{
		Version:    dl.Version,
		Migrations: os.DirFS(filepath.Join(dl.Dir, filepath.FromSlash(migrationsRelDir))),
	}, nil
}
