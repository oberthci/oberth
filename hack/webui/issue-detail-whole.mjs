import {writeFile} from 'node:fs/promises';
import {check} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';
import {workspaceFixture,workspaceInjection} from './workspace-fixture.mjs';

export async function issueDetailWhole(client,only) {
 const results=[];
 for(const name of ['facts','activity']) {
  if(only&&only!==name)continue;
  for(const variant of name==='facts'?['plain','released','landed','ended','ended-long']:['events']) {
   const fixture=workspaceFixture(),issue=fixture.issues[0];
   if(variant!=='plain') {
    Object.assign(issue,{repo:'origin/oberthci/deployment-orchestrator',branch:'codex/rw-uidetail-2328-2329'});
    Object.assign(issue.lock,{agent:'build-bot',host:'worker',run_live:true,run_state:'held',run_id:'22222222abcdef'});
   }
   if(variant==='released')issue.repo='origin/oberthci/oberth';
   if(variant==='landed')issue.branch='codex/rw_uidetail_milestone_progress_2328_2329';
   if(variant==='released'||variant==='landed')Object.assign(issue,{delivery:variant==='released'?'released':'landed',released_in:variant==='released'?'refs/tags/v0.30.46':''});
   if(variant==='ended-long')Object.assign(issue.lock,{agent:'worker-'.repeat(3)+'xyz',host:'host-'.repeat(8)});
   if(variant.startsWith('ended')){issue.last_worker={...issue.lock,run_live:false,ended_at:'2026-11-16T20:17:00Z'};issue.lock=null;}
   issue.activity=[{time:issue.updated_at,kind:'delivery',summary:'Released; issue closed',release_tag:'refs/tags/v0.30.46',status:'released'}, {time:issue.updated_at,kind:'push',summary:'Branch publication',status:'passed',run_id:'22222222'}];
   const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:workspaceInjection(fixture)});
   try {
    for(const width of name==='facts'?[320,375,700,1000,1440]:[320,359,375,599,600,1440])for(const gutter of [0,15,17])for(const tab of name==='facts'?['description','activity']:['activity']) {
     await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:1000,deviceScaleFactor:1,mobile:false});
     await client.loaded('/issues/12154?tab='+tab,'.issue h1');await client.evaluate('screen.reading');if(gutter)await classicScrollbar(client,gutter);
     for(const palette of ['auto','light','dark','mono','color']) {
      await client.evaluate(`theme(${JSON.stringify(palette)})`);
      const state=await client.evaluate(`(()=>{
       const whole=n=>{if(!n.checkVisibility())return false;if([n,...n.querySelectorAll('*')].some(e=>e.clientWidth&&e.scrollWidth>e.clientWidth+1||e.clientHeight&&e.scrollHeight>e.clientHeight+1))return false;const box=n.getBoundingClientRect(),walker=document.createTreeWalker(n,NodeFilter.SHOW_TEXT);let text;while(text=walker.nextNode()){if(!text.textContent.trim())continue;const r=document.createRange();r.selectNodeContents(text);if([...r.getClientRects()].some(b=>b.width&&(b.left<box.left-.6||b.right>box.right+.6||b.top<box.top-.6||b.bottom>box.bottom+.6)))return false;}return n.scrollWidth<=n.clientWidth+1&&n.scrollHeight<=n.clientHeight+1;};
       const facts=[...document.querySelectorAll('.page-fact')].map(n=>({key:n.firstChild.textContent,text:n.lastChild.textContent,whole:whole(n.lastChild),ellipsis:[n.lastChild,...n.lastChild.querySelectorAll('*')].some(c=>getComputedStyle(c).textOverflow==='ellipsis'),height:n.getBoundingClientRect().height}));
       const code=[...document.querySelectorAll('.page-fact')].find(n=>n.firstChild.textContent==='Code'),delivery=[...document.querySelectorAll('.page-fact')].find(n=>n.firstChild.textContent==='Delivery');
       return {facts,repo:code?.querySelector('.code-repo')?.textContent,repoTitle:code?.querySelector('.code-repo')?.title,codeLink:code?.querySelector('a')?.getAttribute('href'),delivery:delivery?.lastChild.textContent,deliveryClass:delivery?.lastChild.firstChild?.className,events:[...document.querySelectorAll('.issue-event')].map(n=>({text:n.querySelector('.activity-name').textContent,whole:whole(n.querySelector('.activity-name')),time:n.querySelector('time').checkVisibility(),height:n.getBoundingClientRect().height})),overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth};
      })()`);
      const context=JSON.stringify({name,variant,width,gutter,tab,palette,state});
      check(!state.overflow,'detail page fits '+context);
      if(name==='facts') {
       const delivery=['released','landed'].includes(variant),keys=['Status','Agent','Milestone','Code',...(delivery?['Delivery']:[]),'Labels','Source','Created','Updated'];
       check(JSON.stringify(state.facts.map(f=>f.key))===JSON.stringify(keys)&&state.facts.every(f=>f.whole&&!f.ellipsis&&f.height>=37),'every detail fact value is whole '+context);
       check(state.repo===issue.repo.split('/').at(-1)&&state.repoTitle===issue.repo,'detail uses the list repo name '+context);
       const link=new URL(state.codeLink,'http://test');check(link.pathname==='/runs'&&link.searchParams.get('repos')===issue.repo&&link.searchParams.get('ref')===issue.branch,'detail keeps full branch scope '+context);
       if(delivery)check(state.delivery===(variant==='released'?'released v0.30.46':'landed')&&state.deliveryClass===(variant==='released'?'release-version':'delivery'),'delivery has its own correctly styled fact '+context);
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
