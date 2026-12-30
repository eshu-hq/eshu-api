#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2025-2026 eshu-hq
#
# Regenerates internal/adminmut/schema_floor_manifest.txt from a pinned eshu
# repository checkout's go/internal/storage/postgres/migrations/*.sql files
# without embedding any SQL DDL into eshu-api.
#
# Usage:
#   scripts/update-schema-floor.sh /path/to/eshu

set -euo pipefail

if [ "$#" -ne 1 ]; then
  echo "usage: $0 <path-to-eshu-repo>" >&2
  exit 2
fi

ESHU_REPO="$1"
MIGRATIONS_DIR="${ESHU_REPO}/go/internal/storage/postgres/migrations"
if [ ! -d "${MIGRATIONS_DIR}" ]; then
  echo "FAIL: migrations directory not found: ${MIGRATIONS_DIR}" >&2
  exit 1
fi

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT_FILE="${REPO_ROOT}/internal/adminmut/schema_floor_manifest.txt"

source_rev="unknown"
if git -C "${ESHU_REPO}" rev-parse --short=12 HEAD >/dev/null 2>&1; then
  source_rev="$(git -C "${ESHU_REPO}" rev-parse --short=12 HEAD)"
fi

mkdir -p "$(dirname "${OUT_FILE}")"
tmp_file="$(mktemp)"
trap 'rm -f -- "${tmp_file}"' EXIT

{
  printf '# Minimum-version PostgreSQL schema migration floor manifest (zero DDL).\n'
  printf '# source: eshu@%s\n' "${source_rev}"
  printf '# format: <migration-path>\\t<sha256-hex> (LC_ALL=C sorted)\n'
} >"${tmp_file}"

shopt -s nullglob
migration_files=("${MIGRATIONS_DIR}"/*.sql)
shopt -u nullglob

if [ "${#migration_files[@]}" -eq 0 ]; then
  echo "FAIL: no *.sql migration files found in ${MIGRATIONS_DIR}" >&2
  exit 1
fi

count=0
while IFS= read -r base; do
  case "${base}" in
    001_baseline.deferred.sql) continue ;;
    *_*.sql) ;;
    *) continue ;;
  esac
  sum="$(sha256sum "${MIGRATIONS_DIR}/${base}" | awk '{print $1}')"
  printf 'go/internal/storage/postgres/migrations/%s\t%s\n' "${base}" "${sum}" >>"${tmp_file}"
  count=$((count + 1))
done < <(for f in "${migration_files[@]}"; do basename "$f"; done | LC_ALL=C sort)

if [ "${count}" -eq 0 ]; then
  echo "FAIL: no NNN_*.sql migration files found in ${MIGRATIONS_DIR}" >&2
  exit 1
fi

mv "${tmp_file}" "${OUT_FILE}"
echo "Wrote ${count} schema-floor migration entries to ${OUT_FILE} (source: eshu@${source_rev})"
