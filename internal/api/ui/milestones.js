"use strict";
function milestoneCount(counts = {}) {
 const {open = 0, closed = 0, backlog = 0} = counts.views || {};
 return number(closed) + "/" + number(open + closed + backlog);
}
function agentVendors(agents) { return Object.entries(agents.vendors).map(([vendor, count]) => vendorName[vendor] + " " + number(count)).join(" · "); }
