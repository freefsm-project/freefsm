# Linux: reviewed migration to the shared application parser

Both native services now pass `-config` to the application. Linux no longer uses
systemd `EnvironmentFile` for FreeFSM settings. **Do not copy an old
EnvironmentFile into this contract without reviewing its effective values.**
The observed dollar/comment/precedence differences are retained in the #107
evidence; changing the service does not retroactively make those probes pass.

## Contract

Existing process environment (including explicitly empty values) wins over
`-config`, which wins over optional `.env` in the working directory. Defaults and
validation remain setting-specific. Explicit file errors, or malformed/unreadable
implicit `.env`, fail startup with sanitized diagnostics. Only absence of the
implicit file is optional. The shipped Linux working directory is `/`.

The existing godotenv parser is used on both platforms:

- Single-quoted values preserve literal dollars, hashes and spaces.
- Double-quoted/unquoted values support godotenv variable expansion. Expansion
  looks up earlier parsed variables in the same file, not the inherited shell
  environment. Undefined references become empty.
- Whitespace followed by `#` in an unquoted value starts an inline comment.
- Double-quoted escapes are interpreted (including `\n` and `\r`).
- Environment values are already decoded strings; they are not parsed again.

Do not assume shell quoting, systemd quoting, or shell expansion is equivalent.
In particular, copying double-quoted dollar-containing credentials can change
their bytes. Single-quoted dotenv syntax is useful for literal secrets, but is
not a universal encoder for arbitrary apostrophes/backslashes. Compare decoded
values privately before activation; do not guess at conversion.

## Before replacing an existing installation

1. Record the current effective systemd unit, all drop-ins and service identity,
   working directory, environment sources, command and active process identity.
   Capture actual effective values privately while the old service still runs.
   Restrict any captures/backups to root, mode0700 directories and mode0600 files.
   `systemctl cat/show`, `/proc/PID/environ`, configuration and key files can
   expose secrets: never print or attach their contents to public evidence.
   Include manager/runtime overrides and any alternate unit search path.
2. Stop the service and establish an exclusive maintenance window. Back up the
   original binary, unit, drop-ins and configuration privately, preserving modes
   and ownership. Do not mutate shared or unrelated services.
3. Prepare `/etc/freefsm.conf` as reviewed dotenv, preserving **decoded effective
   values**, not merely original bytes. Review dollar/hash/escape/multiline
   values, duplicate assignments, empty/unset settings and all credentials.
   When a setting was supplied by both `Environment=` and EnvironmentFile,
   the old file won; under the new contract the environment wins. Remove or
   adjust obsolete conflicting environment overrides to preserve the old result.
4. Reconcile overrides. Move custom unit settings that must survive into reviewed
   drop-ins. The managed `/etc/systemd/system/freefsm.service` must be the
   highest-priority unit. Competing units in `/etc/systemd/system.control`,
   `/run/systemd/system.control`, `/run/systemd/transient` or
   `/run/systemd/generator.early` are rejected before mutation, even if their
   current contents match the managed unit. Reconcile their generating/control
   source before removing or relocating them, so they cannot reappear on reload
   or reboot. The installer preserves these files; no review fingerprint can
   authorize a shadowing unit. Lower-priority vendor/runtime/attached/generated
   units may remain shadowed by the managed unit and are included in review.
   Remove `EnvironmentFile` directives (including resets), `ExecStart`
   replacements and `User`/`Group` overrides from applicable drop-ins. The
   installer rejects these rather than layering parsers or silently overriding
   the selected identity. Select identity with `SERVICE_USER`/`SERVICE_GROUP`;
   the user must belong to that group. A custom command requiring a different
   service contract needs a separately managed, reviewed unit instead of this
   installer. Retain compatible environment/hardening/dependency overrides.
5. Review working-directory `.env` behavior. The shared application still reads
   it, even with an explicit file; missing is allowed, malformed/unreadable is
   not. Preserve any intentionally used values in the selected configuration or
   a deliberately reviewed working-directory override. Avoid unintended `.env`
   sources, including inaccessible directories inherited by recovery commands.
6. Ensure configuration and configuration parents are root-owned and not
   group/other writable. The installer refuses symlinks and hard-linked files;
   resolve these explicitly, never by blindly dereferencing a secret path.
   On live installation the config becomes **root:selected-service-group0640**:
   the unprivileged service can read but cannot modify it. Root service identities
   and the root group are rejected.
7. After reviewing the prepared file and effective service configuration, obtain
   an exact-input fingerprint from the candidate source:

   ```sh
   sudo sh deploy/linux/install.sh / freefsm freefsm --review
   sudo make install-linux-prebuilt ARTIFACT=/absolute/path/to/reviewed/freefsm \
     SERVICE_USER=freefsm SERVICE_GROUP=freefsm \
     LINUX_CONFIG_REVIEW=<reviewed-fingerprint>
   ```

   Replace both identity arguments consistently for a custom installation.
   Keep this fingerprint private alongside the review. It covers configuration,
   installed binary/unit, alternate units, applicable unit/type drop-ins, selected
   identity and the proposed shipped unit. It is **an acknowledgement of operator
   review, not an automatic conversion or proof of effective-value equivalence**.
   Any covered change invalidates it. Re-run review after intentional changes.
   Symlinked inputs and incompatible drop-ins cannot be authorized by a hash.
8. Reload systemd, inspect the effective unit again, then explicitly start and
   verify the service. Reinstallation never automatically starts it. Compare
   effective settings without publishing secrets; verify authentication, encrypted
   credential access, bind address, persistent paths and ordinary lifecycle.
   Verify persistent overrides after reboot. Roll back from the preserved
   configuration/unit/binary together if equivalence cannot be established.

If effective values cannot be recovered or the destination uses an unusual unit
search path, do not guess or claim migration complete: resolve that operator
review first. No legacy parser is embedded in the executable or installer.

## Fresh installs and reinstalls

A fresh destination uses the sample dotenv file. An exact managed unit with no
overrides identifies an existing dotenv installation; reinstall preserves its
configuration bytes and enforces permissions without changing parser semantics.
Preexisting config without that managed unit needs review, even on an otherwise
empty destination. Any applicable override requires explicit fresh review on
reinstall; it is never silently removed.

Both Linux Make targets run installer preflight before replacing the binary.
Installers are not transactional package managers: keep the service stopped and
inputs stable throughout installation. Review rejection occurs before destination
mutation; later filesystem failures still require inspection before activation.

`DESTDIR` is packaging/staging only. An unprivileged staging run retains the
packaging operator as config owner because it cannot assign root ownership.
Do not activate that staging tree directly: a live root installation (or a
package applying equivalent reviewed root ownership) is required. Staging does
not inspect the destination host's live systemd manager environment.

## Qualification still required

Native runs must repeat the old dollar/comment probes, unpinned file/environment
conflicts, persistent precedence after reboot, and new-only key rotation/missing
required-key rejection. Execute unreadable-config controls as an unprivileged
identity. Earlier root-only unreadable **subtest skips** remain skips; host
parser tests do not replace these native observations.
