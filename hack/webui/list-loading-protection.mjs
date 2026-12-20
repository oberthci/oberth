import assert from 'node:assert/strict';
import {step} from './cdp.mjs';
import {deliverWebEvent, observeWebPage, waitForWebPage} from './web-protection-fixture.mjs';

const settled = '!screen.filterPending && !screen.reading';
const issueRows = `Array.from(document.querySelectorAll('.issues-table a.row'), row => row.dataset.key)`;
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
 await client.evaluate(`for (let i = 1; i <= 10; i++) ${change(`'${text}'.slice(0, i)`)}`);
 await waitForWebPage(client, kind + ' typing settles', settled);
 const reads = client.requests.slice(mark).filter(request => request.path === '/api/' + kind || kind === 'runs' && request.path === '/api/runs/counts');
 const page = reads.find(request => request.path === '/api/' + kind);
 // One load of Runs is the rows, all counts and the counts since midnight.
 assert.ok(page && reads.length <= (kind === 'runs' ? 3 : 2), kind + ' ten letters made ' + reads.length + ' reads');
 assert.equal(new URL(page.url).searchParams.get('query'), text);
}

export async function listLoadingProtection(client) {
 const injection = await observeWebPage(client);
 try {
  await typingReadBudget(client, 'issues');
  await issueListState(client);
  await typingReadBudget(client, 'runs');
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier: injection.identifier});
 }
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
