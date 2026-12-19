#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2025-2026 eshu-hq
#
# Fast changed-package Go verification hook for `stages: [pre-push]` and `make verify`.
# Closes the edited-after-last-pass gap without repeating work when `make verify`
# already passed on the exact committed git tree.
#
# Usage:
#   scripts/prepush-go-test.sh               # vet + go test changed packages (uses tree stamp if clean)
#   scripts/prepush-go-test.sh --with-fmt    # also verify gofmt formatting on changed Go files
#
# Bypass (logged, never silent): ESHU_SKIP_PREPUSH_GO_TEST=1
set -euo pipefail

with_fmt=0
for arg in "$@"; do
	case "${arg}" in
	--with-fmt) with_fmt=1 ;;
	*)
		printf 'prepush-go-test: unknown argument: %s\n' "${arg}" >&2
		exit 2
		;;
	esac
done

if [[ "${ESHU_SKIP_PREPUSH_GO_TEST:-0}" == "1" ]]; then
	printf 'prepush-go-test: bypassed via ESHU_SKIP_PREPUSH_GO_TEST=1 (CI remains authoritative).\n' >&2
	exit 0
fi

unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY \
	GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_NAMESPACE

repo_root="$(git rev-parse --show-toplevel 2>/dev/null || (cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd))"
cd "${repo_root}"

git_dir="$(git rev-parse --git-dir)"
case "${git_dir}" in /*) ;; *) git_dir="${repo_root}/${git_dir}" ;; esac
stamp_dir="${git_dir}/eshu-api-precommit-state"
stamp_file="${stamp_dir}/go-test-stamp"

base="${ESHU_PRE_PUSH_BASE:-origin/main}"
if ! git rev-parse --verify "${base}^{commit}" >/dev/null 2>&1; then
	printf 'prepush-go-test: base %s does not resolve to a commit; set ESHU_PRE_PUSH_BASE or fetch origin main.\n' "${base}" >&2
	exit 2
fi

base_sha="$(git rev-parse "${base}^{commit}")"
head_tree="$(git rev-parse 'HEAD^{tree}')"
stamp_fmt1="${head_tree} ${base_sha} fmt=1"
stamp_fmt0="${head_tree} ${base_sha} fmt=0"
tree_clean=0
if [[ -z "$(git status --porcelain)" ]]; then
	tree_clean=1
fi

if [[ "${tree_clean}" -eq 1 && -f "${stamp_file}" ]]; then
	existing="$(cat "${stamp_file}" 2>/dev/null || true)"
	if [[ "${existing}" == "${stamp_fmt1}" || ("${with_fmt}" -eq 0 && "${existing}" == "${stamp_fmt0}") ]]; then
		printf 'prepush-go-test: clean HEAD matches verified tree stamp (%s); skipping duplicate run.\n' "${head_tree:0:12}"
		exit 0
	fi
fi

changed_go=()
while IFS= read -r f; do
	[[ -n "${f}" && -f "${f}" ]] || continue
	case "${f}" in
	contracts/upstream/* | coreserveconsumer/*) continue ;;
	*.go) changed_go+=("${f}") ;;
	esac
done < <(
	{
		git diff --name-only --diff-filter=ACMR "${base_sha}...HEAD"
		git diff --name-only --diff-filter=ACMR
		git diff --cached --name-only --diff-filter=ACMR
		git ls-files --others --exclude-standard
	} | sort -u
)

if [[ "${#changed_go[@]}" -eq 0 ]]; then
	printf 'prepush-go-test: no changed Go files relative to %s.\n' "${base}"
	if [[ "${tree_clean}" -eq 1 ]]; then
		mkdir -p "${stamp_dir}"
		printf '%s\n' "${stamp_fmt1}" >"${stamp_file}"
	fi
	exit 0
fi

if [[ "${with_fmt}" -eq 1 ]]; then
	unfmt="$(gofmt -l "${changed_go[@]}")"
	if [[ -n "${unfmt}" ]]; then
		printf 'prepush-go-test: unformatted Go files (run gofmt -w):\n%s\n' "${unfmt}" >&2
		exit 1
	fi
fi

pkgs=()
while IFS= read -r d; do
	[[ -n "${d}" ]] || continue
	if [[ "${d}" == "." ]]; then
		pkgs+=(".")
	else
		pkgs+=("./${d}")
	fi
done < <(
	for f in "${changed_go[@]}"; do
		dirname "${f}"
	done | sort -u
)

printf 'prepush-go-test: vetting and testing %d package(s): %s\n' "${#pkgs[@]}" "${pkgs[*]}"
go vet "${pkgs[@]}"
go test -count=1 "${pkgs[@]}"

if [[ "${tree_clean}" -eq 1 ]]; then
	mkdir -p "${stamp_dir}"
	if [[ "${with_fmt}" -eq 1 ]]; then
		printf '%s\n' "${stamp_fmt1}" >"${stamp_file}"
	else
		printf '%s\n' "${stamp_fmt0}" >"${stamp_file}"
	fi
fi
