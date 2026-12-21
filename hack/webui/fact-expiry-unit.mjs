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
 const move = ms => {elapsed += ms; wall += ms;};
 const step = (ms, hidden = false) => {
  move(ms); box.document.hidden = hidden;
  return box.refreshExpired(view);
 };
 return {box, reads, view, move, step, wall: ms => {wall += ms;}};
}

function scheduledClock() {
 const {box, reads, view, move} = clock(), ticks = [];
 const now = box.performance.now;
 let timer;
 box.screen = view;
 box.location = {pathname: '/status', search: '', hash: ''};
 box.document.querySelectorAll = () => [];
 box.setTimeout = (run, delay) => {
  assert.equal(timer, undefined, 'the page clock replaces its previous timer');
  timer = {at: now() + delay, run};
  return timer;
 };
 box.clearTimeout = id => {if (timer === id) timer = undefined;};
 const refreshExpired = box.refreshExpired;
 box.refreshExpired = current => {ticks.push(now()); return refreshExpired(current);};
 box.fitStepClocks = () => {};
 vm.runInContext(slice(app, 'function refreshCountdowns(', 'function refName('), box);
 vm.runInContext(slice(app, 'function updateReloadLinks(', 'function waitRetry('), box);
 const advance = async end => {
  while (timer && timer.at <= end) {
   const next = timer;
   timer = undefined;
   move(next.at - now());
   await next.run();
  }
  move(end - now());
 };
 box.armPageClock();
 const publish = async () => {box.updateReloadLinks();};
 return {box, reads, view, ticks, advance, publish, wake: () => timer?.at};
}

test('one page timer wakes for the earliest expiry and falls back to thirty seconds', async () => {
 const {box, view, reads, ticks, advance, publish, wake} = scheduledClock();
 const deadline = 1_400.5;
 box.setPageExpiry(view, 'issue', 2_500, () => reads.push('issue'));
 await publish();
 assert.equal(wake(), 2_500);
 box.setPageExpiry(view, 'agents', deadline, () => {
  reads.push('agents');
  box.setPageExpiry(view, 'agents', 4_000, () => reads.push('renewed'));
 });
 await publish();
 assert.equal(wake(), 1_401);
 await advance(deadline - 1);
 assert.deepEqual(reads, []);
 await advance(deadline + 999);
 assert.deepEqual(reads, ['agents']);
 assert.equal(wake(), 2_500);
 await advance(4_000);
 assert.deepEqual(reads, ['agents', 'issue', 'renewed']);
 assert.equal(wake(), 34_000);
 await advance(20_000);
 await publish();
 assert.equal(wake(), 34_000, 'page reads do not delay the display tick');
 await advance(34_000);
 assert.deepEqual(ticks, [1_401, 2_500, 4_000, 34_000]);
 assert.deepEqual(reads, ['agents', 'issue', 'renewed']);
});

test('an overdue fact waits for the active read and navigation drops the old deadline', async () => {
 const {box, view, reads, advance, publish, wake} = scheduledClock();
 let finish;
 const reading = view.reading = new Promise(resolve => {finish = resolve;});
 box.setPageExpiry(view, 'agents', 500, () => reads.push('agents'));
 await publish();
 await advance(800);
 assert.deepEqual(reads, []);
 assert.equal(wake(), 30_000);
 view.reading = undefined;
 finish();
 await reading;
 assert.equal(wake(), 800);
 await advance(800);
 assert.deepEqual(reads, ['agents']);
 box.setPageExpiry(view, 'agents', 1_100, () => reads.push('old page'));
 await publish();
 view.controller.abort();
 box.screen = {controller: new AbortController()};
 await publish();
 assert.equal(wake(), 30_800);
 await advance(1_100);
 assert.deepEqual(reads, ['agents']);
});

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

test('the page clock schedules the next tick when a paint throws', async () => {
 const {box, ticks, advance, wake} = scheduledClock();
 const failed = new Error('one failed paint');
 box.fitStepClocks = () => { throw failed; };
 await assert.rejects(advance(30_000), error => error === failed);
 assert.equal(wake(), 60_000);
 box.fitStepClocks = () => {};
 await advance(60_000);
 assert.deepEqual(ticks, [60_000]);
});
