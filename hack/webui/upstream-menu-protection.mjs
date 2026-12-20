import assert from 'node:assert/strict';
import {step} from './cdp.mjs';
import {pressWebKey, waitForWebPage} from './web-protection-fixture.mjs';

const options = '#upstream-options';
const toggle = '#upstream-toggle';
const rows = '.issues-table a.row';
const issuesURL = '/issues?q=is:open';

export async function upstreamMenuProtection(client) {
 const read = expression => client.evaluate(expression);
 const menu = `document.querySelector('${options}')`;
 const button = `document.querySelector('${toggle}')`;
 const choices = `${menu}.querySelectorAll('input')`;
 const select = name => read(`${menu}.querySelector('[data-key="${name}"]').click(); screen.reading`);
 const documentScript = source => client.cdp('Page.addScriptToEvaluateOnNewDocument', {source});
 const removeScript = injection => client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier: injection.identifier});
 const issueKeys = () => read(`Array.from(document.querySelectorAll('${rows}'), row => Number(row.dataset.key))`);
 const scope = mark => client.requests.slice(mark).filter(request => request.path === '/api/issues' &&
  new URL(request.url).searchParams.has('view')).map(request => new URL(request.url).searchParams.get('upstreams'));

 step('None keeps only global issues and Escape restores picker focus');
 await client.loaded(issuesURL, rows);
 await waitForWebPage(client, 'upstream picker loaded', `${choices}.length === 3 && !screen.reading`);
 assert.ok((await issueKeys()).some(id => id % 5 !== 4), 'unfiltered example must include upstream issues');
 await read(`${button}.click(); ${menu}.querySelector('input').focus()`);
 await pressWebKey(client, 'Escape');
 assert.equal(await read(`${menu}.hidden && document.activeElement === ${button} && ${button}.getAttribute('aria-expanded') === 'false'`),
  true, 'Escape did not close the picker and return focus');
 await read(`${button}.click()`);
 let mark = client.requests.length;
 await select('None');
 const global = await issueKeys();
 assert.ok(global.length > 0 && global.every(id => id % 5 === 4), 'None must leave only example installation-wide issues');
 assert.ok(scope(mark).length > 0 && scope(mark).every(value => value === ''), 'None must send an empty upstream selection');
 await select('All');

 step('Runs with no effective upstream do not request rows');
 await client.loaded('/runs', '.runs-table a.row');
 await waitForWebPage(client, 'run picker loaded', `${choices}.length === 3 && !screen.reading`);
 const runScope = async start => ({
  ...await read(`({rows: document.querySelectorAll('.runs-table a.row').length,
   empty: document.querySelector('.runs-table .empty')?.textContent,
   counts: Array.from(document.querySelectorAll('.tabs .cnt'), node => node.textContent)})`),
  requests: client.requests.slice(start).filter(request => request.path === '/api/runs').length,
 });
 await read(`${button}.click()`);
 mark = client.requests.length;
 await select('None');
 const none = await runScope(mark);
 await select('origin');
 assert.ok((await runScope(client.requests.length)).rows > 0, 'origin must show an example run');
 mark = client.requests.length;
 await read(`const runFilter = document.querySelector('#q'); runFilter.value = 'is:all upstream:mirror';
  runFilter.dispatchEvent(new Event('input', {bubbles:true}));`);
 await waitForWebPage(client, 'disjoint upstream filter settled', '!screen.filterPending && !screen.reading');
 const disjoint = await runScope(mark);
 await select('All');
 const emptyRuns = {rows: 0, empty: 'No runs match these filters.', counts: ['0','0','0','0','0'], requests: 0};
 assert.deepEqual({none, disjoint}, {none: emptyRuns, disjoint: emptyRuns});

 step('the upstream picker works when local storage is blocked');
 const blocked = await documentScript(`{
  const native = window.fetch, original = {};
  for (const name of ['getItem', 'setItem', 'removeItem']) {
   original[name] = Storage.prototype[name];
   Storage.prototype[name] = function (...args) {
    if (this === localStorage) throw new DOMException('storage blocked', 'SecurityError');
    return original[name].apply(this, args);
   };
  }
  window.fetch = (path, options = {}) => native(path, {...options,
   headers: {...options.headers, Authorization: ${JSON.stringify('Bearer ' + client.token)}}});
 }`);
 try {
  await client.loaded(issuesURL, rows);
  await waitForWebPage(client, 'picker works without storage', `${choices}.length === 3 && !screen.reading`);
  await read(`${button}.click()`);
  await select('None');
  assert.deepEqual(await issueKeys(), global, 'blocked storage prevented an in-page selection');
 } finally {
  await removeScript(blocked);
 }

 step('counts and paging stay inside the selection, with more than 32 upstreams');
 const names = ['empty', 'mirror', 'origin', ...Array.from({length: 30}, (_, i) => 'source-' + String(i).padStart(2, '0'))];
 const wide = await documentScript(`{
  const native = window.fetch, names = ${JSON.stringify(names)};
  window.upstreamReads = [];
  const issues = Array.from({length: 60}, (_, index) => {
   const upstream = index < 3 ? 'mirror' : index < 5 ? '' : 'origin';
   return {id: 300 - index, title: 'Queue fixture ' + index, kind: 'manual', state: 'open', view: 'backlog', priority: 'medium',
    upstream, repo: upstream ? upstream + '/team/project' : '', created_at: '2026-11-16T14:00:00Z', updated_at: '2026-11-16T14:00:00Z'};
  });
  window.fetch = async (path, options) => {
   const url = new URL(path, location.href), query = url.searchParams;
   if (url.pathname === '/api/repos' && query.has('names_only')) {
    const catalog = await (await native(path, options)).json();
    return Response.json({...catalog, upstreams: names.map(name => ({name}))});
   }
   if (url.pathname !== '/api/issues' || !query.has('view')) return native(path, options);
   const chosen = query.get('upstreams');
   upstreamReads.push(chosen);
   if (chosen?.split(',').length > 32) return Response.json({reason: 'Too many upstreams', remedy: 'Choose fewer.'}, {status: 400});
   const selected = issues.filter(issue => !issue.upstream || chosen === null || chosen.split(',').includes(issue.upstream));
   const before = Number(query.get('before')), limit = Number(query.get('limit'));
   const offset = before ? selected.findIndex(issue => issue.id < before) : 0;
   const page = selected.slice(offset, offset + limit);
   const counts = {open: selected.length, backlog: selected.length, medium: selected.length, closed: 0};
   return Response.json({issues: page, counts, total: selected.length, offset,
    next_before: offset + page.length < selected.length ? page.at(-1).id : 0, next_after: offset ? page[0].id : 0,
    ...(query.has('workspace') ? {workspace: {milestones: [], counts, unassigned: counts, total: 0}} : {})});
  };
 }`);
 const count = () => read(`document.querySelector('.tab[aria-current=page] .cnt').textContent`);
 try {
  await client.loaded(issuesURL, rows);
  await waitForWebPage(client, '33 discovered upstreams', `${choices}.length === 33 && !screen.reading`);
  assert.equal(await count(), '60');
  assert.ok(await read('upstreamReads.length > 0 && upstreamReads.every(value => value === null)'), 'All must omit the upstream parameter');
  await read(`${button}.click()`);
  await select('None');
  assert.deepEqual(await issueKeys(), [297, 296]);
  await select('origin');
  assert.equal(await count(), '57', 'Open count escaped the selection');
  const first = await issueKeys();
  assert.equal(first.length, 50);
  await read(`document.querySelector('.issues-table .list-pages [data-key=before]').click(); screen.reading`);
  const second = await issueKeys();
  assert.deepEqual([...first, ...second].sort((a, b) => b - a), Array.from({length: 57}, (_, i) => 297 - i),
   'issue pages contain missing, duplicate or unselected rows');
  assert.equal(await count(), '57');
  for (const name of names.filter(name => name !== 'origin')) await select(name);
  assert.equal(await count(), '60', 'checking all 33 upstreams did not restore the full count');
  assert.equal(await read('upstreamReads.at(-1)'), null, 'checking all 33 upstreams must omit the upstream parameter');
  assert.ok(await read(`upstreamReads.every(value => value === null || value.split(',').length <= 32)`), 'a request exceeded the server upstream limit');
 } finally {
  await removeScript(wide);
  await read(`localStorage.removeItem('oberth.upstreams')`);
 }
 return 'upstream scope, counts, paging and focus';
}
