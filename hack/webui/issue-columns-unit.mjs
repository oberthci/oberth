import {uiSource} from '../test-support/ui-source.mjs';
import vm from 'node:vm';
import assert from 'node:assert/strict';

// Run the production element helper and issue renderers, including empty cells.
function element(tag, attrs = {}) {
 return {style:{setProperty(){}},tag, attrs, children: [],hasChildNodes(){return this.children.length>0;},remove(){},insertBefore(node,before){this.children.splice(this.children.indexOf(before),0,node);}, contains(){return false;},querySelector(){return null;},setAttribute(key, value) {this.attrs[key] = value;},
  addEventListener() {}, append(...nodes) {this.children.push(...nodes);},
  replaceChildren(...nodes) {this.children = nodes;},
  get dataset(){return {key:this.attrs["data-key"]};},get textContent() {return this.children.map(node => typeof node === 'object' ? node.textContent : String(node)).join('');}};
}
const glyph = {cloneNode: () => ({...element('svg'), querySelector: () => ({setAttribute() {}})})};
const box = {URLSearchParams, upstreamURL: path => path, document: {createElement: element,
 querySelector: () => ({content: {firstElementChild: glyph}})}, main: element('main'),
 fullTime: value => value, location: {search: '?view=all'}, history:{replaceState() {}}, params: () => '', get: async () => ({}),
 replace: (node, children) => node.replaceChildren(...children), paintMilestones() {}};
box.statusGlossary={};box.statusInfo=()=>null;box.tabGlossary=()=>null;box.listFilterBar=(_view,tabs)=>tabs;vm.createContext(box);
const source=uiSource;
const app = await source('app.js');
vm.runInContext(app.slice(app.indexOf('function h('), app.indexOf('\nfunction detail(')), box);
vm.runInContext(app.slice(app.indexOf('function time('), app.indexOf('function fullTimes(')), box);
vm.runInContext(app.slice(app.indexOf('function pager('),app.indexOf('function params(')),box);
 for (const name of ['issue-data.js', 'issue-views.js', 'issues.js', 'milestones.js']) vm.runInContext(await source(name), box);
box.paintMilestones = () => {};
const issues = [];
for (const repo of ['', 'github/team/widget']) for (const assigned of [false, true]) for (const account of ['', 'dev*@ex*.com']) {
 const issue = box.workspaceIssue({id: issues.length + 1, title: 'Task', repo, upstream: 'github',
  state: 'open', view: 'backlog', updated_at: '2026-11-16T20:20:00Z',
  ...(assigned ? {lock: {agent:'agent-b',host: 'builder', vendor: 'chatgpt', account,expires_at:'2026-11-16T20:25:00Z'}} : {})});
 const row = box.issueRow(issue, '', Date.parse('2026-11-16T20:22:00Z'));
 assert.equal(row.children.length, 6, 'one cell per column');
 assert.deepEqual(row.children.map(cell => cell.textContent), ['#' + issue.id, 'Task', repo ? 'widget' : '—', 'Backlog', assigned ? 'agent-b@builder · 3m left' : '—', '2m ago']);
 assert.equal(row.children[2].attrs.title, repo || '—');
 assert.equal(row.children[2].children.length, 1, 'repo has no upstream prefix or new tags');
 issues.push(issue);
}
box.readIssuePage = async q => ({issues: q.stale ? [] : issues, counts: {}, milestones: [], total: q.stale ? 0 : issues.length, offset: 0});
const view = {controller: new AbortController()};
box.issuesScreen(view); await view.read();
const find = (node, name) => node.attrs?.class === name ? node : node.children?.map(child => typeof child === 'object' ? find(child, name) : null).find(Boolean);
const table = find(box.main, 'issues'), header = table.children[0];
assert.deepEqual(header.children.map(cell => cell.textContent), ['#', 'Issue', 'Repo', 'Status', 'Agent', 'Last activity']);
assert.ok(header.children.every(cell => cell.attrs.class.split(' ')[0] === 'column-heading'), 'uniform header class');
for (const row of table.children.filter(node => node.tag === 'a')) assert.equal(row.children.length, header.children.length);
// Shared helpers retain the detail/activity behavior and upstream fallback.
assert.equal(box.holder({},0).textContent, '—');
assert.equal(box.holder({lock:{host:'builder',vendor:'chatgpt',account:'dev*',expires_at:'2026-11-16T20:25:00Z'}},Date.parse('2026-11-16T20:22:00Z')).textContent,'builder · 3m left');
for (const [repo, upstream, expected] of [['', 'github', 'github'], ['', '', 'global'], ['github/team/widget', 'github', 'github/team/widget']]) {
 const issue = box.workspaceIssue({repo, upstream});
 box.visibleIssue=()=>true;box.document.createDocumentFragment=()=>element('fragment');box.readWorkspaceIssue=async()=>issue;
 const detail={controller:{signal:{aborted:false}}};box.issueScreen(detail,1);await detail.read();
 assert.ok(JSON.stringify(box.main).includes(expected));
}
console.log('Issue column assertions passed: eight repo/Agent combinations, six columns, uniform headers, detail fallback.');
// A historical release accepted by an explicit link names its version in both places.
box.refName = ref => ref.replace("refs/heads/", "");
const shipped = box.workspaceIssue({repo:'origin/team/repo',branch:'refs/heads/topic',state:'closed',delivery:'released',released_in:'refs/tags/v1.2.3',activity:[{kind:'delivery',summary:'Released; issue closed',status:'released',actor:'system',release_tag:'refs/tags/v1.2.3'}]});
box.readWorkspaceIssue=async()=>shipped;const shippedView={controller:{signal:{aborted:false}}};box.issueScreen(shippedView,1);await shippedView.read();
assert.ok(JSON.stringify(box.main).includes('released v1.2.3'));
assert.equal(shipped.activityRows[0].what,'Released; issue closed · v1.2.3');
assert.equal(shipped.released_in,'refs/tags/v1.2.3','wire release ref stays canonical');
assert.equal(shipped.activity[0].release_tag,'refs/tags/v1.2.3','wire activity ref stays canonical');
for(const delivery of ['merged','none','unknown',undefined]){
 const issue=box.workspaceIssue({delivery,released_in:'refs/tags/v1.2.3'});
 assert.equal(issue.code.delivery,delivery==='merged'?'merged':null,'version requires observed release');
}
assert.equal(box.workspaceIssue({delivery:'released'}).code.delivery,'released');
// Detail milestone progress comes from the issue read's server summary, in the same view counts as the list.
{
 box.document.createDocumentFragment=()=>element('fragment');box.visibleIssue=()=>true;
 const reads=[];
 box.readWorkspaceIssue=async()=>box.workspaceIssue({id:71,title:'Detail progress',kind:'manual',state:'open',view:'backlog',repo:'origin/team/api',milestone:7,milestone_summary:{id:7,title:'Release',counts:{views:{closed:2,backlog:3}}},updated_at:'2026-11-16T20:20:00Z'});
 box.readIssuePage=async q=>{reads.push(q);throw Error('detail must not read the workspace');};
 const detail={controller:{signal:{aborted:false}}};box.issueScreen(detail,71);await detail.read();
 assert.equal(reads.length,0,'detail makes no workspace read');
 assert.ok(JSON.stringify(box.main).includes('2/5'),'detail milestone progress uses the server views');
}

// Delivery events carry an activity result, separate from the issue's derived view.
assert.equal(box.workChip('released').textContent,'Merged');

const sharedRow=box.issueRow({id:42,title:'Shared task',milestones:[7,8],priority:'medium',state:'open',status:'backlog'},'',0);
const memberships=sharedRow.children[1].children.find(n=>n.attrs?.class==='issue-milestones');
assert.equal(memberships.textContent,'#7 · #8');assert.equal(memberships.attrs.title,'Milestones: #7, #8');assert.match(sharedRow.attrs.title,/Milestones: #7, #8/);
