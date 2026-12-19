"use strict";
const copy = {
 emptyRuns: ["No runs yet.", "Push a branch to start one."],
 filteredRuns: ["No runs match this filter.", "Choose all to see every run."],
 emptyRepos: ["No repositories yet.", "An operator adds one with oberth repo add."],
 filteredIssues: ["No issues match this filter."],
 accepted: ["Request accepted."], cancel: ["Cancel this run?"], abandon: ["Category: outside-container, logs, refused, deadline, guidance, infra or other.", "Reason (max 40 chars)?"],
 emptySteps: ["This run has no planned steps."], noFailedSteps: ["No step failed."], noRunningSteps: ["No step is running."], emptyLog: ["This step wrote no output."], notStartedLog: ["This step has not started."], waitingAttemptLog: ["Waiting for this attempt's log."], absentAttemptLog: ["No log was created for this attempt."], unstoredAttemptLog: ["Stored log is not available yet."],
 clearRepo: ["Select it again to show all repositories."],
 protocol: ["Server protocol request was refused.", "Reload this page and try again."],
 network: ["Oberth is not reachable.", "Check that the server is running, then reload this page."],
 reconnecting: ["Reconnecting to Oberth.", "Live updates retry by themselves."],
 ready: ["Server ready."], notReady: ["Server unavailable."], unknown: ["Server status."],
 live: ["Live updates stopped.", "They resume when the server answers again."],
 logBound: ["Earlier live output is outside this view.", "Use Earlier output to read the retained log."],
};
const main = document.querySelector("#main"), notice = document.querySelector("#notice");
const signin = document.querySelector("#signin"), topbar = document.querySelector("header");
let screen, serial = 0;
function stored(key) { try { return localStorage.getItem(key); } catch { return null; } }
function storeValue(key, value) { try { if (value === null) localStorage.removeItem(key); else localStorage.setItem(key, value); } catch { /* the view still works */ } }
const readSpacing = 1000, mcpProtocol = "2026-07-28";
function h(tag, attrs = {}, ...children) {
 const node = document.createElement(tag);
 for (const [key, value] of Object.entries(attrs)) {
  if (key.startsWith("on")) node.addEventListener(key.slice(2), value);
  else if (value !== null && value !== undefined) node.setAttribute(key, key === "href" && value.startsWith("/") ? upstreamURL(value) : value);
 }
 node.append(...children.flat().filter(v => v !== null && v !== undefined));
 return node;
}
function button(text, onclick) { return h("button", {type: "button", onclick}, text); }
function detail(text, open = false) { return text ? h("details", {open: open ? "" : null}, h("summary", {}, "Detail"), h("pre", {}, text)) : null; }
function empty(words) { return h("div", {class: "empty"}, words.map(word => h("p", {}, word))); }
function showError(error, target = notice) {
 if (error.name === "AbortError" || error.signin) return;
 const context = Array.isArray(error.context) ? error.context.map(text => h("pre", {}, String(text))) : [];
 const message = h("div", {}, ...(error.reason ? [h("p", {}, error.reason), h("p", {}, error.remedy || ""), ...context, detail(error.detail)] : [empty(copy.network)]));
 target.replaceChildren(message);
 return message;
}
async function exchange(path, options = {}) {
 const {observe = reached, ...request} = options;
 let response, value;
 try {
  response = await fetch(path, {...request, credentials: "same-origin", redirect: "error", headers: {
    Accept: "application/json", ...(stored("oberth.token") ? {Authorization: "Bearer " + stored("oberth.token")} : {}), ...request.headers,
   }});
  const revision = response.headers.get("X-Oberth-UI");
  if (revision && revision !== document.querySelector('meta[name="oberth-ui"]').content) document.querySelector("#upgrade").hidden = false;
  if (!response.ok) { value = await response.json();
   if (value.error) value = value.error.data?.reason ? remedyMessages(value.error.data) : {reason: copy.protocol[0], remedy: copy.protocol[1]}; }
 } catch (error) { if (error.name !== "AbortError") observe(false); throw error; }
 observe(!unavailable(response.status));
 if (!response.ok) {
  if (response.status === 401) {
   value.signin = !stored("oberth.token");
   delete document.documentElement.dataset.uiAuthPending;
   topbar.hidden = true; signin.hidden = false; main.hidden = true; showError(value); screen?.controller.abort(); screen?.logs?.abort();
  }
  throw Object.assign(new Error(), value, {refused: true, status: response.status, retry: retryAfter(response.headers.get("Retry-After"))});
 }
 delete document.documentElement.dataset.uiAuthPending;
 topbar.hidden = false; signin.hidden = true; main.hidden = false;
 return response;
}
const unavailable = status => [502, 503, 504].includes(status);
const trouble = error => !error.reason || unavailable(error.status);
function retryAfter(value) { return /^\d+$/.test(value || "") ? Number(value) * 1000 : 5000; }
async function get(path, signal) {
 const page = await (await exchange(path, {signal})).json();
 if (!signal?.aborted && path.startsWith("/api/repos?")) {
  const query = new URLSearchParams(path.split("?")[1]);
  if (!query.has("repo")) discoverUpstreams(page);
 }
 return page;
}
function remedyMessages(value) {
 if (Array.isArray(value)) value.forEach(remedyMessages);
 else if (value && typeof value === "object") for (const [key, child] of Object.entries(value)) {
  if (key === "data") continue;
  if (key === "remedy" && child && typeof child === "object") value[key] = child.message;
  else remedyMessages(child);
 }
 return value;
}
async function call(name, args, signal) {
 if (name === "events_wait") return (await exchange("/api/events/wait", {method: "POST", signal, headers: {"Content-Type": "application/json"}, body: JSON.stringify(args)})).json();
 const meta = {"io.oberth/observer": true, "io.modelcontextprotocol/protocolVersion": mcpProtocol, "io.modelcontextprotocol/clientInfo": {name: "oberth-web", version: document.querySelector('meta[name="oberth-ui"]').content}, "io.modelcontextprotocol/clientCapabilities": {}};
 const headers = {"Content-Type": "application/json", "MCP-Protocol-Version": mcpProtocol, "Mcp-Method": "tools/call", "Mcp-Name": name};
 const value = await (await exchange("/mcp", {method: "POST", signal, headers, body: JSON.stringify({jsonrpc: "2.0", id: ++serial, method: "tools/call", params: {name, arguments: args, _meta: meta}})})).json();
 if (value.error) throw Object.assign(new Error(), remedyMessages(value.error.data) || {reason: value.error.message}, {refused: true});
 if (value.result.resultType !== undefined && value.result.resultType !== "complete") throw Object.assign(new Error(), {reason: copy.protocol[0], remedy: copy.protocol[1], refused: true});
 if (value.result.isError) throw Object.assign(new Error(), remedyMessages(JSON.parse(value.result.content[0].text)), {refused: true});
 return remedyMessages(value.result.structuredContent);
}
signin.querySelector("form").addEventListener("submit", event => {
 event.preventDefault(); storeValue("oberth.token", signin.querySelector("input").value); location.reload();
});
document.querySelector("#signout").addEventListener("click", () => { storeValue("oberth.token", null); location.reload(); });
function pager(position, newerHref, olderHref, label = "Pages", words = ["Newer", "Older"], olderKey = "ArrowRight") {
 const link = (text, href, key) => href ? h("a", {href, "aria-keyshortcuts": key}, text) : h("span", {"aria-disabled": "true"}, text);
 return h("div", {class: "pages", role: "group", "aria-label": label}, h("span", {class: "position", title: position}, position), link("< " + words[0], newerHref, "ArrowLeft"), link(words[1] + (olderKey ? " >" : ""), olderHref, olderKey));
}
function countText(count, noun) { return count + " " + noun + (count === 1 ? "" : "s"); }
function pagePosition(page, length, exact = true) { return (length ? number((page.offset || 0) + 1) + "-" + number((page.offset || 0) + length) : "0") + " of " + (exact ? "" : ">=") + number(page.total); }

function placePopover(popup, trigger) {
 const box = trigger.getBoundingClientRect(), size = popup.getBoundingClientRect();
 popup.style.left = Math.max(8, Math.min(box.left, document.documentElement.clientWidth - size.width - 8)) + "px";
 popup.style.top = Math.max(8, Math.min(box.bottom + 4, innerHeight - size.height - 8)) + "px";
}
function params(values) { return new URLSearchParams(Object.entries(values).filter(([,v]) => v !== undefined && v !== null && v !== "")).toString(); }
function time(value, attrs = {}, now = Date.now()) {
 return value ? h("time", {...attrs, datetime: value, title: fullTime(value)}, relativeAge(value, now, attrs["data-compact"])) : null;
}
function relativeAge(value, now = Date.now(), compact = false) {
 const seconds = Math.max(0, Math.floor((now - Date.parse(value)) / 1000));
 if (seconds < 60) return "just now";
 if (seconds < 3600) return Math.floor(seconds / 60) + "m ago";
 if (compact) return seconds < 172800 ? Math.floor(seconds / 3600) + "h ago" : Math.floor(seconds / 86400) + "d ago";
 if (seconds < 86400) return Math.floor(seconds / 3600) + "h " + Math.floor(seconds % 3600 / 60) + "m ago";
 if (seconds < 30 * 86400) return Math.floor(seconds / 86400) + "d ago";
 return new Date(value).toLocaleDateString("en-CA");
}
function fullTime(value) { return new Date(value).toString(); }
function lastRun(ref, at, now = Date.now()) { return "last run on " + ref + ", " + relativeAge(at, now); }
function fullTimes(value) {
 return [["Created", value.created_at], ["Started", value.started_at], ["Finished", value.finished_at]]
  .filter(([, at]) => at).map(([label, at]) => label + ": " + fullTime(at)).join("\n");
}
function duration(start, end, now = Date.now()) {
 if (!start) return "";
 const seconds = Math.max(0, Math.floor(((end ? new Date(end).getTime() : now) - new Date(start).getTime()) / 1000));
 if (seconds < 60) return seconds + "s";
 if (seconds < 3600) return Math.floor(seconds / 60) + "m " + seconds % 60 + "s";
 return Math.floor(seconds / 3600) + "h " + Math.floor(seconds % 3600 / 60) + "m";
}
function clock(value) { return h("span", {class: "duration", "data-start": value.started_at, "data-end": value.finished_at}, duration(value.started_at, value.finished_at)); }
function when(run) {
 const at = run.started_at || run.created_at;
 return h("span", {class: "when", title: fullTimes(run)}, time(at), run.started_at ? " · " : "", clock(run));
}
// Start or creation time shares one line with elapsed time; running never says queued.
function runWhen(run) {
 const at = run.started_at || run.created_at, word = run.started_at || run.status === "running" ? null : "queued ";
 return h("span", {class: "when", title: fullTimes(run)}, word && h("span", {class: "at-word"}, word), time(at), run.started_at ? h("span", {class: "run-elapsed"}, h("span", {"aria-hidden": "true"}, " · "), clock(run)) : null);
}
function refreshTimes() {
 const now = Date.now();
 document.querySelectorAll("time[datetime]").forEach(node => { node.textContent = relativeAge(node.dateTime, now, node.dataset.compact); node.title = fullTime(node.dateTime); });
 document.querySelectorAll("[data-start]").forEach(node => { node.textContent = duration(node.dataset.start, node.dataset.end, now); });
 document.querySelectorAll(".recent[data-at]").forEach(node => { node.title = lastRun(node.dataset.ref, node.dataset.at, now); });
 fitStepClocks();
}
function refName(ref) { return ref.startsWith("refs/tags/") ? "tag " + ref.slice(10) : ref.replace(/^refs\/heads\//, ""); }
// A qualified pass keeps its word and uses the neutral colour.
function state(status, reason) {
 const kind = status === "passed" && notEvidence(reason) ? "other" : status;
 const mark = kind === "other" && reason === "assisted; not evidence" ? assistMark("assisted: not evidence") : h("span", {class: "mark " + kind, "aria-hidden": "true"});
 return h("span", {class: "state " + kind, title: kind === "other" ? statusGlossary[qualifiedPassMeanings[reason]] || plainReason(reason) : statusGlossary[reason === "held for a fix" ? "held" : status] || status}, mark, status + " ");
}
function plainReason(reason) { return reason === "passed before patch; not predictive" ? "assisted; not checked by every step" : reason; }
// Qualified passes keep their reason and use the neutral colour.
const qualifiedPassMeanings = {
 "resumed; not evidence": "fixed",
 "assisted; not evidence": "assisted",
 "credential withheld: not default branch": "credential withheld: not default branch",
 "credential withheld: default unverified": "credential withheld: default unverified",
 "passed before patch": "passed before patch",
 "passed before patch; not predictive": "passed before patch"
};
const notEvidenceReasons = Object.keys(qualifiedPassMeanings);
function notEvidence(reason) { return notEvidenceReasons.includes(reason); }
setInterval(refreshTimes, 30000);
function replace(region, nodes) {
 const key = region.contains(document.activeElement) ? document.activeElement.dataset.key : null;
 region.replaceChildren(...nodes);
 const focused = [...region.querySelectorAll("[data-key]")].find(node => node.dataset.key === key);
 focused?.focus({preventScroll: true});
}

function navigate(path) { history.pushState(null, "", upstreamURL(path)); route(true); }
document.addEventListener("click", event => {
 const link = event.target.closest("a");
 if (event.defaultPrevented || !link || event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey || link.origin !== location.origin || link.hash) return;
 event.preventDefault(); navigate(link.pathname + link.search);
});
window.addEventListener("popstate", () => route(true));
window.addEventListener("resize", () => { fitTabs(main); placeStepRelease(); });
function refresh(view, spaced = false) {
 if (view.filterPending) { view.dirty = true; return view.reading || Promise.resolve(); }
 view.dirty = true; view.urgent ||= !spaced;
 if (!spaced) view.readPause?.abort();
 if (!view.reading) {
  const reading = redraw(view, spaced).finally(() => {
   if (view.reading !== reading) return;
   view.reading = null;
   if (view.dirty && !document.hidden && !view.controller.signal.aborted) refresh(view);
  });
  view.reading = reading;
 }
 return view.reading;
}
async function redraw(view, spaced) {
 const signal = view.controller.signal;
 try {
  while (view.dirty && !signal.aborted) {
   if (signal.aborted || document.hidden) return false;
   const immediate = view.urgent; view.urgent = false; view.dirty = false;
   const revision = view.revision, reader = view.requery ? new AbortController() : null;
   const stop = () => reader?.abort();
   if (reader) { view.readController = reader; signal.addEventListener("abort", stop, {once: true}); }
   try { await view.read(); }
   catch (error) { if (revision === view.revision) throw error; }
   finally { signal.removeEventListener("abort", stop); fitTabs(main); updateReloadLinks(); }
   if (revision !== view.revision) return false;
   view.search = location.search;

   view.readSucceeded = true;
   view.readError?.remove(); view.liveError?.remove();
   if (spaced && !immediate && !view.urgent) {
    const pause = view.readPause = new AbortController(), stop = () => pause.abort();
    signal.addEventListener("abort", stop, {once: true});
    if (signal.aborted) stop();
    try { await waitRetry(readSpacing, pause.signal); }
    finally { signal.removeEventListener("abort", stop); view.readPause = null; }
   }
  }
  if (view.actionAccepted && !signal.aborted) releaseActions(view);
  return !signal.aborted;
 } catch (error) {
  // Connection trouble shows only the Reconnecting notice (first read); a server that answered shows its read error.
  if (!signal.aborted) {
   if (!trouble(error) && !connection.notice?.isConnected) view.readError = showError(error);
   else if (!view.readSucceeded) reconnecting();
  }
  return false;
 }
}
function updateReloadLinks() {
 document.querySelectorAll("#server .reload, #upgrade a").forEach(link => { link.href = location.pathname + location.search + location.hash; });
}
function waitRetry(milliseconds, signal) {
 return new Promise(resolve => {
  const finish = () => { clearTimeout(timer); signal.removeEventListener("abort", finish); resolve(); };
  const timer = setTimeout(finish, milliseconds);
  signal.addEventListener("abort", finish, {once: true});
  if (signal.aborted) finish();
 });
}
async function live(view) {
 if (view.waiting || document.hidden || view.controller.signal.aborted) return;
 view.waiting = new AbortController();
 const stop = () => view.waiting?.abort();
 view.controller.signal.addEventListener("abort", stop, {once: true});
 const signal = view.waiting.signal;
 try {
  while (!signal.aborted) {
   try {
    const page = await call("events_wait", {...view.filter, after_id: view.cursor, timeout_s: 25, limit: 200}, signal);
    view.cursor = page.next_after_id; view.liveError?.remove();
    if (page.events.length || page.gap || view.runStatus === "running") {
     if (!signal.aborted) refresh(view, !page.gap && !page.events.some(event => event.kind === "run.finished"));
    }
    if (!page.events.length) await waitRetry(readSpacing, signal);
   } catch (error) {
    if (signal.aborted) break;
    // Connection trouble is retried quietly (the header light shows it); a refusal is shown.
    view.liveError?.remove();
    if (!trouble(error)) {
     view.liveError = showError(error, h("div"));
     view.liveError.append(empty(copy.live)); notice.append(view.liveError);
    }
    await waitRetry(Math.max(readSpacing, error.retry ?? readSpacing), signal);
    if (!signal.aborted) await refresh(view);
   }
  }
 } finally {
  view.controller.signal.removeEventListener("abort", stop); view.waiting = null;
  if (!document.hidden && !view.controller.signal.aborted) live(view);
 }
}
document.addEventListener("visibilitychange", async () => {
 if (!screen || (!screen.filter && !screen.dirty)) return;
 if (document.hidden) screen.waiting?.abort();
 else { const view = screen; await refresh(view); if (view.filter) live(view); }
});
function listScope(search) {
 const query = new URLSearchParams(search);
 for (const key of ["repo", "repos", "before", "after", "query"]) query.delete(key);
 query.sort();
 return query.toString();
}
function repositoryChoice(search) { const query = new URLSearchParams(search); return (query.get("repo") || "") + "&" + (query.get("repos") || ""); }
async function route(inPlace = false) {
 releasePointer();
 if (inPlace && screen?.requery && screen.pathname === location.pathname && listScope(screen.search) === listScope(location.search)) {
  // Another page of the same choice starts at its top; a repository choice keeps the scroll position.
  if (repositoryChoice(screen.search) === repositoryChoice(location.search)) scrollTo(0, 0);
  screen.revision = (screen.revision || 0) + 1;
  screen.readController?.abort(); screen.reading = null;
  screen.filterInput.value = new URLSearchParams(location.search).get("query") || "";
  screen.requery(); updateReloadLinks();
  return refresh(screen);
 }
 const controls = [".ms-row", ".milestone-picker", ".priority-toggle", ".milestone-search", ".milestone-archive"];
 const active = inPlace ? document.activeElement.closest(controls.join(",")) : null;
 const focus = active ? `${controls.find(selector => active.matches(selector))}[data-key="${active.dataset.key}"]` : null;
 screen?.controller.abort(); screen?.logs?.abort();
 const view = {controller: new AbortController(), filter: {}, pathname: location.pathname}; screen = view;
 main.replaceChildren(); notice.replaceChildren();
 readUpstreamURL();
 updateReloadLinks();
 const parts = location.pathname.split("/").filter(Boolean);
 document.querySelectorAll("nav a").forEach(link => { if (link.pathname === "/" + parts[0]) link.setAttribute("aria-current", "page"); else link.removeAttribute("aria-current"); });
 try {
  if (parts[0] === "runs" && parts[1]) runScreen(view, parts[1]);
  else if (parts[0] === "runs") await runsScreen(view);
  else if (parts[0] === "repos") reposScreen(view);
  else if (parts[0] === "issues") issuesScreen(view, parts[1]);
  else if (parts[0] === "status") statusScreen(view);
  if (view.controller.signal.aborted) return;
  await refresh(view);
  if (!view.controller.signal.aborted && document.activeElement === document.body && focus) main.querySelector(focus)?.focus({preventScroll: true});
  if (!view.controller.signal.aborted && upstreamNames === null) await get("/api/repos?names_only=true", view.controller.signal);
  if (view.filter) live(view);
 } catch (error) {
  if (view.controller.signal.aborted) return;
  if (!trouble(error)) { showError(error); return; }
  await waitRetry(error.retry ?? 5000, view.controller.signal);
  if (!view.controller.signal.aborted) route();
 }
}
function chooseStep(view, step, path, pane, scroll) {
 view.logStep = step; view.logUsage = null; view.logSources = null; view.logNotice = ""; view.logAttempt = Math.max(0, (step.attempts?.length || 0) - 1); view.logAttemptPicked = false;
 view.selected = step.plan_path; view.logs?.abort(); view.logs = new AbortController();
 const stop = () => view.logs?.abort();
 view.controller.signal.addEventListener("abort", stop, {once: true});
 view.logs.signal.addEventListener("abort", () => view.controller.signal.removeEventListener("abort", stop), {once: true});
 view.logHeader = h("div", {class: "loghead"}, stepHeader(step, view));
 pane.replaceChildren(view.logHeader);
 const controls = h("div", {class: "log-controls"}), status = h("div", {class: "log-status"}), output = h("pre", {tabindex: "0"}), gutter = h("div", {class: "gutter", "aria-hidden": "true"}, "");
 const terminal = h("div", {class: "terminal"}, gutter, output);
 const updateTerminal = () => { const selected = view.logStep; terminal.hidden = selected.status === "skipped" || !selected.started_at && ["pending", "queued"].includes(selected.status) || ["passed", "failed", "cancelled"].includes(selected.status) && !output.textContent; };
 pane.append(status, controls, terminal);
 const regions = {controls, status, output, gutter, decorate: true, update: result => {
  updateTerminal();
  view.logUsage = result.usage; view.logSources = result.containers; view.logNotice = logMessage(view, result); replace(view.logHeader, stepHeader(view.logStep, view));
 }};
 view.logRegions = regions;
 view.logResizeStop?.();
 const observer = new ResizeObserver(() => decorateLog(regions)), stopResize = () => { observer.disconnect(); view.controller.signal.removeEventListener("abort", stopResize); };
 view.logResizeStop = stopResize; observer.observe(output);
 view.controller.signal.addEventListener("abort", stopResize, {once: true});
 const attemptArgs = index => {
  const chosen = view.logStep.attempts?.[index];
  return chosen ? {step: step.plan_path, node_id: chosen.node_id, tail: true, limit: 500} : {step: step.plan_path, tail: true, limit: 500};
 };
 regions.reload = (restart = false, byteOffset) => {
  const selected = view.logStep, args = {...attemptArgs(view.logAttempt), byte_offset: byteOffset};
  view.logNode = selected.attempts?.[view.logAttempt]?.node_id;
  updateTerminal();
  if (selected.status !== "skipped") return loadLog(view, path, args, regions, restart);
 };
 view.selectAttempt = (index, manual = true) => {
  if (manual) view.logAttemptPicked = true;
  view.logAttempt = index; view.logUsage = null; view.logSources = null; view.logNotice = "";
  resetLog(regions, "");
  replace(view.logHeader, stepHeader(view.logStep, view));
  regions.reload(true);
 };
 view.logReload = regions.reload;
 view.logReload();
 document.querySelectorAll(".steps [data-key]").forEach(node => { if (node.dataset.key === step.plan_path) node.setAttribute("aria-current", "step"); else node.removeAttribute("aria-current"); });
 fitStepClocks();
 if (scroll && matchMedia("(max-width: 699px)").matches) pane.scrollIntoView({behavior: "instant"});
}
function releaseActions(view) {
 view.actionPending = false; view.actionAccepted = false;
 for (const node of view.actionButtons || []) node.disabled = Boolean(node.unavailable);
}
function action(label, task, view, options = {}) {
 const node = button(label, async () => {
  if (node.disabled || view.actionPending) return;
  let answer;
  if (options.input) {
   answer = options.input();
   if (!answer) return;
  } else if (options.question && !confirm(options.question)) return;
  node.disabled = true; view.actionPending = true;
  for (const other of view.actionButtons || []) if (other !== node) other.disabled = true;
  try {
   const receipt = await task(answer);
   if (view.controller.signal.aborted) return;
   if (options.rerun && receipt.id) navigate("/runs/" + encodeURIComponent(receipt.id));
   else { notice.replaceChildren(empty(copy.accepted), h("p", {}, receipt.warning || (receipt.mode === "held" ? receipt.detail : "") || "")); view.actionAccepted = true; await refresh(view); }
  } catch (error) {
   if (!view.controller.signal.aborted) showError(error);
   if (error.refused) { releaseActions(view); node.disabled = false; }
  }
 });
 node.disabled = Boolean(view.actionPending);
 (view.actionButtons ||= []).push(node);
 return node;
}
const themeButton = document.querySelector("#theme");
document.addEventListener("themechange", () => { fitTabs(main); });
paintTheme();
themeButton.addEventListener("click", () => theme(document.documentElement.dataset.theme === "dark" ? "light" : "dark"));
// Escape leaves an issue for the issue list it came from, and on a run list
// filtered to one repository drops only that filter.
function escapeTarget() {
 if (location.pathname.startsWith("/issues/")) return "/issues" + location.search;
 if (location.pathname.startsWith("/issues")) return "/issues";
 const query = new URLSearchParams(location.search);
 if (location.pathname !== "/runs" || !query.has("repos")) return "/runs";
 query.delete("repos"); query.delete("before");
 return "/runs" + (query.size ? "?" + query : "");
}
// Pointer feedback belongs to occasional actions; navigation and data stay instant.
let pressedButton;
function releasePointer() {
 pressedButton?.removeAttribute("data-pointer-pressed"); pressedButton = null;
}
document.addEventListener("pointerdown", event => {
 releasePointer();
 const target = event.target.closest("button");
 if (event.button !== 0 || !event.isPrimary || !target || target.disabled || target.closest(".row, nav, [role=tablist], .pages, .list-filter-bar, .repo-side, .milestones, .upstream-actions") || target.matches(".repo-chip, .status-info, #theme, #upstream-toggle")) return;
 pressedButton = target; target.setAttribute("data-pointer-pressed", "");
});
document.addEventListener("pointerup", releasePointer);
document.addEventListener("pointercancel", releasePointer);
document.addEventListener("keydown", releasePointer);
window.addEventListener("blur", releasePointer);
document.addEventListener("keydown", event => {
 const raw = document.querySelector("dialog.raw-log[open]");
 if (raw) { if (event.key === "Escape") { event.preventDefault(); raw.close(); } return; }
 if (event.ctrlKey || event.metaKey || event.altKey || (event.shiftKey && event.key !== "/") || event.target.closest("input,textarea,select,[contenteditable]")) return;
 const paths = ["/runs", "/repos", "/issues", "/status"];
 if (event.key === "/") { event.preventDefault(); document.querySelector(".list-filter input")?.focus(); }
 else if (/^[1-4]$/.test(event.key)) { event.preventDefault(); navigate(paths[Number(event.key) - 1]); }
 else if (event.key === "Escape") {
  event.preventDefault();
  if (screen?.filterInput?.value) { screen.filterInput.value = ""; screen.filterInput.dispatchEvent(new Event("input")); }
  else navigate(escapeTarget());
 }
 else if (["ArrowLeft", "ArrowRight"].includes(event.key) && main.querySelector(`.pages a[aria-keyshortcuts="${event.key}"]`)) { event.preventDefault(); main.querySelector(`.pages a[aria-keyshortcuts="${event.key}"]`).click(); }
 else if (["j", "k", "ArrowDown", "ArrowUp"].includes(event.key)) {
  const rows = Array.from(main.querySelectorAll("a.row")), index = rows.indexOf(document.activeElement);
  const next = Math.max(0, Math.min(rows.length - 1, index + (["j", "ArrowDown"].includes(event.key) ? 1 : -1)));
  if (rows[next]) { event.preventDefault(); rows[next].focus(); }
 }
});
// The top bar's light carries the connection: normal; reconnecting after two failed
// requests in a row; unreachable once requests have failed for 30 s. Any answer resets it,
// and bounded status reads supply version and readiness while the page is visible.
const server = document.querySelector("#server"), connection = {failures: 0, since: 0, ready: null}, unreachableAfter = 30000;
function reached(ok) {
 const was = server.dataset.state || "normal";
 if (ok) connection.failures = 0;
 else if (!connection.failures++) connection.since = performance.now();
 server.dataset.state = ok ? "normal" : performance.now() - connection.since >= unreachableAfter ? "unreachable" : connection.failures > 1 ? "reconnecting" : "normal";
 if (ok) { connection.notice?.remove(); connection.notice = null; }
 else if (topbar.hidden || server.dataset.state !== "normal") reconnecting();
 paintServer();
 if (ok && was !== "normal") { readStatus(); if (screen?.read) refresh(screen); }
}
// One Reconnecting notice carries connection trouble: it takes the place of a page read error and a read error never replaces it.
function reconnecting() {
 if (!signin.hidden || connection.notice?.isConnected) return;
 screen?.readError?.remove();
 connection.notice = empty(copy.reconnecting); notice.append(connection.notice);
}
function paintServer() {
 const state = server.dataset.state || "normal", ready = connection.ready;
 const words = state === "unreachable" ? copy.network : state === "reconnecting" ? copy.reconnecting : ready === null ? copy.unknown : ready ? copy.ready : copy.notReady;
 server.querySelector(".mark").className = "mark " + (state === "reconnecting" ? "running" : state === "unreachable" || ready === false ? "failed" : ready ? "passed" : "");
 server.title = words.join(" ");
 server.setAttribute("aria-label", words.join(" ") + " Version " + (server.querySelector(".ver").textContent || "unknown") + ".");
}
function readStatus() {
 if (document.hidden || !signin.hidden || (connection.reading && !connection.reading.expired)) return;
 connection.reading?.abort();
 const controller = new AbortController();
 connection.reading = controller;
 const timeout = setTimeout(() => { controller.expired = true; reached(false); }, 1000);
 const observe = ok => { if (ok || !controller.expired) reached(ok); };
 exchange("/api/status", {signal: controller.signal, observe}).then(response => response.json()).then(status => {
  if (connection.reading === controller) { connection.ready = status.ready; server.querySelector(".ver").textContent = status.version; paintServer(); }
 }).catch(() => {}).finally(() => { clearTimeout(timeout); if (connection.reading === controller) connection.reading = null; });
}
// A bounded, single status read detects a silent server even during an idle event wait.
setInterval(readStatus, 2000);
document.addEventListener("visibilitychange", () => { if (document.hidden) connection.reading?.abort(); else readStatus(); });
document.querySelectorAll("#server .reload, #upgrade a").forEach(link => link.addEventListener("click", event => { event.preventDefault(); location.reload(); }));
if (stored("oberth.token")) readStatus();
initUpstreams();
route();
