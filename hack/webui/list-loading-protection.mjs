import assert from 'node:assert/strict';
import {step} from './cdp.mjs';
import {deliverWebEvent, observeWebPage, waitForWebPage} from './web-protection-fixture.mjs';

const settled = '!screen.filterPending && !screen.reading';
const issueRows = `Array.from(document.querySelectorAll('.issues-table a.row'), row => row.dataset.key)`;
const runRows = `Array.from(document.querySelectorAll('.runs-table a.row'), row => row.dataset.key)`;
const activityRows = `Array.from(document.querySelectorAll('.issue-event'), row => row.textContent)`;
const change = text => `{
 const field = document.querySelector('#q');
 field.value = ${text};
 field.dispatchEvent(new Event('input', {bubbles: true}));
}`;

async function typingReadBudget(client, kind) {
 step('ten letters make one ' + kind + ' load');
 await client.loaded('/' + kind, '#q');
 await waitForWebPage(client, 'initial ' + kind + ' read', settled);
 const mark = client.requests.length;
 const text = 'abcdefghij';
 // Advance the filter timer in separate 40 ms steps without relying on host scheduling.
 await client.evaluate(`(async () => {
  const set = window.setTimeout, clear = window.clearTimeout;
  let now = 0, id = 0, capture = false;
  const timers = new Map();
  window.setTimeout = (task, delay, ...args) => {
   if (!capture || delay === 300) return set(task, delay, ...args);
   timers.set(--id, {task, at: now + delay});
   return id;
  };
  window.clearTimeout = key => key < 0 ? timers.delete(key) : clear(key);
  const advance = async elapsed => {
   now += elapsed;
   for (const [key, timer] of timers) if (timer.at <= now) {
    timers.delete(key);
    timer.task();
    await screen.reading;
   }
  };
  try {
   for (let i = 1; i <= 10; i++) {
    capture = true;
    ${change(`'${text}'.slice(0, i)`)}
    capture = false;
    await advance(40);
   }
   await advance(1000);
  } finally { window.setTimeout = set; window.clearTimeout = clear; }
 })()`);
 await waitForWebPage(client, kind + ' typing settles', settled);
 const dataReads = start => client.requests.slice(start).filter(request => request.path === '/api/' + kind || kind === 'runs' && request.path === '/api/runs/counts');
 const reads = dataReads(mark), budget = 1;
 const page = reads.find(request => request.path === '/api/' + kind);
 assert.ok(page && reads.length === budget, kind + ' ten letters made ' + reads.length + ' reads');
 assert.equal(new URL(page.url).searchParams.get('query'), text);
 const afterTyping = client.requests.length;
 await deliverWebEvent(client, kind === 'runs' ? 'run.finished' : 'issue.updated');
 assert.equal(dataReads(afterTyping).length, budget, kind + ' event must keep the list read budget');
}

export async function listLoadingProtection(client) {
 const injection = await observeWebPage(client);
 try {
  await typingReadBudget(client, 'issues');
  await issueListState(client);
  await typingReadBudget(client, 'runs');
  await obsoleteRunRead(client);
  await runReadInvalidatedByEvent(client);
  await runFilterPaintsDuringEvents(client);
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier: injection.identifier});
 }
}

async function obsoleteRunRead(client) {
 step('a late Runs answer cannot replace a newer query');
 await client.loaded('/runs', '.runs-table a.row');
 await waitForWebPage(client, 'initial run rows', settled);
 await client.evaluate(`{
  const native = window.fetch;
  window.fetch = (path, options) => {
   const url = new URL(path, location.href), query = url.searchParams.get('query');
   if (url.pathname !== '/api/runs' || !['older', 'newer'].includes(query)) return native(path, options);
   const answer = new Response(JSON.stringify({total: 1, runs: [{
    id: 'run-' + query, repo: 'origin/team/api', ref: 'refs/heads/main', status: 'passed'
   }]}));
   if (query === 'newer') return Promise.resolve(answer);
   return new Promise(resolve => {
    window.staleRunRead = screen.reading;
    window.releaseRunRead = () => resolve(answer);
   });
  };
 }`);
 await client.evaluate(change('"older"'));
 await waitForWebPage(client, 'old Runs answer is held', '!!window.releaseRunRead');
 await client.evaluate(change('"newer"'));
 await waitForWebPage(client, 'newer Runs query rendered', `${settled} && ${runRows}[0] === 'run-newer'`);
 await client.evaluate('releaseRunRead(); staleRunRead');
 assert.deepEqual(await client.evaluate(runRows), ['run-newer'], 'late run response replaced the newer query');
}

async function runReadInvalidatedByEvent(client) {
 step('a Runs answer that predates a live event cannot paint');
 await client.loaded('/runs', '.runs-table a.row');
 await waitForWebPage(client, 'initial run rows and live subscription', `${settled} && !!webEvents.send`);
 await client.evaluate(`{
  const native = window.fetch;
  const paints = window.runPaints = [];
  const observer = new MutationObserver(() => paints.push(${runRows}[0]));
  observer.observe(document.querySelector('.runs-table'), {subtree: true, childList: true});
  window.fetch = (path, options) => {
   if (new URL(path, location.href).pathname !== '/api/runs') return native(path, options);
   const answer = id => new Response(JSON.stringify({total: 1, runs: [{
    id, repo: 'origin/team/api', ref: 'refs/heads/main', status: 'passed'
   }]}));
   if (window.releaseEventRunRead) return Promise.resolve(answer('run-current'));
   return new Promise(resolve => { window.releaseEventRunRead = () => resolve(answer('run-stale')); });
  };
  void refresh(screen);
 }`);
 await waitForWebPage(client, 'Runs read held before the event', '!!window.releaseEventRunRead');
 const cursor = await client.evaluate('webEvents.emit("run.finished")');
 await waitForWebPage(client, 'event marks the in-flight Runs read dirty', `screen.cursor === ${cursor} && screen.dirty`);
 await client.evaluate('releaseEventRunRead(); screen.reading');
 await waitForWebPage(client, 'the new Runs snapshot paints', `${settled} && ${runRows}[0] === 'run-current'`);
 assert.ok(!(await client.evaluate('runPaints')).includes('run-stale'), 'a Runs snapshot made obsolete by a live event painted');
}

async function runFilterPaintsDuringEvents(client) {
 step('a new Runs filter appears during continuous events');
 await client.loaded('/runs', '.runs-table a.row');
 await waitForWebPage(client, 'initial run rows and live subscription', `${settled} && !!webEvents.send`);
 await client.evaluate(`{
  const native = window.fetch;
  window.eventRunReads = [];
  window.fetch = (path, options) => {
   const url = new URL(path,location.href);
   if (url.pathname !== '/api/runs' || url.searchParams.get('query') !== 'new-filter') return native(path, options);
   return new Promise(resolve => {
    const id = 'filtered-' + eventRunReads.length;
    eventRunReads.push(() => resolve(new Response(JSON.stringify({total:1,runs:[{
     id, repo:'origin/team/api', ref:'refs/heads/main', status:'passed'
    }],counts:{views:{all:1},repositories:{}},suggestions:{}}))));
   });
  };
 }`);
 await client.evaluate(change('"new-filter"'));
 for (let index = 0; index < 2; index++) {
  await waitForWebPage(client, 'filtered read in flight', `eventRunReads.length === ${index + 1} && !!webEvents.send`);
  const cursor = await client.evaluate('webEvents.emit("run.finished")');
  await waitForWebPage(client, 'event invalidates filtered read', `screen.cursor === ${cursor} && screen.dirty`);
  await client.evaluate(`eventRunReads[${index}]()`);
  if (index === 0) {
   await waitForWebPage(client, 'first invalidated result was skipped', 'eventRunReads.length === 2');
   assert.ok(!(await client.evaluate(runRows)).includes('filtered-0'));
  }
 }
 await waitForWebPage(client, 'second invalidated result paints the new filter', `${runRows}[0] === 'filtered-1'`);
 await client.evaluate('eventRunReads[2]?.()');
}

async function issueListState(client) {
 const read = expression => client.evaluate(expression);
 const wait = (label, condition = settled) => waitForWebPage(client, label, condition);
 const input = text => read(change(JSON.stringify(text)));
 const rows = () => read(issueRows);
 const initial = 'is:open pri:medium';

 step('late and failed issue reads preserve the latest filter');
 await client.loaded('/issues?q=' + encodeURIComponent(initial), '.issues-table a.row');
 await wait('initial issue rows');
 const first = await rows();
 await read(`{
  const native = window.fetch;
  window.listFailure = '';
  window.failedListReads = [];
  window.fetch = async (path, options) => {
   const url = new URL(path, location.href);
   if (url.pathname !== '/api/issues') return native(path, options);
   if (listFailure) failedListReads.push(listFailure);
   if (listFailure === 'offline') throw new TypeError('fixture connection lost');
   if (listFailure === 'refused') return new Response(JSON.stringify({reason: 'List refresh refused', remedy: 'Try again.'}), {status: 409});
   if (url.searchParams.get('query') !== 'forge push' || window.staleIssueRead) return native(path, options);
   const answer = await native(path, {...options, signal: undefined});
   return new Promise(resolve => {
    window.staleIssueRead = screen.reading;
    window.releaseIssueRead = () => resolve(answer);
   });
  };
 }`);
 await input(initial + ' forge push');
 await wait('old response waits for release', '!!window.releaseIssueRead');
 const current = initial + ' flaky';
 await input(current);
 await wait('newer query rendered');
 const newer = await rows();
 assert.ok(newer.length > 0 && newer.length < first.length, 'newer query must change the issue rows');
 assert.equal(await read(`Array.from(document.querySelectorAll('.issues-table a.row')).every(row => /flaky/i.test(row.title))`), true);
 await read('releaseIssueRead(); staleIssueRead');
 assert.deepEqual(await rows(), newer, 'late issue response replaced the newer query');

 for (const failure of ['offline', 'refused']) {
  await read(`listFailure = ${JSON.stringify(failure)}`);
  try { await deliverWebEvent(client, 'issue.updated'); }
  finally { await read(`listFailure = ''`); }
  assert.equal(await read('failedListReads.at(-1)'), failure, 'live issue refresh never read the list');
  assert.deepEqual(await rows(), newer, failure + ' refresh cleared the issue rows');
  assert.equal(await read('document.querySelector("#q").value'), current);
 }
 assert.match(await read('notice.textContent'), /List refresh refused/);

 step('history restores filter text and paging retains it');
 await read('history.back()');
 await wait('Back restores the previous filter', `document.querySelector('#q').value === ${JSON.stringify(initial + ' forge push')} && ${settled}`);
 assert.notDeepEqual(await rows(), newer);
 await read('history.forward()');
 await wait('Forward restores the newer filter', `document.querySelector('#q').value === ${JSON.stringify(current)} && ${settled}`);
 assert.deepEqual(await rows(), newer);
 await input(initial);
 await wait('unfiltered issues return');
 await read(`document.querySelector('.issues-table .list-pages [data-key=before]').click()`);
 await wait('second issue page');
 const second = await rows();
 assert.ok(second.length && second.every(id => !first.includes(id)), 'paging must advance to different issue rows');
 assert.equal(await read('document.querySelector("#q").value'), initial, 'paging discarded the filter text');
 assert.equal(await read('new URL(location.href).searchParams.get("q")'), initial);
}

export async function issueActivityProtection(client) {
 step('Issue Activity keeps rows after a refused refresh');
 await client.loaded('/issues/42?tab=activity', '.issue-event');
 await client.evaluate('screen.reading');
 const before = await client.evaluate(activityRows);
 assert.ok(before.length > 1, 'issue fixture must contain activity');
 await client.evaluate(`(async () => {
  const native = window.fetch;
  window.fetch = (path, options) => new URL(path, location.href).pathname === '/api/issues/42'
   ? Promise.resolve(new Response(JSON.stringify({reason: 'Activity refresh refused', remedy: 'Try again.'}), {status: 409}))
   : native(path, options);
  try { await refresh(screen); } finally { window.fetch = native; }
 })()`);
 assert.match(await client.evaluate('notice.textContent'), /Activity refresh refused/);
 assert.deepEqual(await client.evaluate(activityRows), before, 'refused refresh cleared Activity');
}
