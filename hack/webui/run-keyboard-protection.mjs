import assert from 'node:assert/strict';
import {step} from './cdp.mjs';
import {deliverWebEvent, observeWebPage, pressWebKey} from './web-protection-fixture.mjs';

export async function runKeyboardProtection(client) {
 step('live run list refresh retains row focus and j/k position');
 const injection = await observeWebPage(client);
 try {
  await client.loaded('/runs?q=is:all', '.runs-table a.row');
  const keys = await client.evaluate(`Array.from(document.querySelectorAll('.runs-table a.row'), row => row.dataset.key)`);
  assert.ok(keys.length >= 3, 'run fixture must have three navigable rows');
  await client.evaluate(`document.querySelectorAll('.runs-table a.row')[1].focus()`);
  const mark = client.requests.length;
  await deliverWebEvent(client, 'run.updated');
  assert.ok(client.requests.slice(mark).some(request => request.path === '/api/runs'), 'the run list did not refresh');
  const focus = () => client.evaluate('document.activeElement.dataset.key');
  assert.equal(await focus(), keys[1], 'live refresh lost the focused row');
  await pressWebKey(client, 'j', 'KeyJ');
  assert.equal(await focus(), keys[2], 'j did not continue from the focused row');
  await pressWebKey(client, 'k', 'KeyK');
  assert.equal(await focus(), keys[1], 'k did not return to the focused row');
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument', {identifier: injection.identifier});
 }
}
