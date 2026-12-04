// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Replica safety for the stateless documentation read lane
// (eshu-hq/eshu-api#213–#218): the lane holds no per-request state on
// the Server, so concurrent requests on one instance must each answer
// what a lone request answers (run under -race), and two independent
// instances over the same data must answer identical bytes — the
// property a load balancer spreading one caller over two replicas
// relies on.

import (
	"fmt"
	"sync"
	"testing"
)

// TestDocumentationConcurrentRequestsMatchSerial runs 8 rounds of the
// parity set in parallel on one ON instance and compares each answer
// to the serial baseline.
func TestDocumentationConcurrentRequestsMatchSerial(t *testing.T) {
	t.Parallel()

	_, handler, _, counter := documentationServer(t, documentationMux(t, &documentationFakeDB{}), true)
	inputs := documentationParityTargets()
	baseline := map[string]string{}
	for _, in := range inputs {
		rec := serveSecretsIAMIdentical(handler, in.target, "", nil)
		baseline[in.target] = fmt.Sprintf("%d %s", rec.Code, rec.Body.String())
	}
	var wg sync.WaitGroup
	errs := make(chan string, 8*len(inputs))
	for round := 0; round < 8; round++ {
		for _, in := range inputs {
			wg.Add(1)
			go func(target string) {
				defer wg.Done()
				rec := serveSecretsIAMIdentical(handler, target, "", nil)
				if got := fmt.Sprintf("%d %s", rec.Code, rec.Body.String()); got != baseline[target] {
					errs <- fmt.Sprintf("%s: concurrent %q, serial %q", target, got, baseline[target])
				}
			}(in.target)
		}
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	counter.AssertZero(t, "documentation concurrent serve")
}

// TestDocumentationTwoInstancesAnswerIdentically builds two independent
// servers, each with its own library mux and pool over the same data,
// and pins byte-identical answers in both Accept shapes.
func TestDocumentationTwoInstancesAnswerIdentically(t *testing.T) {
	t.Parallel()

	_, first, _, _ := documentationServer(t, documentationMux(t, &documentationFakeDB{}), true)
	_, second, _, _ := documentationServer(t, documentationMux(t, &documentationFakeDB{}), true)
	for _, in := range documentationParityTargets() {
		for _, accept := range []string{"", EnvelopeMIME} {
			a := serveSecretsIAMIdentical(first, in.target, accept, nil)
			b := serveSecretsIAMIdentical(second, in.target, accept, nil)
			assertRepositoriesParity(t, "two-instances/"+in.name+"/accept="+accept, a, b)
		}
	}
}
