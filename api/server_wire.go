// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
)

// NewServer builds a Server that dispatches to coreBaseURL and gates
// /api/* behind apiKey. An empty apiKey fails closed: every /api/*
// request is denied until a key is configured. An empty or unparsable
// origin fails closed too: dispatch answers the local 503 until a valid
// origin is configured. Telemetry defaults to a log-silent registry;
// use WithTelemetry to attach a logging one.
func NewServer(coreBaseURL, apiKey string) *Server {
	return &Server{
		coreBaseURL: coreBaseURL,
		apiKey:      apiKey,
		core:        parseCoreOrigin(coreBaseURL),
		httpClient:  dispatchClient(),
		telemetry:   NewTelemetry(nil),
	}
}

// WithTelemetry attaches tel as this server's signal registry and
// returns the server for chaining. The binary wires its structured
// logger here; tests attach capturing or discard registries.
func (s *Server) WithTelemetry(tel *Telemetry) *Server {
	s.telemetry = tel
	return s
}

// WithMetricsAppender attaches fn as the GET /metrics tail: each scrape
// writes the hand-rolled series, then calls fn once with the response
// writer. Nil keeps the hand-rolled bytes only. The binary passes the
// OTEL Prometheus registry here (cmd/eshu-api/otel_boot.go), so this
// package imports no OTEL code.
func (s *Server) WithMetricsAppender(fn func(io.Writer)) *Server {
	s.metricsAppender = fn
	return s
}
