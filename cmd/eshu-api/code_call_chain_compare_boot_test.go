// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// compareCountingSource is a counting codeStoresSource.
type compareCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *compareCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// TestApplyCodeCallChainCompareComputeOffReadsOnlyTheFlag pins the
// dark default: with the flag off only the flag is read and the
// stores source is never called.
func TestApplyCodeCallChainCompareComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{api.CodeCallChainCompareComputeEnvVar: ""}}
	src := &compareCountingSource{}
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyCodeCallChainCompareCompute(srv, env.get, src.source, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeCallChainCompareComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	if src.calls.Load() != 0 {
		t.Errorf("OFF called source %d times, want 0", src.calls.Load())
	}
}

// TestApplyCodeCallChainCompareComputeRefusesOnSourceError pins the
// boot refusal on invalid stores configuration.
func TestApplyCodeCallChainCompareComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid graph env")
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeCallChainCompareCompute(srv, bootEnv(map[string]string{api.CodeCallChainCompareComputeEnvVar: "1"}), (&compareCountingSource{err: boom}).source, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.CodeCallChainCompareComputeEnvVar) {
		t.Fatalf("err = %v, want the source error naming the flag", err)
	}
}

// TestApplyCodeCallChainCompareComputeWithMissingStoresLogsAndBoots
// pins the half-configured lane: ON with a missing piece boots,
// logs one error naming the pieces, and never wires a handler.
func TestApplyCodeCallChainCompareComputeWithMissingStoresLogsAndBoots(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		source codeStoresSource
		want   string
	}{
		"missing verify": {(&compareCountingSource{handler: http.NewServeMux(), stores: &codeStores{}, missing: []string{"code stores graph (verify)"}}).source, "code stores graph (verify)"},
		"no source":      {nil, "no source in this build"},
		"no handler":     {(&compareCountingSource{}).source, "source returned none"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var logs bytes.Buffer
			srv := api.NewServer("http://core.invalid", "key")
			if err := applyCodeCallChainCompareCompute(srv, bootEnv(map[string]string{api.CodeCallChainCompareComputeEnvVar: "true"}), tc.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("ON = %v, want a boot", err)
			}
			if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), tc.want) {
				t.Errorf("logs = %s, want one error naming %q", logs.String(), tc.want)
			}
		})
	}
}

// TestApplyCodeCallChainCompareComputeNilLaneHandlerStaysMissing
// pins the lane-builder guard: a nil graph never mounts, and the
// applicator reports the missing lane handler instead of wiring a
// silent nil.
func TestApplyCodeCallChainCompareComputeNilLaneHandlerStaysMissing(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	srv := api.NewServer("http://core.invalid", "key")
	src := &compareCountingSource{handler: http.NewServeMux(), stores: &codeStores{}}
	if err := applyCodeCallChainCompareCompute(srv, bootEnv(map[string]string{api.CodeCallChainCompareComputeEnvVar: "1"}), src.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("ON = %v, want a boot", err)
	}
	if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), "mount returned none") {
		t.Errorf("logs = %s, want one error naming the missing lane handler", logs.String())
	}
	if src.calls.Load() != 1 {
		t.Errorf("source calls = %d, want 1", src.calls.Load())
	}
}

// TestCodeCallChainCompareLaneHandlerNilStores pins the nil guards:
// no stores or no graph never reaches a mount.
func TestCodeCallChainCompareLaneHandlerNilStores(t *testing.T) {
	t.Parallel()

	if got := codeCallChainCompareLaneHandler(nil); got != nil {
		t.Errorf("nil stores = %v, want nil", got)
	}
	if got := codeCallChainCompareLaneHandler(&codeStores{}); got != nil {
		t.Errorf("nil graph = %v, want nil", got)
	}
}
