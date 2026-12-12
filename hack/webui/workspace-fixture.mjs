export function fixtureIssueView(issue) {
 const now=Date.parse('2026-11-16T20:22:00Z');
 if(issue.state==='closed')return 'closed';
 if(issue.lock&&!issue.lock.ended_at&&(issue.lock.run_live||Date.parse(issue.lock.expires_at)>now))return 'working';
 const status=['landed','released'].includes(issue.delivery)?issue.delivery:issue.work_status;
 if(status==='review')return 'review';if(status==='waiting')return 'blocked';if(status==='landed'||status==='released')return 'merged';
 const lock=issue.lock||issue.last_worker;
 if(lock&&!lock.migrated&&now-Date.parse(lock.ended_at||lock.expires_at)>7200000)return 'idle';
 return 'backlog';
}
// Invented evidence using the integrated API wire format.
export function workspaceFixture(long = false) {
 const at='2026-11-16T20:20:00Z';
 const agents=[{vendor:'chatgpt',host:'builder',account:'dev*@ex*.com',owner:'worker-2'},{vendor:'claude',host:'runner',account:'al*@ex*.com',owner:'worker-2'},{vendor:'gemini',host:'tester',account:'te*@ex*.com',owner:'worker-3'},{vendor:'other',host:'local',account:'op*@ex*.com'}];
 const milestones=[{id:101,title:'Post-quantum encryption'},{id:102,title:'PQ key exchange',milestone:101},{id:103,title:'PQ rollout and packaging',milestone:101},{id:104,title:'GKE walk 2',milestone:101},{id:105,title:'Upgrade without downtime'},{id:106,title:'Previous release',state:'closed'}].map(item=>({kind:'milestone',state:'open',upstream:'origin',due:'2026-12-19',work_status:'todo',created_at:at,updated_at:at,...item}));
 const names=['Beacon accepts ML-KEM key shares','Wrapper offers the hybrid key exchange','Hybrid connection passes e2e tests','Operator rolls out the PQ default','Chart exposes the PQ rollout switch','Walk: install a new cluster','Walk: rollback keeps live sessions','CLI warns when versions are skewed','Helm hook waits for the new leader','Operator drains before it restarts','Main: e2e upgrade job fails','Flaky DNS lookup in the wrapper tests'];
 const issues=names.map((title,i)=>({id:12154-i,title:long?'W'.repeat(40):title,kind:i===10?'ci':'manual',state:i===2?'closed':'open',work_status:i%3===0||i===11?'todo':'active',upstream:'origin',repo:'origin/team/'+['api','web','cli'][i%3],milestone:[102,102,102,103,103,104,104,105,105,105,null,null][i],labels:i%2?['verified in walk']:['security review'],updated_at:i===11?'2026-11-10T20:20:00Z':at,created_at:'2026-11-15T11:00:00Z',stale:i===11,body:'Accept a hybrid key share alongside the classical exchange.\n\nDone when both connection modes pass the end-to-end checks.',occurrences:1,
  ...(i!==11?{lock:{...agents[i%4],owner:'worker-'+i,acquired_at:at,expires_at:'2026-11-16T20:25:00Z'},branch:'feat/hybrid-exchange'}:{}),
  delivery:i===1?'released':[4,9].includes(i)?'landed':'none'}));
 issues[11].last_worker={agent:'previous-worker',owner:'previous-worker',ended_at:'2026-11-10T20:20:00Z',expires_at:'2026-11-10T20:20:00Z'};
 issues[0].activity=[['mcp','last call 40s ago','online'],['run','Branch run','running'],['push','Branch publication','delivered'],['promote','Promotion finished','failed'],['hold','Waiting for a fix','held'],['resume','Resume requested','requested']].map(([kind,what,result],i)=>({time:at,kind,summary:long?'W'.repeat(40):what,status:long?'R'.repeat(40):result,actor:i===0?'worker-0':'worker-'+i,calls:i===0?8:undefined,run_id:i===1||i===3?'22222222':undefined,promotion_id:i===3?'promotion-1':undefined}));
 if(long) for(const item of issues) { item.repo='origin/team/'+'repository-'.repeat(12); if(item.lock)item.lock={...item.lock,host:'host-'.repeat(8),account:'abc*de@ex*.technology'}; }
 const inMilestone=(issue,id)=>issue.milestone===id||milestones.find(m=>m.id===issue.milestone)?.milestone===id;
 const counts=rows=>rows.reduce((c,issue)=>{if(issue.state==='closed')c.closed++;else{c.open++;c[['landed','released'].includes(issue.delivery)?issue.delivery:issue.work_status]++;if(issue.lock&&!issue.lock.ended_at){c.working++;c.agents++;}if(issue.stale){c.stale++;if(issue.work_status==='active'&&!['landed','released'].includes(issue.delivery))c.stale_active++;}}return c;},{working:0,agents:0,open:0,closed:0,todo:0,active:0,landed:0,released:0,stale:0,stale_active:0,waiting:0,review:0});
 for(const milestone of milestones)milestone.counts=counts(issues.filter(issue=>inMilestone(issue,milestone.id)));
 return {issues,milestones,counts:counts(issues),unassigned:counts(issues.filter(issue=>!issue.milestone)),agents:{count:3,by_vendor:{chatgpt:1,claude:1,gemini:1},rows:agents.slice(0,3).map((agent,i)=>({agent:agent.owner,host:agent.host,vendor:agent.vendor,issues:[issues[i].id],last_seen:at}))}};
}

export function workspaceInjection(fixture) {
 return `const workspaceData=${JSON.stringify(fixture)}, workspaceFetch=fetch;
 window.fetch=async(path,options)=>{
  const url=new URL(path,location.href),q=url.searchParams;
  const classify=${fixtureIssueView.toString()};
  const data=workspaceData,inMilestone=(issue,id)=>issue.milestone===id||data.milestones.find(m=>m.id===issue.milestone)?.milestone===id;
  const viewCounts=rows=>rows.reduce((c,i)=>{const key=classify(i);c[key]=(c[key]||0)+1;return c;},{});
  if(url.pathname.startsWith('/api/issues/')){const issue=workspaceData.issues.find(issue=>String(issue.id)===url.pathname.split('/').at(-1)),m=issue&&workspaceData.milestones.find(m=>m.id===issue.milestone),summary=issue?.milestone_summary||(m&&{...m,counts:m.counts&&{...m.counts,views:viewCounts(data.issues.filter(i=>inMilestone(i,m.id)))}});return new Response(JSON.stringify(issue?{...issue,milestone_summary:issue.milestone_summary_reason?null:summary,view:classify(issue)}:issue));}
  if(url.pathname!=='/api/issues')return workspaceFetch(path,options);
  for(const issue of data.issues)issue.view=classify(issue);
  for(const m of data.milestones)if(m.counts)m.counts.views=viewCounts(data.issues.filter(i=>inMilestone(i,m.id)));
  data.counts.views=viewCounts(data.issues);data.unassigned.views=viewCounts(data.issues.filter(i=>!i.milestone));
  let rows=q.get('kind')==='milestone'?data.milestones:data.issues;
  if(q.has('milestone'))rows=rows.filter(issue=>inMilestone(issue,Number(q.get('milestone'))));
  if(q.get('unassigned')==='true')rows=rows.filter(issue=>!issue.milestone);
  if(q.get('repo'))rows=rows.filter(issue=>issue.repo===q.get('repo'));
  if(q.get('label'))rows=rows.filter(issue=>(issue.labels||[]).includes(q.get('label')));
  if(q.get('query'))rows=rows.filter(issue=>(issue.title+' '+issue.body).toLowerCase().includes(q.get('query').toLowerCase()));
  const counts=rows.reduce((c,issue)=>{if(issue.state==='closed')c.closed++;else{c.open++;c[['landed','released'].includes(issue.delivery)?issue.delivery:issue.work_status]++;if(issue.lock&&!issue.lock.ended_at){c.working++;c.agents++;}if(issue.stale){c.stale++;if(issue.work_status==='active'&&!['landed','released'].includes(issue.delivery))c.stale_active++;}}return c;},{working:0,agents:0,open:0,closed:0,todo:0,active:0,landed:0,released:0,stale:0,stale_active:0,waiting:0,review:0});
  counts.views=viewCounts(rows);
  rows=rows.filter(issue=>(!q.get('view')||q.get('view')==='all'||classify(issue)===q.get('view'))&&(q.get('state')==='all'||issue.state===(q.get('state')||'open'))&&(!q.get('work_status')||(['landed','released'].includes(issue.delivery)?issue.delivery:issue.work_status)===q.get('work_status'))&&(q.get('stale')!=='true'||issue.stale)&&(q.get('exclude_stale')!=='true'||!issue.stale)&&(q.get('working')!=='true'||issue.lock&&!issue.lock.ended_at));
  const total=rows.length,selected=rows;
  if(q.has('before'))rows=rows.filter(issue=>issue.id<Number(q.get('before')));
  if(q.has('after'))rows=rows.filter(issue=>issue.id>Number(q.get('after')));
  rows.sort((a,b)=>b.id-a.id);rows=q.has('after')?rows.slice(-Number(q.get('limit')||50)):rows.slice(0,Number(q.get('limit')||50));
  const boundary=rows[0]?.id||Number(q.get('after')||q.get('before')||0);
  const offset=selected.filter(issue=>issue.id>boundary).length;
  return new Response(JSON.stringify({issues:rows,counts,agents:{...data.agents,rows:q.get('workspace')==='true'?data.agents.rows:undefined},total,offset,next_after:rows.length&&offset?rows[0].id:0,next_before:rows.length&&offset+rows.length<total?rows.at(-1).id:0,workspace:{milestones:data.milestones,counts:data.counts,unassigned:data.unassigned},finished:{count:3,oldest_at:'2026-11-16T18:00:00Z'}}));
 };`;
}
