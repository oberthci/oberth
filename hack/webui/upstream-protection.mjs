import assert from 'node:assert/strict';
import {deadline,step} from './cdp.mjs';

export async function hiddenUpstreamDetails(client) {
 step('hidden upstream direct links');
 const holdCalls = mark => client.requests.slice(mark).filter(request =>
  request.path === '/mcp' && JSON.parse(request.body || '{}').params?.name === 'run_hold_list');
 // Establish that these example records exist and are visible with Origin selected.
 await client.loaded('/runs/33333333', '.steps a.row');
 assert.ok(holdCalls(0).some(request => JSON.parse(request.body).params.arguments.id === '33333333'));
 await client.loaded('/issues/42', '.issue-body');
 const issueBody = await client.evaluate('document.querySelector(".issue-body").textContent');
 assert.ok(issueBody.trim());

 await client.loaded('/repos', '.repos-table a.row');
 await deadline('Origin is available in the picker', () => client.evaluate(`new Promise(resolve => {
  const ready = () => document.querySelector('#upstream-options input[data-key=origin]') ? resolve() : requestAnimationFrame(ready);
  ready();
 })`));
 await client.evaluate(`document.querySelector('#upstream-toggle').click();
  document.querySelector('#upstream-options input[data-key=origin]').click(); screen.reading`);
 const mark = client.requests.length;
 try {
  await client.loaded('/runs/33333333', '.run-head .empty');
  await client.evaluate('screen.reading');
  assert.equal(holdCalls(mark).length, 0, 'hidden run requested hold details');
  assert.equal(await client.evaluate(`document.querySelector('.steps a.row, .loghead, .terminal, .run-head button') !== null`),
   false, 'hidden run rendered steps, logs or action buttons');
  await client.loaded('/issues/42', '.issue .empty');
  assert.equal(await client.evaluate(`document.querySelector('.issue h1, .issue-body') !== null || main.textContent.includes(${JSON.stringify(issueBody)})`),
   false, 'hidden issue rendered its title or body');
 } finally {
  await client.evaluate(`localStorage.removeItem('oberth.upstreams')`);
 }
 return 'hidden upstream direct links';
}
