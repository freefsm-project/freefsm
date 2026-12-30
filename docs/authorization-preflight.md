# Customer authorization and Administrator-reviewed cutover

Source baseline `5ac2da6`. Migration 055 expands authorization non-destructively.
Installations upgrading with existing users and no activated memberships
must complete authenticated Product Administrator review before Customer
authorization becomes available. Use `/settings/authorization` after migration
or [offline review](#offline-review-before-job-dispatch) at the dispatch checkpoint.
The standalone inventory command remains read-only; it never approves cutover.

## Run the inventory

Build from the source checkout:

```sh
go build -o /path/to/freefsm-auth-preflight ./cmd/freefsm-auth-preflight
FREEFSM_AUTH_PREFLIGHT_DATABASE_URL='postgresql://…' /path/to/freefsm-auth-preflight
```

The database URL must be explicitly supplied; there is no default host database.
Use the intended application schema/search path and a connection with SELECT
access to its users and migration ledger. The command runs a read-only,
repeatable-read transaction and has a 30-second deadline. It does not start the
application, migrate, write audit, seed defaults, or acquire product authority.
It does not require superuser access.

JSON is written to stdout; diagnostics go to stderr. Exit codes:

| Code | Meaning |
| --- | --- |
| 0 | Supported, fully migrated legacy schema with no users and no identified review issue; **not cutover approval** |
| 1 | Configuration, database, schema/read-access, timeout, or output failure; no complete inventory may be assumed |
| 2 | Inventory emitted, explicit review required |

When using `go run`, Go wraps a command's nonzero exit status; use the built
binary if a script needs to distinguish codes 1 and 2.

Treat the report as identity data: it includes names, emails, company and user
IDs. It excludes credential hashes, tokens, session contents and grant values
from unrecognized storage. `password_present` means only a nonempty stored
value. It does **not** prove a usable password, completed onboarding, or an
authenticatable Administrator.

The report records the migration ledger, table names, stored users, legacy Role
discriminator values and their user IDs, and actual Role check constraints.
`absent_in_supported_legacy_schema` distinguishes missing grant history from a
recorded empty grant set. A changed migration ledger, unexpected user columns,
or tables named for Roles/grants/permissions require inspection; unknown grant
storage is never treated as an empty grant set. This is an inventory of the
known schema through migration 054, not a general interpreter for arbitrary
forks. Review all reported tables when inventorying a fork.

The SHA-256 fingerprint binds exported observations only. It is neither signed
approval nor a commit-time revision, and excludes credentials. A cutover must
recheck the current database and authentication state under appropriate locks.

## Observed legacy authorization mappings

These describe source behavior at baseline `580e95a`, **not approved v1 grants**:

| Recorded/code fact | Source |
| --- | --- |
| Users have a `role` discriminator constrained to `admin`, `dispatcher`, `tech`; no Role identity or grant table is defined | `internal/database/migrations/001_users.up.sql`, migrations through 054 |
| Browser admin middleware compares `role` with `admin`; operational middleware compares `admin` or `dispatcher` | `internal/middleware/auth.go` |
| User creation and update accept the discriminator through user forms/services; they do not enforce a protected Role identity or last-Administrator invariant | `internal/handlers/users.go`, `internal/services/user.go` |
| Setup creates a user with `role='admin'` | `internal/handlers/setup.go` |
| Customer policy allows direct Customer assignment or linkage through an assigned active Job for technician aliases | `internal/services/policy.go` |
| Customer Show passes the full Customer detail, master custom fields, files, contacts and locations to its template after the legacy policy check | `internal/handlers/customers.go` |
| Search and activity have additional legacy Customer authorization/projection paths | `internal/services/search.go`, `internal/services/activity_resolver.go` |
| Browser session validation and API authentication follow separate paths | `internal/services/session.go`, `internal/middleware/auth.go`, `internal/api/v1/auth.go` |

No recorded grants can be reconstructed from these labels. The production
upgrade must preserve the discriminator as a recorded legacy fact, rather than
reinterpret it as a v1 grant set or invent grant-edit history.

## Existing-installation workflow

**Check dispatch before upgrade.** The authorization inventory does not check
Job data. Back up the stopped installation, including database, files and state.
Migration 055 records transitional reviewers but leaves memberships unset.
Startup runs migrations before serving the review UI. If `076_job_dispatch`
stops for review, follow the offline procedure below.

### Offline review before Job dispatch

**Phase 3 working changes.** Stop the service, automatic restarts, workers and
other writers for the entire review. Use the installation's binary, service
identity and configuration. Each invocation takes the service lock, runs
startup recovery and preflight, and requires a non-fresh ledger containing
exactly the migrations preceding `076_job_dispatch` through
`076_commercial_revision`. It exits before migration, listeners or workers.
Locks do not span commands. Never edit the ledger to reach this checkpoint.

```sh
umask 077
freefsm -config /path/to/config -upgrade-review review <request.json >review.json
```

Run in a private directory with new output files. Replace `review` with one
action below; only `-config` may accompany `-upgrade-review`. Supply **one**
UTF-8 JSON object (≤16 MiB, nesting ≤128, no duplicate keys) via stdin from
a pipe or regular file owned by the effective user with no group or other
permissions. Use a private pipe where possible. Every request requires
`email` and `password` plus exactly the listed fields. Keep credentials out
of arguments, shell history, logs and retained evidence. Remove temporary
credential files promptly. Protect stdout as private identity or Job data;
diagnostics go to stderr and any configured log. Successful writes return `{}`.

Each command authenticates an enabled, company-linked Product User with no
forced password change. The transaction rechecks credentials and authority;
no browser session is issued. While pending, use an original 055 frozen
approver who still has `admin`. If already activated, go directly to
[dispatch review](job-dispatch.md#offline-dispatch-review).

| Action | Additional JSON fields | Decision or output |
| --- | --- | --- |
| `review` | none | Read `snapshot`, `ready`, `catalog`, `roles` and `users`. Available only while pending. |
| `save-role` | `snapshot`, `role_id`, `name`, `grants` | Optional. Use `0` to create or an existing nonprotected ID to edit. Supply the complete [grant array](#role-grant-editor), including `[]` for none. Recheck affected approvals. |
| `approve-user` | `snapshot`, `user_id`, `role_id` | Choose one Role explicitly for each account, including disabled accounts and the reviewer. Use numeric IDs from `review`. |
| `cutover` | `snapshot` | After a final review of all decisions and grants, activate memberships and commit the audit. |

Run `review` again after **each** change and use its current snapshot for the
next write. Resolve stale or invalid decisions before activation. Ensure an
enabled protected Administrator in the reviewer's company has a usable
password and no forced change; the stored hash check cannot prove login.
After activation reauthenticate as an eligible protected Administrator for
each Job's company. Legacy approver status expires at activation.

Each write commits independently. If output is lost, verify current decisions,
readiness and audit before retrying; a pending review cannot be reopened after
activation. If no eligible reviewer can authenticate, keep access closed and
resolve access on the prior installation using the documented rollback process.

### Browser review after migration

Run the inventory before migrating a legacy installation, then inspect its
recorded identities, role discriminator values, and any unknown storage. The
inventory fingerprint is evidence, not authority. Once all migrations succeed
and authorization is still pending:

1. An existing authenticated Product Administrator opens **Authorization
   review**. Migration records the identities that had the actual legacy
   Administrator discriminator. While cutover is pending,
   `internal/authorization/authorization.go:principal` requires both the user ID
   frozen in `authorization_legacy_approvers` by migration 055 and the current
   `admin` value for transitional review. A later `admin` insert cannot qualify.
   Ordinary sealed administration editors remain unavailable until cutover.
2. Create or edit explicit Role grant sets. Existing-installation Dispatcher
   and Technician templates have **no grants**. Empty grants (`[]`) are valid.
   No legacy label is translated into permissions or membership automatically.
3. Explicitly select and approve a new Role for **each user**, including the
   reviewer. Check each account’s enabled state and the selected Role’s grants.
   Each approval binds to the displayed review snapshot. Review and approve
   stale decisions again after account or Role changes.
4. Select at least one enabled, authenticatable user for the protected
   Administrator Role. Type `APPROVE CUTOVER` and activate the reviewed decisions.
   Activation checks the displayed snapshot again in the cutover transaction.
   If another review replaces a decision, reload and check the new decisions
   before confirming. Missing or stale approvals and loss of the last
   authenticatable Administrator also block cutover. User IDs, legacy
   discriminator strings, Customer IDs, links, and recorded fields remain intact.
5. After activation, only protected Role identity authorizes sealed editors.
   The transitional approver list no longer grants anything. Membership and
   effective permissions survive process restart without reseeding.

A Deployment Operator running the CLI gains no Product User authority. If no
existing Product Administrator can authenticate, cutover stays blocked; this
flow cannot create an operator account or bypass product authentication.

## Fresh installations and Role management

Fresh installations receive the canonical Administrator, Dispatcher and
Technician grant sets. Existing installations never receive fresh-install
nonprotected defaults. When creating a user, select a Role explicitly. Choose
an empty-grant Role for no permissions; create one first if needed.

The protected Role identity/name/grants cannot be renamed, removed or weakened.
New catalog permissions automatically reach only protected Administrator, at
their broadest valid scope. Other Roles may be renamed or atomically removed
with explicit replacement of assigned users. Role edits use expected revisions;
stale editors cannot restore concurrently revoked grants. Change membership
through Authorization. The assignment form submits the displayed snapshot.
If an account, membership or Role changes before submission, reload and
review the current grants before assigning. Direct changes to `users.role`
are rejected.

### Historical account consumer review at `641f96f`

These observations describe that revision. For current authority and retained
compatibility fields see the [authorization ledger](v1-cutover/authorization.md).
Source paths below are relative to `internal/`.

- **First account:** `handlers/setup.go` locks and rechecks that `users` is
  empty, inserts `admin` without a Role ID and reads back the ID for audit.
  Migration 055's `authorization_user_guard` assigns protected ID 1 only for
  that first `admin` insert on a ready, fresh installation. Other ready writes
  missing a Role ID require an available nonprotected empty-grant Role.
- **Registered `/users`:** `handlers/router.go` binds authorization.
  `templates/users_form.templ` renders `RoleOptions` as `role_id` on creation;
  it ignores the legacy `Roles` list supplied by `handlers/users.go`. Manual
  and invited creation (`services/{user,invitation}.go`) pass the selected ID
  to `authorization/accounts.go`, which stores `tech` regardless of selection.
  Identity edits reject both `role` and `role_id` before `EditIdentity`.
- **Without bound authorization:** `UserService.Create` and the handler's
  fallback to `UserService.Update` still use Ent `SetRole`. The database guard
  rejects discriminator changes. `InvitationService.CreateAccount` refuses
  unbound calls.
- **Field display:** A newly created protected Administrator can therefore
  see `tech` in `/me` (`api/v1/auth.go:makeUserDTO`). Keep this display value
  out of mapping decisions; see the [API identity contract](v1-cutover/authorization.md#legacy-role-consumers-at-fe7dfa8).

### Role grant editor

The editor accepts a JSON array of closed catalog entries, for example:

```json
[
  {"permission":"customer.view","scope":"A"},
  {"permission":"customer.create","scope":"A"},
  {"permission":"customer.edit","scope":"A"}
]
```

| Scope | Meaning |
| --- | --- |
| A | All Records, within the application's recorded company boundary |
| J | Currently assigned Jobs / explicit Job-bound actions |
| C | Closed, read-only Assigned Job Context |
| O | Own Records, using the domain's stable subject/author/uploader anchor |
| U | Unscoped configuration |
| S | Sealed Administrator authority, never assignable to ordinary Roles |

Unsupported permission/scope pairs, duplicate pairs and missing View prerequisites
reject the complete grant edit. Narrowing View must also remove incompatible
dependent actions. Customer Create/Edit require Customer View A. Customer View C
requires Job View J or A; it never permits master editing.

A Role can combine independent valid scopes (for example Time View O and J)
without widening them to All Records. Each scope retains its own target anchor.

## Customer authorization at `5ac2da6`

`internal/authorization` owns Customer operational View/Create/Edit, closed
Customer context, the explicit grant model and sealed authority management.
Authenticated web and API requests carry server-derived actor/session context.
Customer query filtering runs before counts and limits across existing Ent
consumers (lists, search, lookups, activity, related-record and document-source
projections). Ordinary Customer queries require View A; Customer assignment and
known IDs do not authorize them. Invisible Customers return 404; denied actions
on visible Customers return 403. Existing Customer lifecycle routes additionally
require their independent lifecycle grants.

Assigned Job context is available at `/jobs/{id}/customer-context` in the browser
and `/api/v1/jobs/{id}/customer-context` for bearer clients. It requires explicit
current assignment and a non-archived Job, regardless of descriptive Job Status.
The DTO contains only identity/name/kind/main phone/email and Service Notes. It
contains no billing/tax/financial/internal-note/custom-field/sibling data. Service
Notes is a new independent field; existing internal notes are not reclassified
or copied into it.

Existing Job-bound document creation/editing uses a separate selected-input
projection: current Customer identity plus an effective tax rate authorized by
captured-pricing View. This retains tax-exemption effects without returning the
master exemption flag, billing details, internal notes or sibling Customers.
Its Customer selector contains only the explicit assigned Job's Customer when
the user has Context rather than All Records. Document renderers similarly use
only allowed contextual names/contact data instead of reopening the master.

Jobs, documents, settlement, collaboration and other masters have their own
[authorization and record-scope checks](v1-cutover/README.md#contract-decisions).
Legacy Role labels confer no operational grants. Check each related record
and action independently; Customer operational access alone does not authorize
financial actions. Billing/tax fields and the financial panel additionally
require Customer financial View. Closed Context never enters the master page.

Customer details writes use one PostgreSQL transaction for effects, ordinary
activity projection and immutable `authorization_audit`. Authority/session state
is reloaded under a transaction mutex shared by grants, Roles, user and session
writers, with a final identity/session check before commit. A revocation that
commits before the mutation's authorization check rejects the whole action;
once a mutation holds the lock, revocations serialize after its commit. A
deferred database invariant protects the last enabled authenticatable
Administrator even through legacy writers. Audit failure rolls back effects;
denials produce security logs, not success audit.

## Coverage references

These references identify tests, not results for `5ac2da6`. See the
[fixture ledger](v1-cutover/fixtures.md) for build-specific evidence and gaps.

- `internal/authorization/authorization_integration_test.go`: actual migrations,
  explicit review and stale snapshots, scope/prerequisite rejection, immutable
  protected authority, defaults/new permissions, atomic Role replacement,
  revocation contention, audit failure, last-Administrator concurrency and a
  fresh-process restart probe retaining identities and relationships.
- `internal/handlers/customer_permissions_integration_test.go`: production
  router/session/DB cutover, editor denial, custom/renamed/empty grants, Customer
  mutation/audit, 403/404 distinction, financial projection denial, API/browser
  context allowlist, assignment loss and filtered search.
- `TestCustomerPermissionsPersistedBrowser`: Chromium through production HTTP,
  CSRF and PostgreSQL; persisted create/edit, hidden restricted inputs and a
  protected Administrator's grant revocation through the real Role editor.

Run the persisted browser test with `BROWSER_TESTS=1`, an installed Chromium
`BROWSER_EXECUTABLE`, Playwright dependencies, and an explicit disposable
`FREEFSM_TEST_DATABASE_URL`. Ordinary `make test` skips browser opt-ins; those
skips are not acceptance evidence.

The coordinator must verify the completed ticket before closure.

## Catalog correction and shared audit (migrations 056–057)

Migration 056 corrects export scopes and View/facet prerequisites using a closed
product-defined prerequisite table. Parent-bounded grants need an eligible
compatible parent View; the actual resource/facet must still be authorized at
runtime. Recorded invalid grants are preserved but do not provide effective
authority. The Role editor reports missing prerequisites for explicit repair;
pending approvals for affected Roles are invalidated. Missing views are never
auto-granted to existing nonprotected Roles. Job actions require their own
runtime checks.

Migration 057 shares `internal/protectedaudit` between authorization mutations
and host recovery. Product events retain their effective Role and scope; host
recovery records `actor_kind=deployment-operator` and the host UID, with NULL
product actor, Role and scope. The `action` column preserves the former
`permission` values and also represents the distinct host recovery action.
Credentials, session/recovery revocation, ordinary activity and immutable recovery
audit commit together. Historical ordinary activity is not promoted into invented
immutable history. No audit browsing interface is introduced.

See the [historical integration review](v1-integration-19-107.md) for earlier
catalog and regression evidence.
