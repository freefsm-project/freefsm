# #109 AC5–7: native rollback and shutdown

**2027-01-01 evidence review.** [#109](https://github.com/freefsm-project/freefsm/issues/109)
and [#18](https://github.com/freefsm-project/freefsm/issues/18) (OPS-03,
OPS-04, TEST-05) govern these [qualification checks](qualification.md).
The results cover Debian 13 and FreeBSD 14.5 with PostgreSQL 16.16 on
isolated synthetic installations. Except for the separate AC5 rerun, the
results and hashes below cover development cross-builds of
`3d8672b8822e5db2b981e177a6b577fcfffab8d5`, frozen manifest SHA-256
`4f5b7b7ed34b5071e6cf822f0385c52031e6f3827c384dafeaf690e9add65723`.
The application binaries remained identical across the last three freezes.
Only the revised FreeBSD manager measurements count here: the template
now waits for supervisor reaping with `pwait -r`.

| SHA-256 | Debian | FreeBSD |
|---|---|---|
| Candidate application | `d8be3f0b42289bce63571483b41d4560b31a6914db913314a7a6bc7ec7e09dfd` | `0d5624ab9068f67c6bdd390c55c68d67b93b863f4287f1b7ea83123c67734d8d` |
| Candidate service template | `79b3ed821491bf2a30c199bba64414d9d0bec5bac3fb53b91ae8669c1ce5e697` | `12351d2c1f447eb6473dbf6a6fe104a8b56e7d05254528c2ff5cb32fd4335cfd` |
| v0.7.0 service template | `ceb4372846da2d2ec35772f3d079e56fba303d82506cde09742c5daab93cb577` | `c071401d9b431d7ec0c10c8df2575fee1a38a1d9ee2cd378f480b16e3024fce8` |

## AC5 — Passed: cold rollback

After candidate-only writes, a third destination matched the stopped
pre-upgrade generation before the previous binary started. Fresh logins
confirmed the original links, balances and File bytes; candidate writes
were absent. This rehearses cold rollback only. It makes no claim about
down-migration, mixed versions, zero downtime or encrypted product restore.

| Scope | Observation | Receipt SHA-256 |
|---|---|---|
| Debian systemd, fresh v0.7.0 | Adapted runtime units with automatic restart disabled. Candidate and previous stops returned 0 in 317 and 465 ms. Original Invoice and File, $25 settled and $75 due. | `05d6e04c7ce6f1d07bbfcbe24cd0b95ce9ffdb5a9f12db57326d2534bd5fa7e7` |
| Debian foreground, matching v0.5.7 → v0.7.0 | Two Asset–Job links, two Invoice links, two exact downloads, $60 and $100 due, zero settled. | `c765fd7cd11faa682f2933541625b5af25e98de68c87d96459fe5b6e3c9cbe8b` |
| FreeBSD foreground, same predecessor | Same checks passed. Both service template hashes verified; installation of the old definition unobserved. | `dc9bbb859bd1099f95534e78a6462fe40db81e46a18b06ae0aabafd149d32116` |

**FreeBSD rerun, 2027-01-01.** [Independent verification of `freebsd-matching-rollback-003`](acceptance.md#freebsd-cold-rollback--passed)
covered the [rollback procedure](../../deploy/native-upgrade-preflight.md)
for the matching v0.5.7 → v0.7.0 predecessor. Both reviewed candidate
copies remained separate. A third cold destination matched the original
inventory exactly. Checks verified the staged, disabled v0.7.0 rc.d definition,
binary, configuration, override and metadata after cold inventory before
PostgreSQL startup, before foreground launch and after stop.

The old foreground process ran under the verified effective identity with
the restored configuration. Login returned 303. Two Asset–Job links, two
Invoice links, 6,000 and 10,000 cents due and two byte-exact downloads
matched. Candidate writes were absent and business rows unchanged. Stop
took 29 ms (exit 0). The legacy script was never invoked; no live service
registration or manager operation was tested. Its stop action can signal
an unchecked PID from a stale pidfile. Do not use a numeric PID fallback.

The run recorded nine clean exits, 22 snapshots and six clean checksummed
PostgreSQL stops. The guard stayed clear. Driver, shutdown and QEMU exited
0. Closeout reverified the source, removed the clone and confirmed idle
state under lock.

## AC6 — Passed: simultaneous load

The [predeclared stop contract](../../deploy/README.md#stopping-the-service)
allows **30 seconds from first SIGTERM or SIGINT to application exit**,
including diagnostics, and **35 seconds from manager stop request** for
manager completion. Times below are milliseconds rounded up from the
foreground TERM request or manager request. They bound elapsed time;
signal delivery was not timestamped. The service templates used isolated
identities and private diagnostic capture.

| Scope | Intake refusal | Application exit 0 | Manager return 0 | Receipt SHA-256 |
|---|---:|---:|---:|---|
| Debian foreground | 80 | 1,145 | — | `1a8f8eaef3fbfcb2103aafb3e5cea6fe9b861a2739bfef33f7fa059fdbd2827e` |
| Debian systemd | 186 | 1,300 | 1,376 | `cb97d643e5255bf02cb1ca0158bcca452a3489e05f8db5c3248f57fa44cc895e` |
| FreeBSD foreground | 17 | 706 | — | `cb35495918d4f15d164b35c8be27b327dcb7da5c6aebbf1aec69f60f1b02b57a` |
| FreeBSD rc.d | 320 | 1,384 | 1,439 | `65ac84472e35e831d110458fb75f9d78f8888e9f84e1fcafb4d1448b8f27ad3c` |

All four witnessed a blocked write, partial upload, Delivery waiting at
SMTP DATA and running export together. Intake refusal preceded observed
exit. Each application reported clean completion. The FreeBSD supervisor
separately exited 1 within 1,387 ms, consistent with
[daemon teardown](https://github.com/freebsd/freebsd-src/blob/release/14.5.0/usr.sbin/daemon/daemon.c#L813-L821).

The blocked write left no change or receipt. Two acknowledged Files survived,
the partial upload was removed and no new pending Delivery claim appeared
before restart. The export reached Ready with two rows after restart.
The ambiguous Delivery lease expired; a distinct retry failed temporarily
and requeued. SMTP acceptance remains unknown.

## AC7 — Passed: exit status, diagnostics and restart

The clean stops above, startup faults below and loaded foreground kills
exercise separate conditions. Each startup fault produced the indicated
application diagnostic, then restarted to setup and stopped cleanly.
Manager returns were 0 even when the application exited nonzero.
Times are upper bounds in milliseconds, rounded up.

| Startup barrier | Application exit / diagnostic | Application ms | Manager ms | Receipt SHA-256 |
|---|---|---:|---:|---|
| Debian foreground | 124 `bound_exhausted` | 29,915 | — | `65215dedeb405db505038fc3c61e2d1b5e62c327c390bbca870f49e709f743a6` |
| Debian systemd | 124 `bound_exhausted` | 29,818 | 29,901 | `67aefe291e6211ede5fde434246ef79b78da80e4580a46d56867b64de4b48f22` |
| FreeBSD foreground | 124 `bound_exhausted` | 29,925 | — | `3d33f68f09ef8f2f515bd84fb755339e862897e931adac913aaa1bc15ebd5aa7` |
| FreeBSD rc.d | 124 `bound_exhausted` | 29,802 | 30,558 | `f226fe5b9d8e8128c31e7751b9daca6102a4946b509dbc356037745ea4538d4f` |
| Debian foreground, second INT | 130 `forced` | 59 | — | `bbb404ae3339c774fc5827fdb14f44d6eb03c0f7da21ba8d31480e456c5c649b` |
| Debian foreground, second TERM | 143 `forced` | 237 | — | `133d6ea39a511d65673cb40caa4226ceda8a58762758305e2ba3fb8a4d886fe7` |
| Debian systemd, second INT | 130 `forced` | 495 | 657 | `12cf625985a6d1f616e959748914d37f15443c2bb815afdcc74080c67acff1e6` |
| Debian systemd, second TERM | 143 `forced` | 422 | 515 | `9008d9f8f8129cba46a98272373adc8b7b1476a97a09169053da9e99ef046de7` |
| FreeBSD foreground, second INT | 130 `forced` | 37 | — | `c8fc67108bccda51237a25106846452105858b2d3482d0c00a97c7e5211e55c2` |
| FreeBSD foreground, second TERM | 143 `forced` | 197 | — | `8c692a5bb8d31fc1c9a17d1b05e20bdd464e1a1343e29d9239a3f885d8193549` |

For rc.d exhaustion, the application exited 30,468.302270 ms after the
manager request. Its 29,802 ms bound starts at the last verified empty
pipe read before the pre-signal marker, 666.492260 ms after that request.
The supervisor exited 1 within 30,490 ms of the request. Earlier rc.d
attempts failed stop confirmation or timing checks and receive no credit.
The observer cannot safely target the same non-child process for a second
FreeBSD managed signal. No such result or loaded deadline/second-signal
result is claimed.

**Loaded SIGKILL.** The foreground child died by signal 9 within 42 ms
on Debian (`713d20a6d834e5cf0656d469784565dcba2bf92e0267199a4df7a301e1427314`)
and 45 ms on FreeBSD (`2b549b5bd91f701a9d111b1800f11c2dcb89657bb5014c1fe22d6fa0a9c02b81`).
SIGKILL cannot emit an application shutdown diagnostic. Intake refusal
was sampled after observed exit. Both acknowledged Files survived and
the blocked change rolled back. Restart removed the retained partial
upload, replayed the interruption, completed the two-row export and
allowed a distinct Delivery retry after lease expiry. No abandoned lock
prevented recovery. These observations do not establish destructive
restore ordering (AC8).

### Excluded result: Debian paired access

`linux-matching-paired-001` failed at `explicit_activate.clean_exit`
(receipt SHA-256 `13590f83cfa59a4032f00a01ecb9cccc5cf3badbf07b57bb33d478d10e36db8e`).
The driver exited 1. Guest shutdown and VM exit were 0 and closeout
verified. The combined assertion retained no individual application
status, forced-stop flag or diagnostic cause. It cannot establish a
deadline breach or identify a product defect.

The instrumented `linux-matching-paired-002` recorded eight exits 0,
none forced, with the corresponding stop in 47 ms (receipt SHA-256
`afa9739b9021e1ab26cf333e0483e1bcb7da86b9758a21cf689a7793f988b168`).
The original failure remains unexplained and excluded from acceptance.
