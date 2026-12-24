#!/usr/bin/env bash
# Self-test for the pinned-library exemptions in scripts/check-parity.sh
# (eshu-hq/eshu-api#465, follow-up to the arbiter verdict on #171).
#
# The gate's no-core-import block asserts: zero direct imports of
# github.com/eshu-hq/eshu/go/apilib (ported into internal/adminapi under
# eshu-hq/eshu-api#890 Wave 1), exact pinned go/coreserve version with
# no replace, no other eshu-hq/eshu direct import in runtime packages,
# and a byte-exact transitive-closure golden. Those asserts were proven
# by hand-run mutations; this script pins them in the repo. It drives
# the real block through the gate's CHECK_PARITY_APILIB_ONLY mode (name
# retained from #465; the mode drives the whole exemption block), so the
# asserts under test are the ones the gate runs, not a copy.
#
# Legs: green on the real repo module, green on a synthetic stdlib-only
# module at the pinned coreserve version (the control for the red legs),
# then red on each mutation — direct go/apilib import, hostile
# non-library eshu import, coreserve replace, wrong coreserve version,
# closure-golden growth, shrinkage, and missing golden. Each red leg
# must fail with the gate's own message for that assert.
#
# Scratch legs are hermetic: synthetic modules are served from a local
# file:// module proxy with per-leg GOPATH and module cache, so no leg
# reaches the network and caches never leak between legs. The pinned
# versions are read from go.mod; the green real-module leg fails if a
# gate literal drifts from them, so a version bump stays a conscious
# edit in both places.
#
# Usage: bash scripts/check-parity-selftest.sh
# Needs: go, python3 (module zips for the file proxy), timeout.
# Must leave the tree exactly as found: every scratch module lives in a
# mktemp dir removed on exit.
set -euo pipefail

cd "$(dirname "$0")/.."
REPO_ROOT="$(pwd)"

if ! grep -q 'CHECK_PARITY_APILIB_ONLY' scripts/check-parity.sh; then
	echo "FAIL: scripts/check-parity.sh has no CHECK_PARITY_APILIB_ONLY mode; the self-test has no gate block to drive"
	exit 1
fi
command -v python3 >/dev/null 2>&1 || {
	echo "FAIL: python3 not found (needed to build module zips)" >&2
	exit 1
}

# The pinned coreserve version, single-sourced from go.mod.
COREPIN="$(awk '$1 == "github.com/eshu-hq/eshu/go/coreserve" {print $2}' go.mod)"
if [ -z "$COREPIN" ]; then
	echo "FAIL: go.mod does not require github.com/eshu-hq/eshu/go/coreserve" >&2
	exit 1
fi
# Version that is never the pin, for the wrong-version leg.
COREWRONG="v0.0.9"
[ "$COREPIN" = "$COREWRONG" ] && COREWRONG="v0.2.0"

TMP="$(mktemp -d)"
LOG="$TMP/last.log"
pass=0
fail=0

cleanup() {
	chmod -R u+w "$TMP" 2>/dev/null || true
	rm -rf "$TMP"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

SNAPSHOT="$TMP/status-before.txt"
git status --porcelain >"$SNAPSHOT"

ok() { # $1: leg name
	echo "PASS: $1"
	pass=$((pass + 1))
}
bad() { # $1: leg name
	echo "FAIL: $1"
	tail -n 20 "$LOG" 2>/dev/null || true
	fail=$((fail + 1))
}

# mkmodzip PROXYROOT MODPATH VERSION SRCDIR — serve SRCDIR as
# MODPATH@VERSION from a file:// module proxy rooted at PROXYROOT.
mkmodzip() {
	local at="$1/$2/@v"
	mkdir -p "$at"
	cp "$4/go.mod" "$at/$3.mod"
	printf '{"Version":"%s"}\n' "$3" >"$at/$3.info"
	echo "$3" >>"$at/list"
	python3 - "$4" "$2@$3" "$at/$3.zip" <<'PY'
import os, sys, zipfile
src, prefix, out = sys.argv[1:4]
with zipfile.ZipFile(out, "w") as z:
    for dirpath, _, files in os.walk(src):
        for name in files:
            path = os.path.join(dirpath, name)
            z.write(path, prefix + "/" + os.path.relpath(path, src))
PY
}

# mkscratch DIR COREVERSION [EXTRA-IMPORT] — a scratch module shaped
# like the gate's runtime roots (api/, internal/, cmd/, openapi/) whose
# api package blank-imports coreserve at COREVERSION plus any extra
# import, with a closure golden matching the exempt eshu package.
mkscratch() {
	local dir="$1" corever="$2" extra="${3:-}"
	mkdir -p "$dir/api" "$dir/internal/x" "$dir/cmd/x" "$dir/openapi" "$dir/scripts" "$dir/tools/corebootstrap"
	{
		echo 'module example.com/scratch'
		echo ''
		echo 'go 1.21'
		echo ''
		echo "require github.com/eshu-hq/eshu/go/coreserve $corever"
	} >"$dir/go.mod"
	{
		echo 'module example.com/scratch/tools/corebootstrap'
		echo ''
		echo 'go 1.21'
		echo ''
		echo "require github.com/eshu-hq/eshu/go/coreserve $corever"
	} >"$dir/tools/corebootstrap/go.mod"
	{
		echo 'package api'
		echo ''
		echo 'import ('
		echo '	_ "github.com/eshu-hq/eshu/go/coreserve"'
		[ -n "$extra" ] && echo "	_ \"$extra\""
		echo ')'
	} >"$dir/api/api.go"
	echo 'package x' >"$dir/internal/x/x.go"
	printf 'package main\n\nfunc main() {}\n' >"$dir/cmd/x/main.go"
	echo 'package openapi' >"$dir/openapi/openapi.go"
	{
		echo 'github.com/eshu-hq/eshu/go/coreserve'
	} >"$dir/scripts/coreserve-v0.9.29-closure.txt"
}

# run_gate DIR PROXYROOT — run the gate's exemption block against the
# scratch module in DIR with modules served only from PROXYROOT.
run_gate() {
	GOPROXY="file://$2" GOSUMDB=off GOFLAGS=-mod=mod \
		GOPATH="$TMP/gopath-$(basename "$1")" GOCACHE="$TMP/gocache" \
		GOMODCACHE="$TMP/gopath-$(basename "$1")/pkg/mod" GOTOOLCHAIN=local \
		CHECK_PARITY_APILIB_ONLY=1 CHECK_PARITY_MODULE_DIR="$1" \
		timeout 120 bash scripts/check-parity.sh
}

# leg NAME WANT PATTERN DIR PROXYROOT — WANT is ok or fail; PATTERN is a
# fixed string the gate output must carry either way.
leg() {
	local name="$1" want="$2" pattern="$3"
	if run_gate "$4" "$5" >"$LOG" 2>&1; then
		[ "$want" = ok ] || { bad "$name (gate stayed green)"; return; }
	else
		[ "$want" = fail ] || { bad "$name (gate went red)"; return; }
	fi
	if grep -qF "$pattern" "$LOG"; then
		ok "$name"
	else
		bad "$name (gate output lacks: $pattern)"
	fi
}

# Synthetic library sources: stdlib-only coreserve builds (served at the
# pin and at the wrong version), a synthetic apilib module for the
# direct-import ban red leg, and a growth coreserve pulling an unrecorded
# eshu package.
mkdir -p "$TMP/src-apilib" "$TMP/src-core-slim" "$TMP/src-evil" "$TMP/src-core-evil"
cat >"$TMP/src-core-slim/go.mod" <<'EOF'
module github.com/eshu-hq/eshu/go/coreserve

go 1.21
EOF
cat >"$TMP/src-core-slim/coreserve.go" <<'EOF'
// Package coreserve is a synthetic stdlib-only stand-in for the self-test.
package coreserve

import "fmt"

// Hello returns a greeting.
func Hello() string { return fmt.Sprint("hi") }
EOF
cat >"$TMP/src-evil/go.mod" <<'EOF'
module github.com/eshu-hq/eshu/go/evil

go 1.21
EOF
cat >"$TMP/src-evil/evil.go" <<'EOF'
// Package evil is a synthetic unrecorded eshu package: nothing in any
// golden lists it, so any closure reaching it must fail the gate.
package evil

// Marker is exported so importers keep the import.
const Marker = 1
EOF
cat >"$TMP/src-core-evil/go.mod" <<'EOF'
module github.com/eshu-hq/eshu/go/coreserve

go 1.21

require github.com/eshu-hq/eshu/go/evil v0.1.0
EOF
cat >"$TMP/src-core-evil/coreserve.go" <<'EOF'
// Package coreserve is a synthetic growth stand-in: a pinned-version
// coreserve whose own dependency pulls an unrecorded eshu package.
// The direct-import ban cannot see it (it inspects only the scratch
// module's direct imports); the transitive-closure golden must catch
// it.
package coreserve

import "github.com/eshu-hq/eshu/go/evil"

// N exposes the transitive dependency.
const N = evil.Marker
EOF
cat >"$TMP/src-apilib/go.mod" <<'EOF'
module github.com/eshu-hq/eshu/go/apilib

go 1.21
EOF
mkdir -p "$TMP/src-apilib/admin"
cat >"$TMP/src-apilib/admin/admin.go" <<'EOF'
// Package admin is a synthetic apilib/admin stand-in for the direct-import ban leg.
package admin

// Marker is exported so importers keep the import.
const Marker = 1
EOF
mkmodzip "$TMP/proxy-slim" "github.com/eshu-hq/eshu/go/apilib" "v0.5.2" "$TMP/src-apilib"
mkmodzip "$TMP/proxy-slim" "github.com/eshu-hq/eshu/go/coreserve" "$COREPIN" "$TMP/src-core-slim"
mkmodzip "$TMP/proxy-slim" "github.com/eshu-hq/eshu/go/coreserve" "$COREWRONG" "$TMP/src-core-slim"
# Growth proxy: the pinned coreserve whose own deps pull an unrecorded
# eshu package. Kept separate so the slim proxy keeps serving the clean
# coreserve at the same version.
mkmodzip "$TMP/proxy-growth" "github.com/eshu-hq/eshu/go/coreserve" "$COREPIN" "$TMP/src-core-evil"
mkmodzip "$TMP/proxy-growth" "github.com/eshu-hq/eshu/go/evil" "v0.1.0" "$TMP/src-evil"

OKLINE="OK: runtime packages import no eshu-hq/eshu code outside pinned go/coreserve $COREPIN (zero direct go/apilib imports)"

# --- green: the real repo module at the pin ---
# Runs with the caller's module environment, exactly like the gate; a
# gate literal that drifted from go.mod turns this leg red.
if CHECK_PARITY_APILIB_ONLY=1 CHECK_PARITY_MODULE_DIR="$REPO_ROOT" \
	timeout 300 bash scripts/check-parity.sh >"$LOG" 2>&1 &&
	grep -qF "$OKLINE" "$LOG"; then
	ok "green pinned path (real module)"
else
	bad "green pinned path (real module)"
fi

# --- green: synthetic stdlib-only module at the pin (red-leg control) ---
mkscratch "$TMP/green" "$COREPIN"
leg "green pinned path (synthetic control)" ok "$OKLINE" \
	"$TMP/green" "$TMP/proxy-slim"

# --- direct apilib import: banned after internal/adminapi port ---
mkscratch "$TMP/directapilib" "$COREPIN" "github.com/eshu-hq/eshu/go/apilib/admin"
printf '\nrequire github.com/eshu-hq/eshu/go/apilib v0.5.2\n' >>"$TMP/directapilib/go.mod"
leg "direct apilib import red leg" fail \
	"runtime packages must not directly import github.com/eshu-hq/eshu/go/apilib" \
	"$TMP/directapilib" "$TMP/proxy-slim"

# --- root-package test direct apilib import: banned across ./... ---
mkscratch "$TMP/rootapilib" "$COREPIN"
printf '\nrequire github.com/eshu-hq/eshu/go/apilib v0.5.2\n' >>"$TMP/rootapilib/go.mod"
cat >"$TMP/rootapilib/ci_test.go" <<'EOF'
package rootpkg

import (
	"testing"

	_ "github.com/eshu-hq/eshu/go/apilib/admin"
)

func TestNoop(t *testing.T) {}
EOF
leg "root package direct apilib import red leg" fail \
	"runtime packages must not directly import github.com/eshu-hq/eshu/go/apilib" \
	"$TMP/rootapilib" "$TMP/proxy-slim"

# --- tools/corebootstrap pin drift: nested tool module must match root pin ---
mkscratch "$TMP/toolmoddrift" "$COREPIN"
{
	echo 'module example.com/scratch/tools/corebootstrap'
	echo ''
	echo 'go 1.21'
	echo ''
	echo "require github.com/eshu-hq/eshu/go/coreserve $COREWRONG"
} >"$TMP/toolmoddrift/tools/corebootstrap/go.mod"
leg "tools/corebootstrap coreserve pin drift red leg" fail \
	"tools/corebootstrap/go.mod coreserve pin drift: want $COREPIN clean, got: $COREWRONG clean" \
	"$TMP/toolmoddrift" "$TMP/proxy-slim"

# --- hostile: a non-library eshu import stays banned ---
mkdir -p "$TMP/hostilemod/go/hostile"
printf 'module github.com/eshu-hq/eshu\n\ngo 1.21\n' >"$TMP/hostilemod/go.mod"
printf '// Package hostile is a synthetic non-library core package.\npackage hostile\n' \
	>"$TMP/hostilemod/go/hostile/hostile.go"
mkscratch "$TMP/hostile" "$COREPIN" "github.com/eshu-hq/eshu/go/hostile"
{
	echo ''
	echo 'require github.com/eshu-hq/eshu v0.0.0'
	echo ''
	echo "replace github.com/eshu-hq/eshu => $TMP/hostilemod"
} >>"$TMP/hostile/go.mod"
leg "hostile-path retention" fail \
	"runtime packages import eshu-hq/eshu code outside the pinned libraries" \
	"$TMP/hostile" "$TMP/proxy-slim"

# --- coreserve replace: a replaced coreserve loses the exemption ---
mkdir -p "$TMP/fakecoreserve"
printf 'module github.com/eshu-hq/eshu/go/coreserve\n\ngo 1.21\n' >"$TMP/fakecoreserve/go.mod"
cp "$TMP/src-core-slim/coreserve.go" "$TMP/fakecoreserve/coreserve.go"
mkscratch "$TMP/corereplace" "$COREPIN"
printf '\nreplace github.com/eshu-hq/eshu/go/coreserve => %s\n' \
	"$TMP/fakecoreserve" >>"$TMP/corereplace/go.mod"
leg "coreserve replace red leg" fail "got: $COREPIN replaced" \
	"$TMP/corereplace" "$TMP/proxy-slim"

# --- coreserve version: a wrong-version coreserve loses the exemption ---
mkscratch "$TMP/coreversion" "$COREWRONG"
leg "coreserve version red leg" fail "got: $COREWRONG clean" \
	"$TMP/coreversion" "$TMP/proxy-slim"

# --- golden growth: a transitively-pulled unrecorded package fails ---
# (The direct-import ban only inspects the scratch module's direct
# imports, so a pinned library whose own deps pull an unrecorded eshu
# package sails past it; the transitive-closure golden must catch the
# growth. This is the golden's reason to exist alongside the ban.)
mkscratch "$TMP/growth" "$COREPIN"
leg "golden growth red leg" fail \
	"transitive eshu closure differs from scripts/coreserve-v0.9.29-closure.txt" \
	"$TMP/growth" "$TMP/proxy-growth"

# --- golden shrinkage: a golden entry with no live package fails ---
mkscratch "$TMP/shrink" "$COREPIN"
printf 'github.com/eshu-hq/eshu/go/zzstale\n' \
	>>"$TMP/shrink/scripts/coreserve-v0.9.29-closure.txt"
leg "golden shrinkage red leg" fail \
	"transitive eshu closure differs from scripts/coreserve-v0.9.29-closure.txt" \
	"$TMP/shrink" "$TMP/proxy-slim"

# --- golden missing: no golden file fails the gate ---
mkscratch "$TMP/nogolden" "$COREPIN"
rm "$TMP/nogolden/scripts/coreserve-v0.9.29-closure.txt"
leg "golden missing red leg" fail \
	"scripts/coreserve-v0.9.29-closure.txt is missing or empty" \
	"$TMP/nogolden" "$TMP/proxy-slim"

# --- parity.d include hook (#481) ---
# run_includes DIR — drive the gate's fragment hook alone (no network
# fetch loop) against DIR. TMPDIR points at a per-run directory so a leg
# can prove the gate's EXIT trap still removed its scratch dir.
run_includes() {
	rm -rf "$TMP/gate-tmp" && mkdir -p "$TMP/gate-tmp"
	TMPDIR="$TMP/gate-tmp" CHECK_PARITY_INCLUDES_ONLY=1 \
		CHECK_PARITY_INCLUDE_DIR="$1" timeout 60 bash scripts/check-parity.sh
}

# inc_leg NAME WANT PATTERN DIR — WANT is ok or fail; PATTERN is a fixed
# string the output must carry; the gate scratch dir must be gone either
# way, and no fragment line may follow a failure marker.
inc_leg() {
	local name="$1" want="$2" pattern="$3"
	if run_includes "$4" >"$LOG" 2>&1; then
		[ "$want" = ok ] || { bad "$name (gate stayed green)"; return; }
	else
		[ "$want" = fail ] || { bad "$name (gate went red)"; return; }
	fi
	if [ -n "$(ls -A "$TMP/gate-tmp")" ]; then
		bad "$name (gate scratch dir not cleaned by the trap)"
		return
	fi
	if grep -qF "$pattern" "$LOG"; then
		ok "$name"
	else
		bad "$name (output lacks: $pattern)"
	fi
}

# Absent and empty directories pass silently: no fragment runs.
inc_leg "includes: absent dir passes" ok "includes-only mode" "$TMP/parity-absent"
! grep -qF "running fragment" "$LOG" || bad "includes: absent dir ran a fragment"
mkdir -p "$TMP/parity-empty"
inc_leg "includes: empty dir passes" ok "includes-only mode" "$TMP/parity-empty"
! grep -qF "running fragment" "$LOG" || bad "includes: empty dir ran a fragment"

# A passing fragment runs and is reported.
mkdir -p "$TMP/parity-pass"
printf 'echo FRAGMENT-RAN\n' >"$TMP/parity-pass/auth-g2.sh"
inc_leg "includes: passing fragment" ok "OK: parity fragment auth-g2.sh" "$TMP/parity-pass"
grep -qF "FRAGMENT-RAN" "$LOG" || bad "includes: passing fragment output missing"

# Failures must stop the gate: an implicit failing command, a failing
# pipeline (pipefail), and an explicit exit 1. A later fragment must not
# run, and the failing fragment must not be reported OK.
fail_frag() { # $1: leg name, $2: fragment body
	local dir
	dir="$TMP/parity-fail-$(echo "$1" | tr -c 'a-z0-9' '-')"
	mkdir -p "$dir"
	printf '%s\necho SHOULD-NOT-REACH\n' "$2" >"$dir/auth-g3.sh"
	printf 'echo LATER-FRAGMENT\n' >"$dir/auth-g4.sh"
	inc_leg "includes: $1 fails the gate" fail "running fragment auth-g3.sh" "$dir"
	if grep -qF "SHOULD-NOT-REACH" "$LOG" || grep -qF "LATER-FRAGMENT" "$LOG" ||
		grep -qF "OK: parity fragment auth-g3.sh" "$LOG"; then
		bad "includes: $1 kept running after the failure"
	fi
}
fail_frag "implicit command failure" 'ls /nonexistent-parity-selftest-path >/dev/null 2>&1'
fail_frag "pipefail" 'false | cat'
fail_frag "exit 1" 'exit 1'

# Forbidden tokens fail closed before any fragment runs.
for token in 'exit 0' 'set +e' 'set +u' 'set +o pipefail' 'set +o errexit' 'set +o nounset' 'return 0'; do
	dir="$TMP/parity-token-$(echo "$token" | tr -c 'a-z0-9' '-')"
	mkdir -p "$dir"
	printf 'echo SHOULD-NOT-REACH\n' >"$dir/aaa-clean.sh"
	printf '%s\n' "$token" >"$dir/auth-g5a.sh"
	inc_leg "includes: forbidden token '$token'" fail "contains a forbidden token" "$dir"
	if grep -qF "running fragment" "$LOG"; then
		bad "includes: forbidden token '$token' ran a fragment first"
	fi
done

# Names outside ^[a-z0-9-]+\.sh$ fail closed.
for name in 'Bad_Name.sh' 'notes.txt' 'auth_g6.sh'; do
	dir="$TMP/parity-name-$(echo "$name" | tr -c 'a-zA-Z0-9' '-')"
	mkdir -p "$dir"
	printf 'echo SHOULD-NOT-REACH\n' >"$dir/$name"
	inc_leg "includes: bad name $name" fail "does not match" "$dir"
done

# Fragments run in C-locale lexical order even when the caller sets a
# locale that collates punctuation away: in C, a-c.sh sorts before ab.sh
# ('-' < 'b'); in en_US-style collation it would not.
mkdir -p "$TMP/parity-order"
printf 'echo ORDER-A-C\n' >"$TMP/parity-order/a-c.sh"
printf 'echo ORDER-AB\n' >"$TMP/parity-order/ab.sh"
LC_ALL=en_US.UTF-8 LANG=en_US.UTF-8 run_includes "$TMP/parity-order" >"$LOG" 2>&1 || true
first="$(grep -n 'ORDER-' "$LOG" | head -n 1 || true)"
case "$first" in
*ORDER-A-C) ok "includes: C-sort order (a-c.sh before ab.sh)" ;;
*) bad "includes: C-sort order (first fragment: $first)" ;;
esac

if grep -q 'SRC_SHA_V0922=' scripts/check-parity.sh; then
	ok "parity script pins SRC_SHA_V0922 OpenAPI fragments"
else
	bad "parity script missing SRC_SHA_V0922 pin"
fi
if grep -q 'SRC_SHA_V0920_WORKING_CONTEXT=' scripts/check-parity.sh; then
	ok "parity script pins SRC_SHA_V0920_WORKING_CONTEXT OpenAPI fragment"
else
	bad "parity script missing SRC_SHA_V0920_WORKING_CONTEXT pin"
fi
if grep -q 'SRC_SHA_V0920_WAVE_C=' scripts/check-parity.sh; then
	ok "parity script pins SRC_SHA_V0920_WAVE_C OpenAPI fragments"
else
	bad "parity script missing SRC_SHA_V0920_WAVE_C pin"
fi
if grep -q 'SRC_SHA_V0920_READMODELS=' scripts/check-parity.sh; then
	ok "parity script pins SRC_SHA_V0920_READMODELS OpenAPI fragments"
else
	bad "parity script missing SRC_SHA_V0920_READMODELS pin"
fi
if grep -q 'SRC_SHA_V0922_GOAL5=' scripts/check-parity.sh; then
	ok "parity script pins SRC_SHA_V0922_GOAL5 OpenAPI fragments"
else
	bad "parity script missing SRC_SHA_V0922_GOAL5 pin"
fi
if grep -q 'SRC_SHA_V0922_POSTURE=' scripts/check-parity.sh; then
	ok "parity script pins SRC_SHA_V0922_POSTURE OpenAPI fragments"
else
	bad "parity script missing SRC_SHA_V0922_POSTURE pin"
fi
if grep -q 'SRC_SHA_V0922_SECURITY_TRIAGE=' scripts/check-parity.sh; then
	ok "parity script pins SRC_SHA_V0922_SECURITY_TRIAGE OpenAPI fragments"
else
	bad "parity script missing SRC_SHA_V0922_SECURITY_TRIAGE pin"
fi
if grep -q 'SRC_SHA_V0924=' scripts/check-parity.sh; then
	ok "parity script pins SRC_SHA_V0924 OpenAPI fragments"
else
	bad "parity script missing SRC_SHA_V0924 pin"
fi
if grep -q 'SRC_SHA_V0926=' scripts/check-parity.sh; then
	ok "parity script pins SRC_SHA_V0926 OpenAPI fragments"
else
	bad "parity script missing SRC_SHA_V0926 pin"
fi
if grep -q 'ESHU_API_STATUS_COMPUTE' scripts/check-parity.sh; then
	bad "parity script references removed ESHU_API_STATUS_COMPUTE flag"
else
	ok "parity script has no ESHU_API_STATUS_COMPUTE reference"
fi
row7_dest_desc="$(sed -n "/^check_row7_answer_narration_description_at() {/,/^}/s/^  local dest_desc='\(.*\)'$/\1/p" scripts/check-parity.sh)"
answer_narration_desc="$(awk '/^const AnswerNarration = `$/{flag=1;next} flag && /^`$/{exit} flag' openapi/paths/status/answer_narration.go | sed -n '5p')"
if [ -n "$row7_dest_desc" ] && [ "$row7_dest_desc" = "$answer_narration_desc" ]; then
	ok "parity script row-7 answer_narration description matches openapi/paths/status/answer_narration.go"
else
	bad "parity script row-7 answer_narration description drifted from openapi/paths/status/answer_narration.go"
fi
echo "parity self-test: pass=$pass fail=$fail"
if ! diff -u "$SNAPSHOT" <(git status --porcelain) >"$TMP/status-diff.txt" 2>&1; then
	echo "FAIL: tree changed by the self-test run:"
	cat "$TMP/status-diff.txt"
	exit 1
fi
[ "$fail" -eq 0 ]
