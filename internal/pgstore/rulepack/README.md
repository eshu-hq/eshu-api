# internal/pgstore/rulepack

Read-only PostgreSQL store for `public.rule_pack_registry`,
`public.admission_decisions`, and repeatable-read `fact_records` snapshots
(with delta-overlay support) backing `internal/query/rulepack`.
