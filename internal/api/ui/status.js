"use strict";
function configurationRows(settings) {
 const from = source => source === "chosen" ? "set" : source === "default" ? "default" : "observed";
 const rank = {set: 0, default: 1, observed: 2};
 return settings.map(setting => ({...setting, from: from(setting.source)})).sort((a, b) => rank[a.from] - rank[b.from]);
}
function statusCard(id, title, content, summary) {
 return h("section", {class: "card", "aria-labelledby": id}, h("div", {class: "thead flexhead status-heading"},
  h("h2", {id}, title, summary && [" ", summary])), content);
}
function settingsTable() {
 return h("div", {class: "cfg-table"}, h("div", {class: "thead cfg"}, h("span", {}, "Setting"), h("span", {}, "Value"), h("span", {class: "r"}, "From")));
}
function paintSettings(table, status) {
 table.replaceChildren(table.firstElementChild, ...configurationRows(status.settings || []).map(setting => h("div", {class: "cfg cfgrow"},
  cellText(setting.name), cellText(setting.value), h("span", {class: setting.from === "set" ? "r acc b" : "r muted"}, setting.from))));
}
function settingsCard(table) {
 return statusCard("h-cfg", "Configuration in use", h("div", {class: "scroll", tabindex: "0", role: "region", "aria-label": "Settings table"}, table));
}
window.OberthStatus = {settings(_h, status) {
 const table = settingsTable();
 paintSettings(table, status);
 return settingsCard(table);
}};
function statusScreen(view) {
 const signal = view.controller.signal;
 const general = h("div", {class: "server-facts"}), settings = settingsTable(), parts = h("aside", {class: "status-parts"});
 const query = new URLSearchParams(location.search);
 const stack = h("div", {class: "stack"}, statusCard("h-srv", "This server", general), settingsCard(settings));
 main.append(h("div", {class: "ws status-design"}, stack, parts));
 const loading = () => h("div", {class: "list-feedback", role: "status", hidden: ""}, loadingText);
 const generalLoading = loading(), settingsLoading = loading(), partsLoading = loading();
 general.append(generalLoading); settings.append(settingsLoading);
 parts.append(statusCard("h-parts", "Server parts", partsLoading));
 const placeholders = [generalLoading, settingsLoading, partsLoading];
 const stopLoading = loadingAfter(() => placeholders.forEach(item => { item.hidden = false; }), signal);
 const finishLoading = () => { stopLoading(); placeholders.forEach(item => { item.hidden = true; }); };
 signal.addEventListener("abort", finishLoading, {once: true});
 view.readFailure = () => { finishLoading(); return false; };
 if (query.has("run") || query.has("since")) {
  const selection = holdStatsSelection(location.search), stats = h("div"), summary = h("summary", {}, "Fix-resume");
  const filter = holdStatsFilter(args => { view.statsQuery = args; view.stats = null; refresh(view); });
  let reveal = query.has("since"), wasOpen = reveal;
  const panel = h("details", {class: "stats-details", open: reveal ? "" : null, ontoggle: () => {
   const opened = panel.open && !wasOpen;
   wasOpen = panel.open;
   if (opened) { view.stats = null; refresh(view); }
  }}, summary, filter, stats);
  stack.append(panel);
  view.renderStats = async () => {
   view.stats ||= call("run_hold_stats", {...(view.statsQuery || selection.args), view: "full"}, signal).catch(error => {view.stats = null; throw error;});
   const data = await view.stats;
   if (signal.aborted) return;
   const totals = data.totals;
   const label = view.statsQuery ? "" : " · " + selection.label;
   summary.textContent = "Fix-resume" + label + ": " + countText(totals.window_run_count, "run") + ", " + countText(totals.resumes, "resume");
   stats.replaceChildren(...holdStatsRows(data));
   if (reveal) {
    reveal = false;
    if (panel.open) summary.scrollIntoView({block: "center"});
   }
  };
 }
 const todayCount = document.createTextNode("");
 const todayLink = h("a", {class: "acc", href: listURL("runs", "is:failed-today", "upstream:*"), "data-key": "runs"});
 const agentLink = h("a", {class: "acc", href: listURL("issues", "is:open", "upstream:*"), "data-key": "issues"});
 const readToday = async () => {
  const midnight = performance.now() + nextLocalMidnight();
  const since = localMidnight();
  const [today, page] = await Promise.all([
   readList("/api/runs", {view: "all", since, limit: 1}, signal),
   readList("/api/runs", {view: "failed-today", since, limit: 1}, signal)]);
  if (signal.aborted) return;
  const failed = page.counts.views["failed-today"];
  todayCount.data = fmt(today.total) + ", ";
  todayLink.textContent = fmt(failed) + " failed";
  setPageExpiry(view, "today", today.total || failed ? midnight : undefined, readToday);
 };
 const readPresence = async () => {
  const presence = await readList("/api/issues", {view: "open", limit: 1}, signal);
  if (signal.aborted) return;
  const agents = presence.agents?.count;
  agentLink.textContent = agents == null ? "unknown" : countText(agents, "agent") + " online";
  setPageExpiry(view, "agents", presence.agents?.next_expiry_s > 0 ? performance.now() + presence.agents.next_expiry_s * 1000 : undefined, readPresence);
 };
 view.read = async () => {
  const none = upstreamSelection?.length === 0;
  if (none) {
   setPageExpiry(view, "today");
   setPageExpiry(view, "agents");
  }
  const [status, repositories] = await Promise.all([
   get("/api/status", signal), get("/api/repos?names_only=true", signal), ...(none ? [] : [readPresence(), readToday()])]);
  if (signal.aborted) return;
  finishLoading();
  const services = status.parts || [], bad = services.filter(part => !part.ready);
  const items = [["Version", status.version]];
  if (!none) items.push(
   ["Repositories", [h("a", {class: "acc", href: listURL("repos", "is:all", "upstream:*"), "data-key": "repos"}, fmt(repositories.repositories.length)), ", " + countText((repositories.upstreams || []).length, "upstream")]],
   ["Runs today", [todayCount, todayLink]],
   ["Agents", agentLink]);
  const active = general.contains(document.activeElement) ? document.activeElement : null;
  replace(general, [...items.map(([name, value]) => h("div", {class: "kv page-fact"}, h("span", {class: "muted"}, name), h("span", {class: "fact-value"}, value))),
   detail(status.detail, general.querySelector("details")?.open)]);
  if (active?.isConnected) active.focus({preventScroll: true});
  else if (active?.matches("summary")) general.querySelector("summary")?.focus({preventScroll: true});
  paintSettings(settings, status);
  parts.replaceChildren(statusCard("h-parts", "Server parts", services.flatMap(part => [
   h("div", {class: "kv"}, h("span", {}, part.name), h("span", {class: part.ready ? "r passc" : "r failed"}, part.ready ? "ready" : part.display_reason || "not ready")),
   !part.ready && part.remedy ? h("p", {class: "part-remedy"}, part.remedy) : null]),
   h("span", {class: "small " + (bad.length ? "failed" : "passc")}, bad.length ? fmt(bad.length) + " not ready" : "all ready")));
  await view.renderStats?.();
 };
}
// The page address may select one run (?run=ID) or a window (?since=7d, or an
// RFC3339 start with an optional /end); without either it reads the last 24h.
function holdStatsSelection(search = "") {
 // A typed RFC3339 offset contains a literal plus; preserve it before form decoding.
 const page = new URLSearchParams(search.replaceAll("+", "%2B")), run = page.get("run"), since = page.get("since") || "24h";
 return run ? {args: {run}, label: "run " + run.slice(0, 12)} : {args: {since}, label: since === "24h" ? "last 24h" : since};
}
function holdStatsFilter(apply) {
 return h("form", {class: "stats-filter", onsubmit: event => {
  event.preventDefault();
  const values = new FormData(event.currentTarget);
  const query = {exclude_planted: values.has("exclude_planted")};
  for (const field of ["since", "until", "id"]) {
   const value = values.get(field).trim();
   if (value) query[field] = value;
  }
  apply(query);
 }},
  h("label", {}, "Since ", h("input", {name: "since", placeholder: "24h, 7d, 30d or RFC3339"})),
  h("label", {}, " Until ", h("input", {name: "until", placeholder: "RFC3339"})),
  h("label", {}, " Run ID ", h("input", {name: "id"})),
  h("label", {}, h("input", {type: "checkbox", name: "exclude_planted"}), " Exclude planted holds"),
  h("button", {type: "submit"}, "Apply"));
}
function holdStatsRows(stats) {
 const number = value => value == null ? "unknown" : String(value);
 const seconds = value => value == null ? "unknown" : duration(new Date(0), new Date(value * 1000));
 const row = (label, value, identifier = false, sub = false, reason = false) => h("div", {class: "setting-row" + (sub ? " stats-sub" : "") + (reason ? " stats-reason" : "")}, h("span", {class: identifier ? "stats-repo" : null, title: identifier ? label : null}, label), h("span", {}, value));
 const table = rows => h("div", {class: "stats-region", role: "region", "aria-label": "Fix-resume statistics"}, h("div", {class: "hold-stats-table"}, rows));
 const c = stats.totals;
 const activityRows = (value, sub = false) => [["Exec sessions", "Median execs/run", value.exec_sessions, value.median_exec_sessions_per_run], ["Holds offered", "Median holds/run", value.holds_offered, value.median_holds_offered_per_run], ["Resumes", "Median resumes/run", value.resumes, value.median_resumes_per_run]].flatMap(([label, medianLabel, total, median]) => [row(label, total, false, sub), row(medianLabel, number(median), false, sub)]);
 const reasonRows = (label, values, sub) => [row(label, values?.length ? "" : "none", false, sub), ...(values || []).map(reason => row(reason.reason, reason.count, false, sub, true))];
 const countRows = (c, sub = false) => [
  ...activityRows(c, sub),
  row("Failed steps", c.failed_steps, false, sub),
  row("Runs with failed steps", c.assisted_failed_runs, false, sub),
  row("Holds not offered", c.holds_not_offered, false, sub),
  ...reasonRows("Not offered reasons", c.not_offered_reasons, sub),
  row("Hold offer unknown", c.failed_steps_without_recorded_hold, false, sub),
  ...reasonRows("Offer unknown reasons", c.unrecorded_hold_reasons, sub),
  row("Hold claims", c.hold_claims, false, sub),
  row("Holds ended past estimate", c.holds_ended_over_expected, false, sub),
  row("Opened (claim/look/exec/resume)", c.holds_opened, false, sub),
  row("With exec, patch or resume", c.holds_with_exec_patch_or_resume, false, sub),
  row("Patch or resume sent", c.holds_with_patch_or_resume ?? 0, false, sub),
  row("Passes with new patch", c.passes_with_new_patch ?? 0, false, sub),
  row("Passes with earlier patch", c.passes_with_unchanged_patch ?? 0, false, sub),
  row("Passes without patch", c.passes_without_patch ?? 0, false, sub),
  row("Holds resumed", c.holds_resumed, false, sub),
  row("Resumed, passed / failed", c.holds_passed + " / " + c.holds_failed, false, sub),
  row("Minutes not repeated (max)", c.minutes_not_repeated == null ? "unknown" : c.minutes_not_repeated.toFixed(1), false, sub),
  row("Measured runs", number(c.minutes_not_repeated_samples), false, sub),
  row("Runs with time unknown", number(c.minutes_not_repeated_unknown), false, sub),
  row("Holds not opened", c.holds_not_opened, false, sub),
  row("Notice returned to an agent", c.holds_not_opened_told, false, sub),
  row("Notice returned to nobody", c.holds_not_opened_untold, false, sub),
  ...reasonRows("Not opened reasons", c.not_opened_reasons, sub),
  row("Expired holds", c.expired_holds, false, sub),
  row("Cancelled while held", c.cancelled_while_held, false, sub),
  row("Of cancelled: superseded", c.superseded_while_held, false, sub),
  row("Runs passed after resume", c.resumed_passed_runs, false, sub),
  row("Failed after resume", c.resumed_failed_runs, false, sub),
  row("Resume outcome unknown", c.resumed_unknown_runs, false, sub),
  row("Steps continued", c.steps_continued, false, sub),
  row("Successful continuations", c.successful_continuations, false, sub),
  ...(c.agents || []).flatMap(agent => [
   row(agent.agent === agent.actor ? agent.agent : agent.agent + " of " + agent.actor, "", true, sub),
   row("Holds acted on", agent.opened, false, true),
   row("Repair tried", agent.repair_tried, false, true),
   row("Patch or resume sent", agent.patch_or_resume_tried, false, true),
   row("Holds resumed", agent.resumed, false, true),
   row("Holds passed", agent.passed, false, true),
  ]),
  row("Median unassisted run", seconds(c.median_run_minutes == null ? null : c.median_run_minutes * 60), false, sub),
  row("Released holds", c.released_holds, false, sub),
  ...reasonRows("Release reasons", c.release_reasons, sub),
  row("Action refusals", c.refusal_count ?? 0, false, sub),
  ...reasonRows("Refusal reasons", c.refusals, sub),
  row("Patches captured", c.patches_captured, false, sub),
  ...(c.outcome_causes?.length ? reasonRows("Outcome causes", c.outcome_causes, sub) : []),
  row("Median hold to resume", seconds(c.hold_to_resume_seconds), false, sub),
  row("Hold to resume samples", c.hold_to_resume_samples, false, sub),
  row("Hold to resume unknown", c.hold_to_resume_unknown, false, sub),
 ];
 const rows = [row("Totals", countText(c.window_run_count, "run")), row("Assisted runs", c.run_count), row("Planted holds excluded", c.planted_holds_excluded ?? 0), ...countRows(c),
  ...holdHistoryRows(stats, row, seconds),
  ...(stats.claims ? [...["push", "run", "explicit"].map(source => row("Live " + source + " claims", number(stats.claims.live_by_source[source]))), row("Unrenewed claims (24h)", stats.claims.ended_unrenewed_24h)] : [row("Live claims", "unknown")]),
  ...(stats.repositories || []).flatMap(repo => [row(repo.repo, countText(repo.window_run_count, "run"), true), row("Assisted runs", repo.run_count, false, true), ...countRows(repo, true)])];
 for (const [label, runs] of [["Top exec runs (up to 5)", c.top_exec_runs], ["Top hold runs (up to 5)", c.top_hold_runs]]) {
  rows.push(row(label, runs?.length ? "" : "none"));
  for (const run of runs || []) rows.push(row(h("a", {href: "/runs/" + encodeURIComponent(run.id), title: run.id}, run.id.slice(0, 12)), run.count + " (" + run.share_percent.toFixed(1) + "%)"), row(run.repo, "", true, true));
 }
 return [h("p", {}, time(stats.since), " to ", time(stats.until)), table(rows),
  ...(c.skew_note ? [h("p", {}, c.skew_note)] : []),
  h("p", {}, (stats.repositories || []).length + " repositories in totals. Run duration medians use completed unassisted runs. Activity medians include every loaded assisted run, including zeros. Skew means one run exceeds 25% of execs, holds or resumes."),
  h("p", {}, "Steps continued after a resume count observed continuations, whether they later pass or fail; terminal resumes require a resumed-step container start. Successful continuations count those that passed. Minutes not repeated (<=) are an upper bound; each resumed run still needs a clean run. They use the largest measured run-start-to-hold time per run."),
  ...(stats.definitions || []).map(d => h("p", {}, d.metric + " (" + d.unit + "). " + d.meaning)),
  h("p", {}, "Covered through ", time(stats.covered_through) || "unknown", "; sequence " + stats.covered_sequence),
  ...(stats.partial ? [h("p", {}, "partial: " + stats.partial_reason)] : []),
  h("p", {}, "participants recorded since ", time(stats.participants_since) || "unknown", stats.participants_partial ? "; participant figures partial." : "."),
  h("p", {}, "Refusal reasons recorded since ", time(stats.refusals_since) || "unknown", ". Earlier input refusal history: unknown.")];
}


function holdHistoryRows(stats, row, seconds) {
 const history = stats.red_to_green;
 if (!history) return [];
 const elapsed = value => seconds(value.median_minutes == null ? null : value.median_minutes * 60);
 const repaired = stats.repaired_runs || [];
 return [
  row("Red to green", elapsed(history.all)),
  row("Episodes closed", history.all.episodes),
  row("With a passing resume", elapsed(history.with_passing_resume)),
  row("Episodes with a pass", history.with_passing_resume.episodes),
  row("Without a passing resume", elapsed(history.without_passing_resume)),
  row("Episodes without a pass", history.without_passing_resume.episodes),
  row("Open episodes", history.open_episodes),
  row("Rebuilds avoided", "unknown"),
  ...(repaired.length ? [row("Next clean run", "")] : []),
  ...repaired.map(run => row(run.run_id, run.next_clean_run_passed == null ? "unknown" : run.next_clean_run_passed ? "passed" : "no pass", true)),
 ];
}
