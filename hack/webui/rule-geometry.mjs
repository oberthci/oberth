// Self-contained: the page lanes evaluate exactly this probe in the browser.
export function ruleGeometry(headerLabel) {
 let token='';try{token=localStorage.getItem('oberth.token')||'';}catch{}
 const clean=text=>token?text.replaceAll(token,'[credential]'):text;
 const describe=node=>clean(node.id||node.getAttribute('class')||[node.parentElement?.localName+'.'+[...(node.parentElement?.classList||[])].join('.'),node.localName].join('>'));
 const visible=node=>node.checkVisibility()&&getComputedStyle(node).fontSize!=='0px';
 const rects=node=>{
  const walker=document.createTreeWalker(node,NodeFilter.SHOW_TEXT),out=[];
  let text;
  while((text=walker.nextNode()))if(text.textContent.trim()&&visible(text.parentElement)){
   // Chips that find no room in their cell wrap out of its sight.
   const range=document.createRange(),chips=text.parentElement.closest('.chips')?.getBoundingClientRect();range.selectNodeContents(text);
   out.push(...[...range.getClientRects()].filter(r=>r.width&&r.height&&!(r.top>=chips?.bottom)));
  }
  return out;
 };
 const rowNodes=[...document.querySelectorAll('.row:not(.head),.setting-row:not(.head),.cfgrow,.server-facts .page-fact')];
 // The facts of an issue may wrap; issueDetailWhole checks that they are whole.
 const rows=rowNodes.filter(node=>visible(node)&&!node.matches('.issue-detail-workspace .page-fact')).map(node=>{
  const lines=rects(node),box=node.getBoundingClientRect();
  const container=node.closest('.page-side');
  const sideways=!!container&&['auto','scroll'].includes(getComputedStyle(container).overflowX)&&container.scrollWidth>container.clientWidth+1;
  return {selector:describe(node),text:clean(node.textContent.trim()),height:box.height,sideways,
   oneLine:!lines.length||Math.max(...lines.map(r=>r.top))-Math.min(...lines.map(r=>r.top))<8,
   beside:!node.matches('.page-fact')||node.children.length<2||node.children[1].getBoundingClientRect().left>=node.children[0].getBoundingClientRect().right-.5};
 });
 const root=document.documentElement;
 const regions=[{selector:'document',client:root.clientWidth,scroll:root.scrollWidth}];
 const elements=document.querySelectorAll('body *');
 for(const node of elements){
  if(!visible(node))continue;
  const style=getComputedStyle(node);
  if(!node.matches('.page-side')&&!['auto','scroll'].includes(style.overflowX))continue;
  // Only the desktop log body has permission to scroll horizontally (G2).
  if(innerWidth>=1000&&node.matches('.terminal,.terminal pre'))continue;
  const box=node.getBoundingClientRect();
  // A table scrolls inside its card; the card itself stays within the page.
  regions.push({selector:describe(node),client:node.clientWidth,scroll:node.matches('.card > .scroll')?node.clientWidth:node.scrollWidth,left:box.left,right:box.right});
 }
 const wordNodes=document.querySelectorAll('.run-head .state,.steps .step-icon,.log .step-status');
 const words=[...wordNodes].filter(node=>node.checkVisibility()).map(node=>({
  selector:describe(node),text:clean((node.matches('.step-icon')?node.getAttribute('aria-label'):node.matches('.step-status')?[...node.childNodes].filter(n=>n.nodeType===Node.TEXT_NODE).map(n=>n.textContent).join(''):node.textContent).trim().replace(/^not run$/,'skipped')),step:!!node.closest('.steps,.log'),held:node.matches('.run-head .state.held')
 }));
 const targets={rows:rowNodes.length,words:wordNodes.length,triggers:0};
 const messageKind=node=>node.matches('.state')?'status-chip':node.matches('.run-trigger')?'run-trigger':node.matches('.run-notice,.step-reason')?'run-reason':'message';
 const messages=[...document.querySelectorAll('.state,.status-word,.issue-label,.holder-name,#notice,.server-facts .fact-value,.part-remedy,.run-notice,.step-reason,.run-trigger')]
 .map(node=>({node,kind:messageKind(node)})).filter(({node,kind})=>{
  if(kind==='run-trigger')targets.triggers++;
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
 const exposures=[];
 const sensitive=/SHA256:|ssh-(?:rsa|ed25519)\s|ecdsa-sha2-|-----BEGIN [A-Z ]*PRIVATE KEY|Bearer\s+[A-Za-z0-9._-]+/;
 // Logs and issue prose are user data, outside the UI fingerprint rule. The
 // session-credential check below still covers these subtrees in full.
 const body=document.body,userText='.terminal pre,.log pre,.issue-body,.issue-history pre';
 const walker=document.createTreeWalker(body,NodeFilter.SHOW_TEXT),parts=[],smallText=[];
 for(let node=walker.nextNode();node;node=walker.nextNode())if(!node.parentElement.closest(userText)&&visible(node.parentElement)){
  parts.push(node.textContent);
  const size=parseFloat(getComputedStyle(node.parentElement).fontSize);
  // The number on the upstream button is 10px by design.
  if(node.textContent.trim()&&size<11&&!node.parentElement.matches('#upstream-count')&&rects(node.parentElement).length)smallText.push({selector:describe(node.parentElement),size});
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
 const issues=location.pathname.startsWith('/issues')||!!document.querySelector('.issue');
 const vocabulary={issues,labels:issues?[...document.querySelectorAll('.issues-table .thead span,.issue .page-fact > :first-child,.issue-event[data-kind="holder"] .activity-name,.issue-event[data-kind="holder"]')].filter(visible).map(node=>clean(node.matches('.issue-event')?node.title:node.innerText)).join('\n'):''};
 return {rows,regions,words,messages,exposures,labels,scanned,targets,vocabulary,smallText};
}
