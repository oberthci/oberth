// Self-contained: the matrix and its browser fixtures execute exactly this probe.
export function ruleGeometry(totalRows,headerLabel,{rowProfile}={}) {
 let token='';try{token=localStorage.getItem('oberth.token')||'';}catch{}
 const clean=text=>token?text.replaceAll(token,'[credential]'):text;
 const describe=node=>clean(node.id||node.getAttribute('class')||[node.parentElement?.localName+'.'+[...(node.parentElement?.classList||[])].join('.'),node.localName].join('>'));
 const visible=node=>node.checkVisibility()&&getComputedStyle(node).fontSize!=='0px';
 const rects=node=>{
  const walker=document.createTreeWalker(node,NodeFilter.SHOW_TEXT),out=[];
  let text;
  while((text=walker.nextNode()))if(text.textContent.trim()&&visible(text.parentElement)){
   const range=document.createRange();range.selectNodeContents(text);
   out.push(...[...range.getClientRects()].filter(r=>r.width&&r.height));
  }
  return out;
 };
 const rowNodes=document.querySelectorAll(rowProfile==='workspace'?'.issues a.row,.milestones .row,.issue-fields .row,.issue-event':'.row:not(.head),.setting-row:not(.head)');
 const rows=[...rowNodes].filter(node=>visible(node)&&!node.matches('.issue-detail-workspace .page-fact')).map(node=>{
  const lines=rects(node),box=node.getBoundingClientRect();
  const container=node.closest('.runs,.repos,.settings-scroll,.page-side,.issue-runs');
  const sideways=!!container&&['auto','scroll'].includes(getComputedStyle(container).overflowX)&&container.scrollWidth>container.clientWidth+1;
  let singleRow=true;
  if(rowProfile==='workspace')singleRow=box.height===(node.classList.contains('ms-title')?44:node.classList.contains('head')?38:37)&&[...node.children].filter(visible).every(cell=>cell.getBoundingClientRect().height<=22&&getComputedStyle(cell).whiteSpace==='nowrap');
  if(rowProfile==='workspace'&&node.matches('.milestone-title'))singleRow=box.height===44&&[...node.querySelectorAll('.priority-toggle,.milestone-search')].filter(visible).every(cell=>{const r=cell.getBoundingClientRect();return r.left>=box.left&&r.right<=box.right&&r.top>=box.top&&r.bottom<=box.bottom;})&&(!lines.length||Math.max(...lines.map(r=>r.top))-Math.min(...lines.map(r=>r.top))<8);
  if(rowProfile==='lists'&&node.matches('.runs a.row,.repos a.row,.issues a.row,.setting-row')){
   const inset=cell=>{const style=getComputedStyle(cell);return parseFloat(style.paddingTop)+parseFloat(style.paddingBottom)+parseFloat(style.borderTopWidth)+parseFloat(style.borderBottomWidth);};
   const line=parseFloat(getComputedStyle(node).lineHeight),content=box.height-inset(node)-(node.matches('.setting-row')?inset(node.firstElementChild):0);
   singleRow=(node.matches('.setting-row')?Math.abs(content-line)<1:box.height===37)&&[...node.children].filter(visible).every(cell=>cell.getBoundingClientRect().height-inset(cell)<=line+1&&getComputedStyle(cell).whiteSpace==='nowrap');
  }
  if(node.matches('.runs a.row,.repos a.row,.issues a.row'))singleRow&&=[...node.children].filter(visible).every(cell=>{const r=cell.getBoundingClientRect();return r.top>=box.top-.5&&r.bottom<=box.bottom+.5;});
  return {selector:describe(node),text:clean(node.textContent.trim()),height:box.height,sideways,singleRow,
   // The workspace fixture intentionally clips auxiliary chips. Its original
   // contract measures row/cell boxes, not text ink hidden outside those boxes.
   oneLine:rowProfile==='workspace'?singleRow:!lines.length||Math.max(...lines.map(r=>r.top))-Math.min(...lines.map(r=>r.top))<8,
   beside:!node.matches('.page-fact')||node.children.length<2||node.children[1].getBoundingClientRect().left>=node.children[0].getBoundingClientRect().right-.5};
 });
 const panels=[...document.querySelectorAll('.filter-body')].filter(body=>visible(body.querySelector('aside'))).map(body=>{
  const side=body.querySelector('aside').getBoundingClientRect(),list=body.querySelector('.filter-results').getBoundingClientRect();
  return {selector:describe(body),right:side.left>=list.right-.5,below:side.top>=body.querySelector('.list-panel').getBoundingClientRect().bottom-.5,columns:getComputedStyle(body).gridTemplateColumns.split(' ').length};
 });
 const root=document.documentElement;
 const regions=[{selector:'document',client:root.clientWidth,scroll:root.scrollWidth}];
 const elements=document.querySelectorAll('body *');
 for(const node of elements){
  if(!visible(node))continue;
  const style=getComputedStyle(node);
  if(!node.matches('.runs,.repos,.settings-scroll,.page-side,.issue-runs,.jump-list')&&!['auto','scroll'].includes(style.overflowX))continue;
  // Only the desktop log body has permission to scroll horizontally (G2).
  if(innerWidth>=1000&&node.matches('.terminal,.terminal pre'))continue;
  const box=node.getBoundingClientRect();
  regions.push({selector:describe(node),client:node.clientWidth,scroll:node.scrollWidth,left:box.left,right:box.right});
 }
 const wordNodes=document.querySelectorAll('.runs .state,.repos .state,.run-head .state,.steps .state,.log .state,.log .status-word,.runs .at-word,.runs .pill,.runs .badge,.run-head .pill,.run-head .badge,.steps .step-icon,.log .step-status');
 const words=[...wordNodes].filter(node=>node.checkVisibility()).map(node=>({
  selector:describe(node),text:clean((node.matches('.step-icon')?node.getAttribute('aria-label'):node.matches('.step-status')?[...node.childNodes].filter(n=>n.nodeType===Node.TEXT_NODE).map(n=>n.textContent).join(''):node.textContent).trim().replace(/^not run$/,'skipped')),step:!!node.closest('.steps,.log'),held:node.matches('.run-head .state.held')
 }));
 const targets={rows:rowNodes.length,words:wordNodes.length,triggers:0,settings:0};
 const messageKind=node=>node.matches('.state')?'status-chip':node.matches('.effective-settings .muted')?'setting-source':node.matches('.run-trigger,.run-fact > :last-child')?'run-trigger':node.matches('.summary-text,.reason,.run-notice,.step-reason')?'run-reason':'message';
 const messages=[...document.querySelectorAll('.stats-reason > span:first-child,.state,.message-reason,.repo-why,.key-reason,.status-word,.reason,.issue-label,.summary-text,.blocked-reason,.holder-name,#notice,.server-facts .fact-value,.run-notice,.step-reason,.effective-settings .muted,.run-trigger,.run-fact > :last-child')]
 .filter(node=>!node.matches('.run-fact > :last-child')||node.parentElement.firstElementChild.textContent.trim()==='Trigger')
 .map(node=>({node,kind:messageKind(node)})).filter(({node,kind})=>{
  if(kind==='run-trigger')targets.triggers++;if(kind==='setting-source')targets.settings++;
  return visible(node)&&node.textContent.trim();
 }).map(({node,kind})=>{
  const box=node.getBoundingClientRect();let left=Math.max(0,box.left),right=Math.min(root.clientWidth,box.right),top=-Infinity,bottom=Infinity,ellipsis=getComputedStyle(node).textOverflow==='ellipsis';
  for(let parent=node;parent;parent=parent.parentElement){
   const style=getComputedStyle(parent),edge=parent.getBoundingClientRect();
   if(['hidden','clip','auto','scroll'].includes(style.overflowX)&&edge.width){left=Math.max(left,edge.left);right=Math.min(right,edge.right);}
   if(['hidden','clip','auto','scroll'].includes(style.overflowY)&&edge.height){top=Math.max(top,edge.top);bottom=Math.min(bottom,edge.bottom);}
  }
  return {selector:describe(node),text:clean(node.textContent.trim()),kind,ellipsis,
   whole:rects(node).every(r=>r.left>=left-.5&&r.right<=right+.5&&r.top>=top-.5&&r.bottom<=bottom+.5)};
 });
 const counts=[...document.querySelectorAll('[aria-label="Run views"] .ltab[aria-current="page"],[aria-label="Repository views"] .ltab[aria-current="page"]')].map(tab=>{
  const target=new URL(tab.getAttribute('href')||location.href,location.href),current=new URL(location.href);
  for(const url of [target,current]){url.searchParams.delete('before');url.searchParams.sort();}
  return {text:clean(tab.textContent),count:Number(tab.querySelector('b').textContent.replaceAll(',','')),rows:totalRows??document.querySelectorAll('.runs a.row,.repos a.row').length,destination:target.pathname+target.search===current.pathname+current.search};
 });
 const exposures=[];
 const sensitive=/SHA256:|ssh-(?:rsa|ed25519)\s|ecdsa-sha2-|-----BEGIN [A-Z ]*PRIVATE KEY|Bearer\s+[A-Za-z0-9._-]+/;
 // Logs and issue prose are user data, outside the UI fingerprint rule. The
 // session-credential check below still covers these subtrees in full.
 const body=document.body,userText='.terminal pre,.log pre,.issue-body,.issue-history pre';
 const walker=document.createTreeWalker(body,NodeFilter.SHOW_TEXT),parts=[],smallText=[];
 for(let node=walker.nextNode();node;node=walker.nextNode())if(!node.parentElement.closest(userText)&&visible(node.parentElement)){
  parts.push(node.textContent);
  const size=parseFloat(getComputedStyle(node.parentElement).fontSize);
  if(node.textContent.trim()&&size<11&&rects(node.parentElement).length)smallText.push({selector:describe(node.parentElement),size});
 }
 const text=parts.join(''),attributes=[body,...body.querySelectorAll('[title],[aria-label]')];
 if(sensitive.test(text))exposures.push({selector:'body',attribute:'text'});
 let attributeCount=0;
 for(const node of attributes)for(const attribute of ['title','aria-label']){
  if(node.hasAttribute(attribute))attributeCount++;
  if(!node.closest(userText)&&sensitive.test(node.getAttribute(attribute)||''))exposures.push({selector:describe(node),attribute});
 }
 // Serialization includes hidden text, comments and every attribute, without logging any credential.
 if(token&&body.outerHTML.includes(token))exposures.push({selector:'body',attribute:'DOM',kind:'session'});
 if(token)for(const node of body.querySelectorAll('input,textarea,select'))if(node.value.includes(token))exposures.push({selector:describe(node),attribute:'value',kind:'session'});
 const scanned={attributes:attributeCount};
 const header=document.querySelector('header');
 const labels=header?[...header.querySelectorAll('nav a,button,.brand,#header-jump input')].filter(visible).map(node=>{const label=headerLabel(node,header,root.clientWidth);label.text=clean(label.text);return label;}):[];
 for(const node of document.querySelectorAll('.filter-input'))if(visible(node))labels.push(headerLabel(node,node.parentElement,root.clientWidth));
 const issues=location.pathname.startsWith('/issues')||!!document.querySelector('.issue,.issues');
 const vocabulary={issues,labels:issues?[...document.querySelectorAll('.issues .row.head span,.issue .field-key,.issue .page-fact > :first-child,.issue .activity-title,.issue-event[data-kind="holder"] .activity-name,.issue-event[data-kind="holder"]')].filter(visible).map(node=>clean(node.matches('.issue-event')?node.title:node.innerText)).join('\n'):''};
 const steps=typeof screen==='undefined'?[]:screen.run?.steps||[];
 const states={statsOpen:!!document.querySelector('.stats-details[open]'),statsReasons:[...document.querySelectorAll('.stats-details[open] .stats-reason')].filter(visible).length,
  multiContainerSteps:steps.filter(step=>new Set((step.logs||[]).map(log=>log.container)).size>=2).length,
  longPods:steps.flatMap(step=>step.attempts||[]).filter(attempt=>attempt.pod_name?.length>=48).length,
  heldPills:[...document.querySelectorAll('.run-head .state.held')].filter(visible).length,onlineLinks:document.querySelectorAll('a[href*="agents=online"]').length,
  agentEvents:[...document.querySelectorAll('.issue-event[data-kind="holder"]')].filter(visible).length};
 return {rows,regions,words,messages,counts,exposures,labels,scanned,targets,vocabulary,panels,smallText,states};
}
