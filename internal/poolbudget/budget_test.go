// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package poolbudget

import (
	"math"
	"strings"
	"testing"
)

func TestBudget_AcceptsFittingBudget(t *testing.T) {
	t.Parallel()
	b := Budget{
		ServerMaxConnections: 100,
		CoreAPIBudget:        20,
		Headroom:             10,
		MaxReplicas:          3,
		SurgeReplicas:        1,
		PerReplicaMaxConns:   17,
	}
	if err := b.Validate(); err != nil {
		t.Fatalf("fitting budget must validate: %v", err)
	}
	// 17*(3+1) + 20 + 10 = 98 <= 100.
	if got := b.Total(); got != 98 {
		t.Fatalf("Total = %d, want 98", got)
	}
}

func TestBudget_RejectsPerPodGuess(t *testing.T) {
	t.Parallel()
	b := Budget{
		ServerMaxConnections: 100,
		CoreAPIBudget:        20,
		Headroom:             10,
		MaxReplicas:          3,
		SurgeReplicas:        1,
		PerReplicaMaxConns:   25,
	}
	// 25*4 + 20 + 10 = 130 > 100: a per-pod guess without the
	// multiplier math must fail closed.
	if err := b.Validate(); err == nil {
		t.Fatal("overflowing budget must fail validation")
	}
}

func TestBudget_WorkedExampleAtOpsQAScale(t *testing.T) {
	t.Parallel()
	// Mirrors the worked arithmetic the PR body carries: ops-qa runs
	// eshu-api at replicas=1 with a 25% surge and no HPA, so the
	// steady-state multiplier is 1 and the surge adds one pod.
	b := Budget{
		ServerMaxConnections: 100,
		CoreAPIBudget:        40,
		Headroom:             10,
		MaxReplicas:          1,
		SurgeReplicas:        1,
		PerReplicaMaxConns:   10,
	}
	if err := b.Validate(); err != nil {
		t.Fatalf("ops-qa scale budget must validate: %v", err)
	}
	if got := b.Total(); got != 70 {
		t.Fatalf("Total = %d, want 70", got)
	}
}

func TestBudget_ZeroServerFailsClosed(t *testing.T) {
	t.Parallel()
	b := Budget{PerReplicaMaxConns: 5, MaxReplicas: 1}
	if err := b.Validate(); err == nil {
		t.Fatal("unknown server max_connections must fail closed")
	}
}

func TestBudget_NegativeReplicaCountRejected(t *testing.T) {
	t.Parallel()
	b := Budget{ServerMaxConnections: 100, MaxReplicas: -1, PerReplicaMaxConns: 5}
	if err := b.Validate(); err == nil {
		t.Fatal("negative replica counts must fail validation")
	}
}

func TestBudget_NegativeSharedBudgetRejected(t *testing.T) {
	t.Parallel()
	// Refs eshu-hq/eshu-api#447 review: a negative shared-budget
	// entry (typo or misconfig) shrinks Total and could let an
	// overflowing fleet pass validation, voiding the Formula
	// guarantee.
	for _, b := range []Budget{
		{ServerMaxConnections: 100, CoreAPIBudget: -5, Headroom: 10, MaxReplicas: 1, PerReplicaMaxConns: 5},
		{ServerMaxConnections: 100, CoreAPIBudget: 40, Headroom: -10, MaxReplicas: 1, PerReplicaMaxConns: 5},
	} {
		if err := b.Validate(); err == nil {
			t.Fatalf("negative shared budget must fail validation: %+v", b)
		}
	}
}

func TestBudget_NonPositivePerReplicaRejected(t *testing.T) {
	t.Parallel()
	b := Budget{ServerMaxConnections: 100, MaxReplicas: 1, PerReplicaMaxConns: 0}
	if err := b.Validate(); err == nil {
		t.Fatal("non-positive per-replica ceiling must fail validation")
	}
}

func TestReplicaBudget_ValidatedIndependently(t *testing.T) {
	t.Parallel()
	// The replica gets its own budget line: read-list traffic plus
	// headroom must fit the replica max_connections on its own.
	b := Budget{
		ServerMaxConnections: 100,
		MaxReplicas:          3,
		SurgeReplicas:        1,
		PerReplicaMaxConns:   20,
	}
	if err := b.Validate(); err != nil {
		t.Fatalf("replica budget must validate independently: %v", err)
	}
	if got := b.Total(); got != 80 {
		t.Fatalf("Total = %d, want 80", got)
	}
}

func TestBudget_ReplicaAndPrimaryUseSameFormula(t *testing.T) {
	t.Parallel()
	formula := "PerReplicaMaxConns x (MaxReplicas + SurgeReplicas) + CoreAPIBudget + Headroom <= ServerMaxConnections"
	b := Budget{
		ServerMaxConnections: 200,
		CoreAPIBudget:        60,
		Headroom:             20,
		MaxReplicas:          5,
		SurgeReplicas:        2,
		PerReplicaMaxConns:   17,
	}
	// 17*7 + 60 + 20 = 199 <= 200.
	if err := b.Validate(); err != nil {
		t.Fatalf("%s: %v", formula, err)
	}
	if !strings.Contains(b.Formula(), "MaxReplicas") {
		t.Fatalf("budget must publish its formula, got %q", b.Formula())
	}
}

// TestPrimaryLineInputs pins the live primary line: server 1000, the
// standing fleet 873, headroom 60 (10 reserved plus a 50 floor), and
// one replica plus one surge pod.
func TestPrimaryLineInputs(t *testing.T) {
	t.Parallel()
	b := PrimaryLine(7)
	if b.ServerMaxConnections != 1000 || b.CoreAPIBudget != 873 || b.Headroom != 60 ||
		b.MaxReplicas != 1 || b.SurgeReplicas != 1 || b.PerReplicaMaxConns != 7 {
		t.Fatalf("PrimaryLine(7) = %+v", b)
	}
	if PrimaryReservedConnections+PrimaryFloorConnections != PrimaryHeadroom {
		t.Fatalf("headroom %d != reserved %d + floor %d", PrimaryHeadroom, PrimaryReservedConnections, PrimaryFloorConnections)
	}
}

// TestPrimaryLineEdges pins the arithmetic: 33 per replica passes at
// 999, 34 refuses at 1001.
func TestPrimaryLineEdges(t *testing.T) {
	t.Parallel()
	pass := PrimaryLine(33)
	if err := pass.Validate(); err != nil {
		t.Fatalf("33 must pass: %v", err)
	}
	if got := pass.Total(); got != 999 {
		t.Fatalf("PrimaryLine(33).Total() = %d, want 999", got)
	}
	refuse := PrimaryLine(34)
	if got := refuse.Total(); got != 1001 {
		t.Fatalf("PrimaryLine(34).Total() = %d, want 1001", got)
	}
	err := refuse.Validate()
	if err == nil {
		t.Fatal("34 must refuse")
	}
	if !strings.HasPrefix(err.Error(), "poolbudget: ") {
		t.Fatalf("error prefix = %q, want poolbudget:", err)
	}
}

// TestPrimaryLineWorkedExamples pins the joint numbers the boot quotes:
// the adminwrite default-all demand (11 operations at 2) is 977, and
// adding the auth library pools (4 + 2) is 989.
func TestPrimaryLineWorkedExamples(t *testing.T) {
	t.Parallel()
	if got := PrimaryLine(22).Total(); got != 977 {
		t.Fatalf("adminwrite default-all total = %d, want 977", got)
	}
	if got := PrimaryLine(22 + 6).Total(); got != 989 {
		t.Fatalf("adminwrite plus auth total = %d, want 989", got)
	}
	// G3 L0b (eshu-hq/eshu-api#556): the auth admin_read pool (2) takes
	// the auth library demand from 6 to 8.
	if got := PrimaryLine(22 + 8).Total(); got != 993 {
		t.Fatalf("adminwrite plus auth with admin_read total = %d, want 993", got)
	}
	// G4 L0b (eshu-hq/eshu-api#568): the auth session_write pool (2)
	// takes the auth library demand from 8 to 10. With a 22-connection
	// adminwrite reservation that is 32 of the 33-per-replica share.
	if got := PrimaryLine(22 + 10).Total(); got != 997 {
		t.Fatalf("adminwrite plus auth with session_write total = %d, want 997", got)
	}
	if spare := PrimaryPerReplicaShare() - (22 + 10); spare != 1 {
		t.Fatalf("share left after adminwrite 22 + auth 10 = %d, want 1", spare)
	}
	// G5 L0b (eshu-hq/eshu-api#579): the auth identity_login and
	// identity_write pools (2 each) take the auth library demand from 10
	// to 14. One enabled admin mutation lane reserves 4 (a writer pool of
	// 2 plus the shared audit pool of 2), so the joint line is 18 of 33.
	// The admin mutation pools may now reserve at most 19 next to the auth
	// pools, so the 22-connection reservation no longer fits.
	if got := PrimaryLine(14).Total(); got != 961 {
		t.Fatalf("auth with both identity pools total = %d, want 961", got)
	}
	if got := PrimaryLine(14 + 4).Total(); got != 969 {
		t.Fatalf("auth 14 plus one admin mutation lane total = %d, want 969", got)
	}
	if spare := PrimaryPerReplicaShare() - (14 + 4); spare != 15 {
		t.Fatalf("share left after auth 14 + one lane 4 = %d, want 15", spare)
	}
	if err := PrimaryLine(14 + 19).Validate(); err != nil {
		t.Fatalf("auth 14 + adminwrite 19 = 999 must pass: %v", err)
	}
	if err := PrimaryLine(14 + 22).Validate(); err == nil {
		t.Fatal("auth 14 + adminwrite 22 = 1005 must refuse")
	}
	// A second steady replica (2 + 1 surge) cuts the share to
	// (1000 - 873 - 60) / 3 = 22; the 18 above still fits it.
	second := PrimaryLine(18)
	second.MaxReplicas = 2
	if err := second.Validate(); err != nil || second.Total() != 987 {
		t.Fatalf("18 per replica on 2 + 1 replicas = %d (%v), want 987 passing", second.Total(), err)
	}
	second.PerReplicaMaxConns = 23
	if err := second.Validate(); err == nil {
		t.Fatal("23 per replica on 2 + 1 replicas = 1002 must refuse")
	}
	// G6/G7 L0b (eshu-hq/eshu-api#592): the auth admin_write,
	// provider_write, provider_read, provider_probe, saml_login, and
	// oauth_login pools (2 each) take the auth library demand from 14 to
	// 26. One enabled admin mutation lane's 4 makes the joint line 30 of
	// 33, and the admin mutation pools may now reserve at most 7 next to
	// the twelve auth pools.
	if got := PrimaryLine(26).Total(); got != 985 {
		t.Fatalf("auth with all twelve pools total = %d, want 985", got)
	}
	if got := PrimaryLine(26 + 4).Total(); got != 993 {
		t.Fatalf("auth 26 plus one admin mutation lane total = %d, want 993", got)
	}
	if spare := PrimaryPerReplicaShare() - (26 + 4); spare != 3 {
		t.Fatalf("share left after auth 26 + one lane 4 = %d, want 3", spare)
	}
	if err := PrimaryLine(26 + 7).Validate(); err != nil {
		t.Fatalf("auth 26 + adminwrite 7 = 999 must pass: %v", err)
	}
	if err := PrimaryLine(26 + 8).Validate(); err == nil {
		t.Fatal("auth 26 + adminwrite 8 = 1001 must refuse")
	}
	// A second steady replica (2 + 1 surge) cuts the share to 22, which
	// the twelve auth pools alone (26) no longer fit: once
	// PrimaryMaxReplicas is 2, the boot refuses all twelve DSNs set at the
	// defaults, before any admin mutation lane. 22 is the most they could
	// take.
	twelve := PrimaryLine(26)
	twelve.MaxReplicas = 2
	if err := twelve.Validate(); err == nil || twelve.Total() != 1011 {
		t.Fatalf("26 per replica on 2 + 1 replicas = %d (%v), want 1011 refusing", twelve.Total(), err)
	}
	twelve.PerReplicaMaxConns = 22
	if err := twelve.Validate(); err != nil || twelve.Total() != 999 {
		t.Fatalf("22 per replica on 2 + 1 replicas = %d (%v), want 999 passing", twelve.Total(), err)
	}
	// Delta-union L0b (eshu-hq/eshu-api#169): the dedicated delta-union
	// reader pool (default 3) joins the primary line. Alone it is 939;
	// with the census-#322 defaults (auth 10 + adminwrite 10 + reader 2)
	// it is 25 of 33 (983, spare 8); with the twelve-auth worst case and
	// one admin mutation lane (26 + 4) it is 33 of 33 (999, spare 0);
	// adding the failureread pool (2) on top is 35 and refuses. The
	// delta source validates the prefix without the reader term and the
	// collector source validates the full sum.
	if got := PrimaryLine(3).Total(); got != 939 {
		t.Fatalf("delta-union reader alone total = %d, want 939", got)
	}
	if got := PrimaryLine(22 + 3).Total(); got != 983 {
		t.Fatalf("census defaults plus delta total = %d, want 983", got)
	}
	if spare := PrimaryPerReplicaShare() - (22 + 3); spare != 8 {
		t.Fatalf("share left after 22 + delta 3 = %d, want 8", spare)
	}
	if err := PrimaryLine(26 + 4 + 3).Validate(); err != nil {
		t.Fatalf("auth 26 + adminwrite 4 + delta 3 = 999 must pass: %v", err)
	}
	if spare := PrimaryPerReplicaShare() - (26 + 4 + 3); spare != 0 {
		t.Fatalf("share left after 26 + 4 + delta 3 = %d, want 0", spare)
	}
	if err := PrimaryLine(26 + 4 + 3 + 2).Validate(); err == nil {
		t.Fatal("auth 26 + adminwrite 4 + delta 3 + failureread 2 = 1003 must refuse")
	}
	// Impact L5 head (epic eshu-hq/eshu-api#69): the impact reader
	// pool (default 2) joins as the ninth primary-line consumer.
	// The eight sibling defaults (26 + 4 + 3 + 2 + 2 + 2 + 2 + 2 =
	// 43) already refuse; with the impact reader the full default
	// set is 45 of 33 (1023), twelve over. This step leaves out
	// the code-content reader; the findings step below adds it.
	if got := PrimaryLine(45).Total(); got != 1023 {
		t.Fatalf("all nine defaults total = %d, want 1023", got)
	}
	if err := PrimaryLine(43 + 2).Validate(); err == nil {
		t.Fatal("eight defaults 43 + impact reader 2 = 1023 must refuse")
	}
	if spare := PrimaryPerReplicaShare() - 45; spare != -12 {
		t.Fatalf("share left after all nine defaults = %d, want -12", spare)
	}
	// The impact reader alone totals 937 (2 per replica x 2
	// replicas + 873 + 60); a boot reduced to fit the share
	// (31 siblings + impact 2 = 33) passes at 999.
	if got := PrimaryLine(2).Total(); got != 937 {
		t.Fatalf("impact reader alone total = %d, want 937", got)
	}
	if err := PrimaryLine(31 + 2).Validate(); err != nil {
		t.Fatalf("reduced siblings 31 + impact 2 = 999 must pass: %v", err)
	}
	// Repositories L0 (epic eshu-hq/eshu-api#69 repositories wave):
	// the repositories reader pool (default 2) joins as the tenth
	// primary-line consumer. The nine sibling defaults (45) already
	// refuse; with the repositories reader the full default set is
	// 47 of 33 (1027), fourteen over. This step leaves out the
	// code-content reader too.
	if got := PrimaryLine(47).Total(); got != 1027 {
		t.Fatalf("all ten defaults total = %d, want 1027", got)
	}
	if err := PrimaryLine(45 + 2).Validate(); err == nil {
		t.Fatal("nine defaults 45 + repositories reader 2 = 1027 must refuse")
	}
	if spare := PrimaryPerReplicaShare() - 47; spare != -14 {
		t.Fatalf("share left after all ten defaults = %d, want -14", spare)
	}
	// The repositories reader alone totals 937 (2 per replica x 2
	// replicas + 873 + 60); a boot reduced to fit the share
	// (31 siblings + repositories 2 = 33) passes at 999.
	if err := PrimaryLine(31 + 2).Validate(); err != nil {
		t.Fatalf("reduced siblings 31 + repositories 2 = 999 must pass: %v", err)
	}
	// Findings drive PR1 (epic eshu-hq/eshu-api#69): the findings
	// reader pool (default 2) joins as the twelfth primary-line term,
	// after the repositories reader and the code-content reader the
	// ten-consumer count above leaves out. With every sibling at its
	// default the eleven-term sum is 49 (1031); the findings reader
	// makes it 51 of 33 (1035), eighteen over. The findings source
	// validates this twelve-term prefix; the package-registry and
	// content steps below add the last two terms.
	if got := PrimaryLine(49).Total(); got != 1031 {
		t.Fatalf("all eleven defaults total = %d, want 1031", got)
	}
	if got := PrimaryLine(51).Total(); got != 1035 {
		t.Fatalf("twelve defaults through findings total = %d, want 1035", got)
	}
	if err := PrimaryLine(49 + 2).Validate(); err == nil {
		t.Fatal("eleven defaults 49 + findings reader 2 = 1035 must refuse")
	}
	if spare := PrimaryPerReplicaShare() - 51; spare != -18 {
		t.Fatalf("share left after twelve defaults through findings = %d, want -18", spare)
	}
	// A boot reduced to fit the share (31 siblings + findings 2 =
	// 33) passes at 999.
	if err := PrimaryLine(31 + 2).Validate(); err != nil {
		t.Fatalf("reduced siblings 31 + findings 2 = 999 must pass: %v", err)
	}
	// Package registry vehicle (epic eshu-hq/eshu-api#69, #248-#254):
	// the package-registry reader pool (default 2) joins as the
	// thirteenth primary-line term, after the findings reader. The
	// thirteen-term default sum is 53 of 33 (1039), twenty over. The
	// package-registry source validates this thirteen-term prefix; the
	// content step below adds the last term.
	if got := PrimaryLine(53).Total(); got != 1039 {
		t.Fatalf("thirteen defaults through package registry total = %d, want 1039", got)
	}
	if err := PrimaryLine(51 + 2).Validate(); err == nil {
		t.Fatal("twelve defaults 51 + package registry reader 2 = 1039 must refuse")
	}
	if spare := PrimaryPerReplicaShare() - 53; spare != -20 {
		t.Fatalf("share left after thirteen defaults through package registry = %d, want -20", spare)
	}
	// A boot reduced to fit the share (31 siblings + package registry
	// 2 = 33) passes at 999; one connection more refuses.
	if err := PrimaryLine(31 + 2).Validate(); err != nil {
		t.Fatalf("reduced siblings 31 + package registry 2 = 999 must pass: %v", err)
	}
	if err := PrimaryLine(31 + 2 + 1).Validate(); err == nil {
		t.Fatal("reduced siblings 31 + package registry 2 + 1 must refuse")
	}
	// Content section (epic eshu-hq/eshu-api#69, #400-#406): the
	// content reader pool (default 2, minimum 2) joins as the
	// fourteenth and last primary-line consumer, after the
	// package-registry reader. The thirteen sibling defaults (53)
	// already refuse; with the content reader the full default set is
	// 55 of 33 (1043), twenty-two over. The content source validates
	// the full fourteen-term sum as the last opener; the
	// package-registry source's thirteen-term check becomes a prefix.
	if got := PrimaryLine(55).Total(); got != 1043 {
		t.Fatalf("all fourteen defaults total = %d, want 1043", got)
	}
	if err := PrimaryLine(53 + 2).Validate(); err == nil {
		t.Fatal("thirteen defaults 53 + content reader 2 = 1043 must refuse")
	}
	if spare := PrimaryPerReplicaShare() - 55; spare != -22 {
		t.Fatalf("share left after all fourteen defaults = %d, want -22", spare)
	}
	if spare := PrimaryPerReplicaShare() - PrimaryDefaultDemand(); spare != -22 {
		t.Fatalf("share left after the documented default demand = %d, want -22", spare)
	}
	// The content reader alone totals 937 (2 per replica x 2
	// replicas + 873 + 60); a boot reduced to fit the share
	// (31 siblings + content 2 = 33) passes at 999, and one
	// connection more refuses.
	if err := PrimaryLine(31 + 2).Validate(); err != nil {
		t.Fatalf("reduced siblings 31 + content 2 = 999 must pass: %v", err)
	}
	if err := PrimaryLine(31 + 2 + 1).Validate(); err == nil {
		t.Fatal("reduced siblings 31 + content 2 + 1 must refuse")
	}
}

// TestPrimaryPerReplicaShare pins the share every primary-line pool
// family splits: (1000 - 873 - 60) / (1 + 1) = 33 per replica. The
// share passes and one more connection refuses.
func TestPrimaryPerReplicaShare(t *testing.T) {
	t.Parallel()
	share := PrimaryPerReplicaShare()
	if share != 33 {
		t.Fatalf("PrimaryPerReplicaShare() = %d, want 33", share)
	}
	if err := PrimaryLine(share).Validate(); err != nil {
		t.Fatalf("the share must pass: %v", err)
	}
	if err := PrimaryLine(share + 1).Validate(); err == nil {
		t.Fatal("one connection over the share must refuse")
	}
}

// TestSaturatingArithmeticNeverWraps pins the overflow guard behind
// Total: terms that wrap a naive int sum or product clamp to MaxInt.
func TestSaturatingArithmeticNeverWraps(t *testing.T) {
	t.Parallel()
	if got := SaturatingAdd(2, 3); got != 5 {
		t.Fatalf("SaturatingAdd(2,3) = %d", got)
	}
	if got := SaturatingAdd(math.MaxInt, 1); got != math.MaxInt {
		t.Fatalf("SaturatingAdd(MaxInt,1) = %d, want MaxInt", got)
	}
	if got := SaturatingAdd(math.MaxInt/2+1, math.MaxInt/2+1); got != math.MaxInt {
		t.Fatalf("half+half = %d, want MaxInt", got)
	}
	if got := SaturatingAdd(math.MinInt, -1); got != math.MinInt {
		t.Fatalf("SaturatingAdd(MinInt,-1) = %d, want MinInt", got)
	}
	if got := SaturatingMul(7, 6); got != 42 {
		t.Fatalf("SaturatingMul(7,6) = %d", got)
	}
	if got := SaturatingMul(math.MaxInt, 2); got != math.MaxInt {
		t.Fatalf("SaturatingMul(MaxInt,2) = %d, want MaxInt", got)
	}
	if got := SaturatingMul(math.MaxInt/2+1, 2); got != math.MaxInt {
		t.Fatalf("SaturatingMul(half+1,2) = %d, want MaxInt", got)
	}
	if got := SaturatingMul(0, math.MaxInt); got != 0 {
		t.Fatalf("SaturatingMul(0,MaxInt) = %d, want 0", got)
	}
}

// TestTotalAndValidateRefuseHugePerReplica proves a per-replica ceiling
// whose product with the replica count wraps still refuses.
func TestTotalAndValidateRefuseHugePerReplica(t *testing.T) {
	t.Parallel()
	for _, n := range []int{math.MaxInt, math.MaxInt - 1, math.MaxInt/2 + 1, math.MaxInt / 2} {
		b := PrimaryLine(n)
		if got := b.Total(); got <= b.ServerMaxConnections {
			t.Fatalf("PrimaryLine(%d).Total() = %d wrapped under the server ceiling", n, got)
		}
		if err := b.Validate(); err == nil {
			t.Fatalf("PrimaryLine(%d) must refuse", n)
		}
	}
	b := Budget{ServerMaxConnections: 10, PerReplicaMaxConns: 1, MaxReplicas: math.MaxInt, SurgeReplicas: 1}
	if err := b.Validate(); err == nil {
		t.Fatal("replica sum that wraps must refuse")
	}
	b = Budget{ServerMaxConnections: 10, PerReplicaMaxConns: 2, MaxReplicas: math.MaxInt / 2, SurgeReplicas: 1}
	if err := b.Validate(); err == nil {
		t.Fatal("per-replica x replicas that wraps must refuse")
	}
}
