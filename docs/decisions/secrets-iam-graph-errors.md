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
with little left. When the budget (or the handler's own 10 s
grant-posture bound, `grant_posture.go:19`, a plain
`context.WithTimeout`) expires while a graph statement runs:

- dest: `QueryRunner.classifyCore` sees the expired read context and
  returns the bridged deadline face, so the pinned handler writes its
  504 graph-deadline envelope. The library wrote, so the seam's own
  budget 503 does not fire. Pinned by
  `TestSecretsIAMSummaryBudgetExpiresInGraphLeg`.
- pinned core: `Neo4jReader.runRead` derives its read context from
  the handler's context (`neo4j_read_policy.go:203-229`).
  `graphReadResult` checks the parent first (`:377-392`): a parent
  deadline without the bounded-budget cause is `caller_deadline` and
  returns a raw `context.DeadlineExceeded`. `mapGraphReadHTTPError`
  (`querycontract/graphreaderr.go:218-258`) does not map a raw
  `context.DeadlineExceeded`, so `writeSecretsReadFailure`
  (`handler_tracing.go:45-50`) writes the fixed 500
  `… S3 external-principal grant posture query failed`.
  The read context never outlives the handler's 10 s parent, so on
  this route core answers a graph timeout with 500. 504 is possible
  only when the server's transaction-timeout error wins the race
  against the parent context check (`:405-411`).

So for a graph leg that outlives its deadline, dest answers 504 where
core answers 500, almost always. This is a known status divergence in
the graph-timeout class only; every other class stays byte-equal.
The 30 s budget has no core counterpart: core has no request budget.
Whether to make dest mirror core's caller-deadline 500 is an open
decision for the lane owner. Changing `classifyCore` would also move
the impact lane, whose seam budget is a parent deadline too.
