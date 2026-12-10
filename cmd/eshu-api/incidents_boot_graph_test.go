// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/incidentread"
)

const incidentBootGraphTestDSN = "postgres://eshu_api_incident_read:pw@db.example:5432/eshu?sslmode=disable&target_session_attrs=read-write"

type incidentGraphHarness struct {
	openCalls atomic.Int32
	muxCalls  atomic.Int32
	graph     coreserve.GraphQuery
}

func (h *incidentGraphHarness) wire(t *testing.T, b *boot, env map[string]string, graph *graphReadRuntime) (http.Handler, []string, string, error) {
	t.Helper()
	srv := api.NewServer("key")
	b.api = srv
	log, buf := bootLog()
	deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: bootEnv(env), APIKey: "key", Graph: graph, Log: log}
	rt := newIncidentReaderRuntime(deps)
	stubDB := newCorrStubDB(t, 2)
	rt.open = func(incidentread.Config, incidentread.OpenOptions) (*sql.DB, error) {
		h.openCalls.Add(1)
		return stubDB, nil
	}
	rt.probe = func(context.Context, *sql.DB) (incidentread.Report, error) {
		return incidentread.Report{Verdict: incidentread.VerdictCompatible}, nil
	}
	rt.buildMux = func(cfg incidentMuxConfig) (http.Handler, error) {
		h.muxCalls.Add(1)
		h.graph = cfg.graph
		return http.NotFoundHandler(), nil
	}
	handler, missing, err := rt.wire()
	return handler, missing, buf.String(), err
}

func incidentGraphEnv(extra map[string]string) map[string]string {
	vars := map[string]string{
		api.IncidentComputeEnvVar: "1",
		incidentread.DSNEnv:       incidentBootGraphTestDSN,
	}
	for k, v := range extra {
		vars[k] = v
	}
	return vars
}

func TestIncidentBootRefusesBadGraphBeforePoolOpens(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	cases := map[string]func(*boot, map[string]string) *graphReadRuntime{
		"invalid config": func(b *boot, env map[string]string) *graphReadRuntime {
			return newGraphReadRuntime(b, bootEnv(env))
		},
		"open failure": func(b *boot, env map[string]string) *graphReadRuntime {
			rt := newGraphReadRuntime(b, bootEnv(env))
			rt.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, boom }
			return rt
		},
	}
	for name, graph := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := &boot{}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			extra := graphEnv(nil)
			if name == "invalid config" {
				extra[graphread.EnvURI] = ":::bogus:::"
			}
			env := incidentGraphEnv(extra)
			var h incidentGraphHarness
			_, _, _, err := h.wire(t, b, env, graph(b, env))
			if err == nil || !strings.Contains(err.Error(), api.IncidentComputeEnvVar) {
				t.Fatalf("err = %v, want refusal naming %s", err, api.IncidentComputeEnvVar)
			}
			if name == "open failure" && !errors.Is(err, boom) {
				t.Fatalf("err = %v, want wrapped %v", err, boom)
			}
			if h.openCalls.Load() != 0 || h.muxCalls.Load() != 0 {
				t.Fatalf("open=%d mux=%d, want 0/0 (graph refusal before pool open)", h.openCalls.Load(), h.muxCalls.Load())
			}
		})
	}
}

func TestIncidentBootAbsentGraphPassesUntypedNilAndLogsWarn(t *testing.T) {
	t.Parallel()
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	env := incidentGraphEnv(nil)
	rt := newGraphReadRuntime(b, bootEnv(env))
	var h incidentGraphHarness
	handler, missing, logs, err := h.wire(t, b, env, rt)
	if err != nil || len(missing) != 0 || handler == nil {
		t.Fatalf("wire = (%v, %v, %v), want non-nil handler and no missing/error", handler, missing, err)
	}
	if h.graph != nil {
		t.Fatalf("mux graph = %#v, want untyped nil", h.graph)
	}
	if !strings.Contains(logs, "incident graph reads are unconfigured") {
		t.Fatalf("logs = %q, want unconfigured graph warning", logs)
	}
}

func TestIncidentBootConfiguredGraphPassesIncidentSpanRunner(t *testing.T) {
	t.Parallel()
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	env := incidentGraphEnv(graphEnv(nil))
	rt := newGraphReadRuntime(b, bootEnv(env))
	var h incidentGraphHarness
	handler, missing, _, err := h.wire(t, b, env, rt)
	if err != nil || len(missing) != 0 || handler == nil {
		t.Fatalf("wire = (%v, %v, %v), want non-nil handler and no missing/error", handler, missing, err)
	}
	runner, ok := h.graph.(*graphread.QueryRunner)
	if !ok || runner == nil {
		t.Fatalf("mux graph = %#v, want non-nil *graphread.QueryRunner", h.graph)
	}
	if got := countClosersNamed(b, graphReadPoolCloser); got != 1 {
		t.Fatalf("%s closers = %d, want 1", graphReadPoolCloser, got)
	}
}
