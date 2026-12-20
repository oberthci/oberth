import {uiSource} from '../test-support/ui-source.mjs';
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
 setAttribute(key, value) {this.attrs[key] = value;},
 append(...nodes) {this.children.push(...nodes.flat().filter(x => x != null));},
 get textContent() {return this.children.map(node => typeof node === 'object' ? node.textContent : node).join('');},
 set textContent(value) {this.children = [value];},
 get dateTime() {return this.attrs.datetime;}, set title(value) {this.attrs.title = value;}});
const box = {Date: ViewerDate, h, performance: {now: () => 0}, screen: undefined, refreshExpired: () => {}, document: {querySelectorAll: selector => nodes.filter(node => selector === 'time[datetime]' ? node.tag === 'time' : selector === '[data-start]' ? node.dataset.start : selector === '.recent[data-at]' ? node.dataset.at : false)},
 setTimeout: (fn, ms) => {const timer = {fn, ms}; timers.push(timer); return timer;},
 clearTimeout: timer => {const index = timers.indexOf(timer); if (index >= 0) timers.splice(index, 1);}};
box.fitStepClocks=()=>{};box.statusGlossary={};box.statusInfo = () => null;box.tabGlossary = () => null;
vm.createContext(box);
vm.runInContext(source.slice(source.indexOf('function pager('),source.indexOf('function params(')),box);
vm.runInContext(source.slice(source.indexOf('function time('), source.indexOf('function refName(')), box);
// Load the actual display timer as well; its fake callback never waits on wall time.
vm.runInContext(source.match(/^armPageClock\(\);$/m)[0], box);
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
Object.assign(box, {window: {}, number: String, workChip: value => h('span', {}, value), agentCell: value => h('span', {}, value?.name), params: () => '', refName: value => value, state: () => h('span'), notEvidence: () => false,
 action: () => h('button'), copy: {abandon: ['Release?']}, logUsage: () => null});
for (const name of ['list-filter.js', 'issues.js', 'issue-views.js', 'run.js', 'run-views.js', 'lists.js', 'status.js', 'issue-data.js']) {
 vm.runInContext(await uiSource(name), box);
}
box.agentCell = value => h('span', {}, value?.name);
box.vendorGlyph = () => h('svg', {});
const timestamps = node => !node || typeof node !== 'object' ? [] :
 [ ...(node.tag === 'time' ? [node] : []), ...(node.children || []).flatMap(timestamps) ];
const descendants = node => !node || typeof node !== 'object' ? [] : [node, ...(node.children || []).flatMap(descendants)];
// Resolve the row's explicit accessible-name references, including key disclosures.
const accessibleName = row => {
 const all = descendants(row);
 const name = node => node.attrs?.['aria-label'] || (node.children || []).map(child => typeof child === 'object' ? name(child) : child).join('');
 return (row.attrs['aria-labelledby'] ? row.attrs['aria-labelledby'].split(' ').map(id => {
  const matches = all.filter(node => node.attrs.id === id);
  assert.equal(matches.length, 1, 'each name reference resolves to one cell');
  return name(matches[0]);
 }).join(' ') : name(row)).replace(/\s+/g, ' ').trim();
};
test('fix-resume details share four refreshing, viewer-local timestamps and optional unknowns', () => {
 const stats = {since: '2026-11-15T20:22:00Z', until: '2026-11-16T20:22:00Z',
  covered_through: '2026-11-16T20:20:00Z', refusals_since: '2026-11-16T19:22:00Z', covered_sequence: 42, totals: {window_run_count: 1, run_count: 1}};
 const content = h('div', {}, box.holdStatsRows(stats)), stamps = timestamps(content);
 assert.equal(stamps.length, 4, 'since, until, covered_through and refusals_since use time nodes');
 assert.deepEqual(stamps.map(node => node.dateTime), [stats.since, stats.until, stats.covered_through, stats.refusals_since]);
 assert.deepEqual(stamps.map(node => node.textContent), ['1d ago', 'just now', '2m ago', '1h 0m ago']);
 assert.ok(stamps.every(node => /GMT\+0100/.test(node.attrs.title)));
 assert.ok(!content.textContent.includes('[object Object]'));
 nodes.push(...stamps);
 const originalNow = ViewerDate.now;
 try {ViewerDate.now = () => now + 60000; timers[0].fn();} finally {ViewerDate.now = originalNow;}
 assert.equal(stamps[1].textContent, '1m ago');
 const unknown = h('div', {}, box.holdStatsRows({...stats, covered_through: null, refusals_since: null}));
 assert.equal(timestamps(unknown).length, 2);
 assert.ok(unknown.textContent.includes('Covered through unknown; sequence 42'));
 assert.ok(unknown.textContent.includes('Refusal reasons recorded since unknown.'));
});
test('MCP activity has one browser-computed age after a shared 30s tick', () => {
 const wire = {lock: {owner: 'builder', host: 'host', vendor: 'other'}, activity: [
  {time: '2026-11-16T20:21:20Z', kind: 'mcp', summary: 'last call 40s ago', calls: 8, status: 'online', actor: 'builder'},
  {time: '2026-11-16T20:20:00Z', kind: 'hold', summary: 'Waiting for a fix', status: 'held', actor: 'builder', run_id: 'run-1'}]};
 const issue = box.workspaceIssue(wire), content = h('div', {}, box.issueActivity(issue,new URLSearchParams()));
 const stamps = timestamps(content), activity = descendants(content).filter(node => node.attrs.class === 'activity-name');
 assert.equal(stamps[0].textContent, 'just now');
 assert.equal(activity[0].textContent, 'last call · 8 calls');
 assert.equal(activity[0].attrs.title, 'last call');
 assert.equal(activity[1].textContent, 'Waiting for a fix');
 assert.ok(content.textContent.includes('8 callsonline'));
 assert.ok(descendants(content).find(node => node.attrs.class === 'row issue-event').attrs.title.endsWith(' · builder'));
 assert.equal(issue.activityRows[1].href, '/runs/run-1');
 assert.equal(issue.assignment.online, true);
 assert.equal(wire.activity[0].summary, 'last call 40s ago', 'wire data stays unchanged');
 nodes.push(...stamps);
 const originalNow = ViewerDate.now;
 try {ViewerDate.now = () => now + 30000; timers[0].fn();} finally {ViewerDate.now = originalNow;}
 assert.equal(stamps[0].textContent, '1m ago');
 assert.ok(!content.textContent.includes('40s ago'));
 assert.equal((content.textContent.match(/ago/g) || []).length, 2, 'one age per activity row');
 assert.equal(stamps[0].dateTime, wire.activity[0].time);
});
