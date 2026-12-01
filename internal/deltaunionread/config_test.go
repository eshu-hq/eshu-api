// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deltaunionread

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// secretDSN carries sentinel user, password, host, and database text that
// no rendering or error may echo.
const secretDSN = "postgres://sentuser:sentpass@senthost.invalid:5432/sentdb?sslmode=disable"

var sentinels = []string{"sentuser", "sentpass", "senthost", "sentdb"}

func envOf(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func requireNoSentinel(t *testing.T, what, text string) {
	t.Helper()
	for _, s := range sentinels {
		if strings.Contains(text, s) {
			t.Fatalf("%s leaks %q: %s", what, s, text)
		}
	}
}

func TestLoadConfigUnsetIsAbsent(t *testing.T) {
	t.Parallel()

	cfg, err := LoadConfig(envOf(nil))
	if err != nil || cfg.Configured() || cfg.MaxConns() != 0 {
		t.Fatalf("unset = (%v, configured %v, max %d), want absent", err, cfg.Configured(), cfg.MaxConns())
	}
}

func TestLoadConfigDefaultsAndCeiling(t *testing.T) {
	t.Parallel()

	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: " " + secretDSN + " "}))
	if err != nil || !cfg.Configured() || cfg.MaxConns() != DefaultMaxConns {
		t.Fatalf("default = (%v, %v, %d), want configured with %d", err, cfg.Configured(), cfg.MaxConns(), DefaultMaxConns)
	}
	if DefaultMaxConns != 3 {
		t.Fatalf("DefaultMaxConns = %d, want 3: two admission workers plus one recycle/validate headroom", DefaultMaxConns)
	}
	for _, n := range []int{MinMaxConns, 7, poolbudget.PrimaryServerMaxConnections} {
		cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN, MaxConnsEnv: strconv.Itoa(n)}))
		if err != nil || cfg.MaxConns() != n {
			t.Fatalf("max %d = (%v, %d)", n, err, cfg.MaxConns())
		}
	}
}

func TestLoadConfigRefusals(t *testing.T) {
	t.Parallel()

	for name, vars := range map[string]map[string]string{
		"max without dsn": {MaxConnsEnv: "4"},
		"unparseable dsn": {DSNEnv: "postgres://sentuser:sentpass@senthost.invalid:notaport/sentdb"},
		"below floor":     {DSNEnv: secretDSN, MaxConnsEnv: "1"},
		"above ceiling":   {DSNEnv: secretDSN, MaxConnsEnv: strconv.Itoa(poolbudget.PrimaryServerMaxConnections + 1)},
		"not an integer":  {DSNEnv: secretDSN, MaxConnsEnv: "sentuser"},
	} {
		_, err := LoadConfig(envOf(vars))
		if err == nil {
			t.Errorf("%s: want a refusal", name)
			continue
		}
		requireNoSentinel(t, name, err.Error())
		if !strings.Contains(err.Error(), "ESHU_API_DELTA_UNION_READ_") {
			t.Errorf("%s: error %q names no variable", name, err)
		}
	}
}

func TestLoadConfigNilGetenvReadsProcessEnv(t *testing.T) {
	t.Setenv(DSNEnv, "")
	t.Setenv(MaxConnsEnv, "")
	cfg, err := LoadConfig(nil)
	if err != nil || cfg.Configured() {
		t.Fatalf("nil getenv = (%v, %v), want absent", err, cfg.Configured())
	}
}

func TestConfigRendersWithoutDSN(t *testing.T) {
	t.Parallel()

	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "3"}))
	if err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		out := fmt.Sprintf(verb, cfg)
		requireNoSentinel(t, verb, out)
		if !strings.Contains(out, "max_conns=3") {
			t.Errorf("%s = %q, want the ceiling", verb, out)
		}
	}
	js, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	requireNoSentinel(t, "json", string(js))
	if string(js) != `{"configured":true,"max_conns":3}` {
		t.Errorf("json = %s", js)
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("cfg", "cfg", cfg)
	requireNoSentinel(t, "slog", buf.String())
	if !strings.Contains(buf.String(), `"max_conns":3`) || !strings.Contains(buf.String(), `"configured":true`) {
		t.Errorf("slog = %s, want configured and the ceiling", buf.String())
	}
}
