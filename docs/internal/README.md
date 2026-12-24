# Internal engineering records

These pages are archived internal engineering records from building
`eshu-api`: per-lane census and design decisions (`decisions/`), latency
and benchmark evidence (`*-latency.md`, `transport-131-benchmark.md`),
the extraction parity and provenance records (`parity.md`,
`provenance.md`), the scope statements (`skeleton.md`,
`satellite-scope.md`), and the auth-G2 L2 rollout preflight.

They are not part of the public developer navigation. For running,
configuring, or contributing to `eshu-api`, start at the
[documentation index](../README.md).

Some of these files are test and CI inputs, not only prose. In
particular, `provenance.md` is read by `api/version_test.go` and
`api/d7_pins_upstream_test.go`, and the CI path filter in
`.github/workflows/ci.yml` names it. Move it only together with those
references.
