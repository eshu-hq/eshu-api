// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"testing/fstest"
)

func fakeEnv(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func stubResolve(version string, fsys fstest.MapFS) resolveFunc {
	return func(context.Context) (resolvedModule, error) {
		return resolvedModule{Version: version, Migrations: fsys}, nil
	}
}

func TestRunRefusesWithoutDisposableFlag(t *testing.T) {
	applied := false
	apply := func(context.Context, string, []migration) error { applied = true; return nil }
	var stdout bytes.Buffer
	err := run(context.Background(), nil, fakeEnv(map[string]string{dsnEnv: "postgres://x@127.0.0.1/db"}),
		&stdout, stubResolve("v1", nil), apply)
	if !errors.Is(err, errNotDisposable) {
		t.Fatalf("run() error = %v; want errNotDisposable", err)
	}
	if applied {
		t.Fatal("run() applied the bootstrap without -disposable")
	}
}

func TestRunRefusesEmptyDSN(t *testing.T) {
	for _, dsn := range []string{"", "   "} {
		applied := false
		apply := func(context.Context, string, []migration) error { applied = true; return nil }
		var stdout bytes.Buffer
		err := run(context.Background(), []string{"-disposable"}, fakeEnv(map[string]string{dsnEnv: dsn}),
			&stdout, stubResolve("v1", nil), apply)
		if !errors.Is(err, errMissingDSN) {
			t.Fatalf("run(dsn=%q) error = %v; want errMissingDSN", dsn, err)
		}
		if applied {
			t.Fatalf("run(dsn=%q) applied the bootstrap", dsn)
		}
	}
}

func TestRunRejectsUnknownArguments(t *testing.T) {
	env := fakeEnv(map[string]string{dsnEnv: "postgres://x@127.0.0.1/db"})
	for _, args := range [][]string{{"-disposable", "extra"}, {"-disposable", "-bogus"}} {
		applied := false
		apply := func(context.Context, string, []migration) error { applied = true; return nil }
		var stdout bytes.Buffer
		if err := run(context.Background(), args, env, &stdout, stubResolve("v1", nil), apply); err == nil {
			t.Fatalf("run(%q) error = nil; want error", args)
		}
		if applied {
			t.Fatalf("run(%q) applied the bootstrap", args)
		}
	}
}

func TestRunAppliesSortedMigrationsAndReportsParentVersion(t *testing.T) {
	fsys := fstest.MapFS{
		"002_b.sql":                 {Data: []byte("SELECT 2;")},
		"001_a.sql":                 {Data: []byte("SELECT 1;")},
		"001_baseline.deferred.sql": {Data: []byte("SELECT 99;")},
	}
	var got []migration
	var gotDSN string
	apply := func(_ context.Context, dsn string, migs []migration) error {
		gotDSN, got = dsn, migs
		return nil
	}
	var stdout bytes.Buffer
	err := run(context.Background(), []string{"-disposable"},
		fakeEnv(map[string]string{dsnEnv: "  postgres://x@127.0.0.1/db  "}),
		&stdout, stubResolve("v0.0.0-20261229021016-ce41f26a401d", fsys), apply)
	if err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if gotDSN != "postgres://x@127.0.0.1/db" {
		t.Fatalf("apply dsn = %q; want trimmed DSN", gotDSN)
	}
	if len(got) != 2 || got[0].Path != migrationPathPrefix+"001_a.sql" || got[1].Path != migrationPathPrefix+"002_b.sql" {
		t.Fatalf("apply migrations = %+v; want 001 then 002", got)
	}
	want := "corebootstrap: applied core bootstrap parent=v0.0.0-20261229021016-ce41f26a401d\n"
	if stdout.String() != want {
		t.Fatalf("stdout = %q; want %q", stdout.String(), want)
	}
}

func TestRunPropagatesResolveAndApplyErrors(t *testing.T) {
	env := fakeEnv(map[string]string{dsnEnv: "postgres://x@127.0.0.1/db"})
	boom := errors.New("boom")
	resolveErr := func(context.Context) (resolvedModule, error) { return resolvedModule{}, boom }
	applied := false
	apply := func(context.Context, string, []migration) error { applied = true; return nil }
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"-disposable"}, env, &stdout, resolveErr, apply); !errors.Is(err, boom) {
		t.Fatalf("resolve failure: error = %v; want wrapped boom", err)
	}
	if applied || stdout.Len() != 0 {
		t.Fatalf("resolve failure must not apply or print; applied=%v stdout=%q", applied, stdout.String())
	}

	fsys := fstest.MapFS{"001_a.sql": {Data: []byte("SELECT 1;")}}
	applyErr := func(context.Context, string, []migration) error { return boom }
	if err := run(context.Background(), []string{"-disposable"}, env, &stdout, stubResolve("v1", fsys), applyErr); !errors.Is(err, boom) {
		t.Fatalf("apply failure: error = %v; want wrapped boom", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("apply failure must not print success line; stdout=%q", stdout.String())
	}
}

func TestLoadMigrationsMirrorsEmbedFilterOrderAndChecksum(t *testing.T) {
	fsys := fstest.MapFS{
		"554_z.sql":        {Data: []byte("Z")},
		"554a_y.sql":       {Data: []byte("Y")},
		"010_x.sql":        {Data: []byte("X")},
		"README.md":        {Data: []byte("not sql")},
		"nounderscore.sql": {Data: []byte("skipped: no NNN_ prefix")},
		"sub/011_n.sql":    {Data: []byte("nested directories are skipped")},
	}
	migs, err := loadMigrations(fsys)
	if err != nil {
		t.Fatalf("loadMigrations() error = %v", err)
	}
	var paths []string
	for _, m := range migs {
		paths = append(paths, strings.TrimPrefix(m.Path, migrationPathPrefix))
	}
	// Plain byte order on the full path, as embed.go sorts: '_' (0x5f) < 'a' (0x61).
	want := []string{"010_x.sql", "554_z.sql", "554a_y.sql"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("paths = %v; want %v", paths, want)
	}
	sum := sha256.Sum256([]byte("X"))
	if migs[0].Checksum != hex.EncodeToString(sum[:]) {
		t.Fatalf("checksum = %s; want sha256 of raw file bytes", migs[0].Checksum)
	}
}

func TestLoadMigrationsRejectsDuplicateNamesAndEmptySQL(t *testing.T) {
	dup := fstest.MapFS{
		"001_same.sql": {Data: []byte("A")},
		"002_same.sql": {Data: []byte("B")},
	}
	if _, err := loadMigrations(dup); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate names: error = %v; want duplicate error", err)
	}
	empty := fstest.MapFS{"001_blank.sql": {Data: []byte("  \n")}}
	if _, err := loadMigrations(empty); err == nil || !strings.Contains(err.Error(), "empty SQL") {
		t.Fatalf("empty SQL: error = %v; want empty SQL error", err)
	}
	if _, err := loadMigrations(fstest.MapFS{}); err == nil {
		t.Fatal("no migrations: error = nil; want error")
	}
}

func TestPlanMigrations(t *testing.T) {
	a := migration{Path: migrationPathPrefix + "001_a.sql", SQL: "A", Checksum: "ca"}
	b := migration{Path: migrationPathPrefix + "002_b.sql", SQL: "B", Checksum: "cb"}
	pending, err := planMigrations(map[string]string{a.Path: "ca"}, []migration{a, b})
	if err != nil {
		t.Fatalf("planMigrations() error = %v", err)
	}
	if len(pending) != 1 || pending[0].Path != b.Path {
		t.Fatalf("pending = %+v; want only 002", pending)
	}
	if _, err := planMigrations(map[string]string{a.Path: "different"}, []migration{a}); err == nil ||
		!strings.Contains(err.Error(), "checksum changed") {
		t.Fatalf("checksum drift: error = %v; want checksum changed", err)
	}
}

func TestQuoteIdent(t *testing.T) {
	if got := quoteIdent(`pub"lic`); got != `"pub""lic"` {
		t.Fatalf("quoteIdent = %s", got)
	}
}

func TestSanitizeKeepsDSNOutOfErrors(t *testing.T) {
	dsn := "postgres://user:secret@127.0.0.1/db"
	err := sanitize(errors.New("dial "+dsn+" failed"), dsn)
	if strings.Contains(err.Error(), "secret") {
		t.Fatalf("sanitize leaked DSN: %v", err)
	}
	if sanitize(nil, dsn) != nil {
		t.Fatal("sanitize(nil) must stay nil")
	}
}
