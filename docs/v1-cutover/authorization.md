# Authorization cutover ledger (#111)

**Contraction blocked.** Original baseline `28d2b88`; #18 GOV-01, AUTH-01–05,
API-01/02/06, OPS-03, TEST-01/02. Migration names below refer to
`internal/database/migrations/*.up.sql`. A migration in the source tree is
not evidence that a particular installation ran it or approved its mappings.

## Batches and authority

| Batch | Recorded facts → decision | Verification / retention |
| --- | --- | --- |
| Inventory: `001_users` through `054_backup_activity` | `users.id`, company, identity, enabled state and exact `role` (`admin`, `dispatcher`, `tech`) survive. `technician` occurs as a code alias, not a fourth supported stored value. The baseline has no Role IDs or grant history. None of these strings maps to a permission or to a known empty grant set. | Run the [read-only inventory](../authorization-preflight.md) **before expansion**. `database.AuthorizationPreflight` compares full migration names, fields, tables and constraints in one snapshot. Preserve its private report; a fingerprint is neither approval nor a lock. Exit 1: no usable inventory; 2: inspect and review; even 0 does not approve mappings. `authorization_preflight_integration_test.go` covers concurrent inventory, missing grant history and unexpected authority storage. |
| Expand: `055_authorization_expansion` | Existing users ⇒ `ready=false`; nullable `users.authorization_role_id`, separate Roles, permission/scope pairs, grants, reviews, audit and frozen legacy approver IDs. Empty installations alone get nonprotected defaults and first-Admin bootstrap. On upgrade the Dispatcher and Technician rows start empty. | Preserve `users.role` (updates sealed). The snapshot of legacy `admin` IDs **and** matching discriminator allow authenticated transitional review only in `authorization.principal`; do not promote them. No usable reviewer ⇒ block and resolve access with the prior installation. Host credentials do not approve. |
| Repair: `056_permission_catalog_prerequisites` | Correct export scopes and compatible View/facet requirements. Retain incompatible recorded grants; `catalog.go` filters ineffective grants and review flags invalid sets. Affected nonprotected revisions change. | `TestCatalogCorrectionPreservesFactsAndRequiresReviewedRepair`, `TestCutoverCannotApproveAnInvalidRecordedGrantSet`. Review and explicitly repair; never fill missing Views from a label. Also inspect later prerequisite changes `107_draft_lease_billing`, `109_draft_lease_lifecycle` against actual recorded sets. |
| Migrate: `/settings/authorization`, `authorization/review.go` | Authenticated reviewer selects explicit grants and exactly one Role per user, including disabled users and reviewer. `ApproveUser` checks the displayed snapshot and stores user timestamp, Role revision, approver and time. `Cutover` revalidates all decisions and grant sets under lock, updates memberships, flips ready/bootstrapped and audits in one transaction. | Missing/stale decision, invalid assigned grant set, audit failure or deferred last-Admin violation must leave activation uncommitted. Re-read state after lost response; already ready rejects repeat activation. `TestAdministratorReviewedCutoverThroughProductionHTTP`, `TestReviewedUpgradeBlocksUnresolvedMappingsAndPreservesFacts`, `TestApprovalRejectsGrantsChangedAfterDisplayedReview`. Retain immutable decisions in audit; `RemoveRole` deletes matching review working rows, so they are not a permanent history source. |
| Ongoing: `055`, `059_directory_assignment_availability`, `070_invitation_decisions` | Protected ID 1/name/grants guarded; new catalog action goes to protected Administrator at broadest valid scope only. No new nonprotected defaults on upgrade. `SaveRole` validates revisions and dependencies, `AssignReviewedUser` checks the displayed snapshot under lock before changing membership, `RemoveRole` replaces assignments atomically, `SetEnabled(false)` revokes sessions and recovery. Directory availability and invitations are distinct from grants. | `TestReadyRoleAssignmentRejectsGrantsChangedAfterReviewHTTP`, `TestProtectedCatalogAndFreshDefaults`, `TestRoleReplacementIsAtomicAndStaleEditorCannotRestoreGrants`, `TestConcurrentSealedSelfDisablePreservesAdministratorThroughHTTP`. Deferred invariant tests enabled, company-linked, bcrypt-shaped storage; it cannot prove a known usable password. Verify an actual restored login. |
| Session and actor evidence: `052_mobile_sessions`, `057_protected_host_audit`, `070_recovery_purpose`, `072_session_lifecycle`, `074_device_pairing`, `074_protected_audit_evidence`, `113_lease_billing_worker` | Preserve recorded deadlines and revocations; ambiguous inventory requires reauthentication, not invented use. Preserve prior permission/action, actor and Role IDs. New audit inserts capture available event-time identity UUIDs/names, session/device, operation and occurrence. Host UID, anonymous request and billing worker are separate kinds, not Product Users. | Do not backfill missing names, operation times or Role history from current rows. `protectedaudit` reserves zero Role ID for transition. Retain `authorization_audit`, ordinary activity, session inventory and receipts separately. |

### Installed Administrator grants (055 onward)

`CheckMigrationSource` checks installations that record `055_authorization_expansion`,
including restarts with no pending SQL. `Migrate` checks before applying pending
files and again before admission. These read-only checks require unfiltered
access to Roles, permissions and grants. The only protected Role must be ID 1,
named `Administrator`. It must hold exactly one grant per installed permission
at the broadest scope (A, then J, C, O; U and S are standalone), including
`administration` at S.

The `authorization_new_permission` trigger must fire unconditionally after
each permission insert and call the application schema's 055 function. The
check compares its stored body to the shipped source, allowing CRLF line
endings. Even a locally reformatted body requires review.

The function's `ON CONFLICT` also requires the partial unique index shipped
as `authorization_protected_grant_action` on `authorization_grants`, with
`(role_id, permission) WHERE role_id=1`. Preflight checks for a live, valid, write-ready
index with immediate uniqueness, both key columns and the 055 predicate, even
when all current grants are correct. Either `quote_all_identifiers` setting
is supported. Index name, key order and included columns may differ.

On refusal, keep traffic stopped and compare the schema, ledger and grants with verified
installation records. A final admission failure can follow committed migration
files. Inspect the current ledger before retrying.

This check does not reconstruct the full catalog, validate every prerequisite,
approve mappings or repair grants. Invalid nonprotected sets remain available
for explicit review. See `authorization_grants_preflight_test.go` and
`authorization_grants_preflight_integration_test.go` in `internal/database/`.

### Phase 3: offline activation

At the [exact checkpoint before `076_job_dispatch`](batches.md#dispatch-review-before-startup),
keep ordinary traffic and workers stopped. If authorization is pending, an
eligible frozen legacy approver authenticates in [isolated offline maintenance](../authorization-preflight.md)
and reviews one explicit Role per account, including disabled users and the
approver. Verify activation before proceeding. A legacy label supplies no
dispatch authority, and activation alone approves no Job.

For [dispatch review](../job-dispatch.md), authenticate an active protected
Administrator in the Job's company with no forced password change. Retain
the exact reviewed source and plan with their binding maintenance audit.
Manual approval rows cannot substitute for that audit.

## Consumers

Paths relative to `internal/`. A grant alone never supplies a selected input,
assignment, historical identity or facet. A = All Records, J = current Assigned
Jobs, C = closed read-only first-link context, O = stable subject, original
author/uploader or authenticated session user, U = configuration, S = sealed.

| Surface | Authority and remaining dependencies |
| --- | --- |
| Browser and authenticated HTTP | `handlers/router.go`, `middleware/auth.go`, `handlers/authorization.go`: session validation, forced change, server user ID + cookie hash + web channel. Navigation snapshots are presentation only. `authorization/authorization.go` reloads enabled identity, company, session kind/expiry/revocation, readiness, Role and effective grants; `transactOutcome` uses advisory lock 190019, save guard and commit checks. `parent_access.go`, `parent_facets.go`, `navigation_reads.go` bound records, assignment, archive and facets. `TestRevocationCommittedWhileRequestWaitsRejectsWholeCustomerWrite`, `TestSessionExpiryIsCheckedAgainstCommitTimeClock`, `TestCustomerMutationAuditFailureRollsBackAndRevocationRejects`. |
| Account administration | `handlers/users.go`, `authorization/accounts.go`, `directory.go`, `review.go`, `templates/authorization.templ`: current Role ID/name for administration; operational directory excludes security fields. Retain setup first-user discriminator, Ent schema and legacy user form/service adapters pending caller and fixture review. |
| Demo seed | `cmd/freefsm -seed` calls `database.Seed`. With authorization ready and no Customers, the lowest-ID enabled protected Administrator in the settings company is the subject of five new demo Time Entries. The authorization lock (190019), checks and demo writes share one transaction. Existing Time Entries and recorded `users.role` remain unchanged. `database/seed_integration_test.go` covers bootstrap, reassignment across labels, pending review, unavailable company Administrator, late failure, retry and repeat refusal. |
| Field API | `api/v1/auth.go` bearer validation binds user/session hash/API channel when Authorization is configured. Pairing and session actions use `authorization/pairing.go`, `sessions.go`. In #111 `api/v1/jobs.go` builds Job list/detail without a Role argument. `visibleJobDTO` requires bound authority; `FieldJobTargets` checks current Contact and Asset membership, `CustomerAccess`/`JobCustomer`, `ParentAccess`, `CustomerChild` and `ParentFacet` bound Customer, Project, Location and pricing independently. See `TestFieldAPIJobLinksFollowGrantsAcrossLegacyLabelsHTTP` and `TestFieldAPISelectedLinksRequireCurrentMembershipHTTP`. |
| Sync and replay | `authorization/{offline_authorization,operation_admission,operation_batches,job_sync,commercial_sync,clock_sync,comment_sync,file_sync,service_entry_sync}.go`: authenticated actor, current scope and resource-specific projections. Preserve operation identity/disposition after access loss; recheck sensitive representations. A cached lease, client Role or occurrence is not commit authority. |
| Workers | `exports/worker.go` reconstructs requester ID with worker channel, fences snapshot with current permission. `authorization/lease_billing_worker.go` uses system evidence. Never substitute a current editor or a new Administrator for a missing initiator. |
| Reports and exports | `authorization/{workload,estimate_cohorts,financial_reports,timesheets,lease_report}.go`: use filtered projections before totals. `exports/{exports,download,recovery}.go` requester and dataset checks, per-reference `Recheck` including facets. Retain existing export kinds and evidence; a Ready file grants no authority. |
| History | `auditview`, `protectedaudit`, `handlers/audit.go` separate sealed event-time evidence from ordinary activity. Never join today's Role name to manufacture an old one. |
| Backup and recovery | `handlers/backup.go` separate router, protected readiness, ID 1 recheck and password challenge; `backup/` whole-schema replacement retains accounts, grants, reviews, legacy fields and immutable evidence. Verify matching schema, restored session revocation/epoch change and restored-account login. `hostrecovery/recovery.go` locks and requires active ready protected membership; host UID audit, no operator Role or pending-cutover bypass. Roll back using prior binary plus matching pre-upgrade database/files and external keys. |

## Legacy Role consumers at `fe7dfa8`

This source trace describes the integration baseline **before subsequent
conversion control and administrative history changes**. Bound means the
request carries an authenticated `authorization.Actor`. Test names identify
coverage; no run is implied.

| Surface | Registered path and remaining dependency |
| --- | --- |
| Conversion | At this baseline `handlers/estimates.go:Show` calls `ConversionEligibility`; `handlers/invoices.go:Show` calls `RevertEligibility` for converted Invoices. Both use `conversion/conversion.go:authorizeDocument` (stored label and, for technicians, Job assignment) to decide detail controls. Browser, API and batch `ExecuteReviewed` require bound grants in `conversion/reviewed.go` (`TestConversionQueuedGrantRevocationHTTP`). Bound `ActivityEstimateID` checks the provenance facet. Label-based `Timeline` callers found only in `conversion/conversion_integration_test.go` and `handlers/backup_history_integration_test.go`. Preserve cycles, tombstones and original event targets. |
| Editors and masters | `handlers/{details_access,estimates,invoices}.go` use `DetailsAccess` for new/edit forms and current navigation for Job choices. Only unbound `jobsForEditor` and destination fallbacks branch on technician labels. `items.go:requireAdminOrDispatcher` has no caller. `router.go` registers `customer_children.go` with action grants; old `customers.go` list handlers and Contact/Location partials using `canManageOperational` are outside that wiring. Retain Contact `RoleTitle` in `authorization/{customer_children,job_master_context}.go` as descriptive data. |
| Operational Activity | Browser `services/activity_authorized.go`, `api/v1/activity.go` and `exports/activity.go` share `authorization.WalkActivity`. Current navigation replaces the schedule label scope. Direct fixtures still exercise legacy predicates: `TestActivityServiceScheduleAssignmentScopeIntegration`, `TestActivityServiceConversionScopeIntegration`. See `TestActivityCurrentFacetsFilterBeforePaginationHTTP` and `TestActivityConversionProvenanceExportHTTP` for registered reads. |
| Administrative history | `handlers/activity.go:ListAll` requires protected Administrator and sealed `audit.view` for `/settings/activity/history`, then uses a non-operational scope. Without navigation, `services/activity.go` can filter conversion lineage by viewer label and `activity_resolver.go` can use it for ordinary target links. `TestAdministrativeHistoryReadAuditFailureWithholdsRowsHTTP` covers audit failure; compare results across legacy labels separately. Backup Instance history keeps historical actor snapshots (`TestBackupActivityResolverDoesNotResolveHistoricalActorIDs`). |
| Search and financial reports | `handlers/search.go` uses `Discover`; the only `services/search.go:Search` label caller found was `TestSearchTechScopeFindsAssignedResultBeyondBroadLimit`. `services/financial_reports.go` and `exports/financial_adapters.go` share `FinancialReportSnapshot` under current grants; `exports/financial_references.go` rechecks contributing references. Preserve allocations and provenance (`TestFinancialReportIndependentFacetsAndContributingInvoiceRefs`). |
| Settlement | `handlers/office_payment.go` and `settlement/{office,bounded}.go` use current actors. Detail reads use `GrantedInvoiceSettlement` and `CustomerMasterSettlement`. Legacy `RecordPayment`, `InvoiceSettlement` and `CustomerSettlement` require office labels (`settlement/{settlement,query}.go`). Retain the trace through `handlers/invoices.go:invoicePDFDocument` without captured settlement, unbound Customer archive and the test-only `customerFinancialSummary` caller. Bound PDF rendering uses `handlers/pdf_versions.go`; bound archive uses `ArchiveCustomer`. See `settlement/settlement_integration_test.go` and `TestCommercialFinancialHTTPPDFSettlementAgreement`. |
| Delivery | `delivery/delivery.go` uses `BindDeliveryPDF` for bound queue and `AuthorizeDeliveryRetry` for manual retry. Unbound branches compare stored labels and check assignment where required (`delivery/delivery_test.go`). `worker.go` → `ProcessOne` claims frozen outbox content; retain initiator, message ID, PDF, attachments, attempt tokens and outcomes. [v0.7.0 fixture](../../cmd/freefsm/testdata/v070_payment.go) calls both `RecordPayment` and `Queue` in the historical tree only (`TestHistoricalPaymentAndDeliveryMigrationModes`). |
| API identity and mutations | `api/v1/api.go` registers bearer `GET /me`; `auth.go:makeUserDTO` returns `users.role` (`TestBearerAuthReloadsTrustedUserForMe`). `IdentityEnvelope` in [api/v1/reference/openapi.json](../../internal/api/v1/reference/openapi.json) requires `data.role` as a legacy display label. Preserve or explicitly migrate this field; it conveys no grants. `Mutations` is constructed, but `jobs.go` and `time_entries.go` call `SubmitSubtask` and `SubmitClock`. No callers found for `mutationActor` or `services/api_mutation.go:authorizeJobMutation`; deprecated positional and clock methods return `ErrMutationForbidden` (`TestClocksNeverFallbackToLegacyService`, `TestAPIMutationPositionalSubtasksFailClosedIntegration`). |

## #111 browser contract batch

These changes retire specific **decisions**, not the recorded discriminator.
The production router tests use migrated PostgreSQL, real sessions and HTML.

| Former gate | Replacement | Regression evidence in `handlers/` |
| --- | --- | --- |
| Legacy labels on Item and User Activity widgets | Item reads use `ActivityTarget` and the operational Activity projection. User widgets and exact User history require a current same-company account, protected Administrator and sealed, audited `audit.view`. Refresh and View All keep the exact filter. Tag and Asset configuration viewers retain their recent Activity feeds; only protected Administrators receive links to sealed history. | `TestActivityWidgetsRequireBoundAuthorityForItemsAndUsers`, `TestActivityWidgetDestinations`, `TestActivityWidgetAuthorityHTTP` passed on the host at `3d8672b`. |
| Viewer labels for administrative history links and conversion lineage | `activity.go:ListAll` retains protected Administrator and sealed `audit.view` checks. Current grants resolve live links and explicitly authorized conversion lineage. General history keeps events even when targets are gone. | `TestAdministrativeHistoryIgnoresLegacyRoleHTTP` covers `tech` and `dispatcher` labels, hidden source history, live Invoice links and denial after reassignment. |
| Legacy labels on Estimate conversion and Invoice reversion detail controls | Bound `ConversionEligibility` and `RevertEligibility` in `conversion/conversion.go` use `ParentAccess`: conversion requires both `estimate.convert` and `invoice.create` on the Estimate; reversion requires `invoice.revert` on the Invoice. Unbound callers retain the `authorizeDocument` fallback. | `TestConversionDetailControlsIgnoreLegacyRoleHTTP` covers `tech` and `dispatcher` labels and independent Invoice Create authority. |
| `DispatcherOrAdmin` on Customer Project options and Invoice preparation | Customer visibility plus Project View A with bounded collection reads, or Invoice Create A with existing independent pricing and selected-Customer checks. | `TestProjectOptionsIgnoreLegacyRoleHTTP`, `TestCustomerInvoiceEditorIgnoresLegacyRoleHTTP` use identical grants with `tech` and `dispatcher`, then remove authority. |
| Same middleware plus `legacyDelete` for Invoice finalization | `ParentAccess` on `invoice.finalize` before revealing state; `statusflow.command` rechecks within `WithinParent`, including reviewed revision. | `TestInvoiceFinalizeIgnoresLegacyRoleHTTP` uses no Invoice Edit, revokes after GET and retries after explicit regrant/rename. |
| Same middleware plus update policy for create/cancel next occurrence | Old creation always scheduled without dispatch review (`JobPlanningFacets` rejects); cancellation called forbidden `JobService.Delete`. No valid authenticated success to migrate. Retire controls, explicitly reject stale POSTs, keep Job identities and service fixtures. No recurrence grant. | `TestLegacyOccurrenceCommandsCannotBypassDispatchHTTP` replaces stubbed handler success; `TestJobArchiveLegacyCancellationCannotDeleteHistoryHTTP` covers archived source. |
| `canManageOperational` on collection Archive and Customer edit Tags | `navigationRecordPermission` checks current parent/action; `TagWidget` checks Attach and Detach separately. | `TestProjectArchiveDiscoveryIgnoresLegacyRoleHTTP`, `TestCustomerEditorTagActionsIgnoreLegacyRoleHTTP`. |
| `legacyDelete` on Payment reversal review and `legacyUpdate` on Delivery retry | Reversal link needs Settlement visibility and Payment Reverse. Retry discovery needs current document, Request Delivery and Download PDF; extra attachment snapshots additionally require File Download. Only recorded senders and failed/bounced rows qualify. `AuthorizeDeliveryRetry` checks again in the effect transaction. | `TestRefundInvoicePaymentIndependentReversalHTTP`, `TestDeliveryManualRetryUsesCurrentIndependentGrantsHTTP`: GET controls and actual POSTs for `tech`-label users with explicit authority on Customer-only documents. |

## #111 Phase 2: identity and session source trace at `5ac2da6`

Paths below are relative to `internal/` unless indicated. This pass found no
reachable label-based authorization decision in the bearer identity, capability
or session routes. It preserves runtime behavior and adds regression coverage.

- `cmd/freefsm/main.go` (repository root) uses `api/v1/api.go:NewRouterWithDelivery`,
  which supplies `authorization.New(db)`. `services/session.go:ValidateMobile`
  checks kind, expiry, revocation and upgrade disposition. `api/v1/auth.go:bearerAuth`
  reloads the account, checks identity, company, active status and forced password
  change, then binds user ID, token hash and API channel. `makeUserDTO` keeps
  `users.role` as `data.role` per `api/v1/reference/openapi.json:IdentityEnvelope`.
  The schema check in `handlers/security_identity_contract_integration_test.go:TestSecurityIdentityRequestAndSchemaHTTP`
  now includes `/me`.
- `api/v1/policy.go:capabilities` asks `authorization/authorization.go:Principal`
  for effective grants. `TestBearerIdentityLabelIndependentOfCurrentGrantsHTTP`
  in the same handler test file compares `admin` and `tech` labels with identical
  Customer View A, then an empty Role, reusing each bearer across reassignment.
  `api/v1/api_test.go:TestUnboundBearerCannotUseLegacyAdminLabelForAuthority`
  exercises injected `New(Dependencies)` without Authorization: `/me` retains
  the label, while `/capabilities` and `GET /sessions` reject the request (401).
  Unbound logout fails closed (503) in `api/v1/auth.go`; the production router
  supplies the service. No client compatibility or deployment run is implied.
- Remaining readers include `authorization/review.go` and the frozen approver
  check in `authorization/authorization.go:principal`. `handlers/users.go`
  uses current Role names for bound list/detail; `templates/users_form.templ`
  uses explicit `role_id` options on creation. Bound identity edits reject Role
  fields. Keep the unbound legacy user adapter and the earlier consumer inventory
  pending caller review. The `api/v1/time_entries.go:mutationActor` label copy
  still has no call site in the API package.

## Reviewed authority evidence — 2027-01-01

Candidate `3d8672b` (development builds). The 2027-01-01 review checked
existing receipts against their pinned guest programs. The Customer and
populated pairing runs used the same application binaries as this candidate
(SHA-256 prefixes `d8be3f0b4228` / `0d5624ab9068`). These foreground checks
do not exercise the revised FreeBSD service definition. Receipt SHA-256
prefixes below follow Debian 13 / FreeBSD 14.5 order, PostgreSQL 16.16.
The pending state in
[fixtures](fixtures.md) precedes the following **separate continuations**.

* Matching assignments (`5ad1bfefc8b8` / `5530bcd524ab`): in both migration
  modes, authenticated HTTP forms recorded four approvals and one activation.
  Of two frozen legacy approvers, one became protected Administrator and one
  received No permissions. The other decisions were No permissions and
  Technician with no grants. Role IDs `1,4,4,3` and reviews survived restart.
  Fresh logins confirmed protected review 200, legacy-only review 403, disabled
  denial, forced change, two exact downloads and two uploader denials.
  These fixture decisions supply no general mapping from a label.
* Populated matching pairings (`afa9739b9021` / `e4438ec61245`): in each
  mode the restart comparison matched every column of every prior audit row.
  The only additions were two sets of pairing start, approval and redemption
  events. This verifies retention; the check attempted no audit mutations.
* `primary` (`e863687eed76` / `dd77c1b3fd37`): offline approval of four
  accounts at 109 entries, separate ordered assignment review and maintenance
  audit binding preceded resumption and repeat to 173 in both modes.
* Fresh v0.7.0 (`f7a0cf9f3468` / `71edc4915127`): three approvals, exact
  limited grants, two Invoice viewers, File reader 200 and uploader 403.
  In both modes a real Customer create with injected audit failure returned
  409; revocation during an observed lock wait returned 403. Neither left a
  Customer or success audit. Before restart and again after fresh login,
  `GET /web-actions/{operation_id}` returned each of the three original IDs.
  Both rejected requests returned `unknown` with effect ID zero. The 303
  control returned `saved` with the original Customer ID. One Customer,
  receipt and success audit remained linked and unchanged across restart.
  No submission was retried; an unknown outcome cannot authorize a repeat.
  Temporary grants and the failure trigger were database instrumentation.

Host PostgreSQL 18.3 passes (suite events SHA-256
`d8285cbaa2e6cb6243c02473c2133833434387e5bcb8faab2a7a3cec1021c6cc`):

* `TestReviewedUpgradeBlocksUnresolvedMappingsAndPreservesFacts`,
  `TestApprovalRejectsGrantsChangedAfterDisplayedReview`,
  `TestInstalledAuthorizationGrantRefusal` and `TestProtectedCatalogAndFreshDefaults`
  cover unresolved or stale review, installed protection and fresh defaults.
  Keep nonprotected upgrades separate from bootstrap defaults.
* `TestNavigationEffectiveGrantsAndRenameHTTP` compared identical navigation
  across two legacy labels and after Role renames with A/J/C/O/U grants.
  `TestCustomerGrantsRequireCompatibleViewAndSurviveRename` rejected incompatible
  narrowing. `TestBearerIdentityLabelIndependentOfCurrentGrantsHTTP` compared
  capabilities across labels and reassignment. Navigation alone proves no
  record access; see [selected-link and field checks](field-api.md).
* `TestProtectedAuditUpgradePreservesUnknownAndRecordedFactsHTTP` rejected
  UPDATE, DELETE and TRUNCATE after upgrade. `TestProtectedAuditFailureAndCommitTimeAuthorityHTTP`
  and `TestNotesReceiptRetentionAndRestartHTTP` provide separate fault and
  receipt coverage.

**Revised host candidate, 2027-01-01:** the [configured `closure-suite-002` run](README.md)
passed the following checks separately from the `3d8672b` evidence above.

* `TestReviewedAuthorizationCutoverRestartBrowser` rendered three approvals
  and one activation. Fresh logins after restarting the browser and HTTP
  stack against the same upgraded database confirmed the reviewed Roles and
  grants, disabled login denial, editor review 403 and distinct billing field
  visibility. The original operation ID still identified one saved Customer,
  receipt and success audit. Audit UPDATE, DELETE and TRUNCATE were rejected
  before and after restart. This fixture did not restart a native service.
* The `fe7dfa8` settlement trace above is historical. `TestSettlementRequiresBoundActor`
  rejected missing or mismatched actor bindings for direct reads and writes.
  `TestHistoricalSettlementFixtureRejectsBoundRequests` kept the historical
  `RecordPayment` and Invoice read paths isolated from bound requests.
  `TestDirectSettlementRechecksRevokedFacetsAndRefund` retained parent access
  but revoked settlement and credit grants. The same actor then lost both
  Invoice and Customer settlement reads; refund attempts with the original
  and a new key were denied, leaving only the first refund.

## Rendered access — 2027-01-02

**Debian and FreeBSD passed [#109 AC9 and #111 AC10](acceptance.md).**
Independent verification confirmed the revised host sandbox preflight passed.
Playwright ran sandboxed Chromium with seccomp in a loopback-only host
namespace outside each guest. Both native VMs ran PostgreSQL 16.16 on amd64:
Debian 13 (`linux-rendered-001`) and FreeBSD 14.5 (fresh `freebsd-rendered-002`).

Both runs used ordinary development builds from the
[closure-suite-002 source snapshot](acceptance.md) (C). Only launcher scope
changed between harness manifests; browser, guest and runner code stayed the
same. Independent `check-matching` verification matched all four phases on
each platform. SHA-256 identities:

| Artifact | SHA-256 |
|---|---|
| Debian binary | `f2ed9ceca7e13d48784e2083d55b595f16711ba68e901859c8850bc626fb8ceb` |
| Debian harness manifest | `557de612c4a8ee36bb7666a7d5885abb958614ccef36f506dccf0fb56dbefe84` |
| Debian configuration manifest | `f0e385b206a66d513517bb4c60b6b7646b551b37f273a6775a5f0c84c1b6a2bd` |
| Debian receipt | `3f10d26e185f81c9a36de488bde3e0f4d80b63c3bec3ed048d69cfe8f1d09b66` |
| FreeBSD binary | `3b38b0969397d765a2bfd1738f957d2beea84deecf07b8c6de06386a6718a381` |
| FreeBSD harness manifest | `2e4ce1aea987d445dccc772977e6211667832181a735cf8ed8b50f7712fb8cde` |
| FreeBSD configuration manifest | `44d3c8289ecab1d3999e213d381f6d1ba997a4c2077e91ddfd27259ad917f3c0` |
| FreeBSD receipt (`002`) | `6d13d95fb60c3bc22a6072be6df49d078c80a247ca0d855a9f30fb0248d8eeba` |

Results per platform:

* Matching v0.5.7 via v0.7.0, explicit migration and startup: each mode
  recorded four approvals through the rendered review. While activation was
  pending, the database had no memberships and access returned 503.
  Activation committed once per mode.
* Before and after application process restart in each mode, fresh logins
  reproduced the HTTP results: three successful logins, disabled account
  denied, forced password change, protected review 200 and legacy-only admin
  review 403. The authenticated browser context verified two byte-exact File
  downloads and two uploader denials (404). The review survived restart.
* After each access check and process stop, the immutable audit trigger
  rejected UPDATE, DELETE and TRUNCATE by the restricted role (12 rejections).
  Eight application exits were clean (maximum stop 82 ms on Debian, 42 ms on
  FreeBSD), with 20 snapshots and five clean PostgreSQL stops with checksums
  enabled. Guards stayed clear
  and the source was verified. Driver, shutdown and QEMU exited 0. After clone
  removal, independent checks confirmed the host was idle.

**Excluded FreeBSD attempt:** `freebsd-rendered-001` stopped at the entry guard in
the clone phase, before VM boot (`full10` 1.44% exceeded 1%; `full60` 0.26%).
No application or browser result. The source was not reverified at closeout.
Independent checks found no VM, held locks, occupied ports or sockets.
The checkpoint was subsequently verified independently against the original
and quarantined read-only. The original closeout remains `false`. Receipt
SHA-256: `9df5bc912e2d4e1f48a7b270e2bbe0bd355bee251278ab96f88ef2c9ee86c94f`.

Passing these [native checks](qualification.md#native-acceptance-gates)
does not clear retained compatibility consumers for removal.

## Blocked before physical contraction or release

1. Match the actual source migration inventory to the supported fixture. Stop
   on missing/unknown authority storage, unreviewed users or ambiguous grants.
   Obtain evidence for each retained capability and have the Product reviewer
   approve the precise target scope. Unknown past grants stay unknown. For
   databases already expanded, inspect actual Role IDs, grants, prerequisites,
   readiness, revisions and approvals; the 054 CLI is not a validator of 055+.
2. `users.role` still has schema, bootstrap, preflight, review, Ent and backup
   readers. Retain the column, approver snapshot and immutable history.
   Recheck the baseline dependencies above on the release candidate. Compare
   detail controls and history for identical grants across labels, verify
   `/me` client compatibility and isolate unbound policy and service callers
   before deletion. Fixture coverage alone cannot establish production parity.
3. Preserve a pre-upgrade backup and verify both explicit and startup upgrades,
   interruption before and after activation, repeated execution and rollback
   on each supported fixture. Compare identity/assignment, effective grants,
   eligible Admin login, session disposition, immutable events, ordinary
   history, queued work and files. A focused restart probe and HTML checks do
   not establish full restore, browser or release-matrix coverage. No destructive
   authorization migration is approved by this ledger.
