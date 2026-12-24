// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight

import (
	"encoding/json"
	"net/netip"
	"strings"
)

// egressDSNs are the outbound-facing DSNs (eshu-hq/eshu-api#619).
// Since #889 the provider-probe and OAuth login lanes ride the one
// cohesive auth writer pool, so that pool's DSN carries the sole
// egress_policy row on the dest side.
var egressDSNs = []string{envAuthWriteDSN}

// checkEgressPolicy (g): a set auth writer DSN on dest needs at least one
// egress-governing NetworkPolicy selecting the dest workload, and every
// such policy must be restrictive. An unset DSN passes: nothing dials out.
// A DSN the render cannot decide passes nothing: it is UNKNOWN. Policies
// are additive-allow in Kubernetes, so one permissive policy fails the row
// even beside restrictive ones, and one undecided policy holds the row at
// UNKNOWN when none is permissive.
func (r *Render) checkEgressPolicy(d side) []Row {
	rows := make([]Row, 0, len(egressDSNs))
	for _, name := range egressDSNs {
		b := r.lookup(d, name)
		switch b.set() {
		case no:
			rows = append(rows, row(CheckEgressPolicy, name, d, b, Pass, "no_dsn"))
		case maybe:
			rows = append(rows, row(CheckEgressPolicy, name, d, b, Unknown, "presence_unknown"))
		default:
			result, reason := r.egressOutcome(d)
			rows = append(rows, row(CheckEgressPolicy, name, d, b, result, reason))
		}
	}
	return rows
}

// egressOutcome folds the governing selecting policies for d in one pass:
// FAIL/policy_permissive when any is permissive, else
// UNKNOWN/policy_undecided when any is undecided, else
// PASS/policy_restrictive when at least one governs, else
// FAIL/no_egress_policy.
func (r *Render) egressOutcome(d side) (Result, string) {
	decided, permissive, undecided := false, false, false
	for i := range r.objects {
		obj := &r.objects[i]
		if !isNetworkPolicy(obj) || obj.Metadata.Namespace != d.namespace {
			continue
		}
		governing, ok := egressGoverning(obj)
		if !ok {
			undecided = true
			continue
		}
		if !governing {
			continue
		}
		selects, ok := policySelects(obj, d)
		if !ok {
			undecided = true
			continue
		}
		if !selects {
			continue
		}
		decided = true
		switch policyRestrictive(obj) {
		case yes:
		case no:
			permissive = true
		default:
			undecided = true
		}
	}
	switch {
	case permissive:
		return Fail, "policy_permissive"
	case undecided:
		return Unknown, "policy_undecided"
	case decided:
		return Pass, "policy_restrictive"
	default:
		return Fail, "no_egress_policy"
	}
}

// isNetworkPolicy reports whether obj is a NetworkPolicy, matching the
// resolve posture on kind case.
func isNetworkPolicy(obj *object) bool {
	return strings.EqualFold(obj.Kind, "NetworkPolicy")
}

// npSpec is the NetworkPolicy spec subset the preflight reads. Egress stays
// a pointer so absent and empty read apart: absent with no Egress
// policyType governs nothing, while an explicit Egress type with no rules
// denies all. Ports are never read: they cannot rescue an allow-all rule.
type npSpec struct {
	PodSelector *labelSelector   `json:"podSelector"`
	PolicyTypes []string         `json:"policyTypes"`
	Egress      *json.RawMessage `json:"egress"`
}

// labelSelector is the Kubernetes selector subset the preflight evaluates.
// matchExpressions is kept raw: any entry is undecided by design.
type labelSelector struct {
	MatchLabels      map[string]string `json:"matchLabels"`
	MatchExpressions []json.RawMessage `json:"matchExpressions"`
}

// parseSpec decodes obj.Spec. ok is false when the spec is not valid JSON
// for the subset above: a selecting candidate with such a spec is
// undecided, never skipped.
func parseSpec(obj *object) (npSpec, bool) {
	var spec npSpec
	if len(obj.Spec) == 0 {
		return spec, true
	}
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return npSpec{}, false
	}
	return spec, true
}

// egressGoverning reports whether obj governs egress. ok is false when the
// spec cannot be decoded. An explicit Egress policyType governs; without
// policyTypes the presence of egress rules decides, which is the upstream
// defaulting rule.
func egressGoverning(obj *object) (governing, ok bool) {
	spec, valid := parseSpec(obj)
	if !valid {
		return false, false
	}
	if spec.PolicyTypes == nil {
		return spec.Egress != nil, true
	}
	for _, t := range spec.PolicyTypes {
		if t == "Egress" {
			return true, true
		}
	}
	return false, true
}

// policySelects reports whether obj's podSelector matches d. ok is false
// when the match cannot be decided: an undecodable spec, any
// matchExpressions, or matchLabels against unknown labels. An absent or
// empty selector matches every pod without needing labels.
func policySelects(obj *object, d side) (selects, ok bool) {
	spec, valid := parseSpec(obj)
	if !valid {
		return false, false
	}
	if spec.PodSelector == nil {
		return true, true
	}
	if len(spec.PodSelector.MatchExpressions) > 0 {
		return false, false
	}
	if len(spec.PodSelector.MatchLabels) == 0 {
		return true, true
	}
	if !d.labelsKnown {
		return false, false
	}
	for k, v := range spec.PodSelector.MatchLabels {
		if d.labels[k] != v {
			return false, true
		}
	}
	return true, true
}

// egressPeer is one egress to-peer. Only the three upstream peer kinds
// decide; anything else is undecided (see onePeer).
type egressPeer struct {
	IPBlock           *ipBlock       `json:"ipBlock"`
	PodSelector       *labelSelector `json:"podSelector"`
	NamespaceSelector *labelSelector `json:"namespaceSelector"`
}

// policyRestrictive folds obj's egress rules: absent or empty rules deny
// all. A rule is permissive when it is empty, its to is absent or empty,
// any peer is empty, or an ipBlock's cidr-minus-except coverage reaches a
// protected range. Breadth alone stays restrictive: only overlap with a
// protected range is permissive. A malformed cidr or except is undecided,
// never restrictive. Pod and namespaceSelector peers are restrictive by
// construction. Anything undecodable is maybe.
func policyRestrictive(obj *object) tri {
	spec, valid := parseSpec(obj)
	if !valid {
		return maybe
	}
	if spec.Egress == nil {
		return yes
	}
	var rules []struct {
		To *[]json.RawMessage `json:"to"`
	}
	if err := json.Unmarshal(*spec.Egress, &rules); err != nil {
		return maybe
	}
	if len(rules) == 0 {
		return yes
	}
	restrictive := yes
	for _, rule := range rules {
		switch peerRestrictive(rule.To) {
		case no:
			return no
		case maybe:
			restrictive = maybe
		}
	}
	return restrictive
}

// peerRestrictive folds one rule's to list: absent or empty allows all, and
// any permissive or undecided peer carries its verdict. yes means
// restrictive, no means permissive.
func peerRestrictive(to *[]json.RawMessage) tri {
	if to == nil || len(*to) == 0 {
		return no
	}
	restrictive := yes
	for _, raw := range *to {
		switch onePeer(raw) {
		case no:
			return no
		case maybe:
			restrictive = maybe
		}
	}
	return restrictive
}

// onePeer decides one to-peer. yes means restrictive, no means permissive.
// An empty peer allows all. An unrecognized shape or a malformed CIDR is
// undecided. An ipBlock is permissive when its cidr-minus-except coverage
// reaches a protected range, undecided when its cidr or any except is
// malformed.
func onePeer(raw json.RawMessage) tri {
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(raw, &shape); err != nil {
		return maybe
	}
	if len(shape) == 0 {
		return no
	}
	for key := range shape {
		switch key {
		case "ipBlock", "podSelector", "namespaceSelector":
		default:
			return maybe
		}
	}
	var peer egressPeer
	if err := json.Unmarshal(raw, &peer); err != nil {
		return maybe
	}
	if peer.IPBlock == nil {
		return yes
	}
	return ipBlockRestrictive(peer.IPBlock)
}

// ipBlock is the CIDR peer subset the preflight reads.
type ipBlock struct {
	CIDR   string   `json:"cidr"`
	Except []string `json:"except"`
}

// protectedV4 are the ranges an allow-all egress must carve out to read
// restrictive: the RFC 1918 space plus the loopback, link-local and shared
// ranges a workload must never reach through the open internet.
var protectedV4 = []string{
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
	"127.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16",
}

// protectedV6 are the ranges a ::/0 allow must carve out: the local v6
// ranges plus the whole v4 protected set.
var protectedV6 = []string{
	"fe80::/10", "fc00::/7", "::1/128",
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
	"127.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16",
}

// ipBlockRestrictive decides one ipBlock peer. The allow and each except
// are masked, and the effective coverage is the allow minus the except
// union. yes means restrictive, no means permissive: coverage reaching a
// protected range (the v4 set for a v4 allow, the v6 set otherwise) is
// permissive, while disjoint coverage is restrictive however broad. A
// malformed cidr or except is undecided (maybe).
func ipBlockRestrictive(block *ipBlock) tri {
	allow, err := netip.ParsePrefix(block.CIDR)
	if err != nil {
		return maybe
	}
	allow = allow.Masked()
	var excepts []canonPrefix
	for _, e := range block.Except {
		p, err := netip.ParsePrefix(e)
		if err != nil {
			return maybe
		}
		excepts = append(excepts, canon(p.Masked()))
	}
	allowC := canon(allow)
	protected := protectedV6
	if allow.Addr().Is4() {
		protected = protectedV4
	}
	for _, want := range protected {
		wantC := canon(netip.MustParsePrefix(want))
		if !wantC.overlaps(allowC) {
			continue
		}
		overlap := allowC
		if wantC.bits > overlap.bits {
			overlap = wantC
		}
		if !covered(overlap, excepts) {
			return no
		}
	}
	return yes
}

// canonPrefix is a prefix normalized to 128-bit space, so v4 and v6 ranges
// compare with one rule: a v4 /n becomes a mapped /n+96.
type canonPrefix struct {
	addr [16]byte
	bits int
}

// canon normalizes p into 128-bit space: a v4 /n becomes a mapped /n+96.
func canon(p netip.Prefix) canonPrefix {
	bits := p.Bits()
	if p.Addr().Is4() {
		bits += 96
	}
	return canonPrefix{addr: p.Addr().As16(), bits: bits}
}

// coversPrefix reports whether e contains all of p.
func (e canonPrefix) coversPrefix(p canonPrefix) bool {
	if e.bits > p.bits {
		return false
	}
	for i := 0; i < e.bits/8; i++ {
		if e.addr[i] != p.addr[i] {
			return false
		}
	}
	if rest := e.bits % 8; rest != 0 {
		mask := byte(0xFF << (8 - rest))
		if e.addr[e.bits/8]&mask != p.addr[e.bits/8]&mask {
			return false
		}
	}
	return true
}

// overlaps reports whether e and p share any address.
func (e canonPrefix) overlaps(p canonPrefix) bool {
	n := e.bits
	if p.bits < n {
		n = p.bits
	}
	for i := 0; i < n/8; i++ {
		if e.addr[i] != p.addr[i] {
			return false
		}
	}
	if rest := n % 8; rest != 0 {
		mask := byte(0xFF << (8 - rest))
		if e.addr[n/8]&mask != p.addr[n/8]&mask {
			return false
		}
	}
	return true
}

// covered reports whether the except union fully covers want, splitting
// want until every piece sits inside one except. Branches no except
// overlaps fail fast, so uncovered space never splits to full length.
func covered(want canonPrefix, excepts []canonPrefix) bool {
	var live []canonPrefix
	for _, e := range excepts {
		if e.coversPrefix(want) {
			return true
		}
		if e.overlaps(want) {
			live = append(live, e)
		}
	}
	if len(live) == 0 || want.bits >= 128 {
		return false
	}
	lo, hi := want.split()
	return covered(lo, live) && covered(hi, live)
}

// split halves p into its two child prefixes.
func (p canonPrefix) split() (canonPrefix, canonPrefix) {
	lo, hi := p, p
	lo.bits++
	hi.bits++
	hi.addr[(hi.bits-1)/8] |= 1 << (7 - (hi.bits-1)%8)
	return lo, hi
}
