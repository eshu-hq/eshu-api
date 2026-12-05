// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package searchread

import (
	"context"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestOpenValidatesConfigAndHook(t *testing.T) {
	if _, err := Open(Config{}, OpenOptions{}); err == nil {
		t.Fatalf("Open(unconfigured) succeeded; want error")
	}

	cfg, err := LoadConfig(func(k string) string {
		if k == DSNEnv {
			return "postgres://sentinel_u:sentinel_pw@127.0.0.1:1/sentinel_db?sslmode=disable&connect_timeout=1"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	if _, err := Open(cfg, OpenOptions{
		Connector: func(driver.Connector) driver.Connector { return nil },
	}); err == nil {
		t.Fatalf("Open(nil Connector) succeeded; want error")
	}

	var reasons []string
	db, err := Open(cfg, OpenOptions{
		OnConnectFailure: func(reason string) {
			reasons = append(reasons, reason)
		},
	})
	if err != nil {
		t.Fatalf("Open(valid) failed lazily: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	pingErr := db.PingContext(ctx)
	if pingErr == nil {
		t.Fatalf("PingContext against closed port succeeded; want redacted ConnectError")
	}
	var ce *ConnectError
	if !errors.As(pingErr, &ce) {
		t.Fatalf("PingContext error = %T (%v); want *ConnectError", pingErr, pingErr)
	}
	if ce.Reason() == "" {
		t.Fatalf("ConnectError.Reason() is empty")
	}
	if len(reasons) == 0 || reasons[0] != ce.Reason() {
		t.Fatalf("OnConnectFailure recorded %v; want reason %q", reasons, ce.Reason())
	}
	for _, tok := range []string{"sentinel_u", "sentinel_pw", "sentinel_db", "127.0.0.1"} {
		if strings.Contains(ce.Error(), tok) {
			t.Fatalf("ConnectError.Error() = %q leaked %q", ce.Error(), tok)
		}
	}
	if ce.Unwrap() == nil {
		t.Fatalf("ConnectError.Unwrap() is nil")
	}
}

func TestConnectReasonsNotEmpty(t *testing.T) {
	reasons := ConnectReasons()
	if len(reasons) == 0 {
		t.Fatalf("ConnectReasons() is empty")
	}
}
