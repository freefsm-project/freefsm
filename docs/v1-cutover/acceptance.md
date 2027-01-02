# Upgrade and cutover acceptance — 2027-01-01

**2027-01-02 · 22 of 23 passed, 1 blocked.** Contraction and release are blocked.

* **#109:** 10 of 11 passed (AC1–7, 9–11). Only AC8 remains blocked.
* **#111:** All 12 passed.

Rows follow
the issue checkboxes in order, under the [v1 requirements (#18)](https://github.com/freefsm-project/freefsm/issues/18).
Passed covers the stated scope. Blocked identifies missing proof. Failed
identifies a contrary observation; an unexplained test failure alone does
not establish a product defect.

**C — closure host candidate:** `closure-suite-002` froze 2,416 files from
`891ab3ab01eb4880e60a6fe7aef2ce356550b460` plus 43 edits, with unchanged
migration SQL. Manifest SHA-256:
`14be30daabdbe0f46fe6a5adc69931c49b12c7deb1c43bd8f84294344f907d77`.
Remote commit `8a3029fadaf63cc0f3ba5e09f4e3cd2d4451306e` matched all
2,280 non-documentation inputs by path, mode and content hash. Native
evidence for C covers the [FreeBSD AC5 rerun](#freebsd-cold-rollback--passed)
and [rendered access on Debian and FreeBSD](authorization.md#rendered-access--2027-01-02).

**Prior evidence:** U, P, A, R, S and H retain their original scope under
[3d8672b](https://github.com/freefsm-project/freefsm/commit/3d8672b8822e5db2b981e177a6b577fcfffab8d5).
The frozen 2,407-file manifest (mode, content and path) has SHA-256
`4f5b7b7ed34b5071e6cf822f0385c52031e6f3827c384dafeaf690e9add65723`.
Every path, mode and content hash matched the commit.
The evidence below updates earlier “pending” statements in the
[qualification plan](qualification.md), [fixtures](fixtures.md) and
[#109 report](../v1-ticket-109-evidence.md) only for the observations listed.
In that earlier series, application binaries stayed identical across the final test changes and
FreeBSD supervisor wait fix. Only revised FreeBSD manager results count.
These are development builds; release provenance remains unverified.

## [#109 — Upgrade, rollback and shutdown](https://github.com/freefsm-project/freefsm/issues/109)

See the [qualification update for 3d8672b](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-8287960569).
[2027-01-02 evidence: #109 remains open for AC8](https://github.com/freefsm-project/freefsm/issues/109#issuecomment-8311333148).

| AC | Status | Observation and evidence | Smallest remaining proof or defect |
|---|---|---|---|
| 1 | Passed | [Installed sources](fixtures.md#installed-sources), U: both fresh and previously upgraded v0.7.0 installations went directly to the candidate. No earlier stable v1 release was listed. Published RC1 passed separately. | None for this inventory. Reaching v0.7.0 from older versions is a prerequisite. |
| 2 | Passed | U, A: independent explicit and startup copies reached 173 entries on both systems. Repeats preserved business links, histories, settings, sequences and bytes. Reviewed access matched across modes and restart on the matching predecessor; the independent primary continuation retained its offline decisions. | None for the exercised sources. Generated revisions are compared by relationship across copies. |
| 3 | Passed | P, U: malformed ledger, insufficient privileges, missing or wrong key and unreviewed mappings stopped progress. Failed recording and TERM at 126 retained 125, with no early worker claim or ordinary admission. | None for these cases. Earlier committed checkpoints survive a failed step. |
| 4 | Passed | U, A, H: archived and hidden records, conversion cycles, Payment allocation, queued Delivery, unknown sender, author and uploader evidence survived. Automatic new grants were confined to protected Administrator. | None for the reviewed fixtures. The separate historical Asset refusal has no upgrade credit. |
| 5 | Passed | R: previous binaries on separate cold destinations recovered original links, balances and Files without candidate changes. Debian also restored the service under systemd. C: [FreeBSD cold rollback](shutdown.md#ac5--passed-cold-rollback) verified the staged disabled rc.d definition, restored configuration and foreground execution. | None for cold rollback. No FreeBSD manager or live registration claim. |
| 6 | Passed | S: all four loaded graceful stops refused intake and exited within the predeclared 30 s application and 35 s manager limits. Interrupted work recovered; acknowledged Files survived. | None for graceful stops. Delivery lease expiry is measured separately. |
| 7 | Passed | S: clean 0, startup exhaustion 124 and forced 130/143 had distinct diagnostics. Loaded foreground SIGKILL left no false success or lock preventing recovery. | None for the measured scenarios. The separate failed Debian paired check remains unexplained; no product defect established. |
| 8 | Blocked | H: unsupported metadata did not bypass recovery. Withholding the dump kept access closed; returning it allowed recovery before a real claim. Native fixture packaging stopped before execution. | On both targets witness descendant fencing, journal rollback, database and File recovery, migration, policy import and Activity replay before access or claims, then a real claim and stable restart. |
| 9 | Passed | A: concurrent grant loss and audit failure rejected Customer creation without effects. [Original-ID lookups](authorization.md#reviewed-authority-evidence--2027-01-01) confirmed one saved control and two unknown outcomes across restart. Prior audit rows survived. H: audit mutations were rejected after upgrade. C: rendered activation, access, receipt and audit checks passed across host HTTP and browser restart. On [Debian and FreeBSD](authorization.md#rendered-access--2027-01-02), rendered activation and access matched HTTP results in both modes. Fresh logins reproduced access after process restart. Both databases rejected audit UPDATE, DELETE and TRUNCATE. | None for the reviewed fixtures. |
| 10 | Passed | U, A, P: original ledger entries, IDs, document numbers, ownership and relationships survived. Unresolved assignments stopped for review. Neither legacy labels nor unknown history supplied grants or actors. | None for the supported fixtures. Decisions apply only to the reviewed copy. |
| 11 | Passed | H, C: configured database, browser and API suite passed, including concurrent revocation, denial and audit failure. Both commands exited 0. A supplies earlier native controls. | None for command execution. Skips below receive no credit; AC8–9 remain separate. |

Independent review of AC8 found that the [unexecuted recovery fixture](qualification.md#ac-8-destructive-restore-prerequisites)
still requires distinct File bytes in staging and at the destination, witnessed
lock release, timeout-safe Activity barriers and proof of recovery ordering.

## [#111 — Canonical model and consumer cutover](https://github.com/freefsm-project/freefsm/issues/111)

See the [qualification update for 3d8672b](https://github.com/freefsm-project/freefsm/issues/111#issuecomment-8287991040).
[2027-01-02 evidence: #111 closed as completed](https://github.com/freefsm-project/freefsm/issues/111#issuecomment-8311333168).

| AC | Status | Observation and evidence | Smallest remaining proof or defect |
|---|---|---|---|
| 1 | Passed | Independent reconciliation found exactly one primary [consumer entry](consumers.md#consumer-index) for each of 173 [batch positions](batches.md). It records authority, retained representations and readers and writers across web, API, sync, workers, reports, exports, history, backup and recovery. | None for the ledger. Removal still requires verified migration and zero remaining legacy readers and writers. |
| 2 | Passed | [Inventory](fixtures.md#installed-sources), U, H: populated prior-product sources retained business identities, numbering, Files, archived and hidden documents, settlement, conversion, Delivery and recorded audit facts. | None for this inventory. No beta data or inferred beta upgrade path was used. |
| 3 | Passed | [Mapping decisions](README.md#contract-decisions), U, H: explicit account and Asset reviews, recorded authors and uploaders, reviewed Subtask identities, Status references, Item facets, paired fields and recorded settlement distinguish known facts from unknown provenance. | None for mapping documentation. Unresolved source values still require individual review. |
| 4 | Passed | U, H: association and identity review, conflicting assignments, cross-company Comment authors and ambiguous Subtasks blocked unsafe adoption. Settlement preserved recorded receipts and unknown attribution. | None for refusal behavior. The earlier rich-v2 source still needs source-specific Asset evidence. |
| 5 | Passed | A: reviewed memberships and protected grants survived restart. [Host checks](authorization.md#reviewed-authority-evidence--2027-01-01) matched navigation across labels and Role renames, rejected incompatible narrowing and compared bearer capabilities. C: the [settlement callers](financial.md#consumer-trace-and-retirement-conditions) no longer rely on `Actor.Role`. Missing or mismatched authority and revoked permissions were denied. | None for these paths. [Historical operations](consumers.md#recorded-scope) are isolated in a Go test fixture that rejects bound requests. |
| 6 | Passed | A, H: password login returned 410. [Field checks](field-api.md#field-cutover-evidence--2027-01-01) covered UUID Subtasks, archive-based closure and Contact invalidation. [Finance](financial.md) separates manual and derived Status. C: a fictional client discarded a verified unsent edit and confirmed an uncertain write by receipt before any further sync. Contact invalidation forced purge, fresh authorization and a filtered snapshot without replay. | None for this simulation. The [native inventory](field-api.md#synthetic-client-inventory--2027-01-01) had no prior clients or pending work. |
| 7 | Passed | H: [settlement controls](consumers.md#settlement-maintenance-window) rolled back five discrepancies before 042 commit and retained three receipts on retry through 043. Pre-044 Void conflicts were refused. C: SIGKILL before recording 044 left 043 durable, with normalized settlement alone authoritative, admission closed and worker claim tables absent. | None for this populated startup interruption. |
| 8 | Passed | P, R, U: interruption at 126 retained 125; retry reached 173. Cold rollback preserved balances and history. C: extending the [host intermediate fixtures](financial.md#fixture-evidence-and-outstanding-proof), reviewed explicit resume and startup restart preserved the ledger without replaying 042, receipt identity, money, links and reviewed workflow evidence. | None for this resume and restart. |
| 9 | Passed | U, [batch ledger](batches.md) and [recorded scope](consumers.md#recorded-scope) distinguish completed checkpoints from retained dependencies and document unresolved mappings, settlement interruption and client reconciliation. | None for recording dispositions. Contraction and release remain blocked; no change to permissions, model or scope. |
| 10 | Passed | A: Customer authorization was rechecked after a lock wait; failed audit rolled back the write. Primary dispatch approval was bound to the reviewed transaction. [Native checks](authorization.md#reviewed-authority-evidence--2027-01-01) verified Customer receipt lookup by original ID and audit retention across restart. C: browser activation, access and audit immutability passed on the host and in both migration modes on [Debian and FreeBSD](authorization.md#rendered-access--2027-01-02). | None for the reviewed fixtures. Retained compatibility consumers still require review before removal. |
| 11 | Passed | U, A, H: independent upgraded copies retained source IDs, links, unknowns and history. Pending authorization conferred no new nonprotected grants. | None for the exercised preservation cases. AC5 covers subsequent access. |
| 12 | Passed | H, C: same configured full runs as #109 AC11, including persisted browser, authenticated API, PostgreSQL failure and concurrency checks. A supplies earlier native controls. | None for command execution. Skips receive no credit. |

## Evidence references

Prior native observations use isolated Debian 13 and FreeBSD 14.5 amd64 guests
with PostgreSQL 16.16. Pairs below are receipt SHA-256 prefixes in that order.
All 63 completed receipt hashes and closeout flags were independently verified.
These cases had clear guards, verified originals and removed
copies; this includes controls and superseded runs. Failed, interrupted and
unlaunched attempts receive no credit.

### U — Upgrades and reviews

* Fresh v0.7.0 (`8176b7eccf51`, `dbd051f2aa80`): both modes twice,
  55 → 173 ledger entries, 148 tables, 823 rows and 56 sequences. Repeats
  matched within each mode; cross-mode comparisons checked generated bindings
  separately. Two conversions and one reversion retained the linked File,
  hidden prior Invoice, next number, 2,500 cents allocated, 7,500 due and
  queued Delivery. This supplies the combined fixture missing from the plan.
* Synthetic v0.5.7 → v0.7.0 → candidate (`5954c905763a`, `0ae6732bf653`):
  53 → 55 → 173 entries after separate Asset reviews. Matching assignments
  migrated. `TestHistoricalPredecessorUpgrade` also passed the distinct
  `primary` refusal before 076. Independent continuations (`e863687eed76`,
  `dd77c1b3fd37`) stopped at 109 committed entries, authenticated offline,
  reviewed four accounts and ordered assignments, checked maintenance audit
  binding and resumed both modes to 173. The [earlier rich-v2 refusal](../v1-ticket-109-evidence.md#populated-native-upgrades-on-the-revised-guardian-build-ac-14-10)
  remains blocked at Asset review on its original build.
* Published RC1 (`1efc93f8edaf`, `e74dbb6b16b2`): 170 → 173, repeated
  explicit and startup comparisons, linked Customer File and candidate
  writes retained after restart.

### P — Preflight and interruption

24 completed cases: six conditions × two modes × two platforms. Missing
ledger uniqueness, missing CREATE privilege and missing or incorrect keys
each preserved 168 entries. Failed recording and TERM retained 169 entries;
retry reached 173. At the interruption barrier explicit migration exited 1
and startup exited 0. Startup receipts `6d75df8bb539`, `deb19a6d40fd`
showed no early claim and successful worker probes after recovery.

### A — Authenticated access

* Matching predecessor (`5ad1bfefc8b8`, `5530bcd524ab`): four account
  decisions, disabled denial, forced change, fresh logins, two exact File
  downloads and two uploader denials across modes and restart. Native web
  observations used HTTP forms. Fresh pairings (`acde98f850e7`, `32d600ff97df`)
  returned 404 for Invoice Files without a Job. Populated pairings
  (`afa9739b9021`, `e4438ec61245`) synced all 27 Jobs and downloaded both
  linked Files; limited accounts received 403 on Jobs/sync and 404 on detail.
  Across restart every prior audit row matched in full; the only additions
  were six events for two fresh pairings per mode.
* Customer POST (`f7a0cf9f3468`, `71edc4915127`): audit failure 409,
  concurrent revocation 403, neither with effect or success audit. In both
  modes, lookups by original operation ID before and after restart returned
  two unknown outcomes with zero effect ID and one saved control (303)
  matching the single Customer, audit and receipt.

### R — Cold rollback

Fresh v0.7.0 (`0713d5ea7610`, `ad3c4bf8dd37`), matching predecessor
(`c765fd7cd11f`, `dc9bbb859bd1`) and RC1 (U) used independent third
destinations. Old login and File downloads succeeded. Debian systemd
(`05d6e04c7ce6`) stopped candidate and previous service in 317 and 465 ms
respectively. FreeBSD used foreground execution. No down migration,
mixed-version operation, zero downtime or encrypted product restore claim.

#### FreeBSD clone — excluded

In `freebsd-matching-rollback-002`, the guard stopped cloning before boot
(`full10` 1.26, threshold 1). No VM started and no rollback ran. Independent
checks found locks and ports idle. Later independent verification of the
sources and clone leaves the original closeout `false` unchanged. The
checkpoint remains quarantined read-only.
Receipt SHA-256:
`d6a9528f35835387b9fed0ff183daf38ed7fbff08ce0c72ac7f3a612aec3662b`.

#### FreeBSD cold rollback — passed

Both attempts used C’s ordinary FreeBSD amd64 development build (embedded
`891ab3ab01eb4880e60a6fe7aef2ce356550b460` plus edits), SHA-256
`3b38b0969397d765a2bfd1738f957d2beea84deecf07b8c6de06386a6718a381`.
Fresh `freebsd-matching-rollback-003` passed independent verification on
FreeBSD 14.5 with PostgreSQL 16.16. See [AC5 observations](shutdown.md#ac5--passed-cold-rollback).

* Configuration SHA-256: `96c65a5ff76ca08603aade0eec2a11ef2bedc270bcc3079d681b71141db42771`.
* Receipt SHA-256: `c65a7ffac602e378191fe9ce7db573d696a38a05233dcfb9cfb88a042035ce96`.

### S — Shutdown

See the [shutdown measurements](shutdown.md). The
[predeclared limits](qualification.md#native-acceptance-gates) include
diagnostics. A blocked Customer write, partial upload, Delivery awaiting
SMTP response and claimed export overlapped. Foreground TERM to exit took
at most 1.145 / 0.706 s (`1a8f8eaef3fb`, `cb35495918d4`). From manager
request, application exit took at most 1.300 / 1.384 s and manager return
1.376 / 1.439 s (`cb97d643e525`, `65ac84472e35`). Application and manager
exited 0; FreeBSD supervisor separately exited 1. Templates used disposable
accounts and private diagnostics. Restart retained two Files, removed the
partial upload, completed the export and retried Delivery after natural
lease expiry without SMTP acceptance.

Startup-only deadlines (`67aefe291e62`, `f226fe5b9d8e`) produced 124.
With revised FreeBSD `pwait -r`, the child exited within 29.802 s of the
conservative TERM bracket; manager return took 30.558 s from request.
Second INT/TERM produced 130/143 in both foreground cases and under systemd.
The FreeBSD observer could not safely target the managed process generation
for second signals. No loaded deadline or loaded second signal was exercised.
Loaded foreground SIGKILL (`713d20a6d834`, `2b549b5bd91f`) had no clean
diagnostic; refusal was sampled after exit and recovery completed on restart.
Debian receipt `13590f83cfa5` failed a combined exit/diagnostic assertion
after paired activation. A later instrumented pass did not explain it.

### H — Shared host run

Fedora 45, Go 1.27.5, disposable PostgreSQL 18.3. `make lint` then unchanged
`make test` each exited 0. `FREEFSM_TEST_DATABASE_URL` explicitly selected
the restricted application owner; `FREEFSM_INSTALLATION_TEST_ADMIN_URL` and
`FREEFSM_BACKUP_TEST_ADMIN_URL` supplied fixture administration. Race,
`BROWSER_TESTS`, `ACCESSIBILITY_TESTS` and `FREEFSM_OFFLINE_KEY_TESTS` enabled.
2,262 roots and 5,972 subtests passed, zero failures, 25 packages passed,
49 without tests. Sanitized event SHA-256
`d8285cbaa2e6cb6243c02473c2133833434387e5bcb8faab2a7a3cec1021c6cc`.

* Preservation: `TestHistoricalPaymentAndDeliveryMigrationModes`,
  `TestCommercialArchiveInstalledUpgradePreservesHistoryAndGrants`,
  `TestCommentOwnershipRefusalAcrossRestarts`, `TestSettlementMigration042Integration`,
  `TestStatusflowMigration044MapsHistoricalReferencesAndConstraintsIntegration`
  and `TestReviewedWorkflowMigrationModes`.
* Access: `TestRolesAndDirectoryPersistedBrowser`, `TestPairingPersistedBrowser`,
  `TestProtectedAuditFailureAndCommitTimeAuthorityHTTP`, `TestAssignedContactUpgradeContinuity`
  (simulated old anchors), `TestAssignedContactMembership`, `TestSubtaskPersistedBrowser`,
  `TestSubtaskOfflineReferenceHarness`, `TestSubtaskAPIRevisionReceiptsAndScopeLossHTTP`,
  `TestInvoiceAssetSourceDriftHTTP` and `TestItemUpgradePreservesIdentitiesSnapshotsAndRejectsInvalidLegacy`.
* Recovery: `TestUnsupportedExecutableRecoversInterruptedRestoreBeforeMigration`
  checked journal retention and closed access with missing recovery material,
  then the destination marker, migration 127 and policy import inside a real
  claim. `TestRestoreActivitySIGKILLReplay` passed separately.

### C — Guarded closure host run

`closure-suite-002` passed independent verification and clean teardown.
`make lint` and unchanged `make test` (`go test -v -race ./...`) both exited
0 with the database roles and test switches listed in H, `GOFLAGS='-count=1 -timeout=0'`.
2,268 roots and 5,975 subtests passed, zero failures, 25 packages passed,
49 without tests. Sanitized event SHA-256:
`fccd7ab43d82ceec05b0dd234a3f6ca67908dc4e9a5f97342775b38a90eaab66`.

* `TestSettlementRequiresBoundActor` (missing and mismatch) and
  `TestDirectSettlementRechecksRevokedFacetsAndRefund` checked direct authority.
* `TestAssignedContactMembership` and `TestAssignedContactUpgradePendingReferenceHTTP`
  covered membership and simulated client recovery. The stale cursor returned
  409; the fresh bearer restored only authorized Contacts. One submission total.
* `TestStartupInterruptedSettlementCutover` and its `restart` subtest verified
  the 044 rollback and resume. One 12,500-cent receipt retained its 10,000-cent
  allocation, 2,500-cent credit and unknown actor and entry time. The Invoice
  remained paid with separate reviewed manual Status `invoice:sent`.
* `TestReviewedAuthorizationCutoverRestartBrowser` checked activation, disabled
  login denial, granted access, one Customer effect and the original receipt.
  Audit UPDATE, DELETE and TRUNCATE were rejected. The host restarted the HTTP
  stack and browser against the upgraded schema. This host test covered no
  native service restart.

**Excluded prerequisite:** A separate, isolated host Chromium sandbox preflight
(loopback only, no guest) exited 1. No diagnostic category matched, so the failing
stage is unknown. Locks and ports were verified idle afterward. No native browser
run took place, and the preflight earned no acceptance credit.

**Excluded attempts:** `closure-web-001` passed lint but failed targeted race
testing at the first browser invocation (exit 1). `closure-browser-002` passed
the revised browser test alone. `closure-suite-001` passed lint but failed two
roots: SQLSTATE `40P01` during initialization inspection before 053 (other
transaction unidentified), and a pinned historical PDF producer missing a
current fixture symbol. Both failed runs had verified closeout and read-only
failure records. C isolated the 053 fixture database and separated the
historical PDF overlay from the current harness.

**13 identical root skips in H and C:** `TestStartupRejectsUnsupportedServerBeforeBootstrap`,
`TestAuthorizationRestartProbe`, `TestEmailDurabilityRejection`,
`TestBackupCrashChild`, `TestNativeRebootFixture`, `TestExactSourceHistoryInitializer`,
`TestAssetIdentityRestartProbe`, `TestProtectedAuditWorkerProcess`,
`TestBackupBrowserNginxScale`, `TestCustomerExportWorkerProcess`,
`TestTransferRestartProbe`, `TestNotesReceiptRestartProbe`, `TestEngineReleaseChild`.
