#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2025-2026 eshu-hq
set -euo pipefail

unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY \
	GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_NAMESPACE

script="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/prepush-go-test.sh"
tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT

repo="${tmp}/repo"
mkdir -p "${repo}/pkg"
git -C "${repo}" init -q -b main
git -C "${repo}" config user.name "Test"
git -C "${repo}" config user.email "test@example.com"

cat <<'GO' > "${repo}/go.mod"
module example.com/testmod

go 1.22
GO
cat <<'GO' > "${repo}/pkg/a.go"
package pkg

func Add(a, b int) int { return a + b }
GO
cat <<'GO' > "${repo}/pkg/a_test.go"
package pkg

import "testing"

func TestAdd(t *testing.T) {
	if Add(1, 2) != 3 {
		t.Fatal("bad sum")
	}
}
GO

git -C "${repo}" add .
git -C "${repo}" commit -q -m "base"
base_sha="$(git -C "${repo}" rev-parse HEAD)"

# 1. Passing edit + stamp creation + stamp hit on rerun
cat <<'GO' > "${repo}/pkg/a.go"
package pkg

func Add(a, b int) int { return a + b + 0 }
GO
git -C "${repo}" add pkg/a.go
git -C "${repo}" commit -q -m "change"

out1="$(cd "${repo}" && ESHU_PRE_PUSH_BASE="${base_sha}" bash "${script}" --with-fmt)"
[[ "${out1}" == *"vetting and testing 1 package(s)"* ]] || { echo "FAIL run1: ${out1}" >&2; exit 1; }

out2="$(cd "${repo}" && ESHU_PRE_PUSH_BASE="${base_sha}" bash "${script}" --with-fmt)"
[[ "${out2}" == *"skipping duplicate run"* ]] || { echo "FAIL run2 stamp hit: ${out2}" >&2; exit 1; }

# 2. Edit after pass invalidates stamp and catches unformatted Go with --with-fmt
printf 'package pkg\nfunc Add(a,b int) int {return a+b}\n' > "${repo}/pkg/a.go"
if (cd "${repo}" && ESHU_PRE_PUSH_BASE="${base_sha}" bash "${script}" --with-fmt >/dev/null 2>&1); then
	echo "FAIL expected --with-fmt to reject unformatted file" >&2
	exit 1
fi

# 3. Failing test blocks push
cat <<'GO' > "${repo}/pkg/a.go"
package pkg

func Add(a, b int) int { return 0 }
GO
if (cd "${repo}" && ESHU_PRE_PUSH_BASE="${base_sha}" bash "${script}" >/dev/null 2>&1); then
	echo "FAIL expected failing test to fail hook" >&2
	exit 1
fi

# 4. Logged bypass exits 0 with stderr notice
err="$(cd "${repo}" && ESHU_SKIP_PREPUSH_GO_TEST=1 ESHU_PRE_PUSH_BASE="${base_sha}" bash "${script}" 2>&1)"
[[ "${err}" == *"bypassed via ESHU_SKIP_PREPUSH_GO_TEST=1"* ]] || { echo "FAIL bypass msg: ${err}" >&2; exit 1; }

echo "test-prepush-go-test: PASS"
