"use strict";
window.OberthStatus = {
 settings(h, status) {
  return h("section", {class: "effective-settings", "aria-label": "Effective settings"},
   h("h2", {}, "Effective settings"),
   ...(status.parts || []).filter(part => part.remedy).map(part => h("p", {}, part.display_reason + ". " + part.remedy)),
   h("div", {class: "settings-scroll", tabindex: "0", role: "region", "aria-label": "Settings table"},
    h("div", {class: "settings-table"}, ...(status.settings || []).map(setting =>
     h("div", {class: "setting-row"}, h("span", {}, setting.name), h("span", {class: "muted"}, setting.source), h("span", {class: "mono"}, setting.value))))));
 }
};

function holdStatsPanel(view) {
 const signal = view.controller.signal, region = h("section"), errors = h("div");
 let loaded = false, revision = 0;
 const read = async () => {
  const request = ++revision;
  try {
   const stats = await call("run_hold_stats", {since: since.value || "24h"}, signal);
   if (signal.aborted || request !== revision) return;
   loaded = true; errors.replaceChildren(); region.replaceChildren(...holdStatsRows(stats));
  } catch (error) { if (!signal.aborted && request === revision) showError(error, errors); }
 };
 const since = h("select", {"aria-label": "Stats window", onchange: read},
  ["24h", "7d", "30d"].map(value => h("option", {value}, value)));
 const panel = h("details", {class: "effective-settings", ontoggle: () => panel.open && !loaded ? read() : undefined},
  h("summary", {}, "Fix-resume stats"), h("p", {}, "All authorized repositories; independent of the upstream picker."),
  h("div", {class: "toolbar"}, since, button("Reload stats", read)), errors, region);
 return panel;
}
function holdStatsRows(stats) {
 const number = value => value == null ? "unknown" : String(value);
 const seconds = value => value == null ? "unknown" : value + "s";
 const row = (label, value, extra = "") => h("div", {class: "setting-row"}, h("span", {}, label), h("span", {}, value, extra ? " | " + extra : null));
 const table = rows => h("div", {class: "settings-scroll", tabindex: "0", role: "region", "aria-label": "Fix-resume statistics"}, h("div", {class: "settings-table hold-stats-table"}, rows));
 const c = stats.totals;
 const activity = value => "execs " + value.exec_sessions + " (" + number(value.median_exec_sessions_per_run) + " median/run); holds " + value.holds_offered + " (" + number(value.median_holds_offered_per_run) + " median/run); resumes " + value.resumes + " (" + number(value.median_resumes_per_run) + " median/run)";
 const rows = [row("Totals", c.run_count + " loaded assisted runs", c.skew_note),
  ...[["Exec sessions", c.exec_sessions, c.median_exec_sessions_per_run], ["Holds offered", c.holds_offered, c.median_holds_offered_per_run], ["Resumes", c.resumes, c.median_resumes_per_run]].map(([label, total, median]) => row(label, total + " total; " + number(median) + " median/run")),
  row("Estimated time saved", seconds(c.time_saved_seconds) + " total; " + seconds(c.median_time_saved_seconds) + " median", c.time_saved_resumes + " resumes; " + c.time_saved_unknown + " unknown"),
  row("Median pickup to resume", seconds(c.hold_to_resume_seconds), c.hold_to_resume_samples + " resumes; " + c.hold_to_resume_unknown + " unknown"),
  ...(stats.repositories || []).map(repo => row(repo.repo, repo.run_count + " runs", activity(repo)))];
 for (const [label, runs] of [["Top exec runs (up to 5)", c.top_exec_runs], ["Top hold runs (up to 5)", c.top_hold_runs]]) {
  if (!runs?.length) rows.push(row(label, "none"));
  for (const run of runs || []) rows.push(row(label, h("a", {href: "/runs/" + encodeURIComponent(run.id), title: run.id}, run.id.slice(0, 12)), run.repo + " | " + run.count + " (" + run.share_percent.toFixed(1) + "%)"));
 }
 return [h("p", {}, stats.since + " to " + stats.until), table(rows),
  h("p", {}, "Activity medians include every loaded assisted run, including zeros. Skew means one run exceeds 25% of execs, holds or resumes."),
  h("p", {}, "Time saved is an estimate. Missing duration samples are unknown and excluded."),
  h("p", {}, "Covered through " + (stats.covered_through || "unknown") + "; sequence " + stats.covered_sequence),
  ...(stats.partial ? [h("p", {}, "partial: " + stats.partial_reason)] : []),
  h("p", {}, "Refusal reasons recorded since " + (stats.refusals_since || "unknown") + ". Earlier input refusal history: unknown.")];
}
