import {uiSource} from '../test-support/ui-source.mjs';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import {test} from 'node:test';

const app = await uiSource('app.js'), page = await uiSource('page-read.js'), issue = await uiSource('issues.js');
const slice = (source, start, end) => source.slice(source.indexOf(start), source.indexOf(end));

function clock() {
 let elapsed = 0, wall = Date.parse('2026-11-16T23:59:40Z');
 const reads = [], box = {
  document: {hidden: false}, performance: {now: () => elapsed},
  Date: class extends Date {static now() {return wall;}},
  refresh: (_view, _spaced, _reuse, read) => read ? read() : reads.push('page'),
 };
 vm.createContext(box);
 vm.runInContext(slice(page, 'function setPageExpiry(', 'function refresh('), box);
 vm.runInContext(slice(issue, 'function issueLeaseCountdown(', 'function holder('), box);
 const view = {controller: new AbortController()};
 const step = (ms, hidden = false) => {
  elapsed += ms; wall += ms; box.document.hidden = hidden;
  return box.refreshExpired(view);
 };
 return {box, reads, view, step, wall: ms => {wall += ms;}};
}

test('server-relative claim reads survive wall-clock skew and arm again from a renewal answer', async () => {
 for (const skew of [-3600000, 3600000]) {
  const {box, view, reads, step, wall} = clock();
  const issue = {lock: {expires_at: '2026-11-17T00:00:20Z', seconds_left: 40}};
  wall(skew);
  assert.equal(box.issueHolderLive(issue, box.Date.now()), true);
  box.setPageExpiry(view, 'issue', box.issueLeaseEnd(issue));
  await step(30000);
  assert.deepEqual(reads, []);
  await step(30000);
  assert.deepEqual(reads, ['page']);
  box.setPageExpiry(view, 'issue', box.issueLeaseEnd({lock: {...issue.lock, seconds_left: 61}}));
  await step(60000);
  assert.deepEqual(reads, ['page']);
  await step(30000);
  assert.deepEqual(reads, ['page', 'page']);
  await step(3600000);
  assert.deepEqual(reads, ['page', 'page']);
 }
});

test('hidden deadlines wait for visibility and a run-backed claim stays quiet for an hour', async () => {
 const {box, view, reads, step} = clock();
 const issue = {lock: {run_live: true, expires_at: '2026-11-16T23:59:00Z'}};
 assert.equal(box.issueHolderLive(issue, box.Date.now()), true);
 box.setPageExpiry(view, 'issue', box.issueLeaseEnd(issue));
 assert.equal(box.issueLeaseEnd({lock: {...issue.lock, seconds_left: 20}}), undefined);
 for (let i = 0; i < 120; i++) await step(30000);
 assert.deepEqual(reads, []);
 box.setPageExpiry(view, 'agents', box.performance.now() + 1000, () => reads.push('agents'));
 await step(30000, true);
 assert.deepEqual(reads, []);
 await step(0);
 await step(30000);
 assert.deepEqual(reads, ['agents']);
});

test('local midnight follows calendar days across a daylight-saving change', () => {
 const previous = process.env.TZ;
 process.env.TZ = 'Europe/Amsterdam';
 try {
  const {box} = clock();
  vm.runInContext(slice(app, 'function nextLocalMidnight(', 'function refreshTimes('), box);
  const localStart = Date.parse('2026-03-29T00:00:00+01:00');
  assert.equal(box.nextLocalMidnight(localStart), 23 * 3600000);
 } finally {
  if (previous === undefined) delete process.env.TZ;
  else process.env.TZ = previous;
 }
});
