# #109 — direct upgrades, rollback and bounded shutdown

**Candidate A passed the corrected host suite. On both Debian and FreeBSD, 10 of 23 historical tags completed direct migration in both modes; 13 refused pending workflow review.** Both PostgreSQL 16.16 guests verified RC1 rollback and measured foreground shutdown controls. Loaded shutdown under the native service managers remains unverified. [Issue #109](https://github.com/freefsm-project/freefsm/issues/109) covers OPS-03, OPS-04, BAK-03, AUTH-05 and TEST-05 of [#18](https://github.com/freefsm-project/freefsm/issues/18).

## Candidate identity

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
| Remaining 13 tags | Both modes refused **before migration 044**. No HTTP response or change in public row/sequence hashes or durable files was observed. The unmodified exports contain **19 workflow definitions** for v0.1.0 and v0.2.0; **20** for v0.3.0–v0.4.3 (including Invoiced). Explicit user review of each source snapshot is pending. **No mappings were applied.** |

Independent authorization review covered all 11 initial completions and the four additional positives. Eight initial pre-055 sources preserved the two identities with memberships unassigned; only the actual legacy Administrator could approve transition. The 189 protected grants matched an independent scope oracle; no nonprotected grants or reviewed activation were invented. Initial source comparators correctly retained their nonzero exits for missing reviewed decisions. Four paired positives separately matched the same pending-state oracle. Both untagged 075 histories preserved the 189 protected grants and the expected prerequisite changes; the PDF/Delivery fixture retained all 194 existing nonprotected grant tuples. Role audit identities can be generated independently across lanes; within each lane they survived rerun.

The original PDF startup rerun **failed** strict comparison (two attempt counts changed; four events added). A separate three-copy control preserved both queued Deliveries and their original events across repeated explicit migrations and worker-gated startups. With dispatch enabled, the unchanged migration ledger accompanied one retry per Delivery and six new events. This demonstrates worker activity under ordinary startup; it does not turn the original comparison into a pass. Focused tests also exercised unsupported sources, missing/wrong credential keys, insufficient privileges and partial failure before traffic/worker admission. Native evidence for these cases is missing.

The private 39-fixture index SHA-256 is `ca0e319a25b022d8e2e716af9a1152eef3be5006558617f9a7ee081831eecb90`; the separate 17-control index is `80b374a2be71b40a2c9ecb2a66f804cd7c30319d999bfbdbc0a25e61675dde65`; the 13 workflow inventories are `1d901589a409877b0df08822103d06fc5109680e59b6cc492f0fdaa854735dcb`. The historical inventory of **126 randomly named fixture databases and 124 restricted login owners** was preserved. None of those owners had superuser, database-creation or role-creation authority. The corrected suite used a new disposable cluster.

### Native direct upgrades and independent comparison (AC 1–4, 10)

On **each** target, v0.1.0–v0.4.3 (13 tags) refused before migration 044 in explicit and startup modes; no mappings were applied. The ten tags v0.5.0–v0.7.0 completed in both modes, including **two partially populated sources per OS** (v0.5.0 and v0.5.1). The retained sanitized `audit-projections/native-lanes.json` covers all 92 lanes (23 tags × 2 OSes × 2 modes); SHA-256 `9e0c2b8e5a80f1fe6fa137320c06eff881ca5c7a9e5d38a8ea62eac3c2a5889d`.

Independent comparison matched the named projections on all **40 completed lanes**, with stable first-to-repeat captures. Each preserved the two original identities in pending, unassigned memberships and the expected 189 protected grant/scope tuples. The original source comparisons exited 1; the same-generation rerun comparisons exited 0. For **all 20 completed explicit/startup pairs**, the aggregate digest differed across the same **15 tables**, with equal row counts and identical sequences. The sources had no captured history rows and only one settlement-projection record per lane. These controls do not establish whole-database equality, preservation of populated history or full settlement behavior, or an authenticated post-cutover authorization decision.

**Final native custodian disposition.** On read-only FreeBSD copies of v0.5.0 and v0.5.5, the custodian reproduced both original mode digests and found differences in **19 of 164 columns** examined in the affected tables for each pair. The other **18 OS/tag pairs have no qualified column receipt**. The relational checks below supplement the original comparisons; their outcomes do not replace the raw differences.

| FreeBSD fixture | Relational checks | Migration ledger, inherited / new per mode | Disposition |
|---|---:|---:|---|
| v0.5.0 (partial source) | 620 matched, 0 failed | 47 / 123 | Only receipt bound to the original captures that completed without a resource-guard event. Approval is limited to the checked relationships on this fixture. |
| v0.5.5 | 632 matched, 0 failed | 53 / 117 | Helper exit 0, but sustained swap I/O triggered the guard. Retained as an observation only. |

Both fixtures had empty `job_assignments` populations; both destinations also had empty `job_notes_reviews`. Generated `job_notes_history` primary keys did not match (one exclusive to each mode); the comparison aligned notes by their original source Job. Neither empty populations nor that alignment prove raw key equality. Original receipts and guard events remain in `audit-projections/`, including `column-ledger.json` and `custodian-disposition.json`.

**Debian v0.5.5 authorization verifier:** the original checker returned `[1, 1]` (first run, repeat) in **both** explicit and startup modes. Each invocation stopped with `FileNotFoundError` at line 12 of `legacy-auth.py`, before it could deliver a grant verdict. Those four failed checks remain recorded separately from the independent comparison of retained identities and grants.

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

**Loaded restore and closeout:** the native loaded-restore attempt did not establish the required interruption barrier. It provides no qualified recovery-first result. No native process remained at final custodian closeout. Still open are the 13 workflow reviews, the remaining column comparisons, authenticated post-cutover decisions, loaded manager/child shutdown and restart reconciliation, and recovery after a verified destructive interruption. The fixture-only approval above does not close these gates.

| AC | Host observation | Required native observation still missing |
|---|---|---|
| 6 | [Stop contract](../deploy/README.md#stopping-the-service): 30 s from first signal to exit, 35 s manager allowance. Admission, stalled uploads, worker claims, startup/migration signals and stalled diagnostic writers exercised. The unmodified stalled-writer baseline did not finish as intended. | Combined HTTP/upload, SMTP Delivery and background work under systemd and rc.d, with measured signal-to-exit timings. |
| 7 | Clean exit 0, exhaustion 124 and forced SIGINT/SIGTERM 130/143 distinguished; file commit boundary and PostgreSQL-tool descendants exercised. | Manager vs process outcomes, durable acknowledgments and post-restart reconciliation under load. |
| 8 | Interrupted restore, repeated rollback, unsupported-build recovery before migration and fencing of stale tool descendants exercised. | Native destructive interruption and coherent DB/files after supported and unsupported restart. |
| 9 | File publication rechecked authority at commit; injected audit failure rolled the mutation back. | Native authenticated denial, concurrency and immutable audit observations. |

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
