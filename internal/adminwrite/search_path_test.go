// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestConnConfigForPinsSearchPath proves the connection configuration
// every pool is built from carries search_path=public, whatever the DSN
// says, and that the parsed configuration is never mutated.
func TestConnConfigForPinsSearchPath(t *testing.T) {
	cases := map[string]struct {
		dsn         string
		parsedPath  string // search_path in the parsed config; "" means absent
		wantOptions string // options the copy must keep; "" means absent
	}{
		"bare":       {dsn: "postgres://u:p@h/db"},
		"dsn value":  {dsn: "postgres://u:p@h/db?search_path=other_schema", parsedPath: "other_schema"},
		"dsn option": {dsn: "postgres://u:p@h/db?options=-c%20search_path%3Dother_schema", wantOptions: "-c search_path=other_schema"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			parsed, err := pgx.ParseConfig(tc.dsn)
			if err != nil {
				t.Fatal(err)
			}
			cc := connConfigFor(appNamePrefix+string(Replay), parsed)
			if got := cc.RuntimeParams["search_path"]; got != "public" {
				t.Fatalf("search_path = %q, want public", got)
			}
			got, ok := parsed.RuntimeParams["search_path"]
			if tc.parsedPath == "" && ok {
				t.Fatalf("the parsed configuration gained search_path = %q", got)
			}
			if tc.parsedPath != "" && got != tc.parsedPath {
				t.Fatalf("the parsed configuration changed: search_path = %q, want %q", got, tc.parsedPath)
			}
			if got := cc.RuntimeParams["options"]; got != tc.wantOptions {
				t.Fatalf("options = %q, want %q passed through", got, tc.wantOptions)
			}
		})
	}
}

// TestEveryPoolSendsPinnedSearchPath proves, on the wire, that every
// operation's pool and a pool opened directly through OpenPinned send
// search_path=public in the startup message even when the DSN asks for
// another schema. application_name is the positive control that the
// capture reads the right connection.
func TestEveryPoolSendsPinnedSearchPath(t *testing.T) {
	t.Run("every operation", func(t *testing.T) {
		f := newFakePG(t, "f", "off", "off")
		env := map[string]string{}
		for _, op := range Operations() {
			env[op.DSNEnv()] = "postgres://u_" + string(op) + ":pw@/db?sslmode=disable&search_path=dsn_schema&host=" + f.host()
		}
		cfg, err := LoadConfig(envMap(env), Operations())
		if err != nil {
			t.Fatalf("LoadConfig: %v", err)
		}
		pools, err := Open(cfg)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		t.Cleanup(func() { _ = pools.Close() })
		for _, op := range Operations() {
			db, ok := pools.DB(op)
			if !ok {
				t.Fatalf("%s pool missing", op)
			}
			c, err := connect(t, db)
			if err != nil {
				t.Fatalf("%s connect: %v", op, err)
			}
			_ = c.Close()
			got := f.startupFor("u_" + string(op))
			if got["application_name"] != appNamePrefix+string(op) {
				t.Fatalf("%s application_name = %q", op, got["application_name"])
			}
			if got["search_path"] != "public" {
				t.Fatalf("%s search_path = %q, want public", op, got["search_path"])
			}
		}
	})

	t.Run("OpenPinned", func(t *testing.T) {
		f := newFakePG(t, "f", "off", "off")
		parsed, err := pgx.ParseConfig("postgres://u_seam:pw@/db?sslmode=disable&options=-c%20search_path%3Dopt_schema&host=" + f.host())
		if err != nil {
			t.Fatal(err)
		}
		db := OpenPinned(parsed, "eshu-api-test", 2, nil)
		t.Cleanup(func() { _ = db.Close() })
		c, err := connect(t, db)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		_ = c.Close()
		got := f.startupFor("u_seam")
		if got["application_name"] != "eshu-api-test" {
			t.Fatalf("application_name = %q", got["application_name"])
		}
		if got["search_path"] != "public" {
			t.Fatalf("search_path = %q, want public", got["search_path"])
		}
	})
}
