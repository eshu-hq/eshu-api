// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestOpenEmptyConfigHoldsNoPools(t *testing.T) {
	pools, err := Open(Config{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for _, op := range Operations() {
		if _, ok := pools.DB(op); ok {
			t.Fatalf("empty config must not hold a %s pool", op)
		}
		if pools.MaxConns(op) != 0 || pools.Stats(op).MaxOpenConnections != 0 {
			t.Fatalf("%s must report zero", op)
		}
	}
	if err := pools.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// TestOpenDoesNotDialUntilFirstUse proves lazy pools: zero accepts after
// Open and after a quiet period, one after the first connection.
func TestOpenDoesNotDialUntilFirstUse(t *testing.T) {
	f := newFakePG(t, "f", "off", "off")
	db := poolFor(t, f.host(), "")
	time.Sleep(150 * time.Millisecond)
	if got := f.accepts.Load(); got != 0 {
		t.Fatalf("accepts before first use = %d, want 0", got)
	}
	c, err := connect(t, db)
	if err != nil {
		t.Fatalf("first use: %v", err)
	}
	_ = c.Close()
	if got := f.accepts.Load(); got != 1 {
		t.Fatalf("accepts after first use = %d, want 1", got)
	}
}

func TestPoolsAccessorsAndSettings(t *testing.T) {
	env := map[string]string{Replay.DSNEnv(): dsnFor("r"), Replay.MaxConnsEnv(): "4"}
	cfg, err := LoadConfig(envMap(env), []Operation{Replay, Skip})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, ok := pools.DB(Skip); ok {
		t.Fatal("a missing operation must have no pool")
	}
	if _, ok := pools.DB(Replay); !ok {
		t.Fatal("replay pool missing")
	}
	if pools.MaxConns(Replay) != 4 || pools.Stats(Replay).MaxOpenConnections != 4 {
		t.Fatalf("MaxConns = %d, stats max open = %d", pools.MaxConns(Replay), pools.Stats(Replay).MaxOpenConnections)
	}
	if err := pools.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := pools.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestOpenRefusesOperationWithoutConnectionConfig(t *testing.T) {
	if _, err := Open(Config{ops: []opConfig{{op: Replay, maxConns: 2}}}); err == nil {
		t.Fatal("want an error for an operation without a connection configuration")
	}
}

func TestConnConfigForDefaultsAndOverrides(t *testing.T) {
	bare, err := pgx.ParseConfig("postgres://u:p@h/db")
	if err != nil {
		t.Fatal(err)
	}
	cc := connConfigFor(appNamePrefix+string(Reindex), bare)
	if got := cc.RuntimeParams["application_name"]; got != "eshu-api-adminwrite-reindex" {
		t.Fatalf("application_name = %q", got)
	}
	if cc.ConnectTimeout != 5*time.Second {
		t.Fatalf("ConnectTimeout = %v, want 5s", cc.ConnectTimeout)
	}
	if cc.ValidateConnect == nil {
		t.Fatal("pin missing")
	}
	if _, leaked := bare.RuntimeParams["application_name"]; leaked || bare.ConnectTimeout != 0 || bare.ValidateConnect != nil {
		t.Fatal("the parsed configuration must not be mutated")
	}

	given, err := pgx.ParseConfig("postgres://u:p@h/db?application_name=custom&connect_timeout=2")
	if err != nil {
		t.Fatal(err)
	}
	cc = connConfigFor(appNamePrefix+string(Reindex), given)
	if cc.RuntimeParams["application_name"] != "custom" || cc.ConnectTimeout != 2*time.Second {
		t.Fatalf("DSN values must win: %q %v", cc.RuntimeParams["application_name"], cc.ConnectTimeout)
	}
}

func TestConnectorExposesInnerDriver(t *testing.T) {
	parsed, err := pgx.ParseConfig("postgres://u:p@h/db")
	if err != nil {
		t.Fatal(err)
	}
	c := buildConnector(appNamePrefix+string(Replay), parsed, nil)
	if c.Driver() == nil {
		t.Fatal("connector must expose the pgx stdlib driver")
	}
}
