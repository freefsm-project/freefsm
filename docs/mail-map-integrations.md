# Mail and map integrations

## Authority and routes

- `/settings/mail`: `configuration.mail.view` and independent `.manage` (U).
  Sender, SMTP transport, default copies, and plain/HTML templates live here.
- `/settings/test-email`: independent `configuration.mail.test` (U), with its
  catalog-required mail View. It requires one explicitly entered recipient and
  uses saved transport, never unsaved fields from the test request.
- `/settings/maps`: `configuration.maps.view` and independent `.manage` (U).
- `/settings/open-tracking`: sealed `security.open_tracking.view/manage` (S).
  Existing values are retained; fresh installations default to off.
- `/locations/{id}/coordinates`: Location View (A); accepting or looking up a
  proposal requires Location Edit (A). A map configuration grant cannot edit a
  Location. The coordinate editor is linked from Customer Location rows/cards.

Configuration is browser-only; the public field API does not acquire these
routes. Role labels do not authorize them. Settings saves lock current authority
and the settings row, compare the reviewed revision, and commit the effect with
shared immutable audit. Concurrent saves from the same review have one winner.
The legacy combined settings form no longer writes integration settings.

## Operator keys and credentials

Set `FREEFSM_CREDENTIAL_KEYS` to a comma-separated list of base64-encoded **32-byte
random keys**, active write key first. Generate each key directly into restricted
secret storage (for example, redirect `openssl rand -base64 32` to a new private
file with `umask 077`). Keep keys in the service environment or restricted configuration file
loaded by `-config`; existing environment variables take precedence over file
values. Restrict that file to the service account/operator. Keys are independent
of session and bootstrap secrets. Restart the service after operator changes.

SMTP passwords use standard AES-256-GCM with a fresh random nonce. The format is
versioned (`aesgcm:v1:`). Settings return only password presence and review status;
password fields are always empty. Blank retains/re-encrypts the saved password;
the explicit Remove checkbox clears it. Validation, audit and provider errors
never include passwords, ciphertext, AUTH payloads, or raw SMTP diagnostic text.

### All-row rotation and retirement drill

Use the `-credentials` modes of the installed binary that implements this
procedure. The published #107 prerelease is a separate artifact. Rehearse on
each native target with disposable data, blocked external egress and no real
mail. Use the same service account, effective configuration, working directory,
database and state directory for maintenance as for normal service startup.
For the commands below set `conf` to `/etc/freefsm.conf` on Linux or
`/usr/local/etc/freefsm.conf` on FreeBSD. Examples assume a shell already
running as the service user with the service's effective group from `/`, with
tracing off. Always specify the operation: an explicit empty `-credentials=`
is rejected; it does not start the service.

1. Start with a populated, compatible archive made **before** rotation,
   its archive password, and a separately secured copy of every key it needs.
   Keep a recoverable private database/storage backup before altering a legacy
   installation. Choose known populated rows for the rehearsal.
2. Drain and stop **every** process that can write the instance, including
   other service replicas. Prevent automatic relaunch. Update their launch
   configurations and the maintenance environment to put the new key first
   while retaining all required decryption keys. Check environment overrides
   cannot silently select the old active key. With writers stopped, run:

   ```sh
   /usr/local/bin/freefsm -config "$conf" -credentials inventory
   ```

   Record this baseline inventory of row IDs, revisions and states. Check that the expected rows
   exist; an empty inventory is not evidence of rotating a populated instance.
   For `requires-provenance`, use the reviewed migration below. For an
   `unreadable-envelope`, stop and recover the compatible format/original key.
3. With writes still fenced, run these commands in order, continuing only on
   success:

   ```sh
   /usr/local/bin/freefsm -config "$conf" -credentials rotate &&
     /usr/local/bin/freefsm -config "$conf" -credentials verify-active
   ```

   Rotation checks each rewritten value against the original plaintext inside
   the transaction. Verification checks **every nonempty row against the first
   key alone**, even with fallback keys installed. An SMTP test, blank form
   save or successful startup with both keys cannot establish this result.
4. Only after that verification, remove the old keys from **all live** launch
   configurations, keep external copies, and rerun `verify-active` with the
   new-only configuration. Restart every writer under that configuration before
   reopening access. On the disposable target, confirm normal startup, then
   stop the service, repeat inventory and `verify-active` after that restart,
   and resume. Match the baseline row IDs and empty/nonempty states. A successful
   scan is a snapshot: a surviving writer using the old key can invalidate it.
   On failure, keep writes stopped, restore the overlapping key ring and
   re-inventory. Do not replace credentials, generate a fallback or discard keys.
5. Live retirement does **not** retire archived keys. Preserve them for the
   lifetime of every archive and rollback copy that depends on them. Exercise
   one of those archives using the destination drill below.

### Known pre-v1 plaintext

Normal startup blocks on an unresolved SMTP credential before application
migrations. On a private recovery copy, run `inventory` with the intended
write key and any historical decryption keys. For **every** `requires-provenance`
row, establish the historical writer and independently known original password.
If either is unknown, stop. For example, the legacy literal `" AESGCM:mail"`
(one leading space, uppercase letters as shown, quotes excluded) can migrate
when its provenance and exact bytes match. Do not trim or case-fold it.
Plausible encrypted envelopes, values encrypted under an unavailable key, and
unknown versions in the canonical `aesgcm:` namespace cannot be approved as
plaintext. Recover compatible keys or software instead of replacing the value.

Prepare a JSON array privately with one object per reviewed row: numeric `id`,
string `revision` from inventory on the **database being migrated**, `source` set
to `pre-v1-smtp-plaintext`, and `expected_password` from the independent source.
Stdin accepts an owner-only regular file, named FIFO or anonymous pipe on Linux
and FreeBSD. Its owner must match the CLI's effective user and it must have no
group or other permission bits. Create any pipe as that user; a pipe created by
a root shell and passed into a service-user command fails the owner check.
For the command below, create the review file with mode `0600`, owned by and
readable by the CLI account, in a private directory outside the upload and
state trees. The service configuration may be `0640`; review input may not.

```sh
/usr/local/bin/freefsm -config "$conf" -credentials migrate < "$private_review"
```

Never put the array in arguments, shell history, logs or evidence. Remove the
temporary review input according to your secret-handling procedure. A missing,
extra, stale or mismatched review aborts the transaction. If interrupted or
uncertain, re-inventory before retrying; committed rows no longer need review.
Continue with `rotate` and `verify-active` before normal startup. No provider
contact or password display is needed.

### Destination restore drill

The backup engine accepts at most **32 MiB per stored encrypted credential**,
including the `aesgcm:v1:` prefix and base64 text. This is an archive limit,
not a limit on a live database value or a raw COPY row. Earlier writers that
encrypted credentials put every envelope in a manifest limited to 32 MiB;
none could publish a larger individual envelope. A newer archive can contain
multiple individually eligible credentials totaling more than 32 MiB: it omits
the optional inventory and validates the actual dump instead. Older plaintext
credentials remain backupable, but restore review blocks until their provenance
is resolved on the source. If capture or review reports an oversized envelope,
preserve the source database, durable files, keys and original backup. Review
the affected configuration before changing anything; rejection does not clear
or shorten a password.

Use two disposable instances with distinct accounts, database roles, upload and
state roots, and host secrets. Keep both disconnected from real providers. Use
a binary/format supported by the archive: all restores require the trusted
local schema and inventory; release-to-release also requires exact version and
commit. A schema-compatible development restore is not published-release proof.

1. Keep the pre-rotation source archive. On the destination, use a new-only
   ring that can read the destination's own settings but lacks the archive key.
   As destination protected Administrator, upload the archive with its correct
   archive password. Check key rejection, no ready-to-restore review, and that
   a known destination record and file are intact.
2. Stop the destination, add the separately preserved archive key **after** its
   active key, and restart. Repeat upload. Review source and build identity;
   confirm the destination name with the **destination** administrator's current
   password. Check terminal completion, source records and file contents under
   destination roots. Use a fresh sign-in with a **restored source account**.
   Both pre-restore destination sessions and archived source sessions must be
   denied. The archive password, login password and provider keys serve three
   different purposes.
3. Leave mail disabled across restart; do not use Test Email or release queued
   deliveries. With the destination service stopped, inventory the restored
   rows, rotate with the overlapping ring, then follow the active-only
   verification and live retirement steps above. Record target, build, expected
   row counts, exit status and observations only. Never include cookies,
   authorization headers, passwords, ciphertext, config contents or key bytes.

## Transport, snapshots, and restore

SMTP success means **accepted by transport**, never inbox delivery. Failed test
submission is not confirmation of acceptance; an ambiguous post-handoff failure
requires provider review before another send. Raw provider errors are redacted
while SMTP status-code classification remains available to the worker.

New outbox records freeze sender along with recipient, subject, plain/HTML body,
PDF bytes/name, and stable Message-ID. The worker reads current transport and
decrypts credentials at send time; configuration changes do not rewrite frozen
content or attempt counters. HTML defaults are editable during compose, and
blank HTML uses the edited plain text. SMTP evidence stops at Accepted; only
authenticated provider evidence can establish later delivery/bounce states.

Historical snapshots without a recorded sender retain their IDs, contents,
attempts and evidence. Migration deliberately leaves the unknown sender NULL.
The worker does not invent a sender or claim these records. Preflight reports
them for review; a new explicitly reviewed send creates a new Delivery rather
than rewriting history. This is an upgrade exception, not a pause/resume control.

The external restore email-disable marker remains authoritative across restart
for tests, invitations/recovery mail and workers. Settings changes cannot clear
it. A current protected Administrator must explicitly re-enable mail. The sealed
decision and immutable audit commit before removing the marker; failure before
publication leaves email disabled. An audit intent records authorization, not a
claim that the external filesystem or SMTP provider completed an action.

## Maps and geocoding

Supported map integration remains tile URL templates and Nominatim-compatible
HTTP(S) geocoding. Saved URLs take precedence; blank uses the operator defaults,
if configured. Credential-bearing/query-token URLs are rejected for new saves;
legacy ambiguous URLs remain stored but are withheld from views and require
explicit replacement. No new provider account or provider evidence is invented.

Viewing a schedule never geocodes or writes coordinates. Lookup reads the current
provider and returns a proposal associated with the reviewed Location revision.
The response rechecks current access/address, and accepting coordinates rechecks
the revision, authority and active parent under transaction locks. A late
response or stale acceptance cannot overwrite a newer address. Provider errors,
empty results and invalid coordinates leave saved data intact; manual address
entry, manual coordinate entry, list, calendar and dispatch stay independent.

## Verification scope

Ticket #26 tests use migrated PostgreSQL, authenticated production browser HTTP,
field-API denial, actual SMTP sockets, backup/restore APIs, and persisted Chromium
journeys. They cover independent grants, write-only encryption and rotation,
missing-key rejection, audit rollback, stale/concurrent saves, waiting-request
revocation, explicit geocode acceptance, provider failure, frozen SMTP content,
truthful acceptance, restart-persistent restore gating and pre-v1 preservation.

The broader Delivery lifecycle (per-recipient fanout, extra attachment formats,
retry budgets, cancellation and complete document permission migration) remains
with its owning Delivery tickets; this change preserves those existing records
and does not claim to complete all of COM-05. Native OS/reboot and large-archive
scale acceptance are not established by these focused integration checks.
