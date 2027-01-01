# Time Entry correction and Void cutover

Migration `085_time_entry_history` is additive. It preserves identifiers, subjects,
intervals, notes, Job links, creation source, existing audit and all GPS. It grants
no permissions. Existing nonprotected Roles retain exactly their current grants.

The accepted Service Entry migration is `085_asset_service_entries`; this
migration is `085_time_entry_history`. The runner sorts complete filenames and
keys `schema_migrations.name` by the complete filename without `.up.sql`, not by
the numeric prefix. Both identities are retained: fresh installation runs Asset
Service Entries first, while an installation that already applied either one
adds only the missing migration. Their domain tables and history are independent;
renaming a previously applied identity would incorrectly attempt it again.

Every installed entry receives one immutable `retained_at_upgrade` snapshot at
the actual migration time, with no invented historical actor. This records the
projection known at cutover, **not** an assertion about its original creation or
an earlier revision. Existing clock observations remain independent evidence.
The Job title snapshot is the title known at cutover; new links capture their
then-current title. A later Job rename never rewrites that retained identity.

The Product Administrator reviews retained interval warnings against source
records before relying on the affected time. `time_entry_review_required` exposes
invalid/future intervals and overlapping nonvoid entries without altering them.
Authorized entry details and list rows display a review warning without exposing
the other conflicting entry. Resolve each conflict with an independently granted,
reasoned correction, or terminal Void and a replacement closed manual entry.
Before/after facts, actor identity and acceptance time are retained atomically.
New writers continue to reject overlap while review is pending; they never trim,
split, backfill GPS, fabricate an end, or convert Job time to standalone time.

From `018_time_entries` until `053_active_time_entry_invariant` is installed,
source inspection and the migration runner stop an upgrade if any user has
more than one entry with no clock-out. The check includes manual entries,
standalone time and links to archived Jobs. It runs before pending migrations,
again under the `042` settlement locks before tenancy backfill, and finally
under `053`'s own lock. Keep writers stopped throughout the upgrade.

Preserve the database and have the Product Administrator review the original
records before any repair or retry. A later clock-in does not establish an end
time. The check never closes an entry or changes a Job link. After `053` the
installed unique index enforces the rule; `085_time_entry_history` updates it
to exclude Voids.

Void ends the active effect without filling a missing clock-out. It is terminal,
retains recorded GPS, and is excluded from active clocks and ordinary lists.
`/time-entries?include_void=true` explicitly includes retained Void records; their
duration is labelled excluded rather than contributing time. The field API
continues to permit clocks only. Responsive web owns manual Create, Correct and
Void, each under its independent O/J/A grant.
