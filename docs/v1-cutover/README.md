# V1 cutover inventory — [#111](https://github.com/freefsm-project/freefsm/issues/111)

**Contraction and release blocked.** The [batch ledger](batches.md) inventories
173 migrations at `5ac2da6`. Match full names against each installation.
Expansion alone grants no authority. Verify the mapping and canonical consumers
before switching; remove a representation only after proving that no reader or
writer still depends on it, including history, export, backup and recovery.

**Phase 3 working changes:** the Go migration runner reconciles assignment
JSON and relational rows in both directions. If review is required, keep
traffic and workers stopped. At the [exact checkpoint before `076_job_dispatch`](batches.md#dispatch-review-before-startup),
use authenticated offline maintenance for [authorization activation](../authorization-preflight.md)
if pending, then [Job dispatch review](../job-dispatch.md). Legacy `admin`
status cannot approve dispatch. Regenerate pending [Asset association reviews](ownership.md#asset-review-snapshots)
against the updated company evidence.

**Before the first post-upgrade sync:** stop old writers and reconcile unsent
edits and uncertain operations against the old installation. Unchanged valid
Contact baselines remain usable. A stale selection or lost membership can
trigger `409 resnapshot_required` even on a read. The protected reference
client then purges sensitive pending content. **Unsent edits can be lost.**
Follow [Contact upgrade and pending work](../api-job-sync.md#contact-upgrade-and-pending-work);
reauthorize, resnapshot and check original receipts. A purge is neither a
restore nor proof a write failed. Never replay an old queue automatically.

## Contract decisions

The table describes current authority at `5ac2da6`. Earlier commit-specific
observations in the ledgers document historical consumers. Test references
identify coverage; recorded runs apply only to the builds exercised.

| Domain | Current authority and retained dependencies | Next decision or blocker |
|---|---|---|
| [Authorization](authorization.md) | At `fe7dfa8`, conversion controls and administrative history consulted legacy labels. #111 uses current grants for detail controls, history links and conversion lineage. `/me` still requires the legacy display label. Only protected Administrator automatically receives new permissions. | Review every account, including disabled users. Verify [registered routes](../../internal/handlers/authorization_cutover_test.go), preserve client compatibility and isolate unbound callers before dropping `users.role`. |
| [Field API](field-api.md) | Password login returns 410; pair devices. [Job reads](../../internal/authorization/field_job_links.go) check selected links and grants. [Checklist reads](../../internal/authorization/subtasks.go) require reviewed identities, not JSON positions. | Account for every client, quarantined session and outstanding operation. Verify [sync continuity and invalidation](../../internal/handlers/assigned_contact_membership_test.go) across the upgrade. |
| [Workflows, planning, fields and time](workflows.md) | Archive closes ordinary Job edits; finished categories still feed reports. Retain checklist JSON, assignment projections, notes baselines and captured field pairs. Occurrence service code remains despite route denial. | Review Status IDs, Subtask mappings, dispatch, notes, shared-field cycles and clock conflicts. Resolve malformed or archived review targets without inventing history. |
| [Ownership and masters](ownership.md) | Preserve original authors, uploaders and typed parents. [Comment preflight](../../internal/database/comment_ownership_preflight.go) checks recorded relationships. Job forms and SQL mirrors still read or write singular selections. | Resolve identity and association conflicts, verify durable bytes, and compare scope across browser, sync, Activity and CSV download. A selection alone grants no access. |
| [Files](ownership.md#file-preflight-and-remediation) | Working change: check uploader, company and typed parent before 042 settlement and validate any recorded remover from `058_file_publication` onward. Retain archived and hidden parents; Lease support starts at `108_lease_collaboration`. | Stop writers, reconcile the reported File ID against verified source evidence and rerun. Verify bytes and receipts separately. No database verification for this new preflight. |
| [Invoice Assets](invoice-assets.md) and [Items](items.md) | Invoice detail and PDF still consume one eligible selected Asset. Item selection retains shared NULL ownership; Pricebook and Cost remain separate. | Decide singular Asset semantics and review unresolved Item owners, including archived rows and sensitive exports. Do not infer a primary or owner. |
| [Finance, conversion and Delivery](financial.md) | Maintenance-only 042 replaces inline payments atomically. Manual Status is distinct from derived settlement. Historical arithmetic, receipt readers, conversion cycles, frozen PDFs and outbox evidence remain required. | Resolve Void conflicts before admission. Reconcile money, numbers, hidden records and queued attempts; rehearse interruption around 042/044 without replaying committed batches. |
| [Other batches and consumers](batches.md#cross-cutting-consumer-and-review-gates) | Retain settings, Lease dependencies, operation receipts, worker outcomes and separate activity/audit streams. | Verify populated intermediate schemas, restart, restored sessions and mail policy before admitting work. |

## Evidence boundary

* **Earlier builds:** [#109 history](fixtures.md#what-was-actually-exercised)
  includes focused native RC1 upgrade, cold rollback and clean loaded stops
  against `1a227f6`. Those results do not transfer to this candidate.
* **#111:** [two recorded database checks](fixtures.md#ticket-local-database-checks-prior-run)
  used v0.7.0 SQL and synthetic rows: archive/conversion/File preservation on
  rerun and unchanged state on repeated association refusal. The original
  rich source remains blocked. Test names elsewhere identify coverage, not
  proof of execution.
* **Contact sync:** guarded run `19b53f7` passed
  [both Contact tests](../../internal/handlers/assigned_contact_membership_test.go):
  `TestAssignedContactUpgradeContinuity` replayed simulated installed anchors
  and checked successor invalidation; `TestAssignedContactMembership` checked
  removal and stale selection cleanup. Neither exercised a device's pending queue.
* **Pending:** complete the [supported-source matrix](fixtures.md) on matched
  Debian and FreeBSD builds: explicit/startup parity, authenticated allow/deny,
  rerun, interruption, restart, recovery and previous-binary rollback with
  matching database and files. Record actual lint, database, browser and API
  results and skips. Keep access closed on unresolved required mappings or
  unexplained differences; earlier migration checkpoints can survive failure.
