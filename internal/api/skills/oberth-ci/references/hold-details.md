# Holds

Source patches stale earlier and later-passing in-flight main-source checks: show passed before
patch / passed before patch; not predictive. They did not validate the fix. Empty changes/non-source steps add no stale passes; unresolved scopes are conservative.
Later checkouts get patches. Stale facts survive restarts/empty fixes and cannot predict RF.

assist_count counts attempted interventions, including no-exec resume and unknown dispatch;
execs share a generation cycle, not a successful-fix count. Competing resume adds none. A
refusal after acceptance counts zero when no rerun was dispatched: refused after accept, no
dispatch. Unknown dispatch counts; read the receipt first. Show history: ordered steps, actors,
outcomes and fixed causes.
Assist opt-in with all steps passing and no interventions stays ordinary evidence.
Never rely on zero assist_count alone. Read run_get assistance_exclusion's
frozen reason and step; promotion refusals identify both. Upgrades freeze known causes; absent facts show hold state unknown and (unknown) step.
Native generation receipts determine outcomes; missing receipts stay unknown. Only a recorded
expired outcome proves hold expired. Receipt failures leave a hold-report warning in run_get
detail; evidence settling and patch cleanup continue.

Pending/running siblings permit live resume; native receipts must settle. Sibling activity pauses
idle TTL, capped at four hours from first failure. Native deadlines keep counting; arming is allowed.
Resume needs one second plus command duration before the earliest deadline or refuses with
"native deadline too soon". Accepted reruns finish under native deadlines; later failures end assist.
Notice: assist.notice_ttl_seconds (300s), at most TTL. First exec, held logs, run_patch or resume
grants assist.default_ttl_seconds (shipped as 1800 seconds) for default offers; -o oberth.assist=1
uses assist.ttl_seconds (default 1800 seconds). No further TTL/cap renewal. run_hold_list: remaining
time, expiry and clock reason. Holds occupy Pod/run capacity. Refusal stats: "hold processes remain" means a complete nonempty scan; retry after
exit or abandon. "hold scan unavailable; retry resume" means an incomplete scan; retry, check procfs if persistent. Consumed outputs.result, unresolved output paths and unsupported globals
prevent arming; literal outputs.result text does not. Downstream secret routes still refuse assistance.
Private input copies are digest-checked; edits refuse resume.
Shared writers and secret readers arm patch-only: no exec or filesystem export.
For "shared storage", mount it read-only (readOnly: true) or use a per-run claim.
Other guards permitting, that enables exec. Patch-only resume takes a unified source diff in
patch; omit for plain rerun. Only submitted edits enter run_patch.
Pod/sidecars/mounts/run claims stay allocated; CPU/memory/storage charges continue.
No extra claim/cache copy. Limits: 256 text files / 4 MiB; helper transfer 8 MiB.
Outputs upload after main exits. Patches cover /work/src except declared outputs;
Source input copies can be captured. Optional/overlapping/remountable/secret/unknown inputs refuse.
