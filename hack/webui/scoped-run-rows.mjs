import {check} from './cdp.mjs';
import {classicScrollbar} from './narrow-viewport.mjs';

export async function scopedRunRows(client) {
 await client.loaded('/runs?view=all','.runs a.row');await client.evaluate('screen.reading');
 const repos=await client.evaluate(`[...new Set(screen.jumpData.runs.map(run=>run.repo))]`);
 check(repos.length>=2,'scoped row fixture needs two repositories');
 const injection=await client.cdp('Page.addScriptToEvaluateOnNewDocument',{source:`
  const scopedFetch=fetch,fixtureRepo=${JSON.stringify(repos[0])};
  window.fetch=async(path,options)=>{
   const response=await scopedFetch(path,options);
   if(new URL(path,location.href).pathname!=='/api/runs'||!response.ok)return response;
   const page=await response.json(),template=page.runs.find(run=>run.repo===fixtureRepo);
   if(template)page.runs=[...page.runs.filter(run=>run.repo!==fixtureRepo),...[1439,10].map((minutes,index)=>{
    const started=new Date(Date.now()-minutes*60000).toISOString();
    return {...template,id:'e'.repeat(31)+(index+1),ref:'refs/heads/main',status:'passed',display_reason:'',selected_file:'',assist_count:0,created_at:started,started_at:started,finished_at:new Date(Date.parse(started)+(index?1:602)*60000).toISOString()};
   })];
   return new Response(JSON.stringify(page),{status:response.status,headers:response.headers});
  };`});
 const results=[];
 try {
 for(const width of [320,399,400,1280])for(const palette of ['light','mono']) {
  await client.cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  let allColumns;
  for(const [scope,query] of [['all',''],['single','&repos='+encodeURIComponent(repos[0])],['multiple','&repos='+encodeURIComponent(repos.slice(0,2).join(','))]]) {
   const path='/runs?view=all'+query;
   await client.loaded(path,'.runs a.row');await client.evaluate('screen.reading');await classicScrollbar(client,17);await client.evaluate(`theme(${JSON.stringify(palette)})`);
   const metrics=await client.evaluate(`(()=>{
    const list=document.querySelector('.runs'),root=document.documentElement;
    return {client:root.clientWidth,scroll:root.scrollWidth,listClient:list.clientWidth,listScroll:list.scrollWidth,chips:document.querySelectorAll('.run-scope .repo-chip').length,rows:[...list.querySelectorAll('a.row')].map(row=>({
     height:row.getBoundingClientRect().height,when:(()=>{const n=row.querySelector('.when'),r=n.getBoundingClientRect(),range=document.createRange();range.selectNodeContents(n);return {shown:n.checkVisibility(),age:n.querySelector('time').textContent,text:n.textContent,whole:[...range.getClientRects()].filter(b=>b.width).every(b=>b.left>=r.left-.5&&b.right<=r.right+.5),lines:[...range.getClientRects()].filter(b=>b.width).every(b=>Math.abs(b.top-r.top)<8)};})(),href:row.getAttribute('href'),aria:row.getAttribute('aria-label'),columns:[...row.children].filter(n=>n.checkVisibility()).map(n=>n.classList[0]),
     name:[...row.querySelectorAll('.repo,.ref')].filter(n=>n.checkVisibility()).map(n=>({text:n.textContent,title:n.title,cut:n.scrollWidth>n.clientWidth,overflow:getComputedStyle(n).textOverflow,space:getComputedStyle(n).whiteSpace}))
    }))};
   })()`);
   const context=JSON.stringify({scope,width,palette,metrics});
   check(metrics.scroll<=metrics.client&&metrics.listScroll<=metrics.listClient,'list must not scroll horizontally '+context);
   check(metrics.rows.length&&metrics.rows.every(row=>row.height===37&&row.href.startsWith('/runs/')&&row.aria&&row.name.every(n=>n.title&&n.space==='nowrap'&&(!n.cut||n.overflow==='ellipsis'))),'scoped run rows must retain one-line names and links '+context);
   if(scope==='all')allColumns=metrics.rows[0].columns;
   if(width<400) {
    const expected=scope==='single'?['state','ref','when']:['state','repo'];
    check(metrics.rows.every(row=>JSON.stringify(row.columns)===JSON.stringify(expected)),'repo-scoped phone rows must show their ref and age '+context);
    if(scope==='single')check(metrics.rows.length===2&&new Set(metrics.rows.map(row=>row.name[0].text)).size===1&&new Set(metrics.rows.map(row=>row.when.age)).size===2&&metrics.rows.every(row=>row.when.shown&&row.when.whole&&row.when.lines),'same-branch phone runs must have distinct whole ages '+context);
    check(metrics.chips===(scope==='all'?0:scope==='single'?1:2),'scope chips must identify selected repositories '+context);
   } else check(metrics.rows.every(row=>JSON.stringify(row.columns)===JSON.stringify(allColumns)),'wider scoped rows must retain the unscoped columns '+context);
   results.push({scope,width,palette,path,...metrics});
  }
 }
 return results;
 } finally {await client.cdp('Page.removeScriptToEvaluateOnNewDocument',{identifier:injection.identifier});}
}
