import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';
import {inlineFontDraw} from './layout-checks.mjs';

// Shared by the dedicated detail suite and the long-content row generator.
export function wholeDetailValue(node) {
 const visible=node=>node.checkVisibility({visibilityProperty:true,opacityProperty:true,contentVisibilityAuto:true});
 if(!visible(node))return false;
 if([node,...node.querySelectorAll('*')].some(n=>n.clientWidth&&n.scrollWidth>n.clientWidth+1||n.clientHeight&&n.scrollHeight>n.clientHeight+1))return false;
 const box=node.getBoundingClientRect(),walker=document.createTreeWalker(node,NodeFilter.SHOW_TEXT);
 for(let text=walker.nextNode();text;text=walker.nextNode()) {
  if(!text.textContent.trim())continue;
  const parent=text.parentElement,color=getComputedStyle(parent).color;
  if(!visible(parent)||color==='transparent'||/^rgba\([^)]*,\s*0(?:\.0+)?\)$/.test(color)||/\/\s*0(?:\.0+)?%?\s*\)$/.test(color))return false;
  const range=document.createRange();range.selectNodeContents(text);
  if([...range.getClientRects()].some(r=>r.width&&(r.left<box.left-.6||r.right>box.right+.6||r.top<box.top-.6||r.bottom>box.bottom+.6)))return false;
 }
 return node.scrollWidth<=node.clientWidth+1&&node.scrollHeight<=node.clientHeight+1;
}

export function issueFactGeometry(whole) {
 const rows=[...document.querySelectorAll('.issue-detail-workspace .page-fact')];
 const first=rows[0]?.firstElementChild.getBoundingClientRect();
 return rows.map(row=>{
  const label=row.firstElementChild,value=row.lastElementChild,box=row.getBoundingClientRect(),key=label.getBoundingClientRect(),cell=value.getBoundingClientRect();
  const walker=document.createTreeWalker(row,NodeFilter.SHOW_TEXT),fonts=[];
  for(let text=walker.nextNode();text;text=walker.nextNode())if(text.textContent.trim())fonts.push(text.parentElement.checkVisibility({visibilityProperty:true,opacityProperty:true,contentVisibilityAuto:true})?parseFloat(getComputedStyle(text.parentElement).fontSize):0);
  const chips=[...value.querySelectorAll('.issue-label')].map(node=>{
   const range=document.createRange();range.selectNodeContents(node);
   const lines=[...range.getClientRects()].filter(r=>r.width&&r.height);
   return {text:node.textContent,whole:whole(node),oneLine:!lines.length||Math.max(...lines.map(r=>r.top))-Math.min(...lines.map(r=>r.top))<1};
  });
  return {key:label.textContent,text:value.textContent,whole:whole(value),ellipsis:[value,...value.querySelectorAll('*')].some(c=>getComputedStyle(c).textOverflow==='ellipsis'),height:box.height,
   beside:cell.left>=key.right-.5&&cell.right<=box.right+.5&&cell.top>=box.top-.5&&cell.bottom<=box.bottom+.5,
   labelWhole:whole(label),fixedLabel:Math.abs(key.left-first.left)<.5&&Math.abs(key.right-first.right)<.5,minFont:Math.min(...fonts),
   sideways:row.scrollWidth>row.clientWidth+1,chips};
 });
}

export function assertIssueFacts(facts,context) {
 check(facts.length>=8&&facts.every(f=>f.text.trim()&&f.whole&&!f.ellipsis&&f.height>=37&&f.beside&&f.labelWhole&&f.fixedLabel&&f.minFont>=11&&!f.sideways&&f.chips.every(c=>c.text.trim()&&c.whole&&c.oneLine)),
  'every detail fact value is whole '+JSON.stringify({context,facts}));
}

export async function checkIssueFacts(client,context,stress=false) {
 const results=await client.evaluate(`(()=>{
  const read=()=>(${issueFactGeometry.toString()})(${wholeDetailValue.toString()});
  return ${stress}?(${inlineFontDraw.toString()})(document.querySelectorAll('.page-fact'),read):{normal:read()};
 })()`);
 for(const [draw,facts] of Object.entries(results))if(facts)assertIssueFacts(facts,{...context,draw});
 return results;
}

export async function issueDetailWhole(client,only) {
 const results=[];
 for(const name of ['facts','activity']) {
  if(only&&only!==name)continue;
  for(const variant of name==='facts'?['plain','released','merged','ended','ended-long']:['events']) {
   const fixture=workspaceFixture(name==='facts'),issue=fixture.issues[0];
   issue.priority=variant==='released'?'high':variant==='merged'?'low':'medium';
   issue.labels=['security review','verified in walk','whole chip'];
   if(variant!=='plain') {
    Object.assign(issue,{repo:'origin/oberthci/deployment-orchestrator',branch:'codex/rw-uidetail-2328-2329'});
    Object.assign(issue.lock,{agent:'build-bot',host:'worker',run_live:true,run_state:'held',run_id:'22222222abcdef'});
   }
   if(variant==='released')issue.repo='origin/oberthci/oberth';
   if(variant==='merged')issue.branch='codex/rw_uidetail_milestone_progress_2328_2329';
   if(variant==='released'||variant==='merged')Object.assign(issue,{delivery:variant==='released'?'released':'merged',released_in:variant==='released'?'refs/tags/v0.30.46':''});
   if(variant==='ended-long')Object.assign(issue.lock,{agent:'worker-'.repeat(3)+'xyz',host:'host-'.repeat(8)});
   if(variant.startsWith('ended')){issue.last_worker={...issue.lock,run_live:false,ended_at:'2026-11-16T20:17:00Z'};issue.lock=null;}
   issue.activity=[{time:issue.updated_at,kind:'delivery',summary:'Released; issue closed',release_tag:'refs/tags/v0.30.46',status:'released'}, {time:issue.updated_at,kind:'push',summary:'Branch publication',status:'passed',run_id:'22222222'}];
   const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
   try {
    for(const width of name==='facts'?[320,375,700,1000,1440]:[320,359,375,599,600,1440])for(const gutter of [0,15,17])for(const tab of name==='facts'?['description','activity']:['activity']) {
     await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
     await client.loaded('/issues/12154?tab='+tab,'.issue h1');await client.evaluate('screen.reading');if(gutter)await classicScrollbar(client,gutter);
     for(const palette of ['dark','light']) {
      await client.evaluate(`theme(${JSON.stringify(palette)})`);
      const state=await client.evaluate(`(()=>{
       const whole=(${wholeDetailValue.toString()});
       const facts=(${issueFactGeometry.toString()})(whole);
       const code=[...document.querySelectorAll('.page-fact')].find(n=>n.firstChild.textContent==='Code'),delivery=[...document.querySelectorAll('.page-fact')].find(n=>n.firstChild.textContent==='Delivery');
       return {facts,repo:code?.querySelector('.code-repo')?.textContent,repoTitle:code?.querySelector('.code-repo')?.title,codeLink:code?.querySelector('a')?.getAttribute('href'),delivery:delivery?.lastChild.textContent,deliveryClass:delivery?.lastChild.firstChild?.className,events:[...document.querySelectorAll('.issue-event')].map(n=>({text:n.querySelector('.activity-name').textContent,whole:whole(n.querySelector('.activity-name')),time:n.querySelector('time').checkVisibility(),height:n.getBoundingClientRect().height})),overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth};
      })()`);
      const context=JSON.stringify({name,variant,width,gutter,tab,palette,state});
      check(!state.overflow,'detail page fits '+context);
      if(name==='facts') {
       const delivery=['released','merged'].includes(variant),keys=['Priority','Status','Agent','Milestone','Code',...(delivery?['Delivery']:[]),'Labels','Source','Created','Updated'];
       assertIssueFacts(state.facts,{name,variant,width,gutter,tab,palette});
       check(JSON.stringify(state.facts.map(f=>f.key))===JSON.stringify(keys),'detail fact keys '+context);
       check(state.facts.find(f=>f.key==='Priority').text===issue.priority,'detail keeps the authored priority '+context);
       check(JSON.stringify(state.facts.find(f=>f.key==='Labels').chips.map(c=>c.text))===JSON.stringify(issue.labels),'detail keeps every label '+context);
       const agent=issue.lock||issue.last_worker;
       check(state.facts.find(f=>f.key==='Agent').text.includes((agent.agent||agent.owner)+'@'+agent.host),'detail keeps the full Agent '+context);
       check(state.repo===issue.repo.split('/').at(-1)&&state.repoTitle===issue.repo,'detail uses the list repo name '+context);
       check(state.facts.find(f=>f.key==='Code').text===state.repo+' · '+issue.branch,'detail keeps the full Code value '+context);
       const link=new URL(state.codeLink,'http://test');check(link.pathname==='/runs'&&link.searchParams.get('q')==='repo:'+issue.repo+' branch:'+issue.branch.replace(/^refs\/heads\//,''),'detail keeps full branch scope '+context);
       if(delivery)check(state.delivery===(variant==='released'?'released v0.30.46':'merged')&&state.deliveryClass===(variant==='released'?'release-version':'delivery'),'delivery has its own correctly styled fact '+context);
      } else check(state.events.length===2&&state.events.every(e=>e.whole&&e.height===37&&e.time===(width>=600))&&state.events[0].text==='Released; issue closed · v0.30.46','Activity names remain whole with narrow time hidden '+context);
      if(name==='facts'&&variant==='released'&&[320,1440].includes(width)&&gutter===17&&palette==='light'){const shot=await client.cdp('Page.captureScreenshot',{format:'png'});await writeFile(client.artifacts+'/whole-'+width+'-'+tab+'.png',Buffer.from(shot.data,'base64'));}
      results.push({name,variant,width,gutter,tab,palette,...state});
     }
    }
   } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
  }
 }
 await writeFile(client.artifacts+'/detail-whole-'+(only||'all')+'.json',JSON.stringify(results,null,2)+'\n');return results;
}
