Deploy
==========

## Prerequisites

- PostgreSQL 16+
- Matching-major `pg_dump` and `pg_restore` on the service's PATH (PostgreSQL client package)
- FreeFSM binary (build with `make build`)

Startup checks the database major (minimum 16) and requires both `pg_dump` and
`pg_restore` to report that same major on the **service's** PATH before migrations
or bootstrap. A missing or mismatched tool stops startup with installation
instructions. Recovery of an interrupted restore still runs first, preserving
the existing recovery ordering. PostgreSQL 16+ is the minimum-version contract,
not a declaration that every later major has been release-validated.
See the [current evidence ledger](../docs/v1-ticket-107-evidence.md) for supporting
observations and remaining gates.

For an existing installation, follow the [native upgrade and rollback
preflight](native-upgrade-preflight.md) before replacing the binary.

## Stopping the service

The application has **30 seconds from the first SIGTERM or SIGINT to process
exit**, including signals during startup recovery or migration. It stops
admitting requests and worker claims, cancels outstanding work, and waits for
handlers, workers and cleanup under that same bound. A clean service stop
exits 0. Cancellation accompanied by another failure (such as cleanup) exits 1.
An interrupted, unfinished one-shot command also reports failure.
Bound exhaustion exits 124; a second termination signal forces immediate exit
(130 for SIGINT, 143 for SIGTERM). Forced and timeout diagnostics to service
stderr and the configured application log are independently best effort. SIGKILL
cannot produce an application diagnostic. Give the application its full stop
interval before external escalation.

A lost response is not evidence of a failed commit. On restart, interrupted
destructive restore is resolved before migration, workers or ordinary access;
durable worker claims use their existing recovery rules. Before retrying,
reconcile records and operation receipts, check export status and review
Delivery attempts and leases. An interrupted SMTP handoff can remain ambiguous.

## Intended release support matrix

The finite intended release support declaration is **finalized (2026-12-07)**:

| Operating system | Architecture | PostgreSQL server | Backup/restore clients |
|---|---|---|---|
| Debian 13 | amd64 | 16 | Matching-major `pg_dump` 16 and `pg_restore` 16 |
| FreeBSD 14.5 | amd64 | 16 | Matching-major `pg_dump` 16 and `pg_restore` 16 |

Exact OS, server and client patch versions are recorded execution evidence, not
additional support targets or guarantees for every patch version. PostgreSQL
16+ remains the minimum capability contract; later majors are not included in
this release support declaration. PG17 client rejection against PG16 is negative
compatibility evidence, not PG17 server qualification.

The [public #107 qualification](https://github.com/freefsm-project/freefsm/issues/107#issuecomment-7565525741)
records the downloaded `v1.0.0-rc.1` artifacts (commit `e25e34cd7bda74d2264269419744f260dee2e85d`),
native runs on both targets with PostgreSQL 16.15, commands, checksums and retained
failures/skips. [#107 closed after publication](https://github.com/freefsm-project/freefsm/issues/107#issuecomment-7565541040).
That result covers this prerelease and ticket; the separate [#94 restore/session/mail
qualification](https://github.com/freefsm-project/freefsm/issues/94) remains open.

## Startup configuration

Application loading preserves existing process environment values, then fills
unset variables from an explicitly selected `-config` file, then from `.env` in
the process working directory. An explicitly set empty value is still present
and is not replaced by a file value. An absent implicit `.env` is allowed;
unreadable or malformed explicit/implicit files fail with sanitized diagnostics.
Keep both files outside upload and state trees, including resolved paths.
Use regular, singly linked files owned by root or the account running FreeFSM,
with mode `0600`, or `0640` when the file's group is the process's effective
group. Restrict membership of that group to trusted readers. Linux installs
a root-owned `0640` file with the group selected by systemd `Group=`;
FreeBSD installs a service-owned file
mode `0600`. Supplementary groups and root privileges do not bypass the check.
From a root shell, run maintenance under the configured identity (for example,
`sudo -u freefsm -g freefsm /usr/local/bin/freefsm -config /etc/freefsm.conf ...`
on Linux). Substitute the installed user, group and config path as needed.
Do not relax file permissions to run the CLI.

For the following settings, defaults apply only when the variable is unset:

| Setting | Default | Accepted explicit value |
|---|---|---|
| `FREEFSM_DB_PORT` | `5432` | Integer from 1 through 65535 |
| `FREEFSM_MAX_UPLOAD_SIZE` | `26214400` | Positive integer bytes, at most `9223372036853727230` (reserves multipart overhead and an overflow-detection byte) |
| `FREEFSM_LOG_LEVEL` | `info` | Exactly `debug`, `info`, `warn` or `error` |

Explicit empty or invalid values for these settings fail startup rather than
silently selecting a default. Diagnostics name the setting without echoing its
submitted value.

Both shipped services pass `-config` to the same application dotenv parser.
Linux uses `/etc/freefsm.conf`, root-owned and selected-service-group readable
(0640), with working directory `/`; FreeBSD retains its existing configuration
path and service behavior. Existing Linux installations require the
[reviewed migration](linux-config-migration.md): old systemd EnvironmentFile
quoting and precedence must not be silently reinterpreted. Independently audited
development evidence now verifies shared-parser parity in both actual native
service contexts: double-dollar, single-dollar, quoted hash, quoted space and
inline-comment cases passed, as did environment-over-file precedence across
restart and reboot. See the [development evidence ledger](../docs/v1-ticket-107-evidence.md)
for exact source identities and scope. Earlier parser divergence and failed
attempts remain historical evidence; these bounded results do not establish
published-release acceptance.

### Native configuration and restart drill

Use a disposable installation on **each** native target. Use loopback clients,
local PostgreSQL, no real provider credentials, and block external egress.
Use `systemctl restart freefsm` on Linux or `service freefsm restart` on FreeBSD.
Check the actual application listener and a fresh HTTP request after restart;
the service manager accepting a start request is not a readiness check.

1. Use distinct unused loopback ports for `FREEFSM_ADDR` in the restricted
   service file and a temporary service environment override. Restart and check
   only the environment-selected port answers. Remove the override, restart,
   and check the file-selected port. Do not dump the service environment.
   On this disposable instance, try an already occupied loopback port: startup
   must report a bind failure without starting background workers or serving
   requests. Before binding, startup completes recovery, preflight and migrations,
   verifies installed state, replays pending activity and opens admission.
   A subsequent bind failure **leaves admission open**. Keep other processes
   stopped, restore the available port and restart.
2. Stop the disposable service. Make its selected file unreadable by its
   **service user** (a root-only copy suffices). Attempt startup and check no
   application listener appears. Restore the installed ownership and mode
   before restarting. Repeat with a readable disposable copy containing an
   invalid nonsecret `FREEFSM_DB_PORT`; correct it before continuing. Record
   only the failure category and listener result, not config or log dumps.
3. Complete setup, sign in, note the acting account, and open an unsubmitted
   guarded edit. Change only `FREEFSM_SESSION_SECRET` and restart. Check the
   unexpired database-backed session still identifies the same user, a revoked
   or unrelated invalid token is denied, and submitting the old guarded edit
   requires review without changing the record. Refresh the form. This secret
   protects save history and intent; to revoke a session, use session revocation.
4. Change only `FREEFSM_SETUP_TOKEN` and restart. Revisit setup and attempt
   setup with the new value on this already-initialized database. Verify no
   new administrator or company was created and the original login still works.
5. With optional providers unused and background mail unable to leave the host,
   observe the service during startup and a recorded idle interval. Check
   outbound connection attempts (including blocked ones) for update or
   telemetry destinations separately from local database/HTTP traffic. Record
   the target, binary identity, duration, counts and result; a bounded
   observation applies only to that run. Do not collect traffic payloads.

## Build

The Makefile is written for **GNU Make**. On FreeBSD, install `gmake` first:

```sh
# FreeBSD
sudo pkg install gmake

# Build on both Linux and FreeBSD
gmake build
# or on Linux
make build
```

After building, record the binary checksum:

```sh
gmake checksum
```

This records the local artifact's identity; it does not verify a published
release. The target selects the first available tool: `sha256sum`, native
`sha256 -q`, then `shasum -a 256`. A hashing failure is reported directly, without
retrying with another tool. See the per-target verification procedure below.

## Setup

### Whole-instance backup and recovery

The protected Administrator Role can create and restore encrypted whole-instance
archives at **Settings → Backup**. Other product Roles
do not gain this authority. Deployment Operators retain responsibility for host
configuration, dependencies, infrastructure backups and recovery storage.

`make build` / `make compile` declare clean exact tagged builds as releases and
other builds as development, retaining the available commit. Development includes
dirty, untagged and unidentified `go run` builds and supports backup and restore.
The page and archive manifest explicitly identify development. All restores must
match the trusted-local schema fingerprint and inventory; archived schema SQL is
never executed. Between releases the exact version **and commit** must also match.
Archives without a build kind are accepted only as valid legacy release identities.
Older binaries with strict manifest readers reject new manifests; use an updated
binary to read new archives. Startup recovery runs even when build metadata is
invalid; never change the DSN or upload root during incomplete recovery.

Set `FREEFSM_STATE_DIR` to persistent local storage owned by the service user. Its
default is a `state` sibling of `FREEFSM_UPLOAD_DIR`: `/var/lib/freefsm/state` on
Linux or `/var/db/freefsm/state` with the FreeBSD default. State and uploads must
be disjoint, non-symlink directories. All processes for one instance must share
the same state directory and filesystem locking; network/distributed storage is
not a supported coordination mechanism. The directory is private (0700), and
contains permanent lock files, email-disable state, generation markers and the
external recovery journal. Never delete lock files or recovery evidence manually.

Recovery runs before upload-root creation, migrations, clients or workers. A
failure blocks startup and retains maintenance and evidence. Investigate the
operator-facing startup error and restore storage availability before restarting.
The existing application database role must own the application-only public
schema and have CREATE privilege on its database; neither superuser nor CREATEDB
is needed. Tools must match the server major version.

Allow disk space for the encrypted transfer, decrypted staging, a complete local
database/file rollback copy and replacement output, plus a 256 MiB free-space
floor. Rollback copies are private but deliberately **not password encrypted**:
crash recovery must work without the archive password. Protect this persistent
storage with host controls. Needed recovery material has no expiry. Ready and
terminal transfer artifacts expire after one hour; active downloads retain their
file until closed. This is not a retained backup library.

Use the dedicated `/settings/backup` location in `linux/freefsm.nginx.conf` on
Linux or FreeBSD. It disables upload/download buffering, allows up to 16 GiB plus
archive overhead, and grants six-hour transfer timeouts. Application transfer
deadlines are raised only for upload/download before CSRF processing; ordinary
attachments retain their limits. Keep headers, bodies and cookies out of proxy
and tracing logs: operation status capabilities and passwords travel only there.
Status is POST-only and can report completion after sessions expire, but cannot
authorize downloads or mutations. Multi-process deployments need sticky routing
for this temporary in-memory transfer/status lifecycle, even though maintenance
and recovery locks coordinate across all processes.

The destination protected Administrator reviews the displayed source name,
capture time and build identity, re-enters their **destination account password**, and confirms the
destination company name. The separate archive password unlocks the archive.
Restore replaces the application database contents and uploaded files, including
the source accounts and database-backed encrypted SMTP settings. It keeps the
destination database connection and credentials, service identity, config file,
upload and state paths, session secret, setup token and operator key ring.
Preserve the archive password and compatible provider keys outside the archive.

After restore, log in afresh with a restored account. Email remains persistently disabled
across restarts until an Administrator uses the dedicated enable action in
Settings. Review restored SMTP credentials and eligible pending/retry work first.
For a rehearsal, keep outbound delivery blocked and leave email disabled. See
the [credential lifecycle drill](../docs/mail-map-integrations.md#operator-keys-and-credentials).

The 1 GiB Chromium/nginx acceptance run passed on 2026-10-05, including native
download, upload, review, restore, restored-account login and recovery cleanup.
See [browser acceptance results](../docs/backup-browser-acceptance.md) for sizes,
timings, peak memory, storage use and reproduction steps. This validates the
integration harness with injected release identities, not a genuine tagged
release artifact. Core engine measurements are in `internal/backup/README.md`.

The real PostgreSQL handler round-trip regression is
`TestBackupHTTPRoundTrip` in `internal/handlers/backup_integration_test.go`. It
uses two disposable databases and distinct non-superuser, NO-CREATEDB roles,
real migrations and sessions, different roots/settings/accounts, CSRF, fresh
password checks, metadata/destination review, `.age` transfer, session expiry,
restored-account login and explicit email enablement. Run it with
`FREEFSM_BACKUP_TEST_ADMIN_URL` pointing at a disposable trust-authenticated
cluster. `TestBackupHistoricalDomainRoundTrip` in
`internal/handlers/backup_history_integration_test.go` also exercises populated
settlement, conversion and delivery history across restore, including reversals,
conversion cycles, immutable delivery snapshots and provider evidence. It uses
the same disposable-cluster environment variable.

The executable startup and host-recovery tests in
`cmd/freefsm/installation_integration_test.go` also provision isolated databases.
Keep `FREEFSM_TEST_DATABASE_URL` on the normal application test role and set
`FREEFSM_INSTALLATION_TEST_ADMIN_URL` to an administrator on the same owned,
disposable, trust-authenticated cluster. This URL is used only by the test fixture
to create/drop its databases and roles; it is not passed to the production
executable. Each executable runs with a newly generated role explicitly verified
as NOSUPERUSER, NOCREATEDB, NOCREATEROLE, NOREPLICATION and NOBYPASSRLS. For older
harnesses, an unset installation-admin URL falls back to
`FREEFSM_TEST_DATABASE_URL`, which must then support fixture provisioning.
Enable the persisted installation browser journey with `BROWSER_TESTS=1` and the
browser executable/Node module configuration described in the browser test docs.

After first start, visit `/setup` on your server and enter the
`FREEFSM_SETUP_TOKEN` from your config to create the first admin account. The
token is required at every startup, so retain it in the config and protect it
like a secret. It is accepted for setup only while no users exist.

### Host-local existing-Administrator recovery

Run the installed binary as the service account, using the same configuration,
database and persistent state directory as the instance. Host access does not
create a product Role. `-recover-admin EMAIL` resets only an existing **enabled**
Administrator; it never bootstraps, creates, enables or promotes a user. Normal
service startup and recovery must use the same state directory so admission and
operation locks coordinate across processes.

Supply the temporary password twice, as two matching newline-terminated lines
on standard input. Do not put it in command arguments or environment variables.
For a legacy root-only Linux systemd EnvironmentFile, first complete the
[reviewed parser migration](linux-config-migration.md); do not copy its syntax
blindly into `-config`. If a separate recovery configuration is required, make
a temporary restricted copy readable by the service user:

```sh
sudo install -o freefsm -g freefsm -m 600 /etc/freefsm.conf /run/freefsm-recovery.conf
```

Use a working directory accessible to the service account, such as `/`, before
invoking recovery. The application also checks the working directory's `.env`;
an inherited unreadable directory such as `/root` correctly fails configuration
loading even when `-config` names a readable file. Avoid unintended local `.env`
files. In Bash with tracing disabled, use non-echoing prompts:

```bash
set +x
cd / || exit 1
IFS= read -r -s -p 'Temporary Admin password: ' password; printf '\n'
IFS= read -r -s -p 'Confirm password: ' confirmation; printf '\n'
printf '%s\n%s\n' "$password" "$confirmation" |
  sudo -u freefsm /usr/local/bin/freefsm -config /run/freefsm-recovery.conf \
    -recover-admin admin@example.com
unset password confirmation
sudo rm /run/freefsm-recovery.conf
```

Run as the service identity so newly created recovery state retains the correct
ownership. Securely supplied equivalent environment settings also work. On FreeBSD use
`-config /usr/local/etc/freefsm.conf`; the installer makes this file service-owned
mode 0600. A root-readable restricted input file containing the two lines can
also be redirected into the command; protect and remove it when finished.

The command reconciles pending restore recovery, acquires the instance operation
lock, drains admitted requests/workers, reads current Admin identity and password
policy under database locks, then commits the password, forced-change flag,
revocation of all browser/mobile sessions and recovery links, ordinary activity,
and host-attributed immutable audit together. The shared protected audit ledger
records the host UID and recovery target, with no Product User actor, effective
Role or product permission scope assigned to the operator. No plaintext password
or credential hash is recorded in the event. Failure of either audit write rolls back
all account effects. Concurrent instance operations are rejected. A normal
policy/target failure releases maintenance; a failed maintenance drain stays closed
until startup recovery reconciles it. The command exits without starting HTTP,
workers, seed data or migrations. After success, the Admin must use browser login
and replace the temporary password before product access; old tokens remain invalid.

Use a password satisfying the saved company policy (bcrypt maximum 72 bytes).
Recovery requires an initialized, migrated installation. It does not supply a
way around disabled accounts, missing migrations, inaccessible storage or database
credentials. For an uncertain commit result, inspect account state before retrying.

## Linux (systemd)

1.  Create the `freefsm` user:
    `sudo useradd --system --user-group --create-home --home-dir /var/lib/freefsm freefsm`

2.  Choose a verified Linux artifact for the host architecture, or prepare the
    source build prerequisites above.

3.  Install the binary, service and config from the selected artifact:
    `sudo make install-linux-prebuilt ARTIFACT="/absolute/path/to/selected artifact"`

    For a source installation instead, `sudo make install-linux` retains its
    existing compile-then-install behavior.

    The installer creates service-owned log, upload and persistent-state roots;
    state is mode 0700, other writable roots mode 0750. Application config is
    root:selected-service-group mode 0640; reviewed dotenv contents survive
    reinstall. See [migration and staging ownership](linux-config-migration.md).
    `DESTDIR` stages installation without
    contacting systemd. The default identity is `freefsm:freefsm`; the installer
    renders the unit's User/Group consistently with the selected
    `SERVICE_USER`/`SERVICE_GROUP`.

4.  Edit `/etc/freefsm.conf` with your database credentials and session secret.

5.  Reload unit definitions and start the service:
    `sudo systemctl daemon-reload`
    `sudo systemctl enable --now freefsm`

6.  (Optional) Set up the Nginx reverse proxy:
    `sudo cp deploy/linux/freefsm.nginx.conf /etc/nginx/sites-available/freefsm`
    Edit `/etc/nginx/sites-available/freefsm` — replace `example.com` with your domain.
    `sudo ln -s /etc/nginx/sites-available/freefsm /etc/nginx/sites-enabled/`
    `sudo systemctl reload nginx`

## FreeBSD (rc.d)

1.  Install prerequisites:
    `sudo pkg install gmake`

2.  Create the `freefsm` user:
    `sudo pw useradd freefsm -s /usr/sbin/nologin -d /var/db/freefsm -m`

3.  Choose a verified FreeBSD artifact for the host architecture, or prepare the
    source build prerequisites above.

4.  Install the binary, service and config from the selected artifact:
    `sudo gmake install-freebsd-prebuilt ARTIFACT="/absolute/path/to/selected artifact"`

    For a source installation instead, `sudo gmake install-freebsd` retains its
    existing compile-then-install behavior.

    The service is installed in `/usr/local/etc/rc.d/freefsm`. The live config is
    service-owned mode 0600; reinstall preserves its contents and tightens legacy
    permissions. State is mode 0700, uploads/logs mode 0750, and their required
    directories are service-owned. If upgrading an installation with the old
    `/etc/rc.d/freefsm` path, stop it and review/relocate that script first; the
    installer refuses to leave duplicate boot services. Custom service identities
    require matching `SERVICE_USER`/`SERVICE_GROUP` installer values and rc.conf
    `freefsm_user`. `DESTDIR` supports disposable staging of this FreeBSD target.

5.  Add to `/etc/rc.conf`:
    `freefsm_enable="YES"`
    `freefsm_config="/usr/local/etc/freefsm.conf"`

6.  Edit `/usr/local/etc/freefsm.conf` with your database credentials and session secret.

7.  Start the service:
    `sudo service freefsm start`

### Prebuilt installation and staging

The explicit `install-linux-prebuilt` and `install-freebsd-prebuilt` targets
require `ARTIFACT`: a readable, nonempty regular file. They check that input before
writing destination files, install its exact bytes as mode 0755, and reuse the
platform configuration and directory installers. They never compile, execute the
artifact, or contact service managers. This file check does not verify a release
checksum or OS/architecture; verify those separately before installation.

Both targets accept quoted paths containing spaces, `DESTDIR`, `SERVICE_USER`,
and `SERVICE_GROUP`. For disposable staging as the current user:

```sh
make install-linux-prebuilt ARTIFACT="/absolute/path/to/selected artifact" \
  DESTDIR="/absolute/path/to/staged host" \
  SERVICE_USER="$(id -u)" SERVICE_GROUP="$(id -g)"
# On FreeBSD use gmake and install-freebsd-prebuilt.
```

Reinstall replaces the binary and supplied service definitions while preserving
live configuration and existing persistent data. Activation remains a separate
operator step. The original `install`, `install-linux`, and `install-freebsd`
targets remain compile-based.

## Per-target release verification

Linux and FreeBSD executables target different operating systems and are not
expected to have identical bytes. Verify **each downloaded artifact against its
own published SHA256**, using the release's exact OS/architecture filename. On
Linux use `sha256sum <artifact>`; on FreeBSD use `sha256 -q <artifact>`. Compare
that result with the checksum published for that artifact. A locally calculated
checksum without a published value is an identity record, not release verification.
The [intended release support matrix](#intended-release-support-matrix) is
finalized. For `v1.0.0-rc.1`, use the [published release assets](https://github.com/freefsm-project/freefsm/releases/tag/v1.0.0-rc.1)
and the #107 qualification report linked above.

For source builds, install the pinned ent and templ generators and Go version
listed in the root README, check out the intended tag, and run `make build`
(Linux) or `gmake build` (FreeBSD). Record `git rev-parse HEAD`, `git status
--porcelain`, `go version`, `go version -m dist/freefsm`, and `make checksum`
(`gmake checksum` on FreeBSD). Generated files must be present before running
`make lint` or the database-backed `make test` in a fresh checkout. A development
build does not replace execution of the actual versioned release artifact.

Native installation acceptance additionally requires service-managed bootstrap,
start/stop/restart and host reboot, matching-major PostgreSQL backup tools, and
persisted workflows without optional providers. Containers and cross-compilation
are supporting checks, not native FreeBSD or host-reboot evidence. The
[native installation notes](../docs/native-installation-acceptance.md) preserve
the earlier development runs; use the public #107 report for the release result.

## Disposable installation regressions

After `make build`, run `make lint` and `make test` with
`FREEFSM_TEST_DATABASE_URL` explicitly naming a disposable trust-authenticated
cluster. Executable installation tests provision unique databases and NO-CREATEDB,
non-superuser application roles, so the test fixture connection needs role/database
creation rights; the application does not. Tests never install host services.

`cmd/freefsm/installation_integration_test.go` exercises the actual executable,
startup preflight, first Admin/company setup, provider-degraded persisted Customer
and Job workflows, CLI recovery, password replacement through production HTTP,
revoked browser/mobile credentials, denial, audit failure and concurrent identity
changes. Set `BROWSER_TESTS=1`, `BROWSER_EXECUTABLE`, and `NODE_PATH` to the existing
Playwright test dependency installation to include its persisted browser journey.
`FREEFSM_INSTALLATION_BINARY` can select an already-built executable for target
execution; record that artifact's identity separately.

For supporting PostgreSQL matrix evidence with rootless Podman:

```sh
make build
sh deploy/verify-postgres.sh 16
sh deploy/verify-postgres.sh 17
sh deploy/verify-postgres.sh 18
sh deploy/verify-postgres.sh 15  # rejection before any schema/bootstrap changes
```

The script compiles static test runners, provisions disposable network-isolated
containers with matching client tools, runs executable and real-database backup
HTTP regressions, records image digests and binary checksums, and removes the
containers. It uses no host DB/ports/services. Images may be downloaded. This
does not substitute for either native service installation or reboot acceptance.
