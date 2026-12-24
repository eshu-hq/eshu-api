# Secrets/IAM graph-leg errors (posture-summary, #271)

Companion to [secrets-iam-census.md](secrets-iam-census.md) ("Error
shapes"). It records the arbiter ruling on the `CoreGraphError` text
bridge (`internal/graphread/query_runner.go`) and the answer to the
ruling's deadline question. Code citations without a repo path are in
`internal/query/` of the pinned `github.com/eshu-hq/eshu/go`
v0.0.0-20261202222436-ee2db95fe2ec (`secrets/` for the handler files).

## Arbiter ruling: the text bridge

- The `CoreGraphError` text bridge is accepted for the flag-ON live
  claim of posture-summary and of `iac/resources`. The sentinel-export
  DEFER no longer gates those two; the impact lane's gate is
  unchanged. No upstream pin bump is made for this.
- The sentinel export retires the bridge at the next coreserve bump
  made for another reason.
- Drift guard, run on every coreserve pin bump: the 503/504/500
  status-class tests through the real pinned handler and the real
  `QueryRunner` (`api/secretsiam_summary_parity_test.go`:
  `TestSecretsIAMSummaryStatusClasses` and
  `TestSecretsIAMSummaryParityEmptyAndFailures`). If a bump renames
  core's public graph texts, those tests fail instead of the lane
  silently turning 503/504 into 500.

## Deadlines inside the graph leg

Question from the ruling: can the seam's 30 s request budget expire
inside the graph leg, and what does each side answer?

Yes. The PG legs carry no handler timeout, so five slow summary
statements can use most of the budget, and the graph leg then starts
with little left. The handler also bounds its five graph statements
with its own 10 s deadline (`grant_posture.go:19`, a plain
`context.WithTimeout`). Either one is a plain caller deadline to the
graph reader.

Pinned core: `Neo4jReader.runRead` derives its read context from the
handler's context (`neo4j_read_policy.go:203-229`). `graphReadResult`
checks the parent first (`:377-392`): a parent deadline without the
bounded-budget cause (`querycontract.IsBoundedGraphReadDeadline`) is
`caller_deadline` and returns a raw `context.DeadlineExceeded`.
`mapGraphReadHTTPError` (`querycontract/graphreaderr.go:218-258`) does
not map a raw `context.DeadlineExceeded`, so `writeSecretsReadFailure`
(`handler_tracing.go:45-50`) writes the fixed 500
`secrets/IAM S3 external-principal grant posture query failed`.
The pinned reader tests prove the parent-first order:
`TestNeo4jReaderParentDeadlineDoesNotRecordPolicyDeadlineOutcome`
(`neo4j_read_policy_telemetry_test.go`),
`TestNeo4jReaderParentDeadlineWinsWithoutGraphDeadlineClassification`,
`TestNeo4jReaderParentDeadlineWinsIfBackendReturnsRowsAfterCancellation`
(`neo4j_read_policy_test.go`), and
`TestNeo4jReaderShorterCallerDeadlineInsideBoundedCtxClassifiesAsCallerDeadline`.
Core answers 504 only for its own statement budget, its bounded
graph-read budget, or a server-side transaction timeout.

Arbiter ruling (binding): dest mirrors core on the findings lane. The
findings runner is the shared `QueryRunner` derived by
`graphread.QueryRunner.ForFindingsLane`
(`WithSpanName(graphread.FindingsSpanName).WithCoreCallerDeadline()`),
which `cmd/eshu-api/findings_boot.go` and the secrets/IAM and IaC test
fakes all call, so a fake cannot drift from the served policy. Its `classifyCore` consults the
caller's context first, as core does: an expired plain caller deadline
returns the raw `context.DeadlineExceeded`, and the pinned handler
writes the same fixed 500 as core. A deadline whose cause is core's
bounded budget text (`bounded graph read budget expired`) is not
plain. The runner's own 10 s statement budget, the bounded budget, and
a server-side timeout keep the bridged deadline face (504).

So on posture-summary:

- The seam budget or the handler's 10 s bound expiring in the graph
  leg answers the fixed 500, no `Retry-After`. The library wrote, so
  the seam's own budget 503 does not fire. Pinned by
  `TestSecretsIAMSummaryBudgetExpiresInGraphLeg` (50 ms seam budget)
  and `TestSecretsIAMSummaryHandlerBoundExpiresInGraphLeg` (default
  budget, the handler's 10 s bound) in
  `api/secretsiam_summary_zero_test.go`.
- The handler's 10 s bound is created before the runner's 10 s read
  context, so the runner's budget never expires first on this route.
  A 504 is possible only when the server's transaction-timeout error
  wins the race against the parent check, on both sides.
- The runner policy is pinned in
  `internal/graphread/query_runner_deadline_test.go` and
  `internal/graphread/query_runner_parent_test.go` (rows returned
  after the caller ended are dropped for the caller's verdict, a
  caller cancel stays the raw `context.Canceled`, the runner's own
  budget expiring in the slot wait is the 504 face, and a text guard
  on core's bounded-budget cause), and the boot
  wiring in `TestFindingsOpenGraphKeepsCallerDeadlineRaw`
  (`cmd/eshu-api/findings_graph_boot_test.go`).

The default runner is unchanged: the impact and repositories lanes
still bridge a plain caller deadline to 504
(`api/impact_wait_bound_test.go`,
`TestImpactQueuedLegDeadline504ByteEqual`). The DEFER on
`CoreGraphError` names the follow-up, `eshu-hq/eshu-api#713`:
parent-first must become the default there before their flag-ON live
claim.

The 30 s budget has no core counterpart: core has no request budget.
