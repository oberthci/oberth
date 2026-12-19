export function fixtureIssueView(issue) {
 const now=Date.parse('2026-11-16T20:22:00Z'),lock=issue.lock||issue.last_worker;
 if(issue.state==='closed')return 'closed';
 const status=['merged','released'].includes(issue.delivery)?issue.delivery:issue.work_status;
 if(status==='review')return 'review';if(status==='waiting')return 'blocked';
 if(['merged','released'].includes(status))return 'merged';
 if(issue.run_live||lock&&!lock.ended_at&&(lock.run_live||Date.parse(lock.expires_at)>now))return 'working';
 return lock?'idle':'backlog';
}
// Keep fixture summaries on the same disjoint view rule as their fake API rows.
export function fixtureIssueCounts(rows, classify = fixtureIssueView) {
 const counts={views:{},open:0,closed:0,working:0,review:0,blocked:0,idle:0,backlog:0,merged:0,released:0,agents:0},agents=new Set();
 for(const issue of rows){
  const view=classify(issue);counts.views[view]=(counts.views[view]||0)+1;
  if(view==='closed'){counts.closed++;continue;}
  counts.open++;counts[view]++;
  counts[issue.priority]=(counts[issue.priority]||0)+1;
  if(view==='merged'&&issue.delivery==='released')counts.released++;
  const lock=issue.lock||issue.last_worker;
  if(lock&&view==='working'&&classify({lock})==='working')agents.add(JSON.stringify([lock.owner,lock.agent||lock.owner]));
 }
 counts.agents=agents.size;return counts;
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
 const milestones=[{id:101,title:'Post-quantum encryption'},{id:102,title:'PQ key exchange',milestone:101},{id:103,title:'PQ rollout and packaging',milestone:101},{id:104,title:'GKE walk 2',milestone:101},{id:105,title:'Upgrade without downtime'},{id:106,title:'Previous release',state:'closed'}].map(item=>({priority:'medium',kind:'milestone',state:'open',upstream:'origin',due:'2026-12-19',work_status:'',created_at:at,updated_at:at,...item}));
 const names=['Beacon accepts ML-KEM key shares','Wrapper offers the hybrid key exchange','Hybrid connection passes e2e tests','Operator rolls out the PQ default','Chart exposes the PQ rollout switch','Walk: install a new cluster','Walk: rollback keeps live sessions','CLI warns when versions are skewed','Helm hook waits for the new leader','Operator drains before it restarts','Main: e2e upgrade job fails','Flaky DNS lookup in the wrapper tests'];
 const issues=names.map((title,i)=>({priority:'medium',id:12154-i,title:long?'W'.repeat(40):title,kind:i===10?'ci':'manual',state:i===2?'closed':'open',work_status:'',upstream:'origin',repo:'origin/team/'+['api','web','cli'][i%3],milestone:[102,102,102,103,103,104,104,105,105,105,null,null][i],labels:i%2?['verified in walk']:['security review'],updated_at:i===11?'2026-11-10T20:20:00Z':at,created_at:'2026-11-15T11:00:00Z',body:'Accept a hybrid key share alongside the classical exchange.\n\nDone when both connection modes pass the end-to-end checks.',occurrences:1,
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
  const classify=fixtureIssueView;
  const data=workspaceData,inMilestone=(issue,id)=>(issue.milestones||[issue.milestone]).some(member=>member===id||(data.milestones.find(m=>m.id===member)?.milestones||[data.milestones.find(m=>m.id===member)?.milestone]).includes(id));
  if(url.pathname!=='/api/issues'&&!url.pathname.startsWith('/api/issues/'))return workspaceFetch(path,options);
  refreshFixtureCounts(data);
  const wire=issue=>{if(!issue)return issue;const {milestone,...out}=issue;return {...out,milestones:issue.milestones|| (milestone?[milestone]:[])};};
  if(url.pathname.startsWith('/api/issues/')){const issue=[...data.issues,...data.milestones].find(issue=>String(issue.id)===url.pathname.split('/').at(-1)),m=issue&&(issue.kind==='milestone'?issue:data.milestones.find(m=>m.id===(issue.milestones||[issue.milestone])[0])),summary=issue?.milestone_summary||m;return new Response(JSON.stringify(issue?{...wire(issue),milestone_summary:issue.milestone_summary_reason?null:summary,view:classify(issue)}:issue));}
  for(const issue of data.issues)issue.view=classify(issue);
  let rows=q.get('kind')==='milestone'?data.milestones:data.issues;
  if(q.get('repo'))rows=rows.filter(issue=>issue.repo===q.get('repo'));
  if(q.get('label'))rows=rows.filter(issue=>(issue.labels||[]).includes(q.get('label')));
  if(q.get('query'))rows=rows.filter(issue=>(issue.title+' '+issue.body).toLowerCase().includes(q.get('query').toLowerCase()));
  const candidateRows=rows;
  if(q.get('priority'))rows=rows.filter(issue=>q.get('priority').split(',').includes(issue.priority));
  const scopeRows=rows;let workspaceMilestones=data.milestones.map(m=>({...m,counts:fixtureIssueCounts(scopeRows.filter(issue=>inMilestone(issue,m.id)))}));
  workspaceMilestones=workspaceMilestones.filter(m=>(!q.get('milestone_query')||(m.title+' '+(m.short_title||'')).toLowerCase().includes(q.get('milestone_query').toLowerCase()))&&(!q.get('milestone_state')||m.state===q.get('milestone_state')&&(q.get('milestone_state')==='closed'||(q.get('view')==='closed'?m.counts.closed:q.get('view')==='all'||!q.get('view')?m.counts.open:m.counts.views[q.get('view')])>0)));
  workspaceMilestones.sort((a,b)=>(a.due||'9999').localeCompare(b.due||'9999')||b.counts.open-a.counts.open||b.id-a.id);
  const panelTotal=workspaceMilestones.length,cursor=Number(q.get('milestone_before')||q.get('milestone_after')),index=workspaceMilestones.findIndex(m=>m.id===cursor),limit=Number(q.get('milestone_limit')||20);
  const panelStart=cursor?(q.has('milestone_after')?Math.max(0,index-limit):index+1):0,panelEnd=cursor&&q.has('milestone_after')?index:panelStart+limit;
  workspaceMilestones=workspaceMilestones.slice(panelStart,panelEnd);
  const panelBefore=panelStart+workspaceMilestones.length<panelTotal?workspaceMilestones.at(-1)?.id:0,panelAfter=panelStart?workspaceMilestones[0]?.id:0;
  const workspaceCounts=fixtureIssueCounts(scopeRows),workspaceUnassigned=fixtureIssueCounts(scopeRows.filter(issue=>!issue.milestone));
  if(q.has('milestones'))rows=rows.filter(issue=>q.get('milestones').split(',').some(id=>id==='0'?!issue.milestone:inMilestone(issue,Number(id))));
  if(q.has('milestone'))rows=rows.filter(issue=>inMilestone(issue,Number(q.get('milestone'))));
  if(q.get('unassigned')==='true')rows=rows.filter(issue=>!issue.milestone);
  const counts=fixtureIssueCounts(rows);
  if(q.get('workspace')==='true'){
   const candidates=candidateRows.filter(issue=>(!q.has('milestones')||q.get('milestones').split(',').some(id=>id==='0'?!issue.milestone:inMilestone(issue,Number(id))))&&(!q.has('milestone')||inMilestone(issue,Number(q.get('milestone'))))&&(q.get('unassigned')!=='true'||!issue.milestone)&&(!q.get('view')||q.get('view')==='all'||classify(issue)===q.get('view'))&&(q.get('state')==='all'||issue.state===(q.get('state')||(q.get('view')==='closed'?'closed':'open')))&&(!q.get('work_status')||(['merged','released'].includes(issue.delivery)?issue.delivery:issue.work_status)===q.get('work_status'))&&(q.get('working')!=='true'||classify(issue)==='working'));
   for(const priority of ['high','medium','low'])counts[priority]=candidates.filter(issue=>issue.priority===priority).length;
  }
  rows=rows.filter(issue=>(!q.get('view')||q.get('view')==='all'||classify(issue)===q.get('view'))&&(q.get('state')==='all'||issue.state===(q.get('state')||'open'))&&(!q.get('work_status')||(['merged','released'].includes(issue.delivery)?issue.delivery:issue.work_status)===q.get('work_status'))&&(q.get('working')!=='true'||classify(issue)==='working'));
  const total=rows.length,selected=rows;
  if(q.has('before'))rows=rows.filter(issue=>issue.id<Number(q.get('before')));
  if(q.has('after'))rows=rows.filter(issue=>issue.id>Number(q.get('after')));
  rows.sort((a,b)=>b.id-a.id);rows=q.has('after')?rows.slice(-Number(q.get('limit')||50)):rows.slice(0,Number(q.get('limit')||50));
  const boundary=rows[0]?.id||Number(q.get('after')||q.get('before')||0);
  const offset=selected.filter(issue=>issue.id>boundary).length;
  return new Response(JSON.stringify({issues:rows.map(wire),counts,agents:{...data.agents,rows:q.get('workspace')==='true'?data.agents.rows:undefined},total,offset,next_after:rows.length&&offset?rows[0].id:0,next_before:rows.length&&offset+rows.length<total?rows.at(-1).id:0,workspace:{total:panelTotal,offset:panelStart,before:panelBefore,after:panelAfter,milestones:workspaceMilestones.map(wire),counts:workspaceCounts,unassigned:workspaceUnassigned},finished:{count:3,oldest_at:'2026-11-16T18:00:00Z'}}));
 };`;
}
