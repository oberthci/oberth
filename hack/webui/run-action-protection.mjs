import assert from 'node:assert/strict';
import {step} from './cdp.mjs';
import {observeWebPage, waitForWebPage} from './web-protection-fixture.mjs';

export async function runActionProtection(client) {
 const calls = mark => client.requests.slice(mark).filter(request => request.path === '/mcp')
  .map(request => JSON.parse(request.body).params)
  .filter(call => ['promote', 'run_rerun'].includes(call.name));
 const click = label => client.evaluate(`Array.from(document.querySelectorAll('.run-head button'))
  .find(button => button.textContent.trim() === ${JSON.stringify(label)}).click()`);
 const refreshRun = async id => {
  const mark = client.requests.length;
  await waitForWebPage(client, 'run event subscription', '!!webEvents.send && !screen.reading');
  const cursor = await client.evaluate(`webEvents.emit('run.updated')`);
  await waitForWebPage(client, 'live run refresh', `screen.cursor === ${cursor} && !!webEvents.send && !screen.reading`);
  assert.ok(client.requests.slice(mark).some(request => request.path === '/api/runs/' + id), 'event did not refresh the run');
 };
 const injection = await observeWebPage(client);
 try {
  step('Promote uses the full tested commit across live refresh');
  await client.loaded('/runs/77777777', '.steps a.row');
  let mark = client.requests.length;
  await click('Promote');
  await waitForWebPage(client, 'Promote receipt', `notice.textContent.includes('Request accepted.') && !screen.reading`);
  await refreshRun('77777777');
  assert.deepEqual(calls(mark).map(call => [call.name, call.arguments.sha]), [
   ['promote', '1234567890abcdef1234567890abcdef12345678'],
  ], 'Promote must send the full tested commit once');

  step('Rerun opens the receipt run once across live refresh');
  await client.loaded('/runs/22222222', '.steps a.row');
  const historyLength = await client.evaluate('history.length');
  mark = client.requests.length;
  await click('Rerun');
  await waitForWebPage(client, 'Rerun destination', `location.pathname === '/runs/55555555' && !!document.querySelector('.run-identity') && !screen.reading`);
  await refreshRun('55555555');
  assert.equal(await client.evaluate('history.length'), historyLength + 1, 'Rerun must open one history entry');
  assert.deepEqual(calls(mark).map(call => [call.name, call.arguments.id]), [['run_rerun', '22222222'.repeat(4)]],
   'Rerun must send one request for the original run');
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier: injection.identifier});
 }
}
