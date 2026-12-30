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

### Phase 2 checklist operations (5ac2da6 plus working edits)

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
