// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package askwiring

import (
	"log/slog"
	"net/http"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/status"
)

// AskDeps carries the inputs BuildAsk needs to wire POST /api/v0/ask through
// BuildAskHandler.
type AskDeps struct {
	Getenv           func(string) string
	InProcessHandler http.Handler
	APIKey           string
	Logger           *slog.Logger
}

// AskResult bundles the mounted POST /api/v0/ask handler with readiness and
// governed answer-narration posture derived from the same BuildAsk call.
type AskResult struct {
	Handler http.Handler

	adapterReady     bool
	narrationPosture func() status.AnswerNarrationStatus
}

// AdapterReady reports whether BuildAsk constructed the Ask provider adapter
// and engine for this wiring.
func (r AskResult) AdapterReady() bool {
	return r.adapterReady
}

// NarrationPosture returns the governed answer-narration posture resolver,
// directly assignable to query.CoreServeDeps.NarrationPosture.
func (r AskResult) NarrationPosture() func() status.AnswerNarrationStatus {
	return r.narrationPosture
}

// BuildAsk constructs the Ask handler for POST /api/v0/ask, derives the
// governed answer-narration posture from AdapterReady, installs that posture
// on the engine, and mounts the handler on a dedicated http.ServeMux.
func BuildAsk(deps AskDeps) AskResult {
	getenv := deps.Getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	res := BuildAskHandler(getenv, deps.InProcessHandler, deps.APIKey, logger)
	ready := res.AdapterReady()
	posture := BuildNarrationPosture(getenv, ready)
	res.SetPosture(posture)

	mux := http.NewServeMux()
	res.Handler.Mount(mux)

	return AskResult{
		Handler:          mux,
		adapterReady:     ready,
		narrationPosture: posture,
	}
}
