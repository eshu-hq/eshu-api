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
| 169 | `GET /api/v0/admin/delta-union/completeness` | d3ReadGate-gated; flag-gated local compute (`ESHU_API_DELTA_UNION_COMPUTE`, default OFF) | `api/d3trio_wave.go:69` (kept) | `api/router.go:141-146` via `s.d3ReadGate` + `s.d3TrioTerminal(entry)` (`api/router.go:143`, terminal `serveAdminDeltaUnionRouted`, `api/delta_union_compute.go:109`) | OFF: unchanged, `api/d3_terminate.go:96` (`viaNative`); ON, shared-key class: none — local `apilibadmin.ServeDeltaUnionCompleteness` (`api/delta_union_compute.go:166`) over the dedicated delta-union reader (`internal/deltaunionread`) + graph runner (`local_ok` / `local_503` / `local_retryable_503`); foreign classes relay `api/d3_terminate.go:185` either way (P0 block below) |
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
`docs/reference/configuration.md`). The #322 and #321 lanes read their
own `ESHU_API_COLLECTOR_FAILURE_READ_DSN` (#322 P0 block), not this
pool. No writer credential exists in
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
| 169 | `GET /api/v0/admin/delta-union/completeness` | A trio | PG (active facts/generations, core reads through the writer handle, `serve_router.go:456-459` at `725b5a89`) + Neo4j read-only; flag-gated dest lane: `internal/deltaunionread` (dedicated primary-pinned pool, role `eshu_api_delta_union_read`, binding `internal/adminread`) + `internal/graphread`, not migrated until live proof | UNKNOWN beyond shared key + core backstop | read-only; explicitly never repairs |
| 170 | `GET /api/v0/admin/reindex/progress` | A trio | PG-only reads (via writer-handle maintenance stores) | UNKNOWN beyond shared key + core backstop | read; no write |
| 171 | `GET /api/v0/admin/shared-projection/tuning-report` | A trio | none (static pinned constants) | UNKNOWN beyond shared key + core backstop | read; no store |
| 319 | `POST /api/v0/admin/changed-since/poisoned-links/query` | B query | PG-only bounded read via `readStore` | UNKNOWN beyond shared key + core backstop | read-only candidate |
| 321 | `POST /api/v0/admin/collector-failures/acknowledgements/query` | C terminal-failure | PG read via Acknowledger (writer store, not `ReadStore`, `collector_terminal_failure_ack.go` at the pinned parent `f0b5ae9a3661`); flag-gated dest lane: `coreserve.NewCollectorFailureReader` behind `internal/failureread` on the dedicated primary-pinned reader pool (`CollectorFailureReadGrants`, probed at boot; typed #11715 projection read only for hosted-sensitive records); the satellite mirror is deleted and core's vocabulary is pinned by test; not migrated until live proof | UNKNOWN beyond shared key + core backstop | read-only; no write, lock, or audit |
| 322 | `POST /api/v0/admin/collector-failures/query` | C terminal-failure | PG read via Acknowledger (writer store, not `ReadStore`, `collector_terminal_failure_list.go` at the pinned parent `f0b5ae9a3661`); flag-gated dest lane: `coreserve.NewCollectorFailureReader` behind `internal/failureread` on the dedicated primary-pinned reader pool (`CollectorFailureReadGrants`, probed at boot; typed #11715 projection); the satellite mirror is deleted and core's vocabulary and window are pinned by test; not migrated until live proof | UNKNOWN beyond shared key + core backstop | read-only; no write, lock, or audit |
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
  - #169 lines (flag-gated, dark): the dedicated delta-union
    reader pool carries the primary line, not the replica line — the
    lane never touches the shared admin reader pool, role, or DSN.
    Primary line (`internal/poolbudget/primary.go`: server 1000,
    standing fleet 873, headroom 60, 1 + 1 replicas, share 33):
    reader alone 3 is `3 x 2 + 873 + 60 = 939`; census-#322 defaults
    (10 + 10 + 2 = 22) plus delta 3 is 25 (`983`, spare 8); the
    twelve-auth worst case (26 + 4) plus delta 3 is 33 (`999`, spare
    0); adding failureread 2 is 35 and refuses (1003). Graph line
    `4 x (1 + 1) = 8 <= 8` (`internal/graphread/budget.go:14-22`; the
    Neo4j ceiling is an arbiter allowance, not a measured server
    limit). Admission 2 per replica leaves 1 of the 3 dedicated pool
    connections spare for recycle and validate headroom.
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
  `cmd/eshu-api/delta_union_boot.go:52`, called at
  `cmd/eshu-api/boot.go:169`, after the admin mutation lanes). OFF
  calls `serveD3Terminated`
  unchanged: the d3trio tests, `api/testdata/route_table.golden`,
  and `openapi/spec_snapshot.json` pass with zero edits, and
  `api/d3_terminate.go` and `api/router_admin.go` are untouched.
  OFF reads only the flag and never calls the reader source
  (`TestApplyDeltaUnionComputeOffReadsOnlyTheFlag`).
- **Store class** — dedicated reader role
  `eshu_api_delta_union_read` on its own primary-pinned pool
  (`internal/deltaunionread`, `ESHU_API_DELTA_UNION_READ_DSN`,
  never the shared admin reader DSN): `(*Store).ReadDeltaUnionActive`
  (`internal/adminread/deltaunion.go`, bound through
  `adminread.NewStoreFromPool`), four statements byte-identical to
  core at `725b5a89` (`TestDeltaUnionSQLMatchesUpstream`), plus the
  Neo4j runner (`internal/graphread`), composed by the pinned apilib
  `DeltaUnionCompletenessChecker` (MaxRepos 0 = 500, as core). The
  seven sibling lanes stay on the shared replica pool untouched.
- **Auth class** — shared-key only. Census claim
  `{GET /api/v0/admin/delta-union/completeness,
  Server.serveAdminDeltaUnionLocal, shared-key}`
  (`TestDeltaUnionCensus`), P-READ (5 postgresql + 1 neo4j spans,
  `TestDeltaUnionProofRead`) and P-FLOW (`TestDeltaUnionProofFlow`)
  zero-core proofs. Foreign classes and the dark N3 session-allow
  branch still reach core through `d3ReadGate`.
- **Consistency** — primary only, in three layers. Core reads
  through its writer handle; the check compares ACTIVE facts with
  the graph, and an unfenced replica can be arbitrarily stale (false
  mismatches and false completes), so ADR-0002:89-93 does not allow
  a replica here. (a) The connect-time pin
  (`adminwrite.PinnedConnConfig`): every physical connection
  refuses a superuser login, a standby, and a read-only primary,
  and starts with `search_path=public`. (b) The per-request probe:
  the reader probes `pg_is_in_recovery()` first and answers the
  permanent unconfigured 503 on a standby, and a standby refusal
  from the pin maps to the same verdict. (c) `target_session_attrs`
  in the DSN is optional defense-in-depth only, no longer the load-
  bearing operator pin. The `pg_is_in_recovery()` probe and the four
  reads are separate pool queries, so on a pooler that repoints an
  open connection past the pin, the per-request probe still refuses.
  A physical standby cannot be stood up in these fixtures; the
  hermetic per-request pins are the stated proof.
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
  by secretKeyRef (the new `ESHU_API_DELTA_UNION_READ_DSN`, never
  `ESHU_API_ADMIN_READ_DSN`); the delta role
  `eshu_api_delta_union_read` holds exactly
  `deltaunionread.ReadGrants()`: schema `USAGE` on `public`,
  column `SELECT` on the nine `scope_generations` columns the four
  statements reference, and column `SELECT` on the six
  `fact_records` columns, proven live with ungranted columns
  (`source_uri`, whole `payload`, whole-row `SELECT *`) and writes
  denied (`TestAdminReadDeltaUnionLiveProof`,
  `TestDeltaUnionReaderLive`). The two grants leave the
  `eshu_api_admin_read` block (the `scope_generations` table grant
  stays there for reindex-progress); the `fact_records` column grant
  and the delta paragraphs are recorded as revocable from
  `eshu_api_admin_read` wherever applied for #169. Divergence: no
  boot schema probe runs for this lane — `ProbeAdminMutationSchema`
  refuses input for the columns the role holds (only five of the
  nine `scope_generations` columns and none of `fact_records` have
  expected shapes), so a missing grant surfaces per request as
  `42501` (the fixed 500), never as a boot-time 503; the probe rows
  (`eshu_schema_migrations`) are deliberately not granted. Follow-up
  is a core ask (`coreserve.DeltaUnionReadGrants` + shapes), not this
  PR. Residual: `payload` is the whole JSONB, so the role can read
  every fact payload; a column grant cannot narrow JSON keys.
  Accepted for ops-qa only (the pod already holds the shared Neo4j
  credential and the shared API key); before ops-prod, narrow it or
  record owner acceptance. Shared Neo4j credential on Community
  Edition: the allowlist and read-mode sessions are not a security
  boundary (owner sign-off on #169); ops-prod needs the separate
  user.
- **Telemetry** — dispatch outcomes `local_ok`, `local_503`,
  `local_retryable_503`, `denied`;
  `eshu_api_delta_union_checks_total{result}`; one structured line
  per check (`docs/telemetry.md`); one postgresql/read span per
  statement plus `graphread.delta_union_graph_files`; one boot info
  line `delta-union reader pool configured`
  (`per_replica_conns`, `primary_line_total`). No
  `eshu_api_db_pool_*` series and no connect-failure counter exist
  for `delta_union_read` (pgxpool exposes no connector hook);
  `docs/telemetry.md` records the absence.
- **Closure golden** — unchanged (476 packages; `apilib/admin`
  already present).
- **Rollback** — unset the flag and redeploy: the route forwards to
  core byte for byte (`TestDeltaUnionOffRollbackRelaysByteForByte`).
- **Live proof (gates enablement, not merge; not run)** — on ops-qa:
  preconditions (delta role and D11 grants applied,
  `pg_is_in_recovery()` false through the dedicated reader DSN
  (`ESHU_API_DELTA_UNION_READ_DSN`) on the primary,
  `max_connections` and the primary-line arithmetic,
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

**Status** — flag-gated, wired to core's reader; the mirror is
deleted. Merge is not enablement. Since eshu-hq/eshu-api#322 PR 1 the ON
lane serves through `coreserve.NewCollectorFailureReader` (coreserve
v0.3.0) on a dedicated primary-pinned reader pool, so core owns the list
SQL, the window, the resolved and acknowledgement-cover predicates, and
the bounded failure-class vocabulary on the served path. PR 2 deleted
the mirror (`internal/terminalfailure`, the `internal/adminread`
collector-failures and acknowledgements stores, their ten
`contracts/upstream` pins, and the two `scripts/parity.d` fragments)
after the live differential ran green in the blocking `live-postgres`
job on the merged tree (job 141554087001, run 46328939961, push of
`27044c7`); pinned tests replace it (proof below). The route counts as
migrated only after the ops-qa live proof.

- **Lane** — the d3Wave entry stays (`api/d3_wave.go:111`); only its
  terminal changes, through one expression at `api/router.go:132`
  (`s.d3WaveTerminal(entry)`, `api/d3_wave_terminal.go:15`), which
  returns `serveAdminCollectorFailuresRouted`
  (`api/collector_failures_compute.go:98`) for this path and
  `serveD3Terminated` for every other entry except #321, which takes its own switch (#321 block). The switch
  reads `ESHU_API_COLLECTOR_FAILURES_QUERY_COMPUTE`
  (`api/collector_failures_compute.go:48`, `1`/`true`, default OFF,
  read once at boot by `applyCollectorFailuresCompute`,
  `cmd/eshu-api/collector_failures_boot.go:31`, called at
  `cmd/eshu-api/boot.go:185`, after the delta-union reader and the admin
  mutation lanes). OFF reads
  only the flag, never calls the reader source, opens no pool, and calls
  `serveD3Terminated` unchanged
  (`TestCollectorFailuresOffRollbackRelaysByteForByte`,
  `TestApplyCollectorFailuresComputeOffReadsOnlyTheFlag`, and the live
  `off rollback` leg); the D3 tests,
  `api/testdata/route_table.golden`, and `openapi/spec_snapshot.json`
  pass with zero edits, and no file under `api/` changed in PR 1. PR 2
  changed `api/` comments and tests and shrank the stage allowlist
  (`terminalFailureStoreSteps`) to `internal/failureread`'s two steps;
  the labels it dropped were sent only by the mirror, so no emitted byte
  changed.
- **Store class** — `failureread.Store`
  (`internal/failureread/store.go`), the host adapter around core's
  reader, asserting apilib `TerminalFailureReadStore` (no acknowledge).
  Role: a dedicated login (suggested name
  `eshu_api_collector_failure_read`) holding exactly
  `coreserve.CollectorFailureReadGrants()` plus
  `coreserve.AdminMutationSchemaProbeGrants()`. Pool:
  `ESHU_API_COLLECTOR_FAILURE_READ_DSN` (secret) and
  `ESHU_API_COLLECTOR_FAILURE_READ_MAX_CONNS` (default 2, from 2 to the
  primary's `max_connections`), opened lazily through
  `adminwrite.OpenPinnedWith` with core's bounded connector, so the
  superuser, standby, and read-only refusals and the forced
  `search_path=public` are the writer lanes' own. One memoized source
  (`cmd/eshu-api/collector_failure_reader_boot.go`) opens it once for
  #322 and #321. It is not the admin read pool: that role holds the
  table grants of seven other lanes, and the reader keeps to its own
  manifest. Statements, each closed before the next, so one request
  holds at most one connection: (S1, satellite) `SELECT
  pg_is_in_recovery()` on the reader pool; (S2, core)
  `projectedTerminalFailureInstanceQuery`, the five projection columns
  by `instance_id` and `collector_kind`; (S3, core)
  `terminalFailureListQuery` over `workflow_work_items` joined to the
  acknowledgements. Limits (default 100, cap 500) are core's.
- **Manifest** (`CollectorFailureReadGrants`, three column-SELECT rows
  and one schema row): `USAGE` on schema `public`; `SELECT
  (collector_kind, deactivated_at, enabled, extension_hosted,
  instance_id, projection_current, scan_interval_ns)` on
  `collector_instances`; `SELECT (collector_instance_id, collector_kind,
  last_failure_class, last_failure_operation, scope_id, status,
  updated_at, work_item_id)` on `workflow_work_items`; `SELECT
  (acknowledged_at, actor_class, collector_instance_id, collector_kind,
  correlation_id, failure_at, failure_class, reason, scope_id,
  work_item_id)` on `collector_terminal_failure_acknowledgements`. It is
  the union of the satellite's former `CollectorFailuresGrants` and
  `CollectorAcksGrants` (deleted in PR 2); `actor_id_hash` is never
  granted. The five column-SELECT grants those two manifests put on
  `eshu_api_admin_read` (`collector_instances` twice,
  `workflow_work_items`, and `collector_terminal_failure_acknowledgements`
  twice) served only the deleted mirror and may be revoked wherever they
  were applied; no served lane reads through them.
- **Probe policy** — the boot probes the reader role with
  `coreserve.ProbeAdminMutationSchema` against the manifest
  (`probeAdminMutationRole`, `cmd/eshu-api/admin_mutation_probe.go:44`,
  log role `collector_failure reader`). Only `compatible` serves. Owner
  decision 8 applies unchanged (`docs/internal/decisions/admin-mutations/README.md`,
  decision 8): `unknown` fails closed, as do `incompatible`, refused
  input, a failed or timed-out probe, a missing DSN, and a nil reader.
  Each leaves both read lanes unconfigured (the apilib not-configured
  503, never a forward, one error line per ON lane naming the missing
  pieces) until the next restart; none refuses the boot. Invalid reader
  configuration and a primary-line overflow refuse the boot.
- **Instance rules (core's)** — no row, `enabled = false`, or a non-NULL
  `deactivated_at` returns the empty page; an enabled live row whose
  `projection_current` is not TRUE, or whose `extension_hosted` is NULL,
  fails closed with core's `ErrCollectorInstanceProjectionNotCurrent`.
  coreserve v0.3.0 exports neither that sentinel nor its type, so the
  adapter recognizes core's fixed refusal text on the error chain and
  returns `failureread.ProjectionNotCurrentError`
  (`TestListTerminalFailuresNotCurrentFromCore` drives the real reader
  and fails if core changes the text). A core export is the follow-up.
- **Auth class** — shared-key only. Census claim
  `{POST /api/v0/admin/collector-failures/query,
  Server.serveAdminCollectorFailuresLocal, shared-key}`
  (`TestCollectorFailuresCensus`). The P-READ and P-FLOW zero-core
  proofs (`TestCollectorFailuresProofRead`,
  `TestCollectorFailuresProofFlow`) drive the served pair,
  `failureread.NewStore` over `coreserve.NewCollectorFailureReader`, on
  a scripted `database/sql` connector: two store spans per read, four
  per flow. `d3ReadGate` is
  unchanged: foreign Bearer and session cookies relay to core, no
  credential gets the dest 401, and the dark N3 session-allow branch
  still forwards (`api/d3_terminate.go:136`). ON order is core's: nil
  store 503, bad JSON 400, 403 with core's text, field 400, then the
  store (`TestCollectorFailuresOnCoreOrder`).
- **Consistency** — primary only. Core reads this route through its
  writer store, and acknowledge-then-list is a read-your-writes flow
  (ADR-0002:89-93); core's README leaves the standby check to the host.
  S1 runs on every request because the connect-time pin alone misses a
  pooler that repoints an open connection. A standby, by S1 or by the
  pin, answers the not-configured 503. Enablement no longer moves the
  replica-safe sibling lanes to the primary: the dedicated reader pool
  is the owner's named alternative (comment on #322), taken here for
  #321 and #322 only; #169 keeps its own precondition.
- **Read-only** — SELECT only; no writes, DDL, locks, or audit.
- **Budgets** — 30 s request budget (`CollectorFailuresRequestBudget`,
  equal to the relay dispatch timeout, under the 45 s write timeout).
  The reader pool joins the primary line: the boot validates auth +
  adminwrite + reader demand jointly against the 33-connection
  per-replica share. At defaults, with every merged mutation lane on:
  auth 10 + the mutation pools 10 (retire, replay, acknowledge, and
  reopen writers at 2 each plus the shared audit pool's 2) + reader 2 =
  22 of 33; fleet `22 x 2 + 873 + 60 = 977 <= 1000`. The admin read pool's arithmetic
  is unchanged. No admission cap or cache: the default ceiling of 2
  queues requests under the census 20-concurrent-call step; watch
  `eshu_api_db_pool_waits_total{pool="collector_failure_read"}` and
  raise `ESHU_API_COLLECTOR_FAILURE_READ_MAX_CONNS` within the budget.
- **Named divergences (each pinned by a test)** —
  (a) a standby answers the not-configured 503
  (`TestReadsRefuseAStandby`, `TestReadsMapTheNotPrimaryPinToReplica`,
  and the api standby legs).
  (b) an enabled instance whose projection is not current answers the
  fixed 500 where core's configuration-reading store answers 200
  (`TestListTerminalFailuresNotCurrentFromCore`, the live `not current`
  case).
  (c) the 30 s budget, satellite-only; expiry answers the fixed 500.
  (d) core's reader sizes the window from the pod clock, so pod clock
  skew moves the window edge by seconds. Core's clock is not injectable
  through coreserve, but the cutoff is bound as `$3` of core's list
  statement: `TestPinnedCoreWindow` reads it on the scripted driver and
  pins the window for seven scan intervals, overflow included. The edge
  is also proven live with margins of at least 5 minutes.
  (e) headers core middleware adds on the relay path: unmeasured; the
  ops-qa live proof classifies each one.
- **Proof** — PR 1, history: `TestCollectorFailureReaderLive`
  (`cmd/eshu-api`, blocking `live-postgres` job, PostgreSQL 18.7) ran the
  new path through the real `build()` and the mirror store over the same
  role in `force_generic_plan`, `force_custom_plan`, and `auto`, and both
  answered the 32-case matrix with equal status, body bytes, and
  Content-Type; the hermetic `TestVocabularyMatchesCoreReader` compared
  the mirror's bounding functions with the real reader for every kind,
  both hosted values, and every class (5568 values). PR 2 retired that
  oracle for pins. The same live matrix now compares each answer's
  status, Content-Type, and full body (each timestamp required RFC 3339
  UTC, then normalized) to literals in
  `cmd/eshu-api/collector_failure_reader_live_golden_test.go`; before
  the oracle was deleted, golden, oracle, and new path agreed in all
  three modes. `internal/failureread/vocabulary_pin_test.go` drives
  `failureread.Store` over core's real reader on a scripted driver and
  compares every answer to literals pinned at coreserve v0.3.0 (parent
  `f0b5ae9a3661`): 59 probe classes for the 23 first-party kinds and one
  extension kind, hosted and not, on both reads (5664 values); nine
  operation inputs either side of the 48-byte bound; the window above;
  and the sha256 of core's `internal/status/collector/terminal_failure_classes.go`
  and `internal/scope/collector_kind.go`, because a class core adds is
  invisible to a behavioral probe. A coreserve bump that changes any of
  it turns a satellite test red and needs a reviewed re-pin; so does a
  comment-only edit to either digested file. There is no second
  implementation now: a bug in core's reader SQL shows only in the
  pinned live bodies and core's own tests. The matrix's 18
  collector-failures cases cover
  (unacknowledged and acknowledged scopes, limit 1 cursor walk, limit 0,
  500, 501, unknown instance, kind mismatch, disabled, deactivated,
  hosted, another kind's class, NULL class and operation, URL-like
  operation, in- and out-of-window rows, a resolved scope, padded
  selectors, bad JSON, a missing field, not current).
- **Security checklist** — shared API key (unchanged); the reader DSN is
  a new secret (secretKeyRef). Proven live under a role holding only the
  manifest plus the probe rows: `configuration`, the projection digest
  and version, `configuration` in a `WHERE` clause,
  `last_failure_message`, `last_failure_status_code`, `actor_id_hash`,
  `SELECT *` on each table, and `INSERT`, `UPDATE`, and `DELETE` on the
  three tables and on `admin_replay_requests` all fail with 42501; the
  pool session runs as that role with `search_path=public` and
  `is_superuser=off`. The reader login is not compared with the writer,
  audit, or auth logins: an operator who points the reader DSN at a
  writer role passes the presence-only probe, so least privilege rests
  on provisioning. Raw `last_failure_class` and
  `last_failure_operation` leave core's reader only bounded; scope ids,
  work item ids, and the cursor reach the response body only.
- **Telemetry** — dispatch outcomes `local_ok`, `local_503` (never
  `Retry-After`), `denied`;
  `eshu_api_terminal_failure_reads_total{operation="collector_failures_query", result}`
  (closed result set unchanged); one redacted structured line per query
  whose `stage` is now `validate`, `authorize`, `primary_check`, or
  `store` (`instance_read` and `list_read` are no longer emitted, and a
  generic store failure no longer logs `collector_kind` and
  `instance_id`); spans `admin collector-failures primary-check` and
  `admin collector-failures read`, one per successful step; pool gauges
  and `eshu_api_db_pool_connect_failures_total` under
  `pool="collector_failure_read"`; core's `postgres.store.error` record
  from the bounded connector carries the statement head and SQLSTATE in
  place of the lost step detail (`docs/telemetry.md`).
- **Closure golden** — unchanged: `go list -deps ./api/... ./internal/...
  ./cmd/...` equals `scripts/coreserve-v0.3.0-closure.txt` (482
  packages); `core/admin/mutation`, `status/collector`, and
  `storage/postgres` were already in it.
- **Rollback** — unset the flag and redeploy: the route forwards to
  core byte for byte and the reader pool never opens. No data migration.
- **Vocabulary skew (named risk, narrowed)** — the served vocabulary is
  the pinned core's, not a satellite copy. After a core deploy that
  registers a new class, the ON lane reports `unknown` or
  `extension_defined` until eshu-api bumps coreserve, and the bump that
  changes the vocabulary fails `TestPinnedCoreVocabulary` or
  `TestPinnedCoreVocabularySource` until the pins are reviewed.
- **Live proof (gates enablement and the epic tick; not run)** — on
  ops-qa: preconditions (deployed core contains the pinned parent with
  367 and 368 applied and zero enabled not-current rows; the reader role
  provisioned with the manifest and probe rows, and the boot probe
  `compatible`; `pg_is_in_recovery()` false through the reader DSN;
  primary-line arithmetic recorded); OFF baseline for an instance with
  unacknowledged and acknowledged failures, one with none, an unknown
  instance, a kind mismatch, and a disabled instance, paged with
  limit 1; ON the same calls byte-equal with every header difference
  classified; the error matrix in both Accept shapes; the auth matrix;
  zero core-origin requests with the `local_ok` increment, the counter,
  and the two spans; acknowledge through core, then list ON shows
  acknowledged on the first call; `EXPLAIN (ANALYZE, BUFFERS)` of S2 and
  S3 under the reader role on the busiest instance; p50/p95 ON versus
  OFF; connection waits under 20 concurrent calls; both pods during a
  surge return equal pages; rollback byte-equal to the first baseline. A
  not-current drill only in an owner-approved window.

## P0 block: #321 flag-gated local compute

**Status** — flag-gated, wired to core's reader on the #322 pool; the
mirror is deleted (#322 block: status). Merge is not enablement. The lane shares the #322 source, pool, role, probe, and
telemetry, and counts as migrated only after the ops-qa live proof.

- **Lane** — the d3Wave entry stays (`api/d3_wave.go:110`). Only its
  terminal changes, through `s.d3WaveTerminal(entry)`
  (`api/router.go:132`, `api/d3_wave_terminal.go:15`), which returns
  `serveAdminCollectorAcksRouted` (`api/collector_acks_compute.go:101`)
  for this path. The switch reads
  `ESHU_API_COLLECTOR_ACKS_QUERY_COMPUTE`
  (`api/collector_acks_compute.go:50`, `1`/`true` trimmed in any case,
  default OFF). `applyCollectorAcksCompute` reads it once at boot
  (`cmd/eshu-api/collector_acks_boot.go:31`, called at
  `cmd/eshu-api/boot.go:188`). It does not collide with
  `ESHU_API_COLLECTOR_FAILURES_QUERY_COMPUTE` or
  `ESHU_API_ADMIN_MUTATION_COLLECTOR_FAILURES_ACKNOWLEDGE_COMPUTE`
  (`TestCollectorAcksComputeFlagParses`). OFF reads only the flag and
  calls `serveD3Terminated` unchanged
  (`TestCollectorAcksOffRollbackRelaysByteForByte`). ON with a missing
  piece logs one error and answers the apilib not-configured 503, never
  a forward. No file under `api/` changed in PR 1, and
  `TestD3WaveTerminalSelector` passes unedited.
- **Store class** — `failureread.Store.ListTerminalFailureAcks` over
  core's reader, on the #322 pool and role (#322 block: store class,
  manifest, probe policy). Statements, each closed before the next: (S1,
  satellite) `SELECT pg_is_in_recovery()`; (S2, core)
  `terminalFailureAckListQuery` over the ten acknowledgement columns,
  trimmed selectors, default limit 100 and cap 500; (S3, core) only for
  hosted-sensitive records, `projectedTerminalFailureAckInstancesQuery`
  (`collector_instances` by `instance_id = ANY`). Core adopted the
  satellite's former S3 and instance rule
  (`collector_terminal_failure_projected.go` at the pinned parent).
- **Instance rule (core's)** — when a record's plain and hosted bounded
  classes are equal, it is emitted with no instance read. A
  hosted-sensitive record whose instance row is missing or of another
  kind emits plain; a `projection_current` row with a non-NULL
  `extension_hosted` emits by that flag; any other row fails the whole
  read with core's not-current refusal, which the adapter maps to
  `failureread.ProjectionNotCurrentError`. Never a default flag, a
  dropped record, or a partial page.
- **Auth class** — shared-key only. Census claim
  `{POST /api/v0/admin/collector-failures/acknowledgements/query,
  Server.serveAdminCollectorAcksLocal, shared-key}`
  (`TestCollectorAcksCensus`). As for #322, the P-READ and P-FLOW proofs
  (`TestCollectorAcksProofRead`, `TestCollectorAcksProofFlow`) drive the
  served pair on the scripted connector: two store spans per read, and
  two statements for a hosted-insensitive record or three when the
  record needs its instance (S1 included). `d3ReadGate` is
  unchanged (`TestCollectorAcksOnGateMatrix`). The ON order is core's:
  nil store 503, bad JSON 400, 403 with core's text, then the store.
- **Consistency** — primary only, as #322: S1 per request and the pin
  at connect; a standby answers the not-configured 503. Enablement needs
  the #322 reader DSN and role, not a move of the shared admin DSN.
- **Read-only** — SELECT only; no transaction, lock, write, DDL, or
  audit.
- **Budgets** — 30 s request budget (`CollectorAcksRequestBudget`),
  under the 45 s write timeout. The #322 reader pool is shared; it adds
  no demand of its own (#322 budgets).
- **Named divergences (each pinned by a test)** —
  (a) a standby answers the not-configured 503.
  (b) a hosted-sensitive acknowledgement whose instance row exists but
  is not `projection_current` answers the fixed 500 where core's
  configuration-reading store answers 200
  (`TestListTerminalFailureAcksNotCurrentFromCore`, the live `acks not
  current` case). For a fence-suppressed disabled public-advisory
  instance this is permanent until eshu-hq/eshu#11755 lands. The
  instance, kind, or scope filter excludes the row and serves the rest.
  (c) the 30 s budget answers the fixed 500 on expiry.
  (d) headers that core middleware adds on the relay path are
  unmeasured; the ops-qa live proof classifies each one.
  (e) the not-current log line carries whichever trimmed selectors the
  filter pinned (`collector_kind` alone, `instance_id` alone, or both) and
  is empty for an unfiltered acknowledgement read (the collector-failures
  query always sets both): the adapter cannot read core's error
  fields until coreserve exports the type, so this is an observability
  downgrade from the deleted mirror, which logged the refused instance
  (`TestCollectorAcksTelemetry` pins the pinned and the empty case).
  There is no clock divergence: this read has no window.
- **Proof** — PR 1, history: the #322 `TestCollectorFailureReaderLive`
  also ran 14 acknowledgement cases in all three plan cache modes with
  equal status, body bytes, and Content-Type against the mirror. Since
  PR 2 each is pinned in the #322 golden file, and the #322 vocabulary
  pin covers this read's bounded class for every kind. The cases: the
  unfiltered read reaching a not-current record, the same read limited
  above it, limit 1 and 501, kind and instance, instance alone and
  padded, hosted-sensitive and insensitive records, a scope, a
  kind-mismatched row, a missing instance row, and bad JSON. An
  acknowledgement written on the primary shows on the next read. At
  coreserve v0.9.22 (bounded pagination) the goldens were re-recorded:
  both lanes add the pagination envelope and refuse limit 501 with 400
  before any query (it was a clamp on collector failures and a 500 on
  acknowledgements); the acknowledgement read probes limit+1 rows, so
  "limited above it" moved to two below the record count and a new
  fifteenth case pins the limit+1 read reaching the not-current record.
- **Security checklist** — the #322 manifest covers this read:
  `reason`, `actor_class`, `correlation_id`, `scope_id`, `work_item_id`,
  and the raw class reach the response body only; `actor_id_hash` and
  `configuration` fail with 42501 (live least-privilege leg). The pod
  already holds the shared key that reads these bytes through core.
- **Telemetry** — dispatch outcomes `local_ok`, `local_503` (never
  `Retry-After`), and `denied`.
  `eshu_api_terminal_failure_reads_total{operation="acknowledgements_query", result}`
  keeps the closed result set. One redacted structured line per query:
  `stage` is `validate`, `authorize`, `primary_check`, or `store`
  (`acks_read` and `ack_instances_read` are no longer emitted). Caller
  selectors are never logged except as divergence (e). Spans `admin
  collector-acks primary-check` and `admin collector-acks read`.
- **Closure golden** — unchanged (#322 block).
- **Rollback** — unset the flag and redeploy: the route forwards to
  core byte for byte. No data migration.
- **Vocabulary skew (named risk, narrowed)** — as #322: the pinned
  core's vocabulary decides both the bounded class and which records
  are hosted-sensitive, until the next coreserve bump.
- **Core issues** — eshu-hq/eshu#11755 (fence-suppressed disabled
  public-advisory rows never become `projection_current`) stands. A
  follow-up on eshu-hq/eshu#11666 asks coreserve to export the
  not-current sentinel and type, so the adapter can replace the
  fixed-text match with `errors.Is` and `errors.As` and log the refused
  instance from the error.
- **Enablement probe** — runnable by the reader role:
  `SELECT i.collector_kind, i.instance_id, count(*) FROM
  collector_instances AS i JOIN
  collector_terminal_failure_acknowledgements AS a ON
  a.collector_instance_id = i.instance_id AND a.collector_kind =
  i.collector_kind WHERE i.projection_current IS NOT TRUE GROUP BY 1,
  2`. Enable only when it returns zero rows, or when every listed
  instance answers 200 under ON with its `instance_id` filter.
  Otherwise enablement waits on eshu-hq/eshu#11755.
- **Live proof (gates enablement and the epic tick; not run)** — on
  ops-qa. Preconditions: deployed core contains the pinned parent with
  367 and 368 applied; the reader role is provisioned and the boot probe
  is `compatible`; `actor_id_hash`, `configuration`, and `SELECT *`
  return 42501; `pg_is_in_recovery()` is false through the reader DSN;
  the primary-line arithmetic is recorded. OFF baseline: unfiltered
  default, limit 1, limit 500 and 501, each selector alone and
  combined, a selector that matches nothing, a whitespace-padded
  selector, the `{}` body, and acknowledgements on an enabled, a
  disabled, a deactivated, and (if one exists) a missing instance. ON:
  the same calls byte-equal, with every header difference classified;
  bad JSON in both Accept shapes; the auth matrix (no credential 401,
  foreign Bearer and session cookie relay); zero core-origin requests
  with the `local_ok` increment, the `acknowledgements_query` counter,
  and the two spans; acknowledge through core, then the ON list shows
  the new row first on the first call; `EXPLAIN (ANALYZE, BUFFERS)`
  under the reader role for S2 unfiltered at limit 500, with kind and
  instance, with scope only, and for S3; p50/p95 ON versus OFF;
  connection waits under 20 concurrent calls; two pods return equal
  answers during a surge; rollback is byte-equal to the first baseline.
  A not-current drill runs only in an owner-approved window.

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
