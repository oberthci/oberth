"use strict";
const listQueries = {
 issues: {label: "Filter issues", start: "is:open pri:high,medium", keys: ["pri", "milestone", "label", "agent", "repo", "milestones"], views: [
  ["open", "Open", "Every open issue"], ["in-progress", "In progress", "An agent holds the lease right now"],
  ["idle", "Idle", "Started, then left. Finish these first", "run"], ["backlog", "Backlog", "Below low. Not doing unless asked"], ["closed", "Closed", "Finished"]]},
 runs: {label: "Filter runs", start: "is:all", keys: ["repo", "branch"], views: [
  ["all", "All runs", "Every run"], ["running", "Running", "On a node right now"], ["held", "Held for a fix", "Paused, waiting for an agent patch"],
  ["failed-today", "Failed today", "Failed since midnight", "fail"], ["passed-today", "Passed today", "Passed since midnight"]]},
 repos: {label: "Filter repositories", start: "is:all", keys: ["archived", "repo"], views: [
  ["all", "All", "Every repository"], ["attention", "Needs attention", "Main has no passing run, or it is failing", "run"],
  ["healthy", "Healthy", "Latest run on main passed"]]}
};
const queryAliases = {ms: "milestone", priority: "pri"};
const issueAliases = {progress: "in-progress", inprogress: "in-progress", working: "in-progress", wip: "in-progress"};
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
  } else text.push(kind === "runs" && key === "agent" ? value.toLowerCase() : token);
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
 return changeQualifier(listQueries[kind].start, "is", [parsed.view]);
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

// Translate the released list transport into the page model. The page never
// has to choose API field names, assign legacy states or combine count reads.
function listScope(query, selected) {
 const narrowed = query.values("upstream").filter(value => value !== "*");
 if (!narrowed.length && query.values("upstream").includes("*")) return null;
 return selected === null ? (narrowed.length ? [...new Set(narrowed)].join(",") : null) :
  selected.filter(name => !narrowed.length || narrowed.includes(name)).join(",");
}
// Share the upstream discovery read with the filters that need canonical paths.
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
   for (const name of matches) names.add(name);
  }
  return {names: [...names]};
 };
 // A name missing from the kept catalog may be newer than it: read it once more.
 const kept = listRepositoryNames, selection = select(await catalog());
 return selection.unknown === undefined || !kept ? selection : select(await catalog(true));
}
function emptyRepositoryList(noun, word) { return "No " + noun + " match " + qualifier("repo", word) + "."; }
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
function branchPattern(branch) {
 if (!branch) return null;
 // SQLite GLOB and the in-memory matcher both accept literal character classes.
 if (/[\\\u0000-\u001f\u007f-\u009f]/.test(branch)) return "*[*]*";
 const tag = branch.startsWith("tag ");
 const value = tag ? branch.slice(4) : branch;
 const escaped = value.replace(/[\[*?]/g, character => "[" + character + "]");
 if (branch.startsWith("refs/")) return escaped;
 return (tag ? "refs/tags/*" : "*") + escaped + "*";
}
const runListStatuses = ["queued", "running", "failed", "passed", "cancelled"];
const sumRunCounts = counts => runListStatuses.reduce((total, key) => total + (counts?.[key] || 0), 0);
const activeRunCount = counts => (counts?.queued || 0) + (counts?.running || 0);
function readTodayRuns(signal, args = {}, since = localMidnight()) {
 return readList("/api/runs/counts", {...args, since}, signal);
}
async function readRunsList(query, cursor, upstreams, signal, catalog) {
 const views = {all: 0, running: 0, held: 0, "failed-today": 0, "passed-today": 0};
 const repositories = Object.create(null);
 const empty = {runs: [], offset: 0, total: 0, counts: {views, repositories}};
 if (upstreams === "") return empty;
 const {names: repos, unknown} = await repositorySelection(query.values("repo"), catalog, upstreams);
 if (unknown !== undefined) return {...empty, emptyText: emptyRepositoryList("runs", unknown)};
 const text = query.text.join(" ");
 const base = {upstreams, query: text || null};
 const branch = branchPattern(query.values("branch").at(-1));
 const dateView = query.view.endsWith("-today"), status = dateView ? query.view.slice(0, -6) : null;
 const midnight = localMidnight();
 const rowArgs = {...base, repos, ref_glob: branch, status, since: dateView ? midnight : null,
  limit: 50, view: dateView ? "all" : query.view, before: cursor.before, after: cursor.after};
 const [page, all, today] = await Promise.all([
  readList("/api/runs", rowArgs, signal).catch(error => {
   if (repos.length && error.status === 404) return null;
   throw error;
  }),
  readList("/api/runs/counts", {...base, by_repo: true}, signal),
  readTodayRuns(signal, {...base, by_repo: true}, midnight)
 ]);
 if (!page) return {...empty, emptyText: emptyRepositoryList("runs", query.values("repo").at(-1))};
 const held = runCountMap(all.views?.held), recent = runCountMap(today.repositories), grouped = runCountMap(all.repositories);
 const selected = name => !repos.length || repos.includes(name);
 for (const [name, counts] of grouped) {
  const holding = held.get(name), current = recent.get(name);
  const stats = {all: sumRunCounts(counts), running: Math.max(0, activeRunCount(counts) - activeRunCount(holding)),
   held: sumRunCounts(holding), "failed-today": current?.failed || 0, "passed-today": current?.passed || 0};
  repositories[name] = stats[query.view];
  if (selected(name)) for (const key of Object.keys(views)) views[key] += stats[key];
 }
 // The counts route has no ref filter: with a branch only the open tab has a true number.
 if (branch) for (const counts of [views, repositories]) for (const key of Object.keys(counts)) counts[key] = null;
 if (page.total != null) views[query.view] = page.total;
 return {...page, next_before: page.next_cursor, counts: {views, repositories}, suggestions: {repos: [...grouped.keys()]},
  runs: (page.runs || []).map(listRun)};
}
function listRun(run) {
 const patched = run.status === "passed" && run.assist_detail === "patched and resumed, passed";
 const resumed = run.status === "passed" && (patched || run.display_reason === "resumed; not evidence");
 return {...run, patched, resumed};
}
const runCountMap = groups => new Map((groups || []).map(group => [group.repo, group.counts]));
function listReader(kind, catalog) {
 if (kind === "issues") return issueListReader(catalog);
 if (kind === "runs") return {read: (query, cursor, selected, signal) => readRunsList(query, cursor, listScope(query, selected), signal, catalog)};
 return {read: async (query, _cursor, _selected, signal) => {
  const page = await readList("/api/repos", {recent_runs: true, archived: query.values("archived").includes("yes") ? "include" : null}, signal);
  return {...page, repositories: page.repositories.map(repo => repo.latest_run ? {...repo, latest_run: listRun(repo.latest_run)} : repo)};
 }};
}
