// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authwrite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// Sentinels that must never reach an error text or a rendering.
const (
	sentUser = "sentineluser7c1"
	sentPass = "sentinelpass7c1"
	sentHost = "sentinelhost7c1.invalid"
	sentPort = "54327"
	sentDB   = "sentineldb7c1"
	sentMax  = "sentinelmax7c1"
)

var sentinels = []string{sentUser, sentPass, sentHost, sentPort, sentDB, sentMax}

func sentinelDSN(userSuffix string) string {
	return fmt.Sprintf("postgres://%s%s:%s@%s:%s/%s?sslmode=disable", sentUser, userSuffix, sentPass, sentHost, sentPort, sentDB)
}

func assertClean(t *testing.T, what, text string) {
	t.Helper()
	for _, s := range sentinels {
		if strings.Contains(text, s) {
			t.Errorf("%s leaks %q: %s", what, s, text)
		}
	}
}

func slogOutputs(v any) map[string]string {
	out := map[string]string{}
	for name, mk := range map[string]func(*bytes.Buffer) slog.Handler{
		"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
		"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
	} {
		var buf bytes.Buffer
		slog.New(mk(&buf)).Info("v", "v", v)
		out[name] = buf.String()
	}
	return out
}

func TestLoaderErrorsNeverEchoValues(t *testing.T) {
	cases := map[string]map[string]string{
		"bad max":        {SessionDSNEnv: sentinelDSN(""), SessionMaxConnsEnv: sentMax},
		"low max":        {SessionDSNEnv: sentinelDSN(""), SessionMaxConnsEnv: "1"},
		"max without":    {AuditMaxConnsEnv: sentMax},
		"bad dsn":        {SessionDSNEnv: "postgres://" + sentUser + ":" + sentPass + "@" + sentHost + ":" + sentPort + "x/" + sentDB},
		"bad sslmode":    {AuditDSNEnv: sentinelDSN("") + "&sslmode=" + sentPass},
		"dup identity":   {SessionDSNEnv: sentinelDSN(""), AuditDSNEnv: sentinelDSN("")},
		"budget overrun": {SessionDSNEnv: sentinelDSN(""), SessionMaxConnsEnv: "130"},
	}
	for name, env := range cases {
		_, err := LoadConfig(envMap(env))
		if err == nil {
			t.Errorf("%s: want an error", name)
			continue
		}
		assertClean(t, name, err.Error())
		assertClean(t, name+" %+v", fmt.Sprintf("%+v", err))
	}
}

func TestConfigRenderingsNeverEchoDSN(t *testing.T) {
	cfg, err := LoadConfig(envMap(map[string]string{SessionDSNEnv: sentinelDSN("")}))
	if err != nil {
		t.Fatal(err)
	}
	pc := cfg.entries[0]
	for _, v := range []any{cfg, &cfg, pc, &pc} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
			assertClean(t, verb, fmt.Sprintf(verb, v))
		}
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("json: %v", err)
		}
		assertClean(t, "json", string(raw))
		for name, out := range slogOutputs(v) {
			assertClean(t, "slog "+name, out)
			if !strings.Contains(out, "session") {
				t.Errorf("slog %s output lost the pool name: %s", name, out)
			}
		}
	}
	if got := fmt.Sprint(cfg); !strings.Contains(got, "session") || !strings.Contains(got, "audit") {
		t.Fatalf("String = %q, want configured and absent pools", got)
	}
}

func TestPoolsRenderingsNeverEchoDSN(t *testing.T) {
	cfg, err := LoadConfig(envMap(map[string]string{SessionDSNEnv: sentinelDSN(""), AuditDSNEnv: sentinelDSN("2")}))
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
			if !strings.Contains(got, "session") || !strings.Contains(got, "audit") {
				t.Errorf("%s lost the pool names: %s", verb, got)
			}
		}
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("json: %v", err)
		}
		assertClean(t, "json", string(raw))
		for name, out := range slogOutputs(v) {
			assertClean(t, "slog "+name, out)
			if !strings.Contains(out, "session") || !strings.Contains(out, "max_conns") {
				t.Errorf("slog %s output lost pool or ceiling: %s", name, out)
			}
		}
	}
	if got, want := pools.String(), "authwrite.Pools{session:max_conns=4 audit:max_conns=2}"; got != want {
		t.Fatalf("String = %q, want %q", got, want)
	}
	raw, err := json.Marshal(pools)
	if err != nil || string(raw) != `{"audit":{"max_conns":2},"session":{"max_conns":4}}` {
		t.Fatalf("json = %q, %v", raw, err)
	}
}

func TestConnectErrorTextNeverEchoesDriverText(t *testing.T) {
	cfg, err := LoadConfig(envMap(map[string]string{AuditDSNEnv: sentinelDSN("")}))
	if err != nil {
		t.Fatal(err)
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pools.Close() }()
	db, _ := pools.DB(Audit)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = db.Conn(ctx)
	if err == nil {
		t.Fatal("an unresolvable host must fail")
	}
	assertClean(t, "connect error", err.Error())
	if want := "authwrite: audit pool connect failed (reason="; !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("connect error = %q", err)
	}
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Pool() != Audit {
		t.Fatalf("ConnectError = %+v", ce)
	}
}
