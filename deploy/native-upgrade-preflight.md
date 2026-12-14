# Native upgrade and rollback preflight

Before changing the installed binary, record its version and checksum, the active
service definition and identity, and the configuration and storage paths it uses.
Schedule an exclusive maintenance window. Stop the verified service and take a
consistent pre-upgrade database and file backup. Retain the previous executable,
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

If installation or migration fails, keep traffic and workers stopped. Inspect the
failure before retrying. Installer checks do not make file replacement and
database migration one transaction. To roll back, restore the previous executable
and service definition **with the compatible pre-upgrade database, files,
configuration and keys**. Verify service ownership and the restored data before
reopening access; running the previous binary against a migrated database is
not a rollback.
