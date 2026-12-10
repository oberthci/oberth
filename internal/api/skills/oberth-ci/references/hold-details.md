# Holds

Source patches stale earlier/later in-flight main-source checks: show passed before patch / passed
before patch; not predictive qualification. These checks did not validate the fix. Plans/test names
cannot certify replay. Empty changes and steps without main-source input add no stale passes;
unresolved scopes are conservative. Later private checkouts get patches. Stale facts survive
restarts and empty fixes and cannot predict RF.

assist_count counts attempted interventions, including no-exec resume and unknown dispatch; execs
share a generation cycle, not a successful-fix count. Competing resume adds none. A refusal after
acceptance counts zero when no rerun was dispatched: refused after accept, no dispatch. Unknown
dispatch counts; read the receipt first. Show history: ordered steps, actors, outcomes and fixed
causes. Assist opt-in with all steps passing and no interventions stays ordinary evidence. Never
rely on zero assist_count alone. Read run_get assistance_exclusion's frozen reason and step;
promotion refusals identify both. Schema upgrades freeze recoverable historical causes; absent facts
show hold state unknown and (unknown) step, distinct from root. Generation-bound native receipts
determine outcomes; missing receipts stay unknown. Neither finalization time nor the reader's clock
proves expiry; hold expired needs a recorded expired outcome. Receipt failures leave a hold-report
warning in run_get detail; evidence settling and patch cleanup continue.

Pending/running siblings permit live resume; native receipts must settle or resume refuses. Both
offers pause idle TTL during sibling activity, capped at four hours from first failure. Native
deadlines keep counting and allow arming. Holds need one second plus the observed command duration
before the earliest native deadline; short budgets refuse with "native deadline too soon". Accepted
reruns finish under native deadlines; failures after expiry end assistance. Notice:
assist.notice_ttl_seconds (300s), at most TTL. First exec, held logs, run_patch or resume grants
assist.default_ttl_seconds (shipped as 1800 seconds) for default offers; -o oberth.assist=1 uses
assist.ttl_seconds (default 1800 seconds). No further TTL/cap renewal. run_hold_list: remaining
time, expiry and clock reason. Holds occupy run capacity. Refusal stats: "hold processes remain"
means a complete nonempty scan; retry after exit or abandon. "hold scan unavailable; retry resume"
means an incomplete scan; retry, check procfs if persistent. Consumed outputs.result, unresolved
output paths and unsupported globals prevent arming; literal outputs.result text does not. Remaining
secret routes refuse assistance. Inputs keep Pod copies and digests; edits refuse resume. Private
mirrors can arm. For "shared storage", mount it read-only (readOnly: true) or use a per-run claim.
Outputs upload after main exits; fixes then refuse. Patches cover /work/src except declared outputs;
input copies in source can be captured. Optional, overlapping, remountable, secret or unknown inputs
refuse.
