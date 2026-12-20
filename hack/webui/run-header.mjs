import {check} from './cdp.mjs';

export async function runHeader(client) {
 await client.cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false});
 await client.loaded('/runs/22222222','.run-facts');
 const facts=await client.evaluate(`(()=>{const header=document.querySelector('.run-head'),commit=header.querySelector('.run-commit b');return {repo:header.querySelector('.run-repo').getAttribute('href'),ref:header.querySelector('.run-branch').getAttribute('href'),branch:header.querySelector('.run-branch').textContent,commit:commit.textContent,title:commit.title,facts:header.querySelectorAll('.run-facts').length,detail:header.querySelectorAll('details').length};})()`);
 check(facts.repo.startsWith('/runs?repos=origin%2Fteam%2Fapi')&&facts.ref.startsWith('/runs?repos=origin%2Fteam%2Fapi&ref=refs%2Fheads%2Ffix-login'),'run header links lost scope '+JSON.stringify(facts));
 check(facts.branch==='fix-login'&&facts.commit==='1234567890ab'&&facts.title==='1234567890abcdef1234567890abcdef12345678'&&facts.facts===1&&!facts.detail,'run facts lost their one home '+JSON.stringify(facts));
 await client.evaluate(`document.querySelector('.run-branch').click()`);
 const branch=await client.evaluate(`(async()=>{await screen.reading;return {path:location.pathname,repo:new URLSearchParams(location.search).get('repos'),ref:new URLSearchParams(location.search).get('ref'),selected:[...document.querySelectorAll('.repo-chip')].map(n=>n.getAttribute('aria-label'))};})()`);
 check(branch.path==='/runs'&&branch.repo==='origin/team/api'&&branch.ref==='refs/heads/fix-login'&&branch.selected.length===1&&branch.selected[0]==='Remove origin/team/api','run branch link did not select branch runs '+JSON.stringify(branch));
 const widths=await longRunHeader(client);
 return {facts,branch,widths};
}

async function longRunHeader(client) {
 const ref='fix/reconcile-published-inventory-with-nightly-build-summary-and-verify-downstream-release-output-before-landing-v1-24-36';
 const firstTitle="Check the inventory against published release reports weekly";
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const fetchExampleRun=fetch;
  window.fetch=async(path,options)=>{
   const response=await fetchExampleRun(path,options);
   if(new URL(path,location.href).pathname!=='/api/runs/22222222'||!response.ok)return response;
   const run=await response.json();
   if(window.runHeaderLive)Object.assign(run,{status:'running',started_at:new Date(Date.now()-625000).toISOString(),finished_at:null,passed:10,failed:1,step_count:42,steps_planned_exact:true});
   run.ref='refs/heads/'+${JSON.stringify(ref)};
   run.issues=Array.from({length:18},(_,index)=>({id:2401+index,title:'Full inventory report '+(index+1),short_title:index?'Report '+(index+1):${JSON.stringify(firstTitle)}}));
   return new Response(JSON.stringify(run),{headers:{'Content-Type':'application/json'}});
  };
 `});
 try {
  await client.loaded('/runs/22222222','.run-facts');
  const widths=[];
  for(const width of [360,768,1100,1440]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:width===360?600:900,deviceScaleFactor:1,mobile:false});
   const header=await client.evaluate(`(async()=>{
    await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
    const header=document.querySelector('.run-head'),branch=header.querySelector('.run-branch');
    const start=branch.firstElementChild,end=branch.lastElementChild;
    const tail=document.createRange();tail.selectNodeContents(end || branch);
    const tailBox=tail.getBoundingClientRect(),branchBox=branch.getBoundingClientRect();
    const group=header.querySelector('.run-issues'),groupBox=group.getBoundingClientRect();
    const chips=[...group.querySelectorAll(':scope > a')].filter(link=>link.checkVisibility());
    const more=group.querySelector('button'),moreBox=more?.getBoundingClientRect();
    const fits=box=>box.left>=groupBox.left-.5&&box.right<=groupBox.right+.5;
    return {repo:header.querySelector('.run-repo').textContent,branch:branch.textContent,title:branch.title,
     run:[...header.querySelectorAll('.run-number')].map(node=>node.textContent),commit:header.querySelector('.run-commit').textContent,
     issues:chips.map(link=>({text:link.textContent,whole:fits(link.getBoundingClientRect())})),
     more:more?.checkVisibility()?more.textContent:'',
     moreFits:more?.checkVisibility()?fits(moreBox):true,
     clipped:start?.scrollWidth>start?.clientWidth&&getComputedStyle(start).textOverflow==='ellipsis',
     tail:end?.textContent,tailVisible:tailBox.left>=branchBox.left-.5&&tailBox.right<=branchBox.right+.5,
     rows:[...document.querySelectorAll('.steps .row')].map(row=>row.getBoundingClientRect().height),
     identityHeight:header.querySelector('.run-identity').getBoundingClientRect().height,
     factsHeight:header.querySelector('.run-facts').getBoundingClientRect().height,
     overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(header.repo==='api'&&header.commit==='commit 1234567890ab'&&header.run.join('|')==='run 22222222','run header identity text differs '+JSON.stringify({width,header}));
   const hidden=18-header.issues.length;
   if(width===1440)check(header.issues.length>widths[0].issues.length,'wider headers should fit more full issue numbers');
   check(header.issues.length>0&&hidden>0&&header.issues.every((issue,index)=>issue.text==='#'+(2401+index)&&issue.whole)&&
    header.more===(hidden?'+'+hidden+' more':'')&&header.moreFits,
    'run header must fit whole issue numbers and the remaining count '+JSON.stringify({width,header}));
   if(hidden){
    const choices=await client.evaluate(`(async()=>{
     const group=document.querySelector('.run-issues');group.querySelector('button').click();
     await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
     const list=group.querySelector(':popover-open'),links=[...list.querySelectorAll('a')],box=list.getBoundingClientRect();
     return {rows:links.map(link=>link.getBoundingClientRect().height),inside:box.left>=0&&box.right<=document.documentElement.clientWidth,links:links.map(link=>[link.textContent,link.title,link.pathname])};
    })()`);
    check(choices.inside&&choices.links.length===18&&choices.links.every(([text,title,path],index)=>
     text==='#'+(2401+index)+' '+(index?'Report '+(index+1):firstTitle)&&title==='Full inventory report '+(index+1)&&path==='/issues/'+(2401+index)),
     'more issues must open the full titled list '+JSON.stringify({width,choices}));
    check(choices.rows.every(height=>height===28),'issue list rows must stay on one line '+JSON.stringify({width,rows:choices.rows}));
    if(width===360)check(await client.evaluate(`(async()=>{
     const list=document.querySelector('.run-issue-list:popover-open');
     list.lastElementChild.focus();
     const offset=list.scrollTop,href=document.activeElement.href;
     await screen.read();
     const current=document.querySelector('.run-issue-list:popover-open');
     return offset>0&&current?.scrollTop===offset&&document.activeElement.href===href;
    })()`),'run refresh must keep the issue list open at the focused link');
    await client.cdp('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
    await client.cdp('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
    check(await client.evaluate("location.pathname==='/runs/22222222'&&!document.querySelector('.run-issues :popover-open')"),
     'Escape must close the issue list and keep the run page');
   }
   check(header.branch===ref&&header.title===ref&&header.clipped&&header.tailVisible&&ref.endsWith(header.tail)&&header.tail.endsWith('v1-24-36'),'run branch must show both ends and the full name on hover '+JSON.stringify({width,header}));
   check(!header.overflow&&header.identityHeight===30&&header.factsHeight===20&&header.rows.length&&header.rows.every(height=>height===36),'run header overflowed or a step row changed height '+JSON.stringify({width,header}));
   widths.push({width,...header});
  }
  const copied=await client.evaluate(`(async()=>{
   let copied;
   Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{copied=text;}}});
   try { document.querySelector('.run-branch-copy')?.click();await Promise.resolve();return copied; }
   finally { delete navigator.clipboard; }
  })()`);
  check(copied===ref,'copy must use the full branch name');
  for(const width of [380,360,320]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:600,deviceScaleFactor:1,mobile:false});
   const live=await client.evaluate(`(async()=>{
    window.runHeaderLive=true;
    await screen.read();
    const facts=document.querySelector('.run-facts'),progress=facts.querySelector('.run-progress'),more=facts.querySelector('.run-issues-more');
    const box=facts.getBoundingClientRect(),commit=facts.querySelector('.run-commit b');
    const prefix=document.createRange();prefix.setStart(commit.firstChild,0);prefix.setEnd(commit.firstChild,7);
    return {progress:progress.textContent,visible:progress.checkVisibility(),height:box.height,
     more:more.textContent,fits:more.getBoundingClientRect().right<=box.right+.5,
     commitFits:prefix.getBoundingClientRect().right<=commit.parentNode.getBoundingClientRect().right+.5,
     overflow:document.documentElement.scrollWidth>document.documentElement.clientWidth};
   })()`);
   check(live.progress==='10/42 steps passed, 1 failed'&&live.visible&&live.height===20&&live.fits&&!live.overflow&&(width<360||live.commitFits)&&/^\+\d+ more$/.test(live.more),
    'running header must fit its failed count and issue menu '+JSON.stringify({width,live}));
  }
  return widths;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',injection);
  await client.loaded('/runs/22222222','.run-facts');
 }
}
