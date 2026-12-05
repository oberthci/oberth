# Hold qualifications and refusal details

A source patch makes earlier passes and later-passing in-flight main-source checks stale.
Show affected steps and their whole passed before patch / passed before patch; not predictive
qualification: those checks did not validate the live fix. Plans cannot certify cheap,
side-effect-free replay; names like lint or test prove no safety. Empty changes and steps with
no main-source input add no stale passes; unresolved scopes are conservative. Later private
checkouts receive the patch. Stale facts survive restarts and empty fixes and cannot predict RF.

assist_count counts attempted interventions, including no-exec resume and unknown dispatch;
execs in one generation share a cycle, not a count of successful fixes. Competing resume adds none.
A refusal after acceptance counts zero when no rerun was dispatched: refused after accept, no
dispatch. Unknown dispatch counts; read the receipt first.
Show ordered steps, actors, outcomes and fixed causes from cycle history. Assist opt-in alone with
all steps passing and no interventions stays
ordinary evidence; never rely on zero assist_count alone. Read run_get assistance_exclusion's
frozen reason and step; promotion refusals identify both. Schema upgrades freeze recoverable
historical causes; absent facts show hold state unknown and (unknown) step, distinct from root.
Generation-bound helper native output determines outcomes; missing receipts stay unknown.
Neither finalization time nor the reader's clock proves expiry; hold expired needs a recorded
expired outcome. Persistent receipt failures leave a hold-report warning in run_get detail;
evidence settling and patch cleanup continue.

Pending/running siblings permit live resume; final native receipts must still settle, or resume
refuses. Both offer types pause idle TTL during sibling activity, capped at four hours from first
failure. Native deadlines keep counting; native deadlines allow arming. Holds need one second plus
the observed command duration remaining, capped by the earliest native deadline; short budgets
refuse with
"native deadline too soon". Accepted reruns finish under native deadlines; failures after expiry
end assistance. Waits, fixes and restarts never renew TTL or cap.
Default offers use assist.default_ttl_seconds (shipped as 1200 seconds); explicit -o oberth.assist=1
uses assist.ttl_seconds (default 1200 seconds). Read run_hold_list for remaining time and expiry.
An idle hold occupies its Pod and run capacity.
Consumed outputs.result, unresolved output paths and unsupported globals prevent arming;
literal outputs.result text does not. Remaining secret routes refuse assistance.
Input artifacts retain normal mounts and content digests in the same Pod; changed inputs refuse
resume. The rerun produces output artifacts. Patches cover /work/src except
declared output paths; input copies elsewhere in source can be captured. Optional inputs,
overlapping source/output/volume paths, writable mirrors, remount capabilities, credential routes
and unresolved origins refuse by input.
