// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package searchread

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

func TestLoadConfigAbsentAndDefaults(t *testing.T) {
	cfg, err := LoadConfig(func(string) string { return "" })
	if err != nil {
		t.Fatalf("LoadConfig empty: %v", err)
	}
	if cfg.Configured() {
		t.Fatalf("Configured() = true; want false")
	}
	if cfg.MaxConns() != 0 {
		t.Fatalf("MaxConns() = %d; want 0", cfg.MaxConns())
	}

	dsn := "postgres://search_user:search_pw@db.example:5432/eshu?sslmode=disable"
	cfg, err = LoadConfig(func(k string) string {
		if k == DSNEnv {
			return "  " + dsn + "  "
		}
		return ""
	})
	if err != nil {
		t.Fatalf("LoadConfig valid DSN: %v", err)
	}
	if !cfg.Configured() {
		t.Fatalf("Configured() = false; want true")
	}
	if cfg.MaxConns() != DefaultMaxConns {
		t.Fatalf("MaxConns() = %d; want %d", cfg.MaxConns(), DefaultMaxConns)
	}
}

func TestLoadConfigValidationAndRedaction(t *testing.T) {
	secretHost := "sentinel-search-host.invalid"
	secretUser := "sentinel_search_user"
	secretPass := "sentinel-search-secret-99"
	secretDB := "sentinel_search_db"
	secretDSN := fmt.Sprintf("postgres://%s:%s@%s:5432/%s", secretUser, secretPass, secretHost, secretDB)

	cases := []struct {
		name string
		env  map[string]string
	}{
		{
			name: "max_conns without dsn",
			env:  map[string]string{MaxConnsEnv: "4"},
		},
		{
			name: "unparseable dsn",
			env:  map[string]string{DSNEnv: "postgres://" + secretUser + ":" + secretPass + "@" + secretHost + ":badport/" + secretDB},
		},
		{
			name: "max_conns below min",
			env:  map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "1"},
		},
		{
			name: "max_conns above server max",
			env:  map[string]string{DSNEnv: secretDSN, MaxConnsEnv: fmt.Sprintf("%d", poolbudget.PrimaryServerMaxConnections+1)},
		},
		{
			name: "max_conns non integer",
			env:  map[string]string{DSNEnv: secretDSN, MaxConnsEnv: "two"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadConfig(func(k string) string { return tc.env[k] })
			if err == nil {
				t.Fatalf("LoadConfig succeeded; want error")
			}
			msg := err.Error()
			for _, tok := range []string{secretHost, secretUser, secretPass, secretDB, "badport"} {
				if strings.Contains(msg, tok) {
					t.Fatalf("error %q leaked token %q", msg, tok)
				}
			}
		})
	}

	cfg, err := LoadConfig(func(k string) string {
		switch k {
		case DSNEnv:
			return secretDSN
		case MaxConnsEnv:
			return "4"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatalf("LoadConfig valid: %v", err)
	}
	if cfg.MaxConns() != 4 {
		t.Fatalf("MaxConns() = %d; want 4", cfg.MaxConns())
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	logger.Info("searchread config", "cfg", cfg)
	rawJSON, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	renderings := []string{
		cfg.String(),
		cfg.GoString(),
		fmt.Sprintf("%v %+v %#v", cfg, cfg, cfg),
		string(rawJSON),
		logBuf.String(),
	}
	for _, r := range renderings {
		for _, tok := range []string{secretHost, secretUser, secretPass, secretDB} {
			if strings.Contains(r, tok) {
				t.Fatalf("rendering %q leaked token %q", r, tok)
			}
		}
	}
}
