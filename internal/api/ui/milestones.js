"use strict";
function milestoneCount(counts = {}) {
 const {open = 0, closed = 0, backlog = 0} = counts.views || {};
 return number(closed) + "/" + number(open + closed + backlog);
}
function agentVendors(agents) { return Object.entries(agents.vendors).map(([vendor, count]) => vendorName[vendor] + " " + number(count)).join(" · "); }

const timelineStates = {open: "Open", claimed: "Claimed", ready: "Ready for review", released: "Verify release", closed: "Closed"};
const timelineDay = 86400000;

function milestoneTimeline(plan) {
 const {parent, bands, lanes, today} = plan;
 const origin = Date.parse(parent.start), column = date => 2 + (Date.parse(date) - origin) / timelineDay;
 const days = column(parent.due) - 1;
 const title = h("div", {class: "timeline-caption"}, h("strong", {}, "Start " + parent.start), "Due " + parent.due + " · UTC");
 const panel = h("div", {class: "timeline"}, title);
 // A malformed or extreme date must never allocate an unbounded day grid.
 if (!(days >= 1 && days <= 3660)) {
  panel.append(h("p", {}, "Open a shorter milestone to view its days."));
  return panel;
 }
 const byID = new Map([parent, ...bands].map(b => [b.id, b]));
 const due = new Set([parent.due, ...bands.filter(b => b.start).map(b => b.due)]);
 const scroll = h("div", {class: "timeline-scroll", tabindex: 0, role: "region", "aria-label": "Milestone timeline"});
 scroll.style.setProperty("--days", days);
 const shortest = Math.min(7, ...bands.filter(b => b.start).map(b => column(b.due) - column(b.start) + 1));
 if (shortest < 5) scroll.style.setProperty("--day", Math.ceil(232 / shortest) + "px");
 const row = (name, count) => {
  const track = h("div", {class: "timeline-track"}, h("strong", {class: "timeline-name", title: name}, name));
  track.style.gridTemplateRows = "repeat(" + count + ", var(--row))";
  for (const date of due) {
   const line = h("span", {class: "timeline-due", "aria-hidden": "true"});
   line.style.gridColumn = column(date);
   track.append(line);
  }
  return track;
 };
 const weeks = row("Milestone", 1), calendar = row("Owner", 1);
 const dates = new Map();
 for (const band of bands) {
  if (!band.start) {
   panel.append(h("div", {class: "timeline-caption"}, band.title + (band.due ? " · Due " + band.due : " · No due date"), "Shown across the parent"));
   continue;
  }
  if (!dates.has(band.due)) {
   const week = h("div", {class: "timeline-week"}, h("time", {datetime: band.due}, band.due));
   week.style.gridColumn = column(band.start) + " / " + (column(band.due) + 1);
   weeks.append(week);
   dates.set(band.due, week);
  }
  dates.get(band.due).insertBefore(h("a", {class: "ell", href: "/issues/" + band.id, title: band.title}, band.title), dates.get(band.due).lastChild);
 }
 const format = new Intl.DateTimeFormat("en", {weekday: "short", timeZone: "UTC"});
 for (let i = 0; i < days; i++) {
  const day = new Date(origin + timelineDay * i), date = day.toISOString().slice(0, 10);
  const cell = h("time", {datetime: date, title: date, "aria-current": date === today ? "date" : null},
   format.format(day), h("b", {}, date.slice(8)));
  cell.style.gridColumn = i + 2;
  calendar.append(cell);
 }
 scroll.append(h("div", {class: "timeline-head"}, weeks, calendar));
 const repos = new Map();
 const placement = issue => {
  const band = byID.get(issue.milestone);
  return band.start ? band : parent;
 };
 for (const lane of lanes) {
  // Pack non-overlapping weeks side by side. Concurrent work stacks within the same owner.
  const ends = [], bars = [];
  const ordered = [...lane.issues].sort((a, b) => placement(a).start.localeCompare(placement(b).start));
  for (const issue of ordered) {
   const band = byID.get(issue.milestone);
   const {start, due} = placement(issue);
   const slot = ends.findIndex(end => end < start), index = slot < 0 ? ends.length : slot;
   ends[index] = due;
   if (!repos.has(issue.repo)) repos.set(issue.repo, (repos.size * 137 + 207) % 360);
   const bar = timelineBar(issue, band, repos.get(issue.repo));
   bar.style.gridColumn = column(start) + " / " + (column(due) + 1);
   bar.style.gridRow = index + 1;
   bars.push(bar);
  }
  const track = row(lane.owner || "Unassigned", ends.length);
  track.classList.add("timeline-lane");
  track.append(...bars);
  scroll.append(track);
 }
 panel.append(scroll);
 if (!lanes.length) panel.append(h("p", {class: "timeline-caption"}, "No issues in this milestone."));
 const legend = h("div", {class: "timeline-repos"});
 for (const [repo, hue] of repos) {
  const key = h("span", {class: "ell", title: repo}, repo.split("/").at(-1) || "No repository");
  key.style.setProperty("--hue", hue);
  legend.append(key);
 }
 panel.append(legend);
 return panel;
}

function timelineBar(issue, band, hue) {
 const state = timelineStates[issue.state], id = "#" + issue.id;
 const title = [id, issue.title, issue.repo, band.title, band.due, state, issue.overdue && "Overdue"].filter(Boolean).join(" · ");
 const bar = h("a", {class: "timeline-bar", href: "/issues/" + issue.id, "data-state": issue.state, title, "aria-label": title},
  issue.overdue && h("strong", {}, "Overdue"), h("span", {}, state), h("b", {}, id), h("span", {class: "ell"}, issue.title));
 bar.style.setProperty("--hue", hue);
 return bar;
}
