// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// loginDSN is an unreachable DSN for user at host with password pw. Open
// never dials, so the host is never contacted.
func loginDSN(user, host, pw string) string {
	return "postgres://" + user + ":" + pw + "@" + host + ":1/eshu?sslmode=disable"
}

// TestCollectorFailuresAcknowledgeLaneRefusesSharedLogin pins the boot
// refusal when two logins collapse to one identity. The identity is the
// parsed user plus the role runtime parameter, so a differing host or
// password does not make a second login: a shared identity would let one
// operation's grants reach another's pool, and the audit login must stay
// separate from the writer it records for. Each case refuses the boot with
// the adminwrite error, opens no pool, records no closer, and echoes no
// password. The error text is asserted literally: only the allowlisted boot
// files import internal/adminwrite, so the env names are spelled out too.
func TestCollectorFailuresAcknowledgeLaneRefusesSharedLogin(t *testing.T) {
	t.Parallel()

	const (
		ackName    = "collector_failures_acknowledge"
		retireName = "workflow_retire_unclaimed"
	)
	cases := []struct {
		name  string
		vars  map[string]string
		flags []string
		want  []string
	}{
		{
			name: "retire and ack writers differ only by password",
			vars: map[string]string{
				retireWriterDSNEnv: loginDSN("shared_writer", "127.0.0.1", "pw-retire-secret"),
				ackWriterDSNEnv:    loginDSN("shared_writer", "127.0.0.1", "pw-ack-secret"),
				retireAuditDSNEnv:  loginDSN("audit_role", "127.0.0.1", "pw-audit-secret"),
			},
			flags: []string{ackFlag, retireFlag},
			want:  []string{"operations", retireName, ackName, "share a login identity"},
		},
		{
			name: "retire and ack writers differ only by host",
			vars: map[string]string{
				retireWriterDSNEnv: loginDSN("shared_writer", "127.0.0.1", "pw-secret"),
				ackWriterDSNEnv:    loginDSN("shared_writer", "localhost", "pw-secret"),
				retireAuditDSNEnv:  loginDSN("audit_role", "127.0.0.1", "pw-audit-secret"),
			},
			flags: []string{ackFlag, retireFlag},
			want:  []string{"operations", retireName, ackName, "share a login identity"},
		},
		{
			name: "audit login shares the ack writer login",
			vars: map[string]string{
				ackWriterDSNEnv:   loginDSN("shared_login", "127.0.0.1", "pw-ack-secret"),
				retireAuditDSNEnv: loginDSN("shared_login", "127.0.0.1", "pw-audit-secret"),
			},
			flags: []string{ackFlag},
			want:  []string{"operation", ackName, "and the audit pool share a login identity"},
		},
		{
			name: "audit login shares the ack writer login beside retire",
			vars: map[string]string{
				retireWriterDSNEnv: loginDSN("retire_role", "127.0.0.1", "pw-retire-secret"),
				ackWriterDSNEnv:    loginDSN("shared_login", "127.0.0.1", "pw-ack-secret"),
				retireAuditDSNEnv:  loginDSN("shared_login", "localhost", "pw-audit-secret"),
			},
			flags: []string{ackFlag, retireFlag},
			want:  []string{"operation", ackName, "and the audit pool share a login identity"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			getenv := func(k string) string {
				for _, f := range tc.flags {
					if k == f {
						return "true"
					}
				}
				return tc.vars[k]
			}
			srv := api.NewServer(core.URL, "key")
			rt := passingRuntime(t, srv, getenv)
			err := applyAdminMutationLanes(srv, getenv, adminMutationWirers, rt.deps(), rt.log)
			if err == nil {
				t.Fatal("boot error = nil, want a login identity refusal")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Fatalf("boot error = %q, want it to contain %q", err, w)
				}
			}
			for _, secret := range tc.vars {
				if pw := secret[strings.Index(secret, ":pw")+1 : strings.Index(secret, "@")]; strings.Contains(err.Error(), pw) {
					t.Fatalf("boot error = %q echoes a DSN password", err)
				}
			}
			if rt.pools != nil || rt.b.adminMutation != nil || len(closerNames(rt.b)) != 0 {
				t.Fatalf("refused boot left pools=%v closers=%v, want nothing opened", rt.pools, closerNames(rt.b))
			}
		})
	}
}
