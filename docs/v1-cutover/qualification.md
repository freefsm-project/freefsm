# Serial qualification for #109 with #111 preservation gates

**2027-01-01 · `3d8672b`:** see [acceptance and remaining gaps](acceptance.md)
and [completed native cases](fixtures.md#native-fixture-receipts). This
protocol grants no permission to start or repeat a trial. It maps the
[#109 AC groups and #18 requirements](../v1-ticket-109-evidence.md) to the
[#111 preservation decisions](README.md). Earlier builds and focused checks
cannot qualify the candidate. Contraction and release remain blocked.

## Decisions before scheduling

* Freeze the candidate revision including working changes, per-OS binaries,
  producer versions, service definitions, PostgreSQL versions, roles, fixture
  manifests, expected differences and independent comparison criteria.
  Cover fresh v0.7.0, installations successfully upgraded to v0.7.0 from
  earlier versions, and every earlier supported v1 release. Retain published
  RC1 upgrade and rollback separately. Reaching v0.7.0 is a prerequisite
  outside the guarantee; no 23-tag direct-upgrade requirement.
* The [synthetic v0.5.7 predecessor](fixtures.md#installations-upgraded-to-v070)
  implies no beta history. Both host variants passed with authorization
  pending after Asset reviews: matching assignments migrated and `primary`
  stopped before `076_job_dispatch` with earlier commits intact. Preserve
  that refusal separately from the authenticated native continuation on
  independent copies with fresh reviews bound to each source.
* [Fresh v0.7.0](fixtures.md#fresh-v070) supplied a synthetic installation
  combining ownership and real uploaded Files, conversion history, nonzero
  settlement with allocations and queued Delivery evidence. Separate cases
  cannot establish coexistence. Bind each review to the exact source snapshot,
  company, affected records and proposed mapping. Block on stale inputs.
  Retain the unresolved `rich-v2` Asset refusal separately; never rewrite
  that source to satisfy this gate.
* Preserve [Phase 2 compatibility](field-api.md) with fictional clients only.
  No beta inventory. Account for each fixture client and stop old writers.
  Reconcile **unsent edits** and uncertain receipts on the old system
  before even a read-only sync; a 409 resnapshot can purge pending work. Never
  replay old queues. Check valid Contact cursor continuity, invalidation after
  membership loss, reauthorization and fresh snapshots. Verify selected Job
  links, Subtask UUID/revision and operation bindings, retained projections,
  `/me` display labels and grant-based capabilities independently.
  Check that Invoice detail and PDF retain the same optional single eligible
  [Asset](invoice-assets.md) and that shared [Items](items.md) retain NULL ownership.

## Separate permissions, in order

Before each operator-approved quiet machine window, require an exclusive lock,
name the monitoring owner, verify containment and document the safe stop
procedure and thresholds for load1/load5, available memory, sustained swap
I/O, disk and elapsed time. Retain prior guards. Fail closed if monitoring
is unavailable or lost: block entry or stop and contain the run. Earlier
guard stops disqualify those runs even where a helper exited successfully.
One stage, guest and trial at a time. Require disposable isolated resources,
blocked external effects and verified closeout (processes, locks, sockets,
ports and disks) before advancing. Each permission ends at its stated scope.

1. **Host only — AC 11 / TEST-05.** Seek approval for guarded `make lint`,
   targeted nonhistorical race checks, then unchanged `make test` with race, browser,
   accessibility and offline-key coverage. Historical cases only inside that
   full suite; never run standalone host historical cases. Budget for the
   unchanged suite’s internal concurrency even with serial launches. Use explicit,
   separate disposable PostgreSQL URLs for installation administration and
   restricted application tests. Never give the application the admin URL.
2. **Native baseline — separate approval per OS.** Debian 13, then FreeBSD
   14.5, both amd64 with PostgreSQL 16 and matching PostgreSQL 16 client
   tools. Require the source matrix, planned cold
   rollback on a separate destination and clean loaded service stop on each.
3. **Fault trials — separate approval per OS and scenario.** Independently
   gate destructive interruption/recovery and service-manager fault trials.
   Specify the target, barrier, signal, containment, recovery and closeout
   before each trial. Foreground controls need their own scope. No retries.

## Native acceptance gates

**2027-01-02 · #109 AC9 / #111 AC10 passed.** Debian and FreeBSD passed the
[rendered access and audit checks](authorization.md#rendered-access--2027-01-02)
in both migration modes. Only [#109 AC8](#ac-8-destructive-restore-prerequisites)
remains blocked in the [acceptance matrix](acceptance.md).

Freeze the whole stopped generation: database, durable Files, other persistent
state, configuration, external keys, binary and service definition. Verify
each clone against that original. Compare full schema, rows, sequences and
File hashes before and after each mode, rerun and restart. Explain every
expected transformation against the source and compare both final schemas.

**Activation paths (AC 9 / AUTH-05).** Review every account including disabled
users. For matching assignments with no dispatch stop, complete pending
activation through the authenticated browser after startup. For the separate
`primary` continuation, authenticate offline at the [exact pre-076 checkpoint](batches.md#dispatch-review-before-startup)
and activate pending memberships. An active same-company protected
Administrator without a forced password change must authenticate and review
the Job and ordered assignments. Verify atomic approval and latest maintenance
audit binding to Job, source, plan, reviewer, Role, time and reason before
resuming under maintenance. Keep ordinary traffic and workers closed throughout review.

| #109 AC / #18 | Required #111 observations on each target |
|---|---|
| 1–4, 10 / OPS-03, TEST-05 | Compare production `-migrate` and ordinary startup on independent exact clones with workers isolated. Require [source checks and checkpoint integrity](fixtures.md#exact-source-and-interruption-controls), including refusal of invalid histories, insufficient privileges and missing/wrong keys before admission. Compare full ledger names and inherited times, IDs, links, actors, unknowns, archived records, numbering and sequence floors, balances, events, receipts and settings. Reconcile generated identities relationally. |
| 9 / AUTH-05 | Reject legacy-only authority and stale evidence. Revoke authority concurrently between the initial check and commit; verify the commit-time check prevents the mutation. Verify audit immutability and rollback on audit failure. After activation and migration compare browser/API allow and deny, File retrieval, operation recovery and persisted reviews across modes. Repeat with fresh logins after process restart. |
| 5 / OPS-03, BAK-03 | After a candidate-only write, restore the previous binary and service definition with the entire compatible cold generation on a separate destination. Verify old login, links, money, File bytes and absence of that write. No down SQL or mixed generations. Keep compatible encrypted product restore and its session/mail policy distinct. |
| 6–7 / OPS-04, TEST-05 | Witness concurrent request, upload, Delivery and background work. Time first signal to exit (30 s including diagnostics) separately from manager stop (35 s allowance). Verify admission and claims stop, acknowledged writes survive and interrupted work recovers. Distinguish clean 0, exhaustion 124, second INT/TERM 130/143 and hard kill. Capture application, service supervisor and systemd/rc.d timings and exits independently of foreground controls. Earlier FreeBSD supervisor exit 1 accompanied application and manager exits 0. Delivery retry cannot establish SMTP acceptance. |
| 8 / BAK-03, OPS-03, OPS-04 | At witnessed migration and destructive restore barriers, verify failed-step rollback, retained checkpoints and descendant fencing. Require journal recovery even when unsupported build metadata disables backups. Witness recovery, pending migrations, policy import, verification and activity replay before listening or worker claims. Observe a real claim afterward, verify restored database and File bytes and check stable restart. Listener sampling alone cannot prove worker ordering. |

### AC 8: destructive restore prerequisites

**2027-01-01 · `3d8672b` · [Blocked](acceptance.md).** The host suite passed
`TestForkedRestoreToolCannotOverlapRestart`, `TestRestoreActivitySIGKILLReplay`,
`TestStartupRecoveryBeforeTCPBind` and
`TestUnsupportedExecutableRecoversInterruptedRestoreBeforeMigration`.
The native recovery fixture for unsupported build metadata was never packaged
or run. Require separate approved, pinned kits for Debian and FreeBSD.

Before either trial, resolve these risks identified by static review:

* Terminal status can precede [operation lock release](../../internal/backup/resolution_contract.md).
  Require evidence of release before the next operation.
* Account for the [production Activity sink's 15-second timeout](../../internal/services/backup_activity.go).
  A timeout cannot establish the intended interruption point.
* Require distinct staged and pre-restore destination File bytes with independent
  hashes. After rollback, verify the destination bytes and matching database record.
* Supplement listener samples with startup ordering evidence and checks inside
  a real worker claim transaction. Verify recovery, migration, policy import
  and Activity replay precede access and claims.

## Stop and record

Stop on unsafe conditions, guard events, drift, missing barriers or evidence,
unexpected failure or skip, unresolved required review, unexplained differences
or incomplete closeout. Keep affected installations isolated and preserve the
checkpoint. Never repair the ledger or reuse approvals. Planned refusal,
resume and idempotence checks must be specified in advance. Preserve failed
attempts; any new attempt requires fresh authorization.

Record sanitized per-case receipts: scope, build and manifest hashes, OS/PG,
source and mode, expected and observed checkpoints, comparison digests,
allow/deny and audit outcomes, timings, exits, counts, skips, guard events,
closeout and remaining gaps. Exclude secrets, personal data, raw logs,
database contents and File payloads.
