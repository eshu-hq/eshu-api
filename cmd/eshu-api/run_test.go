// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"strings"
	"testing"
)

// TestRunListenFailureReturnsError pins the serve path end to end: with a
// valid core origin, run logs the startup line with the contract versions
// and the listen address, then returns the listener error from the real
// http.Server listen. The log must never carry the API key.
//
// The listen fails on an unbindable port number rather than on a held
// port: holding a port means binding 127.0.0.1:0 first, and that autobind
// returns EADDRINUSE whenever TIME_WAIT sockets from concurrent test runs
// occupy the whole ephemeral range (eshu-hq/eshu-api#498). An invalid port
// fails inside the same net.Listen call without claiming any host port.
func TestRunListenFailureReturnsError(t *testing.T) {
	// Not parallel: t.Setenv pins the credential environment.
	t.Setenv(apiKeyEnvVar, "test-shared-key")

	const addr = "127.0.0.1:99999"
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	runErr := run([]string{"--addr", addr}, logger)
	var opErr *net.OpError
	if !errors.As(runErr, &opErr) || opErr.Op != "listen" {
		t.Fatalf("run() error = %v, want the listener's *net.OpError (Op listen) for %s", runErr, addr)
	}

	var record map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(logs.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("decode startup log line %q: %v", line, err)
		}
		if entry["msg"] == "eshu-api serving" {
			record = entry
		}
	}
	if record == nil || record["addr"] != addr {
		t.Errorf("startup logs = %s, want the serving line for %s", logs.String(), addr)
	}
	if record["core_read_contracts"] != "v0" || record["admission_contracts"] != "v0" {
		t.Errorf("startup log contracts = %v, want the pinned v0 versions", record)
	}
	if strings.Contains(logs.String(), "test-shared-key") {
		t.Errorf("startup log leaks the API key: %s", logs.String())
	}
}
