"use strict";
const copy = {
 emptyRuns: ["No runs yet.", "Push a branch to start one."],
 filteredRuns: ["No runs match this filter.", "Choose all to see every run."],
 emptyRepos: ["No repositories yet.", "An operator adds one with oberth repo add."],
 emptyIssues: ["No open issues."], filteredIssues: ["No issues match this filter."],
 pastIssues: ["No issues on this page.", "Choose a filter to start from the newest issues."],
 accepted: ["Request accepted."], cancel: ["Cancel this run?"], abandon: ["Release this held step?"],
 emptySteps: ["This run has no planned steps."], emptyLog: ["This step wrote no output."],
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
   if (value.error) value = value.error.data?.reason ? value.error.data : {reason: copy.protocol[0], remedy: copy.protocol[1]}; }
 } catch (error) { if (error.name !== "AbortError") observe(false); throw error; }
 observe(!unavailable(response.status));
 if (!response.ok) {
  if (response.status === 401) {
   value.signin = !stored("oberth.token");
   topbar.hidden = true; signin.hidden = false; main.hidden = true; showError(value); screen?.controller.abort(); screen?.logs?.abort();
  }
  throw Object.assign(new Error(), value, {refused: true, status: response.status, retry: retryAfter(response.headers.get("Retry-After"))});
 }
 topbar.hidden = false; signin.hidden = true; main.hidden = false;
 return response;
}
const unavailable = status => [502, 503, 504].includes(status);
const trouble = error => !error.reason || unavailable(error.status);
function retryAfter(value) { return /^\d+$/.test(value || "") ? Number(value) * 1000 : 5000; }
async function get(path, signal) {
 const page = await (await exchange(path, {signal})).json();
 if (!signal?.aborted && path.startsWith("/api/repos?")) discoverUpstreams(page);
 return page;
}
async function call(name, args, signal) {
 if (name === "events_wait") return (await exchange("/api/events/wait", {method: "POST", signal, headers: {"Content-Type": "application/json"}, body: JSON.stringify(args)})).json();
 const meta = {"io.modelcontextprotocol/protocolVersion": mcpProtocol, "io.modelcontextprotocol/clientInfo": {name: "oberth-web", version: document.querySelector('meta[name="oberth-ui"]').content}, "io.modelcontextprotocol/clientCapabilities": {}};
 const headers = {"Content-Type": "application/json", "MCP-Protocol-Version": mcpProtocol, "Mcp-Method": "tools/call", "Mcp-Name": name};
 const value = await (await exchange("/mcp", {method: "POST", signal, headers, body: JSON.stringify({jsonrpc: "2.0", id: ++serial, method: "tools/call", params: {name, arguments: args, _meta: meta}})})).json();
 if (value.error) throw Object.assign(new Error(), value.error.data || {reason: value.error.message}, {refused: true});
 if (value.result.resultType !== undefined && value.result.resultType !== "complete") throw Object.assign(new Error(), {reason: copy.protocol[0], remedy: copy.protocol[1], refused: true});
 if (value.result.isError) throw Object.assign(new Error(), JSON.parse(value.result.content[0].text), {refused: true});
 return value.result.structuredContent;
}
signin.querySelector("form").addEventListener("submit", event => {
 event.preventDefault(); storeValue("oberth.token", signin.querySelector("input").value); location.reload();
});
document.querySelector("#signout").addEventListener("click", () => { storeValue("oberth.token", null); location.reload(); });
function params(values) { return new URLSearchParams(Object.entries(values).filter(([,v]) => v !== undefined && v !== null && v !== "")).toString(); }
function time(value, now = Date.now()) {
 if (!value) return "";
 const date = new Date(value), today = new Date(now);
 const clock = date.toLocaleTimeString("en-GB", {hour: "2-digit", minute: "2-digit", hourCycle: "h23"});
 return (date.toDateString() === today.toDateString() ? "" : date.toLocaleDateString("en-US", {month: "short", day: "numeric"}) + " ") + clock;
}
function fullTime(value) { return new Date(value).toString() + " [" + value + "]"; }
function fullTimes(value) {
 return [["Created", value.created_at], ["Started", value.started_at], ["Finished", value.finished_at]]
  .filter(([, at]) => at).map(([label, at]) => label + ": " + fullTime(at)).join("\n");
}
function duration(start, end) {
 if (!start) return "";
 const seconds = Math.max(0, Math.floor(((end ? new Date(end).getTime() : Date.now()) - new Date(start).getTime()) / 1000));
 if (seconds < 60) return seconds + "s";
 if (seconds < 3600) return Math.floor(seconds / 60) + "m " + seconds % 60 + "s";
 return Math.floor(seconds / 3600) + "h " + Math.floor(seconds % 3600 / 60) + "m";
}
function clock(value) { return h("span", {class: "duration", "data-start": value.started_at, "data-end": value.finished_at}, duration(value.started_at, value.finished_at)); }
function when(run) {
 const at = run.started_at || run.created_at;
 return h("span", {class: "when", title: fullTimes(run)}, h("time", {datetime: at, title: fullTime(at)}, time(at)), run.started_at ? " · " : "", clock(run));
}
// A run's useful time on one line: when it finished and how long it took, when it
// started and how long it has run, or when it was queued.
function runWhen(run) {
 const at = run.finished_at || run.started_at || run.created_at, word = run.finished_at ? null : run.started_at ? "started " : "queued ";
 return h("span", {class: "when", title: fullTimes(run)}, word && h("span", {class: "at-word"}, word), h("time", {datetime: at, title: fullTime(at)}, time(at)), run.started_at ? [" · ", clock(run)] : null);
}
function refName(ref) { return ref.startsWith("refs/tags/") ? "tag " + ref.slice(10) : ref.replace(/^refs\/heads\//, ""); }
// A qualified pass keeps its word and uses the neutral colour.
function state(status, reason) {
 const kind = status === "passed" && notEvidence(reason) ? "other" : status;
 const mark = kind === "other" && reason === "assisted; not evidence" ? assistMark("assisted: not evidence") : h("span", {class: "mark " + kind, "aria-hidden": "true"});
 return h("span", {class: "state " + kind, title: kind === "other" ? reason : null}, mark, status + " ");
}
// Qualified passes keep their reason and use the neutral colour.
const notEvidenceReasons = ["resumed; not evidence", "assisted; not evidence", "credential withheld: not default branch", "credential withheld: default unverified"];
function notEvidence(reason) { return notEvidenceReasons.includes(reason); }
setInterval(() => document.querySelectorAll("[data-start]").forEach(node => { node.textContent = duration(node.dataset.start, node.dataset.end); }), 1000);
function replace(region, nodes) {
 const key = region.contains(document.activeElement) ? document.activeElement.dataset.key : null;
 const expanded = region.querySelector(".summary-popup:popover-open");
 const focusPopup = expanded?.contains(document.activeElement);
 const expandedKey = expanded?.parentElement.dataset.key;
 region.replaceChildren(...nodes);
 const keyed = Array.from(region.querySelectorAll("[data-key]"));
 const retained = keyed.find(node => node.dataset.key === expandedKey), focused = keyed.find(node => node.dataset.key === key);
 const trigger = retained?.querySelector(".summary-text"), popup = retained?.querySelector(".summary-popup");
 if (focused) (focused.querySelector(".summary-text") || focused).focus({preventScroll: true});
 if (expandedKey && popup) {
  if (focusPopup) trigger.focus({preventScroll: true});
  popup.showPopover(); placeSummary(popup, trigger);
  if (focusPopup) popup.querySelector("button").focus({preventScroll: true});
 }
}
function navigate(path) { history.pushState(null, "", upstreamURL(path)); route(); }
document.addEventListener("click", event => {
 const link = event.target.closest("a");
 if (event.defaultPrevented || !link || event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey || link.origin !== location.origin || link.hash) return;
 event.preventDefault(); navigate(link.pathname + link.search);
});
window.addEventListener("popstate", route);
function refresh(view, spaced = false) {
 view.dirty = true; view.urgent ||= !spaced;
 if (!spaced) view.readPause?.abort();
 view.reading ||= redraw(view, spaced).finally(() => {
  view.reading = null;
  if (view.dirty && !document.hidden && !view.controller.signal.aborted) refresh(view);
 });
 return view.reading;
}
async function redraw(view, spaced) {
 const signal = view.controller.signal;
 try {
  while (view.dirty && !signal.aborted) {
   if (signal.aborted || document.hidden) return false;
   const immediate = view.urgent; view.urgent = false; view.dirty = false;
   await view.read();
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
 } catch (error) { if (!signal.aborted && !trouble(error)) view.readError = showError(error); return false; }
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
    view.cursor = page.next_after_id; view.liveError?.remove(); view.readError?.remove();
    if (page.events.length || page.gap) {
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
async function route() {
 screen?.controller.abort(); screen?.logs?.abort();
 const view = {controller: new AbortController(), filter: {}}; screen = view;
 main.replaceChildren(); notice.replaceChildren();
 readUpstreamURL();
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
  if (!view.controller.signal.aborted && upstreamNames === null) await get("/api/repos?names_only=true", view.controller.signal);
  if (view.filter) live(view);
 } catch (error) {
  if (view.controller.signal.aborted) return;
  if (!trouble(error)) { showError(error); return; }
  await waitRetry(error.retry ?? 5000, view.controller.signal);
  if (!view.controller.signal.aborted) route();
 }
}
function runScreen(view, id) {
 const signal = view.controller.signal, path = "/api/runs/" + encodeURIComponent(id);
 view.filter = {run_ids: [id]};
 const header = h("section", {class: "run-head"}), steps = h("div", {class: "steps"}), pane = h("section", {class: "log", id: "log", "aria-label": "Step log"});
 main.append(h("a", {class: "back", href: "/runs"}, "< Runs"), header, h("div", {class: "run-layout"}, steps, pane));
 view.read = async () => {
  const run = await get(path + "?" + params({view: "dashboard", step_limit: 100, step_offset: view.offset, assist_after: new URLSearchParams(location.search).get("assist_after")}), signal);
  if (signal.aborted) return;
  if (!visibleRepo(run.repo)) { view.logs?.abort(); view.actions?.remove(); header.replaceChildren(empty(copy.filteredRuns)); steps.replaceChildren(); pane.replaceChildren(); return; }
  view.repositories ||= get("/api/repos?" + params({repo: run.repo}), signal).catch(error => { view.repositories = null; throw error; });
  const repositories = await view.repositories;
  const holds = await call("run_hold_list", {id}, signal).catch(() => ({holds: [], unknown: true}));
  if (signal.aborted) return;
  const open = header.querySelector("details")?.open, actions = runActions(view, run, repositories.repositories, holds.holds);
  replace(header, runHeader(run, actions, open));
  fitRunHeader(header.firstElementChild);
  if (holds.unknown) actions.append(h("p", {class: "muted"}, "hold availability unknown"));
  header.after(actions); view.actions?.remove(); view.actions = actions;
  replace(steps, (run.steps || []).length ? [h("p", {class: "steps-head"}, "Steps · " + (run.steps_planned_exact ? "" : ">=") + run.step_count), ...stepRows(view, run.steps, path, pane)] : [empty(copy.emptySteps)]);
  if (run.next_step_offset !== undefined) steps.append(button("Next 100 steps", () => { view.offset = run.next_step_offset; refresh(view); }));
  if (view.offset) steps.append(button("First steps", () => { view.offset = 0; refresh(view); }));
  view.runStatus = run.status;
  const selected = run.steps?.find(step => step.plan_path === view.selected);
  if (view.selected === undefined && run.steps?.length) chooseStep(view, run.steps.find(step => step.status === "failed") || run.steps[0], path, pane, false);
  else updateSelectedStep(view, selected);
 };
}
function chooseStep(view, step, path, pane, scroll) {
 view.logStep = step;
 view.selected = step.plan_path; view.logs?.abort(); view.logs = new AbortController();
 const stop = () => view.logs?.abort();
 view.controller.signal.addEventListener("abort", stop, {once: true});
 view.logs.signal.addEventListener("abort", () => view.controller.signal.removeEventListener("abort", stop), {once: true});
 view.logHeader = h("div", {}, stepHeader(step));
 pane.replaceChildren(view.logHeader);
 const controls = h("div", {class: "toolbar"}), status = h("div"), output = h("pre", {tabindex: "0"}), gutter = h("div", {class: "gutter", "aria-hidden": "true"}, "");
 pane.append(controls, status, h("div", {class: "terminal"}, gutter, output));
 const args = {step: step.plan_path, tail: true, limit: 500};
 const selectors = [...(step.logs || [])];
 const selection = h("select", {"aria-label": "Attempt or container", onchange: () => {
  const chosen = selectors[Number(selection.value)];
  loadLog(view, path, chosen ? {node_id: chosen.node_id, container: chosen.container} : args, {controls, status, output, gutter}, true);
 }}, h("option", {value: "-1"}, "All attempts"), selectors.map((item, index) => h("option", {value: index}, item.node_id + " · " + item.container)));
 controls.append(h("label", {}, "Container", selection));
 get(path + "/containers", view.logs.signal).then(page => {
  if (view.selected !== step.plan_path || view.controller.signal.aborted) return;
  for (const item of page.containers) {
   if (!step.attempts?.some(attempt => attempt.node_id === item.node_id) || selectors.some(existing => existing.node_id === item.node_id && existing.container === item.container)) continue;
   selectors.push(item); selection.append(h("option", {value: selectors.length - 1}, item.node_id + " · " + item.container));
  }
 }).catch(error => { if (!view.controller.signal.aborted && !trouble(error)) showError(error); });
 loadLog(view, path, args, {controls, status, output, gutter}, false);
 document.querySelectorAll(".steps [data-key]").forEach(node => { if (node.dataset.key === step.plan_path) node.setAttribute("aria-current", "step"); else node.removeAttribute("aria-current"); });
 if (scroll && matchMedia("(max-width: 759px)").matches) pane.scrollIntoView({behavior: "instant"});
}
function releaseActions(view) {
 view.actionPending = false; view.actionAccepted = false;
 for (const node of view.actionButtons || []) node.disabled = false;
}
function action(label, task, view, options = {}) {
 const node = button(label, async () => {
  if (node.disabled || view.actionPending || (options.question && !confirm(options.question))) return;
  node.disabled = true; view.actionPending = true;
  for (const other of view.actionButtons || []) if (other !== node) other.disabled = true;
  try {
   const receipt = await task();
   if (view.controller.signal.aborted) return;
   if (options.rerun && receipt.id) navigate("/runs/" + encodeURIComponent(receipt.id));
   else { notice.replaceChildren(empty(copy.accepted), h("p", {}, receipt.warning || "")); view.actionAccepted = true; await refresh(view); }
  } catch (error) {
   if (!view.controller.signal.aborted) showError(error);
   if (error.refused) { releaseActions(view); node.disabled = false; }
  }
 });
 node.disabled = Boolean(view.actionPending);
 (view.actionButtons ||= []).push(node);
 return node;
}
function runActions(view, run, repositories, holds) {
 view.actionButtons = [];
 const region = h("div", {class: "toolbar"}), signal = view.controller.signal;
 const args = {id: run.id, reason: "web UI"};
 if (["queued", "running"].includes(run.status)) region.append(action("Cancel", () => call("run_cancel", args, signal), view, {question: copy.cancel[0]}));
 if (["passed", "failed", "cancelled"].includes(run.status)) region.append(action("Rerun", () => call("run_rerun", args, signal), view, {rerun: true}));
 const repository = repositories.find(repo => repo.repo === run.repo);
 if (run.status === "passed" && run.commit_sha && repository?.default_branch && refName(run.ref) !== refName(repository.default_branch)) region.append(action("Promote", () => call("promote", {repo: run.repo, sha: run.commit_sha, reason: "web UI"}, signal), view));
 for (const hold of holds) region.append(h("span", {}, "Step " + (hold.step || "main") + ": " + (hold.availability_unknown ? "availability unknown" : "held since " + time(hold.held_since) + " · about " + Math.max(0, Math.ceil((hold.remaining_ms || 0) / 1000)) + "s left") + (hold.reason ? " · " + hold.reason : "")),
  action("Release", () => call("run_hold_abandon", {...args, step: hold.step}, signal), view, {question: copy.abandon[0]}));
 return region;
}
function statusScreen(view) {
 main.append(h("h1", {}, "Status"));
 const region = h("section"); main.append(region);
 view.read = async () => {
  const [status, counts] = await Promise.all([get("/api/status", view.controller.signal), upstreamCounts(view.controller.signal)]);
  if (view.controller.signal.aborted) return;
  const ready = status.ready ? "passed" : "failed";
  region.replaceChildren(h("div", {class: "cards"},
   h("div", {class: "card"}, h("p", {class: "card-name"}, h("span", {class: "mark " + ready, "aria-hidden": "true"}), "Server"), h("p", {class: "card-value " + ready}, status.ready ? "ready" : "unavailable"),
    h("p", {class: "muted"}, "version " + status.version), h("p", {}, status.display_reason), detail(status.detail) || h("span")),
   ...Object.entries(counts).map(([name, count]) => h("div", {class: "card"}, h("p", {class: "card-name"}, h("span", {class: "mark " + name, "aria-hidden": "true"}), "Runs " + name), h("p", {class: "card-value " + name}, String(count))))));
  region.append(window.OberthStatus.settings(h, status));
 };
}
const themes = ["auto", "light", "dark", "mono", "color"], themeButton = document.querySelector("#theme");
function theme(value) {
 document.documentElement.dataset.theme = value;
 themeButton.textContent = "Theme: " + value; storeValue("oberth.theme", value);
}
theme(themes.includes(stored("oberth.theme")) ? stored("oberth.theme") : "auto");
themeButton.addEventListener("click", () => theme(themes[(themes.indexOf(document.documentElement.dataset.theme) + 1) % themes.length]));
// Escape leaves an issue for the issue list it came from, and on a run list
// filtered to one repository drops only that filter.
function escapeTarget() {
 if (location.pathname.startsWith("/issues/")) return "/issues" + location.search;
 if (location.pathname.startsWith("/issues")) return "/issues";
 const query = new URLSearchParams(location.search);
 if (location.pathname !== "/runs" || !query.has("repo")) return "/runs";
 query.delete("repo"); query.delete("before");
 return "/runs" + (query.size ? "?" + query : "");
}
document.addEventListener("keydown", event => {
 const popup = document.querySelector(".summary-popup:popover-open");
 if (event.key === "Escape" && popup) { event.preventDefault(); popup.hidePopover(); return; }
 if (event.target.closest(".summary-popup")) return;
 if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey || event.target.closest("input,textarea,select,[contenteditable]")) return;
 const paths = ["/runs", "/repos", "/issues", "/status"];
 if (/^[1-4]$/.test(event.key)) { event.preventDefault(); navigate(paths[Number(event.key) - 1]); }
 else if (event.key === "Escape") { event.preventDefault(); navigate(escapeTarget()); }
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
 else if (signin.hidden && (topbar.hidden || server.dataset.state !== "normal") && !connection.notice?.isConnected) {
  connection.notice = empty(copy.reconnecting); notice.append(connection.notice);
 }
 paintServer();
 if (ok && was !== "normal") readStatus();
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
