import {readFile} from 'node:fs/promises';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const source = name => readFile(new URL('../../internal/api/ui/' + name, import.meta.url), 'utf8');
const sources = await Promise.all(['app.js', 'issue-data.js', 'issues.js', 'milestones.js'].map(source));
function element(tag, attrs = {}) {
 return {tag, attrs, style: {}, children: [], setAttribute(key, value) {this.attrs[key] = value;},
  addEventListener() {}, append(...nodes) {this.children.push(...nodes);}, replaceChildren(...nodes) {this.children = nodes;},
  get textContent() {return this.children.map(node => typeof node === 'object' ? node.textContent : String(node)).join('');}};
}
const find = (node, predicate) => [node, ...(node.children || []).filter(child => typeof child === 'object').flatMap(child => find(child, predicate))].filter(predicate);
const hasClass = name => node => (node.attrs?.class || '').split(' ').includes(name);
async function screen(search = '', {open = 0, closed = 2, state = 'open'} = {}) {
 const milestone = {id: 7, title: 'Release <ready>', state, ...(state === 'open' ? {counts: {open, closed}} : {})},
  child = {id: 8, title: 'Child', state: 'open', milestone: 7, counts: {open: 1, closed: 0}};
 const reads = [], box = {URLSearchParams, main: element('main'), document: {createElement: element},
  location: {search}, upstreamURL: path => path, fullTime: value => value, get: async () => ({}),
  params: values => new URLSearchParams(Object.entries(values).filter(([, value]) => value != null && value !== '')).toString(),
  replace: (node, children) => node.replaceChildren(...children), button: text => element('button'),
  empty: () => element('div', {class: 'empty'}), hasViewFilters: () => true, copy: {},
  history: {replaceState(_state, _title, url) {box.location.search = new URL(url, 'http://example.test').search;}}};
 vm.createContext(box);
 vm.runInContext(sources[0].slice(sources[0].indexOf('function h('), sources[0].indexOf('\nfunction detail(')), box);
 for (const text of sources.slice(1)) vm.runInContext(text, box);
 box.readIssuePage = async choice => {
  reads.push({...choice});
  const issues = Array.from({length: choice.state === 'closed' ? closed : open}, (_, i) => box.workspaceIssue({id: 20 + i, title: 'Delivered', state: choice.state || 'open', milestone: i ? 8 : 7, updated_at: '2026-11-16T20:20:00Z'}));
  return {issues, milestones: [milestone, child, {id: 9, title: 'Next', state: 'open', counts: {open: 1, closed: 0}}], counts: {open, closed}, allCounts: {open, closed}, unassigned: {}, total: issues.length, offset: 0};
 };
 const view = {controller: new AbortController()};
 box.issuesScreen(view); await view.read();
 return {box, reads, nodes: predicate => find(box.main, predicate)};
}

test('1 finished milestone selects closed issues and clears incompatible chips/cursors', async () => {
 for (const [search, state] of [['?milestone=7', 'open'], ['?milestone=7', 'closed'], ['?milestone=7&work_status=active&stale=true&before=30&query=Delivered&label=ready&repo=origin/team/api&upstreams=origin', 'open']]) {
  const {box, reads, nodes} = await screen(search, {state});
  assert.equal(nodes(hasClass('chip')).find(node => node.attrs['aria-current'] === 'true').textContent, 'closed 2');
  assert.equal(nodes(node => node.tag === 'a' && node.attrs['data-key']).length, 2);
  const query = new URLSearchParams(box.location.search);
  assert.equal(query.get('state'), 'closed');
  for (const key of ['work_status', 'stale', 'before', 'after']) assert.equal(query.has(key), false);
  for (const [key, value] of new URLSearchParams(search)) if (['milestone', 'query', 'label', 'repo', 'upstreams'].includes(key)) assert.equal(query.get(key), value);
  assert.equal(reads.length, 2);
 }
 // An open, empty, unassigned or broad view must retain its filter and make one read.
 for (const [search, counts] of [['?milestone=7', {open: 1}], ['?milestone=7', {closed: 0}], ['', {}], ['?unassigned=true', {}], ['?kind=milestone&state=closed', {}], ['?milestone=7&state=closed', {}]]) {
  const {box, reads} = await screen(search, counts);
  assert.equal(box.location.search, search);
  assert.equal(reads.length, 1);
 }
});
test('2 selected milestone supplies the title; special views keep Issues', async () => {
 for (const [search, title] of [['?milestone=7&state=closed', 'Release <ready>'], ['', 'Issues'], ['?unassigned=true', 'Issues'], ['?kind=milestone&state=closed', 'Issues']]) {
  const {nodes} = await screen(search);
  assert.equal(nodes(node => node.tag === 'h1')[0].textContent, title);
 }
});
test('3 selected milestone omits group headers while broader views keep them', async () => {
 assert.equal((await screen('?milestone=7&state=closed')).nodes(hasClass('issue-group')).length, 0);
 for (const search of ['', '?unassigned=true', '?kind=milestone&state=closed']) assert.ok((await screen(search, {open: 2})).nodes(hasClass('issue-group')).length);
});
test('4 milestones heading has no redundant CLOSED column', async () => {
 const {nodes} = await screen();
 assert.equal(find(nodes(hasClass('milestones'))[0], hasClass('head'))[0].textContent, 'MILESTONES');
});
test('5 special filters precede named milestones in sidebar and picker', async () => {
 const {nodes} = await screen();
 const rows = nodes(hasClass('milestone-row')), options = nodes(node => node.tag === 'option');
 assert.deepEqual(rows.slice(0, 3).map(row => row.children[0].textContent), ['All open issues', 'No milestone', 'Closed milestones']);
 assert.deepEqual(options.slice(0, 3).map(row => row.textContent), ['All open issues', 'No milestone', 'Closed milestones']);
 assert.ok(rows.slice(0, 3).every(hasClass('milestone-filter')));
 assert.ok(rows.slice(3).every(row => !hasClass('milestone-filter')(row)));
 // The existing URL helper still resets paging and keeps unrelated scope.
 const url = new URL(rows[2].attrs.href, 'http://example.test');
 assert.equal(url.searchParams.get('kind'), 'milestone'); assert.equal(url.searchParams.get('state'), 'closed');
});
test('6 finished milestones leave named choices only after their existing state closes', async () => {
 for (const state of ['open', 'closed']) {
  const {nodes} = await screen('?milestone=7&state=closed', {state});
  assert.equal(nodes(hasClass('milestone-row')).some(row => row.children[0].textContent === 'Release <ready>'), state === 'open');
  assert.equal(nodes(node => node.tag === 'option' && node.attrs.selected === '')[0]?.textContent, 'Release <ready>');
 }
});
test('7 picker selection and closed option scope stay accurate in every view', async () => {
 for (const [search, title] of [['', 'All open issues'], ['?unassigned=true', 'No milestone'], ['?kind=milestone&state=closed', 'Closed milestones'], ['?milestone=8', '  › Child'], ['?milestone=7&state=closed', 'Release <ready>']]) {
  const {nodes} = await screen(search, {state:'closed',open:1});
  const options = nodes(node => node.tag === 'option'), selected = options.filter(node => node.attrs.selected === '');
  assert.equal(selected.length, 1);
  assert.equal(selected[0].textContent, title);
  assert.equal(options.some(node => node.textContent === 'Release <ready>'), search.includes('milestone=7'));
 }
});
test('8 closed parent selection preserves open sidebar ordering and released picker ordering', async () => {
 const {nodes} = await screen('?milestone=7&state=closed', {state:'closed'});
 assert.deepEqual(nodes(hasClass('milestone-row')).slice(3).map(row => row.children[0].textContent), ['Child', 'Next']);
 assert.deepEqual(nodes(node => node.tag === 'option').slice(3).map(row => row.textContent), ['Next', 'Release <ready>', '  › Child']);
});
