# Browser and mobile sessions (#23)

## User and Administrator journeys

The account menu's **Sessions** link opens `/sessions`. It lists only the acting
user's sessions, including the current session, device label, recorded issue and
use times, expiry and retained revocation evidence. Revoke one session or all
sessions using the CSRF-protected forms. Current-session revocation returns to
login. Logout remains available during mandatory password replacement.

A protected Administrator can follow **Inspect sessions** from the existing
user detail page to `/users/{userID}/sessions`, and revoke one or all of that
user's sessions. An ordinary Role, including an empty, renamed or replacement
Role, always retains its intrinsic own-session access. This does not grant
directory, other-user or security-configuration access. Session lists never
contain bearer tokens or their hashes.

Browser validity is exactly 604800 elapsed seconds from issue, without renewal.
Mobile validity is exactly 2592000 elapsed seconds from the most recent successful
online authorization. Elapsed-hour SQL intervals deliberately avoid daylight
saving transitions changing those durations. Authenticating a token alone does
not renew it; denied/not-found/failed API requests, offline work and nonexistent
refresh endpoints cannot renew it. Successful API responses renew under the
same authority fence as revocation, with current identity and expiry checks.

Revocation records are retained. Email, Administrator and host-local resets;
disablement; required credential change; and explicit revocation invalidate the
affected browser and mobile sessions. Self-password change retains only its
acting browser. The existing temporary-password and recovery flows are retained.
An expired browser action says **Session expired—sign in again**. Login does not
resubmit that action. Session-management forms use native credential navigation
so deliberate self-revocation is not mistaken for an interrupted product save.

## API and restore protocol

Browser login remains hosted. API password login is retired with
`410 pairing_required`; use [browser-approved pairing](device-pairing.md).
Bearer-authenticated own-scoped routes are:

| Method | Relative `/api/v1` path | Effect |
|---|---|---|
| GET | `/sessions` | Secret-free own-session summaries |
| DELETE | `/sessions/{sessionID}` | Revoke one owned session |
| DELETE | `/sessions` | Revoke all owned sessions |

Other-user session administration is browser-only. Revocation is terminal;
repeated single-session revocation does not duplicate audit. Repeating logout
with an already-revoked bearer returns the ordinary 401/purge disposition.

Authenticated private API responses include `X-FreeFSM-Session-Epoch`. Clients
fetch an authenticated identity/session response after pairing, persist the epoch
alongside pending intent and send it on subsequent private requests. Public
discovery, pairing, docs and unauthenticated denials do not expose the epoch.
The epoch is a nonsensitive recovery-generation identifier, not an authorization
credential. Dependency failures return unavailable responses, not instructions
to discard credentials.

* Ordinary invalid/revoked/disabled credentials return an error with
  `recovery_disposition: "purge"`. Credential-change-required responses also
  carry that disposition. Purge cached data, keys and ordinary pending work on
  that contact.
* A different supplied epoch returns HTTP 401, `code: "instance_restored"`, and
  `recovery_disposition: "locked_review"`, before old credentials are accepted.
  Purge ordinary cached representations, retain recoverable pending intent in
  locked storage, and require explicit fresh authentication without the old
  epoch. Synchronize current authority before presenting any pending work.
  Remove inaccessible intent/content; authorized uncertain outcomes require
  explicit reconciliation. Never replay automatically.
* Clients lacking a previously recorded epoch cannot distinguish their old
  token's cause of invalidity. They receive the ordinary safe purge response.
  Thus a conforming recoverable-pending client must retain the epoch, including
  across application restart. A client-supplied mismatch grants no data access.

The encrypted restore protection transaction rotates the restored database's
epoch and revokes restored sessions, while destination tokens also become
invalid. A rollback restores the previous generation; a completed restore keeps
the new epoch across restart. Existing restore maintenance and all-path email
disablement remain in the restore subsystem.

`docs/api/session-reference.cjs` is an executable reference state machine, not
a production offline client. `TestSessionReferenceHarnessHTTP` drives it through
the production API for ordinary purge and fresh-auth/current-authority locked
review, without a replay callback. `TestBackupHTTPRoundTrip` additionally proves
the recovery response through real encrypted HTTP restore for both destination
and restored-source mobile tokens. A real platform client still owns encrypted
storage, key destruction and its operation-specific synchronization protocol.

## Non-destructive upgrade and explicit review

`session_upgrade_inventory` is immutable and contains no bearer material. It
preserves the recorded session ID, user, type, issue/use/expiry/revocation times
and upgrade disposition. Before migration 052 runs on an older installation,
the migration runner checks existing inventory for conflicts before applying
earlier pending migrations. At 052 it locks sessions and inventory through
commit, waits for outstanding writers and captures the original session ID,
user ID, issue time and expiry. Type, last use and revocation remain NULL
with disposition `review-required`. The browser default and issue-time
backfill provide no evidence of activity.

The runner accepts matching evidence and inserts missing rows. It checks the
inventory and a streamed fingerprint of the original facts in session ID order
before the backfill and again before commit. Migration 052 needs no temporary
table privilege. If row security would filter sessions or inventory, the
upgrade stops; use a migration role with full visibility. A conflict stops the
upgrade without overwriting evidence. If discovered under lock, 052 rolls
back; earlier committed checkpoints remain in place. Stop writers and compare
the affected records with a verified source backup before retrying. Never
infer missing facts from defaults or change a checkpoint to bypass review.

For installations where 052 already ran, the inventory preserves the existing
recorded fields and flags recognizable pre-052 issue-time backfills for review.
Retries do not compare that historical snapshot to later mobile renewals or
revocations.

Unknown classification/timing, inconsistent timing or an overlong deadline is
`review-required`. Such an old session cannot authenticate or commit an action;
its recorded values and original revocation facts are preserved. A fresh account
login follows the normal password/mandatory-change flow. From the fresh own
session or a protected Administrator session, inspect the recorded evidence in
**Sessions**, explicitly revoke the quarantined session, and record that
reauthentication disposition in the immutable revocation audit. Never update
inventory facts, fabricate activity, extend an old deadline or reuse its token.
No Role grants, account IDs or relationships are changed by this migration.

## Verification commands

The ticket evidence file records concrete results and disposable database URLs.
The principal reproducible checks are:

```sh
make templ
make lint
FREEFSM_TEST_DATABASE_URL="$DISPOSABLE_DATABASE_URL" \
FREEFSM_BACKUP_TEST_ADMIN_URL="$DISPOSABLE_CLUSTER_ADMIN_URL" make test
BROWSER_TESTS=1 BROWSER_EXECUTABLE=/usr/bin/chromium-browser \
NODE_PATH=/path/to/test/node_modules \
FREEFSM_TEST_DATABASE_URL="$DISPOSABLE_DATABASE_URL" \
go test -race ./internal/handlers -run 'TestSessionsPersistedBrowser|TestRecoveryPersistedChromium|TestOnboardingPersistedBrowser' -count=1
```

Use disk-backed `TMPDIR`, `GOTMPDIR` and `BUILD_DIR` when `/tmp` is quota-limited.
# API revocation operation identity

All API own-session revocation routes (`DELETE /api/v1/session`,
`/api/v1/sessions`, `/api/v1/sessions/{sessionID}`) require one client-generated
UUID `Operation-ID` header and no request body. Keep the original UUID and route
for an unchanged retry. HTTP 204 commits revocation, immutable audit, common
admission and the independent receipt atomically. Storage/audit failures remain
retryable under that UUID. Changed target, route kind, user or client cannot
reuse the identity. Unknown/non-owned targets return a terminal nondisclosing
404 receipt, without recording their target ID in the public representation.

Reconcile using `GET /api/v1/session-operations/{operation}`. The response has
`operation_id`, `kind` (`logout`, `revoke`, `revoke_all`), `code`, `accepted_at`,
and an optional own `session_id`. No bearer or device label is returned.
Revocation never leaves a bearer valid solely for receipt access. Following
self logout or revoke-all, fresh authentication as the original user is required
to inspect the nonsensitive receipt. It permits no replay under the fresh
client's identity and no automatic interrupted-action retry. A restore still
cannot recover receipts or effects committed after the restored backup.
