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
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const fetchExampleRun=fetch;
  window.fetch=async(path,options)=>{
   const response=await fetchExampleRun(path,options);
   if(new URL(path,location.href).pathname!=='/api/runs/22222222'||!response.ok)return response;
   const run=await response.json();
   run.ref='refs/heads/'+${JSON.stringify(ref)};
   run.issues=Array.from({length:18},(_,index)=>({id:2401+index,title:'Inventory report '+(index+1)}));
   return new Response(JSON.stringify(run),{headers:{'Content-Type':'application/json'}});
  };
 `});
 try {
  await client.loaded('/runs/22222222','.run-facts');
  const widths=[];
  for(const width of [360,768,1100,1440]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   const header=await client.evaluate(`(()=>{
    const header=document.querySelector('.run-head'),branch=header.querySelector('.run-branch');
    const start=branch.firstElementChild,end=branch.lastElementChild;
    const tail=document.createRange();tail.selectNodeContents(end || branch);
    const tailBox=tail.getBoundingClientRect(),branchBox=branch.getBoundingClientRect();
    return {repo:header.querySelector('.run-repo').textContent,branch:branch.textContent,title:branch.title,
     run:[...header.querySelectorAll('.run-number')].map(node=>node.textContent),commit:header.querySelector('.run-commit').textContent,
     issues:[...header.querySelectorAll('.run-facts a')].map(link=>({text:link.textContent,whole:link.scrollWidth===link.clientWidth,visible:link.checkVisibility()})),
     clipped:start?.scrollWidth>start?.clientWidth&&getComputedStyle(start).textOverflow==='ellipsis',
     tail:end?.textContent,tailVisible:tailBox.left>=branchBox.left-.5&&tailBox.right<=branchBox.right+.5,
     rows:[...document.querySelectorAll('.steps .row')].map(row=>row.getBoundingClientRect().height),
     overflow:document.documentElement.scrollWidth>innerWidth};
   })()`);
   check(header.repo==='api'&&header.commit==='commit 1234567890ab'&&header.run.join('|')==='run 22222222','run header identity text differs '+JSON.stringify({width,header}));
   check(header.issues.length===18&&header.issues.every((issue,index)=>issue.text==='#'+(2401+index)+' Inventory report '+(index+1)&&issue.whole&&issue.visible===(width>=700)),
    'run header clips an issue link '+JSON.stringify({width,header}));
   check(header.branch===ref&&header.title===ref&&header.clipped&&header.tailVisible&&ref.endsWith(header.tail)&&header.tail.endsWith('v1-24-36'),'run branch must show both ends and the full name on hover '+JSON.stringify({width,header}));
   check(!header.overflow&&header.rows.length&&header.rows.every(height=>height===36),'run header overflowed or a step row changed height '+JSON.stringify({width,header}));
   widths.push({width,...header});
  }
  return widths;
 } finally {
  await client.cdp('Page.removeScriptToEvaluateOnNewDocument',injection);
  await client.loaded('/runs/22222222','.run-facts');
 }
}
