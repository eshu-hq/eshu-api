// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight

import (
	"encoding/json"
	"net/netip"
	"testing"
)

// TestCoveredSplitsAcrossExcepts pins the recursive cover: neither
// except alone contains the want, but its two halves do, so covered
// must split. Removing one half must flip the answer.
func TestCoveredSplitsAcrossExcepts(t *testing.T) {
	t.Parallel()
	want := canon(netip.MustParsePrefix("10.0.0.0/8"))
	lo := canon(netip.MustParsePrefix("10.0.0.0/9"))
	hi := canon(netip.MustParsePrefix("10.128.0.0/9"))
	if !covered(want, []canonPrefix{lo, hi}) {
		t.Fatal("two half-excepts must cover the whole want after a split")
	}
	if covered(want, []canonPrefix{lo}) {
		t.Fatal("one half-except must not cover the whole want")
	}
	quarters := []canonPrefix{
		canon(netip.MustParsePrefix("10.0.0.0/10")),
		canon(netip.MustParsePrefix("10.64.0.0/10")),
		canon(netip.MustParsePrefix("10.128.0.0/10")),
		canon(netip.MustParsePrefix("10.192.0.0/10")),
	}
	if !covered(want, quarters) {
		t.Fatal("four quarter-excepts must cover after two splits")
	}
	if covered(want, quarters[:3]) {
		t.Fatal("three quarters must not cover")
	}
	// A disjoint except never splits.
	if covered(want, []canonPrefix{canon(netip.MustParsePrefix("192.168.0.0/16"))}) {
		t.Fatal("a disjoint except covers nothing")
	}
	// The full-length guard: a /128 want no except contains fails.
	host := canon(netip.MustParsePrefix("10.0.0.1/32"))
	if covered(host, []canonPrefix{canon(netip.MustParsePrefix("10.0.0.2/32"))}) {
		t.Fatal("a neighboring host except must not cover")
	}
	loChild, hiChild := want.split()
	if loChild != lo || hiChild != hi {
		t.Fatalf("split = (%v, %v), want the two halves", loChild, hiChild)
	}
}

// TestEgressDecidersUndecidedShapes pins the maybe branches the
// render-level matrix cannot reach without malformed peers.
func TestEgressDecidersUndecidedShapes(t *testing.T) {
	t.Parallel()
	if got := onePeer(json.RawMessage(`{"endpointSlice":{}}`)); got != maybe {
		t.Errorf("unknown peer key = %v, want maybe", got)
	}
	if got := onePeer(json.RawMessage(`not json`)); got != maybe {
		t.Errorf("malformed peer = %v, want maybe", got)
	}
	if got := onePeer(json.RawMessage(`{"ipBlock":42}`)); got != maybe {
		t.Errorf("malformed ipBlock = %v, want maybe", got)
	}
	if got := onePeer(json.RawMessage(`{}`)); got != no {
		t.Errorf("empty peer = %v, want permissive", got)
	}
	if got := onePeer(json.RawMessage(`{"podSelector":{}}`)); got != yes {
		t.Errorf("podSelector peer = %v, want restrictive", got)
	}
	bad := json.RawMessage("42")
	obj := &object{Spec: bad}
	if got := policyRestrictive(obj); got != maybe {
		t.Errorf("undecodable spec = %v, want maybe", got)
	}
	specRaw, err := json.Marshal(map[string]any{"egress": json.RawMessage(`[{"to":[{"ipBlock":{"cidr":"0.0.0.0/0","except":["10.0.0.0/9","10.128.0.0/9","172.16.0.0/12","192.168.0.0/16","127.0.0.0/8","100.64.0.0/10","169.254.0.0/16"]}}]}]`)})
	if err != nil {
		t.Fatal(err)
	}
	obj2 := &object{Spec: specRaw}
	if got := policyRestrictive(obj2); got != yes {
		t.Errorf("split-carved allow-all = %v, want restrictive", got)
	}
	var nilTo *[]json.RawMessage
	if got := peerRestrictive(nilTo); got != no {
		t.Errorf("absent to list = %v, want permissive", got)
	}
}
