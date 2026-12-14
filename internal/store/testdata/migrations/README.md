# Supported database recovery

The supported schemas are 22 and 23. Server startup alone applies the retained
22-to-23 step in one transaction. Schema 23 is also the schema of v0.30.58,
the pinned public base; v0.30.59 has the identical store package. Backup inspection and restore preserve the archived bytes;
they never migrate a database. Restore verifies before publishing the database
or host pins.

For an older backup: “Restore with v0.30.59, then upgrade.” Stop at that release,
verify and restore the backup there, start its server to migrate the database to
23, take a fresh backup, and then upgrade. Keep the original backup until the
recovered installation and its fresh backup have been verified.

`schema22` pins the last migration's source and `schema23` pins v0.30.58, whose store is unchanged in v0.30.59.
Each gzip database has a JSON preservation oracle and a frozen builder, with
SHA-256 digests and its source tree. Release coverage resolves those trees from
published ancestry and checks records, authority, observations, receive receipts,
assistance history and the complete audit chain. The baseline layout is identical
for both schemas; the migration removes retired derived issue fields only.
