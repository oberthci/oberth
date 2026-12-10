"use strict";
// One meaning for every pill; execution verdicts that already explain themselves stay plain.
const plainStatuses = ["running", "passed", "failed", "queued", "open", "closed", "online", "offline"];
const statusGlossary = {
 landed: "On main, waiting for the next release.",
 released: "Shipped in a published release.",
 review: "Work is ready for someone to review.",
 waiting: "Blocked on the reason shown in the issue row.",
 stale: "This issue has not changed within its freshness window.",
 active: "Work has started; the Working view requires a live claim.",
 todo: "Work has not started yet.",
 working: "Has a live claim; the row shows its holder.",
 backlog: "No live claim, review, block, merge or idle claim.",
 blocked: "Blocked on the reason shown in the issue row.",
 merged: "On main, waiting for the next release.",
 idle: "A real claim ended over 2h ago; no live claim, review, block or merge.",
 held: "Execution is paused so an agent can inspect and fix a failure.",
 "held for a fix": "Execution is paused so an agent can inspect and fix a failure.",
 assisted: "An agent helped this run; its pass is not unassisted evidence.",
 fixed: "Execution resumed after a patch.",
 "credential withheld: not default branch": "Run credentials were withheld because this is not the default branch; its pass is not credentialed evidence.",
 "credential withheld: default unverified": "Run credentials were withheld because the default branch could not be verified. Check the forge connection and default branch, then request a rerun.",
 "passed before patch": "This pass was recorded before a patch and does not predict the patched code. Follow the patched run for its result.",
 "withheld detail": "Your access permits the summary but withholds private details.",
 cancelled: "Execution was stopped before it completed.",
 abandoned: "Publication was stopped without delivering the change.",
 expired: "The time allowed for this action has ended.",
 interrupted: "The action stopped before a final result was recorded.",
 pending: "The action has not started yet.",
 requested: "The action was requested; completion is not yet recorded.",
 delivered: "The change was published to its destination.",
 skipped: "This step was not executed.",
 unknown: "The server has no confirmed result yet."
};
const statusTips = new Map();
let statusInfoID = 0, activeStatusTip;
function statusInfo(word) {
 const meaning = Object.hasOwn(statusGlossary, word) ? statusGlossary[word] : null;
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
