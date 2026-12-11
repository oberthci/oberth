"use strict";
// One meaning for every pill; execution verdicts that already explain themselves stay plain.
const plainStatuses = ["running", "passed", "failed", "queued", "open", "closed", "online", "offline"];
const statusGlossary = {
 all: "Every item in this view. Pick a tab to narrow the list.",
 landed: "On main. It will ship in the next release.",
 released: "Shipped in a release. The issue can be closed.",
 review: "Ready for review. A reviewer needs to check the work.",
 waiting: "Work needs help. Resolve the reason shown to continue.",
 stale: "No recent activity. Check whether work can continue.",
 active: "Someone is working on this. Follow their progress here.",
 todo: "Work has not started. Someone needs to take it on.",
 working: "Someone is working on this. Follow their progress here.",
 backlog: "No one is working on this. Someone needs to take it on.",
 blocked: "Work needs help. Resolve the reason shown to continue.",
 merged: "On main. It will ship in the next release.",
 idle: "The last worker left. Someone needs to take over.",
 closed: "Finished issues. Reopen an issue if more work is needed.",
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
function updateStatusGlossary(status) {
 const seconds = Number(status.settings?.find(setting => setting.name === "active issue stale seconds")?.value);
 if (!Number.isFinite(seconds) || seconds <= 0) return;
 const age = seconds % 3600 === 0 ? seconds / 3600 + "h" : seconds % 60 === 0 ? seconds / 60 + "m" : seconds + "s";
 statusGlossary.idle = "The last worker left over " + age + " ago. Someone needs to take over.";
 document.querySelectorAll(".state.work.idle").forEach(pill => { pill.title = statusGlossary.idle; });
 statusTips.get("idle")?.replaceChildren(statusGlossary.idle);
 const legend = statusTips.get("Issue views glossary");
 if (legend) [...legend.querySelectorAll(".legend-entry")].find(entry => entry.firstElementChild.textContent === "Idle")?.lastElementChild.replaceChildren(statusGlossary.idle);
}
const statusTips = new Map();
let statusInfoID = 0, activeStatusTip;
function statusInfo(word, meaning = Object.hasOwn(statusGlossary, word) ? statusGlossary[word] : null) {
 if (!meaning) return null;
 if (!statusTips.has(word)) {
  const tip = h("span", {id: "status-meaning-" + ++statusInfoID, class: "status-tip", role: "tooltip", popover: "manual"}, meaning);
  document.body.append(tip); statusTips.set(word, tip);
 }
 const tip = statusTips.get(word);
 const show = () => { if (activeStatusTip && activeStatusTip !== tip) activeStatusTip.hidePopover(); activeStatusTip = tip; tip.showPopover(); placeSummary(tip, button); };
 const hide = () => { tip.hidePopover(); if (activeStatusTip === tip) activeStatusTip = null; };
 const button = h("button", {type: "button", class: "status-info", "aria-label": "About " + word, "aria-describedby": tip.id,
  onmouseenter: show, onmouseleave: () => { if (document.activeElement !== button) hide(); }, onfocus: show, onblur: hide,
  onclick: event => { event.preventDefault(); event.stopPropagation(); show(); },
  onkeydown: event => { if (event.key === "Escape") { event.stopPropagation(); hide(); } }});
 return button;
}

// One glossary per strip, using its existing tab labels.
function tabGlossary(definitions, label) {
 const meanings = {
  running: "Work is running or waiting. Follow it for the latest result.",
  failed: "Execution failed. Check its logs before trying again.",
  passed: "Execution passed. Check any warnings before using it as evidence.",
  attention: "A repository needs a check. Resolve the reason in its row.",
  healthy: "No problems are shown. Keep following the latest runs.",
  description: "Issue details and history. Check the notes before continuing.",
  runs: "Runs linked to this issue. Open a run to see its result."
 };
 const content = h("span", {}, definitions.map(([key, title]) => h("span", {class: "legend-entry"}, h("b", {}, title),
  h("span", {}, statusGlossary[key] || meanings[key]))));
 const button = statusInfo(label + " glossary", content);
 statusTips.get(label + " glossary").classList.add("status-legend");
 return button;
}
