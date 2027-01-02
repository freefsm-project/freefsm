# #109 — direct upgrades, rollback and bounded shutdown

**2027-01-02 · [Acceptance matrix](v1-cutover/acceptance.md): #109 passed 10 of 11 criteria (AC1–7 and 9–11).**
Only [AC8, native recovery after interrupted restore](v1-cutover/qualification.md#ac-8-destructive-restore-prerequisites), remains blocked.
[Issue #109](https://github.com/freefsm-project/freefsm/issues/109) covers OPS-03, OPS-04, BAK-03, AUTH-05 and TEST-05 of [#18](https://github.com/freefsm-project/freefsm/issues/18).

The [native fixture receipts](v1-cutover/fixtures.md#native-fixture-receipts) at `3d8672b`
cover AC 1–4 and 10 under the [serial qualification protocol](v1-cutover/qualification.md).
The revised candidate passed [AC5 cold rollback](v1-cutover/shutdown.md#ac5--passed-cold-rollback)
with a staged, disabled FreeBSD service definition and the restored v0.7.0
binary running in the foreground. Debian and FreeBSD passed [AC9 rendered access and audit checks](v1-cutover/authorization.md#rendered-access--2027-01-02)
in both migration modes.
Earlier results and open items below apply only to their named builds.

## Working tree — 2026-12-30

**`facef3fb` plus working changes:** The local rerun used Go’s default
concurrency and memory settings. `make lint`, `go build -o /dev/null ./cmd/freefsm`
and `CGO_ENABLED=0 go build ./...` passed. With the race detector enabled,
**71 selected top-level tests passed; 0 skipped**. Coverage included
[legacy data preservation](v1-cutover/fixtures.md),
[dispatch approval](v1-integration-dispatch-review.md), upgrade preflight,
authorization, credential privacy and shutdown of HTTP and worker admission.
Additional checks covered bearer sessions, session inventory, activity access
and pagination, job and clock permissions, settlement fingerprints, asset
review, file paths, backup activity metadata and actor resolution, backup
shutdown and migration locks.

These nonhistorical checks used no live database. Live restore grant validation
and SQL-backed checks were outside this run. `make test`, historical upgrades,
native targets, fault injection and qualification were not run.

<details>
<summary>Reproduce the local checks (Bash)</summary>

```bash
unset FREEFSM_TEST_DATABASE_URL GOFLAGS GOMAXPROCS GOMEMLIMIT
export GOPROXY=off GOTOOLCHAIN=local
make lint
go build -o /dev/null ./cmd/freefsm
CGO_ENABLED=0 go build ./...

tests=(
  TestLegacySubtasksPreservePositionsAndUnknownAttribution
  TestLegacySubtasksRejectWholeAmbiguousSnapshot
  TestReconcileFileReference
  TestFileOwnershipInstalledSchema
  TestDispatchApprovalPlanValidation
  TestDispatchApprovalRejectsRepeatedDecisions
  TestDispatchApprovalRequiresLosslessInstants
  TestDispatchApprovalScheduleUsesAbsoluteInstants
  TestDispatchApprovalPostgresOffsetLimits
  TestUpgradePreflightMigrationPrivileges
  TestUpgradePreflightSettingsIdentityAndNullability
  TestUpgradePreflightSettingsRetainedKey
  TestDecodeLegacyPaymentsPreservesEvidence
  TestDecodeLegacyPaymentsRejectsAmbiguousFieldsAndTypes
  TestShutdownDuringConnectionRefreshStopsHTTPDispatch
  TestShutdownClosesAllHTTPAdmission
  TestShutdownPreservesJoinedFailure
  TestApplicationRequestLogsNeverExposeCredentialQueries
  TestApplicationRequestLogsRedactDeliveryOpenToken
  TestUpgradeReviewStrictInput
  TestAPIAdmissionConfiguredCORS
  TestAPIAdmissionFailuresUseTypedProtocolErrors
  TestApplicationAdmissionPrecedesEveryDatabaseRoute
  TestCredentialReviewInputPrivacy
  TestShutdownStopsWorkerClaims
  TestShutdownReleasesWorkerAdmission
  TestMigrationFileCheckGate
  TestMigrationFileErrorRedaction
  TestSanitizedDiagnosticsRetainActionableCauses
  TestAuthorizationPermissionBody
  TestInstalledAuthorizationGrantDecisions
  TestUnboundBearerCannotUseLegacyAdminLabelForAuthority
  TestBearerAuthRevokesSessionWhenPasswordChangeIsRequired
  TestPasswordLoginCannotCreateBearerSession
  TestJobDetailRequiresCanonicalAuthorityEvenForLegacyOfficeRole
  TestClocksNeverFallbackToLegacyService
  TestClockOutNeverInfersActiveTarget
  TestLegacyTimeEntryPreflight
  TestSettlementFingerprintRejectsIncompleteStream
  TestSettlementFingerprintPreservesMultiplicity
  TestLoadAssetIdentityReview
  TestLoadAssetAssociationReview
  TestReconcileHistoricalAndRebasedPaths
  TestBackupShutdownDuringRefreshRejectsBeforeAuth
  TestUpgradeReviewRequiresStoppedService
  TestMigrationCommandsRequireServiceLock
  TestRunRejectsInvalidMaintenanceActionsBeforeConfig
  TestLegacyTenantTablesMatchThrough041
  TestActivityCursorRoundTripAndValidation
  TestActivityCursorDirectionIsBoundIntoNavigationURL
  TestActivityRowsUsesMetadataThenResolverThenFallback
  TestEmbeddedTypeActivityIsBoundedResolvedOnceAndAlwaysFragment
  TestEmbeddedActivityRejectsLegacyPage
  TestDispatcherCannotFilterAdminOnlyActivity
  TestLegacyPageOneRedirectsToCanonicalFilters
  TestLegacyPageGreaterThanOneRedirectsToCanonicalFirstPageWithoutQuery
  TestTechnicianScheduleUsesScheduleScopeAndHasNoViewAllLink
  TestConversionObjectActivityUsesResolvedRootScopeAndBoundedListForBothDocuments
  TestStandaloneInvoiceWidgetUsesBoundedObjectActivityAndNonConversionViewAll
  TestInvoiceAndEstimateConversionErrorsRetainStatusMapping
  TestExplicitStandaloneInvoiceConversionFilterReturnsNotFoundWithoutBroadening
  TestDedicatedConversionScopeKeepsOriginalFilterFingerprint
  TestObjectActivityPolicyDenialHappensBeforeList
  TestActivityWidgetsRequireBoundAuthorityForItemsAndUsers
  TestActivityWidgetDestinations
  TestSessionInventoryPreflight
  TestSessionInventoryCaptureVerifiesStoredEvidenceUnderLock
  TestSessionInventoryRejectsChangedSourceAtCheckpoint
  TestBackupActivityMetadataAllowlist
  TestBackupActivityRejectsIncompleteFacts
  TestBackupActivityResolverDoesNotResolveHistoricalActorIDs
)
selection=$(IFS='|'; echo "${tests[*]}")
go test -race -count=1 -json \
  ./internal/database ./internal/authorization ./internal/backup ./cmd/freefsm \
  ./internal/handlers ./internal/api/v1 ./internal/services \
  -run "^(${selection})$"
```

</details>

## Readiness follow-up

**10 distinct focused roots passed without skips after fixture correction.**
Targeted vet passed. These separate results leave the earlier counts unchanged.
Checks ran serially over a restricted Unix-socket connection to disposable
PostgreSQL 18.3 with the [Phase 4 caps](#phase-4-working-changes), in order:

1. `cmd/freefsm`: `TestRunRejectsInvalidMaintenanceActionsBeforeConfig`,
   `TestUpgradeReviewStrictInput`, `TestUpgradeReviewRequiresStoppedService`,
   `TestCredentialReviewInputPrivacy`.
2. `internal/database`: `TestUpgradeLedgerTriggerRollbackAndRetry`,
   `TestUpgradeLedgerPreservesLegacyGap`, `TestRestoreAndListMigrationParents`.
3. `internal/database`: `TestCredentialMaintenanceFinalInventory`,
   `TestCredentialMigrationRechecksConcurrentInsert`,
   `TestUpgradeIntegrationPreflightCredentialKeys`.
4. `TestRestoreAndListMigrationParents` passed on rerun. The initial list case
   failed with `P0001`: the fictional technician fixture lacked a protected
   Administrator. The corrected fixture includes a valid protected Administrator.

Coverage includes rejection of invalid CLI actions before configuration,
full migration ledger checkpoint integrity, final credential inventory and
duplicate ID rejection. PostgreSQL rejected the first list save with SQLSTATE
`55000` when an additional deferrable unique or exclusion constraint was present.
Source preflight now rejects that schema before migration.

## Current upgrade scope

FreeFSM v1 supports direct upgrades from **v0.7.0** (both fresh installations and those successfully upgraded from earlier versions) and **every earlier supported v1 release**. Older pre-v1 installations must first reach v0.7.0. The v1 guarantee does not cover that preliminary upgrade. Keep the published RC1 upgrade and rollback regression.

Both beta installations reached v0.7.0 from earlier versions. Their earlier paths are unknown. [One aggregate profile](v1-cutover/fixtures.md#installed-sources) was accepted for synthetic fixture design. Neither installation nor its File bytes were independently verified. No further beta inventory is needed.

The 23-tag trials below record earlier work. Direct upgrades from versions before v0.7.0 are outside the current release requirements. Their successes, refusals and incomplete reviews remain evidence for the named fixtures only.

[Phase 3 working changes](v1-cutover/fixtures.md#phase-3-working-changes)
on `5ac2da6` passed 25 distinct focused roots without skips and `go vet` for
`internal/database`. These nonhistorical checks did not exercise the full
executable, native targets or startup parity. See the later
[v0.5.7 → v0.7.0 results](v1-cutover/fixtures.md#installations-upgraded-to-v070).

## Phase 4 working changes

**`5ac2da6` plus working edits: 34 distinct nonhistorical focused roots passed
without skips.** Earlier results retain their original
build and fixture boundaries. Contraction and release remain blocked.

* [Service shutdown](../cmd/freefsm/lifecycle.go) treats cancellation as clean
  only when the service context is canceled and every error branch reports
  cancellation. A joined recovery or cleanup failure survives. Interrupted
  one-shot commands still fail. The supervisor's 30-second budget includes
  terminal diagnostics; exhaustion returns 124 and a second signal forces
  exit with 128 plus its signal number. Neither guarantees cleanup.
* [Startup](../cmd/freefsm/main.go) rejects positional arguments and empty
  `-recover-admin` or `-workflow-preflight` values before configuration.
  Service, `-migrate`, `-seed` and `-upgrade-review` require the service lock.
  Review leaves admission closed pending successful migration or startup.
  Verification and pending activity replay finish before TCP bind; cancellation
  is checked again before listening. A later bind failure leaves the verified
  installation open. With unsupported build metadata and a malformed journal,
  service, migration, seed, admin recovery and review failed in recovery with
  admission closed. Credential inventory and workflow preflight refused the
  journal without attempting recovery.
* [Source checks](../internal/database/migration_source.go) require a permanent,
  unfiltered ledger with a unique, non-null, nongenerated text or varchar name
  wide enough for all checkpoints. They reconcile the five SMTP columns and
  their types with 012. [Credential checks](../internal/database/credential_lifecycle.go)
  refuse active row security on company settings. The [runner](../internal/database/database.go)
  checks the inserted name, forces deferred constraints and reads the expected
  checkpoint back before commit. Trigger faults rolled back the affected step
  while preserving the earlier checkpoint; retry succeeded after fault removal.

The expanded `TestUpgradeLedgerTriggerRollbackAndRetry` initially failed on
the `BEFORE INSERT` rewrite case: the assertion expected contiguous wording.
The test now checks migration identity and diagnostic cause separately. The
rerun passed.

The helper set `FREEFSM_TEST_DATABASE_URL` for a restricted role over a Unix
socket on disposable PostgreSQL 18.3. Commands ran serially:

```sh
focus() {
  GOMAXPROCS=1 GOMEMLIMIT=750MiB GOPROXY=off timeout 120 go test -p=1 -parallel=1 -count=1 -timeout=60s -v "$1" -run "^($2)$"
}
focus ./internal/database 'TestUpgradeLedgerPreflight|TestUpgradeLedgerTriggerRollbackAndRetry|TestUpgradeSMTPMappingAndVisibility|TestUpgradeIntegrationPreflightCredentialKeys|TestCredentialMigrationRechecksConcurrentInsert|TestMailMapUpgradePreservesRecordedFacts'
focus ./internal/database 'TestInterruptedFreshInitializationResumes|TestInterruptedInitializationDoesNotAuthorizeChangedData|TestOperationEpochMigrationSource|TestRestoreAndListMigrationParents'
focus ./cmd/freefsm 'TestStartupRecoveryBeforeTCPBind|TestStartupRecoveryUnsupportedBuild|TestUpgradeReviewRequiresStoppedService|TestUpgradeReviewDispatchCheckpoint|TestApplicationAdmissionPrecedesEveryDatabaseRoute|TestMigrationCommandsRequireServiceLock'
focus ./cmd/freefsm 'TestShutdownOutcomes|TestShutdownBoundIncludesStalledDiagnostic|TestShutdownClosesAllHTTPAdmission|TestShutdownInterruptsStalledUpload|TestShutdownPreservesJoinedFailure|TestShutdownStopsWorkerClaims|TestShutdownReleasesWorkerAdmission|TestShutdownDuringStartupRecovery'
focus ./internal/backup 'TestWorkflowReviewAfterRejectedBootstrap|TestResolutionStartupRetainsExclusiveLeaseOnVerificationFailure|TestShutdownReleasesBlockedUpload|TestShutdownInterruptsContendedInitiation|TestShutdownWhileRestoreDrainsRetainsActivity'
focus ./internal/instancecontrol 'TestPersistentAdmissionMissingCorruptAndStaleDeny|TestPersistentAdmissionPublicationFaults|TestPersistentAdmissionScopedLease'
focus ./internal/exports TestFinancialExportRunningWorkerInterruptionAndRecovery
focus ./internal/delivery TestWorkerRefreshFailurePreventsClaim
```

Targeted vet passed:

```sh
GOMAXPROCS=1 GOMEMLIMIT=750MiB GOPROXY=off timeout 120 go vet -p=1 ./cmd/freefsm ./internal/database
```

`gofmt -l` reported no files among the eight Phase 4 Go files.
`git diff --check` was clean.

Phase 4 did not run `make lint`, `make test`, native targets, the full
executable, historical fixtures, live SMTP, destructive recovery or service
manager trials.

## Integration and ticket builds

### Integration `5ac2da6`

[Host and native results](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-8054552882):

* **Host:** `make lint` passed. The targeted race run passed 22 roots and 20 subtests without skips. The full `make test` suite passed 2,158 roots and 5,767 subtests with 13 roots skipped, no subtest skips and no failures.
* **Debian 13 and FreeBSD 14.5-RELEASE amd64, PostgreSQL 16.16:** each OS passed 13 roots and 27 subtests without skips. Controls included both synthetic 043 migration modes with authenticated File checks after restart, Comment refusal, conversion, history and legacy Subtask review.
* **Published RC1 cold rollback:** `TestOfflineRC109` separately passed one root and four subtests per OS. It covered a stopped dump, file/state copies, repeated explicit migration, startup, authenticated reads and independent cold rollback. File coverage was limited to a sentinel.
* **Interrupted historical runs:** the host memory guard stopped the Debian 23-source run and a separate 13-source run after recovery. Neither produced a qualifying result. The completed historical matrix, stored-row comparisons and populated v0.7.0 results below apply only to `2f1a0f4`.

### Integration `2f1a0f4`

[Host checks](https://github.com/freefsm-project/freefsm/issues/111#issuecomment-8031092832) passed with disposable PostgreSQL: `make lint`, targeted race run (11 roots, 14 subtests, no skips) and `make test` (2,157 roots and 5,764 subtests passed, 13 roots skipped). Native counts below are per OS: Debian 13 and FreeBSD 14.5-RELEASE amd64, PostgreSQL 16.16, development binaries.

**[23 fresh historical sources](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-8041931591).** Independent explicit and startup copies ran twice. All 46 same-mode retries preserved captured rows, sequences and uploads. The separate Debian pilot is excluded.

* **13 refusals (v0.1.0–v0.4.3):** admission stayed closed and captures unchanged before 044. The inventories covered 258 Status definitions (206 unused) and 52 references. No mappings were supplied. Digests and counts alone cannot support review; retain each stopped source and its original export.
* **10 upgrades (v0.5.0–v0.7.0):** all reached 173 ledger entries. v0.5.0–v0.5.1 authenticated Job and inherited File reads on curated predecessors; successor uploads remain unverified. Each later source had two Job Files. Selected business, workflow, access and counter projections matched across all four passes. Authorization stayed pending: one active frozen legacy approver, no reviews or assignments, exactly 189 protected grant/scope pairs and no other grants. All ten raw cross-mode hashes differed.

**[Fresh post-044 comparisons](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-8043209265).** The Debian v0.5.0/v0.7.0 pilot and isolated v0.7.0 repeat failed on an unexplained value. The revised probe verified `restore_email_policy.epoch` against each copy's `session_instance.epoch` and checked import state. Both pilot cases then passed without product changes. Across 20 fresh pairs (ten per OS), 20 columns in 16 of 148 public tables differed per pair. Clock bounds and generated identity and revision checks explained all observed cell differences. Inherited ledger rows and all 56 sequences matched. This leaves the earlier hashes unclassified and complete DDL equivalence unproven.

* [Separate populated v0.7.0 cases](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-8042502956) passed three roots and 16 subtests without skips. Both modes twice preserved payment, allocation, idempotency and queued Delivery history; archives, hidden conversions, issued numbers and linked File; and distinct Comment author, uploader and conversion actor. The rich-v2 Asset refusal stands.
* [Synthetic 043 cutover](https://github.com/freefsm-project/freefsm/issues/111#issuecomment-8041567801): ten roots and 24 subtests passed without skips, including all eight `TestReviewedWorkflowMigrationModes` subtests. In both modes after activation and again after restart, the reader with File Download received the exact inherited Invoice File bytes (200); the original uploader without it received 403. Decisions apply only to this fixture.
* [Published RC1 → integration → RC1](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-8043209265) passed one root and four subtests without skips: stopped dump and file/state copies, explicit rerun, startup, authenticated Customer reads, candidate-only write and independent cold rollback. File sentinel only; encrypted product restore, down migration and mixed versions were outside scope.

**Open at `2f1a0f4`:** authenticated cutover and File reads, full parity and rollback for supported sources, forced and deadline service-manager outcomes, and interrupted restore recovery before migrations, workers and access even with unsupported build metadata. Unsigned inputs and missing embedded VCS revisions limit provenance. Contraction and release remain blocked.

### Earlier host integration

**[Combined host gate](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-7962964998) (`fe7dfa8`, AC 11).** `make lint` passed. With explicit disposable PostgreSQL test and installation admin URLs, the targeted race run passed 5 roots and 8 subtests with no test skips, including Payment/Delivery parity and Comment refusal. `make test` passed 2,139 roots and 5,725 subtests; 13 roots and no subtests skipped. Both runs had 22 packages passed, 49 skipped and zero failures. All 2,362 inputs and teardown were verified.

### Native #109 evidence (`5ccc1a0`)

Debian 13 and FreeBSD 14.5-RELEASE amd64, PostgreSQL 16.16. Counts are per OS. The [historical matrix](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-7938288848) used fresh sources without prior approvals, running explicit migration and ordinary startup twice on independent copies: **10 direct upgrades and 13 expected refusals**.

| Tags | Result (AC 1–4, 10) |
|---|---|
| v0.1.0–v0.4.3 | All 13 refused before 044 pending workflow review. Admission stayed closed; captured rows, sequences, ledger and uploaded bytes were unchanged on retry. |
| v0.5.0–v0.5.1 | Original producers failed at 47/48 ledger entries with one File; both modes skipped on those sources. The exact cause remains unconfirmed. Fresh cases ran each target binary on a stopped v0.1.0 predecessor and verified authenticated Job read, inherited File download and ownership before upgrade. Both passed; successor uploads remain unverified. |
| v0.5.2–v0.7.0 | Eight sources with two linked Job Files each passed. |

All ten upgrades reached 173 ledger entries without drift on rerun. Checks covered selected links, settings, numbers and counters, Time Entries, File metadata and bytes, and inherited ledger entries. Authorization remained pending without reviewed memberships or nonprotected grants.

* [Focused checks](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-7937410793): 26/26 required results passed, including unsupported source, inadequate ownership, missing key, failed-step rollback and retry, closed admission, signals and foreground exits 0/130/143/124. The [Payment and Delivery case](v1-cutover/fixtures.md#payment-and-delivery-parity) used a cross-built v0.7.0 producer.
* [Separate v0.7.0 archive case](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-7938823832): one root and six subtests passed. Both modes twice preserved an archived Estimate and unpaid Void Invoice 73000, hidden records, two conversion cycles, numbers 73001/73002 and next 73003, paired fields, three receipts and legacy reservations, four Activity rows and a transferred 44-byte File. Six mutations per pass were rejected. The earlier rich-v2 Asset refusal stands.
* [Published RC1 cold rollback](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-7937132595) (AC 5): independent stopped-source copies passed repeated explicit migration, direct startup, selected facts, login and Customer reads. RC1 on a separate pre-upgrade copy lacked the candidate-only write. File evidence was a synthetic sentinel; encrypted product restore and service rollback were outside scope.
* [Four-load clean stop and binary hashes](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-7936972265) (AC 6–7): one stop per OS under blocked Customer save, partial upload, SMTP wait and claimed export. Application/manager exit 0 upper bounds from manager invocation were 1.077/1.089 s on systemd and 0.576/0.578 s on rc.d (limits 30/35 s). FreeBSD supervisor separately exited 1. Acknowledged writes survived; blocked save left no change or receipt, partial upload was removed, export completed once and Delivery retried after lease expiry. No SMTP acceptance or exactly-once claim.

### Native #111 ownership evidence (`fb79b37`)

On the same platforms, [v0.7.0 ownership preservation](https://github.com/freefsm-project/freefsm/issues/111#issuecomment-7939346000) passed one root and six subtests per OS. Both modes twice preserved three Comments, including two on archived documents and one transferred with a File through Convert → Revert → Convert. The inactive original author, uploader and converter remained distinct. Five parent eligibility records and same-mode revisions were checked; no replies, removals, Comment receipts or File publications were invented.

[Refusal and controls](https://github.com/freefsm-project/freefsm/issues/111#issuecomment-7939156393) passed five roots and four subtests per OS. A synthetic pre-125 cross-company Comment author caused both modes to refuse twice. Admission stayed closed, selected private values were absent from output, and the export sentinel, Comment and parent evidence, installed facts and ledger were unchanged.

These separate native builds did not qualify `fe7dfa8`. Selected comparisons do not establish full cross-mode equality.

## Historical evidence: Candidate A and guardian builds

Candidate A passed the corrected host suite. All 23 historical tags completed both modes on host and each native target, including two partially populated native sources per OS and 13 tags requiring reviewed workflow mappings. These approvals apply only to the original fixtures.

### Candidate identity

Both suite gates recorded staged Git tree `e42bbc8add4560182edf55db3d4ebb8aeebeff0e`, based on `c16138577ad138a6462c8d9ccd5a37652e422dab`. A was built from that tree with Go 1.26.11, `CGO_ENABLED=0`, `-trimpath` and development metadata. The base commit alone does not identify A. This report is subsequent evidence, not a new binary freeze.

| Artifact | SHA-256 |
|---|---|
| A source archive | `c2d84ab8e65e8e0fbf512f44fb1e7d2d91530f605ce8077214fd3efa04c9634c` |
| A Linux amd64 | `898dd3d73e14fb383e2ae0da8042193a34b94332c24b3cca60b93751860d8b97` |
| A FreeBSD amd64 | `0425abb81944d87ebc1a950a57a050a5f82362a04068939cfec2298f550ed352` |
| [Published RC1](https://github.com/freefsm-project/freefsm/releases/tag/v1.0.0-rc.1), Linux amd64 | `782da23cccb1ff9d1c276b5c2569c077a3cd6e195ee22e173a7949b32494c8c6` |
| Published RC1, FreeBSD amd64 | `b52f20129968ea9b5e72d0259d0d61abf9ec778144b141bd1bb7746780ee4ad2` |

## AC 1–4, 10: historical sources, direct migration and preservation

All 23 pre-v1 tags were built from their peeled commits for both OS targets. On host PostgreSQL 18.6, each historical initializer ran; 18 original demo-and-upload recipes completed. Five (v0.5.0–v0.5.4) failed at their first Job with SQLSTATE 23514; their partially populated sources were preserved. RC1 is the sole public v1 prerelease (commit `e25e34cd7bda74d2264269419744f260dee2e85d`, ledger through 126). A same-schema RC1 success cannot demonstrate a pending SQL migration.

| Frozen Linux A control | Observed outcome |
|---|---|
| Initial 39 fixtures, including demos, partials and untagged predecessors | 11 completed explicit `-migrate` and ordinary startup; 28 refused both (27 Asset association review, one workflow review). Refusals preserved all captured public rows, sequences and durable files. Both modes were compared independently with each quiescent source. Named projections do not imply equality of every raw row between independently initialized lanes. |
| Additional 17 paired controls, separate from the 39 | Each target tag initialized a curated predecessor, then authenticated and uploaded under the old product. Separate clones went **directly** from that installed tag to A. v0.5.5, v0.5.6, v0.5.7 and v0.6.0 completed both modes and reruns with stable same-lane captures. Together with the six previous-installed controls (v0.5.0–v0.5.4 and v0.7.0), this gives **10 distinct positive tags**. A positive control does not erase a refusal or a seed failure on a different installation of the same tag. |
| Original pre-044 controls (13 tags) | Both modes refused **before migration 044** with no mapping supplied. No HTTP response or change in public row/sequence hashes or durable files was observed. The unmodified exports contain **19 workflow definitions** for v0.1.0 and v0.2.0; **20** for v0.3.0–v0.4.3 (including Invoiced). |
| Approved pre-044 host replay (same 13 tags, fresh paired clones) | Approval bound each workflow-category decision to its exact fixture snapshot and status ID. Each fresh export matched before the mapping was applied. **All 52 product invocations exited 0:** first run and rerun of explicit migration and ordinary startup on each tag. Together with the earlier ten tags, this gives **23/23 host controls**. |

**Independent host adjudication** (`reviewed-044/host-adjudication.md`): across 26 lanes, all **104 active record references** retained their original status ID and reviewed category: one Job (`1 → job:new`), Project (`15 → project:new`), Estimate (`11 → estimate:draft`) and Invoice (`6 → invoice:draft`) per lane. No record referenced a removed duplicate, so duplicate-status redirection has no positive witness. Named business and file projections matched, including both durable files per source; captured history was empty. Each source had one positive-value Invoice and no inline payments. Each destination remained `unpaid` with zero payments and allocations; these fixtures do not exercise payment-derived status or nonzero settlement.

| Comparison | Independent host result |
|---|---|
| Source to first migrated capture | **26/26 strict comparisons exited 1** at the final requirement for independently reviewed legacy-role mappings and decision probes. The independent host authorization check found both memberships unassigned, only the original legacy Administrator eligible to approve transition, 189 protected Administrator grants and zero nonprotected grants. This workflow-only replay stopped before role cutover. |
| First run to rerun, same lane | **26/26 strict comparisons exited 0**; all capture files, including public rows and sequences, matched exactly. |
| Explicit to startup, same source | **13/13 named projection comparisons exited 0**. All 13 full snapshots differed, with differences in 17 table row-hash sets per pair. Full cross-mode equivalence is not established. |

**Separate authenticated host cutover: 26/26 passed, no failed attempts.** Frozen Linux A ran on fresh clones of all 13 pre-044 fixtures in both modes. Only the original Administrator submitted the snapshot-bound role approvals (user 1 `admin` → Administrator; user 2 `tech` → No permissions) and committed cutover. These fixture-only decisions were separate from workflow approval. SQL observations confirmed both memberships stayed unassigned until commit; the assignments, two approvals and three Administrator-attributed audit events survived restart.

Both users signed in separately after migration and again after restart. After cutover and after restart, `/settings/authorization`, `/customers` and `/customers/1` returned **200/200/200** for user 1 and **403/403/404** for user 2, without redirects. Offline verification matched the receipts and event logs to `t109-cutover-resume/ledger.jsonl` (SHA-256 `62be3a89a54fc0a2f3c884dd822524359006a6e2137e895655a56874825fb90a`). These host probes leave the original strict exits and native pending-state results intact.

**Reviewed handoff pins (SHA-256):** producer `reviewed-044/candidate-A-host-index.json` `72d9c6be896253e1f8c63eec83b90f5c92281e494d7d412d7f9311543de80ceb`; both-OS transfer manifest `b444ade49c87bc8d33d041e313878ec5cc3b41459b0109c6d2daa63f9c18d6a7`; bundle `79fd516f2bbed08eb97f64a3147b27ef90c0c9a9b81b4ec5bb854b3af3131c06`. The manifest pins the inputs per tag. It packages the approved **host-originated** fixtures. The separate native receipts below bind the guest snapshots to the reviewed definitions and record references.

Independent authorization review covered all 11 initial completions and the four additional positives. Eight initial pre-055 sources preserved the two identities with memberships unassigned; only the actual legacy Administrator could approve transition. The 189 protected grants matched an independent scope oracle; no nonprotected grants or reviewed activation were invented. Initial source comparators correctly retained their nonzero exits for missing reviewed decisions. Four paired positives separately matched the same pending-state oracle. Both untagged 075 histories preserved the 189 protected grants and the expected prerequisite changes; the PDF/Delivery fixture retained all 194 existing nonprotected grant tuples. Role audit identities can be generated independently across lanes; within each lane they survived rerun.

The original PDF startup rerun **failed** strict comparison (two attempt counts changed; four events added). A separate three-copy control preserved both queued Deliveries and their original events across repeated explicit migrations and worker-gated startups. With dispatch enabled, the unchanged migration ledger accompanied one retry per Delivery and six new events. This demonstrates worker activity under ordinary startup; it does not turn the original comparison into a pass. Focused tests also exercised unsupported sources, missing/wrong credential keys, insufficient privileges and partial failure before traffic/worker admission. Native evidence for these cases is missing for A. The later `5ccc1a0` checks covered the missing key; wrong-key native coverage remains unconfirmed.

The private 39-fixture index SHA-256 is `ca0e319a25b022d8e2e716af9a1152eef3be5006558617f9a7ee081831eecb90`; the separate 17-control index is `80b374a2be71b40a2c9ecb2a66f804cd7c30319d999bfbdbc0a25e61675dde65`; the 13 workflow inventories are `1d901589a409877b0df08822103d06fc5109680e59b6cc492f0fdaa854735dcb`. The historical inventory of **126 randomly named fixture databases and 124 restricted login owners** was preserved. None of those owners had superuser, database-creation or role-creation authority. The corrected suite used a new disposable cluster.

### Native direct upgrades and independent comparison (AC 1–4, 10)

In the original unmapped trials on **each** target, v0.1.0–v0.4.3 (13 tags) refused before migration 044 in explicit and startup modes; no mappings were applied. The ten tags v0.5.0–v0.7.0 completed in both modes, including **two partially populated sources per OS** (v0.5.0 and v0.5.1). The retained sanitized `audit-projections/native-lanes.json` covers all 92 lanes (23 tags × 2 OSes × 2 modes); SHA-256 `9e0c2b8e5a80f1fe6fa137320c06eff881ca5c7a9e5d38a8ea62eac3c2a5889d`.

Independent comparison of the original ten positive tags matched the named projections on all **40 completed lanes**, with stable first-to-repeat captures. Each preserved the two original identities in pending, unassigned memberships and the expected 189 protected grant/scope tuples. The original source comparisons exited 1; the same-generation rerun comparisons exited 0. For **all 20 completed explicit/startup pairs**, the aggregate digest differed across the same **15 tables**, with equal row counts and identical sequences. The sources had no captured history rows and only one settlement-projection record per lane. These controls do not establish whole-database equality, preservation of populated history or full settlement behavior, or an authenticated post-cutover authorization decision.

**Final native custodian disposition.** On read-only FreeBSD copies of v0.5.0 and v0.5.5, the custodian reproduced both original mode digests and found differences in **19 of 164 columns** examined in the affected tables for each pair. The other **18 OS/tag pairs have no qualified column receipt**. The relational checks below supplement the original comparisons; their outcomes do not replace the raw differences.

| FreeBSD fixture | Relational checks | Migration ledger, inherited / new per mode | Disposition |
|---|---:|---:|---|
| v0.5.0 (partial source) | 620 matched, 0 failed | 47 / 123 | Only receipt bound to the original captures that completed without a resource-guard event. Approval is limited to the checked relationships on this fixture. |
| v0.5.5 | 632 matched, 0 failed | 53 / 117 | Helper exit 0, but sustained swap I/O triggered the guard. Retained as an observation only. |

Both fixtures had empty `job_assignments` populations; both destinations also had empty `job_notes_reviews`. Generated `job_notes_history` primary keys did not match (one exclusive to each mode); the comparison aligned notes by their original source Job. Neither empty populations nor that alignment prove raw key equality. Original receipts and guard events remain in `audit-projections/`, including `column-ledger.json` and `custodian-disposition.json`.

**Debian v0.5.5 authorization verifier:** the original checker returned `[1, 1]` (first run, repeat) in **both** explicit and startup modes. Each invocation stopped with `FileNotFoundError` at line 12 of `legacy-auth.py`, before it could deliver a grant verdict. Those four failed checks remain recorded separately from the independent comparison of retained identities and grants.

**Approved native pre-044 replay:** all 26 OS/tag trials (13 tags on each OS) completed without a resource-guard event. Both lanes in every trial were bound to their original refusal snapshots: the driver verified eight source-capture hashes per lane and matched the fresh guest workflow definitions and references to the approved fixture. All **52 first runs and 52 reruns exited 0**. Strict within-lane rerun comparisons exited 0 with stable public-row and sequence captures. All **26 named cross-mode comparisons**, including access, matched; the full aggregates differed in every pair. With the earlier ten tags, **23/23 completed in both modes on each OS**, retaining the v0.5.0/v0.5.1 partial-source limitation and the original refusal receipts.

**Original guest-generated replay authorization:** all **52 strict source comparisons exited 1**. Each archived comparison log reports `legacy roles require independently reviewed mapping and decision probes`. The driver compared access between modes; startup observed only the login form. Workflow approvals did not cover role mappings. Neither actor was authenticated and no post-cutover decision was probed on these sources.

**Independent offline oracle** (`t109-native-access-review/summary.json`, SHA-256 `9a24998cec6a0cc6b67557cafc3dfe68af1c115e37131b82b7d8beee4d66f1eb`): on first run and rerun in **52/52 native lanes**, both captured user projections were preserved, both memberships remained unassigned and only the legacy Administrator could approve transition. Authorization remained pending, with 189 matching protected Administrator grant/scope tuples, no other grants and no review or authorization audit rows. History projections were empty throughout. Destination hashes confirmed stable counts (four workflows, 23 statuses, one workflow evidence row), not mapping semantics; the driver attested source definition and reference equality.

Native receipt `approved-workflow/native-results.json` SHA-256 `adb98ba202cb296276668c7d07589e497070270b3077f96d188bff53f999bb7e`; `approved-workflow/host-producer-handoff.json` SHA-256 `b9d89cd0a3052ef48eca1a7533d00650a9689ab258931ea1de1b3b1ba8a34689`.

**Separate authenticated native cutover (AC 2, 9): 52 accepted lanes** (13 pre-044 tags × Debian/FreeBSD × explicit/startup). Frozen A ran on fresh **paired host-originated** clones. The original guest-generated fixtures lacked retained product logins; these results do not qualify those installations or change their strict exits.

All 52 event traces showed the pending gates (Administrator Customer list 503, technician authorization settings 403). Only user 1 approved the same two fixture-only assignments as on the host and committed cutover. Memberships stayed unassigned until commit. Both users authenticated again under a new process after restart. Settings, Customer list and detail returned **200/200/200** for Administrator and **403/403/404** for No permissions both before and after restart; both reviews and all three audit rows persisted.

**28 serial attempts, two excluded** (both v0.1.0). Debian `linux-cut-3dioe5b3` failed fresh workflow verification (driver 1, no receipt); the retry matched the producer's `America/Chicago` database time zone for timestamp rendering. FreeBSD `freebsd-cut-r_svemvy` failed the coordinator's empty-stderr check despite driver and runner exits 0; the retry captured shutdown diagnostics separately. All 28 recorded no guard event and verified host closeout (locks, ports, disk chains, no guest process or sockets). Disposable disks were removed. Separate shutdown-command receipts exist for 25 accepted pairs, not Debian `linux-cut-s4814kzf`; host closeout does not prove that command's exit.

Offline review checked receipt hashes and event traces against `t109-native-cutover-resume/ledger.jsonl` (SHA-256 `e3c7433bcc2033250ba2892ebae2e271bcb46a61fdb06f6588cd95f36211693a`) and `summary.json` (`d66d8e11c274e2a40a6956efc29f9c51a386a97f5bdcbad5ee4c808f495a5b77`). The receipts pin the paired manifest, OS-specific A binaries and `cutover.py` (`798c399de1d856c033b4fd9d07cc309ca13aa8fc200b794bc41c80e2a11e5c55`).

### Populated native upgrades on the revised guardian build (AC 1–4, 10)

Independent receipt checks confirmed **eight preservation passes and two unchanged refusals** across five host-originated installations on Debian and FreeBSD. Each OS/fixture pair used separate explicit and startup clones, each run twice. All eight successful pairs reached 170 ledger entries, preserved inherited timestamps and named projections (allowing additive activity), and had identical same-lane rerun captures. **All eight raw cross-mode digests differed.** These checks cover stored access, not authenticated decisions.

| Fixture (one pair per OS) | Verified result |
|---|---|
| v0.7.0 previous-installed, 55 → 170 | Preserved business links and two Job files; both memberships pending and unassigned, 189 protected grants. |
| File-transfer scope and title-whitespace 075 histories, 103 and 104 → 170 | Preserved Customer file bytes and ownership, transfer/chunk links, time entries and protected grants. |
| PDF public-namespace adaptation, 168 → 170 | Preserved three payments and three allocations with nonzero totals, a reversal, Credit and application, two PDF versions, two queued Deliveries and their two events, 12 authorization audit rows and 189 protected plus 194 nonprotected grants. Startup locked the queued rows to gate dispatch; the earlier ungated host drift stands. |
| v0.7.0 rich-v2, 55 → 55 | Both modes exited 1 twice per OS at Asset review. Captures stayed unchanged, including one archived Estimate and a different conversion-hidden Estimate. No approved mapping or successful preservation through upgrade was demonstrated for these records. |

**Retained failures:** Debian `pop-linux-_9gvsk6x` failed initial sequence capture; `pop-linux-ui78390j` failed PDF restore before product execution. Fresh runs corrected capture SQL and empty-template schema handling respectively. The window did not supply a restorable RC1 source pair for this comparison.

**Earlier synthetic archive window stopped at slot 0.** Debian `synthetic-linux-cjez6o9t` matched source and clone (168 ledger entries, 15 table hashes) but failed `explicit-1-product`. No stderr survived to distinguish a nonzero exit, missing success marker or failed binary recheck. Separately, offline CLI eligibility review found **no known history** at `126_list_state` missing `101_invoice_archive_effective_status` and `102_commercial_archive_readonly`. Both original recipes used this stale ledger. Direct `Migrate` tests bypass that preflight; neither startup nor conversion cycles yielded a result in that window.

All 13 attempts recorded shutdown exit 0, verified closeout, empty disk directories and no guard stop. Failed attempts and pending fences remain. SHA-256: `t109-populated-replay1/ledger.jsonl` `5edc61c8d7849f586d71ebcd86ff9f79f86e720b51311b1a1fbbea68a4124aa9`; `t109-populated-replay2/ledger.jsonl` `d2e552d8696d85412acfeaa1035804be0635aafc5b5dde8d482e4aeabe0cee5c`; `t109-archive-synthetic/WINDOW.md` `18a1a6a9f4fdd57339c0b24c5778e3d30ca9a5f0a11eb9de62e60dabb388b830`.

**Separate synthetic prefix-100 window: 4/4 cases passed** (`archive` and `cycles` on Debian and FreeBSD). Fresh sources applied all 144 migrations through `100_delivery_retry_receipts` without gaps and passed source preflight. The revised guardian binaries added exactly 26 entries through 126 on independent explicit and startup clones. All **16 product invocations** exited 0. Inherited ledger timestamps survived; same-lane reruns matched exactly. All 15 selected row-set hashes matched source and both modes, excluding only the new Invoice `lease_id` after verifying it was null. Full ledger timestamps differed between modes.

Both recipes preserved an archived Estimate and Invoice and existing viewer grants. Convert → Revert → Convert also preserved the hidden Estimate and prior Invoice, visible replacement, reverted and active cycles, distinct issued numbers and three operation results. After each run, database probes rejected writes to archived and, where present, conversion-hidden documents. **Historical v0.7.0 rich-v2 remains blocked at Asset review**; these synthetic sources used no historical mapping or approval.

An earlier post-build stop for concurrent QEMU launched no guests. All four subsequent drivers, runners, shutdown commands and offline receipt checks exited 0; no guard fired and closeout verified empty disk directories. Verified SHA-256 under `t109-archive-prefix100/`: `ledger.jsonl` `93deb49c58997f942e14cdbce273355e45ee492cde52a72255bee8055b76cea6`; `helpers/helpers.json` `c8379979f9efedb5e1cf00ff57739e6c2159a4ce21059fd73fe1d810461d6434`; `runner.py` `ff74a289382ba8dc137742c3753b11dd4e40195bf7c75cb69b22154abe1d9f69`.

## AC 5: #109 whole-instance rollback

`t109-rollback.Xhmwnr` exercised the **published RC1 → frozen A → published RC1** sequence. RC1 created a linked Customer and File, produced an encrypted product backup, and was stopped. Independent cold-source captures matched. A migrated and served the installation, wrote candidate-only data, then stopped. A distinct RC1 destination with different File bytes and its own marker restored the RC1 backup. Business, settlement, history, access, file hashes and ownership links matched the RC1 source; neither later marker remained. All three old sessions were refused, a fresh RC1 login read the original Customer and File, and mail remained disabled. Session revocation is intentional; full row equality after restore is not claimed.

RC1 encrypted archive SHA-256 `5ab1aec4b49ab410e0fb4e6c3938134606a0c1301f304a81084c3db3531be9e2`; independent cold DB dump `921346e312e975de209caf0172cc41c43ce37be623ce1234c9689cad5b8f32c3`; files tar `42d32ae88829863b856bfba6f394a64187da7d3270d2b5e36c25228607800e78`. This is a #109 host product restore, not a down-migration or a native service-definition swap.

**Native foreground drills:** Debian `linux-rollback-20261214T010921` and FreeBSD `freebsd-rollback-20261214T041215` both verified rollback from A to published RC1. The earlier Debian attempt restored but failed verification (exit 1); earlier FreeBSD attempts failed at backup and then at upgrade. Neither foreground drill certifies a service-manager rollback.

## AC 6–9: shutdown, recovery and authority

**Native foreground process controls:** captured process exit statuses and elapsed-time upper bounds:

| Foreground case | Exit on both targets | Debian upper bound | FreeBSD upper bound |
|---|---:|---:|---:|
| Deadline exhausted | 124 | 29.718 s | 29.749 s |
| Second SIGINT | 130 | 0.391 s | 0.645 s |
| Second SIGTERM | 143 | 0.391 s | 0.582 s |

The earlier Debian deadline attempt and FreeBSD deadline attempts failed. These measurements do not establish manager outcomes or shutdown behavior under simultaneous request, upload, Delivery and background-job load.

**Debian destructive restore (AC 8):** `linux-restore-kill-20261214T203015` witnessed SIGKILL during destructive restore. An initial recovery trial exited 1. On a fresh copy, `linux-recover-20261214T205601` recovered the destination: the file read through an authenticated request and its database record both matched the independent recovery copy. A second startup was stable and exited 0. While the journal was present, **0 of 908 sampled listener probes connected**. This is sampled listener evidence; worker activity was not witnessed.

**Loaded shutdown (AC 6–7):** Debian clean and forced trials (`linux-clean-20261214T205906`, `linux-kill-20261214T210347`) witnessed an upload only. Neither established simultaneous request, upload, Delivery and background-job barriers; both drivers exited 1. FreeBSD reported a tool unavailable; the dispatch failure is described below. The earlier trials that missed the restore barrier or received HTTP 400 for an invalid `text/plain` fixture remain failures. No native process remained at the earlier custodian closeout.

| AC | Host observation | Native evidence and limits |
|---|---|---|
| 6 | [Stop contract](../deploy/README.md#stopping-the-service): 30 s from first signal to exit, 35 s manager allowance. Admission, stalled uploads, worker claims, startup/migration signals and stalled diagnostic writers exercised. The unmodified stalled-writer baseline did not finish as intended. | Revised build: four-load clean stops under both managers bounded from stop request; signal delivery was not timestamped. |
| 7 | Clean exit 0, exhaustion 124 and forced SIGINT/SIGTERM 130/143 distinguished; file commit boundary and PostgreSQL-tool descendants exercised. | Revised build: both managers preserved acknowledged Customer and File writes and recovered interrupted Delivery work through retry. SMTP acceptance was not witnessed. Forced and deadline controls were foreground only. |
| 8 | Interrupted restore, repeated rollback, unsupported-build recovery before migration and fencing of stale tool descendants exercised. | FreeBSD destructive interruption and recovery were later witnessed on the revised build only (below). Native unsupported-build recovery and worker ordering remain unverified. |
| 9 | File publication rechecked authority at commit; injected audit failure rolled the mutation back. | Paired native cutovers verified authenticated denials and audit persistence. They did not exercise concurrent revocation, audit immutability or atomic rollback. |

## AC 11: unchanged host gate, including failed first run

`make lint` exited 0. Both full runs used `make test` (`go test -json -v -race ./...`, 300-minute package timeout) with an explicit disposable `FREEFSM_TEST_DATABASE_URL`. Browser, accessibility and offline-key tests were enabled; unrelated scale opt-ins were unset. Only the external launcher and its prerequisites changed.

| Host run | Exit | Root pass / fail / skip | Subtest pass / fail / skip | Packages passed / failed / no test files |
|---|---:|---:|---:|---:|
| `full.AMY4cJ` | 2 | 1964 / 38 / 10 | 5115 / 298 / 0 | 17 / 4 / 49 |
| `corrected-full.h2PaA1` | 0 | **2002 / 0 / 10** | **5413 / 0 / 0** | **21 / 0 / 49** |

| Confirmed first-run cause | Failed roots / subtests | Corrected prerequisite |
|---|---:|---|
| Missing Secret Service session; every affected failing leaf reported `key_protection_unavailable` | 33 / 293 | Passed `DBUS_SESSION_BUS_ADDRESS` and `XDG_RUNTIME_DIR` into the clean environment. Verified a scoped key store/read/clear. |
| Namespace capabilities bypassed mode 000/0500 despite non-root UID | 4 / 4 | Dropped all capability sets after enabling loopback. Opening the same mode-000 file then failed; config, logo and offline-file failure tests passed. |
| PostgreSQL fixture extension unavailable (SQLSTATE 0A000) | 1 / 1 | Fresh PG18 **server** searched the repository fixture directory plus literal `$system`. Verified creation as the restricted application owner in a rolled-back transaction. |

`run.91L6c4` reproduced the config and offline-key failures. `corrected-verify.7a7jvx` and `corrected-verify.flWaDv` each passed 5 roots and 35 subtests with no skips; Chromium/axe and Firefox/geckodriver checks also passed. The first gate and its failures remain recorded. The 10 skipped roots in the corrected gate were eight subprocess-helper entry points, the PostgreSQL <16 negative case and the separately opted-in nginx scale test. The 49 packages with no test files are separate from those skips.

Retained ticket-local commands (external wrappers; no credentials in arguments):

```bash
make lint
/tmp/opencode/ticket-109-prep/full-suite
/home/adam/.cache/t109-host.g7ZuWJ/host focused -run '^(TestConfigFileFailuresAreSecretFree|TestClockSyncProtectedStandaloneWithoutJobGrantHTTP)$' ./internal/config ./internal/handlers
/tmp/opencode/ticket-109-prep/full-suite-corrected verify
/tmp/opencode/ticket-109-prep/full-suite-corrected full
```

| Gate evidence | First run SHA-256 | Corrected run SHA-256 |
|---|---|---|
| Raw stream (restricted) | `c02bae2fbdd7c7736578dde8c7b1f3fd453eb8bb653c26573397ee34e529faf4` | `5a472e83211eb36b30a4dc492fd33766cf4e779be7aabcca0316e3d241c4197a` |
| Terminal summary | `04a0edc0610412a9e2515b6a20cd161a1f0d0c1ae2063279ce7520450b6f0046` | `0fcaba9dd3683a864de1614b8d37bcf74e5d147ea96074793eed682f12774005` |

**Earlier native preflight:** the first candidate-A window verified frozen hashes but exited 2 before boot: load1/load5 exceeded the authorized threshold of 8 on the 20-CPU host. Its closeout found no residual guest process or sockets. The later guest results above supersede that window's no-boot status; the earlier failed attempts remain recorded.

## FreeBSD guardian dispatch: frozen A diagnosis and separate fix build

On FreeBSD 14.5, A selected its PostgreSQL tool guardian using a 39-byte `argv[0]`. During self-exec Go 1.26.11 substitutes the executable path when it is shorter than the requested `argv[0]`; `/usr/local/bin/freefsm` is 22 bytes. A consequently missed guardian dispatch and backup preflight reported `pg_dump` exit 1. With byte-identical A binaries, backup failed at a **38-byte** executable path and completed at **39 bytes**. Direct `pg_dump` worked at both lengths. The `Manager.runTool` control likewise missed dispatch at 38 (test sentinel exit 96) and passed at 39. Receipts: `freebsd-guardian-20261214T212042` and `freebsd-boundary-20261214T212655`. The longer-path control does not qualify the installed path.

The separate development build uses an explicit first argument to select the guardian, verifies its inherited descriptors, and preserves the PostgreSQL tool's original argument vector. Identity: base `b334caf1597187a91c8f46186f25152cd778de59` plus the three-file `internal/backup` patch; the evidence report is excluded.

| Fix artifact | SHA-256 |
|---|---|
| Source archive | `2d9ccb8f079591a4a50482dbea17838e202809bb87524e76d31a0111a1f85bff` |
| Scoped patch | `3c7bd268ff1dff7a6841e7aac885a57dea488f7472a49ef2cd29a2f8307e04fe` |
| Linux amd64 binary | `8f3e68f242ac6480181e019865117137b2a4519eab2a9500eca178d9b91c923a` |
| FreeBSD amd64 binary | `7f249cae14e4d0e91c60d9bfa453a31458d765084c30ea171fd5fb60d3a6ab44` |
| FreeBSD regression test binary | `f2553bf9a5090a352f69c2a12f7bfde9939f19fbcd2edd9f0373173bcc7356ba` |

**Fix evidence:** the packaged Linux executable at a 16-byte path returned 0 for real PostgreSQL 18.6 `pg_dump` and `pg_restore` version checks and ordinary help. Dispatch and forced-owner tests passed three race-enabled repetitions; `run.FrkTiW` and `run.B7uhqB` passed focused host integration tests. `make lint` and FreeBSD-targeted `go vet ./internal/backup` passed. These results and the cross-build are host evidence. Installed-path FreeBSD product and regression receipts for the fix must be evaluated separately from A.

**Changing-worktree full gate:** `corrected-full.mbmW7b` (driver `guardian-fix-gate.ROiRdu`) launched against the first fix archive, but the guardian implementation and dispatch test changed during execution. Wrapper exit **2**: roots 2,002 passed / 1 failed / 10 skipped; subtests 5,423 passed / 0 failed / 0 skipped; packages 20 passed / 1 failed / 49 had no test files. The failed root was `internal/handlers.TestVocabularyPersistedBrowser`. Terminal summary SHA-256 `64d9051052c784397ec39cf1ce834e3d8a5523c57373dae14b44d10d42cfa4cf`. These counts are mixed-source evidence, not a qualification of either guardian build.

### Revised guardian build: pipe flags

On malformed dispatch, the first fix could clear an already-set nonblocking flag on the parent's pipe. The revised build preserves that flag and restores blocking mode only when it changed the descriptor itself. The handoff records three successful focused race repetitions, 12 packaged Linux short-path cases, `make lint`, and FreeBSD-targeted `go vet`. Its base is again `b334caf1597187a91c8f46186f25152cd778de59`.

| Revised artifact | SHA-256 |
|---|---|
| Source archive | `313c25c7701e774de2405cac69a3fe5bcde8cd737b91d85136f12681ef0ffc11` |
| Scoped patch | `a15eff44e4ce0ee2963255ab71d63f931c61015c683169169fd811c2729a21eb` |
| Linux amd64 binary | `5c01661bceddab266bb5c5d569f78c1fe3e25f1a05bd90ce9211a37303f4a153` |
| FreeBSD amd64 binary | `5f62b3afc15640c9df06b021e90f5e0d71e57296cc68de091bcc1120d40d1ffa` |
| FreeBSD regression test binary | `16f840c78eb3f5b2c9adc774037778865f54d9338f038bf84827b10d2c2c0c98` |

**Revised build on native FreeBSD (AC 6–8):** `revised-pipe-flags/verified-results.json` (SHA-256 `fa31da12e075e56b2e967bb2ad34d3b71709224a5715861364cd9848f009919a`) binds all six runs to the revised binary above. None of these results applies retroactively to A or the first guardian fix.

| Trial | Observed result |
|---|---|
| Installed backup and guardian regression | At `/usr/local/bin/freefsm` under the service identity, the real product backup completed and downloaded **825,718 bytes** (SHA-256 `f312df5c3ac6b9b6cc80c2055d372a92fd5c643ea32d585b7801f5dd73f4e738`). Separately, the guardian regression exited 0 with **no skips**, including both PostgreSQL clients at the short path and rejection with blocking and nonblocking pipes. |
| Destructive restore and recovery | At the destructive barrier the child terminated by SIGKILL (signal 9) within **67.1 ms**. Recovery restored the destination file and its database record; the second startup was stable. Of **678 listener samples**, none connected while the recovery journal was present; 52 connected after it was absent. Sampling does not establish worker ordering. |
| Earlier manager, loaded clean and forced stop | All three guest drivers exited **1** although their runners closed out with exit 0. Clean and forced trials recorded only the prelaunch barrier. These trials did not establish the manager child's outcome or simultaneous load. |

**Revised load fixture (AC 6–7), same pipe-flags binaries.** The six trials in `revised-loaded-barriers/receipts.json` (SHA-256 `2c98fec6e649e31fdf783688385324689be7e26d7aa08c6ac7df550381668614`) ran serially with no guard events and verified closeout. `identities.json` (`0075617ca748f60e098ba7cf55927092b4164436890210c24438e24bd4734afe`) binds each OS-specific service, transfer and pins manifest to overlay `1a5f449968582f689e9f3c740a0bc899cabd472f1a7c4bfac0feeff34c81a553`. The foreground checker (`8ece0917daffb07d07e814166e999ad022b23b42e076364e7d17d59da82e2b01`) was rerun on the four retained archives against their pinned service hashes.

| Native target | Foreground clean, four loads | Foreground SIGKILL, four loads | Separate **upload-only** manager stop |
|---|---|---|---|
| Debian 13 | Child exit 0 ≤1.207 s; intake refusal sampled before reap. | Signal 9 ≤26.608 ms; intake refusal sampled **after** reap. | Child exit 0 ≤1.219 s; manager returned 0 in 1.336 s. |
| FreeBSD 14.5 | Child exit 0 ≤1.144 s; intake refusal sampled before reap. | Retry: signal 9 ≤98.502 ms; intake refusal sampled before reap. Original trial: HTTP 400 before admission, no death or restart witness; driver and checker exited 1. | Child exit 0 ≤1.403 s; **supervisor exited 1**; manager returned 0 in 1.429 s. |

**Four-load foreground clean and SIGKILL now pass on both OSes for the revised build.** The FreeBSD retry `freebsd-kill-20261214T223500` used service SHA-256 `5f62b3afc15640c9df06b021e90f5e0d71e57296cc68de091bcc1120d40d1ffa`. Its driver and offline checker exited 0, no guard event occurred, and closeout completed (`freebsd-kill-text-retry/receipts.json`, SHA-256 `ec6ff5da83db1f3a7319d68a0410ff86a2a37b54b77b172d2045f6b2b73008d1`). The original trial's upload bytes and HTTP 400 response body were not retained, so its exact rejection reason is unknown. A separate control rejected MZ-prefixed base64 and accepted same-size deterministic text; it does not diagnose the original payload.

All four passing foreground trials witnessed a blocked Customer write, an in-progress upload, SMTP DATA without final acceptance, and a running export. The checks established client release after stop, fresh intake refusal, no partial export publication and **no new claim on the eligible queued Delivery before restart**. After restart the export reached Ready and the pending Delivery was attempted; this does not establish SMTP acceptance. Both earlier upload-only manager trials removed the admitted partial upload and served the authenticated backup page after restart.

**Four-load clean manager stops (AC 6–7), same revised binaries.** Both drivers, runners and independent offline checks exited 0. Times start at the **stop command request**, not signal delivery. Intake refusal was sampled before child exit was observed on both targets.

| Target and run | First refusal | Child exit 0 upper bound | Manager return 0 | Supervisor |
|---|---:|---:|---:|---|
| Debian 13 systemd `linux-manager-m0rsrd9k` | 186.805 ms | ≤1.348 s | 1.466 s | — |
| FreeBSD 14.5 rc.d `freebsd-manager-jah7ljdf` | 399.297 ms | ≤1.475 s | 1.504 s | **Exit 1** |

FreeBSD 14.5's [`daemon_terminate`](https://github.com/freebsd/freebsd-src/blob/release/14.5.0/usr.sbin/daemon/daemon.c#L813-L821) calls `exit(1)` even on clean teardown of the detached supervisor. Both observed supervisor exits of 1 are consistent with that behavior. The service child's exit 0 and rc.d's return 0 were measured separately in each trial.

The checker relied on pinned guest probes for the four simultaneous loads. Both the blocked Customer write and upload lost their responses; the Customer stayed unchanged, no receipt appeared and the partial upload was removed. SMTP DATA ended without final acceptance; that Delivery remained `sending` at the last observation in these trials. The eligible queued Delivery had no claim before restart and was attempted then requeued after restart. The running export had no partial publication and reached Ready after restart; an authenticated File read matched its hash.

**SHA-256:** `manager.py` `d44702a7ae524d6ca17234a7bfea63f6e91d16558558c21dbad305b417e415f7`; offline `receipt.py` `9aeb98af6a6477a7e077c8407fc64b4dc72eca6370cd25d5017f9bced192edea`. The `host-receipt.json` pins (Debian `cccecdd7f5fdd9b840840b209e961b02b563c4c5b16ba81c7b916f74b7f98485`, FreeBSD `ac4ca1ba43a2c0da67ecbfed64c7349c8c17795bb54df1cbc59619faf75c5799`) bind the services, kits, transferred manifests and result archives. Neither run triggered a guard. Both `after.json` records confirm disk-chain checks, reacquired locks, bindable ports and no residual guest process or sockets.

The original Debian preflight `linux-manager-iqdy0wpk` failed parsing an `ssh-keyscan` banner comment before the driver ran. Closeout succeeded; the runner's exit 0 supplies no product verdict.

**Four-load follow-up: acknowledged writes and Delivery recovery (AC 6–7).** On the same revised binaries, both drivers, runners and independent offline checkers exited 0. Stop timings start at the manager request, not signal delivery. Both sampled intake refusal before observing child exit.

| Target and run | First refusal | Child exit 0 upper bound | Manager return 0 | Expiry event after lease deadline |
|---|---:|---:|---:|---:|
| Debian `linux-manager-m4v37b74` | 174.254 ms | ≤1.358640 s | 1.481467 s | 0.554848 s |
| FreeBSD `freebsd-manager-_6gbdmd2` | 415.447 ms | ≤0.979117 s | 1.037933 s | 2.678314 s |

The FreeBSD supervisor separately exited **1**. In both runs, the Customer update and File publication acknowledged **before blocking** retained their receipts, identities, values and hashes through restart. The later blocked update and backup upload lost their responses; the update left no receipt or change and the partial upload was removed. No partial export appeared; the export reached Ready after restart.

Delivery 1 reached SMTP DATA without final acceptance. Its original attempt and live lease survived restart. After natural expiry (`lease_expired` / `ambiguous`), a distinct retry claimed and dispatched it, then requeued it on temporary failure. Delivery 2 had no claim before restart, then was attempted and requeued. **Retry proves neither SMTP acceptance nor exactly-once delivery.**

Earlier Debian `linux-manager-668ciwiy` failed before a measured stop (driver and checker 1, runner 0). Three SQL connections took 1.136 s against the 1 s admission freshness limit. The revised probe used one connection. All three runs closed out without guard events; disk chains, ports, locks and absence of guest processes and sockets were checked.

**SHA-256:** `t109-delivery-resume/results.md` `fde67a6d373cfa375728f3ca1d8945a3b8679c9fbf6742d49dd3d1882ff6875c` records the overlay, service and archive pins. Offline `receipt.py` `3f52d158bc970b0ea47978f29d63116ea4c36aff4bc2e53316813c5be2d71ace`; verified `host-receipt.json` pins: Debian `a9e56f2ff15eb953bf96f91475167b72a275950c9e26b07e70e2ea00a8659779`, FreeBSD `467810847d4f7a1a9e6747cec6cbbddfd9e43096748c8b2d428e246441f9a58b`.

**Pinned host gate: passed.** `guardian-flags-gate.ApYrUW` verified all 2,254 archived source files; `make lint` exited **0**. Full run `corrected-full.TjcT62` used a fresh extraction of the same revised archive, the serialized gate lock, and fresh disposable PostgreSQL with race, browser, accessibility and offline-key checks enabled. The wrapper and driver both exited **0**: **2,003 roots passed, 0 failed, 10 skipped; 5,423 subtests passed, none failed or skipped; 21 packages passed, 49 had no test files.** The ten root skips were eight subprocess helpers, the PostgreSQL <16 case and the optional nginx scale test. Terminal summary SHA-256 `f95707bcd0e736983bbe84d8d7e4d60422eeee485e37b3fcc1c01876f01725a7`; restricted raw stream `98c9dfee1e66a7112886400f38692b61333c23e99ac508020d7d7829203517d2`.

The preceding exact-source attempt `corrected-full.nPLuIT` was interrupted by the server restart (driver SIGTERM, exit 143) during `internal/handlers`. At interruption, 899 roots and 2,716 subtests had passed, eight roots had skipped, and no failing test had been reported. Its partial counts are excluded from the passing run above. Lint was not repeated.

## Tagged historical source inventory

Last SQL is the highest tagged up-migration, not a claim about installed schema. Equal migration trees do not make fixtures interchangeable.

| Tag | Source commit | Last SQL | Migration directory tree (abbrev.) |
|---|---|---:|---|
| v0.1.0 | `9b9a1e6267f581dcaf4d8e398956d88cc7e194c0` | 033 | `b3880dbde1fe` |
| v0.2.0 | `919bbe43117666004fcac2e33866fb27771456b3` | 034 | `4dc13bf7fb33` |
| v0.3.0 | `0297fa9fc794202aff16ae1901e25a5b5052aa54` | 036 | `b6f18e8ca0d4` |
| v0.3.1 | `e10ddd2d39b98a3738e43a7090b1430011f32252` | 036 | `b6f18e8ca0d4` |
| v0.3.2 | `d1c99b2bf2d64b161eadf17cb093cbe770c07cb2` | 037 | `230f3b1946d7` |
| v0.3.3 | `9e2e7a8177df2af5351a945584d2205d522c2fad` | 038 | `b2ef69b26f16` |
| v0.3.4 | `67f5efe6f5fe184c59bc63666af2874ab9aeff3e` | 039 | `112a3ffb6937` |
| v0.3.5 | `27f05894ed0345faad371bde0c9c13b60621f3c4` | 039 | `112a3ffb6937` |
| v0.3.6 | `37b1436609d0c6bb4d5143c9993e252c0ebe8f06` | 039 | `112a3ffb6937` |
| v0.4.0 | `973eb2f0f2e89dcdce58d80dc92e2ccb86b734e5` | 039 | `112a3ffb6937` |
| v0.4.1 | `c2f9985f837ef98b57f50f3fec9c26b06d239f80` | 041 | `b0eb7cb85f8f` |
| v0.4.2 | `1b26ba7e5c3136e2046a08f78eb8d5082881cb52` | 041 | `b0eb7cb85f8f` |
| v0.4.3 | `3247308ca1964b00a641fb495ed95dbf7ed0f11c` | 041 | `b0eb7cb85f8f` |
| v0.5.0 | `8a66f0a7b230d2030069718a92f8c44d23fda8fe` | 045 | `a4eb94cdb35b` |
| v0.5.1 | `693980363af3c135d8121f5d7177248d126480d4` | 046 | `6a6d156151d1` |
| v0.5.2 | `1c89e805090a266d6993dc8fd44cea90a5386f77` | 047 | `695576b3d576` |
| v0.5.3 | `0e912bb39e70926d72166aabe23b9f80eb36ab55` | 048 | `b9dcaa8d3104` |
| v0.5.4 | `20b24cf9e10768403f2cf66fffb9051db6bd32e3` | 049 | `d4669bb6822c` |
| v0.5.5 | `b9de77eaa5bd313ca69d798d72c215d456d8325f` | 051 | `bc134928fb14` |
| v0.5.6 | `1db0a526d09f603ef9db9cfc283d11e348b9f312` | 051 | `bc134928fb14` |
| v0.5.7 | `295598ff9c88a9db1d35fd7fc57d153c6c5f873a` | 051 | `bc134928fb14` |
| v0.6.0 | `b5442cd19b8fe13b80931b2aac973ebc39384486` | 053 | `9b04cc352b93` |
| v0.7.0 | `4d0a97ee316753214410502e98f88613edbf7adc` | 053 | `9b04cc352b93` |
