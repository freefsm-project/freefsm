# Field API cutover (#111)

**Client notice — pre-v1 is incompatible.** Before switching servers, notify
every device owner and integration maintainer. Stop old writers, reconcile
outstanding work against the old installation and keep uncertain intent locked
for explicit review. An array offset, a displayed Status name or a missing
receipt cannot identify what happened. Do not translate or replay old queues.
Record the client/build inventory, reconciliation exceptions and confirmations
with the installation's upgrade evidence. An unaccounted-for writer or an
unresolved mapping blocks contraction and release.

**Before the first post-upgrade sync, include devices that only plan to read.**
The Contact upgrade preserves valid pages and cursors for unchanged Jobs with
no selection or a valid selected member. A baseline with a stale selection,
lost visible membership or a changed valid selection can trigger HTTP 409
`resnapshot_required` (`purge_and_resnapshot`) across the user's session.
The protected reference client then clears credentials, caches and sensitive
pending content. **Unsent edits can be lost.** Only nonsensitive operation
evidence remains for reconciliation. Reauthorize, start a fresh snapshot
without old tokens and check original receipts where authorized. A purge
does not establish write failure or start restore review. See
[Contact upgrade and pending work](../api-job-sync.md#contact-upgrade-and-pending-work).

* `POST /api/v1/session` returns **410 `pairing_required`**. Never send
  passwords. Use [pairing](../device-pairing.md): start `/api/v1/pairings`,
  approve the labelled device at `/pair` in the hosted browser and redeem once
  before the ten-minute deadline. If issuance is uncertain, inspect and revoke
  the labelled session before pairing again. `DELETE /api/v1/session` remains
  authenticated logout. No password exchange or refresh endpoint.
* Get current authority, save `X-FreeFSM-Session-Epoch` and take a fresh
  [Job snapshot](../api-job-sync.md). Use the target format documented for
  each route. Existing direct numeric Job routes remain distinct from opaque
  sync targets. Never use a checklist position, guess a primary link or
  substitute another target after reorder, transfer or removal.
* See local `/api/v1/docs`, `/api/v1/openapi.json` and
  [field operations](../api-job-field-sync.md). Use UUID operation IDs and
  current revisions. Reconcile lost responses by original ID; terminal repair
  requires explicit review and a new ID. Handle typed errors and `Retry-After`,
  ignore unknown response fields and withhold unfamiliar actions. Published
  v1 changes are additive; incompatible changes require a new major (API-06).

## Expand → migrate → contract

Scope: #18 GOV-01, AUTH-01–05, API-01/02/06 and JOB-04. Names below are
`internal/database/migrations` stems, including suffixes where numbers repeat.
These are repository batches, **not** proof they ran at a particular site.
Match each name to `schema_migrations` and retain before/after counts,
exceptions and review evidence. Run under maintenance with a verified
pre-upgrade copy. Resume via the migration runner; do not rerun individual SQL,
reverse 052 with its destructive down script or enable old writers on new data.

| Old representation | Expansion and mapping | Authoritative consumer and contraction decision |
| --- | --- | --- |
| Untyped browser cookie rows; mobile and web token hashes with recorded deadlines | `database/database.go` snapshots absent kind/use as NULL before `052_mobile_sessions` supplies defaults. `072_session_lifecycle` inventories installed rows immutably and adds `session_instance`. Preserve recorded identity, revocation and timing. A backfill is not online activity. | `services/session.go`, `authorization/sessions.go`: wrong kind, expiry, revocation and `review-required` fail closed. Inspect quarantined rows from a fresh session and explicitly revoke, never extend them. Valid installed sessions keep recorded deadlines; no invented pairing provenance. Browser fixed 168 hours; mobile 720 hours from successful online authorization only. |
| Password-issued field login and password-bearing client requests | `074_device_pairing` adds hashed one-use protocol state and audit attribution; no rewrite of users, Roles, grants or sessions. `082_operation_admission`, `084_security_operation_receipts` and `086_offline_authorization` add operation, revocation and lease evidence, never synthetic old receipts. | Hosted password verification issues web sessions only. `api/v1/auth.go` retains the 410 tombstone. New field issuance goes through `authorization/pairing.go` with browser/session/credential recheck and atomic consumption, issuance and audit. `CreateMobile` remains an internal test fixture helper with no product call site. |
| Legacy `users.role`, serialized assignments, scalar `jobs.asset_id` and `customer_contact_id` | `029_job_assignments`, `055_authorization_expansion`, `074_job_planning`, `076_asset_associations`, `077_asset_association_repairs`: retain recorded selections and historical links. Require reviewed grants, current `job_assignments`, exact `job_contacts` membership and operational, not unlinked `job_asset_links` for the same Customer. | `GET /jobs` and `/jobs/{id}` under `/api/v1` require canonical Job View and independent facet visibility. No label fallback. Omit absent, inaccessible, archived or historical Asset/Contact selections; never pick a sibling. Keep the scalar columns for recorded selection and other consumers. A Role label in identity metadata confers no grant. |
| `014_job_subtasks` positional `jobs.subtasks` JSON, including late imports | `076_subtask_identity` saves originals in `subtask_legacy_reviews`. Administrator reviews the exact snapshot; mapping preserves recorded title, order and completion, assigns UUIDs, leaves unknown actor/time NULL. Ambiguous external references require evidence and resolution before adoption. | `job_subtasks` is authoritative. `currentChecklist` supplies direct and sync targets; an array alone, even with UUID-shaped values, is not executable. `PATCH /jobs/{id}/subtasks/{subtask}` and `job.subtask` require stable identity, desired state and completion revision. `/0` is not an alias. Keep recorded JSON, mapping, removed identities, history and receipts. |
| Completed/Canceled treated as closure; unversioned Status and Field Notes | `044_category_status_workflows`, `058_workflow_revisions`, `076_job_execution`, `076_job_field_terminal_receipts`: retain Status identities, current text and recorded activity; baseline revisions are observations, not historical edits. Review unattributed legacy notes before replacement. | Active Jobs remain actionable in **every** Status. Archive closes ordinary field edits; viewing archived history is separate. `status-intents` → `POST /jobs/{id}/status` uses Status ID and both revisions. Notes and Subtasks have independent revisions and grants. No implicit Status transition, attribution rewrite or `job_closed` response. |
| Old local targets, snapshots and uncertain writes | `078_job_sync`, `079_job_sync_continuity` add persistent identities, snapshot and continuity state. No inferred legacy operation, client or receipt. | `/sync/jobs` and `/sync/operations` use current visibility and canonical execution services. A lease or cached capability never authorizes a commit. Resnapshot when continuity is unsafe. Keep admission, receipts and evidence across restart. |

## Consumer cross-check

For list and detail, `authorization/field_job_links.go` checks the selected
Asset and Contact against current canonical membership, company, Customer,
active master and independent View under the actor fence. Context requires
an active assigned Job; All Records does not require assignment but still
requires those exact links. A stale scalar is retained evidence, not authority.
`TestFieldAPISelectedLinksRequireCurrentMembershipHTTP` exercises assigned
and broad readers with siblings, missing Contact membership, same-Customer
historical Asset, transfer and archive. Missing IDs are omitted, never replaced
by a first/primary choice or a synthetic zero.

| Consumer | Evidence and boundary |
| --- | --- |
| Browser and authenticated requests | `handlers/auth.go`, `setup.go`, `middleware/auth.go`, `/pair`, `/sessions`, `/users/{userID}/sessions`; browser session validation and CSRF, own approval/revocation, Administrator inspection. Browser Job planning and `/jobs/{id}/subtasks/review` retain review evidence. Browser-only master editing, planning, archive and exports do not become bearer actions. |
| Field HTTP and synchronization | `api/v1/api.go`, `auth.go`, `jobs.go`, `subtasks.go`, `operation_batches.go`, `authorization/job_field_sync.go`: bearer-only protected routes, independent View, pricing, Status, Notes, complete/reopen and context grants. Direct and batch mutations use `SubmitJobStatus`, `SubmitJobNotes` and `SubmitSubtask`; authorization, lifecycle, operation binding and audit are checked at the transaction boundary. `services/api_mutation.go` legacy positional and clock methods always deny; its old private Role/closure helper has no caller. |
| Workers, reports and exports | No field credential issuer, positional checklist executor or Status closure decision in these consumers. `services/dashboard_work.go` uses finished categories for counts and queues; `handlers/work_reports.go` filters current categories. `authorization/job_operational_exports.go` reads authorized Job/Status facts and rechecks export references. Export and Delivery workers use their own admissions; a completed Job is not cancellation authority. |
| History | `authorization/subtasks.go`, `job_execution.go`, `job_field_sync.go`: retain exact-revision attribution, `subtask_history`, `job_notes_history`, activity and immutable audit. Receipt lookup after scope loss does not grant parent access. No historical events inferred from current editor, timestamps, labels or sort order. |
| Backup and recovery | Whole-database archive includes sessions, inventory, pairings, links, history, receipts and sync state. `backup/database.go` revokes restored sessions and rotates epoch; `127_restore_email_policy` keeps email off. Rollback restores the prior generation. Follow [session recovery](../session-lifecycle.md): ordinary invalidation purges; epoch mismatch locks recoverable pending work until fresh pairing and sync, then discard inaccessible intent and explicitly reconcile the rest. No old epoch means no restore distinction. Post-backup outcomes may be missing. |

### Phase 2 checklist operations (5ac2da6 → 3d8672b)

`authorization/job_field_sync.go` supplies current entries, the review flag
and independent capabilities. At `5ac2da6`, the reference clients accepted
truthy positional identifiers and the generic batch serializer merged queued
intent and routing metadata without checking the Subtask binding.
`api/v1/reference/{subtasks-reference,offline-notes-client}.cjs` now check UUID
identity and completion revision and a boolean desired state. Protected staging
also requires an explicit clear review flag. Before `protected-field-client.cjs`
marks a batch unknown, the Job client checks the outgoing operation ID,
Job target and Subtask ID against the staged record. Invalid work stops for
review without sending or deriving a replacement from the next snapshot.
Reconcile uncertain receipts before any replacement; preserve the captured
revision across drift. Existing authorization-loss purge still applies.

Trace server admission through `api/v1/operation_batches.go` and
`authorization/{operation_batches,subtasks}.go` (`submitSubtaskBound`).
Check `api/v1/testdata/pending-authority.test.cjs`,
`api/v1/testdata/job-field-sync-http.cjs` and `TestSubtaskOfflineReferenceHarness`.
These checks do not establish compatibility with
unidentified installed queues.

## Field cutover evidence — 2027-01-01

Candidate `3d8672b`, Debian 13 / FreeBSD 14.5 development builds, PostgreSQL
16.16. Pairs below are receipt SHA-256 prefixes in that order.
Each pair covers explicit and startup migration, fresh sessions and
restart. See also [reviewed authority](authorization.md#reviewed-authority-evidence--2027-01-01).

* Fresh v0.7.0 (`acde98f850e7` / `32d600ff97df`): hosted pairing, identity
  and capabilities for three accounts, password route 410, empty authorized
  Job snapshot and limited-user denials. An Invoice without a Job yielded
  API 404 for File metadata and download even for the authorized web reader.
* Matching predecessor (`afa9739b9021` / `e4438ec61245`): 27 active Jobs,
  27 synced, selected links and two exact linked Invoice File downloads.
  Limited access returned 403 for Jobs/sync, 404 for detail and denied File
  access. An earlier Debian attempt failed a combined shutdown assertion;
  it contributes no evidence. Fresh pairing did not exercise inherited tokens.

Host PostgreSQL 18.3 passes in the `3d8672b` authorization suite:

* `TestAssignedContactUpgradeContinuity` simulated old anchors with retained
  tokens. An unchanged page and cursor produced no spurious delta; clearing
  a selection while retaining membership invalidated continuity.
  `TestAssignedContactMembership` removed the selected member, observed 409
  `purge_and_resnapshot`, then took a fresh snapshot **with the same bearer**.
  Only the remaining member was visible, with no replacement selection.
  `TestFieldAPISelectedLinksRequireCurrentMembershipHTTP` covered direct reads.
* `TestPairingPersistedBrowser`, `TestSubtaskPersistedBrowser` and
  `TestJobExecutionPersistedBrowserAndOfflineReference` cover rendered host
  workflows. `TestFieldAPIUnreviewedChecklistIsNotAnExecutableTargetHTTP`,
  `TestSubtaskLegacyUpgradeRequiresReviewedMappingHTTP`,
  `TestSubtaskAmbiguousLegacyReferenceRemainsNonDestructivelyBlockedHTTP`,
  `TestSubtaskOfflineReferenceHarness`, `TestJobFieldSyncOrderedStatusAndSubtaskHTTP`
  and `TestFieldAPIFinishedJobsStayActionableUntilArchiveHTTP` cover mapping,
  stable targets, ordered edits and the archive boundary.
* `TestSubtaskAPIRevisionReceiptsAndScopeLossHTTP` and
  `TestOfflineNotesProtectedReferenceHTTP` cover current clients. The Notes
  client reconciled a lost response after unassignment. Separate restore
  checks locked unsent intent, purged inaccessible work and prevented blind
  retry when the original receipt was missing.

### Synthetic client inventory — 2027-01-01

For the [native sources](fixtures.md#native-fixture-receipts) below, the
receipt-pinned setup on each OS created **zero prior field clients, unsent
field edits or uncertain field requests**. No old writer remained at freeze;
there was no client queue to reconcile or replay. This follows from the
fixture construction, not from counting server sessions.

| Source | Before freeze and disposition |
| --- | --- |
| Fresh v0.7.0 | Temporary web upload session ended; source check found zero sessions. Three conversion operations and one Payment had recorded outcomes. Their keys stayed reserved with unknown client attribution. Queued Delivery was server work. Three fresh pairings per observation followed upgrade. |
| Matching and primary v0.5.7 → v0.7.0 | Database and File seeds plus historical initialization only. The matching paired cases above used the same producer hashes as the matching migration cases and made two fresh pairings per observation after upgrade. Primary used offline maintenance review. |
| Published RC1 (`1efc93f8edaf` / `e74dbb6b16b2`) | Web setup, login, Customer creation, File upload and verified download completed before shutdown. No pairing or sync. Web session termination was not asserted. |

Source check: `internal/api/v1/{api,auth}.go` at `4d0a97ee` offered password
sessions and positional writes without Job sync; `e25e34cd` offered pairing,
sync and receipt lookup. Neither route inventory establishes device use.

**Separate host fixtures:** `TestPairingUpgradePreservesInstalledAuthorityHTTP`
preserved an installed mobile session; `TestJobSyncAdditiveUpgrade` used a
preexisting bearer for the first snapshot after two migrations.
`TestOfflineNotesInstalledUpgrade` retained recorded Notes and created zero
lease receipts. None inventories pending work on a device. In the protected Notes
case above, restart blocked resubmission and original-ID lookup returned
the accepted effect after scope loss (one POST). The two unknown Customer
outcomes in the authority checks arose **after** upgrade.

**Revised host candidate, 2027-01-01:** `TestAssignedContactUpgradePendingReferenceHTTP`
passed in [the configured `closure-suite-002` run](README.md)
([#111 AC6](acceptance.md)). A fictional protected Notes client reopened
with one unsent edit and one lost response. Before any further sync, the
writer stopped and original-ID lookup confirmed the submitted edit was
accepted. The submission log established that the other edit was unsent;
review explicitly discarded it. Its 404 alone would have been insufficient.

The fixture simulated cutover by removing the selected Contact membership
on the same database with the installed cursor format. The old cursor
returned 409 `purge_and_resnapshot`. The client purged credentials, cache
and sensitive intent, retaining the submitted ID for review. A fresh
fixture-issued bearer and cursor-free snapshot exposed only the remaining
member with no selection. Reconciliation returned the original effect;
both resubmissions were blocked. One Notes POST and one edit audit remained.
This covers the reference client only. External device inventory, historical
client compatibility and native pairing remain separate from this check.

## Verification and release gate

After applying the named expansions, retain this read-only exception inventory
with the site evidence. Review session IDs in the protected Sessions UI and
Job IDs through the authorized review flows. A missing inventory for a late
import requires inspection before adoption. Never publish the result to clients.

```sql
SELECT session_id FROM session_upgrade_inventory i
JOIN sessions s ON s.id = i.session_id
WHERE i.disposition = 'review-required' AND s.revoked_at IS NULL;

SELECT j.id FROM jobs j
WHERE EXISTS (SELECT 1 FROM subtask_legacy_reviews r
              WHERE r.job_id = j.id AND r.reviewed_at IS NULL)
   OR (j.subtasks <> '[]'::jsonb AND NOT EXISTS
       (SELECT 1 FROM job_subtasks t WHERE t.job_id = j.id))
   OR EXISTS (SELECT 1 FROM job_notes_reviews n
              WHERE n.job_id = j.id AND n.reviewed_at IS NULL);
```

* `internal/database/session_migration_integration_test.go` exercises pre-052
  rows and uncertain mobile timing. `TestPairingUpgradePreservesInstalledAuthorityHTTP`
  omits just 074 pairing before migration; it is not a full historical image.
  `TestPairingBrowserApprovalHTTP`, `TestPairingConcurrentRedemptionAndCancellationHTTP`,
  `TestPairingPersistedBrowser` and `TestPairingOpenAPIConformanceHTTP` cover
  separate protocol boundaries.
* `TestSubtaskLegacyUpgradeRequiresReviewedMappingHTTP` installs the pre-076
  checklist schema. `TestSubtaskAmbiguousLegacyReferenceRemainsNonDestructivelyBlockedHTTP`,
  `TestSubtaskAPIRevisionReceiptsAndScopeLossHTTP`, `TestJobExecutionUpgradePreservesRecordedFacts`,
  `TestJobFieldSyncOrderedStatusAndSubtaskHTTP` and `TestJobSyncAdditiveUpgrade`
  exercise rejection, replay and preservation. The sync fixture omits only
  `078_job_sync` and `079_job_sync_continuity` before applying them.
  `internal/handlers/field_api_cutover_test.go`
  covers password issuance, Role-label independence, selected relationships,
  late imports and actionable finished Jobs. `TestBackupHTTPRoundTrip` covers
  restore separately.
* These fixtures do not enumerate external clients or prove site-specific
  reviews, interrupted whole-installation upgrade or rollback. Record those
  results independently. Keep unresolved sessions quarantined and unreviewed
  Jobs blocked at their affected actions. Do not drop old columns, inventories,
  receipt bindings or compatibility projections on this evidence.
