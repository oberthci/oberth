# Holds

Source patches stale main-source passes. Empty/non-source edits add none. Unresolved scopes stay
conservative. Later checkouts get edits. Facts survive restarts. RF unproven.

assist_count counts attempted interventions, including no-exec resume and unknown dispatch. Execs
share a generation cycle. Competing resume adds zero. A refusal after acceptance counts zero when
no rerun was dispatched: refused after accept, no dispatch. Read dispatch receipts. Show steps,
actors, ends, causes. Assist opt-in with all steps passing and no interventions stays ordinary
evidence. Never rely on zero assist_count alone. Recovered steps leave failed totals. run_get
assistance_exclusion freezes cause and step; promotion refusals name both. Upgrades freeze causes.
Missing facts show hold state unknown and (unknown) step. Receipts decide ends: `released`,
`expired`, `cancelled`, `resumed, passed`, `resumed, failed` or `failed` (hold lost). `resumed`
awaits result. Opened counts claim, look, exec or resume. Only recorded expiry proves hold expired.
Resume/release/expiry probe races log at DEBUG. See run_get and step logs. Receipt errors add a
hold-report warning in run_get detail; evidence settling and patch cleanup continue.

Resume with pending/running siblings once receipts settle. Only server waits pause idle TTL, up to
4h from first failure. Native deadlines keep counting and allow arming. Resume needs 1s + command
duration before earliest deadline or refuses with "native deadline too soon". Reruns keep
deadlines; later failures end assist. assist.notice_ttl_seconds: 300s, max TTL.
Default offer: claim/exec/run_patch/resume opens assist.default_ttl_seconds (default 1800s);
expect_s less. -o oberth.assist=1 is assist.ttl_seconds (default 1800 seconds).
Use claim answer's end; list clocks have no lag bound.
remaining_seconds is time left; open_by: end; seconds_after_open: open budget. Read clock reason.
"hold processes remain" means a complete nonempty scan; retry after exit or abandon. "hold scan
unavailable; retry resume" means an incomplete scan; retry,
check procfs if persistent. Arming rejects consumed outputs.result, unresolved output paths,
unsupported globals. Literal outputs.result is OK. Private input digests reject edits. Shared
writers and secret readers arm patch-only with no exec or filesystem export. For "shared storage",
mount it read-only (readOnly: true) or use a per-run claim. Other guards allow exec. Patch-only:
diff in patch; omit to rerun. Secret steps, held too, need push right on run ref. Max 1 MiB
JSON-RPC request with escaping/metadata. Only submitted edits enter run_patch. Holds use run
capacity. Helpers: 64 MiB (measured 47–52 MiB) plus exec memory. Pod/sidecars/mounts/run claims
stay allocated. CPU/memory/storage charges continue. No extra claim/cache copy. Overlay: 256
files; 5 MiB/file, 7 MiB total; diff 4 MiB; helper 14 MiB. Main exit uploads outputs. Patches
cover /work/src except declared outputs. Can capture source input copies.
Optional/overlapping/remountable/secret/unknown inputs refuse.
