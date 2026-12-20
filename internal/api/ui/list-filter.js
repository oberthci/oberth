"use strict";
const listQueries = {
 issues: {label: "Filter issues", start: "is:open pri:high,medium", keys: ["pri", "milestone", "label", "agent", "repo", "milestones"], views: [
  ["open", "Open", "Every open issue"], ["in-progress", "In progress", "An agent holds the lease right now"],
  ["idle", "Idle", "Started, then left. Finish these first", "run"], ["backlog", "Backlog", "Below low. Not doing unless asked"], ["closed", "Closed", "Finished"]]},
 runs: {label: "Filter runs", start: "is:all", keys: ["repo", "branch", "agent"], views: [
  ["all", "All runs", "Every run"], ["running", "Running", "On a node right now"], ["held", "Held for a fix", "Paused, waiting for an agent patch"],
  ["failed-today", "Failed today", "Failed since midnight", "fail"], ["passed-today", "Passed today", "Passed since midnight"]]},
 repos: {label: "Filter repositories", start: "is:all", keys: ["archived", "repo"], views: [
  ["all", "All", "Every repository"], ["attention", "Needs attention", "Main has no passing run, or it is failing", "run"],
  ["healthy", "Healthy", "Latest run on main passed"]]}
};
const queryAliases = {ms: "milestone", priority: "pri"};
const issueAliases = {progress: "in-progress", inprogress: "in-progress", wip: "in-progress"};
const runAliases = {failed: "failed-today", passed: "passed-today"};
function queryWords(query) {
 return query.match(/(?:[^\s"]|"(?:[^"\\]|\\[\s\S])*(?:"|\\?$))+/g) || [];
}
function openQuote(token) {
 return (token.match(/\\[\s\S]|"/g) || []).filter(symbol => symbol === '"').length % 2 === 1;
}
function queryToken(token) {
 const match = /^([a-z]+):(.*)$/i.exec(token);
 if (!match) return ["", token];
 const key = match[1].toLowerCase();
 let value = match[2];
 if (!value && key !== "repo") return ["", token];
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
  if (openQuote(token)) continue;
  const [key, value] = queryToken(token);
  if (key === "is") {
   const lower = value.toLowerCase(), candidate = Object.hasOwn(aliases, lower) ? aliases[lower] : lower;
   if (spec.views.some(([name]) => name === candidate)) view = candidate;
  } else if (key === "upstream" || spec.keys.includes(key)) {
   if (!fields.has(key)) fields.set(key, []);
   fields.get(key).push(key === "milestone" ? value.replace(/^#/, "").toLowerCase() :
    key === "branch" || key === "repo" ? value : value.toLowerCase());
  } else text.push(token);
 }
 return {view, fields, text, values: key => fields.get(key) || []};
}
function qualifier(key, value) {
 return key + ":" + (/["\\\s]/.test(value) ? JSON.stringify(value) : value);
}
function changeQualifier(query, key, values, append = false) {
 const tokens = queryWords(query).filter(token => append || queryToken(token)[0] !== key);
 const draft = tokens.length && openQuote(tokens.at(-1)) ? tokens.pop() : null;
 const added = values.map(value => qualifier(key, value));
 if (key === "is") tokens.unshift(...added);
 else if (key === "pri") tokens.splice(tokens.findIndex(token => queryToken(token)[0] === "is") + 1, 0, ...added);
 else tokens.push(...added);
 return (tokens.length ? tokens.join(" ") + " " : "") + (draft || "");
}
function addressQuery(kind, url = new URL(location.href)) { return url.searchParams.get("q") ?? listQueries[kind].start + " "; }
function resetQuery(kind, query) {
 const parsed = readListQuery(kind, query);
 return changeListView(kind, listQueries[kind].start, parsed.view);
}
function changeListView(kind, raw, view) {
 const next = changeQualifier(raw, "is", [view]);
 if (kind !== "issues") return next;
 const current = readListQuery(kind, raw);
 const priorities = issuePriorities(current), defaults = defaultIssuePriorities(current.view);
 if (current.fields.has("pri") && (defaults.length === priorityNames.length || priorities.join(",") !== defaults.join(","))) return next;
 const selection = defaultIssuePriorities(view);
 return changeQualifier(next, "pri", selection.length === priorityNames.length ? [] : [selection.join(",")]);
}
function listURL(kind, ...tokens) {
 return "/" + kind + (tokens.length ? "?" + new URLSearchParams({q: tokens.join(" ")}) : "");
}
const lastListQueries = new Map();
function rememberedListURL(kind) {
 if (!Object.hasOwn(listQueries, kind)) return listURL(kind);
 let raw = lastListQueries.get(kind);
 if (raw === undefined) {
  try { raw = sessionStorage.getItem("oberth.q." + kind) ?? undefined; } catch { /* use the current tab's in-memory values */ }
 }
 return raw === undefined ? listURL(kind) : listURL(kind, raw);
}
function paintListNavigation() {
 document.querySelectorAll("header nav a, header a.brand").forEach(link => { link.href = rememberedListURL(link.pathname.slice(1)); });
}
function rememberListQuery(kind, raw) {
 lastListQueries.set(kind, raw);
 try { sessionStorage.setItem("oberth.q." + kind, raw); } catch { /* navigation still uses the in-memory values */ }
 paintListNavigation();
}
const issueRunURL = (repo, ref) => listURL("runs", ...(repo ? [qualifier("repo", repo)] : []), ...(ref ? [qualifier("branch", ref)] : []));
const issueMilestoneURL = id => listURL("issues", qualifier("milestone", "#" + id));
function localMidnight(now = new Date(Date.now())) {
 now.setHours(0, 0, 0, 0);
 return now.toISOString();
}

function listScope(query, selected) {
 const narrowed = query.values("upstream").filter(value => value !== "*");
 if (selected?.length === 0) return "";
 if (!narrowed.length && query.values("upstream").includes("*")) return null;
 return selected === null ? (narrowed.length ? [...new Set(narrowed)].join(",") : null) :
  selected.filter(name => !narrowed.length || narrowed.includes(name)).join(",");
}
// Share upstream discovery with filters that need canonical paths. A missing
// selector gets one fresh lookup against the catalogue.
let listRepositoryNames;
function listCatalog(signal) {
 let pending;
 return fresh => (!fresh && listRepositoryNames) || (pending ??= get("/api/repos?names_only=true&archived=include", signal)
  .then(page => {
   signal.throwIfAborted();
   return listRepositoryNames = page.repositories.map(item => item.repo);
  }).finally(() => { pending = null; }));
}
function matchesRepository(word, full) {
 const name = word.includes("/") ? full : shortIssueRepo(full);
 return word.toLowerCase() === name.toLowerCase();
}
async function repositorySelection(words, catalog, upstreams) {
 if (!words.length) return {names: []};
 const scope = upstreams?.split(",");
 const select = all => {
  const repos = all.filter(name => !scope || scope.includes(upstreamOf(name))), names = new Set();
  for (const word of words) {
   const matches = repos.filter(name => matchesRepository(word, name));
   if (!matches.length) return {names: [], unknown: word};
   matches.forEach(name => names.add(name));
  }
  return {names: [...names]};
 };
 // A name missing from the kept catalog may be newer than it: read it once more.
 const kept = listRepositoryNames, selection = select(await catalog());
 return selection.unknown === undefined || !kept ? selection : select(await catalog(true));
}
function emptyMatch(noun, key, word) { return "No " + noun + " match " + qualifier(key, word) + "."; }
async function readList(path, fields, signal) {
 if (fields.upstreams && fields.upstreams.split(",").length > upstreamListLimit) {
  throw Object.assign(new Error(), {reason: "Select up to 32 upstreams.", remedy: "Choose All to include every upstream."});
 }
 const args = new URLSearchParams();
 for (const [key, value] of Object.entries(fields)) {
  if (Array.isArray(value)) value.forEach(item => args.append(key, item));
  else if (value != null) args.set(key, value);
 }
 return get(path + "?" + args, signal);
}
async function readRunsList(query, cursor, upstreams, signal, catalog) {
 const values = query.values, branch = values("branch").at(-1), exact = branch?.startsWith("refs/");
 const {names: repo, unknown} = upstreams === "" ? {names: []} : await repositorySelection(values("repo"), catalog, upstreams);
 const page = await readList("/api/runs", {
  upstreams: unknown === undefined ? upstreams : "", repo, view: query.view,
  ref: exact ? branch : null, branch: exact ? null : branch, agent: values("agent").at(-1),
  query: query.text.join(" ") || null, since: localMidnight(), limit: 50,
  before: cursor.before, after: cursor.after
 }, signal);
 return {...page, next_before: page.next_cursor, emptyText: unknown === undefined ? undefined : emptyMatch("runs", "repo", unknown)};
}
function listReader(kind, catalog) {
 if (kind === "issues" || kind === "runs") {
  const read = kind === "issues" ? readIssuesList : readRunsList;
  return {read: (query, cursor, selected, signal) => read(query, cursor, listScope(query, selected), signal, catalog)};
 }
 return {read: (_query, _cursor, _selected, signal) => readList("/api/repos", {recent_runs: true, archived: "include"}, signal)};
}
