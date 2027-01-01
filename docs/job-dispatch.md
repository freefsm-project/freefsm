# Reviewed Job dispatch

Open **Dispatch Job** from an active Job, or drag a calendar/dispatch card into a
slot. A drag only opens the same proposal dialog. It preserves the exact elapsed
duration and shifts an existing arrival window by the proposed start delta;
adding a person retains the other equal assignees. Nothing changes before
**Review dispatch → Confirm dispatch**. Cancel discards the proposal.

The form supports scheduled/unassigned and unscheduled/assigned Jobs. Clear both
planned times and the arrival window to unschedule, or use **Propose
unscheduling**. The independent due date remains in Job details. It is a local
date: changing the company timezone does not reinterpret it. A Job becomes
overdue on the following company date unless its semantic Status category is
Completed or Canceled. Dispatch never changes Status.

## Time and permissions

- All four operational instants are edited in the displayed company IANA
  timezone. Ambiguous daylight-saving wall times require an explicit `±HH:MM`
  offset. Nonexistent wall times and offsets inconsistent with that zone are
  rejected. Review displays the selected offset. Seconds and fractional seconds
  are preserved; drag geometry never determines persisted duration.
- `job.schedule` controls only interval/window changes; `job.assign` controls
  only the equal-assignee set. `directory.view` independently authorizes new
  person selections. Neither requires `job.edit`. Details/create cannot submit
  scheduling, assignments or legacy visits around this boundary.
- Disabled people remain visible as unavailable when retained. New assignments
  to them are rejected. Missing compatible Job View grants warn; assignment
  does not grant any authority. No primary or assignment-role semantics apply.
- Overlap requires a common assignee and intersecting half-open intervals.
  Completed/Canceled active Jobs still participate. Every current overlap must
  be explicitly acknowledged. Other simultaneous Jobs require no acknowledgment.
  Beyond-due scheduling warns but remains permitted.

## Transaction and retry contract

The production web command is `GET/POST /jobs/{id}/dispatch`. Initial POST stores
a user/Job-bound, 30-minute review of the entire proposed state, current Job
revision, company zone, assignee warnings and overlap revisions. Confirmation
submits that opaque review identity and, when needed, `acknowledge_overlaps=true`.
Submitted fields cannot alter the stored proposal during confirmation.

The command takes the shared authority mutex before reading current identity,
session, effective grants, lifecycle, assignments and overlaps. Existing Job,
directory, assignment and authority writers share this mutex. The Job and review
are locked; all selected people are checked under the same transaction. Any
new/changed overlap, changed assignment set, warning or baseline requires a fresh
review. The interval/window, normalized assignments, legacy read projection and
immutable protected audit commit together. Audit/storage failure rolls back the
whole command. Unchanged desired state preserves Job attribution. Repeating a
committed review never repeats effects or audit; the existing online save-action
receipt reconciles lost HTTP responses before retry.

Legacy POST drag URLs (`/schedule/dispatch`, `/schedule/move`,
`/schedule/calendar/move`) redirect to proposals, never mutate. The public field
API deliberately has no dispatch action, including for an Administrator bearer.

## Existing-installation cutover

Migration `076_job_dispatch.up.sql` retains each existing Job and assignment row
in `job_dispatch_legacy_inventory`. Valid timestamp-with-timezone intervals and
normalized equal-assignee relationships retain their identities and instants.
The due date is captured once in the configured company timezone into a SQL
`date`; its original timestamp remains in the inventory. No overlap
acknowledgments, historical actors, dispatch times, or nonprotected Role grants
are invented.

Unknown zones for dated Jobs, incomplete/reversed intervals, invalid arrival
windows, legacy visits and assignment labels such as `primary` require review.
The Phase 3 Go runner also compares `jobs.assignments` and `job_assignments`
in both directions. Missing or partial arrays, duplicate IDs, conflicting
`preserved_user_id` values and name discrepancies require review. Matching
nonempty JSON alone is acceptable. An already recorded `076_job_dispatch`
does not run again.

**Malformed scalar entries in assignment arrays block migration even with
approval.** Preserve the original evidence and resolve the malformed entries
on the prior installation before retrying the upgrade.

### Offline dispatch review

Before upgrading, back up the stopped database, files and state. If migration
stops immediately before `076_job_dispatch`, keep traffic, workers and other
writers stopped. Follow [offline review](authorization-preflight.md#offline-review-before-job-dispatch)
for the locked checkpoint, private stdin/stdout requirements and activation
if pending. Resolve earlier gates separately. Authenticate **each command**
as an active protected Administrator in the Job's company with no forced
password change. Neither a legacy label nor host access qualifies.

```sh
umask 077
freefsm -config /path/to/config -upgrade-review dispatch-review <request.json >job-review.json
```

1. For each reported Job, supply `email`, `password` and numeric `job_id`
   in `request.json`. Inspect the returned `job_id` and `source` privately:
   the full Job and its assignment rows ordered by relationship ID. Check
   both representations and the company timezone. Never infer a person,
   primary assignment, offset, interval or historical acknowledgment.
2. Prepare `decision.json` **after review** with `email`, `password`, the
   same `job_id`, the complete unchanged `source` object, a nonblank `reason`
   and a `plan` object. Preserve numeric precision and nulls. Exclude secrets
   from the reason. The following illustrates only `plan`; include every key:

```json
{
  "start": "2020-11-01T01:30:00-05:00",
  "end": "2020-11-01T02:15:00-05:00",
  "arrival_start": "2020-11-01T01:00:00-05:00",
  "arrival_end": "2020-11-01T01:45:00-05:00",
  "due_date": "2020-11-02",
  "assignee_ids": [42, 57]
}
```

Use JSON `null` for absent interval/window/date values and `[]` for no assignees.
Use absolute RFC 3339 timestamps with `Z` or an explicit `±HH:MM` offset for
every instant. PostgreSQL accepts offsets from `-15:59` through `+15:59`.
Use microsecond precision: digits beyond the sixth fractional place must all
be zero. Supply both `start` and `end` or leave both null. The start must
precede the end in absolute time, even when their offsets differ. An optional
arrival window requires both bounds and a scheduled start. The start may
equal either bound, including when both bounds are the same instant.

Supply `assignee_ids` as unique numeric IDs. Retain all existing
relational assignees and resolvable JSON `user_id` values. A conflicting
`preserved_user_id` requires human review. Keep this form metadata in the
original source; it never requires adding that person as a current assignee.
An ordinary post-cutover dispatch can remove an assignee prospectively.
Existing assignment IDs and historical labels are preserved;
labels are no longer operational semantics. Legacy visits remain recorded
historical source, never additional schedules. New relationships may only name
reviewed same-company people. The decision records a current review only.

An existing relationship or recorded JSON `user_id` may be retained while
disabled. Stop on unresolved conflicts. The user remains unavailable and
is never enabled by migration. This narrow
cutover exception does not permit new disabled selections. The migration holds
the shared authority fence and restores the normal availability trigger in the
same transaction; failures roll back the temporary trigger change as well.

### Retry and earlier staged approvals

Submit the reviewed decision:

```sh
freefsm -config /path/to/config -upgrade-review approve-dispatch <decision.json >result.json
```

`approve-dispatch` checks the schedule, offsets and precision before staging.
Invalid input leaves any previous decision in place. The command returns `{}`
after staging or replacing that Job's decision
and recording `cutover.dispatch.approve` atomically. The latest maintenance
audit must match the reviewer and Role and bind the Job ID, source, plan,
reviewer, review time and reason by digest. **Re-review every legacy staged
approval lacking this audit**, even for a Job otherwise requiring no review.
Migration preflight also checks previously staged plans against the current
schedule and precision rules. If a plan fails, fetch the source again with
`dispatch-review`, review the exact instants against the evidence and submit
a corrected decision with `approve-dispatch`. Never round a timestamp to pass
validation or edit approval or audit rows manually.

Staging does not complete validation. Run `freefsm -config /path/to/config -migrate`
separately. Under lock the runner and migration recheck the audit, current
authority, exact source, dates, intervals and retained IDs. A failure rolls
back that migration; earlier migrations, activation and staged decisions can
survive. Check the ledger, approvals and audit after interruption or lost
output. A repeated approval writes a new decision and audit. Fetch the source
again and review corrections before resubmitting. Keep access closed until
migration succeeds; use the documented binary-plus-backup process for rollback.

## Acceptance evidence

`internal/handlers/job_dispatch_integration_test.go` exercises production routing
and migrated PostgreSQL: review/cancel boundary, exact cross-midnight interval,
DST gap/folds, independent grants, unavailable people, incompatible grants,
current overlap acknowledgment, simultaneous scheduling, commit-time authority
loss, audit rollback, due-date independence and same-review replay. The Chromium
journey uses real CSRF/session middleware, calendar drag, shared dialog, phone
layout, keyboard dismissal, validation retention and a lost post-commit response.
`internal/database/job_dispatch_migration_integration_test.go` proves failed
cutover preservation and explicit reviewed mapping without historical invention.
