// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// Sentinels that must never reach an error text or a rendering.
const (
	sentUser = "sentineluser9f3"
	sentPass = "sentinelpass9f3"
	sentHost = "sentinelhost9f3.invalid"
	sentPort = "54329"
	sentDB   = "sentineldb9f3"
	sentMax  = "sentinelmax9f3"
	sentPath = "sentinelpath9f3"
)

var sentinels = []string{sentUser, sentPass, sentHost, sentPort, sentDB, sentMax, sentPath}

// sentinelDSN carries a search_path the pool overrides, so the redaction
// tests also prove the overridden value never leaks.
func sentinelDSN() string {
	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable&search_path=%s", sentUser, sentPass, sentHost, sentPort, sentDB, sentPath)
}

func assertClean(t *testing.T, what, text string) {
	t.Helper()
	for _, s := range sentinels {
		if strings.Contains(text, s) {
			t.Errorf("%s leaks %q: %s", what, s, text)
		}
	}
}

func TestLoaderErrorsNeverEchoValues(t *testing.T) {
	cases := map[string]map[string]string{
		"bad max":        {Replay.DSNEnv(): sentinelDSN(), Replay.MaxConnsEnv(): sentMax},
		"low max":        {Replay.DSNEnv(): sentinelDSN(), Replay.MaxConnsEnv(): "1"},
		"max without":    {Replay.MaxConnsEnv(): sentMax},
		"bad dsn":        {Replay.DSNEnv(): "postgres://" + sentUser + ":" + sentPass + "@" + sentHost + ":" + sentPort + "x/" + sentDB},
		"bad sslmode":    {Replay.DSNEnv(): sentinelDSN() + "&sslmode=" + sentPass},
		"dup identity":   {Replay.DSNEnv(): sentinelDSN(), Skip.DSNEnv(): sentinelDSN()},
		"budget overrun": {Replay.DSNEnv(): sentinelDSN(), Replay.MaxConnsEnv(): "40"},
	}
	for name, env := range cases {
		_, err := LoadConfig(envMap(env), []Operation{Replay, Skip})
		if err == nil {
			t.Errorf("%s: want an error", name)
			continue
		}
		assertClean(t, name, err.Error())
	}
	_, err := LoadConfig(nil, []Operation{Operation(sentUser)})
	if err == nil {
		t.Fatal("unknown operation must refuse")
	}
}

func TestConnectErrorTextNeverEchoesDriverText(t *testing.T) {
	cfg, err := LoadConfig(envMap(map[string]string{Replay.DSNEnv(): sentinelDSN()}), []Operation{Replay})
	if err != nil {
		t.Fatal(err)
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pools.Close() }()
	db, _ := pools.DB(Replay)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = db.Conn(ctx)
	if err == nil {
		t.Fatal("an unresolvable host must fail")
	}
	assertClean(t, "connect error", err.Error())
	if want := "adminwrite: replay writer connect failed (reason="; !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("connect error = %q", err)
	}
}

func TestRenderingsNeverEchoDSN(t *testing.T) {
	env := map[string]string{Replay.DSNEnv(): sentinelDSN(), Skip.DSNEnv(): ""}
	cfg, err := LoadConfig(envMap(env), []Operation{Replay, Skip})
	if err != nil {
		t.Fatal(err)
	}
	oc := cfg.ops[0]
	for _, v := range []any{cfg, &cfg, oc, &oc} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
			assertClean(t, verb, fmt.Sprintf(verb, v))
		}
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("json: %v", err)
		}
		assertClean(t, "json", string(raw))
		handlers := map[string]func(*bytes.Buffer) slog.Handler{
			"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
			"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
		}
		for name, mk := range handlers {
			var buf bytes.Buffer
			slog.New(mk(&buf)).Info("cfg", "v", v)
			assertClean(t, "slog "+name, buf.String())
			if !strings.Contains(buf.String(), "replay") {
				t.Errorf("slog %s output lost the operation name: %s", name, buf.String())
			}
		}
	}
	if got := fmt.Sprint(cfg); !strings.Contains(got, "replay") || !strings.Contains(got, "skip") {
		t.Fatalf("String = %q, want configured and missing operations", got)
	}
}

// TestPoolsRenderingsNeverEchoDSN proves a Pools built by Open from a DSN
// with sentinel credentials renders only operation names and ceilings under
// every formatting verb, json.Marshal, and both slog handlers.
func TestPoolsRenderingsNeverEchoDSN(t *testing.T) {
	env := map[string]string{Replay.DSNEnv(): sentinelDSN(), Skip.DSNEnv(): strings.Replace(sentinelDSN(), sentUser, sentUser+"2", 1)}
	cfg, err := LoadConfig(envMap(env), []Operation{Replay, Skip})
	if err != nil {
		t.Fatal(err)
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pools.Close() }()
	for _, v := range []any{pools, *pools} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
			got := fmt.Sprintf(verb, v)
			assertClean(t, verb, got)
			if !strings.Contains(got, "replay") || !strings.Contains(got, "skip") {
				t.Errorf("%s lost the operation names: %s", verb, got)
			}
		}
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("json: %v", err)
		}
		assertClean(t, "json", string(raw))
		handlers := map[string]func(*bytes.Buffer) slog.Handler{
			"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
			"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
		}
		for name, mk := range handlers {
			var buf bytes.Buffer
			slog.New(mk(&buf)).Info("pools", "v", v)
			assertClean(t, "slog "+name, buf.String())
			if !strings.Contains(buf.String(), "replay") || !strings.Contains(buf.String(), "max_conns") {
				t.Errorf("slog %s output lost operation or ceiling: %s", name, buf.String())
			}
		}
	}
	if got := fmt.Sprint(pools); !strings.Contains(got, "replay") || !strings.Contains(got, "skip") {
		t.Fatalf("String = %q", got)
	}
}

func TestPoolsRenderEmptyAndShape(t *testing.T) {
	empty, err := Open(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if got := empty.String(); got != "adminwrite.Pools{}" {
		t.Fatalf("empty String = %q", got)
	}
	raw, err := json.Marshal(empty)
	if err != nil || string(raw) != "{}" {
		t.Fatalf("empty json = %q, %v", raw, err)
	}
	cfg, err := LoadConfig(envMap(map[string]string{Replay.DSNEnv(): sentinelDSN(), Replay.MaxConnsEnv(): "3"}), []Operation{Replay})
	if err != nil {
		t.Fatal(err)
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pools.Close() }()
	if got, want := pools.String(), "adminwrite.Pools{replay:max_conns=3}"; got != want {
		t.Fatalf("String = %q, want %q", got, want)
	}
	if got := fmt.Sprintf("%#v", pools); got != pools.String() {
		t.Fatalf("GoString = %q", got)
	}
	raw, err = json.Marshal(pools)
	if err != nil || string(raw) != `{"replay":{"max_conns":3}}` {
		t.Fatalf("json = %q, %v", raw, err)
	}
}
