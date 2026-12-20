"use strict";
// One meaning for every pill; execution verdicts that already explain themselves stay plain.
const statusGlossary = {
 review: "Ready for review. A reviewer needs to check the work.",
 blocked: "Work needs help. Resolve the reason shown to continue.",
 merged: "On main or released. Close it when done.",
 held: "Paused for a fix. An agent can repair it and resume the run.",
 "held for a fix": "Paused for a fix. An agent can repair it and resume the run.",
 assisted: "An agent helped this run. Its pass does not count as evidence.",
 fixed: "Execution resumed after a patch. Follow the run for its result.",
 "credential withheld: not default branch": "No credentials: not the default branch. Check the branch.",
 "credential withheld: default unverified": "No credentials: default branch not verified. Check the connection.",
 "passed before patch": "This pass was before a patch. Check the patched run's result.",
 "withheld detail": "Your access hides private details. Ask an administrator for access.",
 cancelled: "Stopped before finishing. Start a new run if needed.",
 abandoned: "Stopped without publishing. Publish again when ready.",
 expired: "Time ran out. Request the action again if needed.",
 interrupted: "Stopped without a result. Check the logs before running again.",
 pending: "Not started yet. Watch for the result.",
 requested: "Requested, with no result yet. Watch for completion.",
 delivered: "Published to its destination. Check the delivered change.",
 skipped: "This step did not run. Check its conditions if it was needed.",
 unknown: "No confirmed result yet. Check the run and its logs."
};
