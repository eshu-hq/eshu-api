// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Replica safety for the stateless secrets/IAM read lane (findings
// drive PR1): the lane holds no per-request state on the Server (the
// flags, library, and readiness are written once at boot and only read
// while serving), so concurrent requests on one instance must each
// answer exactly what a lone request answers (run under -race), and
// two independent instances over the same data must answer identical
// bytes — the property a load balancer spreading one caller over two
// replicas relies on.

import (
	"fmt"
	"sync"
	"testing"
)

// secretsIAMConcurrencyTargets is a mixed set across the four list
// routes: pages, truncation, and a 400. posture-summary's concurrency
// proof is TestSecretsIAMSummaryConcurrentAndReplicaSafe.
func secretsIAMConcurrencyTargets() []string {
	var out []string
	for _, p := range secretsIAMFlippedPaths {
		out = append(out, p+"?scope_id=S&limit=10", p+"?scope_id=S&limit=1", p+"?limit=10")
	}
	return out
}

// TestSecretsIAMConcurrentRequestsMatchSerial runs 8 rounds of every
// target in parallel on one ON instance and compares each answer to
// the serial baseline.
func TestSecretsIAMConcurrentRequestsMatchSerial(t *testing.T) {
	t.Parallel()

	library := secretsIAMSeededMux(t, secretsIAMSeed())
	_, handler, _, counter := secretsIAMServer(t, library, true)
	targets := secretsIAMConcurrencyTargets()
	baseline := map[string]string{}
	for _, target := range targets {
		rec := serveSecretsIAMIdentical(handler, target, "", nil)
		baseline[target] = fmt.Sprintf("%d %s", rec.Code, rec.Body.String())
	}
	var wg sync.WaitGroup
	errs := make(chan string, 8*len(targets))
	for round := 0; round < 8; round++ {
		for _, target := range targets {
			wg.Add(1)
			go func(target string) {
				defer wg.Done()
				rec := serveSecretsIAMIdentical(handler, target, "", nil)
				if got := fmt.Sprintf("%d %s", rec.Code, rec.Body.String()); got != baseline[target] {
					errs <- fmt.Sprintf("%s: concurrent %q, serial %q", target, got, baseline[target])
				}
			}(target)
		}
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	counter.AssertZero(t, "secrets-iam concurrent serve")
}

// TestSecretsIAMTwoInstancesAnswerIdentically builds two independent
// servers, each with its own library mux and its own pool over the
// same data, and pins byte-identical answers in both Accept shapes.
func TestSecretsIAMTwoInstancesAnswerIdentically(t *testing.T) {
	t.Parallel()

	_, first, _, _ := secretsIAMServer(t, secretsIAMSeededMux(t, secretsIAMSeed()), true)
	_, second, _, _ := secretsIAMServer(t, secretsIAMSeededMux(t, secretsIAMSeed()), true)
	for _, in := range secretsIAMParityTargets() {
		for _, accept := range []string{"", EnvelopeMIME} {
			a := serveSecretsIAMIdentical(first, in.target, accept, nil)
			b := serveSecretsIAMIdentical(second, in.target, accept, nil)
			assertRepositoriesParity(t, "two-instances/"+in.name+"/accept="+accept, a, b)
		}
	}
}
