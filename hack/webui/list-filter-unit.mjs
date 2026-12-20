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
 issueListTitle:issue=>issue.short_title || issue.title, time:value=>value, span:(ms)=>ms/60_000+'m',
 upstreamOf:repo=>repo.split('/')[0], upstreamSelection:null, upstreamListLimit:32});
vm.runInContext((await uiSource('app.js')).match(/^function refName.*$/m)[0],box);
for (const name of ['list-filter.js','issue-data.js','issue-views.js','run-views.js','lists.js']) vm.runInContext(await uiSource(name),box);
vm.runInContext('Object.assign(globalThis,{issueNumber,issueRunURL})',box);
const parsed = (kind, raw) => box.readListQuery(kind, raw);
const params = path => new URL(path, 'http://example.test').searchParams;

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
 const run = parsed('runs','repo:origin/Team/API branch:Feature/X');
 assert.deepEqual(Array.from(run.values('repo')),['origin/Team/API']);
 assert.deepEqual(Array.from(run.values('branch')),['Feature/X']);
});

test('issue qualifier values match regardless of case', () => {
 const issues = [{id:1, view:'in-progress', priority:'high', repo:'origin/Team/Widget', labels:['ready'], agent:'Builder', host:'Node', milestones:[]}];
 const read = raw => box.issueBrowserPage({issues}, parsed('issues',raw), {}, new Map(), {});
 const lower = read('repo:widget milestone:none label:ready agent:builder@node');
 const upper = read('REPO:WIDGET MILESTONE:NONE LABEL:READY AGENT:BUILDER@NODE');
 assert.equal(lower.total,1);
 assert.equal(upper.total,1);
 assert.equal(read('repo:ORIGIN/team/WIDGET').total,1);
});

test('Runs uses canonical repository names and folds agent words as text', async () => {
 const requests = [];
 box.get = async path => {
  requests.push(new URL(path,'http://example.test'));
  return path.startsWith('/api/runs?') ? {runs:[],total:0} : {};
 };
 const catalog = async () => ['origin/Team/Widget','mirror/team/Widget','origin/team/Gadget'];
 const read = raw => box.readRunsList(parsed('runs',raw),{},null,new AbortController().signal,catalog);
 await read('repo:WIDGET agent:Builder');
 assert.equal(requests.length,3);
 assert.deepEqual(requests.find(url => url.pathname === '/api/runs').searchParams.getAll('repos'),['origin/Team/Widget','mirror/team/Widget']);
 assert.ok(requests.every(url => url.searchParams.get('query') === 'builder'));
});

test('Repositories name words, repo qualifiers and upstreams match regardless of case', () => {
 const catalog = {repositories:[{repo:'origin/Team/Widget',display_reason:'Missing default'},{repo:'mirror/team/Gadget'}]};
 const read = raw => box.repositoryView(catalog,parsed('repos',raw));
 for (const raw of ['WIDGET MISSING','REPO:WIDGET UPSTREAM:ORIGIN','repo:ORIGIN/team/WIDGET']) {
  assert.deepEqual(Array.from(read(raw).repositories,item=>item.repo),['origin/Team/Widget']);
 }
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
 assert.equal(box.refName('refs/tags/Spring 1'),'tag Spring 1');
 assert.equal(box.branchPattern(parsed('runs',branch.searchParams.get('q')).values('branch')[0]),'refs/tags/Spring 1');
});

test('an unfinished quote is preserved when a control changes the query', () => {
 const query = 'is:open label:"ready \\"still typing';
 assert.deepEqual(Array.from(parsed('issues',query).text),[]);
 assert.equal(box.changeQualifier(query,'is',['idle']),'is:idle label:"ready \\"still typing');
 assert.equal(box.changeQualifier(query,'milestone',['#7']),'is:open milestone:#7 label:"ready \\"still typing');
 assert.equal(box.changeQualifier('is:open label:"rea  ','is',['idle']),'is:idle label:"rea  ');
});

test('closed issue reads use current priority, label, repo, milestone and cursor fields', async () => {
 let request;
 box.get = async path => { request = params(path); return {issues:[], counts:{}}; };
 const query = parsed('issues','is:closed pri:medium milestone:#7 ms:8 milestone:none label:one LABEL:TWO agent:Builder repo:api #21 fix');
 const filters = box.closedIssueFilters({upstreams:'origin',query:query.text.join(' ')},query);
 const page = await box.readClosedIssues(filters,{workspace:true,milestone_after:19},query,{before:123},new AbortController().signal,['origin/Team/Api']);
 assert.deepEqual(request.getAll('milestones'),['7','8','0']);
 assert.equal(request.get('label'),'two');
 assert.equal(request.get('view'),'closed');
 assert.equal(request.get('state'),'closed');
 assert.equal(request.get('priority'),'medium');
 assert.equal(request.get('repo'),'origin/Team/Api');
 assert.equal(request.has('agent'),false);
 assert.equal(request.get('query'),'#21 fix');
 assert.equal(request.get('before'),'123');
 assert.equal(request.get('milestone_after'),'19');
 assert.equal(request.get('workspace'),'true');
 assert.equal(box.listScope(parsed('issues','upstream:origin'),['mirror','origin']),'origin');
 assert.equal(box.listScope(parsed('issues','upstream:missing'),['origin']),'');
 assert.equal(page.listNote,'Unavailable for Closed: Agent filtering, multiple label filters.');
});

test('open lists at 50, 51, 200 and 201 issues cap at four cursor reads', async () => {
 for (const [size,pages] of [[50,1],[51,2],[200,4],[201,4]]) {
  const requests = [];
  box.get = async path => {
   const q = params(path);
   requests.push(q);
   if (q.get('view')==='closed') return {issues:[],total:q.has('label')?0:10};
   const start = Number(q.get('before')) || 0, end = Math.min(start+50,size);
   const issues = Array.from({length:end-start},(_,i)=>({id:start+i+1, priority:'high', view:'backlog', updated_at:'2026-11-16T20:00:00Z'}));
   return {issues, total:size, next_before:end<size?end:undefined, counts:{closed:10}, workspace:{}};
  };
  const read = box.issueListReader(), signal = new AbortController().signal;
  const first = await read.read(parsed('issues','is:open'),{},null,signal);
  assert.equal(first.total,Math.min(size,200));
  assert.equal(first.issues.length,50);
  assert.equal(first.next_before, size === 50 ? null : 50);
  assert.equal(first.listLimit?.total,size === 201 ? 201 : undefined);
  assert.equal(requests.length,pages+1);
  assert.equal(first.counts.views.closed,10);
  assert.ok(requests.filter(q=>q.get('view')==='all').every(q=>q.get('limit')==='50' && !q.has('priority')));
  assert.equal(requests.find(q=>q.get('view')==='closed').get('limit'),'1');
  const empty = await read.read(parsed('issues','is:open label:unmatched'),{},null,signal);
  assert.equal(empty.total,0);
  assert.equal(empty.issues.length,0);
  assert.equal(empty.counts.views.closed,0);
  assert.equal(requests.length,pages+2);
 }
});

test('run reads apply the current status, literal ref pattern, repository selection and local midnight', async () => {
 const requests=[];
 box.get = async path => { requests.push(new URL(path,'http://example.test')); return {runs:[], repositories:[]}; };
 const query = parsed('runs','is:failed repo:api repo:origin/Team/Web branch:Fix/[star]*?] agent:Builder quick');
 await box.readRunsList(query,{after:'cursor'},'origin',new AbortController().signal,async () => ['origin/team/api', 'origin/Team/Web']);
 const q = requests.find(url=>url.pathname==='/api/runs').searchParams;
 assert.deepEqual(q.getAll('repos'),['origin/team/api','origin/Team/Web']);
 assert.equal(q.get('view'),'all');
 assert.equal(q.get('status'),'failed');
 assert.equal(q.get('ref_glob'),'*Fix/[[]star][*][?]]*');
 assert.equal(q.has('agent'),false);
 assert.equal(q.get('query'),'builder quick');
 assert.equal(q.get('after'),'cursor');
 assert.equal(q.get('since'),box.localMidnight());
 assert.equal(new Date(q.get('since')).getHours(),0);
 const counts = requests.filter(url=>url.pathname==='/api/runs/counts');
 assert.equal(counts.length,2);
 assert.equal(counts[1].searchParams.get('since'),box.localMidnight(),'today counts start at local midnight with a text filter too');
 assert.ok(counts.every(url=>url.searchParams.get('by_repo')==='true' && !url.searchParams.has('ref_glob')));
 assert.equal(counts[0].searchParams.get('query'),q.get('query'));
});

test('a branch filter leaves only the open tab with a number, because the counts route has no ref filter', async () => {
 const counts = {repositories:[{repo:'origin/api',counts:{queued:0,running:2,failed:1,passed:4,cancelled:0}}]};
 box.get = async path => path.startsWith('/api/runs/counts') ? counts : {runs:[],total:3};
 const read = raw => box.readRunsList(parsed('runs',raw),{},null,new AbortController().signal);
 const filtered = (await read('is:all branch:fix/')).counts, open = (await read('is:all')).counts;
 assert.deepEqual({...filtered.views},{all:3,running:null,held:null,'failed-today':null,'passed-today':null});
 assert.deepEqual({...filtered.repositories},{'origin/api':null});
 assert.equal(open.views.running,2);
 assert.equal(open.repositories['origin/api'],7);
});

test('a repository registered after the page opened is found, with one catalog read per unknown name', async () => {
 let names = ['origin/team/api'], catalogs = 0;
 const signal = new AbortController().signal;
 box.get = async path => {
  if (path.startsWith('/api/repos?')) { catalogs++; return {repositories:names.map(repo=>({repo}))}; }
  if (path.startsWith('/api/runs/counts')) return {repositories:names.map(repo=>({repo,counts:{passed:3}}))};
  return {runs:[{id:'run',repo:params(path).get('repos'),status:'passed'}],total:1};
 };
 vm.runInContext('listRepositoryNames = undefined',box);
 const reader = box.listReader('runs',box.listCatalog(signal));
 const read = raw => reader.read(parsed('runs',raw),{},null,signal);
 await read('repo:api');
 assert.equal(catalogs,1);
 names = [...names,'origin/team/fresh'];
 assert.equal((await read('repo:origin/team/fresh')).runs[0]?.repo,'origin/team/fresh');
 await read('repo:api repo:fresh');
 assert.equal(catalogs,2,'a known name uses the kept catalog');
 assert.equal((await read('repo:fre')).emptyText,'No runs match repo:fre.');
 assert.equal(catalogs,3);
});

test('repositories filter, order and count the full catalog, and the request never pages it', async () => {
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
 box.upstreamSelection=['mirror'];
 assert.equal(box.repositoryView(catalog,parsed('repos','is:all')).total,2);
 assert.equal(box.repositoryView(catalog,parsed('repos','is:all upstream:*')).total,3);
 box.upstreamSelection=null;
 let request;
 box.get = async path => { request = params(path); return catalog; };
 await box.listReader('repos').read(parsed('repos','archived:yes is:healthy text'),{},null,new AbortController().signal);
 assert.deepEqual([...request],[['recent_runs','true'],['archived','include']]);
});

test('issue columns retain exact widths, name priority and disclose title text', () => {
 const state = view => ({query:parsed('issues','is:'+view),page:{milestones:[{id:7,title:'Plan'}]}});
 const widths = view => Array.from(box.issueColumns(state(view)),([label,width])=>[label,width]);
 assert.deepEqual(widths('open'),[['#','78px'],['Issue','minmax(0,1fr)'],['Repo','var(--issue-repo-width)'],['State','112px'],['Agent','190px'],['Updated','76px']]);
 assert.equal(widths('in-progress')[4][1],'150px');
 assert.deepEqual(widths('idle').slice(-2),[['Worked','64px'],['Idle for','72px']]);
 assert.equal(widths('closed').at(-2)[0],'Last agent');
 const issue = {id:21,title:'Full title',short_title:'<p>Widget & fix</p>',priority:'high',milestones:[7],labels:['checks']};
 assert.equal(render(box.issueNumber(issue)),'#21');
 assert.equal(within(box.issueNumber(issue),'pri').attrs['aria-label'],'High priority');
 assert.equal(render(within(box.issueListCell(issue,state('open')),'ell ttl')),issue.short_title);
 assert.equal(within(box.issueListCell(issue,state('open')),'chip ms').attrs.title,'Milestone: Plan');
});

test('milestone rail groups three upstreams in page order and leaves the orphan unmarked', () => {
 const records = [
  [11,10,'origin'], [22,20,'mirror'], [30,null,'backup'], [20,null,'mirror'],
  [12,10,'origin'], [41,40,'backup'], [10,null,'origin'], [31,30,'backup'], [21,20,'mirror']
 ];
 const milestones = records.map(([id,parent,upstream]) => ({id, milestones:parent ? [parent] : [], upstream, title:'Plan '+id}));
 const page = box.milestoneListPage({milestones, offset:20, total:40, before:21, after:11}, () => 0);
 const state = {query:parsed('issues','is:open upstream:origin upstream:mirror upstream:backup milestone:#22'), raw:'', page};
 const rail = box.milestoneRail(state, () => {}, () => {});
 const entries = Array.from(rail.filter(node => node?.attrs['data-key']), node => {
  const tree = within(node,'tree');
  return [node.attrs['data-key'], node.attrs['aria-pressed'], tree ? render(tree) : '', !!within(node,'msname child')];
 });
 assert.deepEqual(entries,[
  ['30','false','',false], ['31','false','└',true], ['20','false','',false], ['22','true','├',true], ['21','false','└',true],
  ['41','false','',false], ['10','false','',false], ['11','false','├',true], ['12','false','└',true], ['none','false','',false]
 ]);
 assert.equal(render(rail.at(-1)), '21–29 of 40NewerOlder');
});

const sortedIssues = [
 {id:101, view:'working', priority:'low', updated_at:'2026-12-20T12:00:00Z'},
 {id:102, view:'working', priority:'high', updated_at:'2026-12-20T10:00:00Z'},
 {id:103, view:'working', priority:'high', updated_at:'2026-12-20T11:00:00Z'},
 {id:104, view:'idle', priority:'high', updated_at:'2026-12-20T12:00:00Z', idleSince:'2026-12-20T08:00:00Z'},
 {id:105, view:'idle', priority:'high', updated_at:'2026-12-20T11:00:00Z', idleSince:'2026-12-20T09:00:00Z'},
 {id:106, view:'idle', priority:'low', updated_at:'2026-12-20T13:00:00Z', idleSince:'2026-12-20T10:00:00Z'},
 {id:108, view:'idle', priority:'high', updated_at:'2026-12-20T07:00:00Z'},
 {id:109, view:'backlog', priority:'medium', updated_at:'2026-12-20T14:00:00Z'}
];

for (const [view, order, ids] of [
 ['open','state, priority, then recent',[103,102,101,104,105,108,106,109]],
 ['in-progress','priority, then recent',[103,102,101]],
 ['idle','priority, then most recently left',[105,104,108,106]],
 ['backlog','priority, then recent',[]]
]) test(`issue ${view} tab order matches its footer`, async () => {
 const sort = vm.runInContext('listViews.issues.sort',box);
 assert.equal(sort[view] || 'priority, then recent',order);
 const query = parsed('issues','is:'+view+' pri:high,medium,low');
 const issues = sortedIssues.map(issue => ({...box.listIssue(issue),idleSince:issue.idleSince}));
 const page = box.issueBrowserPage({issues},query,{},new Map(),{});
 assert.deepEqual(Array.from(page.issues,issue=>issue.id),ids);
});

test('issue closed tab describes descending issue numbers even when dates differ', async () => {
 assert.equal(vm.runInContext('listViews.issues.sort.closed',box),'issue number, newest first');
 const issue = (id, closed_at) => ({id, closed_at, view:'closed'});
 const byRepo = {'origin/team/widget':[issue(110,'2026-12-11T00:00:00Z'),issue(107,'2026-12-13T00:00:00Z')],
  'mirror/team/widget':[issue(109,'2026-12-12T00:00:00Z')]};
 box.get = async path => {
  const issues = byRepo[params(path).get('repo')];
  return {issues,total:issues.length,offset:0};
 };
 const query = parsed('issues','is:closed');
 for (const [repos, ids] of [[['origin/team/widget'],[110,107]],[Object.keys(byRepo),[110,109,107]]]) {
  const page = await box.readClosedIssues({}, {milestone_limit:20}, query, {}, new AbortController().signal, repos);
  assert.deepEqual(Array.from(page.issues,row=>row.id),ids);
 }
});

test('lease bar is based on the wire expiry and full length', () => {
 const now = new Date();
 const issue = box.listIssue({view:'working',lock:{acquired_at:new Date(+now-60_000).toISOString(),expires_at:new Date(+now+60_000).toISOString()}});
 const cell = box.leaseCell(issue);
 assert.ok(render(cell).endsWith(' left'));
 assert.equal(within(cell,'lbar').children[0].style.width,'50%');
});

test('history and list badge preserve the neutral treatment of a qualified pass', () => {
 box.notEvidence = reason => reason === 'credential withheld';
 box.plainReason = String;
 const patched = box.runListBadge(box.listRun({status:'passed',assist_detail:'patched and resumed, passed',display_reason:'resumed; not evidence'}));
 assert.equal(patched.attrs.title,'Patched and resumed: passed, but not evidence');
 assert.equal(patched.attrs.class,'badge t-muted');
 const resumed = box.listRun({status:'passed',display_reason:'resumed; not evidence'});
 assert.equal(box.runListBadge(resumed).attrs.title,'Resumed: passed, but not evidence');
 assert.equal(box.runListMessage(resumed),'resumed, passed · not evidence');
 const history = box.recentRuns([{status:'passed',display_reason:'credential withheld'},{status:'passed'}]);
 assert.deepEqual(Array.from(history.children,bar=>bar.attrs.class),['hist-other','hist-pass']);
 assert.equal(history.attrs['aria-label'],'Last 2 runs: 1 passed, 0 failed, 1 other');
});
