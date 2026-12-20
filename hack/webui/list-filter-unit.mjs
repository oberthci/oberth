import {uiSource} from '../test-support/ui-source.mjs';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const h = (tag, attrs = {}, ...children) => ({
 tag, attrs, style: {}, children: children.flat(Infinity).filter(x => x != null && x !== false)
});
const render = value => value == null ? '' : typeof value === 'object' ? value.children.map(render).join('') : String(value);
const within = (value, css) => value.attrs?.class === css ? value : value.children?.map(child => within(child, css)).find(Boolean);
const box = vm.createContext({h, URL, URLSearchParams, Date, shortIssueRepo:name=>name.split('/').at(-1),
 issueListTitle:issue=>issue.short_title || issue.title, time:value=>value, span:(ms)=>ms/60_000+'m', refName:ref=>ref.replace(/^refs\/heads\//,''),
 upstreamOf:repo=>repo.split('/')[0], visibleRepo:()=>true});
for (const name of ['list-filter.js','issue-views.js','run-views.js','lists.js']) vm.runInContext(await uiSource(name),box);
vm.runInContext('Object.assign(globalThis,{issueNumber,issueRunURL})',box);
const parsed = (kind, raw) => box.readListQuery(kind, raw);
const request = (kind, raw, paging, scope) => new URL(box.listRequest(kind, parsed(kind, raw), paging, scope), 'http://example.test').searchParams;

test('one query parses the prototype aliases, free words and literal punctuation', () => {
 for (const [alias,view] of [['progress','in-progress'],['inprogress','in-progress'],['working','in-progress'],['wip','in-progress']]) {
  assert.equal(parsed('issues','is:'+alias).view,view);
 }
 const query = parsed('issues','IS:IDLE priority:HIGH,LOW ms:#7 label:"Ready & safe" agent:Builder repo:api #21 fix xyz:wat');
 assert.deepEqual(Array.from(query.values('milestone')),['7']);
 assert.deepEqual(Array.from(query.values('label')),['ready & safe']);
 assert.deepEqual(Array.from(query.text),['#21','fix','xyz:wat']);
 assert.equal(query.view,'idle');
 assert.equal(parsed('runs','is:failed').view,'failed-today');
 assert.equal(parsed('runs','is:passed').view,'passed-today');
});

test('controls edit one qualifier and keep unrelated query text', () => {
 const q = 'is:idle priority:low milestone:#7 fix label:stable ';
 assert.equal(box.changeQualifier(q,'pri',['high,medium']),'is:idle pri:high,medium milestone:#7 fix label:stable ');
 assert.equal(box.changeQualifier(q,'milestone',[]),'is:idle priority:low fix label:stable ');
 assert.equal(box.changeQualifier(q,'label',['ready & safe'],true),'is:idle priority:low milestone:#7 fix label:stable label:"ready & safe" ');
 assert.equal(box.resetQuery('issues',q),'is:idle pri:high,medium ');
 const branch = new URL(box.issueRunURL('origin/team/api','refs/tags/Spring 1'),'http://example.test');
 assert.equal(branch.pathname,'/runs');
 assert.deepEqual([...branch.searchParams],[['q','repo:origin/team/api branch:"refs/tags/Spring 1"']]);
});

test('issue requests send repeated IDs and labels with independent cursors and upstream intersection', () => {
 const q = request('issues','is:backlog pri:none milestone:#7 ms:8 milestone:none label:one label:two milestones:closed agent:Builder repo:api upstream:origin #21 fix',
  {before:'123',milestone_after:'19'},['mirror','origin']);
 assert.deepEqual(q.getAll('milestones'),['7','8']);
 assert.deepEqual(q.getAll('label'),['one','two']);
 assert.equal(q.get('view'),'backlog');
 assert.equal(q.get('priority'),'none');
 assert.equal(q.get('repo'),'api');
 assert.equal(q.get('agent'),'builder');
 assert.equal(q.get('unassigned'),'true');
 assert.equal(q.get('query'),'#21 fix');
 assert.equal(q.get('before'),'123');
 assert.equal(q.get('milestone_after'),'19');
 assert.equal(q.get('workspace'),'true');
 assert.equal(q.get('milestone_limit'),'20');
 assert.equal(q.get('milestone_state'),'closed');
 assert.equal(q.get('upstreams'),'origin');
 assert.equal(request('issues','is:idle upstream:missing',{},['origin']).get('upstreams'),'');
});

test('run requests send a repeatable repo and today starts at the caller local midnight', () => {
 const q = request('runs','is:failed repo:api repo:origin/team/web branch:fix/ agent:builder quick', {after:'cursor'});
 assert.deepEqual(q.getAll('repo'),['api','origin/team/web']);
 assert.equal(q.get('view'),'failed-today');
 assert.equal(q.get('branch'),'fix/');
 assert.equal(q.get('agent'),'builder');
 assert.equal(q.get('query'),'quick');
 assert.equal(q.get('after'),'cursor');
 assert.equal(q.get('since'),box.localMidnight());
 assert.equal(new Date(q.get('since')).getHours(),0);
});

test('repositories filter, order and count the full catalog, and the request never pages it', () => {
 const catalog = {repositories:[
  {repo:'mirror/team/y',display_reason:'missing default'},
  {repo:'origin/team/api'},
  {repo:'mirror/team/a',display_reason:'missing default'},
 ]};
 const all = box.repositoryView(catalog,parsed('repos','is:all'));
 assert.deepEqual(Array.from(all.repositories,item=>item.repo),['mirror/team/a','mirror/team/y','origin/team/api']);
 const scoped = box.repositoryView(catalog,parsed('repos','is:attention upstream:mirror missing default'));
 assert.equal(scoped.counts.views.all,2);
 assert.equal(scoped.counts.views.healthy,0);
 assert.equal(scoped.total,2);
 assert.deepEqual([...request('repos','archived:yes is:healthy text')],[['recent_runs','true'],['archived','include']]);
});

test('issue columns retain exact widths, name priority and disclose title text', () => {
 const state = view => ({query:parsed('issues','is:'+view),page:{milestones:[{id:7,title:'Plan'}]}});
 const widths = view => Array.from(box.issueColumns(state(view)),([label,width])=>[label,width]);
 assert.deepEqual(widths('open'),[['#','78px'],['Issue','minmax(0,1fr)'],['Repo','64px'],['State','112px'],['Agent','190px'],['Updated','76px']]);
 assert.equal(widths('in-progress')[4][1],'150px');
 assert.deepEqual(widths('idle').slice(-2),[['Worked','64px'],['Idle for','72px']]);
 assert.equal(widths('closed').at(-2)[0],'Closed by');
 const issue = {id:21,title:'Full title',short_title:'<p>Widget & fix</p>',priority:'high',milestones:[7],labels:['checks']};
 assert.equal(render(box.issueNumber(issue)),'#21');
 assert.equal(within(box.issueNumber(issue),'pri').attrs['aria-label'],'High priority');
 assert.equal(render(within(box.issueListCell(issue,state('open')),'ell ttl')),issue.short_title);
 assert.equal(within(box.issueListCell(issue,state('open')),'chip ms').attrs.title,'Milestone: Plan');
});

test('lease bar is based on the wire expiry and full length', () => {
 const now = new Date();
 const issue = {lease_expires_at:new Date(+now+60_000).toISOString(),lease_seconds:120};
 const cell = box.leaseCell(issue);
 assert.ok(render(cell).endsWith(' left'));
 assert.equal(within(cell,'lbar').children[0].style.width,'50%');
});

test('history and list badge preserve the neutral treatment of a qualified pass', () => {
 box.notEvidence = reason => reason === 'credential withheld';
 box.plainReason = String;
 const patched = box.runListBadge({status:'passed',patched:true});
 assert.equal(patched.attrs.title,'Patched and resumed: passed, but not evidence');
 assert.equal(patched.attrs.class,'badge t-muted');
 const history = box.recentRuns([{status:'passed',display_reason:'credential withheld'},{status:'passed'}]);
 assert.deepEqual(Array.from(history.children,bar=>bar.attrs.class),['hist-other','hist-pass']);
 assert.equal(history.attrs['aria-label'],'Last 2 runs: 1 passed, 0 failed, 1 other');
});
