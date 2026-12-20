"use strict";
function milestoneCount(counts = {}) {
 const done = counts.closed ?? counts.views?.closed ?? 0;
 return number(done) + "/" + number(counts.total ?? (counts.open || 0) + done);
}
function agentVendors(agents) { return Object.entries(agents.vendors).map(([vendor, count]) => vendorName[vendor] + " " + number(count)).join(" · "); }
