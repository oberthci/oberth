"use strict";
const copy = {
 filteredRuns: ["No runs match this filter.", "Choose all to see every run."],
 filteredIssues: ["No issues match this filter."],
 accepted: ["Request accepted."], cancel: ["Cancel this run?"], abandon: ["Choose go-on to continue a paused run without a fix.", "End it with outside-container, logs, refused, deadline, guidance, infra or other."], abandonReason: ["Reason (max 40 chars)?"],
 emptySteps: ["This run has no planned steps."], noFailedSteps: ["No step failed."], noRunningSteps: ["No step is running."], emptyLog: ["This step wrote no output."], notStartedLog: ["This step has not started."], waitingAttemptLog: ["Waiting for this attempt's log."], absentAttemptLog: ["No log was created for this attempt."], unstoredAttemptLog: ["Stored log is not available yet."],
 protocol: ["Server protocol request was refused.", "Reload this page and try again."],
 network: ["Oberth is not reachable.", "Check that the server is running, then reload this page."],
 initialTimeout: ["Page load timed out."],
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
const webLease = Array.from(globalThis.crypto.getRandomValues(new Uint8Array(16)), byte => byte.toString(16).padStart(2, "0")).join("");
let webLeaseActive = false;
function webLeaseHeaders(mode) {
 return {"Oberth-Command-Lease": `${mode} ${webLease}`, "Oberth-Command-Vendor": "web"};
}
function closeWebLease() {
 if (!webLeaseActive) return;
 webLeaseActive = false;
 const token = stored("oberth.token");
 fetch("/api/agent-command/end", {method: "POST", keepalive: true, credentials: "same-origin", redirect: "error",
  headers: {...webLeaseHeaders("end"), ...(token ? {Authorization: "Bearer " + token} : {})},
 }).catch(() => {});
}
globalThis.window?.addEventListener("pagehide", closeWebLease);
function h(tag, attrs = {}, ...children) {
 const node = document.createElement(tag);
 for (const [key, value] of Object.entries(attrs)) {
  if (key.startsWith("on")) node.addEventListener(key.slice(2), value);
  else if (value !== null && value !== undefined) node.setAttribute(key, value);
 }
 node.append(...children.flat().filter(v => v !== null && v !== undefined && v !== false));
 return node;
}
function shape(name) { return document.getElementById("shape-" + name).content.firstElementChild.cloneNode(true); }
function button(text, onclick) { return h("button", {type: "button", onclick}, text); }
function detail(text, open = false) { return text ? h("details", {open: open ? "" : null}, h("summary", {}, "Detail"), h("pre", {}, text)) : null; }
function empty(words) { return h("div", {class: "empty"}, words.map(word => h("p", {}, word))); }
function remedyMessage(remedy) {
 const message = typeof remedy === "string" ? remedy : remedy?.message;
 return typeof message === "string" ? message : undefined;
}
function showError(error, target = notice) {
 if (error.name === "AbortError" || error.signin) return;
 const context = Array.isArray(error.context) ? error.context.map(text => h("pre", {}, String(text))) : [];
 const remedy = remedyMessage(error.remedy);
 const message = h("div", {}, ...(error.reason ? [h("p", {}, error.reason), remedy ? h("p", {}, remedy) : null, ...context, detail(error.detail)] : [empty(copy.network)]));
 target.replaceChildren(message);
 return message;
}
async function exchange(path, options = {}) {
 const {observe = reached, ...request} = options;
 let response, value;
 try {
  response = await fetch(path, {...request, credentials: "same-origin", redirect: "error", headers: {
    Accept: "application/json", ...(stored("oberth.token") ? {Authorization: "Bearer " + stored("oberth.token")} : {}), ...webLeaseHeaders("book"), ...request.headers,
   }});
  if (response.headers.get("Oberth-Agent-Lease-Id")) webLeaseActive = true;
  const revision = response.headers.get("X-Oberth-UI");
  if (revision && revision !== document.querySelector('meta[name="oberth-ui"]').content) document.querySelector("#upgrade").hidden = false;
  if (!response.ok) { value = await response.json().catch(error => {
    if (response.status === 504 && error.name === "SyntaxError") return {};
    throw error;
   });
   if (value?.error) value = value.error.data?.reason ? value.error.data : {reason: copy.protocol[0], remedy: copy.protocol[1]};
   value = remedyMessages(value);
  }
 } catch (error) { if (error.name !== "AbortError") observe(false); throw error; }
 observe(!unavailable(response.status));
 if (!response.ok) {
  if (response.status === 401) {
   value.signin = !stored("oberth.token");
   delete document.documentElement.dataset.uiAuthPending;
   topbar.hidden = false; topbar.dataset.signedOut = ""; signin.hidden = false; main.hidden = true; showError(value); screen?.controller.abort(); screen?.logs?.abort();
  }
  throw Object.assign(new Error(), value, {refused: true, status: response.status, retry: retryAfter(response.headers.get("Retry-After"))});
 }
 delete document.documentElement.dataset.uiAuthPending;
 topbar.hidden = false; delete topbar.dataset.signedOut; signin.hidden = true; main.hidden = false;
 return response;
}
const unavailable = status => [502, 503, 504].includes(status);
const trouble = error => !error.reason || unavailable(error.status);
function retryAfter(value) { return /^\d+$/.test(value || "") ? Number(value) * 1000 : 5000; }
async function get(path, signal, headers) {
 const page = await (await exchange(path, {signal, headers})).json();
 if (!signal?.aborted && path.startsWith("/api/repos?")) {
  const query = new URLSearchParams(path.split("?")[1]);
  if (!query.has("repo") && (query.has("names_only") || query.has("recent_runs"))) discoverUpstreams(page);
 }
 return page;
}
function remedyMessages(value) {
 if (Array.isArray(value)) value.forEach(remedyMessages);
 else if (value && typeof value === "object") for (const [key, child] of Object.entries(value)) {
  if (key === "data") continue;
  if (key === "remedy") value[key] = remedyMessage(child);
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
document.querySelector("#signout").addEventListener("click", () => { closeWebLease(); storeValue("oberth.token", null); location.reload(); });
function pager(position, newerHref, olderHref, label = "Pages", words = ["Newer", "Older"], olderKey = "ArrowRight") {
 const link = (text, href, key) => href ? h("a", {href, "aria-keyshortcuts": key}, text) : h("span", {"aria-disabled": "true"}, text);
 return h("div", {class: "pages", role: "group", "aria-label": label}, h("span", {class: "position", title: position}, position), link("< " + words[0], newerHref, "ArrowLeft"), link(words[1] + (olderKey ? " >" : ""), olderHref, olderKey));
}
function countText(count, noun) { return count + " " + noun + (count === 1 ? "" : "s"); }
function pagePosition(page, length, exact = true) { return (length ? number((page.offset || 0) + 1) + "-" + number((page.offset || 0) + length) : "0") + " of " + (exact ? "" : ">=") + number(page.total); }

function placePopover(popup, trigger, right = false, gap = right ? 6 : 4) {
 const box = trigger.getBoundingClientRect(), size = popup.getBoundingClientRect();
 popup.style.left = Math.max(8, Math.min(right ? box.right - size.width : box.left, document.documentElement.clientWidth - size.width - 8)) + "px";
 popup.style.top = Math.max(8, Math.min(box.bottom + gap, innerHeight - size.height - 8)) + "px";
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
function nextLocalMidnight(now = Date.now()) {
 return new Date(now).setHours(24, 0, 0, 0) - now;
}
function countdownText(kind, left) { return (kind === "holder" ? Math.ceil(left / 60000) + "m" : span(left, true)) + " left"; }
function refreshCountdowns(now) {
 document.querySelectorAll("[data-countdown]").forEach(node => {
  const left = Math.max(0, Number(node.dataset.countdown) - now), kind = node.dataset.countdownKind;
  const text = countdownText(kind, left);
  if (kind === "lease") {
   node.lastChild.data = text;
   node.firstElementChild.firstElementChild.style.width = progressPercent(left, Number(node.dataset.leaseLength));
  } else {
   node.textContent = " · " + text;
   node.parentElement.title = node.dataset.holderTitle + " · " + text;
  }
 });
}
function refreshTimes() {
 const now = Date.now();
 document.querySelectorAll("time[datetime]").forEach(node => { node.textContent = relativeAge(node.dateTime, now, node.dataset.compact); node.title = fullTime(node.dateTime); });
 document.querySelectorAll("[data-start]").forEach(node => { node.textContent = duration(node.dataset.start, node.dataset.end, now); });
 tickHold(now);
 fitStepClocks();
 refreshCountdowns(performance.now());
 const reading = refreshExpired(screen);
 armPageClock(performance.now() + 30_000);
 return reading;
}
// The held time of the header moves with "now": two clocks in one box must not disagree.
function tickHold(now) {
 if (document.hidden) return;
 document.querySelectorAll(".hold-timeline").forEach(node => node.updateClock?.(now));
 document.querySelectorAll(".hold-duration-facts [data-start]").forEach(node => { node.textContent = duration(node.dataset.start, node.dataset.end, now); });
}
let pageClockTimer, pageClockLimit = performance.now() + 30_000;
function armPageClock(limit = pageClockLimit) {
 pageClockLimit = limit;
 const expiries = !document.hidden && !screen?.reading && !screen?.filterPending && !screen?.controller.signal.aborted ? screen?.expiries : undefined;
 const wake = Math.min(limit, ...Array.from(expiries?.values() || [], ({at}) => at));
 clearTimeout(pageClockTimer);
 pageClockTimer = setTimeout(refreshTimes, Math.max(0, Math.ceil(wake - performance.now())));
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
setInterval(() => tickHold(Date.now()), 1000);
armPageClock();
function replace(region, nodes, fallback) {
 const active = region.contains(document.activeElement) ? document.activeElement : null;
 const key = active?.dataset.key;
 region.replaceChildren(...nodes.filter(node => node != null && node !== false));
 if (!active) return;
 const focused = [...region.querySelectorAll("[data-key]")].find(node => node.dataset.key === key);
 (focused || fallback)?.focus({preventScroll: true});
}

function navigate(path) { history.pushState(null, "", path); route(true); }
document.addEventListener("click", event => {
 const link = event.target.closest("a");
 if (event.defaultPrevented || !link || event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey || link.origin !== location.origin || link.hash) return;
 event.preventDefault(); navigate(link.pathname + link.search);
});
window.addEventListener("popstate", () => route(true));
window.addEventListener("resize", placeStepRelease);
function updateReloadLinks() {
 document.querySelectorAll("#server .reload, #upgrade a").forEach(link => { link.href = location.pathname + location.search + location.hash; });
 (screen?.reading || Promise.resolve()).then(() => armPageClock());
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
    const changed = view.eventsChanged?.(page.events, page.gap) ?? (page.events.length || page.gap);
    if (changed || view.runStatus === "running") {
     if (!signal.aborted) refresh(view, !page.gap && !page.events.some(event => event.kind === "run.finished"), true);
    }
    if (!page.events.length) await waitRetry(readSpacing, signal);
   } catch (error) {
    if (signal.aborted) break;
    // Connection trouble is retried quietly (the header light shows it); a refusal is shown.
    view.liveError?.remove();
    // A page that was refused shows its own refusal. It asks again slowly.
    const refused = !trouble(error) && !view.readSucceeded && view.readError;
    if (!trouble(error) && !refused) {
     view.liveError = showError(error, h("div"));
     view.liveError.append(empty(copy.live)); notice.append(view.liveError);
    }
    await waitRetry(Math.max(refused ? initialReadTimeout : readSpacing, error.retry ?? readSpacing), signal);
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
async function route(inPlace = false) {
 releasePointer();
 if (inPlace && screen?.requery && !screen.controller.signal.aborted && screen.pathname === location.pathname) return screen.requery();
 closeUpstreams();
 screen?.controller.abort(); screen?.logs?.abort();
 const view = {controller: new AbortController(), filter: {}, pathname: location.pathname}; screen = view;
 main.replaceChildren(); notice.replaceChildren();
 readUpstreamURL();
 updateReloadLinks();
 const parts = location.pathname.split("/").filter(Boolean);
 const discover = () => view.discoverListRepositories?.() || get("/api/repos?names_only=true", view.controller.signal);
 const title = {issues: "issues", runs: "runs", repos: "repositories", status: "status"}[parts[0]];
 document.title = parts.length === 1 && title ? ["oberth", title].join(" · ") : "Oberth";
 document.querySelectorAll("nav a").forEach(link => { if (link.pathname === "/" + parts[0]) link.setAttribute("aria-current", "page"); else link.removeAttribute("aria-current"); });
 try {
  if (parts.length === 1 && Object.hasOwn(listQueries, parts[0])) listScreen(view, parts[0]);
  else if (parts[0] === "runs" && parts[1]) runScreen(view, parts[1]);
  else if (parts[0] === "issues" && parts[1]) issueScreen(view, parts[1]);
  else if (parts[0] === "status") statusScreen(view);
  if (view.listInput && upstreamNames === null && upstreamSelection?.length > upstreamListLimit) await discover();
  if (view.controller.signal.aborted) return;
  const reading = refresh(view);
  // The Issues workspace carries its own facets. Only a repository qualifier needs the catalog to resolve first.
  const catalog = parts[0] === "issues" && view.listInput && upstreamNames === null ? Promise.allSettled([discover()]) : null;
  await reading;
  if (view.controller.signal.aborted) return;
  if (view.filter) live(view);
  if (catalog) {
   const [result] = await catalog;
   if (result.status === "rejected") throw result.reason;
  } else if (!view.controller.signal.aborted && upstreamNames === null) await discover();
 } catch (error) { await routeFailed(view, error, discover); }
}
async function routeFailed(view, error, discover) {
 const signal = view.controller.signal;
 if (signal.aborted) return;
 if (loadTimedOut(error)) { if (!view.readSucceeded) showInitialTimeout(view); return; }
 if (!trouble(error)) { if (!view.readFailure?.(error)) view.readError = showError(error); return; }
 await waitRetry(error.retry ?? 5000, signal);
 if (signal.aborted) return;
 // A page that is shown stays: only the upstream names are still missing.
 if (!view.readSucceeded) return route();
 try { await discover(); } catch (again) { await routeFailed(view, again, discover); }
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
paintTheme();
themeButton.addEventListener("click", () => theme(document.documentElement.dataset.theme === "dark" ? "light" : "dark"));
// Pointer feedback belongs to occasional actions; navigation and data stay instant.
let pressedButton;
function releasePointer() {
 pressedButton?.removeAttribute("data-pointer-pressed"); pressedButton = null;
}
document.addEventListener("pointerdown", event => {
 releasePointer();
 const target = event.target.closest("button");
 if (event.button !== 0 || !event.isPrimary || !target || target.disabled || target.closest(".row, nav, [role=tablist], .pages, .results, .milestones, .hrow") || target.matches(".repo-chip, .status-info, #theme, #upstream-toggle")) return;
 pressedButton = target; target.setAttribute("data-pointer-pressed", "");
});
document.addEventListener("pointerup", releasePointer);
document.addEventListener("pointercancel", releasePointer);
document.addEventListener("keydown", releasePointer);
window.addEventListener("blur", releasePointer);
document.addEventListener("keydown", event => {
 const raw = document.querySelector("dialog.raw-log[open]");
 if (raw) { if (event.key === "Escape") { event.preventDefault(); raw.close(); } return; }
 if (event.defaultPrevented || event.ctrlKey || event.metaKey || event.altKey || (event.shiftKey && event.key !== "/")) return;
 if (event.key === "Escape" && screen?.dismissListMenu?.()) { event.preventDefault(); return; }
 if (event.target.closest("input,textarea,select,[contenteditable]")) return;
 const paths = ["/runs", "/repos", "/issues", "/status"];
 if (event.key === "/" && screen?.listInput) { event.preventDefault(); screen.listInput.focus(); }
 else if (/^[1-4]$/.test(event.key)) { event.preventDefault(); navigate(rememberedListURL(paths[Number(event.key) - 1].slice(1))); }
 else if (event.key === "Escape" && !screen?.listInput && !main.querySelector(".run-issue-list:popover-open")) {
  const kind = location.pathname.split("/")[1];
  if (kind === "issues") navigate(issueBackURL());
  else if (kind === "runs") navigate("/runs");
 }
 else if (["ArrowLeft", "ArrowRight"].includes(event.key)) {
  if (event.target.closest(".scroll")) return;
  const link = main.querySelector(`.pages a[aria-keyshortcuts="${event.key}"], .list-pages button[aria-keyshortcuts="${event.key}"]:not([aria-disabled])`);
  if (link) { event.preventDefault(); link.click(); }
 }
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
 if (!signin.hidden || screen?.initialTimedOut || connection.notice?.isConnected) return;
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
paintListNavigation();
route();
