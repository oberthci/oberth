import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import {test} from 'node:test';

// Node and the production browser Date both use this non-UTC viewer zone.
process.env.TZ = 'Europe/Amsterdam';
const source = await readFile(new URL('../../internal/api/ui/app.js', import.meta.url), 'utf8');
const now = Date.parse('2026-11-16T20:22:00Z');
class ViewerDate extends Date {static now() {return now;}}
const nodes = [], timers = [];
const h = (tag, attrs = {}, ...children) => ({tag, attrs, children: children.flat().filter(x => x != null), dataset: {},
 append(...nodes) {this.children.push(...nodes.flat().filter(x => x != null));},
 get textContent() {return this.children.map(node => typeof node === 'object' ? node.textContent : node).join('');},
 set textContent(value) {this.children = [value];},
 get dateTime() {return this.attrs.datetime;}, set title(value) {this.attrs.title = value;}});
const box = {Date: ViewerDate, h, document: {querySelectorAll: selector => nodes.filter(node => selector === 'time[datetime]' ? node.tag === 'time' : selector === '[data-start]' ? node.dataset.start : false)},
 setInterval: (fn, ms) => timers.push({fn, ms})};
vm.createContext(box);
vm.runInContext(source.slice(source.indexOf('function time('), source.indexOf('function refName(')), box);
// Load the actual display timer as well; its fake callback never waits on wall time.
const timer = source.match(/^setInterval\([^\n]+/m);
vm.runInContext(timer[0], box);
test('relative age boundaries floor, clamp future skew, and switch to local dates at 30 days', () => {
 for (const [ms, expected] of [[-60000,'just now'],[0,'just now'],[999,'just now'],[1000,'just now'],[59000,'just now'],[59999,'just now'],
  [60000,'1m ago'],[59*60000,'59m ago'],[3599999,'59m ago'],[3600000,'1h 0m ago'],[7500000,'2h 5m ago'],[86399999,'23h 59m ago'],
  [86400000,'1d ago'],[29*86400000,'29d ago'],[30*86400000-1,'29d ago'],[30*86400000,'2026-10-17'],[365*86400000,'2025-11-16']]) {
  const node = box.time(new Date(now - ms).toISOString(), {}, now);
  assert.equal(node.textContent, expected, String(ms));
 }
 assert.equal(box.relativeAge('2026-10-17T23:30:00Z', Date.parse('2026-11-16T23:30:00Z')), '2026-10-18');
 assert.equal(box.time(null), null);
 assert.equal(box.time(''), null);
});
test('hover is the viewer local instant and offset, including DST and input offsets', () => {
 for (const [at, expected] of [['2026-11-16T20:22:00Z', /Nov 16 2026 21:22:00 GMT\+0100/],
  ['2026-07-16T20:22:00Z', /Jul 16 2026 22:22:00 GMT\+0200/],
  ['2026-11-16T15:22:00-05:00', /Nov 16 2026 21:22:00 GMT\+0100/]]) {
  const node = box.time(at, {class: 'at'}, now);
  assert.equal(node.tag, 'time'); assert.equal(node.attrs.class, 'at'); assert.equal(node.dateTime, at);
  assert.match(node.attrs.title, expected);
  assert.equal(node.attrs.title, new Date(at).toString());
 }
 for (const [zone, expected] of [['America/New_York', /15:22:00 GMT-0500/], ['Asia/Kathmandu', /02:07:00 GMT\+0545/]]) {
  try {process.env.TZ = zone; assert.match(box.time('2026-11-16T20:22:00Z').attrs.title, expected);}
  finally {process.env.TZ = 'Europe/Amsterdam';}
 }
});
test('one 30s tick updates connected ages and durations without fetching or replacing rows', () => {
 assert.equal(timers.length, 1); assert.equal(timers[0].ms, 30000);
 const at = new Date(now - 59000).toISOString(), stamp = box.time(at, {}, now);
 const elapsed = h('span'); elapsed.dataset = {start: at};
 nodes.push(stamp, elapsed);
 const originalNow = ViewerDate.now;
 try {ViewerDate.now = () => now + 60000; timers[0].fn();} finally {ViewerDate.now = originalNow;}
 assert.equal(stamp.textContent, '1m ago'); assert.equal(elapsed.textContent, '1m 59s');
});

// Exercise the real call sites so an accidental string concatenation cannot hide a time node.
Object.assign(box, {params: () => '', refName: value => value, state: () => h('span'), notEvidence: () => false,
 action: () => h('button'), copy: {abandon: ['Release?']}, logUsage: () => null});
for (const name of ['issues.js', 'issue-views.js', 'run.js', 'run-views.js', 'lists.js']) {
 vm.runInContext(await readFile(new URL('../../internal/api/ui/' + name, import.meta.url), 'utf8'), box);
}
const timestamps = node => !node || typeof node !== 'object' ? [] :
 [ ...(node.tag === 'time' ? [node] : []), ...(node.children || []).flatMap(timestamps) ];
test('run, queued, repository, hold, issue and activity renderers share timestamp nodes', async t => {
 const at = '2026-11-16T18:17:00Z';
 const run = {id: 'example-run', repo: 'origin/team/api', ref: 'main', created_at: at, started_at: at, finished_at: '2026-11-16T18:17:48Z', status: 'passed'};
 const issue = {updated_at: at, created_at: at, imported: true, source_closed_at: at, history: [{at}],
  activityRows: [{at, kind: 'hold', what: 'Waiting for a fix', calls: null}]};
 const scenes = [ ['run list', box.when(run), 1], ['Runs When', box.runWhen(run), 1],
  ['queued', box.runWhen({...run, started_at: null}), 1], ['run facts', h('div', {}, ...box.runFacts(run)), 1],
  ['run detail', box.runDetail(run), 4], ['repository', box.repoRow({repo: run.repo, latest_run: run, recent_runs: []}), 1],
  ['hold list', box.runActions({controller: {signal: {}}}, run, [], [{step: 'build', held_since: at, remaining_ms: 10000}]), 1],
  ['issue list', box.touched(issue, now), 1], ['stale issue', box.touched({...issue, stale: true}, now), 1],
  ['stuck issue', box.issueViewRow({...issue, id: 1}, '', now, 'stuck'), 1],
  ['activity', h('div', {}, ...box.issueActivity(issue)), 1], ['imported source', box.importedSource(issue), 3] ];
 for (const [name, node, count] of scenes) await t.test(name, () => {
  const stamps = timestamps(node);
  assert.equal(stamps.length, count, name);
  assert.ok(stamps.every(t => /ago$/.test(t.textContent) && /GMT\+0100/.test(t.attrs.title)), name);
  assert.ok(!node.textContent.includes('[object Object]'), name + ' concatenated a node');
 });
 await t.test('recent-run bar hover', () => {
  const bar = box.recentRuns([run]).children[0];
  assert.equal(bar.attrs.title, 'passed · main · ' + new Date(at).toString());
 });
 assert.equal(box.runFacts({...run, started_at: null})[3].children[1].textContent, 'not started');
 assert.equal(timestamps(box.runActions({controller: {signal: {}}}, run, [], [{availability_unknown: true}])).length, 0);
 const locked = box.lockLine({lock: {owner: 'worker', expires_at: '2026-11-16T20:25:00Z'}}, now);
 assert.equal(locked.textContent, 'worker · 3m left');
 assert.match(locked.attrs.title, /21:25:00 GMT\+0100/);
 assert.equal(box.duration('2026-11-16T20:20:00Z', '2026-11-16T20:20:48Z'), '48s');
});
