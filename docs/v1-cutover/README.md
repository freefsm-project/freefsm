# V1 cutover inventory — [#111](https://github.com/freefsm-project/freefsm/issues/111)

**2027-01-02 · [Acceptance matrix](acceptance.md): 22 of 23 passed.**
#111 passed all 12 criteria. #109 passed 10 of 11; only AC8, native recovery
after interrupted restore, remains blocked. Debian and FreeBSD passed the
[rendered access and audit checks](authorization.md#rendered-access--2027-01-02)
in both migration modes.
Contraction and release remain blocked.

The revised host candidate passed the full configured suite `closure-suite-002`
(manifest SHA-256 `14be30daabdbe0f46fe6a5adc69931c49b12c7deb1c43bd8f84294344f907d77`):
2,268 root tests and 5,975 subtests passed, with the same 13 root skips.
The separate [FreeBSD cold rollback](shutdown.md#ac5--passed-cold-rollback)
passed #109 AC5 on the revised candidate. The earlier
[native receipts](fixtures.md#native-fixture-receipts) remain attributed
to `3d8672b`. The [batch ledger](batches.md) reconciles
all 173 migration names at `3d8672b`. Match full names against each installation
and check the [authority and consumer index](consumers.md) for readers, writers
and retention decisions.
Expansion alone grants no authority. Verify the mapping and canonical consumers
before switching; remove a representation only after proving that no reader or
writer still depends on it, including history, export, backup and recovery.

**Dispatch:** the Go migration runner reconciles assignment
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

The table summarizes the `3d8672b` consumer review. Earlier commit-specific
observations in the ledgers document historical consumers. Test references
identify coverage; recorded runs apply only to the builds exercised.

| Domain | Current authority and retained dependencies | Next decision or blocker |
|---|---|---|
| [Authorization](authorization.md) | At `fe7dfa8`, conversion controls and administrative history consulted legacy labels. #111 uses current grants for detail controls, history links and conversion lineage. `/me` still requires the legacy display label. Only protected Administrator automatically receives new permissions. | Review every account, including disabled users. Verify [registered routes](../../internal/handlers/authorization_cutover_test.go), preserve client compatibility and isolate unbound callers before dropping `users.role`. |
| [Field API](field-api.md) | Password login returns 410; pair devices. [Job reads](../../internal/authorization/field_job_links.go) check selected links and grants. [Checklist reads](../../internal/authorization/subtasks.go) require reviewed identities, not JSON positions. | Account for every client, quarantined session and outstanding operation. Verify [sync continuity and invalidation](../../internal/handlers/assigned_contact_membership_test.go) across the upgrade. |
| [Workflows, planning, fields and time](workflows.md) | Archive closes ordinary Job edits; finished categories still feed reports. Retain checklist JSON, assignment projections, notes baselines and captured field pairs. Occurrence service code remains despite route denial. | Review Status IDs, Subtask mappings, dispatch, notes, shared-field cycles and clock conflicts. Resolve malformed or archived review targets without inventing history. |
| [Ownership and masters](ownership.md) | Preserve original authors, uploaders and typed parents. [Comment preflight](../../internal/database/comment_ownership_preflight.go) checks recorded relationships. Job forms and SQL mirrors still read or write singular selections. | Resolve identity and association conflicts, verify durable bytes, and compare scope across browser, sync, Activity and CSV download. A selection alone grants no access. |
| [Files](ownership.md#file-preflight-and-remediation) | Check uploader, company and typed parent before 042 settlement and validate any recorded remover from `058_file_publication` onward. Retain archived and hidden parents; Lease support starts at `108_lease_collaboration`. | 2027-01-01: all seven host preflight tests passed (one schema stub and six PostgreSQL 18.3 fixtures, including `TestFileOwnershipRecordedRemover`). On refusal, stop writers, reconcile the File ID and rerun. Verify bytes and receipts separately. |
| [Invoice Assets](invoice-assets.md) and [Items](items.md) | Invoice detail and PDF still consume one eligible selected Asset. Item selection retains shared NULL ownership; Pricebook and Cost remain separate. | Decide singular Asset semantics and review unresolved Item owners, including archived rows and sensitive exports. Do not infer a primary or owner. |
| [Finance, conversion and Delivery](financial.md) | Maintenance-only 042 replaces inline payments atomically. Manual Status is distinct from derived settlement. Historical arithmetic, receipt readers, conversion cycles, frozen PDFs and outbox evidence remain required. | Resolve Void conflicts before admission. Reconcile money, numbers, hidden records and queued attempts. See the host interruption result below. |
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
* **`3d8672b`:** both native targets exercised fresh and predecessor v0.7.0
  upgrades and published RC1 separately. The [fixture results](fixtures.md#native-fixture-receipts)
  distinguish pending authorization, reviewed continuation and fresh paired
  access. Keep access closed on unresolved required mappings or unexplained
   differences; earlier migration checkpoints can survive failure.
* **`closure-suite-002` (host only):** [reviewed browser activation and settlement authority](authorization.md#reviewed-authority-evidence--2027-01-01)
  and [fictional pending work](field-api.md#synthetic-client-inventory--2027-01-01)
  passed. `TestStartupInterruptedSettlementCutover` interrupted Linux startup
  during 044. Admission stayed closed and worker claim tables were absent.
  The ledger retained 042 and 043; only normalized settlement remained.
  After renewed review, explicit migration and restart preserved the original
  receipt, 12,500 cents paid, 10,000 allocated and 2,500 credited without
  replaying 042.
