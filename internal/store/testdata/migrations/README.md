# Supported database recovery

The supported schemas are 22 through 34. Server startup applies all retained
steps in one transaction.
Schema 23 is also the schema of v0.30.58, the pinned public base.
Backup inspection and restore preserve the archived bytes; they never migrate a
database. Restore verifies before publishing the database or host pins.

For an older backup: “Backup schema 18 is too old. Restore with its release, then
upgrade via v0.30.58 to this one.” Use the backup's source release for both archive
kinds, preserving a full backup's matching-schema requirement. Upgrade the recovered
installation to v0.30.58 (schema 23), verify a fresh backup, then upgrade here. Keep
the original archive until recovery and the fresh backup have been verified.

`schema22` pins the last migration's source and `schema23` pins v0.30.58.
Each gzip database has a JSON preservation oracle and a frozen builder, with
SHA-256 digests and its source tree. Release coverage resolves those trees from
published ancestry and checks records, authority, observations, receive receipts,
assistance history and the complete audit chain. Schemas 22 and 23 share a layout; schema 24 adds one priority column.
The 22-to-23 step removes retired derived issue fields; 23-to-24 sets every priority to medium.

`schema24` pins the pre-change batch tree and its frozen builder. The 24-to-25
step widens cycle causes for the four hold expiry clocks, preserving all cycle
rows, constraints and audit evidence; fresh creation uses the same step.

`schema25` pins the batch writer with every hold expiry cause. The 25-to-26 step
backfills per-owner retained Task counts and adds expiry indexes and transactional
counter triggers without changing existing rows. Fresh creation composes both
steps. Recovery uses the previous writer with its verified pre-upgrade backup in
empty storage, losing later writes; there is no reverse migration.

`schema26` pins the batch writer with per-owner Task counts and adds certificate
identities: the installation administrator, an enrolled lane with an expiry and a
revoked lane. The 26-to-27 step adds one certificate record per key (the current
certificate's digest and its issued lifetime) without changing existing rows. Only
the current installation administrator gets a record, the one install writes; other
keys renew after an administrator's uplink_cert. Fresh creation composes all steps.

`schema27` pins the public writer before multiple milestone memberships. Schema 28
moves each single membership to `issue_milestones` and removes the old JSON field
in the same migration transaction. Issues and milestone parents retain their IDs,
revisions and audit history. Recovery uses the previous writer and its backup.

`schema28` pins the v0.30.66 writer. The 28-to-29 step retires obsolete string
advice in event envelopes and hold payloads. Hold facts, authored data and current
structured advice are preserved; decoding failures do not imply database damage.

`schema29` pins the v0.30.70 writer before the run-list export projection.
The 29-to-30 step derives a compact default-ref record for each payload.
Payload bytes, their digests and audit evidence stay intact. The same
transaction that inserts a new payload also inserts its projection.
The same migration drops the per-owner Task counts, their triggers and indexes,
and strips session references from retained Tasks. Task rows, states and results
are preserved. Restore a verified schema 29 backup to return to the previous writer.

`schema30` pins the batch writer immediately before agent bookings.
The 30-to-31 step adds an empty `agent_leases` table. Existing issue claims,
transport sessions and run-list projections keep their records. The schema 30
reader refuses the migrated database. Restore a verified schema 30 backup to
return to that writer.


`schema31` pins the assembled schema 31 writer, with a bridge booking created
by that writer over the schema 30 fixture's migrated data. The 31-to-32 step
replaces `agent_leases` and drops bookings without a token digest. Issue claims,
transport sessions, run-list projections and retained Tasks stay intact.
Restore a verified pre-upgrade backup to return to its writer.

`schema32` pins the assembled schema 32 writer, including the scoped bridge
and child bookings. The 32-to-33 step adds nullable `assist_cycles.fix_sha`.
Earlier cycles keep NULL. A commit-backed dispatch seals its fix SHA and the
patch link with the existing assist audit. The previous writer refuses the
upgraded database.

`schema33` pins the public schema 33 writer, including an issue whose original
priority and authored waiting fields were set through the old update action.
Schema 34 adds the backlog priority and removes the authored work and waiting
fields and their retired activity entries. Issue IDs, native state, memberships, priorities, claims and delivery evidence
are preserved. Restore a verified schema 33 backup to return to its writer.

`schema34` pins the v0.30.76 writer: its builder ran in the v0.30.76 tree over
the schema 33 fixture's migrated data. The 34-to-35 step adds four indexes for
one-run proof log reads (`promotion_source_run`, `publication_promotion_delivery`,
`publication_object_delivery` and `run_trimmed`) and changes no record; the
migrated layout equals a fresh one. The schema 34 writer refuses the upgraded
database and leaves its bytes unchanged. Restore a verified schema 34 backup to
return to v0.30.76.
