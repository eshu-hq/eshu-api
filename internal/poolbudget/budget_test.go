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
// standing fleet 692 (2026-12-05 ops-qa re-census), headroom 60 (10
// reserved plus a 50 floor), and one replica plus one surge pod.
func TestPrimaryLineInputs(t *testing.T) {
	t.Parallel()
	b := PrimaryLine(7)
	if b.ServerMaxConnections != 1000 || b.CoreAPIBudget != 692 || b.Headroom != 60 ||
		b.MaxReplicas != 1 || b.SurgeReplicas != 1 || b.PerReplicaMaxConns != 7 {
		t.Fatalf("PrimaryLine(7) = %+v", b)
	}
	if PrimaryReservedConnections+PrimaryFloorConnections != PrimaryHeadroom {
		t.Fatalf("headroom %d != reserved %d + floor %d", PrimaryHeadroom, PrimaryReservedConnections, PrimaryFloorConnections)
	}
}

// TestPrimaryLineEdges pins the arithmetic: 124 per replica passes at
// 1000, 125 refuses at 1002.
func TestPrimaryLineEdges(t *testing.T) {
	t.Parallel()
	pass := PrimaryLine(124)
	if err := pass.Validate(); err != nil {
		t.Fatalf("124 must pass: %v", err)
	}
	if got := pass.Total(); got != 1000 {
		t.Fatalf("PrimaryLine(124).Total() = %d, want 1000", got)
	}
	refuse := PrimaryLine(125)
	if got := refuse.Total(); got != 1002 {
		t.Fatalf("PrimaryLine(125).Total() = %d, want 1002", got)
	}
	err := refuse.Validate()
	if err == nil {
		t.Fatal("125 must refuse")
	}
	if !strings.HasPrefix(err.Error(), "poolbudget: ") {
		t.Fatalf("error prefix = %q, want poolbudget:", err)
	}
}

// TestPrimaryLineWorkedExamples pins the joint numbers the boot quotes
// under the 2026-12-05 ops-qa re-census (base 692 + 60 = 752; share
// 124 across 1 + 1 replicas, 82 across 2 + 1 replicas).
func TestPrimaryLineWorkedExamples(t *testing.T) {
	t.Parallel()
	// Adminwrite default-all (13 operations at 2 = 26, plus audit pool
	// 2 = 28) and auth library milestones (6, 8, 10, 14, 26).
	if got := PrimaryLine(26).Total(); got != 804 {
		t.Fatalf("adminwrite default-all total = %d, want 804", got)
	}
	if got := PrimaryLine(28).Total(); got != 808 {
		t.Fatalf("adminwrite default-all plus audit (28) total = %d, want 808", got)
	}
	if got := PrimaryLine(26 + 28).Total(); got != 860 {
		t.Fatalf("auth 26 plus adminwrite default-all + audit 28 total = %d, want 860", got)
	}
	if got := PrimaryLine(26 + 6).Total(); got != 816 {
		t.Fatalf("adminwrite plus auth total = %d, want 816", got)
	}
	if got := PrimaryLine(26 + 8).Total(); got != 820 {
		t.Fatalf("adminwrite plus auth with admin_read total = %d, want 820", got)
	}
	if got := PrimaryLine(26 + 10).Total(); got != 824 {
		t.Fatalf("adminwrite plus auth with session_write total = %d, want 824", got)
	}
	if got := PrimaryLine(14).Total(); got != 780 {
		t.Fatalf("auth with both identity pools total = %d, want 780", got)
	}
	if got := PrimaryLine(26).Total(); got != 804 {
		t.Fatalf("auth with all twelve pools total = %d, want 804", got)
	}
	if got := PrimaryLine(26 + 4).Total(); got != 812 {
		t.Fatalf("auth 26 plus one admin mutation lane total = %d, want 812", got)
	}
	if spare := PrimaryPerReplicaShare() - (26 + 4); spare != 94 {
		t.Fatalf("share left after auth 26 + one lane 4 = %d, want 94", spare)
	}
	// Joint boundary next to the twelve auth pools: 26 + 98 = 124 passes
	// at 1000, 26 + 99 = 125 refuses at 1002.
	if err := PrimaryLine(26 + 98).Validate(); err != nil {
		t.Fatalf("auth 26 + adminwrite 98 = 1000 must pass: %v", err)
	}
	if err := PrimaryLine(26 + 99).Validate(); err == nil {
		t.Fatal("auth 26 + adminwrite 99 = 1002 must refuse")
	}
	// A second steady replica (2 + 1 surge) cuts the share to
	// (1000 - 692 - 60) / 3 = 82, so 82 passes at 998 while all
	// thirty legacy consumers at their defaults
	// (LegacyPrimaryDefaultDemand() = 111) exceed it and refuse at 1085.
	second := PrimaryLine(LegacyPrimaryDefaultDemand())
	second.MaxReplicas = 2
	if err := second.Validate(); err == nil || second.Total() != 1085 {
		t.Fatalf("111 per replica (legacy demand) on 2 + 1 replicas = %d (%v), want 1085 refusing", second.Total(), err)
	}
	second.PerReplicaMaxConns = 82
	if err := second.Validate(); err != nil || second.Total() != 998 {
		t.Fatalf("82 per replica on 2 + 1 replicas = %d (%v), want 998 passing", second.Total(), err)
	}
	// Reader pools: delta-union alone (3 -> 758), single 2-conn reader
	// (2 -> 756), and live QA combination through findings
	// (auth 26 + delta 3 + collector 2 + package-registry 2 + findings 2
	// = 35 -> 822).
	if got := PrimaryLine(3).Total(); got != 758 {
		t.Fatalf("delta-union reader alone total = %d, want 758", got)
	}
	if got := PrimaryLine(2).Total(); got != 756 {
		t.Fatalf("single 2-conn reader total = %d, want 756", got)
	}
	if got := PrimaryLine(35).Total(); got != 822 {
		t.Fatalf("QA live through findings (35) total = %d, want 822", got)
	}
	if err := PrimaryLine(35).Validate(); err != nil {
		t.Fatalf("QA live through findings (35) must pass: %v", err)
	}
	// Prefix sums through the last twelve primary-line consumers:
	// eleven (49 -> 850), twelve through findings (51 -> 854), thirteen
	// through package registry (53 -> 858), fourteen through content
	// (55 -> 862), fifteen through semantic search (57 -> 866), sixteen
	// through work-item evidence (59 -> 870), seventeen through service
	// catalog (61 -> 874), eighteen through manifest (63 -> 878),
	// nineteen through correlations (65 -> 882), twenty through incident
	// (67 -> 886), twenty-one through codeowners (69 -> 890), and all
	// twenty-two through compare (71 -> 894, spare 53).
	if got := PrimaryLine(49).Total(); got != 850 {
		t.Fatalf("all eleven defaults total = %d, want 850", got)
	}
	if got := PrimaryLine(51).Total(); got != 854 {
		t.Fatalf("twelve defaults through findings total = %d, want 854", got)
	}
	if got := PrimaryLine(53).Total(); got != 858 {
		t.Fatalf("thirteen defaults through package registry total = %d, want 858", got)
	}
	if got := PrimaryLine(55).Total(); got != 862 {
		t.Fatalf("fourteen defaults through content total = %d, want 862", got)
	}
	if got := PrimaryLine(57).Total(); got != 866 {
		t.Fatalf("fifteen defaults through semantic search total = %d, want 866", got)
	}
	if got := PrimaryLine(59).Total(); got != 870 {
		t.Fatalf("sixteen defaults through work-item evidence total = %d, want 870", got)
	}
	if got := PrimaryLine(61).Total(); got != 874 {
		t.Fatalf("seventeen defaults through service catalog total = %d, want 874", got)
	}
	if ManifestReadDefaultMaxConns != 2 {
		t.Fatalf("ManifestReadDefaultMaxConns = %d, want 2", ManifestReadDefaultMaxConns)
	}
	if got := PrimaryLine(63).Total(); got != 878 {
		t.Fatalf("eighteen defaults through manifest total = %d, want 878", got)
	}
	if CorrelationsReadDefaultMaxConns != 2 {
		t.Fatalf("CorrelationsReadDefaultMaxConns = %d, want 2", CorrelationsReadDefaultMaxConns)
	}
	if got := PrimaryLine(65).Total(); got != 882 {
		t.Fatalf("nineteen defaults through correlations total = %d, want 882", got)
	}
	if IncidentReadDefaultMaxConns != 2 {
		t.Fatalf("IncidentReadDefaultMaxConns = %d, want 2", IncidentReadDefaultMaxConns)
	}
	if got := PrimaryLine(67).Total(); got != 886 {
		t.Fatalf("twenty defaults through incident total = %d, want 886", got)
	}
	if CodeownersReadConns != 2 {
		t.Fatalf("CodeownersReadConns = %d, want 2", CodeownersReadConns)
	}
	if got := PrimaryLine(69).Total(); got != 890 {
		t.Fatalf("twenty-one defaults through codeowners total = %d, want 890", got)
	}
	if CompareReadConns != 2 {
		t.Fatalf("CompareReadConns = %d, want 2", CompareReadConns)
	}
	if got := PrimaryLine(71).Total(); got != 894 {
		t.Fatalf("twenty-two defaults through compare total = %d, want 894", got)
	}
	if ServicesReadConns != 2 {
		t.Fatalf("ServicesReadConns = %d, want 2", ServicesReadConns)
	}
	if got := PrimaryLine(73).Total(); got != 898 {
		t.Fatalf("twenty-three defaults through services total = %d, want 898", got)
	}
	if CloudReadDefaultMaxConns != 2 {
		t.Fatalf("CloudReadDefaultMaxConns = %d, want 2", CloudReadDefaultMaxConns)
	}
	if got := PrimaryLine(75).Total(); got != 902 {
		t.Fatalf("twenty-four defaults through cloud total = %d, want 902", got)
	}
	if EvidenceReadDefaultMaxConns != 2 {
		t.Fatalf("EvidenceReadDefaultMaxConns = %d, want 2", EvidenceReadDefaultMaxConns)
	}
	if got := PrimaryLine(77).Total(); got != 906 {
		t.Fatalf("twenty-five defaults through evidence total = %d, want 906", got)
	}
	if InfraReadDefaultMaxConns != 2 {
		t.Fatalf("InfraReadDefaultMaxConns = %d, want 2", InfraReadDefaultMaxConns)
	}
	if got := PrimaryLine(79).Total(); got != 910 {
		t.Fatalf("twenty-six defaults through infra total = %d, want 910", got)
	}
	if ReplatformingReadConns != 2 {
		t.Fatalf("ReplatformingReadConns = %d, want 2", ReplatformingReadConns)
	}
	if got := PrimaryLine(81).Total(); got != 914 {
		t.Fatalf("twenty-seven defaults through replatforming total = %d, want 914", got)
	}
	if CicdReadConns != 2 {
		t.Fatalf("CicdReadConns = %d, want 2", CicdReadConns)
	}
	if got := PrimaryLine(83).Total(); got != 918 {
		t.Fatalf("twenty-eight defaults through cicd total = %d, want 918", got)
	}
	if FreshnessReadConns != 2 {
		t.Fatalf("FreshnessReadConns = %d, want 2", FreshnessReadConns)
	}
	if got := PrimaryLine(87).Total(); got != 926 {
		t.Fatalf("twenty-nine defaults through freshness total = %d, want 926", got)
	}
	if EntityReadConns != 2 {
		t.Fatalf("EntityReadConns = %d, want 2", EntityReadConns)
	}
	if got := LegacyPrimaryDefaultDemand(); got != 111 {
		t.Fatalf("LegacyPrimaryDefaultDemand() = %d, want 111", got)
	}
	if got := PrimaryLine(111).Total(); got != 974 {
		t.Fatalf("all thirty defaults through entity total = %d, want 974", got)
	}
	if err := PrimaryLine(LegacyPrimaryDefaultDemand()).Validate(); err != nil {
		t.Fatalf("all thirty legacy defaults (%d) must fit 124 share: %v", LegacyPrimaryDefaultDemand(), err)
	}
	if spare := PrimaryPerReplicaShare() - LegacyPrimaryDefaultDemand(); spare != 13 {
		t.Fatalf("share left after all thirty legacy defaults = %d, want 13", spare)
	}
}

// TestPrimaryPerReplicaShare pins the share every primary-line pool
// family splits: (1000 - 692 - 60) / (1 + 1) = 124 per replica. The
// share passes and one more connection refuses.
func TestPrimaryPerReplicaShare(t *testing.T) {
	t.Parallel()
	share := PrimaryPerReplicaShare()
	if share != 124 {
		t.Fatalf("PrimaryPerReplicaShare() = %d, want 124", share)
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
