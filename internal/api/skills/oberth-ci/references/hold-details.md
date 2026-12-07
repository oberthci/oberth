# Hold qualifications and refusal details

Source patches stale earlier and later-passing in-flight main-source checks: show passed before
patch / passed before patch; not predictive qualification. These checks did not validate the
fix. Plans and lint/test names cannot certify safe replay. Empty changes and steps without
main-source input add no stale passes; unresolved scopes are conservative. Later private
checkouts get patches. Stale facts survive restarts and empty fixes and cannot predict RF.

assist_count counts attempted interventions, including no-exec resume and unknown dispatch;
execs share a generation cycle, not a successful-fix count. Competing resume adds none. A
refusal after acceptance counts zero when no rerun was dispatched: refused after accept, no
dispatch. Unknown dispatch counts; read the receipt first. Show history: ordered steps, actors,
outcomes and fixed causes. Assist opt-in with all steps passing and no interventions stays
ordinary evidence; never rely on zero assist_count alone. Read run_get assistance_exclusion's
frozen reason and step; promotion refusals identify both. Schema upgrades freeze recoverable
historical causes; absent facts show hold state unknown and (unknown) step, distinct from root.
Generation-bound native receipts determine outcomes; missing receipts stay unknown. Neither
finalization time nor the reader's clock proves expiry; hold expired needs a recorded expired
outcome. Receipt failures leave a hold-report warning in run_get detail; evidence settling and
patch cleanup continue.

Pending/running siblings permit live resume; native receipts must settle or resume refuses. Both
offers pause idle TTL during sibling activity, capped at four hours from first failure. Native
deadlines keep counting and allow arming. Holds need one second plus the observed command
duration before the earliest native deadline; short budgets refuse with "native deadline too
soon". Accepted reruns finish under native deadlines; failures after expiry end assistance.
Waits, fixes and restarts never renew TTL or cap. Default offers use assist.default_ttl_seconds
(shipped as 1200 seconds); explicit -o oberth.assist=1 uses assist.ttl_seconds (default 1200
seconds). Read run_hold_list for remaining time and expiry. An idle hold occupies its Pod and
run capacity. Refusal stats: "hold processes remain" means a complete nonempty scan; retry after
exit or abandon. "hold process scan unavailable" means an incomplete scan; retry, then check
procfs if persistent. Consumed outputs.result, unresolved output paths and unsupported globals
prevent arming; literal outputs.result text does not. Remaining secret routes refuse assistance.
Input artifacts keep mounts and content digests in the same Pod; changed inputs refuse resume.
Reruns produce output artifacts. Patches cover /work/src except declared output paths; input
copies elsewhere in source can be captured. Optional inputs, overlapping source/output/volume
paths, writable mirrors, remount capabilities, credential routes and unresolved origins refuse
by input.
