# Migration fixtures

Each schemaN.json records source_tree, the Git tree of the exact source used
to build schemaN.sqlite.gz, sha256, the uncompressed database digest, and
builder_sha256, the digest of schemaN_build_test.go.txt copied into that tree.
Tree identity depends on file names, modes and contents, so replaying commits
preserves it. Commit IDs also depend on history and can change during replay.

To reproduce a fixture, archive its source_tree into a scratch directory.
Copy schemaN_build_test.go.txt to internal/store/migration_fixture_build_test.go
there, then run TestBuildMigrationFixture with OBERTH_SCHEMA_FIXTURE naming
a new database path and OBERTH_FIXTURE_TREE naming that tree. Close the
database before compressing it with gzip (mtime 0). Add the uncompressed
database's SHA256 and the builder file's SHA256 to the builder's JSON,
keeping its complete record oracle.
The source tree must be reachable from the published history; validation
requires the actual tree object, its recorded schema declaration and membership
in `git log --format=%T HEAD`; a local object or another branch is insufficient.

Every forward step is indexed by its source schema in currentSchema and pins
that source's baseline. Add schemaN.sqlite.gz, schemaN.json and its builder
from the code that writes schema N. TestMigrationReleaseCoverage opens every
source fixture through the current Open and compares complete issue, run,
repository, grant and audit records. make guards runs this test explicitly.
It also resolves every source tree and checks every database digest in this
directory and its parent's schema fixtures, including fixtures outside the
current migration range. Missing objects or metadata/database pairs fail.
Git replacement objects cannot substitute a different source for the pin.

Schema 21-to-22 adds the live-hold candidate index. Active and unfinished runs
remain eligible; terminal runs seek by finish time. The frozen schema-21 image
and rollback test preserve run, cycle, receive, observation and audit records.

Schema 6 advances through the unchanged observation migration to schema 7.
Schema 7 adds archive ownership and receipts in the separate 7-to-8 step.
Its previous-code fixture preserves working/completed/failed observations,
the receive binding and a completed legacy purge receipt.
Tests inject real layout changes into the private open seam to prove whole-chain rollback.

Foreign keys stay enabled during every step. Changing foreign_keys inside the
transaction has no effect. Do not drop referenced tables: a drop can refuse or
cascade into dependent records. The first table-rebuild step needs a reviewed
foreign-key strategy and fixtures that prove dependent history is preserved.

Schema 9 is the landed S1 layout. Its previous-code fixture includes sealed failed
and open named cycles alongside the complete retained record oracle. The 9-to-10
step rebuilds only the child assist_cycles table; the frozen source has no incoming
foreign keys to that table. It never drops runs or disables foreign keys. The
transaction preserves every cycle column, recreates the open-node index and closed
cycle trigger, and permits empty root steps. Upgrade and injected-failure tests
prove record preservation, root insertion, index/trigger behavior and rollback.

Schema 10-to-11 rebuilds the same child table to permit an empty operator until the
first exec/resume. Existing pickup cycles derive their operator from the first
exec/resume audit; pickup actor/time remain in the unchanged audit. Schema-10
fixtures pin the prior source and complete history. Upgrade, attribution repair
and rollback tests preserve audit, foreign keys, indexes and terminal guards.

Schema 12-to-13 keeps the SQL layout and freezes assistance explanations in origin
JSON during upgrade. The schema-12 fixture comes from the source before that field
existed and includes held, expired, replaced, unknown, root, resumed and unused runs.
The step uses indexed durable facts once, preserves evidence flags and revisions,
and names missing history explicitly; it never infers expiry from the open clock.
Upgrade, page-boundary, historical run_get, freeze and rollback tests cover it.

Schema 13-to-14 adds native_timing after pickup attribution and retention audit indexes, without rewriting assistance, observations, receive receipts, grants or audit history. Migration failure preserves schema 13; backup verification and restoration accept each frozen supported layout.
The schema-13 fixture pins the landed assistance-exclusion source, including named
and root cycles and a frozen explanation; timing advances it without rewriting records.

Schema 14-to-15 records the selected repository SSH fingerprint. Existing rows start
without a receipt; unrecorded key files require explicit creation, rotation or removal.
The schema-14 fixture comes from the previous source; upgrade and rollback preserve
records, indexes and audit history. Private key bytes remain outside the database.

Schema 15-to-16 adds a partial index for recorded resume failures, bounding banner
lookup work even after many checkpoints or resumes without exits. The schema-15
fixture pins main's SSH-fingerprint layout and preserves its key receipt and
historical failure; upgrade and rollback tests preserve records.

Schema 17-to-18 moves Workflow snapshots and source-binding exports into the one
immutable, SHA-256-addressed payloads table. The store resolves references before
returning public values and verifying audit hashes; source identities, commits
and decisions stay inline. Schedule snapshots use the same codec. The schema-17
fixture pins previous code with real-shaped bindings and exact audit/receive data.

Stop the old server for upgrade. Each batch commits at most 16 rows or 4 MiB of
input plus one oversized row, then checkpoints the WAL. Committed references are
idempotent: interruption restarts the scan without duplicating payloads. Version
17 remains recorded until final verification and VACUUM, which needs spare disk
for the compact copy. Current-schema restore verifies the archived layout, then
migrates the staged copy before publication; explicit old-schema recovery stays exact.

Runs retain product history; receives retain replay/ref-head decisions; audit
retains its hash chain and authorization history. These have no count/age cap,
and their shared payloads are retained too. No scheduler or pruning is added.
Existing event maintenance retains ordinary events for 30 days, progress events
for 24 hours and at most 10,000 progress events after maintenance. Native timing
expires 30 days after terminal completion; active timing stays. Per-run limits
are 2,048 step keys, 2 KiB per timing receipt, 16 KiB per detail and a 256 KiB detail
dictionary. Native step projections retain one latest value per historical run.

Current-schema readers reject inline exports and Workflow snapshots with the
field path in the error. Only historical migration/archive verification accepts
the old inline layout. Upgrades to later targets still cross the bounded 17-to-18
conversion first. Each rewritten audit row is read back and resolved in its batch;
its original bytes must match before commit, including when resuming references.

The server chart sets SQLITE_TMPDIR=/var/lib/oberth before SQLite initializes,
putting VACUUM's compact copy on the writable data PVC rather than the limited
/tmp emptyDir. A /readyz startup probe allows 180 attempts at 10-second intervals
(30 minutes) before enabling liveness. During store.Open, the sampler has not run:
/livez only checks the initial health timestamp and turns 503 after five minutes;
/readyz stays 503. The startup probe therefore shields the offline migration from
that five-minute liveness window. Normal sampler health checks resume after startup.

schema17_api.golden records the exact Run, AcceptedRuns, Audit, audit head and
AdministrativeAudit JSON from the pinned schema-17 fixture, captured by commit
42a33fe5's public store readers before making them strict. It supplements the
independent prior-code fixture oracle and preserves the pre-migration API comparison.

Schema 18-to-19 assigns existing lock owners as their session labels and adds a guarded
issue session index. Expiry, revision, timestamps and the audit chain are preserved.
The schema18 fixture was produced from the public schema-18 tree with its public readers;
its builder resolves receive payload references before capturing the prior API oracle.
Upgrade and injected rollback tests pin existing locks without extending them.

Schema 22-to-23 removes authored todo/active and obsolete stale observations from
issue JSON in the version transaction. Waiting without a reason is cleared;
reasoned waiting and review remain authored. Issue revisions, times, bodies,
source attribution, lease history and audit stay intact. The schema-22 fixture
comes from the preceding source tree and contains both removed authored values.
The step adds no tables or indexes; live issue reads reuse run_repo_status.
