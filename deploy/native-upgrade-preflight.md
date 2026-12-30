# Native upgrade and rollback preflight

Before changing the installed binary, record its version and checksum, the active
service definition and identity, and the configuration and storage paths it uses.
Schedule exclusive maintenance. Follow the platform checks below before stopping
the service. Block traffic, disable automatic restarts and stop all workers and
other writers. Back up the database, uploads and matching persistent state
(`FREEFSM_STATE_DIR`, including recovery evidence) together. Retain the previous executable,
service files, configuration, and matching external keys privately with their
ownership and permissions. Verify that this set can be restored together.

- **Linux:** Follow the [reviewed migration procedure](linux-config-migration.md),
  including capturing effective settings while the old service still runs.
  The #109 shutdown change alters the shipped unit, so even an unmodified RC1
  unit needs a fresh review fingerprint. Both Linux Make installers check the
  review before replacing the binary. After a prebuilt install, reload systemd
  and inspect the effective unit **and drop-ins**. Verify the running manager's
  `KillMode=mixed`, initial TERM, and `TimeoutStopUSec=35s` with
  `systemctl show freefsm.service -p KillMode -p KillSignal -p TimeoutStopUSec -p SendSIGKILL -p DropInPaths`.
  Reconcile any custom stop commands or overrides before measuring shutdown.
- **FreeBSD:** Look for `/etc/rc.d/freefsm` as well as the current
  `/usr/local/etc/rc.d/freefsm`. Older scripts can signal the PID in a stale
  pidfile. Check the locked supervisor pidfile, process identity, and supervised
  application before stopping the old service. Preserve and relocate the legacy
  script outside the active rc directories before installing the candidate.
  Resolve symlinked or non-regular live configuration and log files explicitly.
  Both FreeBSD Make installers reject these known incompatible paths before
  replacing the installed binary or service files. A successful `service
  freefsm stop` observes the supervisor's departure; it cannot supply the
  child's exit code or prove that the application and all helpers are gone.
  Confirm their absence, check application shutdown diagnostics, and verify
  released work before backup or restart. During native qualification run
  `sudo sh deploy/freebsd/qualify-rc.sh` on a disposable guest to exercise
  the actual rc.subr lifecycle with scratch processes.

## Migration and retry

Stop the service before running `freefsm -config /path/to/config -migrate`
as the service identity with the instance's settings. Explicit migration and
the service use the same exclusive lock in `FREEFSM_STATE_DIR`. This coordinates
only processes using that lock and directory. Do not rely on it across versions.

On failure keep maintenance in place. Earlier migrations
may have committed. Inspect the reported checkpoint before retrying:

- **Ledger or schema mismatch:** verify the database, search path, full
  [migration names](../docs/v1-cutover/batches.md) and installed schema against
  the source backup. Restore a consistent source if necessary. Never edit
  `schema_migrations` to skip a refusal.
- **Missing or stale mapping:** obtain fresh [cutover evidence](../docs/v1-cutover/README.md)
  from this installation and have the mappings reviewed. At the exact checkpoint
  before `076_job_dispatch`, use `-upgrade-review` for pending
  [authorization activation](../docs/authorization-preflight.md#offline-review-before-job-dispatch),
  then [Job dispatch review](../docs/job-dispatch.md#offline-dispatch-review).
  Use authenticated private JSON stdin and protect stdout. Locks release
  between commands; keep writers stopped throughout.
- **SMTP key or credential failure:** closed admission or a pending recovery
  journal can block credential inventory. Restore the original compatible key
  ring and retry normal recovery with `-migrate` on the same database, uploads
  and state directory. Run [credential inventory](../docs/mail-map-integrations.md#operator-keys-and-credentials)
  when permitted. Preserve the journal and recovery evidence; never force
  admission or overwrite unreadable credentials.
- **Insufficient privileges:** verify the configured application role, schema
  ownership, migration rights and unfiltered access to required rows. Correct
  the missing access without switching to a superuser.

Rerun `-migrate` after correction. Verify the ledger and data, then start the
service. Recovery and installed-state verification finish before TCP bind.
If binding then fails, admission stays open but that process starts no workers.
Keep other writers stopped, correct `FREEFSM_ADDR` or the port conflict and
restart. Check a fresh request and [reconcile interrupted work](README.md#stopping-the-service)
before restoring traffic and automatic restarts.

## Rollback

With all processes stopped, restore the previous executable and service
definition **with the matching pre-upgrade database, uploads, persistent state,
configuration and keys**. Verify service ownership and the restored data before
reopening access; running the previous binary against a migrated database is
not a rollback.
