# Admin P0 census — frozen baseline (22 operations)

**Status** — Frozen baseline, docs-only. This record observes the
current dispatch lanes; it changes no behavior and authorizes no
migration. Any lane move after this census must diff against this
table and update it in the same change.

**Baseline identity** — branch `drive/admin-p0-census-69`, HEAD
`b9611793f70859c21046eb2e8008e1cbe68e1849` ("Merge pull request #166
from eshu-hq/docs/adr-0002-compute-ownership"). Served-spec snapshot:
`spec_sha256 a4a940d979beda142ad81d401f60136f7ab08ad7ea75527125ef2592cc1c2c7a`
at that baseline HEAD (the D7 re-pin to core `1b0fb89a56` in
`eshu-hq/eshu-api#535` moved it to
`17868179ebea51a8a8445c6e856f1c63657e7f4d5e2dd987caf22a2294798f22`;
`openapi/spec_snapshot.json` carries the current value),
`served 279`, `mounted 284`, `disclosed_absent 5`
(`openapi/spec_snapshot.json:1-5` region; metadata keys verified by
parse).

## Census scope and numbering basis

The census covers the 22 operations under `/api/v0/admin/`: the 3
GETs (census #169–171) and the 19 POSTs (census #318–336). Census
numbers are assigned sequentially in `served_operations` order —
GETs at `openapi/spec_snapshot.json:8-10`, POSTs at
`openapi/spec_snapshot.json:157-175`. The counts reconcile exactly:
3 `GET /api/v0/admin/...` entries and 19 `POST /api/v0/admin/...`
entries in the snapshot; 3 + 19 = 22. The snapshot itself carries no
numeric IDs, so the #169–171 / #318–336 labels are census-local,
bound to snapshot order by this document.

Out of scope (disclosed, not silent): the 8 non-`/api/v0/admin/`
routes in the same D3 wave (6 `auth/admin` / `auth/local` GETs and 2
`auth/admin/audit` GETs, `api/d3_wave.go:102-109`), and all
`auth/admin` mutations. They do not appear in the 22-row table.

## The two lanes (definitions)

- **d3ReadGate-gated** — registered as
  `s.d3ReadGate(http.HandlerFunc(s.serveD3Terminated))`
  (`api/router.go:132` in the D3 loop, `api/router.go:142` in the
  trio loop). A valid shared key terminates natively; a non-key
  Bearer or session-cookie-shaped Cookie relays explicitly;
  credential-less and junk-cookie callers get the standing 401
  (`api/d3_terminate.go:121-167`). Terminated calls forward at
  `api/d3_terminate.go:96` (`forwardToCore(s, w, r, viaNative)`);
  explicit relays forward at `api/d3_terminate.go:185` (`viaRelay`).
  Family authorizer: `authorizeD3SharedKey`
  (`api/d3_terminate.go:48-50`), invoked in `serveD3TerminatedAs`
  (`api/d3_terminate.go:84`).
- **d3ReadGate-gated, locally terminated (#171, #335, #324, #325, #326, #319, #332, #170)** —
  the tuning-report GET (#171), the work-items query POST (#335),
  the dead-letters query POST (#324), the decisions query POST
  (#325), the input-invalid-facts query POST (#326), the
  poisoned-links query POST (#319), the replay-events query POST
  (#332), and the reindex-progress GET (#170) keep the d3ReadGate
  credential matrix above but terminate
  locally, each registered on its own anchor ahead of the D3 loops:
  - #171: `s.registerAdminTuningReport`, `api/router_admin.go:19`;
    route const and handler `api/admin_tuning_terminate.go:52-110`.
    Shared-key calls serve the pinned apilib static body
    (`apilibadmin.WriteTuningReport`,
    `api/admin_tuning_terminate.go:109`) filing `local_ok` on the
    native lane (`api/admin_tuning_terminate.go:108`) with zero core
    and zero store contact.
  - #335: `s.registerAdminWorkItemsQuery`, `api/router_admin.go:22`;
    route const (`api/admin_workitems_terminate.go:57`), server
    store field (`api/server.go:33`), `WithWorkItemStore` option
    (`api/admin_workitems_terminate.go:59-67`), and handler
    (`api/admin_workitems_terminate.go:69-128`). Shared-key calls
    serve the pinned apilib bounded-list body
    (`apilibadmin.ServeWorkItemsQuery`,
    `api/admin_workitems_terminate.go:127`) filing `local_ok` on
    the native lane (`api/admin_workitems_terminate.go:126`) with
    zero core contact, read through the reader-role PG store
    (`internal/adminread`: bounded SELECT on `fact_work_items`,
    SELECT-only grant). A missing store answers the apilib local
    503 (never a forward); a failed store answers the fixed 500.
  - #324: `s.registerAdminDeadLettersQuery`, `api/router_admin.go:25`;
    route const (`api/admin_deadletters_terminate.go:76`), server
    store field (`api/server.go:34-38`), `WithDeadLetterStore`
    option (`api/admin_deadletters_terminate.go:90-97`), and handler
    (`api/admin_deadletters_terminate.go:99-163`). Shared-key calls
    first validate the required limit (1-500) and timeout_ms
    (1-30000) dest-side with the core-identical 400 details
    (`api/admin_deadletters_terminate.go:173-230`), then serve the
    pinned apilib bounded-list body
    (`apilibadmin.ServeDeadLettersQuery`,
    `api/admin_deadletters_terminate.go:162`) filing `local_ok` on
    the native lane (`api/admin_deadletters_terminate.go:159`) with
    zero core contact, read through the reader-role PG store
    (`internal/adminread/deadletters.go`: bounded SELECT joining
    `fact_work_items` to `ingestion_scopes` for the collector kind,
    SELECT-only grants on both). The timeout also bounds the store
    call through the request context. A missing store answers the
    apilib local 503 (never a forward); a failed store answers the
    fixed 500.
  - #325: `s.registerAdminDecisionsQuery`, `api/router_admin.go:28`;
    route const (`api/admin_decisions_terminate.go:65`), server
    store field (`api/server.go:43`), `WithDecisionStore` option
    (`api/admin_decisions_terminate.go:72-76`), and handler
    (`api/admin_decisions_terminate.go:103-139`). Shared-key calls
    serve the pinned apilib bounded-list body with its per-decision
    evidence fan-out (`apilibadmin.ServeDecisionsQuery`,
    `api/admin_decisions_terminate.go:139`) filing `local_ok` on
    the native lane (`api/admin_decisions_terminate.go:138`) with
    zero core contact, read through the reader-role PG store
    (`internal/adminread/decisions.go`: bounded SELECTs on
    `projection_decisions` plus `projection_decision_evidence`,
    SELECT-only grants on both). The required repository_id and
    source_run_id validate inside the pinned apilib with the
    core-identical 400; an absent limit defaults to 100, like core.
    A missing store answers the apilib local 503 (never a forward);
    a failed store answers the fixed 500.
  - #326: `s.registerAdminInputInvalidFactsQuery`,
    `api/router_admin.go:31`; route const
    (`api/admin_inputinvalid_terminate.go:73`), server store field
    (`api/server.go:49`), `WithInputInvalidStore` option
    (`api/admin_inputinvalid_terminate.go:88-91`), and handler
    (`api/admin_inputinvalid_terminate.go:120-163`). Shared-key
    calls first validate the required limit (1-500) and timeout_ms
    (1-30000) dest-side with the core-identical 400 details
    (`api/admin_inputinvalid_terminate.go:173-217`), then serve the
    pinned apilib bounded-list body
    (`apilibadmin.ServeInputInvalidFactsQuery`,
    `api/admin_inputinvalid_terminate.go:162`) filing `local_ok` on
    the native lane (`api/admin_inputinvalid_terminate.go:159`)
    with zero core contact, read through the reader-role PG store
    (`internal/adminread/inputinvalid.go`: bounded SELECT on
    `reducer_input_invalid_facts` joined to `ingestion_scopes` for
    the scope authorization, SELECT-only grants on both). The
    required scope_id and generation_id validate inside the pinned
    apilib with the core-identical 400. The timeout also bounds the
    store call through the request context. A missing store answers
    the apilib local 503 (never a forward); a failed store answers
    the fixed 500.
  - #319: `s.registerAdminPoisonedLinksQuery`,
    `api/router_admin.go:34`; route const
    (`api/admin_poisonedlinks_terminate.go:78`), server store field
    (`api/server.go:66`), `WithPoisonedLinksStore` option
    (`api/admin_poisonedlinks_terminate.go:93-96`), and handlers
    (`api/admin_poisonedlinks_terminate.go:113-115`,
    `api/admin_poisonedlinks_terminate.go:125-168`). Shared-key
    calls first validate the required limit (1-500) and timeout_ms
    (1-30000) dest-side with the core-identical 400 details
    (`api/admin_poisonedlinks_terminate.go:178-222`), then serve the
    pinned apilib bounded-list body
    (`apilibadmin.ServePoisonedLinksQuery`,
    `api/admin_poisonedlinks_terminate.go:167`) filing `local_ok` on
    the native lane (`api/admin_poisonedlinks_terminate.go:164`)
    with zero core contact, read through the reader-role PG store
    (`internal/adminread/poisonedlinks.go`: bounded SELECT on
    `changed_since_scope_cursor` joined to `ingestion_scopes` for
    the scope authorization, SELECT-only grants on both). The
    optional status validates inside the pinned apilib with the
    core-identical 400, and the forward keyset cursor carries the
    core-exact boundary (`scope_id` strictly greater than the last
    page). The timeout also bounds the store call through the
    request context. A missing store answers the apilib local 503
    (never a forward); a failed store answers the fixed 500.
  - #332: `s.registerAdminReplayEventsQuery`,
    `api/router_admin.go:37`; route const
    (`api/admin_replayevents_terminate.go:64`), server store field
    (`api/server.go:72`), `WithReplayEventStore` option
    (`api/admin_replayevents_terminate.go:71-74`), and handlers
    (`api/admin_replayevents_terminate.go:90-92`,
    `api/admin_replayevents_terminate.go:102-135`). Shared-key
    calls serve the pinned apilib bounded-list body
    (`apilibadmin.ServeReplayEventsQuery`,
    `api/admin_replayevents_terminate.go:134`) filing `local_ok`
    on the native lane (`api/admin_replayevents_terminate.go:133`)
    with zero core contact, read through the reader-role PG store
    (`internal/adminread/replayevents.go`: bounded SELECT on
    `fact_replay_events`, SELECT-only grant). Core requires no
    fields on this read; an absent limit defaults to 100 inside
    the pinned apilib, like core. A missing store answers the
    apilib local 503 (never a forward); a failed store answers
    the fixed 500.
  - #170: `s.registerAdminReindexProgress`, `api/router_admin.go:40`;
    route const (`api/admin_reindex_progress_terminate.go:68`),
    server store field (`api/server.go:73-78`), `WithReindexProgress`
    option (`api/admin_reindex_progress_terminate.go:70-78`), and
    handler (`api/admin_reindex_progress_terminate.go:90-140`).
    Shared-key calls serve the pinned apilib progress body
    (`apilibadmin.ServeReindexProgress`,
    `api/admin_reindex_progress_terminate.go:139`) filing `local_ok`
    on the native lane
    (`api/admin_reindex_progress_terminate.go:138`) with zero core
    contact, read through the reader-role PG store
    (`internal/adminread/reindexprogress.go`: one bounded SELECT per
    progress input — fleet watermark, per-repository watermarks,
    per-scope stored full plus active generation — SELECT-only
    grants on all four tables). The apilib validates scope_id and
    fleet_requested_at dest-side with the core-identical 400s. A
    missing store answers the apilib local 503 (never a forward); a
    failed store answers the fixed 500.
  All eight keep foreign-class explicit relay on the untouched gate
  and the standing 401 for credential-less callers. Family
  authorizer for all eight: the shared `authorizeD3SharedKey` trust
  root (`api/d3_terminate.go:48-50`), judged in
  `serveAdminTuningTerminatedAs` (`api/admin_tuning_terminate.go:93`),
  `serveAdminWorkItemsTerminatedAs`
  (`api/admin_workitems_terminate.go:95-128`),
  `serveAdminDeadLettersTerminatedAs`
  (`api/admin_deadletters_terminate.go:122-163`),
  `serveAdminDecisionsTerminatedAs`
  (`api/admin_decisions_terminate.go:103-139`),
  `serveAdminInputInvalidFactsTerminatedAs`
  (`api/admin_inputinvalid_terminate.go:120-163`),
  `serveAdminPoisonedLinksTerminatedAs`
  (`api/admin_poisonedlinks_terminate.go:125-168`),
  `serveAdminReplayEventsTerminatedAs`
  (`api/admin_replayevents_terminate.go:102-135`), and
  `serveAdminReindexProgressTerminatedAs`
  (`api/admin_reindex_progress_terminate.go:106-140`).
- **RequireAuth-native** — registered as
  `RequireAuth(s.apiKey, http.HandlerFunc(s.<family>WriteThrough))`
  (`RequireAuth` defined at `api/auth.go:189`; cited read-only, not
  edited by this step). No credential-class relay: non-key callers
  fail `RequireAuth`; keyed callers reach the family authorizer and
  the family's single `forwardToCore(..., viaNative)` site.
- Both lanes end at `forwardToCore`, defined once at
  `api/dispatch.go:252`. Every row below also registers a
  trailing-slash twin on the same handler (never-split rule); the
  table cites the primary registration line and the twin follows on
  the next line in each case.

## Frozen baseline table — 3 GETs (#169–171)

#169 is the remaining Gap 02 wave route: wave entry
`api/d3trio_wave.go:69` (`Serve: d3ServeGated`), registered by the
loop at `api/router.go:141-146` via `s.d3ReadGate`
(`api/router.go:143`), whose terminal is the flag switch
`s.d3TrioTerminal(entry)` (#169 R2b, P0 block below). #171 promoted to its own native lane in
eshu-hq/eshu-api#171 and #170 in eshu-hq/eshu-api#170 (no wave
entries; anchors `api/router_admin.go:19` and `api/router_admin.go:40`).
Contract record:
`contracts/d3-admin-reads.md:26-42`, `:98-99` (Gap 02 pins v0, no D1
`ReadStore` claim); the #171 termination proof lives in
`api/admin_tuning_terminate_test.go` (P-FLOW zero-core case, census
`AssertNoCorePath`, byte-identical body pin).

| # | Operation | Lane | Wave entry | Registration | forwardToCore site |
| --- | --- | --- | --- | --- | --- |
| 169 | `GET /api/v0/admin/delta-union/completeness` | d3ReadGate-gated; flag-gated local compute (`ESHU_API_DELTA_UNION_COMPUTE`, default OFF) | `api/d3trio_wave.go:69` (kept) | `api/router.go:141-146` via `s.d3ReadGate` + `s.d3TrioTerminal(entry)` (`api/router.go:143`, terminal `serveAdminDeltaUnionRouted`, `api/delta_union_compute.go:109`) | OFF: unchanged, `api/d3_terminate.go:96` (`viaNative`); ON, shared-key class: none — local `apilibadmin.ServeDeltaUnionCompleteness` (`api/delta_union_compute.go:166`) over the reader + graph runner (`local_ok` / `local_503` / `local_retryable_503`); foreign classes relay `api/d3_terminate.go:185` either way (P0 block below) |
| 170 | `GET /api/v0/admin/reindex/progress` | d3ReadGate-gated, locally terminated | none (promoted; `api/admin_reindex_progress_terminate.go:68`) | `api/router_admin.go:40` via `s.d3ReadGate` + `serveAdminReindexProgressTerminated` | none — local `apilibadmin.ServeReindexProgress` (pinned apilib v0.5.0, no replace) on the reader-role store (`local_ok`); scope_id/fleet_requested_at enforced dest-side with core-identical 400s; foreign classes relay `api/d3_terminate.go:185` |
| 171 | `GET /api/v0/admin/shared-projection/tuning-report` | d3ReadGate-gated, locally terminated | none (promoted; `api/admin_tuning_terminate.go:52`) | `api/router_admin.go:19` via `s.d3ReadGate` + `serveAdminTuningTerminated` | none — local `apilibadmin.WriteTuningReport` (`local_ok`); foreign classes relay `api/d3_terminate.go:185` |

## Frozen baseline table — 19 POSTs (#318–336)

### D3-gated query POSTs (3 of 19)

Wave entries in `d3Wave` (`Serve: d3ServeGated`,
`api/d3_wave.go:70`), registered by the loop at
`api/router.go:130-134` through `s.d3ReadGate` (`api/router.go:132`).
Same forward sites as the GETs. Contract rows:
`contracts/d3-admin-reads.md:98` (Admin, 6 POSTs — the record still
lists the pre-promotion six; 0 remain on the wave, work-items
promoted in #335, dead-letters in #324, decisions in #325,
input-invalid-facts in #326, poisoned-links in #319, and
replay-events in #332) and
`contracts/d3-admin-reads.md:102` (TerminalFailure, 2 POSTs).

| # | Operation | Lane | Wave entry | Registration | forwardToCore site |
| --- | --- | --- | --- | --- | --- |
| 319 | `POST /api/v0/admin/changed-since/poisoned-links/query` | d3ReadGate-gated, locally terminated | none (promoted; `api/admin_poisonedlinks_terminate.go:78`) | `api/router_admin.go:34` via `s.d3ReadGate` + `serveAdminPoisonedLinksTerminated` | none — local `apilibadmin.ServePoisonedLinksQuery` (pinned apilib v0.5.0, no replace) on the reader-role store (`local_ok`); required limit+timeout_ms enforced dest-side with core-identical 400s, optional status enforced in the apilib with the core-identical 400; forward keyset cursor carries the core-exact boundary through the reader store; foreign classes relay `api/d3_terminate.go:185` |
| 321 | `POST /api/v0/admin/collector-failures/acknowledgements/query` | d3ReadGate-gated; flag-gated local compute (`ESHU_API_COLLECTOR_ACKS_QUERY_COMPUTE`, default OFF) | `api/d3_wave.go:110` (kept) | `api/router.go:130-134` via `s.d3ReadGate` + `s.d3WaveTerminal(entry)` (`api/router.go:132`, terminal `serveAdminCollectorAcksRouted`, `api/collector_acks_compute.go:101`) | OFF: unchanged, `api/d3_terminate.go:96` (`viaNative`); ON, shared-key class: none — local `apilibadmin.ServeAcknowledgementsQueryGated` (`api/collector_acks_compute.go:142`) over the primary-only reader (`local_ok` / `local_503`); foreign classes relay `api/d3_terminate.go:185` either way (#321 P0 block below) |
| 322 | `POST /api/v0/admin/collector-failures/query` | d3ReadGate-gated; flag-gated local compute (`ESHU_API_COLLECTOR_FAILURES_QUERY_COMPUTE`, default OFF) | `api/d3_wave.go:111` (kept) | `api/router.go:130-134` via `s.d3ReadGate` + `s.d3WaveTerminal(entry)` (`api/router.go:132`, terminal `serveAdminCollectorFailuresRouted`, `api/collector_failures_compute.go:98`) | OFF: unchanged, `api/d3_terminate.go:96` (`viaNative`); ON, shared-key class: none — local `apilibadmin.ServeCollectorFailuresQueryGated` (`api/collector_failures_compute.go:139`) over the primary-only reader (`local_ok` / `local_503`); foreign classes relay `api/d3_terminate.go:185` either way (#322 P0 block below) |
| 324 | `POST /api/v0/admin/dead-letters/query` | d3ReadGate-gated, locally terminated | none (promoted; `api/admin_deadletters_terminate.go:76`) | `api/router_admin.go:25` via `s.d3ReadGate` + `serveAdminDeadLettersTerminated` | none — local `apilibadmin.ServeDeadLettersQuery` (pinned apilib v0.5.0, no replace) on the reader-role store (`local_ok`); required limit+timeout_ms enforced dest-side with core-identical 400s; updated_after/updated_before validated dest-side and applied through the reader-store core-exact range; foreign classes relay `api/d3_terminate.go:185` |
| 325 | `POST /api/v0/admin/decisions/query` | d3ReadGate-gated, locally terminated | none (promoted; `api/admin_decisions_terminate.go:65`) | `api/router_admin.go:28` via `s.d3ReadGate` + `serveAdminDecisionsTerminated` | none — local `apilibadmin.ServeDecisionsQuery` (pinned apilib v0.5.0, no replace) on the reader-role store (`local_ok`); required repository_id+source_run_id enforced in the apilib with core-identical 400s, absent limit defaults to 100 like core; per-decision evidence fan-out through the reader-store core-exact SELECT; foreign classes relay `api/d3_terminate.go:185` |
| 326 | `POST /api/v0/admin/input-invalid-facts/query` | d3ReadGate-gated, locally terminated | none (promoted; `api/admin_inputinvalid_terminate.go:73`) | `api/router_admin.go:31` via `s.d3ReadGate` + `serveAdminInputInvalidFactsTerminated` | none — local `apilibadmin.ServeInputInvalidFactsQuery` (pinned apilib v0.5.0, no replace) on the reader-role store (`local_ok`); required limit+timeout_ms enforced dest-side with core-identical 400s, required scope_id+generation_id enforced in the apilib with the core-identical 400; foreign classes relay `api/d3_terminate.go:185` |
| 332 | `POST /api/v0/admin/replay-events/query` | d3ReadGate-gated, locally terminated | none (promoted; `api/admin_replayevents_terminate.go:64`) | `api/router_admin.go:37` via `s.d3ReadGate` + `serveAdminReplayEventsTerminated` | none — local `apilibadmin.ServeReplayEventsQuery` (pinned apilib v0.5.0, no replace) on the reader-role store (`local_ok`); core requires no fields, absent limit defaults to 100 in the apilib like core; foreign classes relay `api/d3_terminate.go:185` |
| 335 | `POST /api/v0/admin/work-items/query` | d3ReadGate-gated, locally terminated | none (promoted; `api/admin_workitems_terminate.go:57`) | `api/router_admin.go:22` via `s.d3ReadGate` + `serveAdminWorkItemsTerminated` | none — local `apilibadmin.ServeWorkItemsQuery` on the reader-role store (`local_ok`); foreign classes relay `api/d3_terminate.go:185` |

### RequireAuth-native mutation POSTs (11 of 19)

| # | Operation | Lane | Route definition | Registration | forwardToCore site | Family authorizer |
| --- | --- | --- | --- | --- | --- | --- |
| 318 | `POST /api/v0/admin/backfill` | RequireAuth-native (D7 tier-C) | `api/d7.go:36`; listed `api/d7.go:44-49` | `api/router.go:85-88` loop over `d7Routes`, `RequireAuth(... s.d7WriteThrough)` | `api/d7.go:148` in `d7WriteThroughAs` (`api/d7.go:126-149`) | `authorizeD7Admin` `api/d7.go:159-161`, checked `api/d7.go:136` |
| 320 | `POST /api/v0/admin/collector-failures/acknowledge` | RequireAuth-native (tier C-a) | `api/terminalfailure.go:17` | `api/native_singles.go:51-52` via `registerNativeSingles` (called `api/router.go:53`) | `api/terminalfailure.go:73` | `authorizeTerminalFailureAdmin` `api/terminalfailure.go:84-86`, checked `api/terminalfailure.go:68` |
| 323 | `POST /api/v0/admin/dead-letter` | RequireAuth-native (D7 tier-C) | `api/d7.go:37`; listed `api/d7.go:44-49` | `api/router.go:85-88` | `api/d7.go:148` | `authorizeD7Admin` `api/d7.go:159-161`, checked `api/d7.go:136` |
| 327 | `POST /api/v0/admin/recover-generations` | RequireAuth-native (tier C-c2) | `api/recovery.go:30`; listed `api/recovery.go:35-40` | `api/router.go:89-92` loop over `recoveryRoutes`, `RequireAuth(... s.recoveryWriteThrough)` | `api/recovery.go:104` | `authorizeRecoveryAdmin` `api/recovery.go:115-117`, checked `api/recovery.go:99` |
| 328 | `POST /api/v0/admin/refinalize` | RequireAuth-native (tier C-c2) | `api/recovery.go:29`; listed `api/recovery.go:35-40` | `api/router.go:89-92` | `api/recovery.go:104` | `authorizeRecoveryAdmin` `api/recovery.go:115-117`, checked `api/recovery.go:99` |
| 329 | `POST /api/v0/admin/reindex` | RequireAuth-native (D7 tier-C) | `api/d7.go:38`; listed `api/d7.go:44-49` | `api/router.go:85-88` | `api/d7.go:148` | `authorizeD7Admin` `api/d7.go:159-161`, checked `api/d7.go:136` |
| 330 | `POST /api/v0/admin/reopen` | RequireAuth-native (tier C-c2) | `api/recovery.go:28`; listed `api/recovery.go:35-40` | `api/router.go:89-92` | `api/recovery.go:104` | `authorizeRecoveryAdmin` `api/recovery.go:115-117`, checked `api/recovery.go:99` |
| 331 | `POST /api/v0/admin/replay` | RequireAuth-native (tier C-c2) | `api/recovery.go:27`; listed `api/recovery.go:35-40` | `api/router.go:89-92` | `api/recovery.go:104` | `authorizeRecoveryAdmin` `api/recovery.go:115-117`, checked `api/recovery.go:99` |
| 333 | `POST /api/v0/admin/repository-retirements` | RequireAuth-native (tier C-a) | `api/retirement.go:15` | `api/native_singles.go:43-44` via `registerNativeSingles` (called `api/router.go:53`) | `api/retirement.go:60` | `authorizeRetirementAdmin` `api/retirement.go:70-72`, checked `api/retirement.go:55` |
| 334 | `POST /api/v0/admin/skip` | RequireAuth-native (D7 tier-C) | `api/d7.go:39`; listed `api/d7.go:44-49` | `api/router.go:85-88` | `api/d7.go:148` | `authorizeD7Admin` `api/d7.go:159-161`, checked `api/d7.go:136` |
| 336 | `POST /api/v0/admin/workflow-retire-unclaimed` | RequireAuth-native (writer) | `api/retireunclaimed.go:16` | `api/router.go:55-56` direct `mux.Handle`, `RequireAuth(... s.retireUnclaimedWriteThrough)` | `api/retireunclaimed.go:88` | `authorizeRetireUnclaimedAdmin` `api/retireunclaimed.go:99-101`, checked `api/retireunclaimed.go:76` |

Contract records for the native rows: D7 four —
`contracts/d7-admin-four.md:164-178` (routes inside `RequireAuth`,
tier-C dispatch only, not termination); recovery four — handler
record `api/recovery.go:10-25`; acknowledge —
`api/terminalfailure.go:10-17`; retirement — `api/retirement.go:10-15`;
retire-unclaimed — `api/retireunclaimed.go:10-16`.

## Reconciliation

- 22 = 3 d3ReadGate-gated (1 wave GET + 2 query POSTs) + 8
  d3ReadGate-gated, locally terminated (#171 no-store, #335, #324,
  #325, #326, #319, #332, and #170 reader-role PG) + 11 RequireAuth-native (4 D7 + 4
  recovery + acknowledge + retirement + retire-unclaimed). No census
  operation rides the generic byte-relay as its primary lane today;
  relay appears only as the d3ReadGate explicit-relay branch for
  unresolvable credential classes
  (`api/d3_terminate.go:175-186`), which #171, #335, #324, #325, #326, #319, #332,
  and #170 keep for their foreign classes.
- Every native handler passes `allScopes=true` today (e.g.
  `api/d7.go:115-117`, `api/recovery.go:81-83`,
  `api/terminalfailure.go:50-52`, `api/retirement.go:37-39`,
  `api/retireunclaimed.go:54-56`); every family deny branch is
  documented unreachable until a scoped/session resolver lands.
  Core re-judges every forwarded call as backstop on both lanes.
- Registration-order note (observed, not a defect claim): the
  recovery block comment sits at `api/router.go:72-78`, followed by
  the D7 comment directly above the D7 loop (`api/router.go:85-88`),
  while the recovery
  loop itself registers later, uncommented, at
  `api/router.go:89-92` — right after the D7 loop (the D8/D9 blocks
  moved to `api/router_auth.go` in #481 and mount at `api/router.go:71`
  via `s.registerAuthMounts`, ahead of both). Registration
  order in `routes()` for census rows is therefore: native singles
  (`api/router.go:53`) → retire-unclaimed
  (`api/router.go:55-56`) → D7 (`api/router.go:85-88`) →
  recovery (`api/router.go:89-92`) → `s.registerAdminLanes`
  (`api/router.go:112`; body in `api/router_admin.go`) → tuning-report
  anchor (`api/router_admin.go:19`) → work-items query anchor
  (`api/router_admin.go:22`) → dead-letters query anchor
  (`api/router_admin.go:25`) → decisions query anchor
  (`api/router_admin.go:28`) → input-invalid-facts query anchor
  (`api/router_admin.go:31`) → poisoned-links query anchor
  (`api/router_admin.go:34`) → replay-events query anchor
  (`api/router_admin.go:37`) → reindex-progress anchor
  (`api/router_admin.go:40`) → D3 wave
  (`api/router.go:130-134`) → D3 trio (`api/router.go:140-144`),
  all ahead of the generic
  proxy. Each anchor precedes the loops so a promoted route never
  falls through to a wave registration; the mux would panic on the
  duplicate pattern if the wave entry had not been deleted with the
  promotion.
- Wave-freeze tests pinning the gated tables exist by reference in
  the wave files (`TestD3WaveFrozen`, `api/d3_wave.go:101-111`;
  `TestD3TrioWaveFrozen`, `api/d3trio_wave.go:58-67`); the promoted
  tuning-report lane pins its own freeze in
  `api/admin_tuning_terminate_test.go`
  (`TestAdminTuningReportRouteFrozen`,
  `TestAdminTuningReportTerminatesLocally`), the promoted
  work-items lane pins its own freeze, parity, and zero-core proof
  in `api/admin_workitems_terminate_test.go`
  (`TestAdminWorkItemsRouteFrozen`,
  `TestAdminWorkItemsTerminatesLocally`,
  `TestAdminWorkItemsBoundedListParity`, `TestAdminWorkItemsProofRead`)
  and `api/admin_workitems_parity_test.go`
  (`TestAdminWorkItemsCensus`), the promoted dead-letters lane
  pins its own freeze, parity, and zero-core proof in
  `api/admin_deadletters_terminate_test.go`
  (`TestAdminDeadLettersRouteFrozen`,
  `TestAdminDeadLettersTerminatesLocally`,
  `TestAdminDeadLettersRequiredFieldsParity`,
  `TestAdminDeadLettersBoundedListParity`,
  `TestAdminDeadLettersProofRead`) and
  `api/admin_deadletters_parity_test.go`
  (`TestAdminDeadLettersCensus`), the promoted decisions lane pins
  its own freeze, parity, and zero-core proof in
  `api/admin_decisions_terminate_test.go`
  (`TestAdminDecisionsRouteFrozen`,
  `TestAdminDecisionsTerminatesLocally`,
  `TestAdminDecisionsRequiredFieldsParity`,
  `TestAdminDecisionsBoundedListParity`,
  `TestAdminDecisionsProofRead`) and
  `api/admin_decisions_parity_test.go`
  (`TestAdminDecisionsCensus`), the promoted input-invalid-facts
  lane pins its own freeze, parity, and zero-core proof in
  `api/admin_inputinvalid_terminate_test.go`
  (`TestAdminInputInvalidFactsRouteFrozen`,
  `TestAdminInputInvalidFactsTerminatesLocally`,
  `TestAdminInputInvalidFactsRequiredFieldsParity`,
  `TestAdminInputInvalidFactsBoundedListParity`,
  `TestAdminInputInvalidFactsProofRead`) and
  `api/admin_inputinvalid_parity_test.go`
  (`TestAdminInputInvalidFactsCensus`), the promoted replay-events
  lane pins its own freeze, parity, and zero-core proof in
  `api/admin_replayevents_terminate_test.go`
  (`TestAdminReplayEventsRouteFrozen`,
  `TestAdminReplayEventsTerminatesLocally`,
  `TestAdminReplayEventsBoundedListParity`,
  `TestAdminReplayEventsProofRead`) and
  `api/admin_replayevents_parity_test.go`
  (`TestAdminReplayEventsCensus`), and the promoted
  reindex-progress lane pins its own freeze, parity, and zero-core
  proof in `api/admin_reindex_progress_terminate_test.go`
  (`TestAdminReindexProgressRouteFrozen`,
  `TestAdminReindexProgressTerminatesLocally`,
  `TestAdminReindexProgressShapeParity`,
  `TestAdminReindexProgressProofRead`) and
  `api/admin_reindex_progress_parity_test.go`
  (`TestAdminReindexProgressCensus`); this
  census step ran the touched suites green (`go test ./api/
  ./cmd/... ./internal/...`, plus the env-gated live reader proofs
  `TestAdminReadLiveProof`, `TestAdminReadDeadLettersLiveProof`,
  `TestAdminReadDecisionsLiveProof`,
  `TestAdminReadInputInvalidFactsLiveProof`,
  `TestAdminReadReplayEventsLiveProof`, and
  `TestAdminReadReindexProgressLiveProof` against local PG).
  `make pre-pr` / `pre-push` stay coordinator-owned.

## Consequences / what this does not claim

- This is a lane census, not a termination or removal-readiness
  claim for any row. D7 rows stay tier-C dispatch per
  `contracts/d7-admin-four.md:224-231`; the remaining D3 wave rows
  stay provisional per `contracts/d3-admin-reads.md:44-54`
  (blocker B1). #171 terminated locally under its own proof
  (`api/admin_tuning_terminate_test.go`); #335 terminated locally
  under its own proof (`api/admin_workitems_terminate_test.go`,
  `api/admin_workitems_parity_test.go`, live reader proof
  `TestAdminReadLiveProof` in
  `internal/adminread/adminread_live_test.go`); #324 terminated
  locally under its own proof
  (`api/admin_deadletters_terminate_test.go`,
  `api/admin_deadletters_parity_test.go`, live reader proof
  `TestAdminReadDeadLettersLiveProof` in
  `internal/adminread/adminread_live_test.go`, windowed); #325 terminated
  locally under its own proof
  (`api/admin_decisions_terminate_test.go`,
  `api/admin_decisions_parity_test.go`, live reader proof
  `TestAdminReadDecisionsLiveProof` in
  `internal/adminread/decisions_live_test.go`); #326 terminated
  locally under its own proof
  (`api/admin_inputinvalid_terminate_test.go`,
  `api/admin_inputinvalid_parity_test.go`, live reader proof
  `TestAdminReadInputInvalidFactsLiveProof` in
  `internal/adminread/inputinvalid_live_test.go`); #332 terminated
  locally under its own proof
  (`api/admin_replayevents_terminate_test.go`,
  `api/admin_replayevents_parity_test.go`, live reader proof
  `TestAdminReadReplayEventsLiveProof` in
  `internal/adminread/replayevents_live_test.go`); and #170
  terminated locally under its own proof
  (`api/admin_reindex_progress_terminate_test.go`,
  `api/admin_reindex_progress_parity_test.go`, live reader proof
  `TestAdminReadReindexProgressLiveProof` in
  `internal/adminread/reindexprogress_live_test.go`). Each op's
  core-side removal readiness is a separate claim this census does
  not make.
- No `api/auth.go`, `api/d8*.go`, or other auth/D8 file was edited;
  `api/auth.go:189` is cited read-only as the `RequireAuth`
  definition site. `api/d3_terminate.go` is byte-identical: the
  foreign classes keep the current gate behavior, and the lane
  invents no local judgments for classes core would judge.
- Unverified by this step: production runtime behavior (no server
  started; the suites above ran green), core-side handler behavior
  behind each forward, and any census numbering authority outside
  this document's snapshot-order binding. The #324 lane validates
  `updated_after` / `updated_before` with the core-identical 400s
  and applies the window through the reader store: the pinned
  apilib v0.2.1 filter surface carries both bounds, and the store
  renders the core-exact `updated_at` range (>= after inclusive,
  < before exclusive). The #325 lane validates `repository_id` /
  `source_run_id` with the core-identical 400 and applies the
  pair plus the type gate through the reader store: the pinned
  apilib v0.5.0 filter surface carries both plus the
  core-exact `created_at ASC, decision_id ASC` page and the
  per-decision evidence fan-out.

## Migration verdict (ADR-0002 test)

Eight of 22 are migrated under ADR-0002's test
(`docs/decisions/0002-eshu-api-owns-api-compute.md:53-57`:
migrated means `eshu-api` executes the handler against a store with
zero core HTTP calls; forwarding labelled `viaNative` is not
termination):
- #171 serves the pinned static body with zero core HTTP calls and
  zero store contact (no-store class; the ADR's "against a store"
  leg is vacuous for the static report — the evidence is the P-FLOW
  span silence plus the counting-transport zero in
  `api/admin_tuning_terminate_test.go`).
- #335 executes the pinned apilib work-items query against the
  reader-role PG store with zero core HTTP calls (store-backed
  class — the evidence is the P-READ case with >= 1
  postgresql/read span plus the counting-transport zero in
  `api/admin_workitems_terminate_test.go`, and the live PG proof of
  the bounded SELECT in `TestAdminReadLiveProof`).
- #324 executes the pinned apilib dead-letters query against the
  reader-role PG store with zero core HTTP calls (store-backed
  class — the evidence is the P-READ case with >= 1
  postgresql/read span plus the counting-transport zero in
  `api/admin_deadletters_terminate_test.go`, the required-field /
  bounds-error parity in
  `TestAdminDeadLettersRequiredFieldsParity`, the windowed
  success threading in `TestAdminDeadLettersBoundedListParity`,
  and the live PG proof of the bounded join SELECT (windowed) in
  `TestAdminReadDeadLettersLiveProof`).
- #325 executes the pinned apilib decisions query against the
  reader-role PG store with zero core HTTP calls (store-backed
  class — the evidence is the P-READ case with >= 2
  postgresql/read spans, one for the list plus one for the evidence
  fan-out, plus the counting-transport zero in
  `api/admin_decisions_terminate_test.go`, the required-field
  parity in `TestAdminDecisionsRequiredFieldsParity`, the
  evidence-join parity in `TestAdminDecisionsBoundedListParity`,
  and the live PG proof of the bounded decision SELECTs plus the
  SELECT-only grant on both tables in
  `TestAdminReadDecisionsLiveProof`).
- #326 executes the pinned apilib input-invalid-facts query
  against the reader-role PG store with zero core HTTP calls
  (store-backed class — the evidence is the P-READ case with >= 1
  postgresql/read span plus the counting-transport zero in
  `api/admin_inputinvalid_terminate_test.go`, the required-field
  parity in `TestAdminInputInvalidFactsRequiredFieldsParity`, and
  the live PG proof of the bounded quarantine SELECT plus the
  SELECT-only grants in `TestAdminReadInputInvalidFactsLiveProof`).
- #332 executes the pinned apilib replay-events query against the
  reader-role PG store with zero core HTTP calls (store-backed
  class — the evidence is the P-READ case with >= 1
  postgresql/read span plus the counting-transport zero in
  `api/admin_replayevents_terminate_test.go`, the bounded-list
  parity in `TestAdminReplayEventsBoundedListParity`, and the live
  PG proof of the bounded audit SELECT plus the SELECT-only grant
  in `TestAdminReadReplayEventsLiveProof`).
- #170 executes the pinned apilib reindex-progress read against the
  reader-role PG store with zero core HTTP calls (store-backed
  class — the evidence is the P-READ case with >= 1
  postgresql/read span plus the counting-transport zero in
  `api/admin_reindex_progress_terminate_test.go`, the
  empty/in-progress shape parity in
  `TestAdminReindexProgressShapeParity`, and the live PG proof of
  the three bounded SELECTs plus the SELECT-only grant on all four
  tables in `TestAdminReadReindexProgressLiveProof`).
The other 14 rows still end at `forwardToCore`
(`api/dispatch.go:252`; lane tables `## Frozen baseline table`).
The config surface is `--core-base-url`
(`cmd/eshu-api/main.go`, required flag) plus `ESHU_API_KEY`
(`cmd/eshu-api/main.go:26`; `docs/reference/configuration.md`),
plus the reader-role `ESHU_API_ADMIN_READ_DSN` (and optional
`ESHU_API_ADMIN_READ_MAX_CONNS`) that the #335, #324, #325, #326,
#319, #332, and #170 lanes read (`internal/adminread`, wired once in
`cmd/eshu-api/main.go` — one pool serves all seven lanes;
`docs/reference/configuration.md`): no writer credential exists in
`eshu-api`, and none may be granted merely because the ADR exists
(`0002:12-13`).

## ADR-verbatim per-op columns (P0 census, `0002:113-114`)

Provenance rule: the Lane/Wave/Registration/`forwardToCore`
columns above are proven in this repo. The
family/store/credential/read-mutation values below are imported
from the W1 core census (read-only inspection of
`/home/ubuntu/personal-repos/eshu` at `083351b`; core seam
`CoreServeDeps` at `go/internal/query/serve.go:43`,
`NewCoreServeMux` at `go/internal/query/serve.go:254`,
admin `Mount` at `go/internal/query/admin/handler.go:385`,
`readStore` at `go/internal/query/admin/handler.go:367-374`,
static `tuningReport` at `go/internal/query/admin/handler.go:464` —
all re-verified by the coordinator). They are flagged
core-inspected (source only) and gate-implied in this repo, not
proven here. Credential class per op is UNKNOWN beyond "shared
key + core backstop re-judges" (allScopes hard-coded true, deny
branches unreachable). Any cell without a file:line below is
UNKNOWN, never inferred from the route name.

| # | Operation | Family (core) | Store (core) | Credential class | Read / mutation (core) |
| --- | --- | --- | --- | --- | --- |
| 169 | `GET /api/v0/admin/delta-union/completeness` | A trio | PG (active facts/generations, core reads through the writer handle, `serve_router.go:456-459` at `725b5a89`) + Neo4j read-only; flag-gated dest lane: `internal/adminread` (primary only) + `internal/graphread`, not migrated until live proof | UNKNOWN beyond shared key + core backstop | read-only; explicitly never repairs |
| 170 | `GET /api/v0/admin/reindex/progress` | A trio | PG-only reads (via writer-handle maintenance stores) | UNKNOWN beyond shared key + core backstop | read; no write |
| 171 | `GET /api/v0/admin/shared-projection/tuning-report` | A trio | none (static pinned constants) | UNKNOWN beyond shared key + core backstop | read; no store |
| 319 | `POST /api/v0/admin/changed-since/poisoned-links/query` | B query | PG-only bounded read via `readStore` | UNKNOWN beyond shared key + core backstop | read-only candidate |
| 321 | `POST /api/v0/admin/collector-failures/acknowledgements/query` | C terminal-failure | PG read via Acknowledger (writer store, not `ReadStore`, `collector_terminal_failure_ack.go` at `826eb8b9d2`); flag-gated dest lane: `internal/adminread` (primary only, column grants, typed #11715 projection read only for hosted-sensitive records) + the shared `internal/terminalfailure` mirror, not migrated until live proof | UNKNOWN beyond shared key + core backstop | read-only; no write, lock, or audit |
| 322 | `POST /api/v0/admin/collector-failures/query` | C terminal-failure | PG read via Acknowledger (writer store, not `ReadStore`, `collector_terminal_failure_list.go` at `826eb8b9d2`); flag-gated dest lane: `internal/adminread` (primary only, column grants, typed #11715 projection) + `internal/terminalfailure` mirror, not migrated until live proof | UNKNOWN beyond shared key + core backstop | read-only; no write, lock, or audit |
| 324 | `POST /api/v0/admin/dead-letters/query` | B query | PG-only bounded read via `readStore` | UNKNOWN beyond shared key + core backstop | read-only candidate |
| 325 | `POST /api/v0/admin/decisions/query` | B query | PG-only bounded read via `readStore` | UNKNOWN beyond shared key + core backstop | read-only candidate |
| 326 | `POST /api/v0/admin/input-invalid-facts/query` | B query | PG-only bounded read via `readStore` | UNKNOWN beyond shared key + core backstop | read-only candidate |
| 332 | `POST /api/v0/admin/replay-events/query` | B query | PG-only bounded read via `readStore` | UNKNOWN beyond shared key + core backstop | read-only candidate |
| 335 | `POST /api/v0/admin/work-items/query` | B query | PG-only bounded read via `readStore` | UNKNOWN beyond shared key + core backstop | read-only candidate |
| 318 | `POST /api/v0/admin/backfill` | F recovery/D7 | PG writer (single INSERT `fact_backfill_requests`) | UNKNOWN beyond shared key + core backstop | mutation; keyless re-run records a second request, by decision (`go/internal/query/admin/facts.go:264-265`, re-verified at the baseline); core `1b0fb89a56` adds an optional `Idempotency-Key` header (one row per key via the shared `admin_replay_requests` ledger) and the `backfill_accepted` audit event; keyless still runs as before |
| 320 | `POST /api/v0/admin/collector-failures/acknowledge` | C terminal-failure | PG writer (one READ COMMITTED tx, ack-row upsert) + shared `admin_replay_requests` ledger claim/complete + per-decision governance audit | UNKNOWN beyond shared key + core backstop | mutation; key + reason mandatory |
| 323 | `POST /api/v0/admin/dead-letter` | F recovery/D7 | PG writer (single autocommit UPDATE, ordered `FOR NO KEY UPDATE` lock + status recheck) | UNKNOWN beyond shared key + core backstop | mutation; state-idempotent; core `1b0fb89a56` adds an optional `Idempotency-Key` header (shared `admin_replay_requests` ledger) and the `dead_letter_accepted` / deny audit events; keyless still runs as before |
| 327 | `POST /api/v0/admin/recover-generations` | F recovery | PG writer (one tx: reducer claim fence + projector work + reindex request) with mandatory key + ledger + audit | UNKNOWN beyond shared key + core backstop | mutation; key + reason + ledger + audit |
| 328 | `POST /api/v0/admin/refinalize` | F recovery | PG writer (same one-tx Refinalize as recover-generations) but NO key and NO governance audit (telemetry only) | UNKNOWN beyond shared key + core backstop | mutation; no key; no audit — asymmetry with recover-generations is intentional and must not be smoothed over |
| 329 | `POST /api/v0/admin/reindex` | F recovery/D7 | PG writer (watermark upserts only; effect async in ingesters) | UNKNOWN beyond shared key + core backstop | mutation; core `1b0fb89a56` adds an optional `Idempotency-Key` header (shared `admin_replay_requests` ledger) and the `reindex_accepted` / `repository_reindex_accepted` / deny audit events; keyless still runs as before |
| 330 | `POST /api/v0/admin/reopen` | F recovery | PG writer (ledger + one tx, `SKIP LOCKED` + scope `FOR UPDATE`) | UNKNOWN beyond shared key + core backstop | mutation; ledger-claimed |
| 331 | `POST /api/v0/admin/replay` | F recovery | PG writer (ledger-claimed; work-items UPDATE + replay-event INSERT are NOT one atomic unit — `in_progress` stranded-on-error is by design) | UNKNOWN beyond shared key + core backstop | mutation; ledger-claimed |
| 333 | `POST /api/v0/admin/repository-retirements` | D retirement | PG-only synchronously (catalog resolve is `ingestion_scopes` SQL despite ContentReader name); mark (`ON CONFLICT` same-key resume) -> fence (one tx, advisory + EXCLUSIVE `fact_work_items` lock) -> purge (per-repo tx, NOWAIT) is a resumable sequence, NOT one transaction; graph retraction deferred (keys captured in PG) | UNKNOWN beyond shared key + core backstop | mutation; key + reason mandatory; per-repo audit |
| 334 | `POST /api/v0/admin/skip` | F recovery/D7 | PG writer (single-statement UPDATE, same lock order as dead-letter + EvalPlanQual recheck); denial audit at the baseline, accepted and deny audit events at core `1b0fb89a56` | UNKNOWN beyond shared key + core backstop | mutation; state-idempotent; core `1b0fb89a56` adds an optional `Idempotency-Key` header (shared `admin_replay_requests` ledger; a keyed skip resolves its selector before the claim) and the `skip_accepted` / deny audit events; keyless still runs as before |
| 336 | `POST /api/v0/admin/workflow-retire-unclaimed` | E retire-unclaimed | PG workflow work-items (distinct table/domain from `fact_work_items`); autocommit gate + `SKIP LOCKED` retire; audit accepted/denied; NO idempotency key | UNKNOWN beyond shared key + core backstop | mutation; state-idempotent (repeat = no-op); NOT ledger-backed |

Cross-cutting, carried verbatim from the core census: synchronous
Neo4j appears only in delta-union; every other graph effect is
asynchronous downstream (projector/reducer consuming PG queue
rows). Synchronous ContentStore: none. Audit everywhere is
best-effort and nil-disabled
(`go/internal/query/serve_adapters_core.go:41-49`, re-verified:
a reader without append support yields nil and the action
proceeds) — never claim audit is transactional with the mutation.

## Provisional split (candidates only, no phase assignment)

- 11 reads: 3 trio GETs (1 still wave-gated + #171 and #170
  promoted) + 8 query POSTs (2 still wave-gated + #335, #324, #325,
  #326, #319, and #332 promoted). #171, #335, #324, #325, #326, #319,
  #332, and #170 are migrated (proofs in the verdict section above);
  the remaining 3 stay read-candidates. #169 is flag-gated, not
  migrated until live proof: its local lane ships dark behind
  `ESHU_API_DELTA_UNION_COMPUTE` (P0 block below) and the wave entry
  stays until R3.
- 11 P6-candidates: 4 D7 + 4 recovery + acknowledge +
  retirement + retire-unclaimed.
  Per-operation design records for these 11 live in
  [`admin-mutations/README.md`](admin-mutations/README.md).
  They are source-read design records and authorize no
  enablement.
- The eshu-api gate split and the core read/mutation split agree
  numerically, but agreement is not proof. Before any phase
  assignment (P2-P4 reads / P6 mutations, `0002:121-132`) each op
  needs (i) core handler proof of store + mutation effect at a
  pinned eshu SHA, (ii) no-reachable-`forwardToCore` census plus
  runtime zero-core-origin/store-span evidence per `0002:61-63`
  once a library slice exists, and (iii) for mutations,
  tx/lock/idempotency/audit behavior re-verified by test, not
  source reading. Until then the labels stay "candidate", and the
  D3-provisional (`contracts/d3-admin-reads.md:44-54`, blocker B1)
  / D7-tier-C (`contracts/d7-admin-four.md:224-231`) caveats
  above stay in force.

## P5 dependency and carve-out decision (open, not assumed)

All 22 sit behind shared-key gates with unreachable scoped
denies today. ADR-0002 moves the full auth matrix atomically at
P5 (`0002:125-130`) before P6 mutations. Open decision for
owner/coordinator: does any admin read family migrate in P2-P4
ahead of P5, and if so which credential classes does it carry? A
forwarding exception for any row is valid only as an
owner-granted carve-out named in this census (`0002:160-161`);
silence means no carve-out. Carve-outs granted as of this
baseline: none.

## P0-output placeholders (TBD, no invented numbers)

- Per-store pool budgets (PG reader/writer, Neo4j — global
  arithmetic x max replicas per `0002:86-88`; read-replica
  eligibility per op's consistency contract per `0002:89-93`):
  TBD-P0 for every store except the #335/#324/#325/#170 reader
  line, filled below, and the #169 lines (flag-gated, not migrated
  until live proof; P0 block below). Delta-union is the only op
  flagged PG+graph synchronous; tuning-report is flagged no-store;
  all other pool rows stay TBD until the store cells above are
  core-proven per op.
  - #169 lines (flag-gated, dark): PG replica line unchanged at
    `5 x (1 + 1) + 0 + 10 = 20 <= 100` (same pool, same role, same
    DSN); the lane is primary-only, so enablement re-sizes it against
    the primary line first. Graph line
    `4 x (1 + 1) = 8 <= 8` (`internal/graphread/budget.go:14-22`; the
    Neo4j ceiling is an arbiter allowance, not a measured server
    limit). Admission 2 per replica leaves 3 of 5 PG connections to
    the sibling lanes.
  - #335/#324/#325/#170 reader line (replica line, ops-qa scale carried
    from the sessionstore 002 worked example: server
    max_connections 100, max replicas 1, surge 1, no HPA; the
    reader line carries no standing core-api budget and the same
    ops headroom of 10): 5 x (1 + 1) + 0 + 10 = 20 <= 100. One pool
    serves all four lanes (`cmd/eshu-api/main.go` wires the same
    store four times), so the arithmetic is unchanged by #325.
    Validated in code by `internal/adminread` (`ReaderBudget`,
    `TestReaderBudgetDefaultValidates`: total 20, oversized
    ceilings refused) and proven against live PG by
    `TestAdminReadLiveProof` (#335),
    `TestAdminReadDeadLettersLiveProof` (#324, join included),
    `TestAdminReadDecisionsLiveProof` (#325, decision pair plus
    evidence fan-out), and
    `TestAdminReadReindexProgressLiveProof` (#170, three bounded
    SELECTs). The sizing assumes the reader DSN rides the read
    replica (the `RoleSessionRO` precedent); a DSN pointed at the
    primary must be re-sized against the primary line instead — an
    explicit re-sizing step, not a silent reuse.
- Security-design checklist (credential classes in phase order
  `0002:142-146`; secret references/rotation/audit;
  internet-facing credential-holder risk `0002:165-168`):
  TBD-P0 (unchanged by #335/#324/#325/#170: shared-key only,
  secretKeyRef-mounted DSN, SELECT-only role on `fact_work_items`
  plus `ingestion_scopes` for the join plus `projection_decisions`
  and `projection_decision_evidence` for the decisions read plus
  `runtime_ingester_control`, `repository_reindex_requests`, and
  `scope_generations` for the progress read, no writer
  credential).

## P0 block: #169 flag-gated local compute (R2b)

**Status** — flag-gated, not migrated until live proof. Merge is not
enablement. Owner sign-off: eshu-hq/eshu-api#169 (2026-11-28:
shared Neo4j credential for this one route under the PR #487
compensating controls; flag-gated dark; ops-qa enablement only; a
separate Community Neo4j user before ops-prod).

- **Lane** — the D3 trio wave entry stays (`api/d3trio_wave.go:69`);
  only its terminal changes (`api/router.go:143`,
  `d3TrioTerminal`). `serveAdminDeltaUnionRouted`
  (`api/delta_union_compute.go:109`) switches on
  `ESHU_API_DELTA_UNION_COMPUTE` (`:50`, `1`/`true`, default OFF,
  read once at boot by `applyDeltaUnionCompute`,
  `cmd/eshu-api/delta_union_boot.go:43`, called at
  `cmd/eshu-api/main.go:140`). OFF calls `serveD3Terminated`
  unchanged: the d3trio tests, `api/testdata/route_table.golden`,
  and `openapi/spec_snapshot.json` pass with zero edits, and
  `api/d3_terminate.go` and `api/router_admin.go` are untouched.
  OFF never loads `ESHU_API_GRAPH_READ_*` and never opens the driver
  (`TestApplyDeltaUnionComputeOffReadsNoGraphEnv`).
- **Store class** — PG reader role `eshu_api_admin_read` (same
  role, DSN, and pool as the sibling lanes):
  `(*Store).ReadDeltaUnionActive`
  (`internal/adminread/deltaunion.go`), four statements
  byte-identical to core at `725b5a89`
  (`TestDeltaUnionSQLMatchesUpstream`), plus the Neo4j runner
  (`internal/graphread`), composed by the pinned apilib
  `DeltaUnionCompletenessChecker` (MaxRepos 0 = 500, as core).
- **Auth class** — shared-key only. Census claim
  `{GET /api/v0/admin/delta-union/completeness,
  Server.serveAdminDeltaUnionLocal, shared-key}`
  (`TestDeltaUnionCensus`), P-READ (5 postgresql + 1 neo4j spans,
  `TestDeltaUnionProofRead`) and P-FLOW (`TestDeltaUnionProofFlow`)
  zero-core proofs. Foreign classes and the dark N3 session-allow
  branch still reach core through `d3ReadGate`.
- **Consistency** — primary only. Core reads through its writer
  handle; the check compares ACTIVE facts with the graph, and an
  unfenced replica can be arbitrarily stale (false mismatches and
  false completes), so ADR-0002:89-93 does not allow a replica here.
  The reader probes `pg_is_in_recovery()` first and answers the
  permanent unconfigured 503 on a standby. The admin DSN is
  replica-assumed today, so enablement needs a primary DSN and a
  primary-line budget re-size. The DSN must pin the primary:
  `target_session_attrs=read-write`, or a single-host DSN that points
  at the primary. The `pg_is_in_recovery()` probe and the four reads
  are separate pool queries, so on a multi-host DSN without that
  parameter a later read could land on a standby after the probe
  passed.
- **Read-only** — SELECT only; no writes, DDL, locks, or repairs.
- **Budgets** — 30 s request budget (`DeltaUnionRequestBudget`,
  equal to the relay dispatch timeout, under the 45 s server write
  timeout; the graph runner requires a deadline). Non-blocking
  admission `min(2, graph cap)` per replica; boot refuses admission
  below 2 and an admin pool not larger than it. Fact-row cap
  300,000 per request: `cap = floor(0.5 x pod memory limit /
  (admission x peak bytes per row))` with the 2Gi chart default,
  admission 2, and 1662 B/row = the worst measured peak live heap
  (762 to 831 B/row over three runs of
  `BenchmarkDeltaUnionFactRowBytes`, 50,000 rows, reader plus
  assembly) doubled for the GOGC=100 heap goal:
  `floor(1073741824 / 3324) = 323,026`, rounded down. The no-GC
  upper bound is 2416 B/row (net allocation). The ruling's
  500,000 default rested on an unmeasured 1 KB/row estimate and is
  not used. The per-row figure is noisy: reruns observed about
  820 to 890 B/row, and at 892 B/row the formula gives 300,936, about
  0.3% headroom over the 300,000 default. The benchmark does not
  decide the cap; the pod RSS peak in the ops-qa live checklist
  below is the deciding check, and the cap is lowered if that peak
  approaches the half-limit budget.
- **Named divergences (each pinned by a test)** —
  (a) padded scope values: apilib trims each scope, core passes the
  raw value and reports the padded scope skipped; ON answers for the
  trimmed scope (`TestDeltaUnionPaddedScopeDivergence`; accepted, the
  trimmed answer is the accurate one).
  (b) the 30 s request budget, satellite-only
  (`TestDeltaUnionDeadlineExpiry`; a budget expiry in the PG read
  answers the fixed 500, as core maps a PG deadline).
  (c) the fact-row cap, satellite-only
  (`TestDeltaUnionReadFactRowCap`, `TestDeltaUnionVerdictMatrix`).
  (d) the admission overflow 503 with `Retry-After: 2`,
  satellite-only (`TestDeltaUnionAdmissionConcurrentOverflow`).
  (e) headers core middleware adds on the relay path: unmeasured;
  the live proof classifies each one.
  Verdict parity: graph verdicts come from apilib
  `DeltaUnionGraphErrorHandler` (core shapes); the unconfigured 503,
  the scope 400, the cap 500s, the fixed 500, and the 499 are
  written dest-side with core `{status,detail}` bytes, because
  apilib's own non-verdict bodies are `{error,detail}`
  (eshu-hq/eshu#11733).
- **Security checklist** — shared API key (unchanged); reader DSN
  by secretKeyRef (unchanged); new column grant
  `GRANT SELECT (scope_id, generation_id, fact_kind,
  stable_fact_key, is_tombstone, payload) ON fact_records TO
  eshu_api_admin_read;` proven live with an ungranted column and
  writes denied (`TestAdminReadDeltaUnionLiveProof`). Residual:
  `payload` is the whole JSONB, so the role can read every fact
  payload; a column grant cannot narrow JSON keys. Accepted for
  ops-qa only (the pod already holds the shared Neo4j credential and
  the shared API key); before ops-prod, narrow it or record owner
  acceptance. Shared Neo4j credential on Community Edition: the
  allowlist and read-mode sessions are not a security boundary
  (owner sign-off on #169); ops-prod needs the separate user.
- **Telemetry** — dispatch outcomes `local_ok`, `local_503`,
  `local_retryable_503`, `denied`;
  `eshu_api_delta_union_checks_total{result}`; one structured line
  per check (`docs/telemetry.md`); one postgresql/read span per
  statement plus `graphread.delta_union_graph_files`.
- **Closure golden** — unchanged (476 packages; `apilib/admin`
  already present).
- **Rollback** — unset the flag and redeploy: the route forwards to
  core byte for byte (`TestDeltaUnionOffRollbackRelaysByteForByte`).
- **Live proof (gates enablement, not merge; not run)** — on ops-qa:
  preconditions (grant applied, `pg_is_in_recovery()` false through
  the reader DSN with `target_session_attrs=read-write` or a
  single-host primary DSN, `max_connections` and the primary-line arithmetic,
  pod memory limit, Neo4j edition and user); OFF baseline call; ON
  same call byte-equal on a quiescent scope with every header
  difference classified; zero core-origin requests plus the
  `local_ok` increment and the PG and Neo4j spans; the error matrix
  in both Accept shapes; a graph outage drill only in an
  owner-approved window; `EXPLAIN (ANALYZE, BUFFERS)` for the four
  statements, per-scope fact-row counts against the cap, p50/p95 ON
  versus OFF, pod RSS peak, and connection counts under three
  concurrent calls (the third answers 503 with `Retry-After`);
  rollback byte-equal to the first baseline.

## P0 block: #322 flag-gated local compute

**Status** — flag-gated, not migrated until live proof. Merge is not
enablement. The lane mirrors core's SQL and bounding logic under
derivation tests against byte-pinned core copies; the mirror is
replaced by a core export of the terminal-failure reader before the
route counts as migrated, or the owner accepts the vocabulary skew in
writing.

- **Lane** — the d3Wave entry stays (`api/d3_wave.go:111`); only its
  terminal changes, through one expression at `api/router.go:132`
  (`s.d3WaveTerminal(entry)`, `api/d3_wave_terminal.go:15`), which
  returns `serveAdminCollectorFailuresRouted`
  (`api/collector_failures_compute.go:98`) for this path and
  `serveD3Terminated` for every other entry except #321, which takes its own switch (#321 block). The switch
  reads `ESHU_API_COLLECTOR_FAILURES_QUERY_COMPUTE`
  (`api/collector_failures_compute.go:48`, `1`/`true`, default OFF,
  read once at boot by `applyCollectorFailuresCompute`,
  `cmd/eshu-api/collector_failures_boot.go:29`, called at
  `cmd/eshu-api/boot.go:146`). OFF calls `serveD3Terminated` unchanged
  and never touches the store
  (`TestCollectorFailuresOffRollbackRelaysByteForByte`); the D3 tests,
  `api/testdata/route_table.golden`, and `openapi/spec_snapshot.json`
  pass with zero edits, and `api/d3_terminate.go`, `api/d3_wave.go`, and
  `api/router_admin.go` are untouched.
- **Store class** — PG reader role `eshu_api_admin_read` (same role,
  DSN, and pool as the sibling lanes): `(*Store).ListTerminalFailures`
  (`internal/adminread/collectorfailures.go`), asserting apilib
  `CollectorFailureStore`. Three sequential statements, each closed
  before the next, so one request holds at most one connection:
  `SELECT pg_is_in_recovery()`, core's reference instance read over the
  migration 367 projection, and core's `terminalFailureListQuery`.
  Core reads `configuration` here; the satellite never does. SQL,
  limits (default 100, cap 500), and the grant manifest are derived
  from the copies pinned at `826eb8b9d2`
  (`TestCollectorFailuresSQLMatchesUpstream`,
  `TestCollectorFailuresInstanceReadAndGrantsMatchUpstream`); the class
  tables, `BoundedFailureClassForInstance`, `BoundedFailureOperation`,
  and the window cutoff come from `internal/terminalfailure`
  (`upstream_parity_test.go`).
- **Instance rules (core order)** — no row, `enabled = false`, or a
  non-NULL `deactivated_at` returns the empty page; an enabled live row
  whose `projection_current` is not TRUE, or whose `extension_hosted`
  is NULL, fails closed with `ErrCollectorInstanceProjectionNotCurrent`.
  Never a default interval, hosted flag, or empty page for it.
- **Auth class** — shared-key only. Census claim
  `{POST /api/v0/admin/collector-failures/query,
  Server.serveAdminCollectorFailuresLocal, shared-key}`
  (`TestCollectorFailuresCensus`), P-READ (3 postgresql/read spans,
  `TestCollectorFailuresProofRead`) and P-FLOW
  (`TestCollectorFailuresProofFlow`) zero-core proofs through the real
  store over a fake pool. `d3ReadGate` is unchanged: foreign Bearer
  and session cookies relay to core, no credential gets the dest 401,
  and the dark N3 session-allow branch still forwards
  (`api/d3_terminate.go:136`). ON order is core's: nil store 503, bad
  JSON 400, 403 with core's text, field 400, then the store
  (`TestCollectorFailuresOnCoreOrder`); the family authorizer judgment
  is observed, then passed to apilib as the gate.
- **Consistency** — primary only. Core reads this route through its
  writer store, and acknowledge-then-list is a read-your-writes flow
  (ADR-0002:89-93). A standby answers the not-configured 503.
  Enablement shares the #169 precondition: the admin reader DSN must
  pin the primary (`target_session_attrs=read-write` or a single-host
  primary DSN), which also moves the replica-safe sibling lanes to the
  primary, plus a primary-line budget re-size.
- **Read-only** — SELECT only; no writes, DDL, locks, or audit.
- **Budgets** — 30 s request budget
  (`CollectorFailuresRequestBudget`, equal to the relay dispatch
  timeout, under the 45 s write timeout). The one adminread pool is
  reused: `DefaultMaxConns` 5 and the replica-line arithmetic
  `5 x (1 + 1) + 0 + 10 = 20 <= 100` are unchanged. No admission cap,
  cache, or second pool: there is no contention evidence; the live
  `EXPLAIN` and concurrency steps decide whether one is needed. No
  request body limit, as in core and the sibling local lanes (bounded
  by the 10 s read timeout).
- **Named divergences (each pinned by a test)** —
  (a) a standby answers the not-configured 503
  (`TestCollectorFailuresOnStoreVerdicts`, standby leg; bytes equal to
  the apilib nil-store answer).
  (b) an enabled instance whose projection is not current answers the
  fixed 500 where core answers 200
  (`TestListTerminalFailuresInstanceMatrix`,
  `TestCollectorFailuresOnStoreVerdicts`).
  (c) the 30 s budget, satellite-only; expiry answers the fixed 500
  (budget-expiry leg).
  (d) the satellite clock sizes the window (`Store.now`), so pod clock
  skew moves the window edge by seconds.
  (e) headers core middleware adds on the relay path: unmeasured; the
  live proof classifies each one.
- **Security checklist** — shared API key (unchanged); reader DSN by
  secretKeyRef (unchanged); three new column grants, exactly core's
  manifest (`terminal-failure-acknowledgement.md:126-138` at
  `826eb8b9d2`):
  `GRANT SELECT (instance_id, collector_kind, enabled, deactivated_at,
  extension_hosted, scan_interval_ns, projection_current) ON
  collector_instances TO eshu_api_admin_read;`
  `GRANT SELECT (work_item_id, collector_kind, collector_instance_id,
  scope_id, status, updated_at, last_failure_class,
  last_failure_operation) ON workflow_work_items TO
  eshu_api_admin_read;`
  `GRANT SELECT (collector_kind, collector_instance_id, scope_id,
  failure_class, failure_at, acknowledged_at) ON
  collector_terminal_failure_acknowledgements TO eshu_api_admin_read;`
  No table-level grant on any of the three. Proven live
  (`TestAdminReadCollectorFailuresLiveProof`, pinned 367 SQL, a role
  holding exactly these grants): `configuration`, `SELECT *`, a
  whole-row reference, `row_to_json`, `configuration` in a `WHERE`
  clause, the projection digest and version, `last_failure_message`,
  `last_failure_status_code`, the acknowledgement `reason` and
  `work_item_id` all fail with 42501, and writes are refused. Those two
  acknowledgement probes hold for this manifest alone: once the #321
  manifest is also applied, the shared role reads the acknowledgement
  `reason`, `actor_class`, `correlation_id`, and `work_item_id`
  (`actor_id_hash` and `configuration` stay 42501; #321 block). Raw
  `last_failure_class` / `last_failure_operation` leave the store only
  through the bounding functions; scope ids, work item ids, and the
  cursor reach the response body only.
- **Telemetry** — dispatch outcomes `local_ok`, `local_503` (never
  `Retry-After`), `denied`;
  `eshu_api_terminal_failure_reads_total{operation="collector_failures_query", result}`
  (`ok`, `bad_request`, `denied`, `unconfigured`,
  `projection_not_current`, `client_canceled`, `failed`); one redacted
  structured line per query (`docs/telemetry.md`); one postgresql/read
  span per successful statement.
- **Closure golden** — unchanged (476 packages; apilib v0.5.0 adds
  only `terminalfailures.go` to `apilib/admin`, and
  `internal/terminalfailure` is stdlib-only and own-module).
- **Rollback** — unset the flag and redeploy: the route forwards to
  core byte for byte. No data migration.
- **Vocabulary skew (named risk)** — core's class and kind files
  change often. After a core deploy that registers a new class, the ON
  lane reports `unknown` or `extension_defined` where core reports the
  class, until the pin and the mirror are refreshed. The derivation
  tests catch drift only at a pin refresh.
- **Live proof (gates enablement and the epic tick; not run)** — on
  ops-qa: preconditions (deployed core contains `826eb8b9d2` with 367
  and 368 applied and zero enabled not-current rows; `git diff --stat
  826eb8b9d2 <deployed core sha>` over the eight pinned core sources is
  empty; grants applied and the negative probes return 42501;
  `pg_is_in_recovery()` false through the reader DSN; primary-line
  arithmetic recorded); OFF baseline for an instance with
  unacknowledged and acknowledged failures, one with none, an unknown
  instance, a kind mismatch, and a disabled instance, paged with
  limit 1; ON the same calls byte-equal with every header difference
  classified; the error matrix in both Accept shapes; the auth matrix;
  zero core-origin requests with the `local_ok` increment, the counter,
  and three PG spans; acknowledge through core, then list ON shows
  acknowledged on the first call; `EXPLAIN (ANALYZE, BUFFERS)` of the
  instance read and the list under the reader role on the busiest
  instance; p50/p95 ON versus OFF; connection count for the role under
  20 concurrent calls; both pods during a surge return equal pages;
  rollback byte-equal to the first baseline. A not-current drill only
  in an owner-approved window.

## P0 block: #321 flag-gated local compute

**Status** — flag-gated, not migrated until live proof. Merge is not
enablement. The lane rides on the #322 store, pool, class mirror, and
telemetry. Like #322, it counts as migrated only after the shared mirror
is replaced by a core export of the terminal-failure reader, or after
the owner accepts the vocabulary skew in writing.

- **Lane** — the d3Wave entry stays (`api/d3_wave.go:110`). Only its
  terminal changes, through `s.d3WaveTerminal(entry)`
  (`api/router.go:132`, `api/d3_wave_terminal.go:15`), which returns
  `serveAdminCollectorAcksRouted` (`api/collector_acks_compute.go:101`)
  for this path. The switch reads
  `ESHU_API_COLLECTOR_ACKS_QUERY_COMPUTE`
  (`api/collector_acks_compute.go:50`, `1`/`true` trimmed in any case,
  default OFF). `applyCollectorAcksCompute` reads it once at boot
  (`cmd/eshu-api/collector_acks_boot.go:29`, called at
  `cmd/eshu-api/boot.go:149`). It does not collide with
  `ESHU_API_COLLECTOR_FAILURES_QUERY_COMPUTE` or
  `ESHU_API_ADMIN_MUTATION_COLLECTOR_FAILURES_ACKNOWLEDGE_COMPUTE`
  (`TestCollectorAcksComputeFlagParses`). OFF calls `serveD3Terminated`
  unchanged and never touches the store
  (`TestCollectorAcksOffRollbackRelaysByteForByte`). ON without the
  reader logs one error and answers the apilib not-configured 503,
  never a forward. `api/router.go`, `api/d3_wave.go`,
  `api/d3_terminate.go`, `api/testdata/route_table.golden`, and
  `openapi/spec_snapshot.json` are untouched, and
  `TestD3WaveTerminalSelector` passes unedited.
- **Store class** — PG reader role `eshu_api_admin_read`, with the same
  role, DSN, and pool as #322: `(*Store).ListTerminalFailureAcks`
  (`internal/adminread/collectoracks.go`), asserting apilib
  `TerminalFailureAckReader`. At most three sequential statements, each
  closed before the next, so one request holds at most one connection:
  (S1) `SELECT pg_is_in_recovery()`; (S2) core's
  `terminalFailureAckListQuery` byte for byte, with trimmed selectors,
  default limit 100 and cap 500; (S3) only when a record needs its
  instance, `SELECT instance_id, collector_kind, extension_hosted,
  projection_current FROM collector_instances WHERE instance_id =
  ANY($1::text[])` over the sorted distinct ids of those records
  (primary-key lookups, at most 500). S2 and both limits are derived
  from `collector_terminal_failure_ack.go` pinned at `826eb8b9d2`
  (`TestCollectorAcksSQLMatchesUpstream`). S3 is satellite-authored and
  its text is pinned (`TestCollectorAcksGrantsMatchUpstream`). Core has
  no reference read for this route, and its own read selects
  `configuration`.
- **Instance rule** — core bounds each record's class with the hosted
  flag of its `(collector_kind, instance_id)`. Core reads every
  instance row, and a missing key reads false. The satellite applies
  the rule per record, in record order:
  (a) when the plain and hosted bounded classes are equal, the class
  is emitted with no instance read. The answer equals core for any
  flag value, whatever the instance state.
  (b) when they differ (hosted-sensitive), the record needs its
  instance, matched on the exact stored strings. No row, or a row of
  another kind, emits plain (core's map miss). A row that is
  `projection_current` with a non-NULL `extension_hosted` emits by that
  flag; `enabled` and `deactivated_at` are never read, as in core. Any
  other row fails the whole read with
  `ErrAckInstanceProjectionNotCurrent`. The error carries the kind and
  instance id through methods only, and apilib answers its fixed 500.
  Never a default flag, a dropped record, or a partial page
  (`TestListTerminalFailureAcksInstanceRule`,
  `TestListTerminalFailureAcksInstanceStateIrrelevant`). The #322 rule
  that a disabled instance gives the empty page does not apply here,
  because core does not apply it on this route.
- **Auth class** — shared-key only. Census claim
  `{POST /api/v0/admin/collector-failures/acknowledgements/query,
  Server.serveAdminCollectorAcksLocal, shared-key}`
  (`TestCollectorAcksCensus`). P-READ (two postgresql/read spans for a
  hosted-insensitive record, three for a sensitive one,
  `TestCollectorAcksProofRead`) and P-FLOW
  (`TestCollectorAcksProofFlow`) zero-core proofs run through the real
  store over a fake pool. `d3ReadGate` is unchanged: a foreign Bearer
  or session cookie relays to core, and no credential gets the dest 401
  (`TestCollectorAcksOnGateMatrix`). The ON order is core's: nil store
  503, bad JSON 400, 403 with core's text, then the store. There is no
  required field (`TestCollectorAcksOnCoreOrder`).
- **Consistency** — primary only. Core reads this route through its
  writer store, and acknowledge-then-list is a read-your-writes flow.
  A standby answers the not-configured 503. Enablement shares the #169
  and #322 precondition: a primary-pinned reader DSN and the
  primary-line budget re-size.
- **Read-only** — SELECT only; no transaction, lock, write, DDL, or
  audit.
- **Budgets** — the request budget is 30 s
  (`CollectorAcksRequestBudget`, its own constant), under the 45 s
  write timeout. The adminread pool is shared, and its arithmetic
  `5 x (1 + 1) + 0 + 10 = 20 <= 100` is unchanged. There is no
  admission cap, cache, second pool, or new index; the live `EXPLAIN`
  decides whether one is needed. S2 without a selector is core's
  sequential scan with a top-N sort (the table has only its primary
  key).
- **Named divergences (each pinned by a test)** —
  (a) a standby answers the not-configured 503
  (`TestCollectorAcksOnStoreVerdicts`, standby leg; bytes equal to the
  apilib nil-store answer).
  (b) a hosted-sensitive acknowledgement whose instance row exists but
  is not `projection_current` answers the fixed 500 where core answers
  200 (`TestListTerminalFailureAcksInstanceRule`, the live proof, and
  the not-current leg). For a fence-suppressed disabled public-advisory
  instance this is permanent until eshu-hq/eshu#11755 (the core issue below) lands. The
  instance, kind, or scope filter excludes the row and serves the rest.
  (c) the 30 s budget answers the fixed 500 on expiry.
  (d) headers that core middleware adds on the relay path are
  unmeasured; the live proof classifies each one.
  (e) the shared mirror's vocabulary can skew from core (see below).
  There is no clock divergence: this read has no window.
- **Security checklist** — shared API key and reader DSN by
  secretKeyRef are unchanged. Two new column grants
  (`CollectorAcksGrants`): the acknowledgement grant is derived from
  core's pinned ten-column select list, with `COALESCE` unwrapped:
  `GRANT SELECT (collector_kind, collector_instance_id, scope_id,
  failure_class, failure_at, work_item_id, reason, actor_class,
  correlation_id, acknowledged_at) ON
  collector_terminal_failure_acknowledgements TO eshu_api_admin_read;`
  `GRANT SELECT (instance_id, collector_kind, extension_hosted,
  projection_current) ON collector_instances TO eshu_api_admin_read;`
  The six-column #322 grant cannot produce core's bytes, because
  `reason`, `actor_class`, `correlation_id`, and `work_item_id` are in
  the response. Grant union: once both manifests are applied, the
  deployed role reads those four columns, so the #322 probes on
  `reason` and `work_item_id` hold for the #322 manifest alone. Proven
  live (`TestAdminReadCollectorAcksLiveProof`, pinned 367 SQL). Under
  this manifest alone, `actor_id_hash`, `SELECT *`, a whole-row
  reference, `row_to_json`, `configuration`, `enabled`,
  `deactivated_at`, `scan_interval_ns`, the projection digest and
  version, and any `workflow_work_items` column fail with 42501, and
  writes are refused. Under the union, `actor_id_hash` and
  `configuration` still fail, and both readers serve. The pod already
  holds the shared key that reads these bytes through core, so no new
  secret class enters the pod. `reason`, `actor_class`, the stored
  `correlation_id`, `scope_id`, `work_item_id`, and the raw class reach
  the response body only.
- **Telemetry** — dispatch outcomes `local_ok`, `local_503` (never
  `Retry-After`), and `denied`, filed by the shared
  `fileTerminalFailureReadOutcome`.
  `eshu_api_terminal_failure_reads_total{operation="acknowledgements_query", result}`
  uses the existing closed result set. One redacted structured line per
  query: `items` is the record count, `truncated` is always false, and
  `stage` is `validate`, `authorize`, `primary_check`, `acks_read`,
  `ack_instances_read`, or `store`. Caller selectors are never logged.
  `collector_kind` and `instance_id` appear only for
  `projection_not_current`, taken from the error (`TestCollectorAcksTelemetry`).
  There is one postgresql/read span per successful statement:
  `admin collector-acks primary-check`, `acks`, `instances`.
- **Closure golden** — unchanged (481 packages, equal to
  `scripts/coreserve-v0.2.0-closure.txt` at the v0.2.0 pin, renamed
  `scripts/coreserve-v0.3.0-closure.txt` with 482 at v0.3.0, measured with
  `go list -deps ./api/... ./internal/... ./cmd/...`). The lane adds no
  import beyond apilib v0.5.0 `apilib/admin` and the own-module
  `internal/terminalfailure`.
- **Rollback** — unset the flag and redeploy: the route forwards to
  core byte for byte. No data migration.
- **Vocabulary skew (named risk)** — the lane shares the #322 mirror.
  A core deploy that registers a new class changes both the bounded
  class and which records are hosted-sensitive, until the pin and the
  mirror are refreshed.
- **Core issue (tracked on eshu-hq/eshu#11755, which carries the #321 addition comment)** —
  "collector_instances projection: fence-suppressed disabled
  public-advisory rows never become projection_current; the satellite
  acknowledgements reader needs every acknowledged instance projected".
  Asks: (i) a SECURITY DEFINER compare-and-set for a suppressed row, or
  an extension of `reconcile_public_advisories_v1`, so the
  removed-before-upgrade class reaches `projection_current`; (ii) the
  acknowledgements-reader contract in
  `terminal-failure-acknowledgement.md` (this instance read, the rule
  above, the ten-column grant), a correction of its lines 112-113, and
  a live test of the reference read under a column-granted role; (iii)
  a backlog count of not-current disabled or deactivated rows that an
  acknowledgement references.
- **Enablement probe** — runnable by the reader role:
  `SELECT i.collector_kind, i.instance_id, count(*) FROM
  collector_instances AS i JOIN
  collector_terminal_failure_acknowledgements AS a ON
  a.collector_instance_id = i.instance_id AND a.collector_kind =
  i.collector_kind WHERE i.projection_current IS NOT TRUE GROUP BY 1,
  2`. Enable only when it returns zero rows, or when every listed
  instance answers 200 under ON with its `instance_id` filter.
  Otherwise enablement waits on core issue (i) (eshu-hq/eshu#11755).
- **Live proof (gates enablement and the epic tick; not run)** — on
  ops-qa. Preconditions: deployed core contains `826eb8b9d2` with 367
  and 368 applied; `git diff --stat` between the pin and the deployed
  core SHA, over the pinned sources plus
  `collector_terminal_failure_ack.go` and `apilib/admin/terminalfailures.go`,
  is empty; both grant manifests are applied; `actor_id_hash`,
  `configuration`, and `SELECT *` return 42501; `pg_is_in_recovery()`
  is false through the reader DSN; the probe result and the
  primary-line arithmetic are recorded. OFF baseline: unfiltered
  default, limit 1, limit 500 and 501, each selector alone and
  combined, a selector that matches nothing, a whitespace-padded
  selector, the `{}` body, and acknowledgements on an enabled, a
  disabled, a deactivated, and (if one exists) a missing instance. ON:
  the same calls byte-equal, with every header difference classified;
  bad JSON in both Accept shapes; the auth matrix (no credential 401,
  foreign Bearer and session cookie relay); zero core-origin requests
  with the `local_ok` increment, the `acknowledgements_query` counter,
  and two or three PG spans; acknowledge through core, then the ON list
  shows the new row first on the first call; `EXPLAIN (ANALYZE,
  BUFFERS)` under the reader role for S2 unfiltered at limit 500, with
  kind and instance, with scope only, and for S3; p50/p95 ON versus
  OFF; the role's connection count under 20 concurrent calls; two pods
  return equal answers during a surge; rollback is byte-equal to the
  first baseline. A not-current drill runs only in an owner-approved
  window.

## Unverified list (retained)

- Census numbering authority: #169-171 / #318-336 are
  census-local (snapshot carries no IDs; counts reconcile 3+19).
- Served 279 vs mounted 284 (`disclosed_absent` 5) not
  investigated; none of the 22 are among the absent (all 22
  verified present in `served_operations`).
- No production runtime yet (no server started); core
  tx/lock/idempotency claims are source-inspected at eshu
  `083351b` with no live PG/Neo4j or test run. The #335, #324,
  #325, and #170 lane suites ran green in this step (`go test ./api/
  ./cmd/... ./internal/...`, plus the env-gated
  `TestAdminReadLiveProof`, `TestAdminReadDeadLettersLiveProof`,
  `TestAdminReadDecisionsLiveProof`, and
  `TestAdminReadReindexProgressLiveProof` against local PG);
  every other row's wave-freeze tests were re-run, not just read.
