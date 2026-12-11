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
   for (const theme of ['light','dark','mono','color']) {
    await client.evaluate(`localStorage.setItem('oberth.theme',${JSON.stringify(theme)})`);
    await client.loaded('/status','.setting-row');
    const homes=await client.evaluate(`({facts:[...document.querySelectorAll('.server-facts .page-fact')].map(row=>({name:row.firstElementChild.textContent,links:[...row.querySelectorAll('a')].map(a=>a.pathname+a.search)})),summary:document.querySelector('.stats-details summary').textContent,server:document.querySelector('#server a.server-home')?.pathname,reloads:[...document.querySelectorAll('#server .reload,#upgrade a')].map(a=>a.pathname+a.search)})`);
    check(homes.facts.length===4&&!homes.facts.some(f=>['Health','Fix-resume, last 24h'].includes(f.name)),'duplicate Status facts remain '+JSON.stringify(homes));
    const home=name=>homes.facts.find(f=>f.name===name)?.links||[];
    check(home('Repositories').some(h=>h.startsWith('/repos?'))&&home('Runs today').some(h=>h.includes('view=all'))&&home('Runs today').some(h=>h.includes('view=failed'))&&home('Agents online').length===1,'Status facts lack home links '+JSON.stringify(homes));
    const agents=await client.evaluate(`milestoneAgents(workspaceAgents({count:1,by_vendor:{}})).getAttribute('href')`);
    check(home('Agents online')[0]===await client.evaluate(`upstreamURL(${JSON.stringify(agents)})`),'Status agents home differs from Issues');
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
        return {text:cell.textContent,title:cell.title,selectable,overflow:style.overflow,ellipsis:style.textOverflow,whiteSpace:style.whiteSpace,whole:range.getBoundingClientRect().width<=cell.clientWidth-parseFloat(style.paddingLeft)-parseFloat(style.paddingRight)+.5};
       })})),
      scroll:document.documentElement.scrollWidth};
    })()`);
    check(result.theme===theme&&result.expected.length>=40,'missing settings or theme');
    check(JSON.stringify(result.expected)===JSON.stringify(result.rows.map(row=>row.cells)),'a setting, full value or origin was lost');
    check(result.scroll<=width,'settings overflow the page');
    check(result.rows.every(row=>row.markerRight<=width),'origin markers are outside the viewport');
    check(result.rows.every(row=>row.height===result.rows[0].height&&row.height<=36&&row.whiteSpace==='nowrap'),'settings rows wrap or have different heights');
    check(result.rows.every(row=>row.values.every(cell=>cell.title===cell.text&&cell.selectable&&cell.overflow==='hidden'&&cell.ellipsis==='ellipsis'&&cell.whiteSpace==='nowrap')),'settings lack ellipsis, full title or selectable full value');
    check(result.rows.every(row=>row.values[2].whole),'From words are clipped '+JSON.stringify({width,theme,rows:result.rows.filter(row=>!row.values[2].whole)}));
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
   const point=await client.evaluate(`(()=>{const box=document.querySelector('#server .server-home').getBoundingClientRect();return {x:box.x+box.width/2,y:box.y+box.height/2};})()`);
   await client.cdp('Input.dispatchMouseEvent',{type:'mousePressed',...point,button:'left',clickCount:1});
   await client.cdp('Input.dispatchMouseEvent',{type:'mouseReleased',...point,button:'left',clickCount:1});
   await client.evaluate('screen.reading');
   check(await client.evaluate(`location.pathname==='/status'&&!!document.querySelector('.server-facts')`),'server pill click must open Status at '+width);
  }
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
