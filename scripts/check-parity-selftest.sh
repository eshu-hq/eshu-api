#!/usr/bin/env bash
# Self-test for the apilib exemption in scripts/check-parity.sh
# (eshu-hq/eshu-api#465, follow-up to the arbiter verdict on #171).
#
# The gate's no-core-import block asserts, for the single exempt module
# github.com/eshu-hq/eshu/go/apilib: exact pinned version, no replace,
# stdlib-only closure, and no other eshu-hq/eshu import in the runtime
# packages. Those asserts were proven by hand-run mutations; this script
# pins them in the repo. It drives the real block through the gate's
# CHECK_PARITY_APILIB_ONLY mode, so the asserts under test are the ones
# the gate runs, not a copy.
#
# Legs: green on the real repo module, green on a synthetic stdlib-only
# apilib at the pinned version (the control for the red legs), then red
# on each mutation — hostile non-apilib eshu import, apilib replace,
# wrong apilib version, non-stdlib apilib closure (slim rule). Each red
# leg must fail with the gate's own message for that assert.
#
# Scratch legs are hermetic: synthetic modules are served from a local
# file:// module proxy with a per-leg GOPATH, so no leg reaches the
# network and module caches never leak between legs. The pinned version
# is read from go.mod; the green real-module leg fails if the gate's
# hardcoded literal drifts from it, so a version bump stays a conscious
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

# The pinned apilib version, single-sourced from go.mod.
PIN="$(awk '$1 == "github.com/eshu-hq/eshu/go/apilib" {print $2}' go.mod)"
if [ -z "$PIN" ]; then
	echo "FAIL: go.mod does not require github.com/eshu-hq/eshu/go/apilib" >&2
	exit 1
fi
# A version that is never the pin, for the wrong-version leg.
WRONG="v0.2.0"
[ "$PIN" = "$WRONG" ] && WRONG="v0.3.0"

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

# mkscratch DIR APIVERSION [EXTRA-IMPORT] — a scratch module shaped like
# the gate's runtime roots (api/, internal/, cmd/) whose api package
# blank-imports apilib at APIVERSION plus any extra import.
mkscratch() {
	local dir="$1" ver="$2" extra="${3:-}"
	mkdir -p "$dir/api" "$dir/internal/x" "$dir/cmd/x"
	{
		echo 'module example.com/scratch'
		echo ''
		echo 'go 1.21'
		echo ''
		echo "require github.com/eshu-hq/eshu/go/apilib $ver"
	} >"$dir/go.mod"
	{
		echo 'package api'
		echo ''
		echo 'import ('
		echo '	_ "github.com/eshu-hq/eshu/go/apilib"'
		[ -n "$extra" ] && echo "	_ \"$extra\""
		echo ')'
	} >"$dir/api/api.go"
	echo 'package x' >"$dir/internal/x/x.go"
	printf 'package main\n\nfunc main() {}\n' >"$dir/cmd/x/main.go"
}

# run_gate DIR PROXYROOT — run the gate's apilib block against the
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

# Synthetic apilib sources: a stdlib-only build (served at the pin and at
# the wrong version) and a fat build importing example.com/fat.
mkdir -p "$TMP/src-slim" "$TMP/src-fat" "$TMP/src-fatext"
cat >"$TMP/src-slim/go.mod" <<'EOF'
module github.com/eshu-hq/eshu/go/apilib

go 1.21
EOF
cat >"$TMP/src-slim/apilib.go" <<'EOF'
// Package apilib is a synthetic stdlib-only stand-in for the self-test.
package apilib

import "fmt"

// Hello returns a greeting.
func Hello() string { return fmt.Sprint("hi") }
EOF
cat >"$TMP/src-fatext/go.mod" <<'EOF'
module example.com/fat

go 1.21
EOF
cat >"$TMP/src-fatext/fat.go" <<'EOF'
// Package fat is a synthetic non-stdlib dependency for the slim leg.
package fat

// X is a marker constant.
const X = 1
EOF
cat >"$TMP/src-fat/go.mod" <<'EOF'
module github.com/eshu-hq/eshu/go/apilib

go 1.21

require example.com/fat v0.1.0
EOF
cat >"$TMP/src-fat/apilib.go" <<'EOF'
// Package apilib is a synthetic non-stdlib-closure stand-in.
package apilib

import "example.com/fat"

// N exposes the non-stdlib dependency.
const N = fat.X
EOF
mkmodzip "$TMP/proxy-slim" "github.com/eshu-hq/eshu/go/apilib" "$PIN" "$TMP/src-slim"
mkmodzip "$TMP/proxy-slim" "github.com/eshu-hq/eshu/go/apilib" "$WRONG" "$TMP/src-slim"
mkmodzip "$TMP/proxy-fat" "github.com/eshu-hq/eshu/go/apilib" "$PIN" "$TMP/src-fat"
mkmodzip "$TMP/proxy-fat" "example.com/fat" "v0.1.0" "$TMP/src-fatext"

OKLINE="OK: runtime packages import no eshu-hq/eshu code outside pinned go/apilib $PIN"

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

# --- green: synthetic stdlib-only apilib at the pin (red-leg control) ---
mkscratch "$TMP/green" "$PIN"
leg "green pinned path (synthetic control)" ok "$OKLINE" \
	"$TMP/green" "$TMP/proxy-slim"

# --- hostile: a non-apilib eshu import stays banned ---
mkdir -p "$TMP/hostilemod/go/hostile"
printf 'module github.com/eshu-hq/eshu\n\ngo 1.21\n' >"$TMP/hostilemod/go.mod"
printf '// Package hostile is a synthetic non-apilib core package.\npackage hostile\n' \
	>"$TMP/hostilemod/go/hostile/hostile.go"
mkscratch "$TMP/hostile" "$PIN" "github.com/eshu-hq/eshu/go/hostile"
{
	echo ''
	echo 'require github.com/eshu-hq/eshu v0.0.0'
	echo ''
	echo "replace github.com/eshu-hq/eshu => $TMP/hostilemod"
} >>"$TMP/hostile/go.mod"
leg "hostile-path retention" fail \
	"runtime packages import eshu-hq/eshu code outside pinned go/apilib" \
	"$TMP/hostile" "$TMP/proxy-slim"

# --- replace: a replaced apilib loses the exemption ---
mkdir -p "$TMP/fakeapilib"
printf 'module github.com/eshu-hq/eshu/go/apilib\n\ngo 1.21\n' >"$TMP/fakeapilib/go.mod"
cp "$TMP/src-slim/apilib.go" "$TMP/fakeapilib/apilib.go"
mkscratch "$TMP/replace" "$PIN"
printf '\nreplace github.com/eshu-hq/eshu/go/apilib => %s\n' \
	"$TMP/fakeapilib" >>"$TMP/replace/go.mod"
leg "replace red leg" fail "got: $PIN replaced" \
	"$TMP/replace" "$TMP/proxy-slim"

# --- version: a wrong-version apilib loses the exemption ---
mkscratch "$TMP/version" "$WRONG"
leg "version red leg" fail "got: $WRONG clean" \
	"$TMP/version" "$TMP/proxy-slim"

# --- slim: a non-stdlib apilib closure loses the exemption ---
mkscratch "$TMP/slim" "$PIN"
leg "slim red leg" fail "pinned apilib closure is not stdlib-only" \
	"$TMP/slim" "$TMP/proxy-fat"

echo "parity self-test: pass=$pass fail=$fail"
if ! diff -u "$SNAPSHOT" <(git status --porcelain) >"$TMP/status-diff.txt" 2>&1; then
	echo "FAIL: tree changed by the self-test run:"
	cat "$TMP/status-diff.txt"
	exit 1
fi
[ "$fail" -eq 0 ]
