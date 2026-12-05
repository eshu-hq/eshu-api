// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// openAuthWritePools builds the auth library pools. It is a variable so
// the boot-unwind test can observe the pools it built; production never
// reassigns it.
var openAuthWritePools = authwrite.Open

// adminWritePerReplica is the adminwrite pool demand openAuthPools adds to
// the primary line when it checks the auth pools alone: zero. The admin
// mutation lanes open their own pools in admin_mutation_pools.go and
// budget-check them there, jointly with the auth pools, through
// validatePrimaryLine(authPerReplicaConns(...), cfg.PerReplicaConns()). At
// the defaults one enabled lane reserves 4 per replica (a writer pool of 2
// plus the shared audit pool of 2) and no enabled lane reserves 0, so the
// joint line is 26 + 4 = 30 of the 124 share with one lane on and all
// twelve auth pools configured.
const adminWritePerReplica = 0

// openAuthPools loads and opens the twelve auth library pools: session,
// audit, admin_read, session_write, identity_login, identity_write,
// admin_write, provider_write, provider_read, provider_probe, saml_login,
// and oauth_login (issue #512, auth-G2 L0b; issue #556, auth-G3 L0b;
// issue #568, auth-G4 L0b; issue #579, auth-G5 L0b; issue #592, auth-G6
// and auth-G7 L0b). The library auth step mounts the auth-G2 reads on
// session and audit when both are configured (issue #514,
// cmd/eshu-api/auth_g2_boot.go), the auth-G3 admin reads on admin_read
// (issue #557), the auth-G4 session and token lifecycle routes on
// session_write (issue #569), the auth-G5a local credential routes on
// identity_login (issue #581), and the auth-G5b identity lifecycle and
// first-run routes on identity_write (issue #582). No route uses the six
// G6/G7 pools on this build; the auth-G6a, G6b, G6c, G6d, G7a, and G7b L1
// leaves mount the admin identity writes, provider config writes, reads,
// and probes, and the SAML and OAuth logins on them.
//
//   - Flag off (the default): reads only the compute flag and returns
//     nil.
//   - Flag on with ESHU_LOCAL_AUTH on and any auth library DSN set:
//     refuses, naming the variables and never a value. The N3 credential
//     front and the library pools are two auth paths and never run
//     together.
//   - Otherwise: loads the config (an unset DSN leaves that pool absent),
//     validates the joint primary-line budget, and opens the configured
//     pools lazily (no dial). It logs one info line, and returns nil
//     when no pool is configured.
func openAuthPools(getenv func(string) string, log *slog.Logger) (*authwrite.Pools, error) {
	if !api.AuthComputeEnabled(getenv) {
		return nil, nil
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if localAuthEnabled(getenv) {
		var set []string
		for _, p := range authwrite.All() {
			if strings.TrimSpace(getenv(p.DSNEnv())) != "" {
				set = append(set, p.DSNEnv())
			}
		}
		if len(set) > 0 {
			return nil, fmt.Errorf("eshu-api: %s on: %s cannot be combined with %s; unset one of them",
				api.AuthComputeEnvVar, localAuthEnvVar, strings.Join(set, ", "))
		}
	}
	cfg, err := authwrite.LoadConfig(getenv)
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	authPerReplica := cfg.PerReplicaConns()
	if err := validatePrimaryLine(authPerReplica, adminWritePerReplica); err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	// Info: this line reports the pool config only. Flag on without both
	// G2 DSNs is not a healthy state after auth-G2 L1 (#514): the three G2
	// reads answer the local 503, and the library step logs that WARN once
	// (cmd/eshu-api/auth_g2_boot.go, warnAuthG2Unmounted).
	log.Info("auth library pools configured",
		"flag", api.AuthComputeEnvVar,
		"configured", authwrite.Names(cfg.Configured()),
		"absent", authwrite.Names(cfg.Absent()),
		"per_replica_conns", authPerReplica,
		"primary_line_total", poolbudget.PrimaryLine(poolbudget.SaturatingAdd(authPerReplica, adminWritePerReplica)).Total(),
	)
	if len(cfg.Configured()) == 0 {
		return nil, nil
	}
	pools, err := openAuthWritePools(cfg)
	if err != nil {
		return nil, fmt.Errorf("eshu-api: %s on: %w", api.AuthComputeEnvVar, err)
	}
	return pools, nil
}

// validatePrimaryLine checks the summed per-replica demand of every
// primary-line pool family (the configured auth library pools, all twelve
// counted when set, and the adminwrite writer pools) against the live
// primary line, whose per-replica share is
// poolbudget.PrimaryPerReplicaShare (124). At the defaults the twelve auth
// pools take 26 of it; each enabled admin mutation lane adds its own
// pools (4 at the defaults for the first lane, 30 of 124 jointly, and at
// most 98 next to the twelve auth pools), checked where the lane opens
// them (admin_mutation_pools.go). Zero demand opens nothing and passes.
func validatePrimaryLine(authPerReplica, adminWritePerReplica int) error {
	total := poolbudget.SaturatingAdd(authPerReplica, adminWritePerReplica)
	if total == 0 {
		return nil
	}
	if err := poolbudget.PrimaryLine(total).Validate(); err != nil {
		return fmt.Errorf("primary-line pool budget (auth %d + adminwrite %d per replica, share %d): %w",
			authPerReplica, adminWritePerReplica, poolbudget.PrimaryPerReplicaShare(), err)
	}
	return nil
}
