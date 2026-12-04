// Invented workspace evidence, including the fields supplied by the next slice.
export function workspaceFixture(long = false) {
 const at='2026-11-16T20:20:00Z';
 const agents=[{vendor:'chatgpt',host:'builder',name:'worker-2',mask:'dev*@ex*.com',online:true},{vendor:'claude',host:'runner',mask:'al*@ex*.com',online:true},{vendor:'gemini',host:'tester',mask:'te*@ex*.com',online:false},{vendor:'other',host:'local',mask:'op*@ex*.com'}];
 const milestones=[{id:101,title:'Post-quantum encryption'},{id:102,title:'PQ key exchange',milestone:101},{id:103,title:'PQ rollout and packaging',milestone:101},{id:104,title:'GKE walk 2',milestone:101},{id:105,title:'Upgrade without downtime'},{id:106,title:'Previous release',state:'closed'}].map(item=>({kind:'milestone',state:'open',upstream:'origin',due:'2026-12-19',work_status:'todo',created_at:at,updated_at:at,...item}));
 const names=['Beacon accepts ML-KEM key shares','Wrapper offers the hybrid key exchange','Hybrid connection passes e2e tests','Operator rolls out the PQ default','Chart exposes the PQ rollout switch','Walk: install a new cluster','Walk: rollback keeps live sessions','CLI warns when versions are skewed','Helm hook waits for the new leader','Operator drains before it restarts','Main: e2e upgrade job fails','Flaky DNS lookup in the wrapper tests'];
 const issues=names.map((title,i)=>({id:12154-i,title:long?'W'.repeat(40):title,kind:i===10?'ci':'manual',state:i===2?'closed':'open',work_status:i%3===0||i===11?'todo':'active',upstream:'origin',repo:'origin/team/'+['api','web','cli'][i%3],milestone:[102,102,102,103,103,104,104,105,105,105,null,null][i],labels:i%2?['verified in walk']:['security review'],updated_at:i===11?'2026-11-10T20:20:00Z':at,created_at:'2026-11-15T11:00:00Z',stale:i===11,body:'Accept a hybrid key share alongside the classical exchange.\n\nDone when both connection modes pass the end-to-end checks.',occurrences:1,
  ...(i!==11?{claim:{agent:agents[i%4],repo:'origin/team/api',branch:'feat/hybrid-exchange',at},head:'a81f0c3'}:{}),
  ...([1,4,9].includes(i)?{landed:{repo:'origin/team/api',commit:'a81f0c3',promotion:'22222222',at}}:{}), ...(i===1?{released:{version:'v2.6.0',at}}:{}), ...(i===0?{refused:{tool:'promote',reason:'The exact source lacks passing evidence.',at}}:{})}));
 issues[0].activity=[['mcp','last call 40s ago','online'],['run','#22222222','running'],['push','feat/hybrid-exchange',''],['promote','77be210 to main','refused'],['hold','#22222222','held'],['claim','api · feat/hybrid-exchange','']].map(([kind,what,result],i)=>({at,kind,what:long?'W'.repeat(40):what,result:long?'R'.repeat(40):result,reason:i===3?'The exact source lacks passing evidence.':undefined,agent:agents[i%4],run:i===1||i===3?'22222222':undefined}));
 if(long) for(const item of issues) { item.repo='origin/team/'+'repository-'.repeat(12); if(item.claim)item.claim.agent={...item.claim.agent,host:'host-'.repeat(8),mask:'abc*de@ex*.technology'}; }
 const inMilestone=(issue,id)=>issue.milestone===id||milestones.find(m=>m.id===issue.milestone)?.milestone===id;
 const counts=rows=>rows.reduce((c,issue)=>{if(issue.state==='closed')c.closed++;else{c.open++;c[issue.released?'released':issue.landed?'landed':issue.claim?'active':issue.work_status]++;if(issue.stale)c.stale++;}return c;},{open:0,closed:0,todo:0,active:0,landed:0,released:0,stale:0});
 for(const milestone of milestones)milestone.counts=counts(issues.filter(issue=>inMilestone(issue,milestone.id)));
 return {issues,milestones,counts:counts(issues),unassigned:counts(issues.filter(issue=>!issue.milestone)),agents:{online:3,by_vendor:{chatgpt:1,claude:1,gemini:1}}};
}

export function workspaceInjection(fixture) {
 return `const workspaceData=${JSON.stringify(fixture)}, workspaceFetch=fetch;
 window.fetch=async(path,options)=>{
  const url=new URL(path,location.href),q=url.searchParams;
  if(url.pathname==='/api/status') {const response=await workspaceFetch(path,options),status=await response.json();return new Response(JSON.stringify({...status,agents:workspaceData.agents}));}
  if(url.pathname.startsWith('/api/issues/'))return new Response(JSON.stringify(workspaceData.issues.find(issue=>String(issue.id)===url.pathname.split('/').at(-1))));
  if(url.pathname!=='/api/issues')return workspaceFetch(path,options);
  const data=workspaceData,inMilestone=(issue,id)=>issue.milestone===id||data.milestones.find(m=>m.id===issue.milestone)?.milestone===id;
  let rows=q.get('kind')==='milestone'?data.milestones:data.issues;
  if(q.has('milestone'))rows=rows.filter(issue=>inMilestone(issue,Number(q.get('milestone'))));
  if(q.get('unassigned')==='true')rows=rows.filter(issue=>!issue.milestone);
  if(q.get('query'))rows=rows.filter(issue=>(issue.title+' '+issue.body).toLowerCase().includes(q.get('query').toLowerCase()));
  const counts=rows.reduce((c,issue)=>{if(issue.state==='closed')c.closed++;else{c.open++;c[issue.released?'released':issue.landed?'landed':issue.claim?'active':'todo']++;if(issue.stale)c.stale++;}return c;},{open:0,closed:0,todo:0,active:0,landed:0,released:0,stale:0});
  rows=rows.filter(issue=>issue.state===(q.get('state')||'open')&&(!q.get('work_status')||(issue.released?'released':issue.landed?'landed':issue.claim?'active':'todo')===q.get('work_status'))&&(!q.get('stale')||issue.stale));
  return new Response(JSON.stringify({issues:rows,counts,total:rows.length,offset:0,workspace:{milestones:data.milestones,counts:data.counts,unassigned:data.unassigned},finished:{count:3,oldest_at:'2026-11-16T18:00:00Z'}}));
 };`;
}
