# #107 — native installation verification evidence

## Current disposition — 2026-12-07 composed candidate

**#107 remains OPEN; release acceptance remains BLOCKED.** Current native
configuration checks all passed on both targets per final audits, as supporting
development evidence. A newer FreeBSD bounded startup/80-second idle trace and
cleanup passed, independently corroborated by the completed raw-evidence audit
with no blockers.
Earlier failed traces remain failed. The [intended release support matrix](../deploy/README.md#intended-release-support-matrix)
is now finalized; actual published-release qualification remains pending.
`v1.0.0-rc.1` is proposed only, neither tagged nor published, with no immutable
release artifact.

This section supersedes pending/current-status statements in all historical
sections below, without relabeling their failures, skips or source identities.
Results here transcribe the supplied reports; this documentation task started
no runtime and made no Git/index mutation.

### Composition and evidence identity

- Candidate: `/home/adam/repos/freefsm/.worktrees/v1-spec-18/candidate-107-97-20261205`.
  HEAD `ee575013b3cc7fd4e918472ba1bc0c55c19433f5` plus MERGE_HEAD
  `f88f58e6e2dde43c8a7f1ae4c7de5226c54c2d7c` remains an **uncommitted merge**.
  #97 is closed and integrated in this composed source; #94 remains open.
- The original `ticket-107-native-verification` worktree and its staged work
  are preserved. Its index SHA256 is
  `fbd5484411818d7bd08c08eb21deaabdd0cde08efdf41b8581a77bce495702ac`;
  original staged/unstaged patches were unchanged by the parser corrections.
- Latest frozen source fingerprint:
  `acb4b73c199f99670dbbb37bc808979d04181e3f6e82ed7a5be142519c9fc1f2`,
  **2,222 files before subsequent documentation edits**. Host and both native source
  comparisons matched that freeze. This ledger update, including the newer trace
  report, and the support declaration/current-status updates to `deploy/README.md`,
  `README.md` and `docs/native-installation-acceptance.md` are documentation-only
  drift in four documents from those 2,222 frozen files, not a new qualified source
  fingerprint. No live ledger was copied into the trace guest.
- The earlier full host suite qualified fingerprint
  `204f8f9b3747a7e8463740d8f6385a049801b82858c067a6feec5a50d87f3395`
  (2,219 files). Subsequent parser/deployment/tests changed source.
  **No full-suite run against the latest fingerprint is claimed.**

Report roots used below:

- `$C`: `/home/adam/.cache/freefsm-107-composition-20261205`.
- `$N`: `/home/adam/.cache/freefsm-issue107-composed-20261206T010445Z`.

### Host qualification and subsequent corrections

`$N/host-results/full-quality-20261206T012600.116544Z/SUMMARY.md`
records the earlier fingerprint's results:

| Gate | Root pass/fail/skip | Subtest pass/fail/skip |
|---|---|---|
| Focused seam/export/discovery race and browsers | 70 / 0 / 0 | 144 / 0 / 0 |
| Full disposable-PG18 race suite | 1,948 / 0 / 10 | 5,294 / 0 / 0 |
| Corrected separate genuine PG15 negative | 1 / 0 / 0 | 0 / 0 / 0 |

Full-suite packages: 20 passed, 0 failed, 50 no-test-file skips; 7,242 named
passes. Lint passed; unchanged build/generation gates were retained. All stage
source comparisons matched. The ten root skips retain the exact names in
“Ten root skips retained as skips” below: one unsupported-server entry, eight
helper entries and the unselected backup scale test. Helpers are not independent
passes and #112 scale coverage is not claimed.

The initial PG15 companion changed only the administrator URL, leaving the
version probe on PG18; it **skipped**, despite exit 0. The corrected companion
set both URLs and passed separately at
`$N/host-results/full-quality-20261206T041959.653858Z/pg15-negative/`.
The initial skip and earlier failed composed qualification remain retained.

The user-approved common application parser replaces Linux EnvironmentFile
parsing with explicit `-config /etc/freefsm.conf`, matching FreeBSD's application
parser. Migration is deliberate and reviewed, not automatic byte-equivalence:
capture old effective values privately, reconcile overrides and environment,
review decoded values and exact inputs, then explicitly activate. Linux live
config is root:selected-service-group **0640**, readable but not writable by the
service. See [the migration procedure](../deploy/linux-config-migration.md).
Higher-priority shadowing units are rejected before mutation; lower-priority
units remain preserved and fingerprint-covered.

`$C/shared-parser/RESULT.md` records build, lint, generation check and focused
race passes: deploy 10 roots/26 subtests, config 11/54, entrypoint 1/15, with no
failures/skips. `$C/shadow-unit-fix/RESULT.md` records the final correction's
deploy race **12 roots/50 subtests**, no failures/skips, plus build, lint,
generation check and shell syntax passes. Generation caused no source drift.
These bounded checks and the following native qualification support the latest
freeze; they do not extend the earlier full-suite identity.

### Current native configuration qualification

Authoritative current reports:

- `$N/native-results/linux-1796584861436314046/RECOVERY-AND-ACCEPTANCE-RESULT.md`.
- `$N/native-results/freebsd-1796588871178766412/RESULT.md`.

Both record current native lint, module verification, source/artifact checks
and actual service-context qualification. FreeBSD reused its verified native
artifact under the reviewed unchanged non-test Go/module condition; this is
**not a new compilation claim**.

| Target | Installed native development artifact SHA256 |
|---|---|
| Linux | `f875e5269f87354f0be6981a7b6443fc21b0c5900703f540f9e6b46b4ffa3d7d` |
| FreeBSD | `4b9c65bd6b8e1f099b5fda48b5f4334c994019403f1c5a922b4dad8a716d88e8` |

Both passed five parser cases (double-dollar, single-dollar, quoted hash, quoted
space, inline comment), actual unpinned configuration/environment checks, and
persistent environment-over-file precedence across restart and native reboot.
Linux independently reviewed migration inputs were revalidated before install;
effective UID995/GID987 and absence of EnvironmentFile were checked after reload.
Config was 0640 root:freefsm107, service-readable/not-writable. FreeBSD retained
0600 freefsm107:freefsm107, **readable and writable by its service owner**.
Both are supported restricted configurations; service read-not-write is a Linux
observation only. Install/reinstall preserved the applicable config
bytes/metadata; reboot preserved metadata and temporary overrides were restored.

Both passed actual unprivileged explicit/implicit unreadable-file startup and
recovery controls, with secret-free actionable diagnostics. Readable shared
config reached recovery CLI denial without changing users/recovery audit state.
Both passed **unpinned** two-key startup, authenticated blank-password save,
new-only startup and credential use. Independent exported AES-GCM checks prove
the exact secret retained, changed ciphertext, new-key decryption and old-key
failure. Missing required-key startup failed before listening; new-only config
was restored. Expected mail transport failure is not SMTP delivery acceptance.

Linux's report's pending FreeBSD continuation is superseded by the completed
FreeBSD report. Linux recovery environment/cache/GOENV, pgpass and HTTP fixture
failures remain recorded, as do FreeBSD enrollment/NUL-probe/export corrections.
The Linux generic closeout helper's inaccurate “no installation” wording is
explicitly corrected by its `evidence/acceptance-closeout.json`.

**Earlier FreeBSD trace observation FAILED:** the reviewed five-second lifecycle-only
attempt failed HTTP health within its 20-second bound, before the observation
window completed; no command timeout was recorded and cause is unestablished.
Cleanup passed: the identified chain exited, original rc bytes were restored
and the restored service became healthy. `passed:false` and
`cleanup_passed:true` remain distinct; the failed interlock is preserved in a
byte-for-byte termination-only archive.
The historical 80-second trace cleanup failure also remains failed. Neither
attempt supplies current startup/idle-egress acceptance; there is **no waiver**.

Both current rounds stopped the application and powered off their owned guests:
QEMU exit 0, PIDs absent, sockets cleaned and ports/common lock free. All six
original image hashes and all 2,222 frozen source files remained unchanged;
FreeBSD's preserved parent hash also matched. Host PG18/PG15 shutdown was
separately verified in the host report. Private configs, credentials, keys,
ciphertext, dumps and traces remain private.

### Newer FreeBSD bounded trace — independently corroborated pass

`$N/native-results/freebsd-1796591290069505535/TRACE80-RESULT.md` reports
a separate successful startup plus **80.001929689-second post-ready idle**
observation. HTTP readiness took **29.34969701 seconds**, within the reviewed
60-second bound. Supervisor/tracer/application identity remained stable through
end-health; cleanup terminated the owned chain, restored rc bytes and restored
healthy service. Completed independent raw-evidence review corroborated these
outcomes with no blockers: readiness **29.350 seconds**, followed by
**80.002 seconds** of stable idle (rounded).

The bounded pre-cleanup prefix is 4,490,485 bytes / 55,208 lines, SHA256
`6ac9df90058d5b5947df94f6f4f18569d6bbb83d617c2ee9bfac9da9a58a1306`.
Reported classification: eight IPv4 socket creations, seven connection attempts
to declared PostgreSQL `127.0.0.1:5432`, zero observed IPv6, DNS, local rejected
attempts or nonfixture connection/send destinations. `EINPROGRESS` denotes an
in-progress connection, not a local rejection. The prefix includes startup,
readiness/end-health probes and idle; cleanup/restart syscalls are excluded.
Host SSH/infrastructure traffic is outside the traced application scope.

The strict classifier's **exit 1 / incomplete classification** is retained:
444 unexpected-PID records were not discarded. Supplemental syscall genealogy
attributes all 222 records each to application-child `pg_dump` and
`pg_restore`, with matching birth/fork/exec/zero-exit/wait and no child network calls.
All seven connects belong to the authenticated application PID. See
`evidence/trace80-classification.json` and `evidence/trace80-genealogy-summary.json`
within that run. Independent review corroborated this supplemental attribution:
it resolves the unexpected records without dropping them or relabeling the
strict classifier's exit 1.

Independent review confirmed unchanged frozen source, native artifact and new-only config,
verified private export, service/process/listener stop, QEMU exit 0/PID absence,
socket cleanup, free ports/common lock, unchanged six original image hashes and
matching preserved parent hash in `evidence/trace80-closeout.json`.
This is separate bounded development evidence, **not unlimited egress absence,
a waiver, or release acceptance**. Both previous failed trace attempts and their
termination-only provenance remain failed; no config/build/lint rerun is claimed.

### Earlier composed native evidence: supporting, with exact boundaries

`$N/NATIVE-VERIFICATION-RESULT.md` and its linked target reports cover the
**earlier 2,219-file fingerprint**, not the latest parser deployment. They record
native build/lint, lifecycle/reboot and preserved workflows, save-intent/history
restart behavior, mobile-token/recovery-link revocation and mandatory password
replacement, trusted TLS/firewall topology, and genuine incompatible PG17
**client** rejection against PG16 before bootstrap. This is not PG17 server
qualification or a supported-major expansion.

Linux initially had **16 root/63 subtest passes, 4 root skips and 2 subtest
skips**; corrected isolated-DB rerun had **4 root/12 subtest passes, zero skips**.
FreeBSD had **20 root/75 subtest passes, zero root skips and 2 subtest skips**.
The two unreadable-config subtest skips per OS were due to root execution;
they remain skips. The new unprivileged controls above supply separate coverage.
Earlier parser divergence and pinned-key rotation are preserved as bounded
historical observations, superseded only by the current explicit parity and
unpinned-rotation checks. Earlier bounded Linux tracing and FreeBSD trace output
do not establish unlimited egress absence.

### Current AC disposition and remaining release gates

The finalized intended release support matrix is **Debian 13 amd64 / FreeBSD
14.5 amd64 / PostgreSQL 16 with matching-major `pg_dump` and `pg_restore`**,
as declared in the [deployment guide](../deploy/README.md#intended-release-support-matrix).
Observed native patch/tool versions remain execution evidence in the target
reports, not additional targets or patch guarantees. The PostgreSQL 16+ minimum
capability contract does not make later majors release-validated; PG17 client
rejection is not PG17 server support. All evidence above remains supporting
development evidence; finalizing the intended matrix promotes no AC to actual
published-release acceptance.

| AC | Current supporting evidence and remaining gate |
|---|---|
| 1–2 | Native development artifacts/source checks exist; immutable versioned release execution, published target artifacts/checksums and published source instructions remain blocked. |
| 3 | Lifecycle/reboot/preservation evidence plus current reviewed parser migration and service identity checks; release-candidate execution remains required. |
| 4 | Native PG16/tools, missing-tool and genuine incompatible-client rejection; separate host PG15 negative pass. Intended matrix finalized; qualification of its exact release versions remains pending. |
| 5 | Earlier native absent/unreachable-provider persisted workflows remain supporting; no SMTP delivery or broader feature acceptance inferred. |
| 6 | Earlier topology/bind evidence and current parser/precedence checks; newer FreeBSD startup/80-second idle observation and cleanup passed, independently corroborated with no blockers. Previous trace failures remain failed; bounded evidence is not unlimited absence or release acceptance. |
| 7, 9–10 | Earlier recovery/revocation/invariant/preservation evidence plus current retained-secret rotation and required-key failure; retain source-specific boundaries and qualify the exact release candidate. |
| 8, 11 | Reports retain identities, commands, failures/skips and shutdown; latest bounded checks are not a latest-source full suite. Required exact-candidate checks and sanitized durable public evidence remain gates. |

Remaining actions require coordinator decisions: resolve source/release readiness
including open #94; obtain separate authorization for clean immutable
commit/tag/publication for proposed `v1.0.0-rc.1`; reconcile this documentation
drift and required latest-candidate checks; then perform full applicable native
release requalification once
immutable artifacts/checksums and source instructions are published, and publish
sanitized durable AC-mapped evidence. The intended matrix is finalized, but
actual published-release qualification remains pending. The older full host suite does not qualify
the later deployment/test changes or this documentation drift.
There is no broad feature duplication or adjacent #112/#113/#114 acceptance.

## Historical disposition — 2026-12-05 resumption

**Implementation complete and bounded verification passed; #107 remains OPEN.
Release acceptance remains BLOCKED; a finite matrix is PROPOSED, not accepted.
The user now requests resolving the release gate and defining the matrix.
Final December 3 host race suite passed; recorded closeout shut down both owned
databases and both native guests. Runtime authorization is conditional on
updated candidate plan review; no runtimes have been started by this update.**

- User-confirmed base: `ee575013b3cc7fd4e918472ba1bc0c55c19433f5`.
- Branch: `implement/v1-107-native-verification`.
- Worktree: `/home/adam/repos/freefsm/.worktrees/v1-spec-18/ticket-107-native-verification`.
- Historical December 3 decision: **Keep release gate blocked**. No GitHub Releases, published
  target artifacts or published checksums are available for this verification.
  A development build cannot satisfy actual versioned-release execution.
- Historical December 3 decision: **Leave matrix unresolved**. No finite supported
  OS/architecture/PostgreSQL release matrix is declared. Historical versions
  below are observations, not a new support declaration.
- Current planning approval covers an updated integration candidate including
  #97; proposed targets and remaining decisions are recorded in the resumption
  section below. It does not authorize publication or establish acceptance.
- Initial restart handoff (superseded by completed native and focused host
  checkpoints below): artifact-preserving installation, native checksum/Make portability and strict
  startup-configuration changes are implemented, with focused checks reported
  below. New atomicity/database/encrypted-credential tests have compile/vet
  evidence only. The server restart stopped the owned database clusters; their
  owner has now restored both host clusters and focused tests are running.
  No completed real-database result has yet been supplied.
- Both native supporting runs are now complete and shut down; original disk
  hashes remain preserved. See the completed two-guest report below.
- No commit, push or staging is authorized by this documentation task.

Normative sources: [#107](https://github.com/freefsm-project/freefsm/issues/107)
and [#18](https://github.com/freefsm-project/freefsm/issues/18), including their
comments. The PRD body is normative; comment evidence and repository tests do
not weaken it. All eleven criteria remain unaccepted for the current candidate
until their applicable evidence is recorded.

## Resumption plan and remaining evidence — 2026-12-05

The user confirmed ownership of continuation and the existing **13 staged
files**; #107 is claimed by `awstephan`. This documentation update preserves the
staged index. Live-state review reports #97 **CLOSED**, integrated at `f88f58e6`
but absent from current `ee575013` ancestry; #94 and #107 remain **OPEN**.
#107 has zero native issue blockers recorded, and the release list is empty:
absence of tracker blockers is not release acceptance.

Independent reviews corroborated the 2,201-file native source snapshot against
the index, with only the four documented Markdown differences, and corroborated
the final host results and hashes retained below. Existing implementation and
complete runs remain supporting evidence; no duplicate implementation is needed.
An updated source composition will require its own identity and applicable
qualification rather than inheriting acceptance from those runs.

**Proposals, not support acceptance:** Debian 13 amd64 and FreeBSD 14.5 amd64,
PostgreSQL 16 with matching-major `pg_dump`/`pg_restore` only; guest-local nginx
terminating TLS, a loopback-bound application and a documented firewall boundary.
Exact guest, server and tool patch versions must be recorded for execution.
Other PostgreSQL majors are not proposed release claims.

| AC mapping | Remaining acceptance evidence |
|---|---|
| AC1–2, AC8 | Execute actual immutable versioned release artifacts on both targets; verify published target checksums and published native source-build instructions against the exact source identity. |
| AC4 | Accept the finite matrix and verify actual PG16/matching-major tools on both guests, including actionable missing/incompatible-tool rejection before partial bootstrap. |
| AC3, AC6, AC10–11; OPS-02 | Native systemd EnvironmentFile/FreeBSD config parser equivalence and precedence; blank-password retained-secret rotation; required-key startup failure against encrypted records; save-intent/history behavior across secret-preserving/changing restarts. |
| AC7, AC9–11 | Native mobile-token and recovery-link revocation during existing-Admin recovery, alongside retained browser revocation, commit-invariant and atomic-audit evidence. |
| AC3, AC6 | Bounded startup/idle attempted-egress observation in actual service context, with attribution and limitations; verify the proposed nginx TLS/loopback/firewall topology. |
| AC8, AC11 | Publish sanitized commands, identities, results, failures/skips and durable evidence references; preserve private credentials, keys and dumps locally. |

Full #112/#113/#114 coverage and actual SMTP delivery are **not new #107 gates**.
The complete runs, historical failures, skipped controls and narrower native
observations below remain unchanged; host results do not fill native gaps.

Planned sequence:

1. Confirm source composition (including #97 and disposition of open #94), the
   finite matrix/topology, and the immutable version and prerelease publication
   decision. The user approved proposing `v1.0.0-rc.1`; this is not authorization
   to create its tag or publish it.
2. Obtain explicit authorization for source integration, commit/tag and release
   publication actions as applicable. Existing Makefile/config identity requires
   clean, exact-tag Git provenance; injected version strings or the dirty frozen
   snapshot do not satisfy that requirement.
3. Compose and freeze the approved candidate, qualify its source and required
   checks, then build/publish approved native artifacts, checksums and source
   instructions with traceable identity.
4. After updated candidate plan review, use the authorized, positively identified
   #107 disposable guests/databases, guest-local nginx TLS/firewall fixtures and
   guest reboots to execute the two-target release and remaining AC-mapped checks.
   Preserve original disks and evidence, retain failures/skips and verify owned
   shutdown.
5. After publication authorization, publish sanitized evidence and assess each
   AC for acceptance against that exact candidate.

Planning approval is not authorization to merge, tag, commit, push or publish.
Immutable version/prerelease publication and source composition remain pending.
The user authorized the identified #107 disposable runtimes and fixtures above
**after updated candidate plan review**, preserving original disks/evidence.
That prerequisite remains in force; no runtimes were started and no issue writes
accompany this update.

## All eleven acceptance criteria

The matrix below retains the initial per-criterion plan and interim findings.
The authoritative final host qualification and completed two-guest sections
supersede its pending execution statuses; release/support and explicitly listed
native coverage gaps remain open.

| AC | Normative mapping | Required evidence and current disposition |
|---|---|---|
| 1. Actual native versioned binaries | OPS-01, TEST-05 | Execute Linux and FreeBSD release artifacts; record OS/version, architecture, version/commit/build kind and checksum. **Blocked by absent published releases.** Cross-compilation, injected identity and historical development execution are not substitutes. |
| 2. Published source instructions and checksums | OPS-01 | Follow documented native source-build steps and verify each target against its own published checksum. **Published verification blocked.** Checksum portability implementation and focused Linux tests passed as reported below; this is not native source-build or published-checksum proof. Different OS binaries need not have identical bytes. |
| 3. Install/bootstrap/service lifecycle/reboot | OPS-01, OPS-02; applicable OPS-04 | Native systemd/rc.d install, start, stop, restart and guest reboot; effective service identity/configuration, ownership/modes, persistent data and no npm runtime/undeclared network dependency. **Preparation complete; native runs delegated, results pending.** Artifact-preserving installer checks passed on Linux; they do not establish native service acceptance. |
| 4. PostgreSQL and backup-tool compatibility | OPS-01, BAK-02 | PostgreSQL 16 and every release-claimed major with matching-major compatible pg_dump/pg_restore; unsupported server/tools fail actionably before partial bootstrap. **Matrix unresolved.** Supporting negative and executable tests exist; no new execution recorded. |
| 5. Optional providers | OPS-01, applicable OPS-05 | Absent and unreachable SMTP/maps permit installation and persisted Customer/Job/list journeys. **Planned**, using actual executable and browser/HTTP evidence; optional keys/providers must not become universal prerequisites. |
| 6. Bind/operator boundary/default egress | OPS-01, OPS-02 | Configured HTTP bind, documented TLS/firewall/proxy boundary and captured default startup/idle traffic/DNS attempts. **Pending topology and execution evidence.** Network-disabled execution alone does not prove no attempted egress. |
| 7. Setup closure and existing-Admin recovery | OPS-02, ACC-03, ACC-01/02, AUTH-01/04 | First Admin/company setup closes bootstrap; host-local existing protected Admin recovery enforces policy/forced change and revokes browser/mobile/recovery credentials, without creating an operator Role. **Inherited implementation; candidate verification planned**, including denial, races, restart and atomic audit failure. |
| 8. Publish evidence and blockers | GOV-01, TEST-05/06 | Durable commands, source/artifact identity, results, failures/skips and missing environments. **This ledger records blockers, not completed acceptance.** Installation failures remain contract defects rather than new release features. |
| 9. Independent grants/commit invariants/atomic audit | AUTH-02/04, applicable PER catalog | Applicable setup/recovery/core-workflow authority and invariants rechecked at commit; effects and immutable audit atomic. Host operator is not a product principal. **Supporting tests identified; new results pending.** |
| 10. Preserve installations and facts | AUTH-05, shared acceptance; applicable OPS-03 | Preserve IDs, relationships, settings, history, grants and initialization provenance; no invented facts or auto-grants to nonprotected Roles. **Inherited safeguards must remain intact.** Installer/config/state preservation tests and applicable populated fixtures planned. |
| 11. Actual tests and required checks | TEST-01/02/04/05/06 | Real PostgreSQL, production HTTP/API and persisted browser checks, denial/failure/concurrency; `make lint` and explicitly disposable-DB `make test`. **Focused tests and make lint passed as reported below; real-DB make test not yet started.** Skips are not passes; native release execution remains separate. |

## OPS-02: complete verification obligations

The requirement is broader than setup closure and egress:

1. Environment and restricted-file settings must have equivalent behavior and
   documented precedence. Verify Linux systemd EnvironmentFile and FreeBSD
   `-config` parsing, including quoting and actual service environment.
2. Invalid/insecure/missing/unsupported configuration fails before traffic with
   secret-free remediation. Inspect missing secrets, invalid values, unavailable
   files, malformed keys and missing keys needed by existing encrypted records.
3. Setup token is accepted only during uninitialized bootstrap, closing after
   first Admin/company setup; verify denial across restart/token changes.
4. UI-supplied credentials, including SMTP, are encrypted with operator-held
   keys and write-only. No plaintext/ciphertext/key leakage in UI or diagnostics.
5. Document and verify lossless key rotation and session/bootstrap-secret restart
   effects. `FREEFSM_SESSION_SECRET` already protects online save intents/history;
   it is not merely a reserved setting.
6. Missing required external encryption keys fail actionably without secret
   disclosure or false successful recovery. An absent optional provider with no
   encrypted credential does not require a key.
7. Default startup performs no telemetry/update checks. Capture attempted egress,
   not merely whether an isolated network allowed it.

Existing [mail/map documentation](mail-map-integrations.md) specifies environment
precedence, AES-256-GCM, active-first keyrings and rotation: install `new,old`,
restart, save Mail settings with password blank, verify, then retire the old
live key while retaining historical archive keys separately.

### Supporting test inventory

Execution of this inventory is not implied. Only the explicitly reported
completed checks in the result ledger below count as new supporting evidence.

Evidence boundaries:

- Setup handler tests bypass middleware and provide supporting database evidence,
  not production-route authorization/CSRF acceptance.
- `TestConfigurationFailsBeforeStartup` builds its own development binary; it
  does not select `FREEFSM_INSTALLATION_BINARY` or verify the installed artifact.
- Fake tool-version scripts exercise preflight rejection logic, not actual native
  server/tool compatibility.
- The existing provider workflow test configures unreachable providers **after**
  startup. It checks GET setup closure only; it does not prove startup with
  unreachable providers, POST closure, restart closure or token-change behavior.

- `internal/config/config_test.go`: setup-token requirement and public URL
  validation; `api_test.go`: API configuration validation.
- `cmd/freefsm/installation_integration_test.go`: unsupported-server and
  missing/mismatched-tool rejection before bootstrap; provider-degraded persisted
  workflows/setup closure; host recovery success/denial/atomicity, concurrent
  Role change, reviewed cutover and real browser recovery.
- `internal/handlers/integrations_integration_test.go`:
  `TestMailSettingsSecretsAndAtomicFailuresHTTP` (write-only encrypted storage,
  missing-key save rejection, rotation, stale save/audit rollback) and
  `TestLegacyProviderPreflightIsReadOnlyAndSecretFreeHTTP`.
- `internal/handlers/save_safety_integration_test.go`:
  `TestSaveSafetyKeyedCredentialIntentRotationHTTP` establishes same-key router
  restart and changed-key fail-closed intent/history behavior.
- `internal/handlers/credential_races_integration_test.go`:
  `TestSetupAndHostPolicyRecheckAfterWaiting`; setup onboarding tests and
  `TestSetupSessionPublicationRechecksCommittedCredential` cover policy and
  credential publication boundaries.
- `internal/backup/credential_keys_integration_test.go`:
  `TestRestorePreflightRequiresOriginalProviderKeys` is supporting missing-key
  preservation evidence, not full native restore acceptance.

Gaps to verify include native key rotation/restart, startup missing-key failure
against encrypted database records, POST setup closure, secret restart effects
and egress. The inspected numeric/log fallback issues now have strict validation
repairs and focused early-failure evidence described below.

**Unresolved GAP: native parser equivalence.** Linux systemd EnvironmentFile
versus FreeBSD dotenv literal handling and precedence remain unverified. The user
dismissed the parser-parity question; this is not a decision to change parsers,
accept different semantics or waive OPS-02. Sanitized dotenv errors and focused
configuration tests do not resolve native service parser equivalence.

## Implemented changes and completed focused evidence

This restart handoff records results supplied by the coordinating session, not
reruns by the documentation agent. Exact per-run logs/source manifests and final
composed qualification are still to be appended; no execution timestamps or
additional command flags are inferred.

### Installation and checksum changes

Implemented artifact-preserving installation targets retain existing source-build
target semantics; native Make handling and checksum-tool selection are updated.
Installer preflight/integrity behavior has focused tests. This does not claim a
transactional package manager or successful native service lifecycle.

- Installer agent reported `go test ./deploy -count=1`, `go vet ./deploy` and
  `git diff --check` passed.
- Independent installer review `ses_de260d1fcffeTsJpuQFbvqAbqG` reported no
  findings; Linux `TestPrebuiltInstall` / `TestChecksumToolSelection` checks
  passed. Exact selected-test invocation remains to be attached.
- **Correction:** the prepared FreeBSD 14.5 environment includes `sha256sum`.
  No checksum-command failure on that environment has been demonstrated.
  Native `sha256` fallback is a portability enhancement, not evidence of a
  reproduced failure there.

### Startup configuration changes

Implemented strict database-port, upload-limit and log-level validation, plus
sanitized errors for explicit `-config` and implicit dotenv file loading.
Thirteen early-failure cases executed the actual **development binary**;
these are pre-startup checks, not release or database acceptance.

- Config agent reported `go test ./internal/config`, focused
  `TestConfigurationFailsBeforeStartup`, `go vet` for config/cmd, targeted
  config/API race checks and `make lint` passed. The full expanded commands,
  source identity and log paths remain to be attached.
- Independent config/atomicity review `ses_dc62abed3ffe3ORapQtwCLbUPB` reported
  no findings after read-only review. This is review evidence, not execution.
- New atomicity/database/encrypted-credential tests have compile/vet evidence
  only so far. Real-database execution initially could not start after the server
  restart; both host clusters are now restored and focused tests are running.
  No completed recovery, encrypted-database or atomicity runtime result has been
  supplied, and compilation is not a runtime pass.
- SPEC review `ses_dc62aa096ffeg11M9Yp4Rvup3r` found no invented acceptance and
  required the test-boundary and unresolved-gap distinctions recorded here.
  Native key rotation, bootstrap/session-secret restart effects, POST setup
  closure and observed egress remain pending unless subsequent native results
  explicitly establish them.

### Durable runtime handoff

- Host evidence root:
  `/home/adam/.cache/freefsm-issue107-evidence-20261127T152638Z`.
- Native preparation/evidence root:
  `/home/adam/.cache/freefsm-issue107-native-20261127T152656Z`.
- Preparation copies preserve original hashes; both native guests were shut down
  at preparation completion. Subsequent native supporting runs are delegated,
  with results pending. This is a handoff snapshot, not a live process inventory.
- Release gate remains **BLOCKED** and support matrix **UNRESOLVED**, regardless
  of focused test or preparation success.

## Historical Linux progress checkpoint — 2026-12-02

The completed two-guest report below supersedes this progress checkpoint.

Source report:
`/home/adam/.cache/freefsm-issue107-native-20261127T152656Z/execution-20261202/LINUX-PROGRESS.md`.
This supplied report supersedes Linux “results pending” handoff entries above.
FreeBSD remains pending. The host full suite is ongoing; the recovery-runbook
and evidence updates in this section are **documentation-only changes during
qualification**, to be reconciled separately from captured production/test source.

The native snapshot contains 2,201 files at the approved base plus captured
uncommitted changes (`source/manifest.json`). Post-generation comparison found
zero source-file differences; see `evidence/linux-native-source-comparison.json`
and `evidence/linux-native-go-source-manifest.json` beneath the execution root.
Actual Go 1.26.8 Linux/amd64 generation/build/lint passed. The first build failed
for uncached x/image 0.43.0; offline cache transfer resolved it. Module verification
then needed go-internal metadata; transfer of the go.sum-indexed host cache
resolved that, with “all modules verified.” Failed attempts remain evidence;
no proxy/network bypass or cross-compilation was used.

Installed SHA256:
`52a2a526e26c7976c21d429038df5858329bc7d37ccac01c792d44ef53fe143c`.
Identity is **Version=dev, ExactRelease=false, vcs.modified=true**, with the
captured base revision. Prebuilt installation with `GO=/nonexistent/compiler`
preserved those bytes. This is cloned-OS development evidence, not a published
release or pristine-OS installation.

| Observed Linux supporting result | Boundary |
|---|---|
| Actual systemd startup and CSRF-protected first Admin/company setup; Customer/Job create/list without provisioned providers, then with unreachable SMTP/maps saved through production HTTP and service restarted | Extends the older test that configured unreachable providers only after startup; not a browser/device suite |
| Stop/start/restart/status, unavailable HTTP while stopped, reinstall preserving config checksum and binary bytes | Custom documented UID/GID override and existing cloned PostgreSQL 16 PATH drop-in disclosed by `systemctl cat`; shipped EnvironmentFile/ExecStart wiring retained |
| Existing web session survives changed session-secret restart; setup POST rejects old and replacement setup tokens, also after reboot | Linux observations only; no broader session-secret/reconciliation guarantee |
| SMTP password encrypted through production HTTP; key2+key1 restart reads old ciphertext, password explicitly re-entered on HTTP save, key2-only restart reaches transport validation | This is **not blank-password retained-secret rotation**. Loopback port 1 deliberately prevents delivery; test-mail 503 is expected transport failure, **not delivery acceptance** |
| UID995 host recovery revokes old web session, enforces password replacement, retains workflows; unknown Admin denied; exactly one host audit and one activity, one user retained, no operator Product User/Role/scope actor | Native mobile-token and recovery-link issuance/revocation scenario not yet exercised |
| Loopback bind accepts guest-local HTTP and blocks host-forwarded HTTP | No supplied operator TLS/proxy topology verified |
| Temporarily missing actual native pg_restore fails actionably with zero public tables in separate fresh `freefsm107_negative`; restoring tool/config restores healthy application | No other PostgreSQL-major coverage or finite supported matrix established |
| Guest reboot preserves authenticated session and Customer/Job lists; correct systemd status | Boot IDs: `e2650a1b-42e9-47f6-a8fd-e20095b16a53` → `3eed9331-3a7a-454e-9c56-197460b27f8f` |
| Native config/installer tests, including entry-point config failures, passed | `logs/linux-native-config-tests.log`; not complete native race/DB qualification |

The first recovery attempt inherited unreadable `/root`, and strict optional
`.env` loading correctly failed. Retrying from accessible `/` with the same
restricted configuration succeeded. Both attempt logs are retained. The
deployment and password-recovery runbooks now explicitly require a
service-accessible working directory.

### Bounded network evidence

A separate 20-second foreground startup of the installed executable under the
service UID with the same simple fixture environment reached listening.
`logs/linux-startup-network.trace` records only PostgreSQL `127.0.0.1:5432`
connections and local AF_UNIX nscd probes, with no sendto/sendmsg calls.
This supports that observed startup window, not unlimited egress absence.

The initial empty QEMU NIC window was **invalid** because guest capture and host
clocks were offset. A unique HTTP marker calibrated the offset; the corrected
startup window contains 120 frames and no outbound IPv4 TCP-SYN/UDP candidates.
Use only `linux-egress-calibrated-*` and their limitations, not the invalid window.

Native systemd/dotenv parser equivalence remains unresolved. FreeBSD, native
mobile/recovery-link checks, other PostgreSQL majors, operator TLS/proxy topology,
actual SMTP delivery, browser/device coverage and complete native race/DB checks
remain unproved by this report. Release remains **BLOCKED** and matrix
**UNRESOLVED**.

## Completed two-guest native supporting verification — 2026-12-02

Authoritative report:
`/home/adam/.cache/freefsm-issue107-native-20261127T152656Z/execution-20261202/RESULT.md`.
Paths below are relative to that execution root. Closeout is
`evidence/final-counts-and-closeout.json`; both QEMU launchers exited **0**
(`evidence/linux-exit.json`, `evidence/freebsd-exit.json`). Both guests are shut
down; neither was restarted to extend the rotation claim.

### Exact source and artifact identity

- Captured base plus uncommitted changes: 2,201-file `source/manifest.json`,
  SHA256 `80eed90d94a01e474da46d5aca94ad478470eea7b6ecb45f73657c0a37849c3b`.
- `source/frozen-source.tar` SHA256:
  `883345c9ced63e138b0d4de304c4f46a3479bbb609659bc2db80b18ccec1e70c`.
- Both `evidence/{linux,freebsd}-native-source-comparison.json` report zero
  post-generation differences in captured files. Full Go inventories are
  `evidence/{linux,freebsd}-native-go-source-manifest.json`.
- Independent SPEC evidence review corroborated manifests, tar, exported
  binaries and 1,487 Go files, plus reboot/workflow/recovery/preflight evidence.
  Later host documentation changes are separate from the frozen identity.

| Guest | Native Go | Installed/exported SHA256 |
|---|---|---|
| Debian 13.7 amd64 | 1.26.8 | `52a2a526e26c7976c21d429038df5858329bc7d37ccac01c792d44ef53fe143c` |
| FreeBSD 14.5 amd64 | 1.26.9 | `1426fc9d0f6789ca3de63ad58c9b563dddf09a97c94fe57dc6a64b39d9e1e9c1` |

Both ran PostgreSQL/server-client tools **16.15 only**, Ent 0.14.6 and templ
0.3.1020. Offline native generation/build/lint/module verification passed.
Artifacts under `artifacts/` identify development/dirty source at the captured
base, not releases. Install/reinstall preserved exact bytes with the compiler
unavailable during prebuilt installation.

### Both guests: observed outcomes and exact counts

Both exercised production CSRF-protected first Admin/company setup, persisted
Customer/Job HTTP workflows with absent and then saved unreachable providers
across service restart, stop/start/restart/status and reinstall preservation.
Both rebooted and retained authenticated sessions, lists and closed setup POST
for old/replacement setup tokens. Linux UID995 and FreeBSD UID1002 recovery
revoked the prior web session, enforced password replacement and retained data;
unknown Admin was denied. Audit retained deployment-operator attribution without
a Product User/Role/scope, one recovery activity and one revoked session.
Actual native pg_restore removal failed actionably before migrations with zero
tables in a separate fresh negative database; tool/config were restored.

| Per-guest focused native tests | Linux | FreeBSD |
|---|---:|---:|
| Top-level passes | 16 | 16 |
| Subtest passes | 63 | 63 |
| Failures | 0 | 0 |
| Passing packages | 3 | 3 |
| Skipped subtests | 2 | 2 |

The two skips **per guest** are
`TestConfigFileFailuresAreSecretFree/false/unreadable` and
`TestConfigFileFailuresAreSecretFree/true/unreadable`, because these controls ran
as root. They are subtest skips, not root-test skips or passing unreadable-file
coverage. Nested pass counts are not additional independent acceptance totals.

Final fixture audits retained one user, two Customers, two Jobs, one revoked
session, one active session and encrypted SMTP storage. These named fixtures
prove exercised workflows, **not exhaustive migration correctness**. Final
database dumps and service logs were exported privately.

### Corrected boundaries and retained failures

- Both keyring checks re-entered the known SMTP password before key2-only
  restart. They establish new encryption/decryption, **not blank-password
  retained-secret rotation**, which remains unverified natively. Expected
  transport HTTP503 does not establish SMTP delivery.
- Existing web-session survival after session-secret change does **not**
  establish save-intent/history behavior under secret changes.
- Linux first recovery failed from unreadable `/root`; retry from `/` succeeded.
  FreeBSD's first missing-tool probe watched the application log instead of
  syslog; corrected fresh-database probe passed, including native stopped status.
  Both failed attempts remain recorded.
- Separate 20-second service-UID foreground syscall traces reached listening,
  observing localhost PostgreSQL only, plus Linux AF_UNIX nscd probes, and no
  sendto/sendmsg. These do not replace native service-wiring verification.
- Calibrated NIC windows contain 120 Linux / 257 FreeBSD frames and no outbound
  IPv4 TCP-SYN/non-DHCP UDP candidates. There is no process attribution, no IPv6
  exclusion and no exclusion of pre-NIC/local rejected attempts. Initial Linux
  uncalibrated zero-frame evidence is invalid. No unlimited egress claim.
- Native parser equivalence, operator TLS/proxy topology, other PG majors and
  genuine incompatible-major clients, SMTP delivery, mobile-token/recovery-link
  revocation, full browser/device coverage and complete native race/DB suite
  remain gaps. Loopback bind tests are not TLS acceptance.

All four original disk/backing-image SHA256 values match baseline in
`evidence/original-disks-final-comparison.json`; only independent flattened
copies were writable. Preserve private fixtures, keys and dumps locally; do not
publish credentials. This is fresh application-fixture evidence in **cloned OS
installations**, not pristine-OS or published-release acceptance.

### Host focused checkpoint; full qualification still pending

Coordinator summary reports **103 focused host passes**, with unsupported-server
coverage skipped on PostgreSQL 18 and a **separate PostgreSQL 15 negative pass**.
Do not convert the PG18 skip into a pass or combine these with native counts.
Host full suite remains ongoing; no full-suite result is claimed. These ledger
updates are documentation-only drift during qualification.

## Final host qualification — PASS, 2026-12-03

Authoritative report:
`/home/adam/.cache/freefsm-issue107-evidence-20261127T152638Z/results/full-quality-20261203T055306Z/SUMMARY.md`.
Let `$E` denote that host evidence root (before `/results`), and `$R` denote
`$E/results/full-quality-20261203T055306Z`.

| Final race suite | Pass | Fail | Skip |
|---|---:|---:|---:|
| Root tests | 1,910 | 0 | 10 |
| Subtests | 5,218 | 0 | 0 |
| Packages | 20 | 0 | 50 |

There are 7,128 named passes; package skips denote no-test-file packages.
Build, `make lint` and `templ generate -check` passed in sibling
`full-quality-20261203T030652Z`, with unchanged source during each.
Executable/test/build source remained unchanged for renewal, so those gates
were retained rather than needlessly repeated.

The earlier full suite remains **FAILED**, with two environment omissions:
missing `E` for discovery artifacts and missing `GECKODRIVER_PATH` for Firefox.
Its Chromium measurements were not a complete accessibility pass. Corrected
`TestDiscoveryPersistedBrowser` and `TestSharedAccessibilityPersistedBrowser`
reruns passed, followed by the renewed complete race suite, all without source
drift. Earlier launcher interruption and generation-repair evidence remain
retained; they are not retroactively passing runs.

### Actual commands

Commands below transcribe recorded command files using environment references
instead of private connection values. `env.sh` supplies the owned disposable
PG18 application URL and separate installation/backup administrator URLs,
`CGO_ENABLED=1`, `GOMAXPROCS=2` and short disk-backed `TMPDIR`.

```sh
source /home/adam/.cache/freefsm-issue107-evidence-20261127T152638Z/env.sh
export PATH=/home/adam/go/bin:"$PATH"
export BROWSER_TESTS=1 ACCESSIBILITY_TESTS=1 FREEFSM_OFFLINE_KEY_TESTS=1
export ACCESSIBILITY_OUTPUT=/home/adam/.cache/freefsm-issue107-evidence-20261127T152638Z/results/full-quality-20261203T030652Z/browser/accessibility
unset FREEFSM_BACKUP_BROWSER_SCALE FREEFSM_BACKUP_TEST_GB FREEFSM_BACKUP_BROWSER_BYTES FREEFSM_INSTALLATION_BINARY
export FREEFSM_TEST_DATABASE_URL="$ISSUE107_DATABASE_URL"
umask 022
GOFLAGS=-p=2 make lint
```

Renewed test command:

```sh
source /home/adam/.cache/freefsm-issue107-evidence-20261127T152638Z/env.sh
export E=/home/adam/.cache/freefsm-issue107-evidence-20261127T152638Z
export GECKODRIVER_PATH="$E/tooling/geckodriver"
export PATH=/home/adam/go/bin:"$PATH"
export BROWSER_TESTS=1 ACCESSIBILITY_TESTS=1 FREEFSM_OFFLINE_KEY_TESTS=1
export ACCESSIBILITY_OUTPUT="$E/results/full-quality-20261203T055306Z/browser/accessibility"
unset FREEFSM_BACKUP_BROWSER_SCALE FREEFSM_BACKUP_TEST_GB FREEFSM_BACKUP_BROWSER_BYTES FREEFSM_INSTALLATION_BINARY
export FREEFSM_TEST_DATABASE_URL="$ISSUE107_DATABASE_URL"
umask 022
GOFLAGS='-p=1 -count=1 -timeout=180m -json' make test
```

Firefox prerequisites include `MOZ_REMOTE_ALLOW_SYSTEM_ACCESS=1`. Corrected
focused reruns used `GOFLAGS=-p=1 go test -race -json ./internal/handlers
-run '^(TestDiscoveryPersistedBrowser|TestSharedAccessibilityPersistedBrowser)$'
-count=1 -timeout=30m`. Exact command/environment records, exits, timestamps,
complete JSON and before/after manifests are under `$R/browser-corrections/`
and `$R/race-suite/`. No test-name exclusions were used.

### Ten root skips retained as skips

| Skipped direct entry | Separately observed coverage |
|---|---|
| `TestStartupRejectsUnsupportedServerBeforeBootstrap` | PG18 cannot exercise <16; real owned PG15 negative passed separately under `focused-results/pg15-negative` |
| `TestAuthorizationRestartProbe` | `TestReviewedUpgradeBlocksUnresolvedMappingsAndPreservesFacts` passed |
| `TestBackupCrashChild` | `TestProcessCrashAndRepeatedInterruptedRollback` and `TestProcessCrashAfterCommitAndDuringCleanup` passed |
| `TestExactSourceHistoryInitializer` | `TestExactSourceInstalledHistories` passed |
| `TestAssetIdentityRestartProbe` | `TestAssetIdentityRestartHTTP` passed |
| `TestProtectedAuditWorkerProcess` | `TestProtectedAuditGenerationDownloadFailuresAndRestartHTTP` passed |
| `TestCustomerExportWorkerProcess` | `TestCustomerExportProcessCrashRecoveryHTTP` passed |
| `TestTransferRestartProbe` | `TestTransferVerifiedWithoutPublicationHTTP` passed |
| `TestNotesReceiptRestartProbe` | `TestNotesReceiptRetentionAndRestartHTTP` passed |
| `TestBackupBrowserNginxScale` | Intentionally not opted in; not run or passed; #112 scale acceptance not imported |

Eight helper-entry skips remain skips even though their parent scenarios passed.

### Source reconciliation and shutdown

Correction/full before/after manifests match. Comparison with the native snapshot
differs only in `deploy/README.md`, `docs/native-installation-acceptance.md`,
`docs/password-recovery.md` and this ledger; full hashes are in
`$R/native-source-comparison.json`. Executable/test/build source hashes match the
native snapshot. `internal/ent/runtime.go` matches the base/native SHA256
`d25230f5022dda94b70146747c3c2b52145cf8825f67b44cf9de4d392e2b4cad`.
The interrupted intermediate generation was never captured natively; no
reproducibility defect was demonstrated. This final status update adds only
documentation changes to that reconciliation.

Authorized `commands/shutdown.sh` exited 0 on 2026-12-03 08:39:00–08:39:03 UTC;
`$E/logs/shutdown.log` and `$E/results/shutdown-pg15.txt` retain evidence.
Owned PG18 postmaster 8882 and recorded children are absent, its PID file is
absent, and `pg_ctl status` exited 3. PG15 identity matched the expected owned
container, now Running=false/PID0/ExitCode0. Ports 41313 and 35565 have no
listeners. Storage, container and logs are retained. Both native QEMU exits are
0 as recorded above; no unrelated service shutdown is claimed.

### Remaining acceptance blockers and gaps

Implementation and this bounded qualification are complete, but #107 stays OPEN:
published release artifacts/checksums are **BLOCKED** and the finite supported
OS/architecture/PostgreSQL matrix is **UNRESOLVED**. Native systemd/dotenv parser
equivalence, supplied TLS/proxy/firewall topology, other release-claimed majors,
native blank-password retained-secret rotation and the other explicitly bounded
native gaps above remain unverified. Full host tests do not replace those native
observations or establish #112/#113/#114 acceptance.

## Inherited F1–F4 repairs: preserve provenance

The [2026-10-14 integration record](v1-integration-35-37-107.md) is the authority
for these historical repairs. Earlier issue-comment execution used clean
development source `0bede469`, found four defects and required explicit operator
repairs for successful FreeBSD controls. Those controls were **not shipped
acceptance**.

| Finding | Accepted repair to preserve |
|---|---|
| F1: interrupted fresh Linux bootstrap | Fresh initialization provenance/checkpointing permits safe resumption. Changed initialization data still requires reviewed legacy recovery; historical databases without provenance are never silently reclassified as fresh. |
| F2: FreeBSD application-log ownership | Preserve existing log contents while repairing service ownership; reject unsafe log paths instead of following symlinks. |
| F3: rc.d status identity | Status checks match the daemon supervisor PID recorded by `daemon -P`, rather than assuming that PID belongs to the application child. |
| F4: inherited SSH standard descriptors | Detached supervisor descriptors prevent SSH/console inheritance; application output follows the configured logging path. |

Exact reviewed repair candidate:
`48c1999caf30c0e36d31e65f530fa9c67e506d31`, merged as `721b73b`; composed source
`721b73bb0c0870e90f78833ce9b12156d318942e`. The record accepted these four repairs
only and kept #107 open. Native observations were Debian 13 amd64 and FreeBSD
14.5 amd64, PostgreSQL/tools 16.15, native static **development** builds
(`Version=dev`, `ExactRelease=false`), service lifecycle/status, interruption and
reboot recovery, HTTP bootstrap/recovery/persisted work and reinstall/config
preservation. They do not establish current-candidate or published-release proof.

Historical durable evidence pointers, not newly authenticated execution:

- `.agent-state/v1-spec-18/native-vms/evidence/repair-linux-20261014T062218Z/`
- `.agent-state/v1-spec-18/native-vms/evidence/repair-freebsd-20261014T070316Z/`
- `.agent-state/v1-spec-18/context/native-vm-execution-result.md`
- `.agent-state/v1-spec-18/context/native-vm-execution-findings.md`

The [older acceptance page](native-installation-acceptance.md) retains its October
checkpoint, commands, failures and limitations as history. Its former “no native
VM” statement is superseded by the later native repair record, not erased.

## Scope boundaries

- #107 owns native installation/service lifecycle, artifact/source verification,
  dependency preflight, bootstrap/host recovery, provider-degraded core workflows
  and applicable configuration/network verification. Preserve existing backup
  recovery-before-workers ordering and matching-tool requirements.
- #112 owns comprehensive native backup/restore phase failures, crash/reboot
  recovery and the full-model >=1 GB HTTP/proxy scale acceptance. Supporting
  regression checks here do not complete that ticket.
- #113 owns full API/reference-client/offline conformance; applicable API denial
  and session revocation remain part of #107 verification.
- #114 owns the complete release/browser/device matrix. A #107 browser journey
  proves only its recorded browser/platform and behavior.
- Exhaustive earlier-v1 upgrade certification and broader operational lifecycle
  work remain with their owning tickets; applicable installer/data preservation
  cannot be skipped here.
- #105 remains blocked by #24; #107 does not implement or qualify dashboard
  work, and inherited #106 qualification does not complete #105.

## Environment lessons inherited from #106

Use [#106 final evidence](v1-ticket-106-evidence.md) as environment guidance, not
as a #107 pass or permission to reuse its runtime. Its final shutdown supersedes
the earlier “running” statements in its readiness checkpoint.

- Provision a separately owned disposable cluster, unprivileged application role
  and distinct installation/backup-admin fixture connections. Keep secrets in
  private environment files, not this ledger.
- Use durable private evidence storage and a short disk-backed `TMPDIR`:
  Chromium Unix socket path length caused a real readiness failure.
- Keep the evidence parent private (077); explicitly use the intended child
  build/test umask. #106's deploy test falsely diagnosed installer mutation under
  inherited 077 because its fixture expected 0644; base and candidate behaved
  alike. Record fixture assumptions rather than suppressing real failures.
- PostgreSQL 18 fixture extension layout requires its appended `extension/`
  directory; configure only the owned cluster, never shared host extension files.
  Optional `pg_config` absence is not missing server/client evidence.
- Explicit browser/accessibility/offline/scale flags matter. Firefox automation
  needed `MOZ_REMOTE_ALLOW_SYSTEM_ACCESS=1`. Tooling readiness is not acceptance.
- Freeze generation before tests; record before/after source manifests and
  identify any subsequent documentation-only drift. Do not compile against
  concurrently changing generated source.
- Keep failed/interrupted logs, exact exits and skip ledgers. #106 used a
  separately identified nonrace full-size scale companion and PG15 negative
  companion; neither may be silently represented as part of a race-suite pass
  or imported as native #107 acceptance.
- Use purpose-specific executable/production-router/browser fixtures, not the
  retired generalized harness. Stop only positively identified owned runtimes
  and verify shutdown while retaining evidence.

## Historical qualification plan and interim result ledger

Retained for chronology; the final qualification above supersedes pending/running
statuses here. No earlier failure or skip is relabeled.

The following is the **qualification command plan**, not a completed combined
run. `make lint` has separately passed as reported above. Supply new private
runtime variables from the #107 runtime owner; do not copy #106's connection
values. GNU Make is `gmake` on FreeBSD. Build/generation must finish before tests.

```sh
make build
make lint
FREEFSM_TEST_DATABASE_URL="$ISSUE107_DATABASE_URL" \
FREEFSM_INSTALLATION_TEST_ADMIN_URL="$ISSUE107_ADMIN_URL" \
FREEFSM_BACKUP_TEST_ADMIN_URL="$ISSUE107_ADMIN_URL" \
make test
```

Select the exact artifact with `FREEFSM_INSTALLATION_BINARY` for executable
verification and record its identity/checksum independently. Browser runs require
explicit `BROWSER_TESTS=1`, browser executable and Node dependencies. Unsupported
server rejection needs its own <16 fixture; a skip on a supported server is not
that proof. Native service, reboot and topology checks require separate records.

| Gate | New execution/result |
|---|---|
| Build and source-generation identity | Pending |
| Lint and documentation/format checks | `make lint` and focused vet/diff checks passed as reported above; final composed qualification pending |
| Disposable real-DB race suite and skip reconciliation | Host clusters restored; focused tests running, results pending; full-suite result pending |
| Installer integrity/preflight and checksum portability | Agent deploy tests/vet and independent Linux focused tests passed; final native execution pending |
| Focused OPS-02/host-recovery/browser/API checks | Config tests, targeted config/API race checks and 13 actual development-binary early failures passed; real-DB/atomicity/encrypted tests compile/vet only; remaining execution pending |
| Native Linux service/reboot/artifact preservation | Development supporting run recorded above; release gate remains BLOCKED |
| Native FreeBSD service/reboot/artifact preservation | Development supporting run completed/shut down; exact counts and limitations above |
| Actual published artifact/checksum verification | Blocked by user-selected release gate |
| Complete supported target/major matrix | Unresolved by user decision |

For each subsequent result append date, exact command/environment references
(redacted here), source manifest/commit and dirty status, artifact SHA256/build
identity, OS/tool/database versions, native service UID/GID/config/ownership,
exit/result/skip counts, durable log paths and before/after boot IDs when relevant.
Record failures and corrective reruns separately. Evidence publication does not
itself close the release or support-matrix gates.

### Documentation-only validation — 2026-11-27

`git diff --check -- README.md docs/native-installation-acceptance.md
docs/v1-ticket-107-evidence.md` exited 0. A separate Python read-only check of
those three files confirmed final newlines and no trailing whitespace, and
resolved every local Markdown link in the new ledger; exit 0. The separate check
includes the untracked new file. These checks establish documentation hygiene
only; no build, product lint, database/browser test or native runtime was started
by the documentation agent.
