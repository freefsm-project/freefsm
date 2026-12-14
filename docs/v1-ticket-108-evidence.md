# #108 — configuration and encryption-key lifecycle

**2026-12-11 — #108 OPEN.** Candidate B alone failed the full host gate. **B plus the separate test-only lease fix passed `make lint` and the full `make test` gate.** No product or native changes were made for the combined run. Independent review cleared the targeted native configuration and lifecycle checks on both targets. [Issue #108](https://github.com/freefsm-project/freefsm/issues/108) is plan slice 90/96. Its normative [parent #18](https://github.com/freefsm-project/freefsm/issues/18) IDs are OPS-02, ACC-03, CFG-01, CFG-03, BAK-02 and TEST-05. Dependencies [#26](https://github.com/freefsm-project/freefsm/issues/26) and [#107](https://github.com/freefsm-project/freefsm/issues/107#issuecomment-7565541040) are closed. **[#94](https://github.com/freefsm-project/freefsm/issues/94) remains OPEN** for separate restore/session/mail qualification.

## Baseline and scope

Inherited results below refer only to the [published #107 qualification report][report] and [failure/skip ledger][ledger], verified against [their checksums][sums]. [Final publication evidence](https://github.com/freefsm-project/freefsm/issues/107#issuecomment-7565525741) supersedes the report's pre-publication status. The annotated tag `v1.0.0-rc.1` (`b80433d0e2f2f1ba41a636548394afcc9aa166eb`) identifies commit `e25e34cd7bda74d2264269419744f260dee2e85d`, also the source inspected before #108 edits. Published binaries ran on Debian 13/systemd and FreeBSD 14.5-RELEASE/rc.d, both amd64 with PostgreSQL server and tools 16.15. The PG18 host suite was separate source evidence.

| #108 AC | Inherited #107 evidence or pre-edit source observation | Scoped #108 result and limits |
|---|---|---|
| 1 — Configuration | Both native parsers exercised unreadable-file and unsupported-tool failures. | B native services demonstrated environment-over-file precedence, pretraffic refusal, actionable remediation and recovery. Host CLI tests covered 25 failure cases. |
| 2 — Write-only settings | Pre-edit mail settings exposed a presence flag, but generated Ent JSON/string diagnostics included SMTP storage bytes. | Ent and HTTP checks verified redaction, exact credential retention on blank/omitted saves and nondisclosure in responses, logs and audit, including SMTP rejection. |
| 3 — Rotation | Pre-edit save resealed one row without verifying all retained values before retirement. | Both native singleton restores retained the exact row/value and restarted with the new key alone after rotation. Separate two-row rotations passed on each OS; no native multirow archive was restored. |
| 4 — Key failures | Preflight opened recognized envelopes; archive inventory omitted nonempty unrecognized formats. | Native wrong-key restore left the destination unchanged; unrelated key denied after rotation. Host tests exercised original-key preflight, invalid inventories and sanitized failures. |
| 5 — Legacy migration | Pre-edit startup warned and continued on unrecognized nonempty SMTP values. | Focused PG and CLI tests covered reviewed legacy migration, concurrent insert recheck, restart and rejection of ambiguous ciphertext or provenance inputs. |
| 6 — Session and bootstrap | #107 verified setup stayed closed after rotation and controlled same-session, changed-secret and fresh-session restart cases. | B rejected shipped sample secrets. Session authentication and setup-closure outcomes remain inherited; the two guest configuration runs did not repeat those scenarios. |
| 7 — Restore authority | #107 same-schema reinstall preserved config/files; it was not an archive restore. | Cross-role restore, compatible-key success, wrong-key destination preservation and rollback exercised the boundary: encrypted SMTP settings come from the archive; DB connection credentials, storage roots and external keys remain destination-controlled. |
| 8 — Native targets | #107 bounded startup/idle traces found no external attempts; see limits below. | Debian/systemd and FreeBSD/rc.d passed changed configuration and key lifecycle paths on PG16.16. Independent review cleared. No new egress trace or published-release qualification. |
| 9 — Authorization/audit | #107 zero-grant denials concerned Customer/Job, not mail settings. | Real HTTP/PG tests covered independent grants, authority rechecked after waiting, one winning concurrent settings save and atomic failure. |
| 10 — Preservation | #107 reinstall preserved 146 tables and File 1, without proving all historical migrations. | Mail/map upgrade tests preserved recorded facts; concurrent-insert checks and native singleton exact-row/value comparisons support credential preservation. No all-version migration claim. |
| 11 — Required runs | #107 host race and native gates belong to the prerelease commit. | A test was interrupted. B alone passed lint but failed one browser test. B plus the test-only fix passed lint and the full disposable-DB suite; ten root skips remain recorded. |

## Retained failures and limits

The [ledger][ledger] names all ten skipped host roots and their reasons, the 50 no-test-file package skips, the separate Linux PG15 negative, and every failed window. The initial 180-minute host timeout, FreeBSD strict trace classifier exit 1, A retry shutdown check, B5 unknown receipt and v6 B7 redirect failure remain recorded. v7 B7R reconciled the committed upload without replay; B8 was a separate successful reinstall. Neither target's startup plus 80-second idle trace proves unlimited absence of egress. FreeBSD's `0600` file remained service-owner writable; external IPv6 ingress, all historical-version migrations, #112 scale and the complete release/browser matrix were not established.

## #108 run record

**Host configuration checks (AC1, AC11):** `go vet ./internal/config ./cmd/freefsm` passed, as did the configuration race tests. The following command passed all 25 CLI subprocess cases with zero skips (result prefix `/home/adam/.cache/t108.xN5g1w/run`):

```sh
go test -v -race -count=1 -run '^TestConfigurationFailsBeforeStartup$' ./cmd/freefsm
```

These checks used neither a database nor native fixtures. Intermediate symlink-hop and service-group checks were subsequently fixed. Latest startup review cleared the follow-up findings on effective-group validation and binding the listener before workers start, including negative and positive worker-claim controls on real PostgreSQL.

**Initial focused Ent and HTTP tests (AC2, AC9, AC11): 3 root tests passed, 0 failed, 0 skipped.** The HTTP tests used a dedicated PostgreSQL 18.6 fixture. Result prefix: `/home/adam/.cache/t108-ent-http.Sh0yo1/run`.

| Root test | Result |
|---|---|
| `TestCompanySettingsRedactsSMTPPassword` | Passed for both legacy and encrypted stored values. |
| `TestMailSettingsSecretsAndAtomicFailuresHTTP` | Passed the mail-settings secret and atomic-failure HTTP checks. |
| `TestProviderFailureCannotDiscloseStoredCredentialHTTP` | Passed the provider-failure HTTP nondisclosure check. |

**Initial AC2 limits:** Independent review found that the initial tests did not cover value-format diagnostics or establish that the provider-failure test reached the SMTP transport.

**AC2 after repair: 3 root tests passed, 0 failed, 0 skipped.** Exact command:

```sh
/home/adam/.cache/t108-ent-http.Sh0yo1/run go test -count=1 -v ./internal/ent ./internal/handlers -run '^(TestCompanySettingsRedactsSMTPPassword|TestMailSettingsSecretsAndAtomicFailuresHTTP|TestProviderFailureCannotDiscloseStoredCredentialHTTP)$'
```

The rerun covered legacy and encrypted values formatted as both values and pointers with `%v`, `%+v` and `%#v`. Both blank and omitted password submissions retained the exact credential. The SMTP test observed `EHLO` and `MAIL FROM`, with a `550` rejection at `MAIL FROM`; response, log and audit checks verified nondisclosure. Independent re-review resolved all AC2 findings.

**Migration (AC3–5, AC10–11):** On `focus-b`, 4 roots passed, 0 skipped:

```sh
go test -race -count=1 -v -p 1 ./internal/database ./cmd/freefsm -run 'TestCredentialMigrationRechecksConcurrentInsert|TestReviewedCredentialLifecycleCLI|TestInstallationStoredCredentialKeyPreflight|TestMailMapUpgradePreservesRecordedFacts'
```

Subsequent CLI review found gaps handling an empty flag, prefix lookalikes and a named FIFO. After repair, 5 focused race-enabled PostgreSQL tests passed, 0 skipped. Coverage included the Linux FIFO case, an exact v0.7 leading-space lookalike, and rejection of plausible or unknown ciphertext and an explicitly empty flag. CLI re-review found no remaining code blockers.

**HTTP authorization and concurrency (AC5, AC9, AC11):** 4 roots passed, 0 skipped:

```sh
/home/adam/.cache/t108-ent-http.Sh0yo1/run go test -race -count=1 -v -p=1 ./internal/handlers -run '^(TestIntegrationSettingsIndependentAuthorityHTTP|TestLegacyProviderPreflightIsReadOnlyAndSecretFreeHTTP|TestIntegrationSaveRechecksWaitingAuthorityHTTP|TestConcurrentIntegrationSavesHaveOneReviewedWinnerHTTP)$'
```

A subsequent `TestIntegrationsPersistedBrowser` attempt exited 1 at build time while backup source was under edit (`credentialField` undefined; `readData`/`validatePayload` signature mismatches). The browser did not run on that attempt. Its retry passed with no skips.

**Archive and restore (AC3, AC4, AC7, AC11):** The archive agent reported focused `go test -race -p=1 -count=1` selections across `./internal/backup`, `./internal/templates` and `./internal/handlers`: 11 distinct roots passed, zero skipped. `go vet ./internal/backup` passed. The initial handler invocation exited 1 during vet while resolving the `log` import; its HTTP tests did not run. The repaired rerun exited 0.

| Coverage | Passing roots |
|---|---|
| Key preflight, staged inventory and cross-role restore | `TestRestorePreflightRequiresOriginalProviderKeys`, `TestStagedCredentialInventory` (8 cases), `TestRestoreRechecksReviewedFileBytes`, `TestEncryptedCrossRoleRestoreAndRecovery`, `TestCOPYStreamsRowsLargerThanBuffer` |
| Failure categories and secret-free remediation | `TestInternalFailureProducersCarryCategories`, `TestSanitizedDiagnosticsRetainActionableCauses`, `TestAsyncFailuresAreActionableAndSanitized` |
| HTTP and browser paths | `TestBackupHTTPRoundTrip` (6 cases), `TestBackupBrowserWorkflow`, `TestBackupBrowserNginxScale` |

The nginx browser run used `FREEFSM_BACKUP_BROWSER_SCALE=1 FREEFSM_BACKUP_BROWSER_BYTES=1048576` and transferred 1,907,846 bytes each way. The ≥1 GB scale target was false; this supports the transfer path only.

**Archive review corrections:** Import now verifies the applied stream and destination files before commit, rejects explicit null inventory, and checks older omitted inventories against the authenticated dump. One intermediate build exited 1 before testing (stale `apply` signature). A seven-root regression then passed; final selections including crash/rollback and nginx passed 10 roots and 11 subtests, zero skips or failures. The nginx retry transferred 1,909,382 bytes each way (1 MiB logical; scale target false); restored login succeeded, mail stayed disabled, test email returned 503. Backup vet and diff checks passed. Exact commands and outcomes: `/tmp/opencode/freefsm108.jDr37e/archive-focused.md`.

**Candidate B memory bound:** Independent re-review cleared the archive corrections. The scratch B patch limited each decoded encrypted envelope to 32 MiB at archive capture/review; this does not limit live credential storage or total archive size. Focused race tests passed 13 roots and 10 subtests, zero failures or skips; backup/credentials vet passed. A separate Linux staged-validator probe measured 129,156 KiB peak RSS for a valid 32 MiB envelope requiring key fallback and 107,384 KiB for rejecting oversized input in a sparse 1 GiB SQL file. These are validator-only measurements, not whole-service, native or HTTP scale evidence. Exact commands and patch identity: `/tmp/opencode/freefsm108.jDr37e/archive-memory-B-results.md`.

**Native provisioning (AC8):** Standalone Debian 13 and FreeBSD 14.5 copies were checksummed. The host load guard initially deferred both boots.

| Target | Provisioning outcome |
|---|---|
| Debian 13 | Booted after the guard deferral. Setup exited 1 before PostgreSQL 16 verification. At the time budget, shutdown required a hard stop after 90 seconds; full closeout was verified. |
| FreeBSD 14.5 | First launch failed because of the firmware path. The second launch booted. |

**Candidate B native execution (AC3, AC4, AC7, AC8):** Development cross-builds ran on Debian and FreeBSD, both with PostgreSQL 16.16. On each supported singleton fixture, the wrong key was rejected with the destination unchanged; compatible restore retained the exact credential value and row. Rotation required no re-entry; restart with the new key alone succeeded and an unrelated key was denied. A separate synthetic two-row rotation passed on each OS. All four shutdowns were verified. These runs establish neither a native multirow archive restore nor exact-release or native-build qualification.

Earlier attempts retain their outcomes: registration/403, duplicate SSH pin, denial of a role rename with an active session, and a protected backup page displaying the synthetic secondary company's name. The mismatch was reconciled separately by read-only inspection; no archive operation ran on that multirow fixture. The four passing cases and exact driver, runner and closeout identities are indexed in `/home/adam/.cache/freefsm-108-native-oUwyq22k/evidence/candidate-B-native-summary.json`.

**Candidate B native configuration (AC1, AC8):** Both services refused traffic with actionable, secret-free remediation for `0644` or `0660`, shipped session/setup/DB placeholders, config inside uploads, and an alias into managed state. Debian also rejected `0640` with the wrong group. With the environment override, login returned HTTP 200 on port 3128 and 3108 was closed; removing it produced HTTP 200 on 3108 with 3128 closed. An occupied port produced no false readiness. Debian recovered with `0640` and effective GID 988; FreeBSD recovered with `0600`. Both configurations were restored and services stopped cleanly. These two runs do not repeat #107 bootstrap/session or bounded egress checks.

In the same evidence directory, `candidate-B-config-summary.json` SHA-256 is `c64b3cd83e2bbe0f5d4d9e27cdab9d62ef5d47ddbda8ad882ae580c8f4f27c23`; `candidate-B-native-evidence.sha256` is `91d99fb3707d4c6f086a7f6404a744404386888deead149ace0ecfaada6760cf` (22 entries verified). Independent native lifecycle review cleared.

## Candidate identity and full checks (AC11)

The source snapshots predate this final evidence-only update. Operational documentation has not changed since qualification. Development artifact SHA-256 values from `dev-A/SHA256SUMS` and `dev-B/SHA256SUMS`:

| Candidate | Builder input tar | Linux amd64 | FreeBSD amd64 |
|---|---|---|---|
| A, before archive memory bounds | `a75a0dd714f89eaaa5923d08d9908fd304778ca8f805b21e0e5386486cc36b87` | `f1a2de3009ddaac134ed3d50cf71caacd5fc6fcbd4ddcb1b5247896330e46fc7` | `4674ab97a0e870096afdb29f9759bee3d8e1c03a316b182fdc48f0dd0585911d` |
| B, incoming source | `ff80c9e8be7d43aec828494955bd7a846a9e63ffadc1c8339b91fa01897578fa` | `857f8ac0f8a6dfa6dea906e8a05bcdbda0df76ea86387647aa710d3571bd0e06` | `82e6264c3d63a71a8abdcd57dc478c25a43b81ea22a61e8830420a4d70a6c38f` |

B's live staged tar SHA-256 is `67b9b4034cc2c4b061deb6d392013afa790084ab20c758932aaf1f1637b5b89c`. The incoming and staged tars differ only in `0600` versus `0644` modes: executable bits, all 2,232 paths and contents match (content manifest `51581dc8541274d30cbe1ebd1db0e910e82615ede06aac87d1a6db21482e6ef3`). The published #107 checksums are separate: Linux `782da23cccb1ff9d1c276b5c2569c077a3cd6e195ee22e173a7949b32494c8c6`, FreeBSD `b52f20129968ea9b5e72d0259d0d61abf9ec778144b141bd1bb7746780ee4ad2`.

- **A:** `GOFLAGS=-p=2 make lint` exited 0. The superseded `make test` was intentionally interrupted (exit 2). Five packages passed, three had no tests; 158 roots and 1,377 subtests passed. Three roots skipped: `TestStartupRejectsUnsupportedServerBeforeBootstrap`, `TestAuthorizationRestartProbe`, `TestBackupCrashChild`. No terminal test failures; `internal/backup:TestStagedRestoreCannotOverwriteFailedRecovery` had started without a terminal result. Sanitized records: `/home/adam/.cache/t108.xN5g1w/artifacts/checks.ZoZ3NT/{test-summary.txt,interruption.txt}`.
- **B, first full run:** `make lint` exited 0; `make test` exited 2. Pass/fail/skip: **roots 1,975/1/10; subtests 5,383/0/0; packages 20/1/49**. The only failing root was `internal/handlers:TestLeaseBillingRetryReplacementBrowser`. The 49 skipped packages had no test files; they are not skipped tests. Sanitized result: `/home/adam/.cache/t108-final-B.wsUVMG/artifacts/checks.R0lP5I/test-summary.txt`.

**Focused reproduction:** Five B runs of `go test -race -p=1 -count=1 -json -run '^TestLeaseBillingRetryReplacementBrowser$' ./internal/handlers` produced 3 failures, 2 passes and 0 skips. The first run on an unmodified export of parent `e25e34c` failed at the same `lease-billing.cjs:36` assertion: after the test deliberately dropped the HTTP 303 retry response, the Retry button did not detach within 30 seconds. None of the 41 staged paths changed the lease test, lease handlers, period template, client reconciliation JavaScript or save-action handler. Sanitized commands and outcomes: `/home/adam/.cache/t108-final-B.wsUVMG/artifacts/lease-browser-focused.txt`.

**Confirmed test cause:** Playwright tore down the Chromium request interceptor as the status request started; the server committed the action exactly once. Delaying or removing early teardown passed 10/10 runs; restoring early teardown failed on the first run. The final test-only fix passed 12/12 focused runs with zero skips and cleared independent review.

**Combined gate, 2026-12-11:** Separate staged test-only diff SHA-256: `0de44ae3926bd12aa1c0671cbfc6b2f82663c1d9de15d373eedf071bb39c3028`; combined tested diff: `e283902fa4cb3e5454697d5944332e88fea98ec3ee8d66e73f08ac0beb307946`. `make lint` and `GOFLAGS='-p=1 -count=1 -timeout=300m -json' make test` both exited 0. `FREEFSM_TEST_DATABASE_URL` was explicitly set to disposable PostgreSQL 18.6; `BROWSER_TESTS`, `ACCESSIBILITY_TESTS` and `FREEFSM_OFFLINE_KEY_TESTS` were each `1`. Roots: 1,976 passed, 0 failed, 10 skipped. Subtests: 5,383 passed, 0 failed or skipped. Packages: 21 passed, 49 had no test files. Artifacts: `/home/adam/.cache/t108-combined.in4xPA/artifacts/checks.AZHs8G`.

Commands from `/tmp/opencode/freefsm108.jDr37e/run-final-checks.sh`, with output redirections omitted. The wrapper supplied the disposable PostgreSQL endpoint; the test command explicitly required and set it:

```sh
root=/home/adam/.cache/t108-final-B.wsUVMG
"$root/run" env GOFLAGS=-p=2 make lint
"$root/run" sh -c '
  unset FREEFSM_BACKUP_BROWSER_SCALE FREEFSM_BACKUP_TEST_GB FREEFSM_BACKUP_BROWSER_BYTES
  export BROWSER_TESTS=1 ACCESSIBILITY_TESTS=1 FREEFSM_OFFLINE_KEY_TESTS=1
  FREEFSM_TEST_DATABASE_URL="${FREEFSM_TEST_DATABASE_URL:?missing disposable database}" \
    GOFLAGS="-p=1 -count=1 -timeout=300m -json" make test
'
```

The ten B skipped roots match the names in the [published #107 skip ledger][ledger]. Reasons by root:

| B skipped root(s) | Reason |
|---|---|
| `TestStartupRejectsUnsupportedServerBeforeBootstrap` | Requires a disposable pre-16 PostgreSQL server. #107's separate PG15 result is historical, not a B pass. |
| `TestBackupBrowserNginxScale` | Opt-in scale flags were unset. |
| `TestAuthorizationRestartProbe`, `TestAssetIdentityRestartProbe`, `TestTransferRestartProbe`, `TestNotesReceiptRestartProbe` | Subprocess restart probes invoked by parent tests. |
| `TestBackupCrashChild`, `TestProtectedAuditWorkerProcess`, `TestCustomerExportWorkerProcess` | Subprocess crash/restart worker helpers. |
| `TestExactSourceHistoryInitializer` | Subprocess fixture initialized by the source-history parent test. |

[report]: https://github.com/freefsm-project/freefsm/releases/download/v1.0.0-rc.1/QUALIFICATION-REPORT.md
[ledger]: https://github.com/freefsm-project/freefsm/releases/download/v1.0.0-rc.1/FAILURE-SKIP-LEDGER.md
[sums]: https://github.com/freefsm-project/freefsm/releases/download/v1.0.0-rc.1/SHA256SUMS-QUALIFICATION
