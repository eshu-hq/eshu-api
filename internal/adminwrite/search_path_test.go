// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"maps"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestConnConfigForPinsSearchPath proves the connection configuration
// every pool is built from carries exactly one search_path parameter,
// public, whatever the DSN says. pgx keeps DSN keys as written and the
// server folds parameter names, so a differently cased key must not
// survive beside the forced one. The parsed configuration is never
// mutated.
func TestConnConfigForPinsSearchPath(t *testing.T) {
	cases := map[string]struct {
		dsn         string
		wantOptions string // options the copy must keep; "" means absent
	}{
		"bare":            {dsn: "postgres://u:p@h/db"},
		"dsn value":       {dsn: "postgres://u:p@h/db?search_path=other_schema"},
		"dsn upper":       {dsn: "postgres://u:p@h/db?SEARCH_PATH=other_schema"},
		"dsn mixed":       {dsn: "postgres://u:p@h/db?Search_Path=other_schema"},
		"dsn every case":  {dsn: "postgres://u:p@h/db?search_path=a&SEARCH_PATH=b&Search_Path=c"},
		"dsn option":      {dsn: "postgres://u:p@h/db?options=-c%20search_path%3Dother_schema", wantOptions: "-c search_path=other_schema"},
		"dsn option case": {dsn: "postgres://u:p@h/db?options=-c%20SEARCH_PATH%3Dother_schema", wantOptions: "-c SEARCH_PATH=other_schema"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			parsed, err := pgx.ParseConfig(tc.dsn)
			if err != nil {
				t.Fatal(err)
			}
			before := maps.Clone(parsed.RuntimeParams)
			cc := connConfigFor(appNamePrefix+string(Replay), parsed)
			assertOnePublicSearchPath(t, "connection config", cc.RuntimeParams)
			if !maps.Equal(parsed.RuntimeParams, before) {
				t.Fatalf("the parsed configuration changed: %v, want %v", parsed.RuntimeParams, before)
			}
			if got := cc.RuntimeParams["options"]; got != tc.wantOptions {
				t.Fatalf("options = %q, want %q passed through", got, tc.wantOptions)
			}
			if got := cc.RuntimeParams["application_name"]; got != appNamePrefix+string(Replay) {
				t.Fatalf("application_name = %q, want the default", got)
			}
		})
	}
}

// assertOnePublicSearchPath fails, naming label, unless params holds exactly one key that
// folds to search_path and that key is the lowercase one, set to public.
func assertOnePublicSearchPath(t *testing.T, label string, params map[string]string) {
	t.Helper()
	var keys []string
	for k := range params {
		if strings.EqualFold(k, "search_path") {
			keys = append(keys, k)
		}
	}
	if len(keys) != 1 || params["search_path"] != "public" {
		sort.Strings(keys)
		t.Fatalf("%s: search_path keys = %v (search_path = %q), want exactly [search_path] = public", label, keys, params["search_path"])
	}
}

// TestEveryPoolSendsPinnedSearchPath proves, on the wire, that every
// operation's pool and a pool opened directly through OpenPinned send
// search_path=public in the startup message even when the DSN asks for
// another schema under any key case. It checks the whole startup
// parameter map, so a second, differently cased key fails it.
// application_name is the positive control that the capture reads the
// right connection.
func TestEveryPoolSendsPinnedSearchPath(t *testing.T) {
	t.Run("every operation", func(t *testing.T) {
		f := newFakePG(t, "f", "off", "off")
		env := map[string]string{}
		for _, op := range Operations() {
			env[op.DSNEnv()] = "postgres://u_" + string(op) + ":pw@/db?sslmode=disable&search_path=dsn_schema&SEARCH_PATH=dsn_upper&Search_Path=dsn_mixed&host=" + f.host()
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
			assertOnePublicSearchPath(t, string(op), got)
		}
	})

	t.Run("OpenPinned", func(t *testing.T) {
		f := newFakePG(t, "f", "off", "off")
		parsed, err := pgx.ParseConfig("postgres://u_seam:pw@/db?sslmode=disable&options=-c%20search_path%3Dopt_schema&SEARCH_PATH=dsn_upper&Search_Path=dsn_mixed&host=" + f.host())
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
		assertOnePublicSearchPath(t, "OpenPinned", got)
	})
}
