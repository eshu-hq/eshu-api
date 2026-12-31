# Internal engineering records

These pages hold durable internal engineering records for `eshu-api`:
contract provenance pins (`provenance.md`), architectural scope statements
(`skeleton.md`, `satellite-scope.md`), and the auth-G2 L2 rollout
preflight guide (`auth-g2-l2-preflight.md`). Architecture Decision Records
live under [`docs/decisions/`](../decisions/README.md).

They are not part of the public developer navigation. For running,
configuring, or contributing to `eshu-api`, start at the
[documentation index](../README.md).

Some of these files are test and CI inputs, not only prose. In
particular, `provenance.md` is read by `api/version_test.go` and
`api/d7_pins_upstream_test.go`, and the CI path filter in
`.github/workflows/ci.yml` names it. Move it only together with those
references.
