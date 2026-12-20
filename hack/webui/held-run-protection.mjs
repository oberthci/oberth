import assert from 'node:assert/strict';
import {step} from './cdp.mjs';
import {waitForWebPage} from './web-protection-fixture.mjs';
import {runDurationProtection} from './run-detail-protection.mjs';

export async function runViews(client) {
 await runDurationProtection(client);
 step('held run reasons and disjoint Held and Running counts');
 const repo = 'origin/team/api', reason = 'test failed: exit 2';
 const injection = await client.cdp('Page.addScriptToEvaluateOnNewDocument', {source: `{
  const native = window.fetch, repo = ${JSON.stringify(repo)};
  const active = {id: 'live-example', repo, ref: 'refs/heads/main', status: 'running', created_at: '2026-11-16T14:00:00Z'};
  const held = {...active, id: 'held-example', ref: 'refs/heads/topic', held: true, display_reason: ${JSON.stringify(reason)}};
  window.fetch = (path, options) => {
   const url = new URL(path, location.href);
   if (url.pathname === '/api/runs') {
    const view = url.searchParams.get('view');
    const runs = view === 'held' ? [held] : view === 'running' ? [active] : [held, active];
    return Promise.resolve(Response.json({runs, total: runs.length}));
   }
   if (url.pathname === '/api/runs/counts' && url.searchParams.has('by_repo')) {
    const page = {running: 2, total: 2, repositories: [{repo, counts: {running: 2}}]};
    if (!url.searchParams.has('since')) page.views = {held: [{repo, counts: {running: 1}}]};
    return Promise.resolve(Response.json(page));
   }
   return native(path, options);
  };
 }`});
 const state = view => waitForWebPage(client, 'run view ' + view, `document.querySelector('.tab[aria-current=page]')
  ?.textContent.startsWith('${view}') && !screen.reading`);
 const click = view => client.evaluate(`Array.from(document.querySelectorAll('.tab')).find(tab => tab.textContent.startsWith('${view}')).click()`);
 const count = view => client.evaluate(`Array.from(document.querySelectorAll('.tab')).find(tab => tab.textContent.startsWith('${view}')).querySelector('.cnt').textContent`);
 const rows = () => client.evaluate(`Array.from(document.querySelectorAll('.runs-table a.row'), row => row.dataset.key)`);
 try {
  await client.loaded('/runs?q=is:all', '.runs-table a.row');
  await state('All runs');
  assert.deepEqual(await rows(), ['held-example', 'live-example']);
  assert.equal(await count('Held for a fix'), '1');
  assert.equal(await count('Running'), '1', 'Running count included the held run');
  const message = await client.evaluate(`document.querySelector('.runs-table [data-key=held-example] .cell:last-child').textContent`);
  assert.ok(message.includes(reason), 'held row dropped the server reason: ' + message);
  await click('Held for a fix');
  await state('Held for a fix');
  assert.deepEqual(await rows(), ['held-example']);
  await click('Running');
  await state('Running');
  assert.deepEqual(await rows(), ['live-example']);
  return {held: 1, running: 1};
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier: injection.identifier});
 }
}
