# Upgrade fixtures and restart gate (#111)

**Blocked for contraction and release.** Original baseline `28d2b88290040725a4fe26d4935db1f044bb75ad`.
The [batch ledger](batches.md) describes what the code does. The evidence below
is scoped to the named builds, sources and observations. A tag is a source for
making a fixture; it is not a database snapshot, mapping approval or test result.

## Installed sources

FreeFSM v1 supports direct upgrades from **v0.7.0** and **every earlier
supported v1 release**. Cover both installations created on v0.7.0 and those
successfully upgraded to it from earlier versions. Older pre-v1 installations
must first reach v0.7.0; the v1 upgrade guarantee excludes that preliminary
step. Retain published RC1 as a separate upgrade and rollback regression.

Both beta installations reached v0.7.0 from earlier versions. Their earlier
upgrade paths are unknown. Ledger order cannot reliably identify the originating
version; v0.6.0 and v0.7.0 share frontier 053. One aggregate profile was
accepted for synthetic fixture design. Neither installation nor its File bytes
were independently verified. No further beta inventory is needed.

### Phase 1: synthetic v0.5.7 → v0.7.0 predecessor

**Unexecuted fixture design; both outcomes pending.** [`TestHistoricalPredecessorUpgrade`](../../cmd/freefsm/historical_predecessor_installation_test.go)
uses v0.5.7 (`295598ff`) as a synthetic predecessor. It already includes
workflow categories and leaves migrations 052 and 053 for the v0.7.0
initializer (`4d0a97ee`). The test expects 53 ledger entries to become 55
with the original entries intact. The supported direct upgrade starts at
v0.7.0. This choice implies no earlier path for either beta installation.

The [Moon Orchard seed](../../cmd/freefsm/testdata/v057_predecessor.sql)
and test create one fictional company with four accounts, 15 Customers
(one soft-deleted), seven contacts, 22 Locations, three Assets, 27 Jobs,
30 assignments, one closed Time Entry and five Items. Four workflows have
26 Status definitions, including three pending Job statuses. Two unpaid
Job-linked Invoices have seven line items in total and one synthetic File
each. The test compares selected records and on-disk File bytes across the
v0.7.0 initialization, explicit migration attempts and retries.

Both variants should refuse `-migrate` first for Asset association review
and then for identity review, leaving the v0.7.0 ledger unchanged. Separate
fixture-specific reviews retain two Job links and one placement with unknown
dates and assign numbers and ownership to all three Assets. The test checks
the stored review evidence, inherited ledger and stable checkpoint on retry:

* **`matching`:** expect all migrations to complete and the dispatch inventory
  to preserve both assignment representations for all 27 Jobs without approvals.
* **`primary`:** marking one assignment on Job 1 as `primary` should require
  Administrator review for that Job alone. Expect `076_job_dispatch` to roll
  back on both attempts while earlier committed migrations remain in place.

**Authorization activation stays pending in both variants.** Aster and Birch
are frozen legacy approvers. Their proposed roles differ (Administrator and
No permissions). Cedar's proposed role is No permissions and Dahlia's is
Technician with no grants. The test expects no assigned memberships,
authorization reviews or nonprotected grants. Neither legacy approver has
an activated Administrator membership for dispatch review.

These checks exclude ordinary startup, authenticated access, actual uploads
and downloads, and rollback to the prior product. The fixture has no Projects,
Estimates, Comments, Subtasks, payments, allocations, conversions or Deliveries.

### Phase 3 working changes

**Nonhistorical checks, integration `5ac2da6` plus working edits.**
All 25 distinct focused roots passed without skips: 11 in `internal/database`,
six in `internal/handlers`, four in `internal/authorization` and four in
`cmd/freefsm`. An earlier handler build during implementation failed with
`undefined: checkMaintenanceCredential`; the rerun passed. The helper set
`FREEFSM_TEST_DATABASE_URL` for a restricted role over a Unix socket on an
isolated, disposable PostgreSQL 18.3 instance. The runs were serial:

```sh
GOMAXPROCS=1 GOMEMLIMIT=750MiB GOPROXY=off timeout 120 go test -p=1 -parallel=1 -count=1 -timeout=60s -v ./internal/database -run '^(TestAssetCutoverRequiresIndependentReviewsAndRetainsObservations|TestAssetAssociationResumeAfterIdentityCheckpoint|TestCustomerCompanyMigration051BackfillsLegacySeedOwnershipIntegration|TestAssetIdentityReviewedUpgradePreservesReferences|TestAssetIdentityReviewRejectsStaleDuplicateAndChangedKnownMappings|TestAssetAssociationUpgradeRequiresNonDestructiveReview)$'
GOMAXPROCS=1 GOMEMLIMIT=750MiB GOPROXY=off timeout 120 go test -p=1 -parallel=1 -count=1 -timeout=60s -v ./internal/database -run '^(TestJobDispatchUpgradeStopsAmbiguityAndPreservesSource|TestJobDispatchUpgradeReconcilesBothAssignmentSources|TestJobDispatchUpgradeRequiresBoundReadyApproval|TestDispatchApprovalPlanValidation|TestJobDispatchUpgradeStopsMalformedAssignmentEntries)$'
GOMAXPROCS=1 GOMEMLIMIT=750MiB GOPROXY=off timeout 120 go test -p=1 -parallel=1 -count=1 -timeout=60s -v ./internal/handlers -run '^(TestAdministratorReviewedCutoverThroughProductionHTTP|TestAuthorizationReviewShowsDisabledAccountAndStaleApprovalHTTP|TestAssetAssociationHistoricalContextDoesNotReviveAPI|TestAssetAssociationHistoricalJobLinksHTTP|TestJobDispatchReviewedAtomicHTTP|TestJobDispatchCommitTimeAuthorityHTTP)$'
GOMAXPROCS=1 GOMEMLIMIT=750MiB GOPROXY=off timeout 120 go test -p=1 -parallel=1 -count=1 -timeout=60s -v ./internal/authorization -run '^(TestReviewedUpgradeBlocksUnresolvedMappingsAndPreservesFacts|TestApprovalRejectsGrantsChangedAfterDisplayedReview|TestCutoverCannotApproveAnInvalidRecordedGrantSet|TestProtectedCatalogAndFreshDefaults)$'
GOMAXPROCS=1 GOMEMLIMIT=750MiB GOPROXY=off timeout 120 go test -p=1 -parallel=1 -count=1 -timeout=60s -v ./cmd/freefsm -run '^(TestUpgradeReviewStrictInput|TestUpgradeReviewRequiresStoppedService|TestUpgradeReviewDispatchCheckpoint|TestApplicationAdmissionPrecedesEveryDatabaseRoute)$'
```

`go vet -p=1 ./internal/database` also passed. The checkpoint test called
`runUpgradeReview` directly. Separate tests covered strict input, `run`
rejecting a held service lock or combining review with `-migrate`, and
admission checks before database routes. These runs did not exercise the
full executable or native targets. Qualification remains paused.

### Phase 4 working changes

[Phase 4 commands and limits](../v1-ticket-109-evidence.md#phase-4-working-changes)
cover 34 distinct nonhistorical roots on `5ac2da6` plus working edits, all
passed without skips. Startup checks covered recovery before TCP bind and
refusal of a malformed journal under unsupported build metadata. Destructive
recovery, historical upgrades and service manager outcomes remain unqualified.
Phase 5 remains paused.

Check [Asset association
snapshots](ownership.md#asset-review-snapshots) for company changes and stale
reviews independently of Asset identity. Regenerate pending association
reviews and preserve unknown dates. Check matching nonempty assignment JSON
and require review for missing, partial or duplicate assignments, conflicting
preserved IDs and name discrepancies in the Go runner. Malformed scalar entries
in assignment arrays block even with approval. Preserve the original evidence
and resolve them on the prior installation. Already recorded
`076_job_dispatch` migrations do not run again.

At the [pre-dispatch checkpoint](batches.md#dispatch-review-before-startup),
check authenticated offline [account review and activation](../authorization-preflight.md)
including disabled accounts, with ordinary traffic and workers stopped.
Verify [dispatch approval](../job-dispatch.md) against the exact source,
eligible protected reviewer and binding audit on retry. These checks cannot
establish a historical upgrade, startup parity or rollback.

### Historical source inventory

Direct trials from tags before v0.7.0 are historical evidence only.
The [#109 inventory](../v1-ticket-109-evidence.md#tagged-historical-source-inventory)
pins the peeled commit and migration tree for **each** of these 23 pre-v1 tags.
The frontier is the largest numeric prefix on that tag, not a replay recipe.
Equal frontiers can have different gaps, initializers, data and credentials.

| Source tags | Frontier, in order | Historical controls and outstanding evidence |
|---|---|---|
| v0.1.0, v0.2.0 | 033, 034 | 19 workflow definitions in original pre-044 controls. v0.2.0 has dashboard layouts without the later invoiced-status peer at 032. |
| v0.3.0, v0.3.1, v0.3.2, v0.3.3, v0.3.4, v0.3.5, v0.3.6 | 036, 036, 037, 038, 039, 039, 039 | 20 definitions including Invoiced; these controls required separate workflow and access decisions. |
| v0.4.0, v0.4.1, v0.4.2, v0.4.3 | 039, 041, 041, 041 | Same 20-definition limitation. No positive witness for redirecting a referenced duplicate Status on those installations. |
| v0.5.0, v0.5.1, v0.5.2, v0.5.3, v0.5.4 | 045, 046, 047, 048, 049 | Original host demo recipes failed on first Job (23514); separate previous-installed controls succeeded. A's native v0.5.0 and v0.5.1 sources were partial; later inherited-File cases passed. |
| v0.5.5, v0.5.6, v0.5.7, v0.6.0, v0.7.0 | 051, 051, 051, 053, 053 | Paired direct controls; pending authorization is not post-cutover access. Rich v0.7.0 remains blocked as described below. |
| v1.0.0-rc.1 (`e25e34cd7bda74d2264269419744f260dee2e85d`) | 126_list_state | Only published prerelease in this inventory. 170 up files; current tree adds 126_online_execution_fence, 127 and 128. No earlier stable v1 in inventory. Recheck releases before qualification to include every earlier supported v1 release. |

### What was actually exercised

* [Integration `5ac2da6`](../v1-ticket-109-evidence.md#integration-5ac2da6):
  host lint and the full suite passed with 13 skipped test roots. Debian and
  FreeBSD passed synthetic 043 controls in both modes, including authenticated
  File checks after restart, and separate published RC1 cold rollback with a
  File sentinel. The host memory guard stopped both Debian historical runs
  (23 sources, then 13). Neither produced a qualifying result.
* [Integration `2f1a0f4`](../v1-ticket-109-evidence.md#integration-2f1a0f4):
  on each OS, 13 fresh pre-044 sources refused unchanged pending review
  (include all 206 unused Status definitions among 258). Ten later sources
  upgraded with authorization pending. Fresh comparisons explained observed
  cell differences in 20 post-044 pairs across both OSes; earlier raw hashes
  remain unclassified. Populated v0.7.0 checks used separate installations.
  These matrix, comparison and populated results apply only to `2f1a0f4`.
* [Synthetic 043 fixture on `2f1a0f4`](https://github.com/freefsm-project/freefsm/issues/111#issuecomment-8031092832):
  the inherited Invoice File stayed unavailable pending activation. The
  Administrator reviewed three accounts individually. Both ordinary users
  shared a legacy label and could see the Invoice. In [both native modes](https://github.com/freefsm-project/freefsm/issues/111#issuecomment-8041567801)
  on both OSes, the reader with File Download received the original bytes
  (200) and the uploader without it received 403, including after restart
  and fresh logins. These decisions covered only the synthetic accounts.
* [Integration and ticket builds](../v1-ticket-109-evidence.md#integration-and-ticket-builds):
  `fe7dfa8` passed combined host checks. On each native OS, `5ccc1a0` had
  10 direct upgrades to 173 entries and 13 pre-044 refusals without mappings.
  Two upgrades used inherited Files after original producers failed. Separate
  checks covered archive and conversion, negative preflight, RC1 cold rollback
  and clean loaded stops. `fb79b37` covered Comment refusal and original
  author and uploader preservation. Neither build qualifies `fe7dfa8` natively.
* [Candidate A and revised guardian report](../v1-ticket-109-evidence.md#historical-evidence-candidate-a-and-guardian-builds):
  A's initial 39 host fixtures yielded 11 completions and 28 refusals (27 Asset,
  one workflow). Separate controls eventually exercised all 23 tags on host,
  Debian and FreeBSD, directly in both modes. Thirteen required fresh,
  source-specific workflow review. Named comparisons and repeat runs succeeded;
  full cross-mode digests differed. History was empty in the broad native
  controls. Strict legacy access comparisons failed pending independent review.
  The separate authenticated cutovers on paired host-originated clones did
  not qualify the original guest accounts. Neither historical decisions nor
  historical grant counts are defaults for another installation.
* Revised guardian: populated pairs covered previous-installed v0.7.0 with
  Job files, two 075 branch histories with transfer chunks and time facts,
  and a PDF adaptation with payments, allocations, reversal, Credit,
  application, PDF versions, queued Delivery events, grants and audit.
  Gating dispatch preserved queue comparisons; an earlier ungated startup
  changed attempts/events. The original rich v0.7.0 source with inconsistent
  links refused at Asset review (55 → 55), preserving archived and hidden
  Estimates **on refusal only**. Keep it blocked. A separate gap-free
  synthetic 100 → 126 control preserved archive and Convert/Revert/Convert
  cycles; a stale 126 recipe missing 101/102 has no eligible history.
* `1a227f6`, before this baseline: [host](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-7863856303)
  and [native](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-7869672076)
  development checks included synthetic migrations, negative preflight,
  partial failure and signal handling. [Published RC1 → development → RC1](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-7874443437)
  passed on Debian 13 and FreeBSD 14.5 with PostgreSQL 16.16: stopped dump,
  independent copies, explicit rerun, startup, selected facts, login,
  candidate-only write and cold rollback. File sentinel only. Earlier
  encrypted rollback drills used other builds. [Clean loaded service stops](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-7874872945)
  witnessed restart of export and Delivery work, not forced recovery or
  SMTP acceptance.

## Exact-source and interruption controls

1. `cmd/freefsm/main.go` shares maintenance startup for `-migrate` and
   ordinary startup. Resolve interrupted restore before migration. Check
   compatibility, stored integrations/keys and `CheckMigrationSource` before
   `Migrate`; import email policy in a separate transaction before completion.
   Explicit mode exits; normal mode must finish startup before admitting work.
   Direct `Migrate` alone bypasses the production source check.
2. [Source check](../../internal/database/migration_source.go): read-only,
   repeatable-read inventory. Require application-schema CREATE, tracked users,
   non-null unique text/varchar names, no foreign migration names or untracked
   populated bootstrap. Check durable tables in both directions and selected
   physical markers. Pending DDL needs effective ownership, ledger insertion
   where present and TEMP for workflow migration. Check duplicate Primary
   Locations and legacy Item facets before earlier SQL can commit. This is
   not a checksum of all installed SQL or a proof of every row invariant.
3. Compare **full names**, sorted bytewise. A gap below the frontier must be
   a suffix of omissions below that frontier in one
   [pinned history](../../internal/database/migration_histories.txt) that
   includes the frontier. This permits a stopped initializer or interrupted
   fill of earlier peers, not arbitrary holes. `TestMigrationGapInventoryMatchesSources`
   checks Git objects. `TestExactSourceInstalledHistories` uses SQL and an
   initializer overlay from `9b0ad4d0` and `0bede469`, not today's 075 prefix.
   Check 074 routines, 075 scope/title markers, both 126 shapes, 127 policy
   markers and 128 function, column and schema-bound default. See
   `TestRestoreAndListMigrationParents` and `TestOperationEpochMigrationSource`.
   Never add/delete ledger entries to make a source pass.
4. One transaction per missing file, including its ledger insert. Prior
   commits survive later failure; PostgreSQL sequence advancement need not
   roll back. Keep maintenance in force. Confirm persisted checkpoint and
   source facts, resolve the reported blocker with reviewed evidence and
   repeat preflight. `TestInterruptedFreshInitializationResumes` and
   `TestInterruptedInitializationDoesNotAuthorizeChangedData` cover fresh
   provenance, not authority to seed an installed system.
5. [Process tests](../../cmd/freefsm/migration_installation_test.go):
   `TestMigrationPreflightAndPartialFailure` rejects an invalid ledger,
   gaps, privileges and physical drift; failed 126 recording rolls back its
   DDL while 125 remains. `TestSignalDuringInstalledMigration` interrupts
   both modes at that uncommitted insert, checks no listener/worker or
   changed selected facts, then restarts. `TestMigrationModesPreserveInstalledFacts`
   compares selected installed data. These do not cover every interruption
   point. The #109 host unsupported-build recovery test witnessed a worker
   claim after recovery, pending migration and policy import; exact-candidate
   native ordering remains open.

## Ticket-local database checks: prior run

Before the activity and custom-field extension below, on the #111 working
tree based on `28d2b88`, both
[tagged-source checks](../../internal/database/tagged_archive_upgrade_test.go)
passed (two roots, zero skips). PostgreSQL 18.6, fresh socket-only cluster,
restricted database owner, explicit disposable `FREEFSM_TEST_DATABASE_URL`:

```sh
GOMAXPROCS=2 go test -count=1 -p=1 -v ./internal/database -run '^TestTagged(ArchiveAndConversionUpgrade|AmbiguousLinkRefusal)$'
```

Both use today's runner with SQL from v0.7.0 commit `4d0a97ee` (migration
tree `9b04cc352b93b5a581c137d9a2254e84f1c65cd9`). Each creates its own
synthetic rows and File, without historical fixtures or approvals.

* **Upgrade and rerun:** Convert → Revert → Convert on one Estimate, plus a
  separate archived Estimate. The original File moved to Invoice 73001,
  back to the Estimate and then to 73002. After each run its bytes,
  metadata, uploader and current parent matched, without a backfilled digest
  or publication. Selected document facts, next number, both complete cycles
  and three original operation rows matched. All three keys remained
  reserved with unknown client. Writes to the archived Estimate, hidden
  Estimate and reverted Invoice were rejected.
* **Refusal and retry:** a separate source also has an Asset and a Job for
  different Customers in the same company. The association inventory exposed
  the cross-Customer link with unknown effective date. `CheckMigrationSource`
  accepted the schema; `Migrate` refused twice at association review. All
  application table row sets including the ledger, sequence values and
  `is_called` flags, and the transferred File bytes matched after each refusal.
  No mapping was supplied. Association review is required for observed
  Assets generally; this does not prove only inconsistent links block.

These are database preservation tests. The synthetic operations do not
establish legacy request replay, old-product authentication, actual upload
or download, production startup, or resolution of the blocked rich source.

### Subsequent Activity and custom-field checks

The shared synthetic source now follows v0.7.0's
[`Convert`, `Revert`, `logActivity` and `Result`](https://github.com/freefsm-project/freefsm/blob/4d0a97ee316753214410502e98f88613edbf7adc/internal/conversion/conversion.go).
It records `estimate_converted` on the Estimate twice and the intervening
`invoice_conversion_reverted` on Invoice 73001. The comparison includes the
original activity IDs, company, actors, targets, actions, metadata and times.
Two synthetic text definitions explicitly share `service-area`; each receipt
contains `SourceCustomFields` and `InvoiceCustomFields` with the same value
and distinct definition IDs. The upgrade test compares both definitions,
document values and complete receipts across migration and rerun. The fixture
supplies these facts before migration. It establishes no pairing or missing
history for an installed source. A [later targeted run](https://github.com/freefsm-project/freefsm/issues/111#issuecomment-7902143848)
passed the extension and ambiguous-link refusal. The [full run failed](https://github.com/freefsm-project/freefsm/issues/111#issuecomment-7906871662)
building two historical initializers. [Requalification passed](https://github.com/freefsm-project/freefsm/issues/111#issuecomment-7912803733)
after separating the installed settlement check from the versioned initializer.

### Payment and Delivery parity

[`TestHistoricalPaymentAndDeliveryMigrationModes`](../../cmd/freefsm/historical_payment_installation_test.go)
builds the v0.7.0 (`4d0a97ee`) initializer and services offline from Git and
cached Go dependencies. On a synthetic $100 Invoice, `RecordPayment` applies
$25 and `Queue` records a Delivery with synthetic PDF bytes. No transport is
configured. The unknown legacy sender must remain NULL, excluding dispatch.
Independent dump copies exercise `-migrate` twice and ordinary startup twice.
Each pass compares source settlement, receipt, Activity, outbox, event and
selected Invoice/settings facts and checks migration history.

The [initial comparison](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-7921413755)
failed in both modes. The corrected check verifies migration 085's numeric-to-text
`tax_rate` change and unchanged decimal spelling. A memory guard interrupted
the first full host run; the [rerun passed](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-7929651649).
On `5ccc1a0`, [both native targets passed](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-7937410793)
using a test-only overlay to invoke the cross-built producer with unchanged
assertions and product binary. This case excludes conversion, real PDF
rendering, authenticated access and SMTP.

## Next preservation checks

* Combine the separately exercised conversion, ownership, nonzero settlement
  and queued Delivery histories in one prior-product installation. Isolate
  dispatch and verify authenticated File retrieval and operation recovery
  under current grants after approved cutover.
* For qualification freeze exact source and candidate binaries, OS, PG,
  root/role and sanitized input manifests. Use newly provisioned synthetic
  installations with their own decisions. Never reuse a prior approval or
  rewrite a failing source. Stop writers; preserve a verified, compatible
  cold database **and** durable files, configuration and external keys.
  Compare independent explicit/startup clones against the same original,
  then repeat and restart each. Isolate external effects and observe worker
  changes separately. Compare inherited ledger times, IDs, links, archived
  and hidden states, numbers and allocator floors, original actors and
  unknowns, balances and immutable events, receipts, settings, access and
  file hashes. Adjudicate generated identities relationally; record unexplained
  differences. Probe authenticated allow/deny after approved cutover.
* On failure keep access closed. Cold rollback uses the **previous binary**
  and its compatible pre-upgrade generation together, never down SQL,
  mixed binaries or an older binary on upgraded data. Verify prior login,
  files, links, money and absence of candidate-only writes on a separate
  destination. Product archive restore has separate build/schema and
  session/mail rules. Exact-candidate native parity for supported sources, full rollback,
  destructive recovery ordering and release provenance remain open in
  [#109](https://github.com/freefsm-project/freefsm/issues/109) and
  [#112](https://github.com/freefsm-project/freefsm/issues/112).
