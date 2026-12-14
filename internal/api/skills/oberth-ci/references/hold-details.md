# Holds

Source patches stale in-flight main-source passes: patch was not checked by every step.
Empty/non-source edits add none; unresolved scopes stay conservative. Later checkouts get patches.
Facts survive restarts/empty fixes; RF stays unproven.

assist_count: attempted interventions, including no-exec resume and unknown dispatch; Execs share a
generation cycle, not successful fixes. Competing resume adds zero. A refusal after acceptance
counts zero when no rerun was dispatched: refused after accept, no dispatch. Unknown dispatch
counts; read receipt. Show ordered steps, actors, outcomes, fixed causes. Assist opt-in with all
steps passing and no interventions stays ordinary evidence. Never rely on zero assist_count alone.
Read run_get assistance_exclusion's frozen reason and step; promotion refusals identify both.
Upgrades freeze known causes; missing facts show hold state unknown and (unknown) step. Native
receipts decide outcomes; absent is unknown. Only recorded expiry proves hold expired, never
finalization/reader time. Receipt errors add a hold-report warning in run_get detail; evidence
settling and patch cleanup continue.

Pending/running siblings allow resume once native receipts settle. Sibling activity pauses idle TTL,
capped at four hours from first failure. Native deadlines keep counting and allow arming. Resume
needs one second plus command duration before the earliest deadline or refuses with "native deadline
too soon". Accepted reruns keep native deadlines; later failures end assist. Notice:
assist.notice_ttl_seconds (300s, max TTL). First exec/held logs/run_patch/resume grants
assist.default_ttl_seconds (shipped as 1800 seconds) to default offers; -o oberth.assist=1 uses
assist.ttl_seconds (default 1800 seconds). No TTL/cap renewal. run_hold_list: remaining_seconds is
remaining time; ttl_seconds is configured. Read expiry/clock reason. Refusal stats: "hold processes
remain" means a complete nonempty scan; retry after exit or abandon. "hold scan unavailable; retry
resume" means an incomplete scan; retry, check procfs if persistent. Consumed outputs.result,
unresolved output paths and unsupported globals prevent arming; literal outputs.result text does
not. Downstream secret routes refuse assist. Private input digests reject edited copies. Shared
writers and secret readers arm patch-only: no exec or filesystem export. For "shared storage", mount
it read-only (readOnly: true) or use a per-run claim. Other guards allow exec. Patch-only: diff in
patch; omit to rerun. Max 1 MiB JSON-RPC request with escaping/metadata. Only submitted edits enter
run_patch. Holds use run capacity. Held helpers need 64 MiB (measured 47–52 MiB), plus exec memory.
Pod/sidecars/mounts/run claims stay allocated; CPU/memory/storage charges continue. No extra
claim/cache copy. Overlay: 256 text files; 5 MiB/file, 7 MiB total; diff 4 MiB; helper 14 MiB.
Outputs upload on main exit. Patches cover /work/src except declared outputs; source input copies
can be captured. Optional/overlapping/remountable/secret/unknown inputs refuse.
