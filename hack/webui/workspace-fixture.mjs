export function fixtureIssueView(issue) {
 const now = Date.parse('2026-11-16T20:22:00Z'), lock = issue.lock;
 if (issue.state === 'closed') return 'closed';
 if (issue.run_live || lock && !lock.ended_at && (lock.run_live || Date.parse(lock.expires_at) > now)) return 'in-progress';
 if (issue.priority === 'backlog') return 'backlog';
 return lock || issue.last_worker ? 'idle' : 'todo';
}
export function fixtureIssueCounts(rows, classify = fixtureIssueView) {
 const views = {open:0, 'in-progress':0, idle:0, todo:0, backlog:0, closed:0};
 for (const issue of rows) {
  const view = classify(issue);
  views[view]++;
  if (['in-progress','idle','todo'].includes(view)) views.open++;
 }
 return {views};
}
export function fixtureCursorPage(rows, q, size, prefix = '') {
 const cursor = q.get(prefix+'before') || q.get(prefix+'after');
 const anchor = rows.findIndex(row => String(row.id) === cursor), newer = q.has(prefix+'after') && anchor >= 0;
 const offset = newer ? Math.max(0,anchor-size) : anchor+1;
 const visible = rows.slice(offset,newer ? anchor : offset+size);
 return {visible, offset, total:rows.length, before:offset+visible.length<rows.length ? visible.at(-1)?.id : undefined,
  after:offset ? visible[0]?.id : undefined};
}
export function fixtureIssuePage(sample, q, paginate, webPriorities) {
 const inScope = row => !q.has('upstreams') || q.get('upstreams').split(',').includes(row.upstream || row.repo?.split('/')[0]);
 const rows = sample.issues.filter(inScope);
 const words = (q.get('query') || '').toLowerCase().split(/\s+/).filter(Boolean);
 const base = rows.filter(row => {
  const text = [row.id,row.title,row.body,row.repo,...(row.labels || [])].join(' ').toLowerCase();
  const agent = [row.agent,row.host].filter(Boolean).join('@').toLowerCase();
  return words.every(word => text.includes(word)) && (!q.has('repo') || row.repo?.toLowerCase() === q.get('repo').toLowerCase()) &&
   q.getAll('label').every(part => row.labels?.some(label => label.toLowerCase().includes(part.toLowerCase()))) &&
   (!q.has('agent') || agent.includes(q.get('agent').toLowerCase()));
 });
 const members = row => row.milestones || (row.milestone ? [row.milestone] : []);
 const inMilestone = (row, id) => id === 0 ? !members(row).length : members(row).some(member =>
  member === id || (sample.milestones.find(item => item.id === member)?.parent || sample.milestones.find(item => item.id === member)?.milestone) === id);
 const ids = q.get('unassigned') === 'true' ? [0] : q.getAll('milestones').map(Number);
 const view = q.get('view') || 'open';
 const inView = (row, selected) => selected === 'open' ? ['in-progress','idle','todo'].includes(row.view) : row.view === selected;
 const priorityFor = tab => q.get('priority') || (webPriorities && ['open','idle','closed'].includes(tab) ? 'high,medium' : '');
 const priority = (row, tab) => !priorityFor(tab) || priorityFor(tab).split(',').includes(row.priority) || row.view === 'backlog';
 const selection = base.filter(row=>!ids.length || ids.some(id=>inMilestone(row,id)));
 const countTab = tab => selection.filter(row=>inView(row,tab) && priority(row,tab === 'todo' ? 'open' : tab)).length;
 const counts = {views:Object.fromEntries(['open','in-progress','idle','todo','backlog','closed'].map(tab=>[tab,countTab(tab)]))};
 const priorityRows = selection.filter(row=>inView(row,view === 'backlog' ? 'open' : view));
 counts.priorities = Object.fromEntries(['high','medium','low'].map(name=>[name,priorityRows.filter(row=>row.priority===name).length]));
 const matching = q.get('matching_milestones') === 'true';
 const picked = (matching ? selection : base).filter(row=>inView(row,view) && priority(row,view));
 const changeTime = view === 'idle' ? 'idle_since' : 'updated_at';
 const sorted = selection.filter(row=>inView(row,view) && priority(row,view)).sort((a,b) => view === 'closed' ?
  Date.parse(b.closed_at)-Date.parse(a.closed_at) || b.id-a.id :
  ['in-progress','idle','todo','backlog'].indexOf(a.view)-['in-progress','idle','todo','backlog'].indexOf(b.view) ||
  ['high','medium','low','backlog'].indexOf(a.priority)-['high','medium','low','backlog'].indexOf(b.priority) ||
  Date.parse(b[changeTime])-Date.parse(a[changeTime]) || b.id-a.id);
 const page = paginate(sorted,q,Number(q.get('limit')) || 50);
 const suggestions = {labels:[...new Set(rows.filter(row=>row.view!=='closed').flatMap(row=>row.labels || []))].slice(0,8),
  agents:[...new Set(rows.map(row=>[row.agent,row.host].filter(Boolean).join('@')).filter(Boolean))],
  repos:[...new Set(rows.map(row=>row.repo).filter(Boolean))]};
 const result = {issues:page.visible.map(row=>({...row,body:''})), counts, suggestions,
  total:page.total, offset:page.offset, next_before:page.before, next_after:page.after};
 if (webPriorities) result.priority_selection = {selected:priorityFor(view),
  low_hidden:view !== 'backlog' && priorityFor(view) && !priorityFor(view).split(',').includes('low') ? counts.priorities.low : 0};
 if (q.get('workspace') !== 'true') return result;
 const milestones = sample.milestones.filter(item=>inScope(item) && item.state===(q.get('milestone_state') || 'open')).map(item=>{
  const members = rows.filter(row=>inMilestone(row,item.id));
  return {id:item.id,title:item.title,short_title:item.short_title,parent:item.parent ?? item.milestone ?? null,
   state:item.state,due:item.due,done:members.filter(row=>row.view==='closed').length,total:members.length,
   count:picked.filter(row=>inMilestone(row,item.id)).length};
 });
 const shown = matching ? milestones.filter(item=>item.count > 0) : milestones;
 const panel = paginate(shown,q,Number(q.get('milestone_limit')) || 20,'milestone_');
 return {...result, milestones:panel.visible, milestones_total:panel.total, milestones_offset:panel.offset,
  milestones_omitted:matching ? milestones.length - shown.length : undefined, milestone_next_before:panel.before, milestone_next_after:panel.after, unassigned_count:picked.filter(row=>inMilestone(row,0)).length};
}
export function refreshFixtureCounts(data) {
 const inMilestone=(issue,id)=>(issue.milestones||[issue.milestone]).some(member=>member===id||(data.milestones.find(m=>m.id===member)?.milestones||[data.milestones.find(m=>m.id===member)?.milestone]).includes(id));
 for(const milestone of data.milestones){
  const rows=data.issues.filter(issue=>inMilestone(issue,milestone.id));
  milestone.counts=fixtureIssueCounts(rows);milestone.last_closed_at=null;
  for(const row of rows)if(row.state==='closed'&&row.closed_at&&(!milestone.last_closed_at||Date.parse(row.closed_at)>Date.parse(milestone.last_closed_at)))milestone.last_closed_at=row.closed_at;
 }
 data.counts=fixtureIssueCounts(data.issues);data.unassigned=fixtureIssueCounts(data.issues.filter(issue=>!issue.milestone));
 return data;
}
// Invented evidence using the integrated API wire format.
export function workspaceFixture(long = false) {
 const at='2026-11-16T20:20:00Z';
 const agents=[{vendor:'chatgpt',host:'builder',account:'dev*@ex*.com',owner:'worker-2'},{vendor:'claude',host:'runner',account:'al*@ex*.com',owner:'worker-2'},{vendor:'gemini',host:'tester',account:'te*@ex*.com',owner:'worker-3'},{vendor:'other',host:'local',account:'op*@ex*.com'}];
 const milestones=[{id:101,title:'Post-quantum encryption'},{id:102,title:'PQ key exchange',milestone:101},{id:103,title:'PQ rollout and packaging',milestone:101},{id:104,title:'GKE walk 2',milestone:101},{id:105,title:'Upgrade without downtime'},{id:106,title:'Previous release',state:'closed'}].map(item=>({priority:'medium',kind:'milestone',state:'open',upstream:'origin',due:'2026-12-19',created_at:at,updated_at:at,...item}));
 const names=['Beacon accepts ML-KEM key shares','Wrapper offers the hybrid key exchange','Hybrid connection passes e2e tests','Operator rolls out the PQ default','Chart exposes the PQ rollout switch','Walk: install a new cluster','Walk: rollback keeps live sessions','CLI warns when versions are skewed','Helm hook waits for the new leader','Operator drains before it restarts','Main: e2e upgrade job fails','Flaky DNS lookup in the wrapper tests'];
 const issues=names.map((title,i)=>({priority:'medium',id:12154-i,title:long?'W'.repeat(40):title,kind:i===10?'ci':'manual',state:i===2?'closed':'open',upstream:'origin',repo:'origin/team/'+['api','web','cli'][i%3],milestone:[102,102,102,103,103,104,104,105,105,105,null,null][i],labels:i%2?['verified in walk']:['security review'],updated_at:i===11?'2026-11-10T20:20:00Z':at,created_at:'2026-11-15T11:00:00Z',body:'Accept a hybrid key share alongside the classical exchange.\n\nDone when both connection modes pass the end-to-end checks.',occurrences:1,
  ...(i!==11?{lock:{...agents[i%4],owner:'worker-'+i,acquired_at:at,expires_at:'2026-11-16T20:25:00Z'},branch:'feat/hybrid-exchange'}:{}),
  delivery:i===1?'released':[4,9].includes(i)?'merged':'none'}));
 issues[11].last_worker={agent:'previous-worker',owner:'previous-worker',ended_at:'2026-11-10T20:20:00Z',expires_at:'2026-11-10T20:20:00Z'};
 issues[0].activity=[['mcp','last call 40s ago','online'],['run','Branch run','running'],['push','Branch publication','delivered'],['promote','Promotion finished','failed'],['hold','Waiting for a fix','held'],['resume','Resume requested','requested']].map(([kind,what,result],i)=>({time:at,kind,summary:long?'W'.repeat(40):what,status:result,actor:i===0?'worker-0':'worker-'+i,calls:i===0?8:undefined,run_id:i===1||i===3?'22222222':undefined,promotion_id:i===3?'promotion-1':undefined}));
 if(long) for(const item of issues) { item.repo='origin/team/'+'repository-'.repeat(12); if(item.lock)item.lock={...item.lock,host:'host-'.repeat(8),account:'abc*de@ex*.technology'}; }
 return refreshFixtureCounts({issues,milestones,agents:{count:3,by_vendor:{chatgpt:1,claude:1,gemini:1},rows:agents.slice(0,3).map((agent,i)=>({agent:agent.owner,host:agent.host,vendor:agent.vendor,issues:[issues[i].id],last_seen:at}))}});
}

export function workspaceInjection(fixture) {
 return `const workspaceData=${JSON.stringify(fixture)}, workspaceFetch=fetch;
 window.fetch=async(path,options)=>{
  const url=new URL(path,location.href),q=url.searchParams;
  const fixtureIssueView=${fixtureIssueView.toString()},fixtureIssueCounts=${fixtureIssueCounts.toString()},refreshFixtureCounts=${refreshFixtureCounts.toString()};
  const fixtureIssuePage=${fixtureIssuePage.toString()},paginate=${fixtureCursorPage.toString()};
  const data=workspaceData;
  if(url.pathname!=='/api/issues'&&!/^\\/api\\/issues\\/\\d+$/.test(url.pathname))return workspaceFetch(path,options);
  refreshFixtureCounts(data);
  const wire=issue=>{
   const {milestone,...out}=issue, view=fixtureIssueView(issue),lock=issue.lock||issue.last_worker;
   return {...out, view, milestones:issue.milestones|| (milestone?[milestone]:[]),
    agent:lock?.agent||lock?.owner,host:lock?.host,idle_since:view==='idle'?lock?.ended_at||lock?.expires_at:undefined,
    lease_expires_at:view==='in-progress'?lock?.expires_at:undefined, lease_seconds:lock?(Date.parse(lock.expires_at)-Date.parse(lock.acquired_at))/1000:undefined};
  };
  if(url.pathname!=='/api/issues'){
   const issue=[...data.issues,...data.milestones].find(issue=>String(issue.id)===url.pathname.split('/').at(-1));
   if(!issue)return new Response(JSON.stringify({reason:'No issue'}),{status:404});
   const m=issue.kind==='milestone'?issue:data.milestones.find(m=>m.id===(issue.milestones||[issue.milestone])[0]);
   const summary=issue.milestone_summary||m;
   return new Response(JSON.stringify({...wire(issue),milestone_summary:issue.milestone_summary_reason||!summary?null:wire(summary)}));
  }
  const page=fixtureIssuePage({...data,issues:data.issues.map(wire)},q,paginate,options?.headers?.['Oberth-Web-Priority-Defaults'] === 'true');
  return new Response(JSON.stringify({...page,agents:{...data.agents,rows:q.get('workspace')==='true'?data.agents.rows:undefined}}));
 };`;
}
