import {check, launch} from './cdp.mjs';
import {headerLabel} from './header-labels.mjs';
import {noRowScrollbars} from './one-line-rows.mjs';

export async function statusSettings(client) {
 const results=[];
 await client.loaded('/runs','#main');
 await client.evaluate(`localStorage.setItem('oberth.token',${JSON.stringify(client.token)})`);
 const originalTheme=await client.evaluate(`document.documentElement.dataset.theme`);
 try {
  for (const width of [320,360,600,1024,1440]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   for (const theme of ['auto','light','dark','mono','color']) {
    await client.evaluate(`localStorage.setItem('oberth.theme',${JSON.stringify(theme)})`);
    await client.loaded('/status','.setting-row');
    const homes=await client.evaluate(`({facts:[...document.querySelectorAll('.server-facts .page-fact')].map(row=>({name:row.firstElementChild.textContent,links:[...row.querySelectorAll('a')].map(a=>a.pathname+a.search)})),summary:document.querySelector('.stats-details summary').textContent,server:document.querySelector('#server a.server-home')?.pathname,reloads:[...document.querySelectorAll('#server .reload,#upgrade a')].map(a=>a.pathname+a.search)})`);
    check(homes.facts.length===4&&!homes.facts.some(f=>['Health','Fix-resume, last 24h'].includes(f.name)),'duplicate Status facts remain '+JSON.stringify(homes));
    const home=name=>homes.facts.find(f=>f.name===name)?.links||[];
    check(home('Repositories').some(h=>h.startsWith('/repos?'))&&home('Runs today').length===1&&home('Runs today').some(h=>h.includes('view=failed'))&&home('Agents').length===1,'Status facts lack home links '+JSON.stringify(homes));
    const agents=await client.evaluate(`(()=>{const url=new URL(milestoneAgents(workspaceAgents({count:1,by_vendor:{}})).href,location.href);url.searchParams.set('upstreams','*');return url.pathname+url.search;})()`);
    check(home('Agents')[0]===agents,'Status agents home differs from Issues');
    const currentPage=await client.evaluate('location.pathname+location.search');
    check(homes.server==='/status'&&homes.reloads.every(h=>h===currentPage),'header server/reload links have wrong targets '+JSON.stringify(homes));
    check(homes.summary.includes('last 24h')&&homes.summary.includes('resumes'),'fix-resume summary missing statistics');
    const labels=await client.evaluate(`(${headerLabel.toString()})(document.querySelector('nav'),document.querySelector('header'),${width})`);
    check(labels.whole&&!labels.breaks.length,'header-labels broke '+JSON.stringify(labels));
    await noRowScrollbars(client,{width,theme,path:'/status'});
    const result=await client.evaluate(`(async()=>{
     const status=await (await fetch('/api/status',{headers:{Authorization:'Bearer '+localStorage.getItem('oberth.token')}})).json();
     return {expected:configurationRows(status.settings).map(s=>[s.name,s.value,s.from]), theme:document.documentElement.dataset.theme,
      rows:Array.from(document.querySelectorAll('.effective-settings .setting-row:not(.head)')).map(row=>({cells:Array.from(row.children).map(cell=>cell.textContent),height:row.getBoundingClientRect().height,markerRight:row.children[2].getBoundingClientRect().right,whiteSpace:getComputedStyle(row).whiteSpace,
       values:Array.from(row.children).map(cell=>{
        const style=getComputedStyle(cell),selection=getSelection(),range=document.createRange();range.selectNodeContents(cell);selection.removeAllRanges();selection.addRange(range);
        const selectable=style.userSelect!=='none'&&selection.toString()===cell.textContent;selection.removeAllRanges();
        return {text:cell.textContent,title:cell.title,selectable,overflow:style.overflow,ellipsis:style.textOverflow,font:parseFloat(style.fontSize),whiteSpace:style.whiteSpace,whole:range.getBoundingClientRect().width<=cell.clientWidth-parseFloat(style.paddingLeft)-parseFloat(style.paddingRight)+.5};
       })})),
      scroll:document.documentElement.scrollWidth};
    })()`);
    check(result.theme===theme&&result.expected.length>=40,'missing settings or theme');
    check(JSON.stringify(result.expected)===JSON.stringify(result.rows.map(row=>row.cells)),'a setting, full value or origin was lost');
    check(['set','default','observed'].every(word=>result.rows.some(row=>row.cells[2]===word)),'settings must exercise every From value');
    check(result.scroll<=width,'settings overflow the page');
    check(result.rows.every(row=>row.markerRight<=width),'origin markers are outside the viewport');
    check(result.rows.every(row=>row.height===result.rows[0].height&&row.height<=36&&row.whiteSpace==='nowrap'),'settings rows wrap or have different heights');
    check(result.rows.every(row=>row.values.every(cell=>cell.title===cell.text&&cell.selectable&&cell.whiteSpace==='nowrap'&&cell.font>=11)&&row.values.slice(0,2).every(cell=>cell.overflow==='hidden'&&cell.ellipsis==='ellipsis')),'settings lack full titles, selectable values or shrinking columns');
    check(result.rows.every(row=>row.values[2].ellipsis!=='ellipsis'),'From cells must never use ellipsis '+JSON.stringify({width,theme}));
    check(result.rows.every(row=>row.values[2].whole),'From words are clipped '+JSON.stringify({width,theme,rows:result.rows.filter(row=>!row.values[2].whole)}));
    if(width===320)check(result.rows.some(row=>row.values.slice(0,2).some(cell=>!cell.whole)),'Setting or Value must yield room before From');
    if(width>=760) {
     const reload=await client.evaluate(`(()=>{const old=server.dataset.state,version=server.querySelector('.ver'),saved=version.textContent;try{version.textContent='1';server.dataset.state='unreachable';paintServer();const box=server.getBoundingClientRect(),link=server.querySelector('.reload').getBoundingClientRect(),name=server.querySelector('.server-name');return {whole:link.left>=box.left-.5&&link.right<=box.right+.5,overlap:name.checkVisibility()&&name.getBoundingClientRect().right>link.left+.5};}finally{version.textContent=saved;server.dataset.state=old;paintServer();}})()`);
     check(reload.whole&&!reload.overlap,'unreachable reload must fit the server pill without overlapping its name '+JSON.stringify({width,theme,reload}));
    }
    results.push({width,theme,rows:result.rows.length});
   }
  }
  await client.evaluate(`(async()=>{navigate('/repos?view=all');await screen.reading;})()`);
  const routed=await client.evaluate(`({page:location.pathname+location.search,links:[...document.querySelectorAll('#server .reload,#upgrade a')].map(a=>a.pathname+a.search)})`);
  check(routed.links.length===2&&routed.links.every(href=>href===routed.page),'reload links did not follow navigation '+JSON.stringify(routed));
  await client.evaluate(`(async()=>{navigate('/issues');await screen.reading;})()`);
  const canonical=await client.evaluate(`({page:location.pathname+location.search,links:[...document.querySelectorAll('#server .reload,#upgrade a')].map(a=>a.pathname+a.search)})`);
  check(canonical.links.every(href=>href===canonical.page),'reload links must follow the view chosen during the read '+JSON.stringify(canonical));
  for(const width of [320,1440]) {
   await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
   await client.evaluate(`(async()=>{navigate('/repos?view=all');await screen.reading;})()`);
   const point=await client.evaluate(`(()=>{const box=document.querySelector('#server .server-home').getBoundingClientRect();return {x:box.x+box.width/2,y:box.y+box.height/2,width:box.width,height:box.height};})()`);
   check(point.width>=24&&point.height>=8&&(width>=760||point.height>=24),'server pill needs a usable hit target '+JSON.stringify({width,point}));
   await client.cdp('Input.dispatchMouseEvent',{type:'mousePressed',x:point.x,y:point.y,button:'left',clickCount:1});
   await client.cdp('Input.dispatchMouseEvent',{type:'mouseReleased',x:point.x,y:point.y,button:'left',clickCount:1});
   await client.evaluate('screen.reading');
   check(await client.evaluate(`location.pathname==='/status'&&!!document.querySelector('.server-facts')`),'server pill click must open Status at '+width);
  }
  results.push({neighbours:await serverNeighbours(client)});
  results.push({factHomes:await statusFactHomes(client)});
  return results;
 } finally {
  await client.evaluate(`theme(${JSON.stringify(originalTheme)})`);
 }
}

if (process.argv.includes('--standalone')) {
 let client;
 try { client=await launch(); console.log(JSON.stringify(await statusSettings(client))); client.checkFatal(); }
 finally { await client?.close(); }
}

// Status is global even when an earlier page saved a narrower upstream selection.
async function statusFactHomes(client) {
 const results=[];
 for(const source of ['/status?upstreams=mirror','/status']) {
  await client.evaluate(`localStorage.setItem('oberth.upstreams','mirror')`);
  await client.loaded(source,'.server-facts');
  const facts=await client.evaluate(`(async()=>{
   const presence=await get('/api/issues?limit=1',screen.controller.signal),shared=milestoneAgents(workspaceAgents(presence.agents));
   return [...document.querySelectorAll('.server-facts .page-fact')].map(row=>({name:row.firstElementChild.textContent,text:row.querySelector('.fact-value').textContent,shared:shared.textContent,links:[...row.querySelectorAll('a')].map(a=>({href:a.pathname+a.search,text:a.textContent}))}));
  })()`);
  const total=facts.find(f=>f.name==='Runs today');
  check(total.links.length===1&&total.links[0].text.endsWith(' failed'),'today total must stay plain text '+JSON.stringify(total));
  const agents=facts.find(f=>f.name==='Agents');
  check(agents.text===agents.shared,'Status must keep shared agent count and wording '+JSON.stringify(agents));
  for(const fact of facts)for(const link of fact.links) {
   const url=new URL(link.href,'http://test');
   check(url.searchParams.get('upstreams')==='*','global Status fact kept hidden scope '+JSON.stringify({fact,link}));
   const selector=fact.name==='Repositories'?'.repos':fact.name==='Runs today'?'.runs':'.agents-list';
   await client.loaded(link.href,selector);
   await client.evaluate('screen.reading');
   const target=await client.evaluate(`({upstreams:new URLSearchParams(location.search).get('upstreams'),count:Number(document.querySelector('.ltab[aria-current="page"] b')?.textContent),rows:document.querySelectorAll(${JSON.stringify(selector+' a.row')}).length})`);
   check(target.upstreams==='*','Status link restored a hidden upstream selection');
   if(fact.name!=='Agents')check(target.count===Number.parseInt(link.text,10)&&target.rows===target.count,'Status count does not equal its target '+JSON.stringify({fact,link,target}));
   results.push({source,name:fact.name,link,target});
  }
 }
 return results;
}

// The server link and reload target must leave adjacent controls clickable.
export async function serverNeighbours(client) {
 const results=[];
 for(const width of [320,360,375,600,700,759,760,999,1000])for(const path of ['/status','/repos?view=all','/runs?view=all']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await client.loaded(path,'header:not([hidden])');await client.evaluate('screen.reading');
  for(const palette of ['auto','light','dark','mono','color']) {
   const hits=await client.evaluate(`(()=>{
    theme(${JSON.stringify(palette)});const saved=server.dataset.state,checks=[];
    try {for(const state of ['ready','unreachable']) {
     server.dataset.state=state;paintServer();
     const home=server.querySelector(state==='ready'?'.server-home':'.reload').getBoundingClientRect(),center=home.y+home.height/2;
     for(const selector of ['#header-jump input','#upstream-toggle']) {
      const node=document.querySelector(selector);if(!node.checkVisibility())continue;
      const box=node.getBoundingClientRect(),x=selector.includes('jump')?box.right-1:box.left+1,y=Math.max(box.top+1,Math.min(center,box.bottom-1)),top=document.elementFromPoint(x,y);
      checks.push({selector,state,x,y,owns:node.contains(top),top:top?.className||top?.id||top?.tagName});
     }
    }}finally{server.dataset.state=saved;paintServer();}
    return checks;
   })()`);
   check(hits.length>=2&&hits.every(hit=>hit.owns),'server target steals neighbour clicks '+JSON.stringify({width,path,palette,hits}));
   results.push({width,path,palette,hits});
  }
 }
 return results;
}
