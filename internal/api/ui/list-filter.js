"use strict";
const listQueries = {
 issues: {label: "Filter issues", start: "is:open pri:high,medium", keys: ["pri", "milestone", "label", "agent", "repo", "milestones"], views: [
  ["open", "Open", "Every open issue"], ["in-progress", "In progress", "An agent holds the lease right now"],
  ["idle", "Idle", "Started, then left. Finish these first", "run"], ["backlog", "Backlog", "Below low. Not doing unless asked"], ["closed", "Closed", "Finished"]]},
 runs: {label: "Filter runs", start: "is:all", keys: ["repo", "branch", "agent"], views: [
  ["all", "All runs", "Every run"], ["running", "Running", "On a node right now"], ["held", "Held for a fix", "Paused, waiting for an agent patch"],
  ["failed-today", "Failed today", "Failed since midnight", "fail"], ["passed-today", "Passed today", "Passed since midnight"]]},
 repos: {label: "Filter repositories", start: "is:all", keys: ["archived"], views: [
  ["all", "All", "Every repository"], ["attention", "Needs attention", "Main has no passing run, or it is failing", "run"],
  ["healthy", "Healthy", "Latest run on main passed"]]}
};
const queryAliases = {ms: "milestone", priority: "pri"};
const issueAliases = {progress: "in-progress", inprogress: "in-progress", working: "in-progress", wip: "in-progress"};
const runAliases = {failed: "failed-today", passed: "passed-today"};
function queryWords(query) {
 return query.match(/(?:[^\s"]|"(?:[^"\\]|\\.)*")+/g) || [];
}
function queryToken(token) {
 const match = /^([a-z]+):(.+)$/i.exec(token);
 if (!match) return ["", token];
 const key = match[1].toLowerCase();
 let value = match[2];
 if (value.startsWith('"')) {
  try { value = JSON.parse(value); } catch { return ["", token]; }
 }
 return [Object.hasOwn(queryAliases, key) ? queryAliases[key] : key, value];
}
function readListQuery(kind, query) {
 const spec = listQueries[kind], fields = new Map(), text = [];
 const aliases = kind === "issues" ? issueAliases : kind === "runs" ? runAliases : {};
 let view = spec.views[0][0];
 for (const token of queryWords(query)) {
  const [key, value] = queryToken(token);
  if (key === "is") {
   const lower = value.toLowerCase(), candidate = Object.hasOwn(aliases, lower) ? aliases[lower] : lower;
   if (spec.views.some(([name]) => name === candidate)) view = candidate;
  } else if (key === "upstream" || spec.keys.includes(key)) {
   if (!fields.has(key)) fields.set(key, []);
   fields.get(key).push(key === "milestone" ? value.replace(/^#/, "").toLowerCase() : value.toLowerCase());
  } else text.push(token);
 }
 return {view, fields, text, values: key => fields.get(key) || []};
}
function qualifier(key, value) {
 return key + ":" + (/["\\\s]/.test(value) ? JSON.stringify(value) : value);
}
function changeQualifier(query, key, values, append = false) {
 const tokens = queryWords(query).filter(token => append || queryToken(token)[0] !== key);
 const added = values.map(value => qualifier(key, value));
 if (key === "is") tokens.unshift(...added);
 else if (key === "pri") tokens.splice(tokens.findIndex(token => queryToken(token)[0] === "is") + 1, 0, ...added);
 else tokens.push(...added);
 return tokens.length ? tokens.join(" ") + " " : "";
}
function addressQuery(kind, url = new URL(location.href)) { return url.searchParams.get("q") ?? listQueries[kind].start + " "; }
function resetQuery(kind, query) {
 const parsed = readListQuery(kind, query);
 return changeQualifier(listQueries[kind].start, "is", [parsed.view]);
}
function listURL(kind, ...tokens) {
 return "/" + kind + (tokens.length ? "?" + new URLSearchParams({q: tokens.join(" ")}) : "");
}
const issueRunURL = (repo, ref) => listURL("runs", ...(repo ? [qualifier("repo", repo)] : []), ...(ref ? [qualifier("branch", refName(ref))] : []));
const issueMilestoneURL = id => listURL("issues", qualifier("milestone", "#" + id));
function localMidnight(now = new Date()) {
 now.setHours(0, 0, 0, 0);
 return now.toISOString();
}
function listRequest(kind, parsed, page = {}, upstreams = null) {
 const args = new URLSearchParams(), values = parsed.values;
 const set = (key, value) => { if (value !== undefined && value !== "") args.set(key, value); };
 const many = (key, items) => items.forEach(item => args.append(key, item));
 if (kind === "repos") {
  args.set("recent_runs", "true");
  if (values("archived").includes("yes")) args.set("archived", "include");
  return "/api/repos?" + args;
 }
 args.set("view", parsed.view);
 args.set("limit", "50");
 set("query", parsed.text.join(" "));
 for (const key of ["before", "after", "milestone_before", "milestone_after"]) set(key, page[key]);
 const narrowed = values("upstream").filter(value => value !== "*");
 const scope = upstreams === null ? (narrowed.length ? narrowed : null) :
  upstreams.filter(name => !narrowed.length || narrowed.includes(name));
 if (scope !== null) args.set("upstreams", [...new Set(scope)].join(","));
 if (kind === "issues") {
  args.set("workspace", "true");
  args.set("milestone_limit", "20");
  if (values("milestones").includes("closed")) args.set("milestone_state", "closed");
  set("priority", values("pri").join(","));
  const milestones = values("milestone");
  if (milestones.includes("none")) args.set("unassigned", "true");
  many("milestones", milestones.filter(value => value !== "none"));
  many("label", values("label"));
  set("repo", values("repo").at(-1));
 } else {
  args.set("since", localMidnight());
  set("branch", values("branch").at(-1));
  many("repo", values("repo"));
 }
 set("agent", values("agent").at(-1));
 return (kind === "issues" ? "/api/issues?" : "/api/runs?") + args;
}
