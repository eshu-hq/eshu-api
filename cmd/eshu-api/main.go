// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/telemetrycontract"

	"github.com/eshu-hq/eshu-api/internal/askwiring"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/otelsdk"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// apiKeyEnvVar is the only credential input: the shared-key bearer value
// the auth gate compares against. It travels by environment so the key
// never appears in process flags; an unset variable fails closed and
// every /api/* request 401s until the operator sets it.
const apiKeyEnvVar = "ESHU_API_KEY"

// server holds the dependencies of the dispatch surface. It answers
// health and readiness itself, gates /api/* behind configured auth
// enforcement, and serves local compute lanes. It carries no
// credential at rest and takes no core handles.

type server struct {
	apiKey string
	log    *slog.Logger
	// buildAsk builds core's Ask wiring (askwiring.BuildAsk). Overridden
	// in boot tests to count single construction across status and ask.
	buildAsk func(askwiring.AskDeps) askwiring.AskResult
}

func newServer(apiKey string, log *slog.Logger) *server {
	return &server{
		apiKey:   apiKey,
		log:      log,
		buildAsk: askwiring.BuildAsk,
	}
}

func (s *server) askBuilder() func(askwiring.AskDeps) askwiring.AskResult {
	if s.buildAsk != nil {
		return s.buildAsk
	}
	return askwiring.BuildAsk
}

// applyAuthCompute wires the local auth compute lanes (providers,
// sign-in-policy, setup-state, and G2–G7) onto srv, loads the deployment
// bootstrap mode (ESHU_AUTH_BOOTSTRAP_MODE), builds the coreserve
// library auth wiring (issue #508, see buildLibraryAuthWith), and
// appends the library's OTEL registry to GET /metrics. This form has no
// auth library pools, so no G2–G7 pool route mounts; the boot calls
// applyAuthComputeWith with the pools it opened.
func applyAuthCompute(srv *api.Server, getenv func(string) string, apiKey string, log *slog.Logger) (*libraryAuth, error) {
	return applyAuthComputeWith(srv, getenv, apiKey, nil, log)
}

func run(args []string, logOut *slog.Logger) error {
	return runWith(args, logOut, net.Listen)
}

// runWith is run with the listener constructor as a seam, so the
// real-signal test can serve on a listener it already holds.
func runWith(args []string, logOut *slog.Logger, listen func(network, address string) (net.Listener, error)) error {
	flags := flag.NewFlagSet("eshu-api", flag.ContinueOnError)
	addr := flags.String("addr", ":8080", "listen address for the dispatch surface")
	if err := flags.Parse(args); err != nil {
		return err
	}
	// The key travels by environment only, never by flag, so it stays out
	// of the process table. Empty fails closed at the auth gate.
	key := os.Getenv(apiKeyEnvVar)
	// The drain plan loads before any pool opens, so a bad value
	// refuses the boot without a pool to unwind.
	drainCfg, err := loadDrainConfig(os.Getenv)
	if err != nil {
		return err
	}
	onFlags, offFlags := api.ValidateRemovedComputeFlags(os.Getenv)
	if len(onFlags) > 0 {
		logOut.Warn("removed compute flags set to on values; remove these variables",
			"removed_flags", strings.Join(onFlags, ","))
	}
	if len(offFlags) > 0 {
		return fmt.Errorf("eshu-api: removed compute flags still set to off values: %s; these lanes are always on — remove the variables (a value of 1/true is accepted with a warning for one release)",
			strings.Join(offFlags, ", "))
	}
	if removed := pgpools.ValidateRemovedDSNs(os.Getenv); len(removed) > 0 {
		parts := make([]string, 0, len(removed))
		for _, r := range removed {
			parts = append(parts, r.Name+" (use "+r.Replacement+")")
		}
		return fmt.Errorf("eshu-api: removed per-lane Postgres variables still set: %s; the cohesive pools replace them — remove the old variables", strings.Join(parts, ", "))
	}
	b, err := newServer(key, logOut).build()
	if err != nil {
		return err
	}
	logOut.Info("eshu-api serving",
		"core_read_contracts", api.CoreReadContractsVersion,
		"admission_contracts", api.SuppressionAdmissionContractVersion,
		"addr", *addr,
	)
	ln, err := listen("tcp", *addr)
	if err != nil {
		closePools(b.closers(), drainCfg.poolClose, logOut)
		return err
	}
	return newDrainer(*addr, b.handler, b.api, b.closers(), drainCfg, logOut).serveSignals(ln)
}

// Server timeouts. ReadHeaderTimeout stays the first bound a slow
// client meets; ReadTimeout then bounds the full request read so a
// dripping body cannot hold a connection indefinitely. WriteTimeout
// clears the 30 s relay bound (api.dispatchTimeout) with room for the
// body copy, so it never cuts a relay that is still within its own
// budget — it only bounds a genuinely stuck write. IdleTimeout
// recycles idle keep-alive connections.
const (
	serverReadHeaderTimeout = 5 * time.Second
	serverReadTimeout       = 10 * time.Second
	serverWriteTimeout      = 45 * time.Second
	serverIdleTimeout       = 60 * time.Second
)

// buildServer assembles the production HTTP server: the dispatch
// chain with every connection bound set, so no slow client can hold
// a worker indefinitely.
func buildServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: serverReadHeaderTimeout,
		ReadTimeout:       serverReadTimeout,
		WriteTimeout:      serverWriteTimeout,
		IdleTimeout:       serverIdleTimeout,
	}
}

// initDefaultLogger builds the process logger on Eshu's canonical
// JSON log schema (telemetrycontract.NewLoggerWithWriter, issue #943):
// timestamp, severity_text, and message keys, the eshu-api/eshu
// service identity with component and runtime_role "api", and
// trace_id/span_id injected from the active span context. It also
// installs the logger as slog.Default so library code logging through
// the default emits the same canonical records.
func initDefaultLogger(w io.Writer) *slog.Logger {
	bootstrap, err := telemetrycontract.NewBootstrap(otelsdk.ServiceName)
	if err != nil {
		// otelsdk.ServiceName is a non-blank constant, so NewBootstrap
		// cannot fail here; a failure is a programming error.
		panic(fmt.Sprintf("eshu-api: telemetry bootstrap: %v", err))
	}
	logger := telemetrycontract.NewLoggerWithWriter(bootstrap, "api", "api", w)
	slog.SetDefault(logger)
	return logger
}

func main() {
	logger := initDefaultLogger(os.Stdout)
	if err := run(os.Args[1:], logger); err != nil {
		logger.Error("eshu-api exited", "error", err)
		os.Exit(1)
	}
}
