// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codecontentread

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

// secretDSN carries sentinel user, password, host, and database
// text that no rendering or error may echo.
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

func TestPoolConstants(t *testing.T) {
	t.Parallel()
	if DSNEnv != "ESHU_API_CODE_CONTENT_READ_DSN" || MaxConnsEnv != "ESHU_API_CODE_CONTENT_READ_MAX_CONNS" {
		t.Errorf("env names = %q / %q", DSNEnv, MaxConnsEnv)
	}
	if PoolName != "code_content_read" || DefaultMaxConns != 2 || MinMaxConns != 2 {
		t.Errorf("pool = %q default %d min %d, want code_content_read/2/2 (census Decision 8 floor)", PoolName, DefaultMaxConns, MinMaxConns)
	}
	if readSpanName != "code-content read" {
		t.Errorf("span name = %q, want code-content read (never the code-flow label)", readSpanName)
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
		"max not integer": {DSNEnv: secretDSN, MaxConnsEnv: "two"},
		"max below floor": {DSNEnv: secretDSN, MaxConnsEnv: "1"},
		"max too large":   {DSNEnv: secretDSN, MaxConnsEnv: strconv.Itoa(poolbudget.PrimaryServerMaxConnections + 1)},
	} {
		_, err := LoadConfig(envOf(vars))
		if err == nil {
			t.Errorf("%s: err = nil, want a refusal", name)
			continue
		}
		requireNoSentinel(t, name, err.Error())
	}
}

func TestLoadConfigNilGetenv(t *testing.T) {
	t.Setenv(DSNEnv, "")
	t.Setenv(MaxConnsEnv, "")
	cfg, err := LoadConfig(nil)
	if err != nil || cfg.Configured() {
		t.Fatalf("nil getenv = (%v, %v), want absent", err, cfg.Configured())
	}
}

func TestConfigRenderingsRedactTheDSN(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfig(envOf(map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "3"}))
	if err != nil {
		t.Fatal(err)
	}
	requireNoSentinel(t, "String", cfg.String())
	requireNoSentinel(t, "GoString", fmt.Sprintf("%#v", cfg))
	requireNoSentinel(t, "Sprintf", fmt.Sprintf("%v %s", cfg, cfg))
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	requireNoSentinel(t, "JSON", string(raw))
	if string(raw) != `{"configured":true,"max_conns":3}` {
		t.Errorf("JSON = %s", raw)
	}
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("cfg", "cfg", cfg)
	requireNoSentinel(t, "slog", buf.String())
}
