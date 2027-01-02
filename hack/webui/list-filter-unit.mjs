import {uiSource} from '../test-support/ui-source.mjs';
import vm from 'node:vm';
import assert from 'node:assert/strict';
import {test} from 'node:test';

const h = (tag, attrs = {}, ...children) => ({
 tag, attrs, style: {}, children: children.flat(Infinity).filter(x => x != null && x !== false)
});
const render = value => value == null ? '' : typeof value === 'object' ? value.children.map(render).join('') : String(value);
const within = (value, css) => value.attrs?.class === css ? value : value.children?.map(child => within(child, css)).find(Boolean);
const box = vm.createContext({h, URL, URLSearchParams, Date, performance, shortIssueRepo:name=>name.split('/').at(-1),
 issueListTitle:issue=>issue.short_title || issue.title, time:value=>value, span:(ms)=>ms/60_000+'m',
 upstreamOf:repo=>repo.split('/')[0], upstreamSelection:null, upstreamListLimit:32});
const app = await uiSource('app.js');
vm.runInContext(app.match(/^function refName.*$/m)[0],box);
vm.runInContext(app.slice(app.indexOf('function countdownText('), app.indexOf('function refreshCountdowns(')), box);
for (const name of ['list-filter.js','issue-data.js','issue-views.js','issues.js','run-views.js','lists.js']) vm.runInContext(await uiSource(name),box);
vm.runInContext('Object.assign(globalThis,{issueNumber,issueRunURL})',box);
const parsed = (kind, raw) => box.readListQuery(kind, raw);
const params = path => new URL(path, 'http://example.test').searchParams;

test('one query parses the prototype aliases, free words and literal punctuation', () => {
 for (const [alias,view] of [['progress','in-progress'],['inprogress','in-progress'],['wip','in-progress']]) {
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
 assert.equal(box.resetQuery('issues',q),'is:idle ');
 const branch = new URL(box.issueRunURL('origin/team/api','refs/tags/Spring 1'),'http://example.test');
 assert.equal(branch.pathname,'/runs');
 assert.deepEqual([...branch.searchParams],[['q','repo:origin/team/api branch:"refs/tags/Spring 1"']]);
 assert.equal(box.refName('refs/tags/Spring 1'),'tag Spring 1');
 assert.equal(parsed('runs',branch.searchParams.get('q')).values('branch')[0],'refs/tags/Spring 1');
});

test('issue tabs leave the priority default to the server and preserve every explicit filter', async () => {
 const requests = [];
 box.get = async (path, _signal, headers) => { requests.push({query:params(path), headers}); return {issues:[]}; };
 const read = raw => box.readIssuesList(parsed('issues',raw),{},null,new AbortController().signal,async()=>[]);
 const source = 'is:open pri:high,medium label:ready';
 for (const view of ['open','in-progress','idle','backlog','closed']) {
  await read('is:'+view);
  await read(box.changeListView(source,view));
 }
 for (let i=0; i<requests.length; i+=2) {
  assert.equal(requests[i].query.get('priority'),null);
  assert.equal(requests[i+1].query.get('priority'),'high,medium');
  assert.equal(requests[i].headers['Oberth-Web-Priority-Defaults'],'true');
  assert.equal(requests[i+1].headers['Oberth-Web-Priority-Defaults'],'true');
 }
 for (const priority of ['none','backlog','medium,backlog','high,medium,low']) {
  await read('is:in-progress pri:'+priority);
  assert.equal(requests.at(-1).query.get('priority'),priority);
 }
 assert.equal(box.addressQuery('issues',new URL('http://example.test/issues')).trim(),'is:open');
 assert.equal(box.resetQuery('issues','is:in-progress pri:low').trim(),'is:in-progress');
});

test('an unfinished quote is preserved when a control changes the query', () => {
 const query = 'is:open label:"ready \\"still typing';
 assert.deepEqual(Array.from(parsed('issues',query).text),[]);
 assert.equal(box.changeQualifier(query,'is',['idle']),'is:idle label:"ready \\"still typing');
 assert.equal(box.changeQualifier(query,'milestone',['#7']),'is:open milestone:#7 label:"ready \\"still typing');
 assert.equal(box.changeQualifier('is:open label:"rea  ','is',['idle']),'is:idle label:"rea  ');
});

test('one issue read preserves rows, view and priority facets, labels, and opaque anchors', async () => {
 const requests = [];
 const result = {issues:[{id:80},{id:17}],offset:19,total:206,next_before:17,next_after:80,counts:{views:{closed:206}},milestone_next_after:3};
 box.get = async path => { requests.push(params(path)); return result; };
 const query = parsed('issues','is:closed pri:medium milestone:#7 ms:8 milestone:none label:one LABEL:TWO agent:Builder repo:api #21 fix');
 const page = await box.readIssuesList(query,{before:123,milestone_after:19},'origin',new AbortController().signal,async()=>['origin/Team/Api']);
 assert.equal(requests.length,1);
 const [request] = requests;
 assert.deepEqual(request.getAll('milestones'),['7','8','0']);
 assert.deepEqual(request.getAll('label'),['one','two']);
 assert.equal(request.get('view'),'closed');
 assert.equal(request.get('priority'),'medium');
 assert.equal(request.get('repo'),'origin/Team/Api');
 assert.equal(request.get('agent'),'builder');
 assert.equal(request.get('query'),'#21 fix');
 assert.equal(request.get('before'),'123');
 assert.equal(request.get('milestone_after'),'19');
 assert.equal(request.get('workspace'),'true');
 assert.equal(request.get('matching_milestones'),'true');
 assert.equal(page,result);
});

test('a milestone that is no number matches no issue and says so', async () => {
 box.get = async path => ({issues:[{id:1}],total:1,asked:params(path).getAll('milestones')});
 const read = raw => box.readIssuesList(parsed('issues',raw),{},null,new AbortController().signal,async()=>[]);
 const none = await read('milestone:#foo');
 assert.deepEqual([none.issues.length,none.total,none.counts.views.open,none.emptyText],[0,0,0,'No issues match milestone:foo.']);
 assert.deepEqual((await read('milestone:foo milestone:#7')).asked,['7']);
});

test('one run read forwards literal branch, agent, repeated repositories and local midnight', async () => {
 const requests = [];
 const response = {runs:[{id:'a',patched:true},{id:'z'}],next_cursor:'opaque',next_after:'newer',total:120,offset:70,
  counts:{views:{'failed-today':120,held:7},repositories:{'origin/team/api':8}},suggestions:{agents:['builder']}};
 box.get = async path => { requests.push(new URL(path,'http://example.test')); return response; };
 const query = parsed('runs','is:failed repo:api repo:origin/Team/Web branch:Fix/[star]*?] agent:Builder quick');
 const page = await box.readRunsList(query,{after:'cursor'},'origin',new AbortController().signal,async () => ['origin/team/api','origin/Team/Web']);
 assert.equal(requests.length,1);
 assert.equal(requests[0].pathname,'/api/runs');
 const q = requests[0].searchParams;
 assert.deepEqual(q.getAll('repo'),['origin/team/api','origin/Team/Web']);
 assert.equal(q.get('view'),'failed-today');
 assert.equal(q.get('branch'),'Fix/[star]*?]');
 assert.equal(q.get('agent'),'builder');
 assert.equal(q.get('query'),'quick');
 assert.equal(q.get('after'),'cursor');
 assert.equal(q.get('since'),box.localMidnight());
 assert.equal(new Date(q.get('since')).getHours(),0);
 assert.equal(page.next_before,'opaque');
 for (const key of ['runs','counts','suggestions','total','offset','next_after']) assert.equal(page[key],response[key]);
});

test('run history views send the today start apart from since; the today views send it as since', async () => {
 const requests = [];
 box.get = async (path, _signal, headers) => { requests.push({query:params(path), headers}); return {runs:[],total:0}; };
 const views = ['all','running','held','failed-today','passed-today'];
 for (const view of views) await box.readRunsList(parsed('runs','is:'+view),{},null,new AbortController().signal,async () => []);
 const midnight = box.localMidnight();
 views.forEach((view, i) => {
  const {query, headers} = requests[i], today = view.endsWith('-today');
  // since filters history by creation time (#2641); history keeps every day.
  assert.equal(query.get('since'), today ? midnight : null, view);
  assert.equal(headers?.['Oberth-Web-Today-Start'], today ? undefined : midnight, view);
 });
});

test('a link with the whole ref lists that ref alone, a typed branch stays a substring', async () => {
 const requests = [];
 box.get = async path => { requests.push(params(path)); return {runs:[],total:0}; };
 const link = new URL(box.issueRunURL('','refs/heads/fix/21'),'http://example.test').searchParams.get('q');
 for (const raw of [link,'branch:fix/21']) await box.readRunsList(parsed('runs',raw),{},null,new AbortController().signal,async () => []);
 assert.deepEqual(requests.map(q=>[q.get('ref'),q.get('branch')]),[['refs/heads/fix/21',null],[null,'fix/21']]);
});

test('a shared short name lists every match on Runs and is left to the server on Issues', async () => {
 const requests = [];
 box.get = async path => { requests.push(params(path)); return {runs:[],total:0}; };
 const signal = new AbortController().signal;
 const catalog = async () => ['origin/team/api','mirror/team/api'];
 await box.readRunsList(parsed('runs','repo:api'),{},null,signal,catalog);
 await box.readRunsList(parsed('runs','repo:api'),{},'mirror',signal,catalog);
 await box.readIssuesList(parsed('issues','repo:api'),{},null,signal,catalog);
 await box.readIssuesList(parsed('issues','repo:api'),{},'mirror',signal,catalog);
 assert.deepEqual(requests.map(request=>request.getAll('repo')),
  [['origin/team/api','mirror/team/api'],['mirror/team/api'],['api'],['mirror/team/api']]);
});
test('empty scope is sent to both list endpoints even for an all-upstreams copied link', async () => {
 const signal = new AbortController().signal, requests = [];
 box.get = async path => {
  requests.push(new URL(path,'http://example.test'));
  return path.startsWith('/api/issues?') ? {issues:[{id:2}],total:1} : {runs:[],total:0};
 };
 const catalog = async () => { throw Error('Empty scope must not resolve repository names'); };
 for (const kind of ['issues','runs']) {
  const page = await box.listReader(kind,catalog).read(parsed(kind,'upstream:* repo:api'),{},[],signal);
  assert.equal(page[kind].length,0);
  assert.equal(page.total,0);
 }
 assert.deepEqual(requests.map(url=>[url.pathname,url.searchParams.get('upstreams')]),[['/api/issues',''],['/api/runs','']]);
 assert.equal(box.listScope(parsed('issues','upstream:origin'),['mirror','origin']),'origin');
 assert.equal(box.listScope(parsed('issues','upstream:missing'),['origin']),'');
});

test('a repository registered after the page opened is found, with one catalog read per unknown name', async () => {
 let names = ['origin/team/api'], catalogs = 0;
 const signal = new AbortController().signal;
 box.get = async path => {
  if (path.startsWith('/api/repos?')) { catalogs++; return {repositories:names.map(repo=>({repo}))}; }
  return {runs:[{id:'run',repo:params(path).get('repo'),status:'passed'}],total:1,offset:0,counts:{views:{all:1},repositories:{}},suggestions:{}};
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
 assert.equal(widths('closed').at(-2)[0],'Closed by');
 const issue = {id:21,title:'Full title',short_title:'<p>Widget & fix</p>',priority:'high',milestones:[7],labels:['checks']};
 assert.equal(render(box.issueNumber(issue)),'#21');
 assert.equal(within(box.issueNumber(issue),'pri').attrs['aria-label'],'High priority');
 assert.equal(render(within(box.issueListCell(issue,state('open')),'ell ttl')),issue.short_title);
 assert.equal(within(box.issueListCell(issue,state('open')),'chip ms').attrs.title,'Milestone: Plan');
});

test('lease bar is based on the wire expiry and full length', () => {
 const now = new Date();
 const issue = {view:'in-progress',lease_seconds:120,lease_expires_at:new Date(+now+60_000).toISOString()};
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
 const resumed = {status:'passed',display_reason:'resumed; not evidence'};
 assert.equal(box.runListBadge(resumed).attrs.title,'Resumed: passed, but not evidence');
 assert.equal(box.runListMessage(resumed),'resumed, passed · not evidence');
 const history = box.recentRuns([{status:'passed',display_reason:'credential withheld'},{status:'passed'}]);
 assert.deepEqual(Array.from(history.children,bar=>bar.attrs.class),['hist-other','hist-pass']);
 assert.equal(history.attrs['aria-label'],'Last 2 runs: 1 passed, 0 failed, 1 other');
});

test('an unknown issue repository uses the same empty sentence on Open and Closed', async () => {
 const signal = new AbortController().signal;
 const reader = box.listReader('issues', async () => ['origin/team/widget']);
 box.get = async () => ({issues:[],total:0});
 const pages = [];
 for (const view of ['open', 'closed']) {
  pages.push(await reader.read(parsed('issues', 'is:' + view + ' repo:missing'), {}, null, signal));
 }
 assert.deepEqual(pages.map(page => [page.issues.length, page.total, page.emptyText]),
  [[0, 0, 'No issues match repo:missing.'], [0, 0, 'No issues match repo:missing.']]);
});

test('the nightly skip is visible ahead of the selected file', () => {
 const run = {status:'passed',schedule_skipped:true,display_reason:'Skipped by workflow',selected_file:'.oberth/demo-nightly.yaml'};
 assert.equal(box.runListBadge(run).attrs.class,'badge t-muted');
 assert.ok(box.runListMessage(run).startsWith(run.display_reason));
});
