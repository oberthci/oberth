"use strict";
function assistSummary(run) {
 if (run.assist_count > 0) return "assisted ×" + run.assist_count;
 return run.assist_requested && !run.assistance_exclusion && !(run.display_reason || "").endsWith("; not evidence") ? "assist available (unused)" : "";
}
function runMessagePrefix(run) { return run.selected_file ? run.selected_file + " selected" : ""; }
function runMessageAssist(run) { return run.assist_detail || (run.assist_count > 0 ? assistSummary(run) : ""); }
function runMessageCause(run) {
 const reason = holdReasonText(run.display_reason) || "";
 const cause = ["passed before patch", "passed before patch; not predictive"].includes(reason) || (run.assist_count > 0 && reason === "assisted; not evidence") ? "not evidence" : reason;
 return [run.held && cause !== "held for a fix" ? "held for a fix" : "", cause].filter(Boolean).join(" · ");
}
function runMessageReason(run) { return [runMessageAssist(run), runMessageCause(run)].filter(Boolean).join(" · "); }
function runMessage(run) { return (run.held ? [runMessageCause(run), runMessagePrefix(run), runMessageAssist(run)] : [runMessagePrefix(run), runMessageReason(run)]).filter(Boolean).join(" · "); }
function runOrigin(run) {
 const parts = [run.trigger && run.trigger + (run.schedule_entry ? " " + run.schedule_entry : ""), run.rerun_of && "rerun of " + run.rerun_of.slice(0, 8), run.actor && "by " + run.actor].filter(Boolean);
 return parts.join(" · ");
}
function summaryLine(text, kind) {
 return text ? h("p", {class: "summary-line " + kind, "data-key": kind}, text) : null;
}
function runHeld(run) { return run.held && (run.display_reason === "held for a fix" || run.steps?.some(step => step.status === "held")); }
function runNextLine(run) {
 const next = run.next, command = run.next_display;
 if (next?.name === "run_get" && next.message === "newer run" && command) return h("a", {href: "/runs/" + encodeURIComponent(next.arguments.id)}, command);
 const advice = run.status === "failed" ? run.advisory : "";
 return [advice, command].filter(Boolean).join(" · ");
}
function runBranch(run) {
 const name = refName(run.ref), characters = Array.from(name);
 const split = Math.max(Math.ceil(characters.length / 2), characters.length - 8);
 return h("a", {class: "run-branch muted", title: name, href: issueRunURL(run.repo, run.ref)},
  h("span", {class: "run-branch-start"}, characters.slice(0, split).join("")),
  h("span", {class: "run-branch-end"}, characters.slice(split).join("")));
}
function runHeader(run, actions) {
 const branch = runBranch(run);
 const copyBranch = h("button", {type: "button", class: "run-branch-copy", "aria-label": "Copy branch name", onclick: async () => {
  try { await navigator.clipboard.writeText(branch.title); }
  catch { showError({reason: "Copy was refused.", remedy: "Select and copy the branch name."}); }
 }}, "Copy");
 return [h("div", {class: "run-identity"}, h("h1", {}, h("a", {class: "run-repo", title: run.repo, href: issueRunURL(run.repo)}, run.repo.split("/").at(-1))),
  branch, copyBranch, (runHeld(run) ? h("span", {class: "state held", title: "With a waiting agent, a fixable hold pauses new steps. Running steps finish. A passing fix continues the run. Expiry or a final failure ends it."}, "held for a fix") : state(run.status, run.display_reason)), actions),
  runFacts(run),
  runNotice(run),
  summaryLine(runNextLine(run), "run-next")].filter(Boolean);
}
function runNotice(run) {
 const cause = replacementCause(run.assistance_header);
 const notice = reason => summaryLine(cause ? [reason, cause].filter(Boolean).join(" · ") : reason, "run-notice");
 if (run.schedule_skipped) return notice(run.display_reason);
 if (run.status === "passed" && runAssistanceExcluded(run)) return notice("Cannot promote: needs an unassisted pass");
 const detail = (run.detail || "").split("\n");
 // A cancellation names who stopped the run, also when it killed a step. The detail keeps a name too long for the reason.
 if (run.status === "cancelled") return notice(run.display_reason !== "run cancelled" && run.display_reason || detail.find(line => line.startsWith("Cancelled by ")) || run.display_reason);
 if (run.status === "failed" && ["hold released", "hold expired", "resumed step failed", "hold ended without a fix"].includes(run.display_reason)) return notice(run.display_reason);
 const failedStep = run.failed > 0 || run.held || run.failure?.failed_step || run.failure?.failed_step_name || run.steps?.some(step => step.status === "failed" || step.status === "held");
 return run.status === "failed" && (!failedStep || cause) ? notice(run.display_reason || detail.find(line => line && line !== "Failure evidence:")) : null;
}
function updateSelectedStep(view, selected) {
 const changed = JSON.stringify(selected) !== JSON.stringify(view.logStep);
 view.logStep = selected;
 const attempt = view.logAttemptPicked ? view.logAttempt : Math.max(0, (selected.attempts?.length || 0) - 1);
 if (view.selectAttempt && selected.attempts?.[attempt] && (attempt !== view.logAttempt || selected.attempts[attempt].node_id !== view.logNode)) {
  view.selectAttempt(attempt, false); return;
 }
 if (view.logHeader) replace(view.logHeader, stepHeader(selected, view));
 if (!changed) return;
 if (!view.logBusy) view.logReload?.();
 else { view.logDirty = true; view.logWake?.(); }
}
function stepSelector(step) { return step.plan_path || step.name; }
function selectedHold(view, step) { return view.holds?.find(hold => hold.step === stepSelector(step)); }
function selectedHoldEnds(view, step, native, hold, latest) {
 const node = native?.node_id || hold?.node_id || step.logs?.[0]?.node_id;
 return (view.holdEnds || []).filter(end => end.step === stepSelector(step) &&
  (node && end.node_id ? end.node_id === node : latest));
}
function holdReasonText(reason) {
 return typeof reason === "string" && reason.startsWith("held; not opened yet, ") ? "" : reason;
}
function holdTime(value) {
 const at = Date.parse(value);
 return Number.isFinite(at) && new Date(at).getUTCFullYear() > 1 ? at : null;
}
function holdClockTime(at, planned = false) {
 const date = new Date(at);
 const fields = [date.getHours(), date.getMinutes(), ...(planned ? [] : [date.getSeconds()])];
 return fields.map(field => String(field).padStart(2, "0")).join(":");
}
function holdNow(started, now) {
 return started == null ? "now" : "now · repair running for " + duration(started, null, now);
}
// A refused attempt is in the participants too: name somebody only when no other reading is left.
function holdActor(end, action) {
 const people = (end.participants || []).filter(person => holdTime(person.actions?.[action]) != null);
 return people.length === 1 && !end.refusal_count ? people[0] : null;
}
function holdCycleEvents(hold, until, closer) {
 const since = holdTime(hold.held_since);
 const events = [], looked = new Map(), claims = [];
 let active, started = null;
 const add = (at, text, kind) => {
  if (at != null && (since == null || at >= since) && at <= until) events.push({at, text, kind});
 };
 add(since, "failed, kept open for repair", "held");
 add(holdTime(hold.offered_at), "first offered for repair", "offered");
 for (const person of hold.participants || []) {
  const name = person.label || person.actor || "agent";
  const identity = JSON.stringify([person.actor, person.label, person.host]);
  const actions = person.actions || {}, ended = holdTime(person.ended_at);
  add(holdTime(person.told_at), name + " told");
  const look = holdTime(actions.looked);
  if (look != null && look <= until && (since == null || look >= since) && (!looked.has(identity) || look < looked.get(identity).at)) {
   looked.set(identity, {at: look, name});
  }
  const claim = holdTime(actions.claimed);
  if (claim != null && claim <= until && (since == null || claim >= since)) claims.push({claim, name, identity, ended});
  add(holdTime(actions.exec), name + " ran a first command");
  add(holdTime(actions.patched), name + " patched");
  if (person !== closer) {
   add(holdTime(actions.resumed), name + " requested resume");
   add(holdTime(actions.released), name + " requested release");
  }
  add(ended, name + " session ended");
  if (person.working && (ended == null || ended > until)) {
   const first = Math.min(...[actions.claimed, actions.exec, actions.patched, actions.resumed].map(holdTime)
    .filter(at => at != null && (since == null || at >= since) && at <= until));
   if (Number.isFinite(first) && (started == null || first > started)) { started = first; active = person; }
  }
 }
 for (const {at, name} of looked.values()) add(at, name + " looked");
 claims.sort((a, b) => a.claim - b.claim);
 let previous;
 for (const claim of claims) {
  const takeover = previous && previous.identity !== claim.identity && previous.ended != null && previous.ended <= claim.claim;
  add(claim.claim, claim.name + (takeover ? " took over" : " took it"));
  previous = claim;
 }
 const estimatedAt = holdTime(active?.expected_at);
 return {events, started, estimate: estimatedAt == null ? null :
  {at: estimatedAt, name: active.label || active.actor || "agent"}};
}
function holdTimelineEvents(start, hold, ends, now, finished) {
 const at = holdTime(start);
 const past = at != null && at <= now ? [{at, text: "started", kind: "running"}] : [];
 const endings = {
  released: "hold released", expired: "hold expired", cancelled: "hold cancelled", failed: "hold lost"
 };
 for (const end of ends) {
  const ended = holdTime(end.at);
  if (ended == null || ended > now) continue;
  // The receipt has the time of the resume; its command passes or fails later.
  const [resumed, result] = end.outcome?.split(", ") || [], goesOn = resumed === "resumed";
  const closer = holdActor(end, goesOn ? "resumed" : end.outcome), by = closer ? " by " + (closer.label || closer.actor || "agent") : "";
  const history = holdCycleEvents(end, ended, closer);
  past.push(...history.events);
  if (history.estimate?.at <= ended) past.push({at: history.estimate.at, text: "estimated end passed", kind: "estimate"});
  const last = result && !hold && end === ends.at(-1), done = last ? holdTime(finished) : null;
  past.push({at: ended, text: (goesOn ? "resumed" : endings[end.outcome] || "hold ended") + by + (last && done == null ? ", then " + result : ""), kind: "ended"});
  if (done != null) past.push({at: Math.max(done, ended), text: result, kind: "ended"});
 }
 const planned = [];
 let current;
 if (hold) {
  const {events, started, estimate} = holdCycleEvents(hold, now);
  past.push(...events);
  current = {at: now, text: holdNow(started, now), kind: "now", started};
  if (estimate) {
   const pending = estimate.at > now;
   (pending ? planned : past).push({at: estimate.at, kind: pending ? "estimate planned" : "estimate",
    text: pending ? "done, as estimated by " + estimate.name : "estimated end passed"});
  }
  const closes = holdTime(hold.end);
  if (closes != null && !hold.ttl_paused) planned.push({at: closes, kind: "planned", text: "closes by itself if nobody goes on"});
 }
 past.sort((a, b) => a.at - b.at);
 planned.sort((a, b) => a.at - b.at);
 return {past, current, planned};
}
function holdTimelineRow({at, text, kind = ""}) {
 const mark = kind === "now" ? "running" : ["held", "running"].includes(kind) ? kind : "";
 return h("li", {class: "hold-event " + kind, "aria-current": kind === "now" ? "time" : null},
  h("span", {class: "hold-time", title: String(new Date(at))}, holdClockTime(at, kind.includes("planned"))),
  h("span", {class: "mark " + mark, "aria-hidden": "true"}),
  h("span", {class: "hold-event-text", title: text}, text));
}
function holdTimeline(start, hold, ends, now, finished, open = false) {
 const {past, current, planned} = holdTimelineEvents(start, hold, ends, now, finished);
 const room = 8 - planned.length - Number(!!current);
 const first = past.findIndex(row => row.kind === "held") + 1;
 const visible = [];
 if (past.length > room) {
  const count = past.length - room + 1;
  const index = Math.min(first, room - 2);
  const hidden = past.slice(index, index + count);
  visible.push(...past.slice(0, index).map(row => holdTimelineRow(row)),
   h("li", {class: "hold-fold"}, h("details", {open: open ? "" : null, "data-hold-history": ""},
    h("summary", {}, count + " more"),
    h("ol", {role: "list"}, hidden.map(row => holdTimelineRow(row))))),
   ...past.slice(index + count).map(row => holdTimelineRow(row)));
 } else visible.push(...past.map(row => holdTimelineRow(row)));
 if (current) visible.push(holdTimelineRow(current));
 visible.push(...planned.map(row => holdTimelineRow(row)));
 const timeline = h("ol", {class: "hold-timeline", role: "list", "aria-label": "Hold timeline"}, visible);
 if (current) timeline.updateClock = time => {
  if (planned.some(row => row.kind === "estimate planned" && row.at <= time)) {
   timeline.replaceWith(holdTimeline(start, hold, ends, time, finished, timeline.querySelector("details")?.open));
   return;
  }
  const row = timeline.querySelector('[aria-current="time"]');
  row.firstElementChild.textContent = holdClockTime(time);
  const label = row.lastElementChild, text = holdNow(current.started, time);
  label.textContent = text;
  label.title = text;
 };
 return timeline;
}
function stepRetry(view, step, hold) {
 const source = hold || view.holds?.find(candidate => candidate.actionable && !candidate.availability_unknown);
 const refusal = view.holdsUnknown ? "hold availability unknown. List holds or retry." : !source ? "Restarting from a step requires an actionable live hold. Use Rerun for the whole plan." : source.availability_unknown ? "hold availability unknown. List holds or retry." : !source.actionable ? source.remedy || "This hold cannot resume. List holds or retry." : "";
 const offered = Boolean(hold && !view.holdsUnknown && !hold.availability_unknown || !view.holds?.length && !view.holdsUnknown || !refusal && step.rerun_from);
 return {source, refusal, offered};
}
// The cause and remedy in a step's detail; the timing record after them stays in Raw and in oberth log --detail.
// A live hold carries its own diagnosis and remedy.
function stepDiagnosis(step, view, hold) {
 let text = (step.detail || "").split(/(?:^|\n)Native timing(?: \(observation coverage may be incomplete\))?:/)[0].trimEnd();
 if (step.status === "passed" && step.assist_detail === "patched and resumed, passed") {
  text = text.replace(/(?:^|\n)Passed before patch\. This check did not validate the patched source\.$/, "").trimEnd();
 }
 return text === step.display_reason || hold && step.status === "held" ? "" : text;
}
function stepHeader(step, view = {}) {
 const count = Math.max(step.attempt_count || 0, step.attempts?.length || 0, 0);
 const attempt = view.logAttempt ?? Math.max(0, count - 1), native = step.attempts?.[attempt];
 const latest = attempt >= (step.attempts?.length || count || 1) - 1;
 const hold = selectedHold(view, step);
 const ends = selectedHoldEnds(view, step, native, latest ? hold : null, latest);
 const live = hold && (native?.node_id && hold.node_id ? native.node_id === hold.node_id : latest) &&
  !(view.holdsUnknown || hold.availability_unknown) && (hold.actionable || hold.held_since) &&
  !["hold cycle closed", "hold already released", "resume recorded"].includes(hold.reason) &&
  !ends.some(end => end.node_id === hold.node_id && end.pod_uid === hold.pod_uid &&
   end.hold_generation === hold.hold_generation) ? hold : null;
 // Public timing omits node IDs. A picked retry cannot borrow the whole step's clock.
 const picked = count > 1 && (!latest || view.logAttemptPicked);
 const start = picked ? null : step.started_at, finished = picked ? null : step.finished_at;
 const heldAt = holdTime(live?.held_since);
 const waited = ends.reduce((sum, end) => {
  const since = holdTime(end.held_since), until = holdTime(end.at);
  return since != null && until != null && since <= until && until <= heldAt ? sum + until - since : sum;
 }, 0);
 const began = holdTime(start), runTime = heldAt != null && began != null && began + waited <= heldAt ? duration(began + waited, heldAt) : "";
 const timeline = live || ends.length ? holdTimeline(start, live, ends, Date.now(), finished,
  view.logHeader?.querySelector("[data-hold-history]")?.open) : null;
 const status = picked && native?.status || step.status;
 const pod = native?.pod_name || step.logs?.find(log => log.node_id === native?.node_id)?.pod_name || (count <= 1 ? hold?.pod_name : null) || "unknown";
 const selection = count > 1 && step.attempts?.length ? h("select", {"aria-label": "Attempt", "data-key": "step-attempt", onchange: event => view.selectAttempt?.(Number(event.target.value))}, step.attempts.map((native, i) => h("option", {value: i, selected: i === attempt ? "" : null}, (i + 1) + " of " + count))) : count > 1 ? "All attempts" : count === 1 ? "1 of 1" : "-";
 const offset = start && view.run?.started_at ? "+" + duration(view.run.started_at, start) : "-";
 const tools = h("div", {class: "log-tools"});
 let release, unavailable = "", stepRefusal = "";
 if (view.run) {
  const {source, refusal, offered} = stepRetry(view, step, hold); unavailable = refusal; if (!hold) stepRefusal = view.holdsUnknown ? refusal : view.run.unarmed_steps?.find(item => item.step === stepSelector(step))?.reason || "";
  view.actionButtons = (view.actionButtons || []).filter(node => node.isConnected);
  if (offered) {
   const resume = action(hold ? "Resume from here" : "Rerun from here", () => call("run_resume", {id: view.run.id, step: source.step, pod_uid: source.pod_uid, hold_generation: source.hold_generation, ...(hold ? {} : {from_step: stepSelector(step)})}, view.controller.signal), view);
   resume.classList.add("primary");
   if (unavailable) { resume.unavailable = true; resume.disabled = true; resume.title = unavailable; }
   tools.append(resume);
  }
  if (hold) {
   release = action("Release", input => call("run_hold_release", {id: view.run.id, reason: "web UI", step: hold.step, ...input}, view.controller.signal), view, {input: () => {
   const category = prompt(copy.abandon.join("\n"));
   if (!category) return null;
   const reason = category === "other" ? prompt(copy.abandonReason[0]) : "web UI";
   return reason === null ? null : {category, reason};
  }});
   release.classList.add("hold-release"); tools.append(release);
  }
  tools.append(h("button", {type: "button", "data-key": "raw", onclick: () => rawStepLog(view)}, "Raw"),
   h("button", {type: "button", "data-key": "copy", onclick: async () => {
    try { await navigator.clipboard.writeText(view.logRegions?.output.textContent || ""); }
    catch { showError({reason: "Copy was refused.", remedy: "Select and copy the log text."}); }
   }}, "Copy"));
 }
 const liveStatus = heldAt == null ? null : [
  h("span", {class: "hold-duration-facts"}, runTime ? "ran " + runTime + " · " : "", "held ", clock({started_at: live.held_since})),
  h("span", {class: "hold-short-status"}, "held")
 ];
 const line = h("div", {class: "log-line" + (liveStatus ? " with-hold-duration" : "")},
  h("span", {class: "log-who"}, stepIcon(picked ? {status} : step), h("h2", {title: step.name}, step.name)),
  h("span", {class: "step-status"}, liveStatus || [status === "skipped" ? "not run" : status, " ", picked ? "" : clock(step)]),
  h("span", {class: "step-start"}, h("span", {class: "fact-label"}, "started "), offset), h("span", {class: "step-attempt"}, h("span", {class: "fact-label"}, "attempt "), selection),
  h("span", {class: "step-pod", title: pod}, "pod ", pod), tools);
 Promise.resolve().then(() => { if (!line.isConnected) return; fitStepHeader(line); document.fonts.ready.then(() => fitStepHeader(line)); });
 const displayReason = holdReasonText(step.display_reason);
 const reason = plainReason(displayReason === "held for a fix" && (timeline || runHeld(view.run || {})) ? "" :
  displayReason || (step.status === "skipped" ? "Not run: a required step did not pass." : ""));
 const remedy = hold ? unavailable || hold.remedy || "Push the fix with -o oberth.resume=1, or resume from here." :
  step.status === "held" && !view.holdsUnknown ? (runHeld(view.run || {}) || reason === "held for a fix" ?
   "Availability unknown. Read the current hold before resuming." : "Held for a fix; availability unknown. Read the current hold before resuming.") : "";
 const diagnosis = holdReasonText(stepDiagnosis(step, view, hold));
 const detail = [holdReasonText(hold?.reason), hold?.detail].filter(value => value && value !== reason && value !== diagnosis &&
  !(value === "availability unknown" && (view.holdsUnknown || hold.availability_unknown)) &&
  !(value === "held for a fix" && runHeld(view.run || {})));
 const assist = timeline ? "" : step.assist_detail;
 const hasReason = timeline || reason || detail.length || diagnosis || remedy || assist || step.status === "failed";
 const reasonStyle = hold || step.status === "held" ? " held" : timeline || assist && step.status === "passed" && !reason && !diagnosis ? " assist-outcome" : "";
 return [line, h("div", {class: "step-more"}),
  !hasReason && stepRefusal ? h("p", {class: "step-action-status muted"}, stepRefusal) : null,
  hasReason ? h("div", {class: "step-reason" + reasonStyle + (timeline ? " with-hold-timeline" : "")},
   timeline, [reason, assist, diagnosis, ...detail].filter(text => text &&
    !(timeline && ["hold released", "hold expired", "resumed step failed", "hold ended without a fix"].includes(text)))
    .map(text => h("p", {}, text)),
   remedy ? h("p", {class: "step-next"}, remedy) : null,
   stepRefusal ? h("p", {class: "step-next"}, stepRefusal) : null,
   h("div", {class: "step-actions"},
    release && globalThis.matchMedia?.("(max-width: 699px)")?.matches ? release : null,
    step.status === "failed" && view.run?.failure ? action("Rerun and hold failed step", () =>
     call("run_rerun", {id: view.run.id, reason: "web UI", assist: true}, view.controller.signal), view, {rerun: true}) : null)) : null].filter(Boolean);
}
function fitStepHeader(line) {
 if (!line?.isConnected) return;
 const secondary = line.classList.contains("with-hold-duration") ?
  ["without-tools", "without-duration"] : ["without-duration", "without-tools"];
 const classes = ["without-pod", "without-start", "without-attempt", ...secondary, "without-status", "name-floor", "without-action"];
 const tools = line.querySelector(".log-tools"), more = line.nextElementSibling, first = more.querySelector(".primary");
 // Moving a control takes its focus away; the person keeps it.
 const active = line.parentElement.contains(document.activeElement) ? document.activeElement : null;
 line.classList.remove(...classes);
 if (first) tools.prepend(first);
 tools.append(...more.children);
 for (const value of classes) {
  if (!stepHeaderClipped(line)) break;
  line.classList.add(value);
  // Actions that do not fit stay usable in a row below the header.
  if (value === "without-tools") more.append(...[...tools.children].slice(1));
  if (value === "without-action") more.prepend(...tools.children);
 }
 if (active?.isConnected && document.activeElement !== active) active.focus({preventScroll: true});
}
function stepHeaderClipped(line) {
 const range = document.createRange();
 const facts = [...line.querySelectorAll("h2, .step-status, .step-start, .step-attempt, .step-pod")].filter(node => node.checkVisibility());
 return facts.some(node => { range.selectNodeContents(node); return range.getBoundingClientRect().width > node.getBoundingClientRect().width; }) || line.lastElementChild.getBoundingClientRect().right > line.getBoundingClientRect().right;
}
// A rail row keeps its whole name; a duration without room yields.
function fitStepRail() {
 const rows = [...document.querySelectorAll(".run-workspace .steps .row")];
 for (const row of rows) row.classList.remove("without-duration", "compact-name", "name-floor");
 const tight = rows.filter(row => row.querySelector(".duration").getBoundingClientRect().left < row.querySelector(".step-label").getBoundingClientRect().right);
 for (const row of tight) row.classList.add("without-duration");
 const clipped = row => row.querySelector(".step-label").getBoundingClientRect().right > row.getBoundingClientRect().right - parseFloat(getComputedStyle(row).paddingRight);
 const compact = rows.filter(clipped);
 for (const row of compact) row.classList.add("compact-name");
 for (const row of compact.filter(clipped)) row.classList.add("name-floor");
}
// A running duration grows in place, so the clock rechecks what still fits.
function fitStepClocks() {
 fitStepRail();
 for (const line of document.querySelectorAll(".log-line")) if (stepHeaderClipped(line)) fitStepHeader(line);
}
function placeStepRelease() {
 fitStepRail();
 for (const header of document.querySelectorAll(".loghead")) {
  const release = header.querySelector(".hold-release"), tools = header.querySelector(".log-tools");
  if (release) {
   if (matchMedia("(max-width: 699px)").matches) header.querySelector(".step-actions").prepend(release);
   else tools.insertBefore(release, tools.children[1]);
  }
  fitStepHeader(header.querySelector(".log-line"));
 }
}
function rawStepLog(view) {
 const dialog = h("dialog", {class: "raw-log"}, h("h2", {}, "Raw log"));
 dialog.append(button("Close", () => dialog.close()), h("pre", {}, JSON.stringify({run: view.run, step: view.logStep, holds: view.holds, sources: view.logSources, usage: view.logUsage}, null, 2)), h("pre", {}, view.logRegions?.output.textContent || ""));
 dialog.addEventListener("close", () => dialog.remove(), {once: true}); document.body.append(dialog); dialog.showModal();
}
function stepIcon(step) {
 const qualified = step.status === "passed" && notEvidence(step.display_reason);
 return h("span", {class: "step-icon " + step.status + (qualified ? " other" : ""), role: "img", "aria-label": step.status === "skipped" ? "not run" : step.status, title: plainReason(step.display_reason) || step.status});
}
function assistMark(label, value = "") {
 return h("span", {class: "assist-mark" + (value ? " " + value : ""), title: label, role: "img", "aria-label": label}, document.querySelector("#assist-mark").content.cloneNode(true));
}
function stepAssistMark(step) {
 const value = step.assist_state;
 if (!value) return null;
 return assistMark(step.assist_detail || "assist: " + value, value === "opened" || value === "resumed" ? "opened" : value.endsWith(", passed") ? "fixed" : "gave-up");
}
function stepRows(view, steps, path, pane) {
 const rows = [];
 for (let start = 0; start < steps.length;) {
  const group = steps[start].parallel_group;
  let end = start + 1;
  while (group && end < steps.length && steps[end].parallel_group === group) end++;
  const items = steps.slice(start, end).map(step => stepRow(view, step, path, pane));
  if (group && end - start > 1) rows.push(h("div", {class: "parallel-steps"}, h("span", {class: "parallel-rail", "aria-hidden": "true"}), ...items));
  else rows.push(...items);
  start = end;
 }
 return rows;
}
function stepRow(view, step, path, pane) {
 return h("a", {class: "row", href: "#log", "data-key": step.plan_path, "aria-current": view.selected === step.plan_path ? "step" : null, onclick: event => {
  event.preventDefault(); chooseStep(view, step, path, pane, true);
 }}, stepIcon(step), h("span", {class: "step-label"}, h("span", {class: "step-name", title: step.name}, step.name), stepAssistMark(step), step.credential_intent ? h("span", {class: "secret"}, "secret") : null), step.started_at ? clock(step) : h("span", {class: "duration"}, "-"));
}
// A stored eviction stays on the notice line beside the replaced step.
function replacementCause(header) { return header?.cause ? header.reason + " · " + (header.step_name || header.step || "root") + " (" + header.cause + ")" : ""; }
function runAssistanceExcluded(run) { return !!run.assistance_exclusion?.reason || run.assist_count > 0; }
function runActions(view, run) {
 view.actionButtons = [];
 const region = h("div", {class: "run-actions"}), signal = view.controller.signal, args = {id: run.id, reason: "web UI"};
 if (["queued", "running"].includes(run.status)) region.append(action("Cancel", () => call("run_cancel", args, signal), view, {question: copy.cancel[0]}));
 if (["passed", "failed", "cancelled"].includes(run.status)) region.append(action("Rerun", () => call("run_rerun", args, signal), view, {rerun: true}));
 if (run.status === "passed" && !runAssistanceExcluded(run) && run.commit_sha && run.next?.name === "promote") region.append(action("Promote", () => call("promote", {...run.next.arguments, reason: "web UI"}, signal), view));
 return region;
}
