# Authorization cutover ledger (#111)

**Contraction blocked.** Baseline `28d2b88`; #18 GOV-01, AUTH-01–05,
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
| Ongoing: `055`, `059_directory_assignment_availability`, `070_invitation_decisions` | Protected ID 1/name/grants guarded; new catalog action goes to protected Administrator at broadest valid scope only. No new nonprotected defaults on upgrade. `SaveRole` validates revisions and dependencies, `AssignUser` changes membership, `RemoveRole` replaces assignments atomically, `SetEnabled(false)` revokes sessions and recovery. Directory availability and invitations are distinct from grants. | `TestProtectedCatalogAndFreshDefaults`, `TestRoleReplacementIsAtomicAndStaleEditorCannotRestoreGrants`, `TestConcurrentSealedSelfDisablePreservesAdministratorThroughHTTP`. Deferred invariant tests enabled, company-linked, bcrypt-shaped storage; it cannot prove a known usable password. Verify an actual restored login. |
| Session and actor evidence: `052_mobile_sessions`, `057_protected_host_audit`, `070_recovery_purpose`, `072_session_lifecycle`, `074_device_pairing`, `074_protected_audit_evidence`, `113_lease_billing_worker` | Preserve recorded deadlines and revocations; ambiguous inventory requires reauthentication, not invented use. Preserve prior permission/action, actor and Role IDs. New audit inserts capture available event-time identity UUIDs/names, session/device, operation and occurrence. Host UID, anonymous request and billing worker are separate kinds, not Product Users. | Do not backfill missing names, operation times or Role history from current rows. `protectedaudit` reserves zero Role ID for transition. Retain `authorization_audit`, ordinary activity, session inventory and receipts separately. |

## Consumers

Paths relative to `internal/`. A grant alone never supplies a selected input,
assignment, historical identity or facet. A = All Records, J = current Assigned
Jobs, C = closed read-only first-link context, O = stable subject, original
author/uploader or authenticated session user, U = configuration, S = sealed.

| Surface | Authority and remaining dependencies |
| --- | --- |
| Browser and authenticated HTTP | `handlers/router.go`, `middleware/auth.go`, `handlers/authorization.go`: session validation, forced change, server user ID + cookie hash + web channel. Navigation snapshots are presentation only. `authorization/authorization.go` reloads enabled identity, company, session kind/expiry/revocation, readiness, Role and effective grants; `transactOutcome` uses advisory lock 190019, save guard and commit checks. `parent_access.go`, `parent_facets.go`, `navigation_reads.go` bound records, assignment, archive and facets. `TestRevocationCommittedWhileRequestWaitsRejectsWholeCustomerWrite`, `TestSessionExpiryIsCheckedAgainstCommitTimeClock`, `TestCustomerMutationAuditFailureRollsBackAndRevocationRejects`. |
| Account administration | `handlers/users.go`, `authorization/accounts.go`, `directory.go`, `review.go`, `templates/authorization.templ`: current Role ID/name for administration; operational directory excludes security fields. Retain setup first-user discriminator, Ent schema, legacy user form/service adapters and `database/seed.go` lookup pending caller and fixture review. Seed selection by old `admin` is not proof of current protected identity. |
| Field API | `api/v1/auth.go` bearer validation binds user/session hash/API channel when Authorization is configured. Pairing and session actions use `authorization/pairing.go`, `sessions.go`. In #111 `api/v1/jobs.go` builds Job list/detail without a Role argument. `visibleJobDTO` requires bound authority; `FieldJobTargets` checks current Contact and Asset membership, `CustomerAccess`/`JobCustomer`, `ParentAccess`, `CustomerChild` and `ParentFacet` bound Customer, Project, Location and pricing independently. See `TestFieldAPIJobLinksFollowGrantsAcrossLegacyLabelsHTTP` and `TestFieldAPISelectedLinksRequireCurrentMembershipHTTP`. Inspect `makeUserDTO` separately: a stored label in an identity response cannot represent effective grants. |
| Sync and replay | `authorization/{offline_authorization,operation_admission,operation_batches,job_sync,commercial_sync,clock_sync,comment_sync,file_sync,service_entry_sync}.go`: authenticated actor, current scope and resource-specific projections. Preserve operation identity/disposition after access loss; recheck sensitive representations. A cached lease, client Role or occurrence is not commit authority. No production call sites found for `api/v1/time_entries.go:mutationActor` or `services/api_mutation.go:authorizeJobMutation`; deprecated positional and clock methods return `ErrMutationForbidden`. |
| Workers | `exports/worker.go` reconstructs requester ID with worker channel, fences snapshot with current permission. `authorization/lease_billing_worker.go` uses system evidence. `delivery/delivery.go` queues/retries with bound authority and retains immutable initiator/snapshot for dispatch; verify fallback label callers before contraction. Never substitute a current editor or a new Administrator for a missing initiator. |
| Discovery, reports and exports | `services/search.go` Discover vs legacy Search, `authorization/{discovery,workload,estimate_cohorts,financial_reports,timesheets,lease_report}.go`; use filtered projections before totals. `exports/{exports,download,recovery}.go` requester and dataset checks, per-reference `Recheck` including facets. Retain existing export kinds and evidence; a Ready file grants no authority. |
| History | `handlers/activity.go`, `services/{activity,activity_resolver}.go` have current and compatibility scopes; inspect conversion lineage and viewer-label fallbacks. `auditview`, `protectedaudit`, `handlers/audit.go` separate sealed event-time evidence from ordinary activity. Never join today's Role name to manufacture an old one. |
| Backup and recovery | `handlers/backup.go` separate router, protected readiness, ID 1 recheck and password challenge; `backup/` whole-schema replacement retains accounts, grants, reviews, legacy fields and immutable evidence. Verify matching schema, restored session revocation/epoch change and restored-account login. `hostrecovery/recovery.go` locks and requires active ready protected membership; host UID audit, no operator Role or pending-cutover bypass. Roll back using prior binary plus matching pre-upgrade database/files and external keys. |

## #111 browser contract batch

These changes retire specific **decisions**, not the recorded discriminator.
The production router tests use migrated PostgreSQL, real sessions and HTML.

| Former gate | Replacement | Regression evidence in `handlers/` |
| --- | --- | --- |
| `DispatcherOrAdmin` on Customer Project options and Invoice preparation | Customer visibility plus Project View A with bounded collection reads, or Invoice Create A with existing independent pricing and selected-Customer checks. | `TestProjectOptionsIgnoreLegacyRoleHTTP`, `TestCustomerInvoiceEditorIgnoresLegacyRoleHTTP` use identical grants with `tech` and `dispatcher`, then remove authority. |
| Same middleware plus `legacyDelete` for Invoice finalization | `ParentAccess` on `invoice.finalize` before revealing state; `statusflow.command` rechecks within `WithinParent`, including reviewed revision. | `TestInvoiceFinalizeIgnoresLegacyRoleHTTP` uses no Invoice Edit, revokes after GET and retries after explicit regrant/rename. |
| Same middleware plus update policy for create/cancel next occurrence | Old creation always scheduled without dispatch review (`JobPlanningFacets` rejects); cancellation called forbidden `JobService.Delete`. No valid authenticated success to migrate. Retire controls, explicitly reject stale POSTs, keep Job identities and service fixtures. No recurrence grant. | `TestLegacyOccurrenceCommandsCannotBypassDispatchHTTP` replaces stubbed handler success; `TestJobArchiveLegacyCancellationCannotDeleteHistoryHTTP` covers archived source. |
| `canManageOperational` on collection Archive and Customer edit Tags | `navigationRecordPermission` checks current parent/action; `TagWidget` checks Attach and Detach separately. | `TestProjectArchiveDiscoveryIgnoresLegacyRoleHTTP`, `TestCustomerEditorTagActionsIgnoreLegacyRoleHTTP`. |
| `legacyDelete` on Payment reversal review and `legacyUpdate` on Delivery retry | Reversal link needs Settlement visibility and Payment Reverse. Retry discovery needs current document, Request Delivery and Download PDF; extra attachment snapshots additionally require File Download. Only recorded senders and failed/bounced rows qualify. `AuthorizeDeliveryRetry` checks again in the effect transaction. | `TestRefundInvoicePaymentIndependentReversalHTTP`, `TestDeliveryManualRetryUsesCurrentIndependentGrantsHTTP`: GET controls and actual POSTs for `tech`-label users with explicit authority on Customer-only documents. |

## Blocked before physical contraction or release

1. Match the actual source migration inventory to the supported fixture. Stop
   on missing/unknown authority storage, unreviewed users or ambiguous grants.
   Obtain evidence for each retained capability and have the Product reviewer
   approve the precise target scope. Unknown past grants stay unknown. For
   databases already expanded, inspect actual Role IDs, grants, prerequisites,
   readiness, revisions and approvals; the 054 CLI is not a validator of 055+.
2. `users.role` still has schema, bootstrap, preflight, review, Ent and backup
   readers. Retain the column, approver snapshot and immutable history.
   `services/policy.go`, `activity.go`, `activity_resolver.go`, `search.go`,
   `api_mutation.go`, `conversion/conversion.go`, `settlement/settlement.go`
   and `delivery/delivery.go` contain compatibility branches. An actor struct
   carrying `Role` does not prove that a bound command uses it. Trace unbound
   callers and fixtures before deletion. In particular, distinguish the
   `handlers/{estimates,invoices}.go` unbound editor fallback, `handlers/items.go`
   helper and legacy Contact/Location partials from registered grant-based
   editors. `handlers/activity.go` uses current navigation for operational
   routes and a separately protected settings history route; inspect residual
   service fallback paths before claiming zero consumers.
3. Preserve a pre-upgrade backup and verify both explicit and startup upgrades,
   interruption before and after activation, repeated execution and rollback
   on each supported fixture. Compare identity/assignment, effective grants,
   eligible Admin login, session disposition, immutable events, ordinary
   history, queued work and files. A focused restart probe and HTML checks do
   not establish full restore, browser or release-matrix coverage. No destructive
   authorization migration is approved by this ledger.
